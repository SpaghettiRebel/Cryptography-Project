//go:build e2e

package e2e

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	apiv1 "cryptochat/server/api/v1"
	"cryptochat/server/internal/bootstrap"
	"cryptochat/server/internal/rpc"
)

const (
	clusterProject = "cryptochat-cluster-e2e"
	clusterPort    = "18446"
)

var brokerNodes = []string{"rabbitmq", "rabbitmq-2", "rabbitmq-3"}

// otherNode возвращает работающий узел, на котором выполняются команды rabbitmqctl.
func otherNode(stopped ...string) string {
	for _, n := range brokerNodes {
		alive := true
		for _, s := range stopped {
			if n == s {
				alive = false
			}
		}
		if alive {
			return n
		}
	}
	return brokerNodes[0]
}

// runningNodes возвращает число работающих узлов кластера по мнению узла node.
func (s *stack) runningNodes(node string) int {
	out, err := s.run("exec", "-T", node, "rabbitmqctl", "-q", "cluster_status", "--formatter", "json")
	if err != nil {
		return 0
	}
	var st struct {
		Running []string `json:"running_nodes"`
	}
	if json.Unmarshal([]byte(out[strings.Index(out, "{"):]), &st) != nil {
		return 0
	}
	return len(st.Running)
}

type queueInfo struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Members []string `json:"members"`
	Online  []string `json:"online"`
	Leader  string   `json:"leader"`
}

// chatQueues возвращает очереди чата по данным узла node.
func (s *stack) chatQueues(node, id string) ([]queueInfo, error) {
	out, err := s.run("exec", "-T", node, "rabbitmqctl", "-q", "list_queues", "name", "type", "members", "online", "leader", "--formatter", "json")
	if err != nil {
		return nil, fmt.Errorf("%v: %s", err, out)
	}
	start := strings.Index(out, "[")
	if start < 0 {
		return nil, fmt.Errorf("нет списка: %s", out)
	}
	var all []queueInfo
	if err := json.Unmarshal([]byte(out[start:]), &all); err != nil {
		return nil, err
	}
	var found []queueInfo
	for _, q := range all {
		if strings.Contains(q.Name, id) {
			found = append(found, q)
		}
	}
	return found, nil
}

// waitClusterWhole ждёт три работающих узла и три работающих члена у каждой очереди чата.
func (w *world) waitClusterWhole(what, id string, queues int, limit time.Duration) time.Duration {
	w.t.Helper()
	start := time.Now()
	for {
		ok := w.s.runningNodes("rabbitmq") == 3
		if ok && id != "" {
			qs, err := w.s.chatQueues("rabbitmq", id)
			ok = err == nil && len(qs) == queues
			for _, q := range qs {
				ok = ok && q.Type == "quorum" && len(q.Members) == 3 && len(q.Online) == 3
			}
		}
		if ok {
			return time.Since(start)
		}
		if time.Since(start) > limit {
			qs, _ := w.s.chatQueues("rabbitmq", id)
			w.t.Fatalf("%s: кластер не восстановился за %v: узлов %d, очереди %+v", what, limit, w.s.runningNodes("rabbitmq"), qs)
		}
		time.Sleep(time.Second)
	}
}

