package algorithms

import (
	"bytes"
	"cryptochat/core/cipher"
	"encoding/hex"
	"testing"
)

// RC6.pdf, p. 20. MAGENTA: AES Round 1 KAT, ecb_int, ecb_tbl, ecb_vt, ecb_vk.
func TestPublishedVectors(t *testing.T) {
	vectors := []struct {
		alg                   cipher.Algorithm
		key, plain, encrypted string
	}{
		{cipher.RC6, "00000000000000000000000000000000", "00000000000000000000000000000000", "8fc3a53656b1f778c129df4e9848a41e"},
		{cipher.RC6, "0123456789abcdef0112233445566778", "02132435465768798a9bacbdcedfe0f1", "524e192f4715c6231f51f6367ea43f18"},
		{cipher.RC6, "000000000000000000000000000000000000000000000000", "00000000000000000000000000000000", "6cd61bcb190b30384e8a3f168690ae82"},
		{cipher.RC6, "0123456789abcdef0112233445566778899aabbccddeeff0", "02132435465768798a9bacbdcedfe0f1", "688329d019e505041e52e92af95291d4"},
		{cipher.RC6, "0000000000000000000000000000000000000000000000000000000000000000", "00000000000000000000000000000000", "8f5fbd0510d15fa893fa3fda6e857ec2"},
		{cipher.RC6, "0123456789abcdef0112233445566778899aabbccddeeff01032547698badcfe", "02132435465768798a9bacbdcedfe0f1", "c8241816f0d7e48920ad16a1674e5d48"},
		{cipher.MAGENTA, "fffefdfcfbfaf9f8f7f6f5f4f3f2f1f0", "000102030405060708090a0b0c0d0e0f", "0909105491f0ef3d363eae828a504e2b"},
		{cipher.MAGENTA, "00000000000000000000000000000000", "00000000000000000000000000000000", "ca7d2b729ff35fbd75e8c72e8049f7d4"},
		{cipher.MAGENTA, "00000000000000000000000000000000", "80000000000000000000000000000000", "f6b50c496e9a97abe925da2e7c891974"},
		{cipher.MAGENTA, "80000000000000000000000000000000", "00000000000000000000000000000000", "d923ff2b95212ca5581693f71137aafa"},
		{cipher.MAGENTA, "40000000000000000000000000000000", "00000000000000000000000000000000", "462e3204fcee82beae4fa8cb66696502"},
		{cipher.MAGENTA, "000000000000000000000000000000000000000000000000", "00000000000000000000000000000000", "ca7d2b729ff35fbd75e8c72e8049f7d4"},
		{cipher.MAGENTA, "800000000000000000000000000000000000000000000000", "00000000000000000000000000000000", "588ebee01ddf366998f50d3ff58beaec"},
		{cipher.MAGENTA, "0000000000000000000000000000000000000000000000000000000000000000", "00000000000000000000000000000000", "f0f66c085c77ca9433c95e0300c71891"},
		{cipher.MAGENTA, "8000000000000000000000000000000000000000000000000000000000000000", "00000000000000000000000000000000", "9a199e39c2df1f1c17cea243f8e5147e"},
	}
	for _, v := range vectors {
		t.Run(v.alg.String()+"/"+v.encrypted, func(t *testing.T) {
			decode := func(s string) []byte {
				b, err := hex.DecodeString(s)
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			key, plain, encrypted := decode(v.key), decode(v.plain), decode(v.encrypted)
			c, err := New(v.alg, 8*len(key))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = c.EncryptBlock(plain); err != cipher.ErrKeyNotSet {
				t.Fatal(err)
			}
			if err = c.SetKey(key[:len(key)-1]); err != cipher.ErrInvalidKeySize {
				t.Fatal(err)
			}
			if err = c.SetKey(key); err != nil {
				t.Fatal(err)
			}
			clear(key)
			if _, err = c.DecryptBlock(plain[:15]); err != cipher.ErrInvalidBlockSize {
				t.Fatal(err)
			}
			for i := 0; i < 4; i++ {
				t.Run("parallel", func(t *testing.T) {
					t.Parallel()
					got, err := c.EncryptBlock(plain)
					if err != nil || !bytes.Equal(got, encrypted) {
						t.Fatalf("encrypt %x %v", got, err)
					}
					got, err = c.DecryptBlock(encrypted)
					if err != nil || !bytes.Equal(got, plain) {
						t.Fatalf("decrypt %x %v", got, err)
					}
				})
			}
		})
	}
}
