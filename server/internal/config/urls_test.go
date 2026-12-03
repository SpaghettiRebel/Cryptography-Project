package config

import (
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestDatabaseURL(t *testing.T) {
	c := Default()
	const password = "па/роль:secret@"
	dsn, err := c.DatabaseURL(func(string) ([]byte, error) { return []byte(password + "\n"), nil })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(dsn, "postgres://cryptochat:") || !strings.HasSuffix(dsn, "@postgres/cryptochat?sslmode=disable") {
		t.Fatalf("%s", dsn)
	}
	if strings.Contains(dsn, "\n") {
		t.Fatal("перевод строки не обрезан")
	}
	_, err = c.DatabaseURL(func(string) ([]byte, error) {
		return nil, &os.PathError{Op: "open", Path: "x", Err: os.ErrNotExist}
	})
	if err == nil || !strings.Contains(err.Error(), "/secrets/db_password") {
		t.Fatalf("нет файла: %v", err)
	}
	_, err = c.DatabaseURL(func(string) ([]byte, error) { return []byte(" \n"), nil })
	if err == nil || !strings.Contains(err.Error(), "пуст") {
		t.Fatalf("пустой файл: %v", err)
	}
}

func TestBrokerURLs(t *testing.T) {
	c := Default()
	c.Broker.Addresses = []string{"rabbitmq:5672", "rabbitmq-2:5672", "rabbitmq-3:5672"}
	const password = "па/роль:secret@?#%"
	reads := 0
	raws, err := c.BrokerURLs(func(string) ([]byte, error) { reads++; return []byte(password + "\n"), nil })
	if err != nil {
		t.Fatal(err)
	}
	if reads != 1 || len(raws) != 3 {
		t.Fatalf("чтений %d, адресов %d", reads, len(raws))
	}
	for i, raw := range raws {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := u.User.Password()
		if u.Scheme != "amqp" || u.Host != c.Broker.Addresses[i] || u.User.Username() != "cryptochat" || got != password || u.Path != "/" {
			t.Fatalf("%s", raw)
		}
	}
	_, err = c.BrokerURLs(func(string) ([]byte, error) {
		return nil, &os.PathError{Op: "open", Path: "x", Err: os.ErrNotExist}
	})
	if err == nil || !strings.Contains(err.Error(), "/secrets/rabbitmq_password") {
		t.Fatalf("нет файла: %v", err)
	}
	_, err = c.BrokerURLs(func(string) ([]byte, error) { return []byte(" \n"), nil })
	if err == nil {
		t.Fatal("пустой файл")
	}
	// Ошибка чтения не содержит содержимого файла, даже если источник ошибки его вернул.
	_, err = c.BrokerURLs(func(string) ([]byte, error) {
		return []byte(password), &os.PathError{Op: "read", Path: "x", Err: os.ErrPermission}
	})
	if err == nil || strings.Contains(err.Error(), password) {
		t.Fatalf("ошибка чтения: %v", err)
	}
}
