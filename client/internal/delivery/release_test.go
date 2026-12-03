package delivery

import (
	"cryptochat/client/internal/localdb"
	"cryptochat/core/cipher"
	"testing"
	"time"
)

func TestReleaseBuild(t *testing.T) {
	for _, alg := range []cipher.Algorithm{cipher.MAGENTA, cipher.RC6} {
		t.Run(alg.String(), func(t *testing.T) {
			p := newPairAlg(t, alg, 2, 3, 256)
			p.a.receive()
			p.b.receive()
			const text = "Проверка доставки в обычной сборке"
			v, err := p.a.e.SendText(p.id, text)
			if err != nil {
				t.Fatal(err)
			}
			p.a.waitState(v.Seq, 5*time.Second, localdb.StateSent)
			got := p.b.waitIncoming(1, 5*time.Second, localdb.StateDone)
			if got[0].Text != text {
				t.Fatalf("получено %q", got[0].Text)
			}
		})
	}
}