// sendRetry отправляет фрагмент, повторяя при недоступности брокера, пока не истечёт limit.
func (w *world) sendRetry(rawID, fragment []byte, limit time.Duration) (attempts int, err error) {
	deadline := time.Now().Add(limit)
	for {
		attempts++
		ctx, cancel := callCtx()
		_, err = w.delivery.SendFragment(bearer(ctx, w.aliceTok), &apiv1.SendFragmentRequest{ChatId: rawID, Fragment: fragment})
		cancel()
		if err == nil || rpc.ReasonOf(err) != rpc.ReasonBrokerUnavailable || time.Now().After(deadline) {
			return attempts, err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// receiveAll получает через поток все фрагменты want (повторы допускаются) и подтверждает каждый
// полученный. allowed — фрагменты, которые могут прийти дополнительно. Поток, оборванный сбоем брокера,
// открывается снова.
func (w *world) receiveAll(rawID []byte, want, allowed [][]byte, limit time.Duration) (duplicates int) {
	w.t.Helper()
	pending := map[string]bool{}
	known := map[string]bool{}
	for _, f := range want {
		pending[string(f)] = true
		known[string(f)] = true
	}
	for _, f := range allowed {
		known[string(f)] = true
	}
	seen := map[string]bool{}
	deadline := time.Now().Add(limit)
	for len(pending) > 0 {
		if time.Now().After(deadline) {
			w.t.Fatalf("за %v не получено %d из %d фрагментов", limit, len(pending), len(want))
		}
		ctx, cancel := context.WithDeadline(bearer(context.Background(), w.bobTok), deadline)
		stream, err := w.delivery.ReceiveFragments(ctx)
		if err == nil {
			err = stream.Send(&apiv1.ReceiveRequest{Kind: &apiv1.ReceiveRequest_Open_{Open: &apiv1.ReceiveRequest_Open{ChatId: rawID}}})
		}
		var ev *apiv1.ReceiveEvent
		if err == nil {
			ev, err = stream.Recv()
			if err == nil && ev.GetOpened() == nil {
				err = errors.New("нет ответа opened")
			}
		}
		for err == nil && len(pending) > 0 {
			ev, err = stream.Recv()
			if err != nil {
				break
			}
			f := ev.GetFragment()
			if f == nil {
				continue
			}
			body := string(f.GetFragment())
			if !known[body] {
				w.t.Fatalf("получен неизвестный фрагмент длиной %d", len(body))
			}
			if seen[body] {
				duplicates++
			}
			seen[body] = true
			delete(pending, body)
			err = ack(stream, f.GetDeliveryId())
		}
		if err == nil && len(pending) == 0 {
			finishAcknowledgements(w.t, stream)
		}
		cancel()
		if len(pending) > 0 {
			time.Sleep(200 * time.Millisecond)
		}
	}
	// Закрытие потока снимает подключение получателя; оно возвращается для следующих проверок.
	waitUntil(w.t, "снятие подключения после потока", 10*time.Second, func() bool { return !w.peerConnected(w.aliceTok, rawID) })
	id := hex.EncodeToString(rawID)
	w.must(w.bobFile, "", "я_подключён=true", "chat-connect", id)
	return duplicates
}

// Завершаем запросы по порядку: сервер получает все ACK перед EOF.
func finishAcknowledgements(t *testing.T, stream apiv1.Delivery_ReceiveFragmentsClient) {
	t.Helper()
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	for {
		_, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func fragments(t *testing.T, n, size int) [][]byte {
	out := make([][]byte, n)
	for i := range out {
		out[i] = randomFragment(t, size)
	}
	return out
}

func hexLines(fs [][]byte) string {
	var b strings.Builder
	for _, f := range fs {
		b.WriteString(hex.EncodeToString(f))
		b.WriteString("\n")
	}
	return b.String()
}

// Кластерный вариант стенда: три узла, реплика очереди на каждом, отказ любого узла без потерь.
func TestClusterEndToEnd(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	s := &stack{t: t, certs: t.TempDir(), compose: filepath.Join(root, "deploy", "compose.yaml"),
		extra:   []string{filepath.Join(root, "deploy", "compose.cluster.yaml")},
		project: clusterProject, port: clusterPort, addr: "localhost:" + clusterPort}
	_, _ = s.run("down", "-v", "--remove-orphans")
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := s.run("logs", "--no-color", "server")
			t.Logf("журнал сервера:\n%s", out)
		}
		if s.conn != nil {
			_ = s.conn.Close()
		}
		_, _ = s.run("down", "-v", "--remove-orphans")
	})

	// Образы собираются и загружаются отдельно: SC-005 относится ко времени после загрузки образов.
	s.must("build")
	s.must("pull", "postgres", "rabbitmq")
	start := time.Now()
	s.must("up", "-d")
	s.connect()
	s.waitHealthy(3 * time.Minute)
	for s.runningNodes("rabbitmq") != 3 {
		if time.Since(start) > 3*time.Minute {
			t.Fatalf("SC-005 (кластер): узлов в кластере %d", s.runningNodes("rabbitmq"))
		}
		time.Sleep(time.Second)
	}
	startup := time.Since(start)
	t.Logf("SC-005 (кластер): запуск до готовности сервера и трёх узлов в кластере %v", startup)
	if startup > 3*time.Minute {
		t.Errorf("SC-005 (кластер): %v", startup)
	}
	if out := s.must("exec", "-T", "server", "/server", "config"); !strings.Contains(out, "broker.queue.replicas = 3  (файл server.cluster.yaml)") {
		t.Errorf("конфигурация сервера:\n%s", out)
	}

	w := &world{t: t, s: s, chats: apiv1.NewChatsClient(s.conn), delivery: apiv1.NewDeliveryClient(s.conn),
		chatcli: buildChatcli(t, root), ca: filepath.Join(s.certs, bootstrap.ServerCertFile),
		aliceFile: filepath.Join(t.TempDir(), "alice"), bobFile: filepath.Join(t.TempDir(), "bob")}
	const pw = "cluster-e2e-passphrase"
	w.must(w.aliceFile, pw+"\n", "зарегистрирован", "register", "alice")
	w.must(w.aliceFile, pw+"\n", "вход выполнен", "login", "alice")
	w.must(w.bobFile, pw+"\n", "зарегистрирован", "register", "bob")
	w.must(w.bobFile, pw+"\n", "вход выполнен", "login", "bob")
	w.must(w.aliceFile, "", "запрос отправлен", "contact-request", "bob")
	w.must(w.bobFile, "", "готово", "contact-accept", "alice")
	w.aliceTok, w.bobTok = strings.TrimSpace(string(mustRead(t, w.aliceFile))), strings.TrimSpace(string(mustRead(t, w.bobFile)))

	// Обмен значениями и очереди обоих собеседников.
	id := w.readyChat()
	rawID, err := hex.DecodeString(id)
	if err != nil {
		t.Fatal(err)
	}
	label := "metka" + hex.EncodeToString(randomFragment(t, 12))
	toBob := hex.EncodeToString(append([]byte(label), randomFragment(t, 512)...))
	w.must(w.aliceFile, toBob+"\n", "отправлено: 1", "send", id)
	if out := w.must(w.bobFile, "", "", "recv", id, "1"); strings.TrimSpace(out) != toBob {
		t.Fatalf("получено не то: %d символов", len(out))
	}
	w.must(w.bobFile, "", "я_подключён=true", "chat-connect", id)
	toAlice := hex.EncodeToString(randomFragment(t, 512))
	w.must(w.bobFile, toAlice+"\n", "отправлено: 1", "send", id)
	if out := w.must(w.aliceFile, "", "", "recv", id, "1"); strings.TrimSpace(out) != toAlice {
		t.Fatalf("получено не то: %d символов", len(out))
	}
	w.must(w.aliceFile, "", "я_подключён=true", "chat-connect", id)

	// SC-006: обе очереди чата кворумные, у каждой три члена.
	qs, err := s.chatQueues("rabbitmq", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(qs) != 2 {
		t.Fatalf("SC-006: очередей чата %d: %+v", len(qs), qs)
	}
	for _, q := range qs {
		if q.Type != "quorum" || len(q.Members) != 3 {
			t.Errorf("SC-006: очередь %s, членов %d", q.Type, len(q.Members))
		}
	}
	t.Logf("SC-006: очередей чата %d, тип %s, членов %d и %d", len(qs), qs[0].Type, len(qs[0].Members), len(qs[1].Members))

	// SC-009 в кластере: тот же замер, что на одном узле.
	stream, cancelStream := w.openStream(w.bobTok, rawID)
	sendMax, deliverMax := w.largestFragmentTimes(stream, rawID)
	t.Logf("SC-009 (кластер): отправка не дольше %v, доставка не дольше %v", sendMax, deliverMax)
	if sendMax > 200*time.Millisecond {
		t.Errorf("SC-009 (кластер): отправка %v", sendMax)
	}
	if deliverMax > time.Second {
		t.Errorf("SC-009 (кластер): доставка %v", deliverMax)
	}
	finishAcknowledgements(t, stream)
	cancelStream()
	waitUntil(t, "снятие подключения после обрыва", 5*time.Second, func() bool { return !w.peerConnected(w.aliceTok, rawID) })
	w.must(w.bobFile, "", "я_подключён=true", "chat-connect", id)

	beforeRestarts := w.restartCount("server")

	// SC-007: отказ каждого узла по очереди.
	for _, node := range brokerNodes {
		pending := fragments(t, 3, 512)
		w.must(w.aliceFile, hexLines(pending), "отправлено: 3", "send", id)
		stopStart := time.Now()
		s.must("stop", node)
		stopped := time.Since(stopStart)
		fresh := randomFragment(t, 512)
		attempts, err := w.sendRetry(rawID, fresh, 60*time.Second)
		if err != nil {
			t.Fatalf("SC-007 (%s): отправка после остановки: %v", node, err)
		}
		sent := time.Since(stopStart)
		w.waitHealth("SC-007 ("+node+")", healthpb.HealthCheckResponse_SERVING, 60*time.Second)
		recovered := time.Since(stopStart)
		dups := w.receiveAll(rawID, append(pending, fresh), nil, 60*time.Second)
		t.Logf("SC-007 (%s): остановка узла %v, отправка прошла через %v (попыток %d), сервер готов через %v, "+
			"получено 4 фрагмента из 4 байт в байт, повторов %d", node, stopped, sent, attempts, recovered, dups)
		if recovered > 30*time.Second {
			t.Errorf("SC-007 (%s): восстановление %v", node, recovered)
		}
		s.must("start", node)
		back := w.waitClusterWhole("возврат "+node, id, 2, 3*time.Minute)
		t.Logf("SC-007 (%s): узел вернулся в кластер, у очередей чата снова 3 работающих члена через %v", node, back)
	}

	// Отказ двух узлов из трёх: у очередей нет большинства, отправка получает отказ, сервер работает.
	pending := randomFragment(t, 512)
	if _, err := w.sendRetry(rawID, pending, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	s.must("stop", "rabbitmq-2", "rabbitmq-3")
	failed := randomFragment(t, 512)
	ctx, cancel := context.WithTimeout(bearer(context.Background(), w.aliceTok), 30*time.Second)
	failStart := time.Now()
	_, err = w.delivery.SendFragment(ctx, &apiv1.SendFragmentRequest{ChatId: rawID, Fragment: failed})
	failTime := time.Since(failStart)
	cancel()
	t.Logf("отказ двух узлов: отправка завершилась за %v: %s", failTime, rpc.ReasonOf(err))
	if rpc.ReasonOf(err) != rpc.ReasonBrokerUnavailable {
		t.Errorf("отказ двух узлов: %v", err)
	}
	if failTime > 6*time.Second {
		t.Errorf("отказ двух узлов: ответ за %v больше delivery.publish_timeout + 1 с", failTime)
	}
	if out := s.must("ps", "--format", "{{.Service}} {{.State}}", "server"); !strings.Contains(out, "running") {
		t.Errorf("сервер не работает: %s", out)
	}
	s.must("start", "rabbitmq-2", "rabbitmq-3")
	w.waitClusterWhole("возврат двух узлов", id, 2, 3*time.Minute)
	w.waitHealth("после возврата двух узлов", healthpb.HealthCheckResponse_SERVING, 60*time.Second)
	// Фрагмент, на который отправитель получил отказ, мог всё же попасть в очередь: это допустимо.
	dups := w.receiveAll(rawID, [][]byte{pending}, [][]byte{failed}, 60*time.Second)
	t.Logf("отказ двух узлов: ожидающий фрагмент доставлен после возврата узлов, повторов %d", dups)
	if after := w.restartCount("server"); after != beforeRestarts {
		t.Errorf("контейнер сервера перезапускался: %s, %s", beforeRestarts, after)
	}

	// Закрытие чата удаляет очереди на всех узлах.
	w.must(w.bobFile, "", "закрыт", "chat-close", id)
	closeStart := time.Now()
	// Запрашиваем узлы одновременно, чтобы время запуска трёх rabbitmqctl не складывалось.
	for {
		results := make(chan bool, len(brokerNodes))
		for _, node := range brokerNodes {
			go func(node string) { qs, err := s.chatQueues(node, id); results <- err == nil && len(qs) == 0 }(node)
		}
		goneOnAll := true
		for range brokerNodes {
			gone := <-results
			goneOnAll = goneOnAll && gone
		}
		if goneOnAll {
			break
		}
		if time.Since(closeStart) > 35*time.Second {
			t.Fatal("очереди закрытого чата остались или узел недоступен")
		}
		time.Sleep(100 * time.Millisecond)
	}

	gone := time.Since(closeStart)
	t.Logf("закрытие чата: очередей нет ни на одном узле через %v", gone)
	if gone > 5*time.Second {
		t.Errorf("закрытие чата: %v", gone)
	}

	// SC-011: у узлов брокера нет опубликованных портов.
	ports := s.must("ps", "--format", "{{.Service}} {{.Ports}}")
	for _, line := range strings.Split(ports, "\n") {
		if strings.HasPrefix(line, "rabbitmq") && strings.Contains(line, "->") {
			t.Errorf("SC-011: порт узла опубликован: %s", line)
		}
	}
	t.Logf("SC-011: опубликованных портов у узлов брокера нет")

	// SC-002: журналы всех служб не содержат паролей, cookie, метки фрагмента и адреса брокера.
	secret := func(name string) string {
		v := strings.TrimSpace(s.must("exec", "-T", "rabbitmq", "cat", "/secrets/"+name))
		if v == "" {
			t.Fatalf("%s пуст", name)
		}
		return v
	}
	logs := s.must("logs", "--no-color")
	if !strings.Contains(logs, "узел") || !strings.Contains(logs, "ReceiveFragments") {
		t.Fatal("в журналах нет записей сервера: проверка ничего не значит")
	}
	for name, value := range map[string]string{
		"пароль брокера": secret(bootstrap.BrokerPasswordFile),
		"пароль базы":    secret(bootstrap.DBPasswordFile),
		"cookie":         secret(bootstrap.ErlangCookieFile),
		"метка":          label,
		"метка в hex":    hex.EncodeToString([]byte(label)),
		"адрес брокера":  "amqp://cryptochat",
	} {
		if strings.Contains(logs, value) {
			t.Errorf("SC-002: журналы содержат: %s", name)
		}
	}
	t.Log("SC-002 (кластер): журналы сервера, базы и трёх узлов не содержат паролей, cookie и адреса брокера")
}
