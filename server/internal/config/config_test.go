package config

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// dirWith создаёт временный каталог конфигурации с файлами.
func dirWith(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// load читает конфигурацию из каталога dir с окружением env.
func load(t *testing.T, dir string, env map[string]string) (Config, Sources, error) {
	t.Helper()
	all := map[string]string{"CHAT_CONFIG_DIR": dir}
	for k, v := range env {
		all[k] = v
	}
	return Load(envMap(all), os.ReadFile)
}

func mustLoad(t *testing.T, dir string, env map[string]string) (Config, Sources) {
	t.Helper()
	c, s, err := load(t, dir, env)
	if err != nil {
		t.Fatal(err)
	}
	return c, s
}

func TestDefaults(t *testing.T) {
	c, src := mustLoad(t, t.TempDir(), nil)
	if !reflect.DeepEqual(c, Default()) {
		t.Fatalf("%+v", c)
	}
	if c.Listen != ":8443" || c.Database.Host != "postgres" || c.Database.Name != "cryptochat" || c.Database.User != "cryptochat" ||
		c.Database.PasswordFile != "/secrets/db_password" || c.TLS.Cert != "/secrets/server.crt" || c.TLS.Key != "/secrets/server.key" ||
		c.LogLevel != "info" || c.HealthAddr != "localhost:8443" || c.Secrets.Dir != "/secrets" || c.Secrets.CertsOut != "/certs" ||
		c.Secrets.Owner != 65532 || c.Database.StartupTimeout != 60*time.Second || c.Shutdown.Timeout != 10*time.Second ||
		c.Delivery.AckTimeout != 60*time.Second || c.Delivery.CheckInterval != 2*time.Second ||
		c.Delivery.CleanupInterval != time.Second || c.Delivery.PublishTimeout != 5*time.Second {
		t.Fatalf("%+v", c)
	}
	if q := c.Broker.Queue; q.Type != "quorum" || q.Replicas != 1 || q.MaxLength != 4096 || q.MaxLengthBytes != 64<<20 {
		t.Fatalf("%+v", q)
	}
	if !reflect.DeepEqual(src.Layers, []string{"по умолчанию"}) {
		t.Fatalf("слои %v", src.Layers)
	}
	for _, f := range schema {
		if src.Leaf[f.path] != "по умолчанию" {
			t.Errorf("%s: %s", f.path, src.Leaf[f.path])
		}
	}
}

// Каталог по умолчанию — /etc/cryptochat; отсутствие файла там не ошибка.
func TestDefaultDir(t *testing.T) {
	var asked []string
	_, _, err := Load(envMap(nil), func(p string) ([]byte, error) {
		asked = append(asked, filepath.ToSlash(p))
		return nil, os.ErrNotExist
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0] != "/etc/cryptochat/server.yaml" {
		t.Fatalf("%v", asked)
	}
}

func TestOverrides(t *testing.T) {
	c, _ := mustLoad(t, t.TempDir(), map[string]string{
		"CHAT_LISTEN": ":1", "CHAT_DB_HOST": "h", "CHAT_DB_NAME": "n", "CHAT_DB_USER": "u",
		"CHAT_DB_PASSWORD_FILE": "/p", "CHAT_TLS_CERT": "/c", "CHAT_TLS_KEY": "/k", "CHAT_LOG_LEVEL": "debug",
	})
	if c.Listen != ":1" || c.Database.Host != "h" || c.Database.Name != "n" || c.Database.User != "u" ||
		c.Database.PasswordFile != "/p" || c.TLS.Cert != "/c" || c.TLS.Key != "/k" || c.LogLevel != "debug" {
		t.Fatalf("%+v", c)
	}
	if c.SlogLevel().String() != "DEBUG" {
		t.Fatal(c.SlogLevel())
	}
}

// Каждый параметр переопределяется своей переменной, и источник записывается.
func TestEveryVariable(t *testing.T) {
	env := map[string]string{
		"CHAT_LISTEN": "127.0.0.1:9000", "CHAT_HEALTH_ADDR": "localhost:9000", "CHAT_LOG_LEVEL": "warn",
		"CHAT_TLS_CERT": "/a/c", "CHAT_TLS_KEY": "/a/k", "CHAT_SECRETS_DIR": "/s", "CHAT_CERTS_OUT": "/o",
		"CHAT_SECRETS_OWNER": "1000", "CHAT_DB_HOST": "db:5433", "CHAT_DB_NAME": "n", "CHAT_DB_USER": "u",
		"CHAT_DB_PASSWORD_FILE": "/p", "CHAT_DB_STARTUP_TIMEOUT": "5s", "CHAT_BROKER_ADDRESSES": "a:1, b:2",
		"CHAT_BROKER_USER": "bu", "CHAT_BROKER_PASSWORD_FILE": "/bp", "CHAT_BROKER_QUEUE_TYPE": "classic",
		"CHAT_BROKER_QUEUE_REPLICAS": "1", "CHAT_BROKER_QUEUE_MAX_LENGTH": "10",
		"CHAT_BROKER_QUEUE_MAX_LENGTH_BYTES": "2097152", "CHAT_DELIVERY_ACK_TIMEOUT": "30s",
		"CHAT_DELIVERY_CHECK_INTERVAL": "500ms", "CHAT_DELIVERY_CLEANUP_INTERVAL": "200ms",
		"CHAT_DELIVERY_PUBLISH_TIMEOUT": "3s", "CHAT_SHUTDOWN_TIMEOUT": "5s",
	}
	if len(env) != len(schema) {
		t.Fatalf("в тесте %d переменных, в схеме %d параметров", len(env), len(schema))
	}
	c, src := mustLoad(t, t.TempDir(), env)
	want := Config{
		Listen: "127.0.0.1:9000", HealthAddr: "localhost:9000", LogLevel: "warn",
		TLS: TLS{Cert: "/a/c", Key: "/a/k"}, Secrets: Secrets{Dir: "/s", CertsOut: "/o", Owner: 1000},
		Database: Database{Host: "db:5433", Name: "n", User: "u", PasswordFile: "/p", StartupTimeout: 5 * time.Second},
		Broker: Broker{Addresses: []string{"a:1", "b:2"}, User: "bu", PasswordFile: "/bp",
			Queue: Queue{Type: "classic", Replicas: 1, MaxLength: 10, MaxLengthBytes: 2 << 20}},
		Delivery: Delivery{AckTimeout: 30 * time.Second, CheckInterval: 500 * time.Millisecond,
			CleanupInterval: 200 * time.Millisecond, PublishTimeout: 3 * time.Second},
		Shutdown: Shutdown{Timeout: 5 * time.Second},
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("получено %+v", c)
	}
	for _, f := range schema {
		if src.Leaf[f.path] != "переменная "+f.env {
			t.Errorf("%s: источник %q", f.path, src.Leaf[f.path])
		}
	}
	if !reflect.DeepEqual(src.Layers, []string{"по умолчанию", "окружение"}) {
		t.Fatalf("слои %v", src.Layers)
	}
}

func TestBadValues(t *testing.T) {
	cases := map[string]string{"CHAT_LOG_LEVEL": "громко", "CHAT_SECRETS_OWNER": "x"}
	for k, v := range cases {
		_, _, err := load(t, t.TempDir(), map[string]string{k: v})
		if err == nil || !strings.Contains(err.Error(), "переменная "+k) {
			t.Errorf("%s=%s: %v", k, v, err)
		}
	}
}

func TestBrokerDefaults(t *testing.T) {
	c, _ := mustLoad(t, t.TempDir(), nil)
	if !reflect.DeepEqual(c.Broker.Addresses, []string{"rabbitmq:5672"}) || c.Broker.User != "cryptochat" ||
		c.Broker.PasswordFile != "/secrets/rabbitmq_password" {
		t.Fatalf("%+v", c.Broker)
	}
	c, src := mustLoad(t, t.TempDir(), map[string]string{"CHAT_BROKER_HOST": "h:1", "CHAT_BROKER_USER": "u", "CHAT_BROKER_PASSWORD_FILE": "/p"})
	if !reflect.DeepEqual(c.Broker.Addresses, []string{"h:1"}) || c.Broker.User != "u" || c.Broker.PasswordFile != "/p" {
		t.Fatalf("%+v", c.Broker)
	}
	if src.Leaf["broker.addresses"] != "переменная CHAT_BROKER_HOST" {
		t.Fatal(src.Leaf["broker.addresses"])
	}
	_, _, err := load(t, t.TempDir(), map[string]string{"CHAT_BROKER_HOST": "h:1", "CHAT_BROKER_ADDRESSES": "a:1,b:2"})
	if err == nil || !strings.Contains(err.Error(), "CHAT_BROKER_HOST") || !strings.Contains(err.Error(), "CHAT_BROKER_ADDRESSES") {
		t.Fatalf("обе переменные адреса: %v", err)
	}
}

const baseYAML = `
listen: ":9443"
broker:
  addresses: [a:1, b:1, c:1]
  queue:
    max_length: 100
delivery:
  check_interval: 3s
`

const clusterYAML = `
broker:
  addresses: [d:1]
  queue:
    replicas: 3
delivery:
  check_interval: 4s
`

// Каждый слой накладывается поверх предыдущего; группы объединяются по ключам, списки заменяются целиком.
func TestLayers(t *testing.T) {
	dir := dirWith(t, map[string]string{"server.yaml": baseYAML, "server.cluster.yaml": clusterYAML})

	c, src := mustLoad(t, dir, nil)
	if c.Listen != ":9443" || c.Broker.Queue.MaxLength != 100 || c.Delivery.CheckInterval != 3*time.Second ||
		len(c.Broker.Addresses) != 3 || c.Broker.Queue.Replicas != 1 {
		t.Fatalf("базовый файл: %+v", c)
	}
	if src.Leaf["listen"] != "файл server.yaml" || src.Leaf["broker.queue.replicas"] != "по умолчанию" {
		t.Fatalf("источники: %v", src.Leaf)
	}

	c, src = mustLoad(t, dir, map[string]string{"CHAT_ENV": "cluster"})
	if !reflect.DeepEqual(c.Broker.Addresses, []string{"d:1"}) {
		t.Fatalf("список не заменён: %v", c.Broker.Addresses)
	}
	// Группа broker.queue объединена: max_length из базового файла, replicas из трансформации.
	if c.Broker.Queue.MaxLength != 100 || c.Broker.Queue.Replicas != 3 || c.Broker.Queue.Type != "quorum" {
		t.Fatalf("группа: %+v", c.Broker.Queue)
	}
	if c.Delivery.CheckInterval != 4*time.Second || c.Listen != ":9443" {
		t.Fatalf("трансформация: %+v", c)
	}
	if src.Leaf["broker.queue.replicas"] != "файл server.cluster.yaml" || src.Leaf["broker.queue.max_length"] != "файл server.yaml" ||
		src.Leaf["broker.queue.type"] != "по умолчанию" {
		t.Fatalf("источники: %v", src.Leaf)
	}
	wantLayers := []string{"по умолчанию", "файл " + filepath.Join(dir, "server.yaml"), "файл " + filepath.Join(dir, "server.cluster.yaml")}
	if !reflect.DeepEqual(src.Layers, wantLayers) {
		t.Fatalf("слои %v", src.Layers)
	}

	c, src = mustLoad(t, dir, map[string]string{"CHAT_ENV": "cluster", "CHAT_DELIVERY_CHECK_INTERVAL": "5s", "CHAT_LISTEN": ""})
	if c.Delivery.CheckInterval != 5*time.Second || src.Leaf["delivery.check_interval"] != "переменная CHAT_DELIVERY_CHECK_INTERVAL" {
		t.Fatalf("окружение: %v", c.Delivery.CheckInterval)
	}
	// Пустая переменная не переопределяет.
	if c.Listen != ":9443" || src.Leaf["listen"] != "файл server.yaml" {
		t.Fatalf("пустая переменная: %q", c.Listen)
	}
	if src.Layers[len(src.Layers)-1] != "окружение" {
		t.Fatalf("слои %v", src.Layers)
	}
}

func TestFileProblems(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		env   map[string]string
		want  []string
	}{
		{"нет трансформации", nil, map[string]string{"CHAT_ENV": "cluster"}, []string{"CHAT_ENV=cluster", "server.cluster.yaml", "нет"}},
		{"неверное имя варианта", nil, map[string]string{"CHAT_ENV": "../x"}, []string{"CHAT_ENV"}},
		{"неизвестный ключ", map[string]string{"server.yaml": "listen: ':1'\nport: 1\n"}, nil, []string{"файл server.yaml", "неизвестный параметр port"}},
		{"неизвестный ключ в трансформации", map[string]string{"server.cluster.yaml": "broker:\n  queue:\n    replica: 3\n"},
			map[string]string{"CHAT_ENV": "cluster"}, []string{"файл server.cluster.yaml", "неизвестный параметр broker.queue.replica"}},
		{"пароль базы в файле", map[string]string{"server.yaml": "database:\n  password: x\n"}, nil, []string{"неизвестный параметр database.password"}},
		{"пароль брокера в файле", map[string]string{"server.yaml": "broker:\n  password: x\n"}, nil, []string{"неизвестный параметр broker.password"}},
		{"null", map[string]string{"server.yaml": "listen:\n"}, nil, []string{"listen (файл server.yaml)", "не задано"}},
		{"null группы", map[string]string{"server.yaml": "broker:\n"}, nil, []string{"broker (файл server.yaml)"}},
		{"строка вместо числа", map[string]string{"server.yaml": "broker:\n  queue:\n    max_length: много\n"}, nil,
			[]string{"broker.queue.max_length (файл server.yaml)", "целое"}},
		{"неверная длительность", map[string]string{"server.yaml": "delivery:\n  ack_timeout: 60\n"}, nil,
			[]string{"delivery.ack_timeout (файл server.yaml)", "длительность"}},
		{"скаляр вместо группы", map[string]string{"server.yaml": "broker: rabbitmq\n"}, nil, []string{"broker (файл server.yaml)", "группа"}},
		{"группа вместо скаляра", map[string]string{"server.yaml": "listen:\n  a: 1\n"}, nil, []string{"listen (файл server.yaml)"}},
		{"скаляр вместо списка", map[string]string{"server.yaml": "broker:\n  addresses: a:1\n"}, nil,
			[]string{"broker.addresses (файл server.yaml)", "список"}},
		{"повтор ключа", map[string]string{"server.yaml": "listen: ':1'\nlisten: ':2'\n"}, nil, []string{"дважды"}},
		{"неверный YAML", map[string]string{"server.yaml": "listen: [\n"}, nil, []string{"файл server.yaml"}},
		{"не набор параметров", map[string]string{"server.yaml": "- a\n"}, nil, []string{"файл server.yaml"}},
		{"неверное число в окружении", nil, map[string]string{"CHAT_BROKER_QUEUE_MAX_LENGTH": "x"},
			[]string{"broker.queue.max_length (переменная CHAT_BROKER_QUEUE_MAX_LENGTH)", "целое"}},
		{"пароль базы в окружении", nil, map[string]string{"CHAT_DB_PASSWORD": "секрет-из-окружения"},
			[]string{"CHAT_DB_PASSWORD не поддерживается", "database.password_file"}},
		{"пароль брокера в окружении", nil, map[string]string{"CHAT_BROKER_PASSWORD": "секрет-из-окружения"},
			[]string{"CHAT_BROKER_PASSWORD не поддерживается", "broker.password_file"}},
		{"classic с репликами", map[string]string{"server.yaml": "broker:\n  queue:\n    type: classic\n    replicas: 3\n"}, nil,
			[]string{"broker.queue.replicas (файл server.yaml)", "classic"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := load(t, dirWith(t, c.files), c.env)
			if err == nil {
				t.Fatal("ошибки нет")
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("в %q нет %q", err, w)
				}
			}
			if strings.Contains(err.Error(), "секрет-из-окружения") {
				t.Errorf("ошибка содержит пароль: %v", err)
			}
		})
	}
}

