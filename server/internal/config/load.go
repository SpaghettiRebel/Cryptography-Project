package config

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	// DefaultDir — каталог файлов конфигурации в образе сервера.
	DefaultDir = "/etc/cryptochat"
	baseFile   = "server.yaml"
	sourceDflt = "по умолчанию"
	layerEnv   = "окружение"
)

// field — лист схемы: путь в файле, переменная окружения, место в Config и правило проверки.
type field struct {
	path string
	env  string
	ptr  func(*Config) any
	rule any
}

// schema перечисляет все параметры в порядке печати.
var schema = []field{
	{"listen", "CHAT_LISTEN", func(c *Config) any { return &c.Listen }, address},
	{"health_addr", "CHAT_HEALTH_ADDR", func(c *Config) any { return &c.HealthAddr }, address},
	{"log_level", "CHAT_LOG_LEVEL", func(c *Config) any { return &c.LogLevel }, oneOf("debug", "info", "warn", "error")},
	{"tls.cert", "CHAT_TLS_CERT", func(c *Config) any { return &c.TLS.Cert }, nonEmpty},
	{"tls.key", "CHAT_TLS_KEY", func(c *Config) any { return &c.TLS.Key }, nonEmpty},
	{"secrets.dir", "CHAT_SECRETS_DIR", func(c *Config) any { return &c.Secrets.Dir }, nonEmpty},
	{"secrets.certs_out", "CHAT_CERTS_OUT", func(c *Config) any { return &c.Secrets.CertsOut }, nonEmpty},
	{"secrets.owner", "CHAT_SECRETS_OWNER", func(c *Config) any { return &c.Secrets.Owner }, intRange(0, 2147483647)},
	{"database.host", "CHAT_DB_HOST", func(c *Config) any { return &c.Database.Host }, nonEmpty},
	{"database.name", "CHAT_DB_NAME", func(c *Config) any { return &c.Database.Name }, nonEmpty},
	{"database.user", "CHAT_DB_USER", func(c *Config) any { return &c.Database.User }, nonEmpty},
	{"database.password_file", "CHAT_DB_PASSWORD_FILE", func(c *Config) any { return &c.Database.PasswordFile }, nonEmpty},
	{"database.startup_timeout", "CHAT_DB_STARTUP_TIMEOUT", func(c *Config) any { return &c.Database.StartupTimeout },
		durationRange(time.Second, 10*time.Minute)},
	{"broker.addresses", "CHAT_BROKER_ADDRESSES", func(c *Config) any { return &c.Broker.Addresses }, addressList},
	{"broker.user", "CHAT_BROKER_USER", func(c *Config) any { return &c.Broker.User }, nonEmpty},
	{"broker.password_file", "CHAT_BROKER_PASSWORD_FILE", func(c *Config) any { return &c.Broker.PasswordFile }, nonEmpty},
	{"broker.queue.type", "CHAT_BROKER_QUEUE_TYPE", func(c *Config) any { return &c.Broker.Queue.Type }, oneOf(QueueQuorum, QueueClassic)},
	{"broker.queue.replicas", "CHAT_BROKER_QUEUE_REPLICAS", func(c *Config) any { return &c.Broker.Queue.Replicas }, intRange(1, 9)},
	{"broker.queue.max_length", "CHAT_BROKER_QUEUE_MAX_LENGTH", func(c *Config) any { return &c.Broker.Queue.MaxLength },
		intRange(1, 1_000_000)},
	{"broker.queue.max_length_bytes", "CHAT_BROKER_QUEUE_MAX_LENGTH_BYTES", func(c *Config) any { return &c.Broker.Queue.MaxLengthBytes },
		intRange(1<<20, 1<<30)},
	{"delivery.ack_timeout", "CHAT_DELIVERY_ACK_TIMEOUT", func(c *Config) any { return &c.Delivery.AckTimeout },
		durationRange(time.Second, 10*time.Minute)},
	{"delivery.check_interval", "CHAT_DELIVERY_CHECK_INTERVAL", func(c *Config) any { return &c.Delivery.CheckInterval },
		durationRange(100*time.Millisecond, time.Minute)},
	{"delivery.cleanup_interval", "CHAT_DELIVERY_CLEANUP_INTERVAL", func(c *Config) any { return &c.Delivery.CleanupInterval },
		durationRange(100*time.Millisecond, time.Minute)},
	{"delivery.publish_timeout", "CHAT_DELIVERY_PUBLISH_TIMEOUT", func(c *Config) any { return &c.Delivery.PublishTimeout },
		durationRange(time.Second, time.Minute)},
	{"shutdown.timeout", "CHAT_SHUTDOWN_TIMEOUT", func(c *Config) any { return &c.Shutdown.Timeout },
		durationRange(time.Second, 11*time.Second)},
}

