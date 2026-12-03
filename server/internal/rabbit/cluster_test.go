package rabbit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"cryptochat/server/internal/delivery"
)

func uniqueQueue(t *testing.T, prefix string) string {
	t.Helper()
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	return prefix + hex.EncodeToString(raw)
}

// dropQueue удаляет очередь отдельным соединением в конце проверки.
func dropQueue(t *testing.T, raw, queue string) {
	t.Helper()
	t.Cleanup(func() {
		conn, err := amqp.Dial(raw)
		if err != nil {
			return
		}
		defer conn.Close()
		if ch, err := conn.Channel(); err == nil {
			_, _ = ch.QueueDelete(queue, false, false, false)
		}
	})
}

func passwordOf(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		if p, ok := u.User.Password(); ok {
			return p
		}
	}
	return "test"
}

func checkNoSecrets(t *testing.T, logged, raw string) {
	t.Helper()
	if strings.Contains(logged, "amqp://") || strings.Contains(logged, ":"+passwordOf(raw)+"@") ||
		strings.Contains(logged, targetOf(t, raw)) {
		t.Errorf("в журнале адрес или пароль: %s", logged)
	}
}

// Неподтверждённый фрагмент кворумной очереди не теряется после 25 закрытий потребителя: предел повторных
// доставок брокера (по умолчанию 20) снят. Сервер возвращает фрагменты именно закрытием канала потребителя.
func TestQuorumRedeliveryWithoutLimit(t *testing.T) {
	raw := brokerURL(t)
	b := running(t, []string{raw}, nil, Limits{QueueType: QueueQuorum})
	waitReady(t, b, 60*time.Second)
	ctx := context.Background()
	queue := uniqueQueue(t, "test.redeliver.")
	dropQueue(t, raw, queue)
	if err := b.EnsureQueue(ctx, queue); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(ctx, queue, []byte("фрагмент")); err != nil {
		t.Fatal(err)
	}
	const closes = 25
	for i := 1; i <= closes; i++ {
		c, err := b.Consume(ctx, queue, 1)
		if err != nil {
			t.Fatalf("Consume %d: %v", i, err)
		}
		select {
		case d, ok := <-c.Deliveries():
			if !ok || string(d.Body) != "фрагмент" {
				t.Fatalf("доставка %d: %q, %v", i, d.Body, c.Err())
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("доставка %d не пришла", i)
		}
		_ = c.Close()
	}
	// 26-я доставка читается отдельным соединением, чтобы увидеть счётчик доставок брокера.
	conn, err := amqp.Dial(raw)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ch, err := conn.Channel()
	if err != nil {
		t.Fatal(err)
	}
	var d amqp.Delivery
	var ok bool
	for deadline := time.Now().Add(10 * time.Second); ; {
		d, ok, err = ch.Get(queue, false)
		if err != nil {
			t.Fatal(err)
		}
		if ok || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ok || string(d.Body) != "фрагмент" {
		t.Fatalf("26-я доставка: %v %q", ok, d.Body)
	}
	count, _ := d.Headers["x-delivery-count"].(int64)
	t.Logf("ЗАМЕР: SC-008: 26-я доставка получена, x-delivery-count=%d", count)
	if count < closes {
		t.Fatalf("счётчик доставок %d: закрытия потребителя не учтены брокером", count)
	}
	if err := d.Ack(false); err != nil {
		t.Fatal(err)
	}
}

// Список адресов перебирается по кругу без паузы между узлами; после потери соединения перебор начинается
// со следующего адреса. Журнал называет номер узла, но не адрес.
func TestAddressRotation(t *testing.T) {
	raw := brokerURL(t)
	dead := startProxy(t, targetOf(t, raw))
	dead.set(false)
	alive := startProxy(t, targetOf(t, raw))
	log := &syncBuffer{}
	start := time.Now()
	b := running(t, []string{viaProxy(t, raw, dead), viaProxy(t, raw, alive)}, slog.New(slog.NewTextHandler(log, nil)), Limits{})
	took := waitReady(t, b, 10*time.Second)
	t.Logf("ЗАМЕР: готовность при недоступном первом адресе: %v", took)
	if took >= minPause {
		t.Fatalf("готовность за %v: второй адрес пробовался после паузы", took)
	}
	if !strings.Contains(log.String(), "узел 2 из 2") {
		t.Fatalf("журнал: %s", log.String())
	}
	if strings.Contains(log.String(), "брокер недоступен") {
		t.Fatalf("недоступность записана, хотя второй узел ответил: %s", log.String())
	}

	// Второй узел пропадает, первый возвращается.
	dead.set(true)
	alive.set(false)
	deadline := time.Now().Add(5 * time.Second)
	for b.Ready() == nil {
		if time.Now().After(deadline) {
			t.Fatal("Ready не заметил разрыва")
		}
		time.Sleep(5 * time.Millisecond)
	}
	took = waitReady(t, b, 10*time.Second)
	t.Logf("ЗАМЕР: переключение на другой узел после потери соединения: %v", took)
	if took >= minPause {
		t.Fatalf("переключение за %v", took)
	}
	logged := log.String()
	if !strings.Contains(logged, "узел 1 из 2") || !strings.Contains(logged, "потеряно") {
		t.Fatalf("журнал: %s", logged)
	}
	checkNoSecrets(t, logged, raw)
	if time.Since(start) > 30*time.Second {
		t.Fatal("слишком долго")
	}
}

// Объявление существующей классической очереди как кворумной даёт отдельную запись журнала и прежнюю
// ошибку недоступности; соединение остаётся открытым.
func TestQueueMismatch(t *testing.T) {
	raw := brokerURL(t)
	ctx := context.Background()
	classic := running(t, []string{raw}, nil, Limits{QueueType: QueueClassic})
	waitReady(t, classic, 60*time.Second)
	queue := uniqueQueue(t, "test.mismatch.")
	dropQueue(t, raw, queue)
	if err := classic.EnsureQueue(ctx, queue); err != nil {
		t.Fatal(err)
	}

	log := &syncBuffer{}
	quorum := running(t, []string{raw}, slog.New(slog.NewTextHandler(log, nil)), Limits{QueueType: QueueQuorum, Replicas: 1})
	waitReady(t, quorum, 60*time.Second)
	for i := 0; i < 2; i++ {
		if err := quorum.EnsureQueue(ctx, queue); !errors.Is(err, delivery.ErrBrokerUnavailable) {
			t.Fatalf("EnsureQueue %d: %v", i, err)
		}
	}
	logged := log.String()
	const message = "параметры очереди не совпадают с существующей"
	if n := strings.Count(logged, message); n != 1 {
		t.Fatalf("записей о несовпадении %d: %s", n, logged)
	}
	for _, line := range strings.Split(logged, "\n") {
		if strings.Contains(line, message) {
			if !strings.Contains(line, "level=ERROR") || !strings.Contains(line, "queue_type=quorum") || !strings.Contains(line, "replicas=1") {
				t.Fatalf("запись: %s", line)
			}
		}
	}
	if strings.Contains(logged, queue) || strings.Contains(logged, "потеряно") {
		t.Fatalf("в журнале имя очереди или потеря соединения: %s", logged)
	}
	checkNoSecrets(t, logged, raw)
	if err := quorum.Ready(); err != nil {
		t.Fatalf("соединение закрылось: %v", err)
	}
	// Прежний тип работает с этой очередью.
	if err := classic.EnsureQueue(ctx, queue); err != nil {
		t.Fatal(err)
	}
	if err := classic.Publish(ctx, queue, []byte("x")); err != nil {
		t.Fatal(err)
	}
}