// Пустой и отсутствующий базовый файл не ошибка.
func TestEmptyFiles(t *testing.T) {
	c, src := mustLoad(t, dirWith(t, map[string]string{"server.yaml": "# только комментарий\n"}), nil)
	if !reflect.DeepEqual(c, Default()) || len(src.Layers) != 2 {
		t.Fatalf("%+v %v", c, src.Layers)
	}
}

// Каждая граница из схемы: значение чуть меньше и чуть больше допустимого даёт ошибку с путём и слоем.
func TestBounds(t *testing.T) {
	cases := []struct{ env, value, path string }{
		{"CHAT_LISTEN", "8443", "listen"},
		{"CHAT_LISTEN", ":70000", "listen"},
		{"CHAT_HEALTH_ADDR", "localhost", "health_addr"},
		{"CHAT_HEALTH_ADDR", "localhost:-1", "health_addr"},
		{"CHAT_LOG_LEVEL", "trace", "log_level"},
		{"CHAT_SECRETS_OWNER", "-1", "secrets.owner"},
		{"CHAT_SECRETS_OWNER", "2147483648", "secrets.owner"},
		{"CHAT_DB_STARTUP_TIMEOUT", "999ms", "database.startup_timeout"},
		{"CHAT_DB_STARTUP_TIMEOUT", "10m1s", "database.startup_timeout"},
		{"CHAT_BROKER_ADDRESSES", "a:1,,b:1", "broker.addresses"},
		{"CHAT_BROKER_ADDRESSES", "a:1,a:1", "broker.addresses"},
		{"CHAT_BROKER_ADDRESSES", "a", "broker.addresses"},
		{"CHAT_BROKER_ADDRESSES", "a:1,a:2,a:3,a:4,a:5,a:6,a:7,a:8,a:9,a:10", "broker.addresses"},
		{"CHAT_BROKER_QUEUE_TYPE", "stream", "broker.queue.type"},
		{"CHAT_BROKER_QUEUE_REPLICAS", "0", "broker.queue.replicas"},
		{"CHAT_BROKER_QUEUE_REPLICAS", "10", "broker.queue.replicas"},
		{"CHAT_BROKER_QUEUE_MAX_LENGTH", "0", "broker.queue.max_length"},
		{"CHAT_BROKER_QUEUE_MAX_LENGTH", "1000001", "broker.queue.max_length"},
		{"CHAT_BROKER_QUEUE_MAX_LENGTH_BYTES", "1048575", "broker.queue.max_length_bytes"},
		{"CHAT_BROKER_QUEUE_MAX_LENGTH_BYTES", "1073741825", "broker.queue.max_length_bytes"},
		{"CHAT_DELIVERY_ACK_TIMEOUT", "999ms", "delivery.ack_timeout"},
		{"CHAT_DELIVERY_ACK_TIMEOUT", "11m", "delivery.ack_timeout"},
		{"CHAT_DELIVERY_CHECK_INTERVAL", "99ms", "delivery.check_interval"},
		{"CHAT_DELIVERY_CHECK_INTERVAL", "61s", "delivery.check_interval"},
		{"CHAT_DELIVERY_CLEANUP_INTERVAL", "99ms", "delivery.cleanup_interval"},
		{"CHAT_DELIVERY_CLEANUP_INTERVAL", "61s", "delivery.cleanup_interval"},
		{"CHAT_DELIVERY_PUBLISH_TIMEOUT", "999ms", "delivery.publish_timeout"},
		{"CHAT_DELIVERY_PUBLISH_TIMEOUT", "61s", "delivery.publish_timeout"},
		{"CHAT_SHUTDOWN_TIMEOUT", "999ms", "shutdown.timeout"},
		{"CHAT_SHUTDOWN_TIMEOUT", "12s", "shutdown.timeout"},
	}
	for _, c := range cases {
		_, _, err := load(t, t.TempDir(), map[string]string{c.env: c.value})
		want := c.path + " (переменная " + c.env + ")"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s=%s: %v", c.env, c.value, err)
		}
	}
	// Пустые строковые параметры возможны только из файла: пустая переменная не переопределяет.
	for _, path := range []string{"tls.cert", "tls.key", "secrets.dir", "secrets.certs_out", "database.host", "database.name",
		"database.user", "database.password_file", "broker.user", "broker.password_file"} {
		group, key, _ := strings.Cut(path, ".")
		body := group + ":\n  " + key + ": ''\n"
		_, _, err := load(t, dirWith(t, map[string]string{"server.yaml": body}), nil)
		if err == nil || !strings.Contains(err.Error(), path+" (файл server.yaml)") {
			t.Errorf("%s пустой: %v", path, err)
		}
	}
	// Границы включительно.
	edges := map[string]string{
		"CHAT_LISTEN": ":0", "CHAT_SECRETS_OWNER": "0", "CHAT_DB_STARTUP_TIMEOUT": "10m", "CHAT_BROKER_QUEUE_REPLICAS": "9",
		"CHAT_BROKER_QUEUE_MAX_LENGTH": "1000000", "CHAT_BROKER_QUEUE_MAX_LENGTH_BYTES": "1048576",
		"CHAT_DELIVERY_CHECK_INTERVAL": "100ms", "CHAT_DELIVERY_PUBLISH_TIMEOUT": "1m", "CHAT_SHUTDOWN_TIMEOUT": "11s",
		"CHAT_BROKER_ADDRESSES": "a:1,a:2,a:3,a:4,a:5,a:6,a:7,a:8,a:9",
	}
	if _, _, err := load(t, t.TempDir(), edges); err != nil {
		t.Fatalf("границы: %v", err)
	}
}