// Переменные выбора слоёв и запрещённые переменные.
const (
	envConfigDir  = "CHAT_CONFIG_DIR"
	envVariant    = "CHAT_ENV"
	envBrokerHost = "CHAT_BROKER_HOST"
)

var forbiddenEnv = []struct{ name, file string }{
	{"CHAT_DB_PASSWORD", "database.password_file"},
	{"CHAT_BROKER_PASSWORD", "broker.password_file"},
}

var variantName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func (f field) check(c *Config) error {
	switch p := f.ptr(c).(type) {
	case *string:
		return f.rule.(func(string) error)(*p)
	case *int:
		return f.rule.(func(int64) error)(int64(*p))
	case *int64:
		return f.rule.(func(int64) error)(*p)
	case *time.Duration:
		return f.rule.(func(time.Duration) error)(*p)
	case *[]string:
		return f.rule.(func([]string) error)(*p)
	}
	panic("config: неизвестный вид параметра " + f.path)
}

// Sources хранит применённые слои и источник каждого параметра.
type Sources struct {
	Layers []string
	Leaf   map[string]string
}

func (s Sources) suffix(path string) string {
	if src, ok := s.Leaf[path]; ok {
		return " (" + src + ")"
	}
	return ""
}

// Load собирает конфигурацию. getenv и readFile передаются явно, чтобы тесты не зависели от окружения
// процесса.
func Load(getenv func(string) string, readFile func(string) ([]byte, error)) (Config, Sources, error) {
	for _, f := range forbiddenEnv {
		if getenv(f.name) != "" {
			return Config{}, Sources{}, fmt.Errorf("config: %s не поддерживается: пароль задаётся только файлом %s", f.name, f.file)
		}
	}
	cfg := Default()
	src := Sources{Layers: []string{sourceDflt}, Leaf: map[string]string{}}
	for _, f := range schema {
		src.Leaf[f.path] = sourceDflt
	}

	dir := getenv(envConfigDir)
	if dir == "" {
		dir = DefaultDir
	}
	basePath := filepath.Join(dir, baseFile)
	data, err := readFile(basePath)
	switch {
	case err == nil:
		if err := applyFile(&cfg, &src, baseFile, data); err != nil {
			return Config{}, Sources{}, err
		}
		src.Layers = append(src.Layers, "файл "+basePath)
	case errors.Is(err, fs.ErrNotExist):
		// Без базового файла действуют значения по умолчанию.
	default:
		return Config{}, Sources{}, fmt.Errorf("config: файл %s не прочитан: %w", basePath, cause(err))
	}

	if variant := getenv(envVariant); variant != "" {
		if !variantName.MatchString(variant) {
			return Config{}, Sources{}, fmt.Errorf("config: %s: допустимы только латинские буквы, цифры, - и _", envVariant)
		}
		name := "server." + variant + ".yaml"
		path := filepath.Join(dir, name)
		data, err := readFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			return Config{}, Sources{}, fmt.Errorf("config: %s=%s, но файла %s нет", envVariant, variant, path)
		}
		if err != nil {
			return Config{}, Sources{}, fmt.Errorf("config: файл %s не прочитан: %w", path, cause(err))
		}
		if err := applyFile(&cfg, &src, name, data); err != nil {
			return Config{}, Sources{}, err
		}
		src.Layers = append(src.Layers, "файл "+path)
	}

	applied, err := applyEnv(&cfg, &src, getenv)
	if err != nil {
		return Config{}, Sources{}, err
	}
	if applied {
		src.Layers = append(src.Layers, layerEnv)
	}
	if err := cfg.validate(src); err != nil {
		return Config{}, Sources{}, err
	}
	return cfg, src, nil
}

