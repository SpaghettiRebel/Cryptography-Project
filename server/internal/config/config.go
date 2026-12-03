// Пакет config собирает параметры сервера из слоёв: значения по умолчанию, базовый файл server.yaml,
// файл варианта развёртывания server.<CHAT_ENV>.yaml и переменные окружения CHAT_*. Пароли задаются только
// путями к файлам; содержимое этих файлов пакет читает лишь при построении адресов подключения.
package config

import (
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"time"
)

// Типы очередей чата.
const (
	QueueQuorum  = "quorum"
	QueueClassic = "classic"
)

// Config — итоговые параметры сервера.
type Config struct {
	Listen     string
	HealthAddr string
	LogLevel   string
	TLS        TLS
	Secrets    Secrets
	Database   Database
	Broker     Broker
	Delivery   Delivery
	Shutdown   Shutdown
}

// TLS — пути к сертификату и ключу сервера.
type TLS struct {
	Cert string
	Key  string
}

// Secrets — параметры команды init.
type Secrets struct {
	Dir      string
	CertsOut string
	Owner    int
}

// Database — подключение к Postgres.
type Database struct {
	Host           string
	Name           string
	User           string
	PasswordFile   string
	StartupTimeout time.Duration
}

// Broker — подключение к RabbitMQ и параметры очередей чата.
type Broker struct {
	Addresses    []string
	User         string
	PasswordFile string
	Queue        Queue
}

// Queue — тип, число реплик и пределы очереди чата.
type Queue struct {
	Type           string
	Replicas       int
	MaxLength      int64
	MaxLengthBytes int64
}

// Delivery — сроки сервиса доставки.
type Delivery struct {
	AckTimeout      time.Duration
	CheckInterval   time.Duration
	CleanupInterval time.Duration
	PublishTimeout  time.Duration
}

// Shutdown — предел плавной остановки сетевого сервера.
type Shutdown struct {
	Timeout time.Duration
}

// Default возвращает значения по умолчанию; они равны прежнему поведению сервера в Compose.
func Default() Config {
	return Config{
		Listen:     ":8443",
		HealthAddr: "localhost:8443",
		LogLevel:   "info",
		TLS:        TLS{Cert: "/secrets/server.crt", Key: "/secrets/server.key"},
		Secrets:    Secrets{Dir: "/secrets", CertsOut: "/certs", Owner: 65532},
		Database: Database{
			Host: "postgres", Name: "cryptochat", User: "cryptochat",
			PasswordFile: "/secrets/db_password", StartupTimeout: 60 * time.Second,
		},
		Broker: Broker{
			Addresses:    []string{"rabbitmq:5672"},
			User:         "cryptochat",
			PasswordFile: "/secrets/rabbitmq_password",
			Queue:        Queue{Type: QueueQuorum, Replicas: 1, MaxLength: 4096, MaxLengthBytes: 64 << 20},
		},
		Delivery: Delivery{
			AckTimeout: 60 * time.Second, CheckInterval: 2 * time.Second,
			CleanupInterval: time.Second, PublishTimeout: 5 * time.Second,
		},
		Shutdown: Shutdown{Timeout: 10 * time.Second},
	}
}

// SlogLevel возвращает уровень журнала. Значение уже проверено Validate.
func (c Config) SlogLevel() slog.Level {
	var level slog.Level
	_ = level.UnmarshalText([]byte(c.LogLevel))
	return level
}

// Validate проверяет границы всех параметров.
func (c Config) Validate() error {
	return c.validate(Sources{})
}

func (c Config) validate(src Sources) error {
	for _, f := range schema {
		if err := f.check(&c); err != nil {
			return fmt.Errorf("config: %s%s: %s", f.path, src.suffix(f.path), err)
		}
	}
	if c.Broker.Queue.Type == QueueClassic && c.Broker.Queue.Replicas != 1 {
		return fmt.Errorf("config: broker.queue.replicas%s: при типе classic допустимо только 1",
			src.suffix("broker.queue.replicas"))
	}
	return nil
}

// Правила проверки значений.

func nonEmpty(s string) error {
	if s == "" {
		return errorText("значение не может быть пустым")
	}
	return nil
}

func address(s string) error {
	_, port, err := net.SplitHostPort(s)
	if err != nil {
		return errorText("ожидается адрес вида host:port")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		return errorText("порт должен быть числом от 0 до 65535")
	}
	return nil
}

func oneOf(values ...string) func(string) error {
	return func(s string) error {
		for _, v := range values {
			if s == v {
				return nil
			}
		}
		return fmt.Errorf("допустимо одно из %v", values)
	}
}

func intRange(lo, hi int64) func(int64) error {
	return func(v int64) error {
		if v < lo || v > hi {
			return fmt.Errorf("допустимо от %d до %d", lo, hi)
		}
		return nil
	}
}

func durationRange(lo, hi time.Duration) func(time.Duration) error {
	return func(v time.Duration) error {
		if v < lo || v > hi {
			return fmt.Errorf("допустимо от %v до %v", lo, hi)
		}
		return nil
	}
}

func addressList(list []string) error {
	if len(list) < 1 || len(list) > 9 {
		return errorText("допустимо от 1 до 9 адресов")
	}
	seen := map[string]bool{}
	for _, a := range list {
		if a == "" {
			return errorText("адрес не может быть пустым")
		}
		if err := address(a); err != nil {
			return err
		}
		if seen[a] {
			return errorText("адреса не должны повторяться")
		}
		seen[a] = true
	}
	return nil
}

type errorText string

func (e errorText) Error() string { return string(e) }
