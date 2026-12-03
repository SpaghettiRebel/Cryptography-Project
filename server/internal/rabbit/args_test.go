package rabbit

import (
	"reflect"
	"testing"

	amqp "github.com/rabbitmq/amqp091-go"
)

func TestQueueArgs(t *testing.T) {
	cases := []struct {
		name   string
		limits Limits
		want   amqp.Table
	}{
		{"по умолчанию кворумная с одной репликой", Limits{}, amqp.Table{
			"x-queue-type": "quorum", "x-quorum-initial-group-size": int64(1), "x-delivery-limit": int64(-1),
			"x-max-length": int64(4096), "x-max-length-bytes": int64(64 << 20), "x-overflow": "reject-publish",
		}},
		{"кворумная с тремя репликами", Limits{QueueType: "quorum", Replicas: 3, MaxLength: 10, MaxLengthBytes: 1 << 20}, amqp.Table{
			"x-queue-type": "quorum", "x-quorum-initial-group-size": int64(3), "x-delivery-limit": int64(-1),
			"x-max-length": int64(10), "x-max-length-bytes": int64(1 << 20), "x-overflow": "reject-publish",
		}},
		// Классическая очередь — ровно прежние аргументы, без x-queue-type.
		{"классическая", Limits{QueueType: "classic", Replicas: 1}, amqp.Table{
			"x-max-length": int64(4096), "x-max-length-bytes": int64(64 << 20), "x-overflow": "reject-publish",
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := queueArgs(c.limits); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("получено %v, ожидалось %v", got, c.want)
			}
		})
	}
}