func applyEnv(cfg *Config, src *Sources, getenv func(string) string) (bool, error) {
	applied := false
	if host := getenv(envBrokerHost); host != "" {
		if getenv("CHAT_BROKER_ADDRESSES") != "" {
			return false, fmt.Errorf("config: заданы и %s, и CHAT_BROKER_ADDRESSES", envBrokerHost)
		}
		cfg.Broker.Addresses = []string{host}
		src.Leaf["broker.addresses"] = "переменная " + envBrokerHost
		applied = true
	}
	for _, f := range schema {
		raw := getenv(f.env)
		if raw == "" {
			continue
		}
		source := "переменная " + f.env
		if err := setString(f, cfg, raw); err != nil {
			return false, fmt.Errorf("config: %s (%s): %w", f.path, source, err)
		}
		src.Leaf[f.path] = source
		applied = true
	}
	return applied, nil
}

// setString разбирает значение переменной окружения; список задаётся через запятую.
func setString(f field, cfg *Config, raw string) error {
	switch p := f.ptr(cfg).(type) {
	case *string:
		*p = raw
	case *int:
		v, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			return errorText("ожидается целое число")
		}
		*p = v
	case *int64:
		v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil {
			return errorText("ожидается целое число")
		}
		*p = v
	case *time.Duration:
		v, err := time.ParseDuration(strings.TrimSpace(raw))
		if err != nil {
			return errorText("ожидается длительность, например 5s или 2m")
		}
		*p = v
	case *[]string:
		parts := strings.Split(raw, ",")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		*p = parts
	}
	return nil
}

func applyFile(cfg *Config, src *Sources, name string, data []byte) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("config: файл %s: неверный YAML", name)
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return nil // пустой файл ничего не меняет
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("config: файл %s: ожидается набор параметров", name)
	}
	return applyMapping(cfg, src, "файл "+name, "", root)
}

func applyMapping(cfg *Config, src *Sources, source, prefix string, node *yaml.Node) error {
	seen := map[string]bool{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i].Value, node.Content[i+1]
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		if seen[key] {
			return fmt.Errorf("config: %s: параметр %s задан дважды", source, path)
		}
		seen[key] = true
		if value.Kind == yaml.ScalarNode && value.Tag == "!!null" {
			return fmt.Errorf("config: %s (%s): значение не задано", path, source)
		}
		if f, ok := leaf(path); ok {
			if err := setNode(f, cfg, value); err != nil {
				return fmt.Errorf("config: %s (%s): %w", path, source, err)
			}
			src.Leaf[path] = source
			continue
		}
		if !isGroup(path) {
			return fmt.Errorf("config: %s: неизвестный параметр %s", source, path)
		}
		if value.Kind != yaml.MappingNode {
			return fmt.Errorf("config: %s (%s): ожидается группа параметров", path, source)
		}
		if err := applyMapping(cfg, src, source, path, value); err != nil {
			return err
		}
	}
	return nil
}

func setNode(f field, cfg *Config, value *yaml.Node) error {
	if list, ok := f.ptr(cfg).(*[]string); ok {
		if value.Kind != yaml.SequenceNode {
			return errorText("ожидается список")
		}
		items := make([]string, 0, len(value.Content))
		for _, item := range value.Content {
			if item.Kind != yaml.ScalarNode || item.Tag == "!!null" {
				return errorText("элементы списка должны быть строками")
			}
			items = append(items, item.Value)
		}
		*list = items
		return nil
	}
	if value.Kind != yaml.ScalarNode {
		return errorText("ожидается одно значение")
	}
	return setString(f, cfg, value.Value)
}

func leaf(path string) (field, bool) {
	for _, f := range schema {
		if f.path == path {
			return f, true
		}
	}
	return field{}, false
}

func isGroup(path string) bool {
	for _, f := range schema {
		if strings.HasPrefix(f.path, path+".") {
			return true
		}
	}
	return false
}
