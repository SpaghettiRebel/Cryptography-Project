package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"cryptochat/server/internal/accounts"
	"cryptochat/server/internal/bootstrap"
	"cryptochat/server/internal/config"
	"cryptochat/server/internal/delivery"
	"cryptochat/server/internal/rabbit"
)

// Граф проверяется без вызова конструкторов: ни сети, ни файлов секретов не нужно.
func TestValidateGraph(t *testing.T) {
	cluster := config.Default()
	cluster.Broker.Addresses = []string{"rabbitmq:5672", "rabbitmq-2:5672", "rabbitmq-3:5672"}
	cluster.Broker.Queue.Replicas = 3
	for name, cfg := range map[string]config.Config{"обычный": config.Default(), "кластерный": cluster} {
		if err := fx.ValidateApp(Options(cfg), fx.NopLogger); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// stopRecorder запоминает, чьи обработчики остановки выполнялись и в каком порядке.
type stopRecorder struct {
	mu      sync.Mutex
	callers []string
}

func (r *stopRecorder) LogEvent(e fxevent.Event) {
	if ev, ok := e.(*fxevent.OnStopExecuting); ok {
		r.mu.Lock()
		r.callers = append(r.callers, ev.CallerName)
		r.mu.Unlock()
	}
}

func (r *stopRecorder) order() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.callers))
	for i, c := range r.callers {
		out[i] = c[strings.LastIndex(c, ".")+1:]
	}
	return out
}

func freePort(t *testing.T) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := lis.Addr().String()
	_ = lis.Close()
	return addr
}

// testConfig готовит секреты во временной папке и конфигурацию с базой из dsn и недоступным брокером.
func testConfig(t *testing.T, dsn string) config.Config {
	t.Helper()
	dir := t.TempDir()
	if err := bootstrap.Init(dir, filepath.Join(dir, "certs"), -1); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Listen = freePort(t)
	cfg.TLS.Cert = filepath.Join(dir, bootstrap.ServerCertFile)
	cfg.TLS.Key = filepath.Join(dir, bootstrap.ServerKeyFile)
	cfg.Broker.Addresses = []string{freePort(t)}
	cfg.Broker.PasswordFile = filepath.Join(dir, bootstrap.BrokerPasswordFile)
	cfg.Shutdown.Timeout = 2 * time.Second
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	password, _ := u.User.Password()
	cfg.Database.Host = u.Host
	cfg.Database.Name = strings.TrimPrefix(u.Path, "/")
	cfg.Database.User = u.User.Username()
	cfg.Database.PasswordFile = filepath.Join(dir, "db_password_test")
	if err := os.WriteFile(cfg.Database.PasswordFile, []byte(password), 0o600); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func postgresDSN(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("нужен Postgres")
	}
	dsn := os.Getenv("CHAT_TEST_POSTGRES_DSN")
	if dsn == "" {
		if os.Getenv("CHAT_REQUIRE_POSTGRES") == "1" {
			t.Fatal("CHAT_TEST_POSTGRES_DSN не задан, а CHAT_REQUIRE_POSTGRES=1")
		}
		t.Skip("CHAT_TEST_POSTGRES_DSN не задан")
	}
	return dsn
}

func healthStatus(t *testing.T, cfg config.Config) healthpb.HealthCheckResponse_ServingStatus {
	t.Helper()
	tlsConfig, err := bootstrap.ClientTLS(cfg.TLS.Cert, "localhost")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := grpc.NewClient(cfg.Listen, grpc.WithTransportCredentials(credentials.NewTLS(tlsConfig)))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("проверка готовности: %v", err)
	}
	return r.GetStatus()
}

// Приложение стартует на настоящей базе без брокера, работает и останавливается в прежнем порядке.
func TestLifecycle(t *testing.T) {
	cfg := testConfig(t, postgresDSN(t))
	rec := &stopRecorder{}
	var (
		acc    *accounts.Service
		broker *rabbit.Broker
	)
	app := fx.New(Options(cfg), fx.WithLogger(func() fxevent.Logger { return rec }), fx.Populate(&acc, &broker))
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	stopped := false
	defer func() {
		if !stopped {
			_ = app.Stop(context.Background())
		}
	}()

	if err := broker.Ready(); !errors.Is(err, delivery.ErrBrokerUnavailable) {
		t.Fatalf("брокер: %v", err)
	}
	if st := healthStatus(t, cfg); st != healthpb.HealthCheckResponse_NOT_SERVING {
		t.Fatalf("готовность без брокера: %v", st)
	}
	raw := make([]byte, 6)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	login := "app" + hex.EncodeToString(raw)
	if _, err := acc.Register(ctx, login, "пароль-для-проверки"); err != nil {
		t.Fatal(err)
	}
	if _, err := acc.Login(ctx, login, "пароль-для-проверки"); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	if err := app.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	stopped = true
	took := time.Since(start)
	t.Logf("ЗАМЕР: остановка приложения: %v", took)
	if took > cfg.Shutdown.Timeout+stopMargin {
		t.Fatalf("остановка заняла %v", took)
	}
	want := []string{"startServer", "startCleanup", "newBroker", "newDB"}
	if got := rec.order(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("порядок остановки %v, ожидался %v", got, want)
	}
	if conn, err := net.DialTimeout("tcp", cfg.Listen, time.Second); err == nil {
		conn.Close()
		t.Fatal("порт открыт после остановки")
	}
}

// Недоступная база останавливает запуск до открытия порта.
func TestStartWithoutDatabase(t *testing.T) {
	if testing.Short() {
		t.Skip("ожидание базы 1 с")
	}
	cfg := testConfig(t, "postgres://u:p@"+freePort(t)+"/db")
	cfg.Database.StartupTimeout = time.Second
	app := fx.New(Options(cfg), fx.NopLogger)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	start := time.Now()
	err := app.Start(ctx)
	if err == nil {
		_ = app.Stop(context.Background())
		t.Fatal("запуск без базы прошёл")
	}
	if !errors.Is(err, errDBUnavailable) || !strings.Contains(err.Error(), "база недоступна при запуске") {
		t.Fatalf("ошибка: %v", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("ожидание %v", took)
	}
	if conn, err := net.DialTimeout("tcp", cfg.Listen, time.Second); err == nil {
		conn.Close()
		t.Fatal("порт открыт")
	}
}
