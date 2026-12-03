package message

import (
	"context"
	"cryptochat/core/cipher"
	"cryptochat/core/modes"
	"cryptochat/core/protocol"
	"fmt"
	"testing"
	"time"
)

// patternVerifier checks the byte stream without retaining a second 100 MB copy.
type patternVerifier struct{}

func (patternVerifier) WriteAt(p []byte, offset int64) (int, error) {
	for i, b := range p {
		if b != byte((offset+int64(i))*31) {
			return i, fmt.Errorf("byte mismatch at %d", offset+int64(i))
		}
	}
	return len(p), nil
}
func TestRealCipherMessages(t *testing.T) {
	for _, alg := range []cipher.Algorithm{cipher.MAGENTA, cipher.RC6} {
		for _, size := range []int64{0, 1, ChunkSize, 100_000_000} {
			t.Run(fmt.Sprintf("%s/%d", alg, size), func(t *testing.T) {
				if size == 100_000_000 && testing.Short() {
					t.Skip("100 MB")
				}
				p := testParams(t, modes.CBC, modes.PKCS7)
				p.Settings.Algorithm = alg
				meta := Meta{Name: "sample.bin", Type: "application/octet-stream", TotalSize: size}
				ctx := context.Background()
				var fragments []*protocol.Fragment
				start := time.Now()
				err := Seal(ctx, p, testMessageID, meta, &patternReader{left: size}, func(f *protocol.Fragment) error { fragments = append(fragments, f); return nil }, nil)
				if err != nil {
					t.Fatal(err)
				}
				enc := time.Since(start)
				assembler, err := NewAssembler(p, testMessageID, patternVerifier{}, nil)
				if err != nil {
					t.Fatal(err)
				}
				start = time.Now()
				for _, f := range fragments {
					if err := assembler.Add(ctx, f); err != nil {
						t.Fatal(err)
					}
				}
				result, err := assembler.Finish()
				if err != nil || result != meta {
					t.Fatalf("finish: %+v, %v", result, err)
				}
				t.Logf("encrypt %v, decrypt %v", enc, time.Since(start))
			})
		}
	}
}