// Печать содержит пути к секретам, но не их содержимое, и источник каждого параметра.
func TestPrint(t *testing.T) {
	const secret = "очень-секретный-пароль"
	secrets := dirWith(t, map[string]string{"db": secret, "mq": secret})
	dir := dirWith(t, map[string]string{"server.yaml": baseYAML, "server.cluster.yaml": clusterYAML})
	c, src := mustLoad(t, dir, map[string]string{
		"CHAT_ENV":                  "cluster",
		"CHAT_DB_PASSWORD_FILE":     filepath.Join(secrets, "db"),
		"CHAT_BROKER_PASSWORD_FILE": filepath.Join(secrets, "mq"),
	})
	var out bytes.Buffer
	if err := Print(&out, c, src); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) != len(schema)+1 || !strings.HasPrefix(lines[0], "слои: по умолчанию, файл ") || !strings.HasSuffix(lines[0], ", окружение") {
		t.Fatalf("%s", text)
	}
	for _, want := range []string{
		"listen = :9443  (файл server.yaml)",
		"broker.addresses = d:1  (файл server.cluster.yaml)",
		"broker.queue.replicas = 3  (файл server.cluster.yaml)",
		"broker.queue.type = quorum  (по умолчанию)",
		"delivery.check_interval = 4s  (файл server.cluster.yaml)",
		"database.password_file = " + filepath.Join(secrets, "db") + "  (переменная CHAT_DB_PASSWORD_FILE)",
		"shutdown.timeout = 10s  (по умолчанию)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("нет строки %q", want)
		}
	}
	if strings.Contains(text, secret) {
		t.Fatal("печать содержит пароль")
	}
}
