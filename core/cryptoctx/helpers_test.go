package cryptoctx

import (
	"crypto/rand"
	"encoding/hex"
	"testing"

	"cryptochat/core/algorithms"
	"cryptochat/core/cipher"
	"cryptochat/core/modes"
)

var testKey = unhex("2b7e151628aed2a6abf7158809cf4f3c")

func unhex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// newRC6 — шифр RC6 с ключом 128 бит.
func newRC6(t *testing.T) cipher.BlockCipher {
	t.Helper()
	c, err := algorithms.New(cipher.RC6, 128)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// newCtx — контекст на шифре чата с ключом 128 бит.
func newCtx(t *testing.T, mode modes.CipherMode, pad modes.PaddingMode, opts ...Option) *CryptoContext {
	t.Helper()
	c, err := New(newRC6(t), testKey, mode, pad, opts...)
	if err != nil {
		t.Fatalf("New(%s, %s): %v", mode, pad, err)
	}
	return c
}

// ivOption возвращает опцию IV для режимов, которым он нужен.
func ivOption(mode modes.CipherMode, iv []byte) []Option {
	if mode.NeedsIV() {
		return []Option{WithIV(iv)}
	}
	return nil
}
