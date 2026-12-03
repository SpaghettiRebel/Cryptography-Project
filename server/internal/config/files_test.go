package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// configsDir — файлы конфигурации, которые входят в образ сервера.
var configsDir = filepath.Join("..", "..", "configs")

// Базовый файл повторяет значения по умолчанию, поэтому код и файл не расходятся.
func TestBaseFileEqualsDefault(t *testing.T) {
	c, src := mustLoad(t, configsDir, nil)
	if !reflect.DeepEqual(c, Default()) {
		t.Fatalf("server.yaml отличается от значений по умолчанию:\n%+v\n%+v", c, Default())
	}
	for _, f := range schema {
		if src.Leaf[f.path] != "файл server.yaml" {
			t.Errorf("%s не задан в server.yaml", f.path)
		}
	}
}

// Кластерная трансформация меняет только адреса брокера и число реплик.
func TestClusterTransform(t *testing.T) {
	c, src := mustLoad(t, configsDir, map[string]string{"CHAT_ENV": "cluster"})
	want := Default()
	want.Broker.Addresses = []string{"rabbitmq:5672", "rabbitmq-2:5672", "rabbitmq-3:5672"}
	want.Broker.Queue.Replicas = 3
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("%+v", c)
	}
	for _, f := range schema {
		wantSrc := "файл server.yaml"
		if f.path == "broker.addresses" || f.path == "broker.queue.replicas" {
			wantSrc = "файл server.cluster.yaml"
		}
		if src.Leaf[f.path] != wantSrc {
			t.Errorf("%s: %s", f.path, src.Leaf[f.path])
		}
	}
	if _, err := os.Stat(filepath.Join(configsDir, "server.cluster.yaml")); err != nil {
		t.Fatal(err)
	}
}
