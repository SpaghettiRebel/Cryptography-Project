package algorithms

import (
	"cryptochat/core/cipher"
	"encoding/binary"
	"math/bits"
)

// RC6-32/20 follows Rivest et al., sections 2.1–2.3.
type rc6 struct {
	keyBytes int
	schedule *[44]uint32
}

func (c *rc6) BlockSize() int { return cipher.BlockSize }
func (c *rc6) SetKey(key []byte) error {
	if len(key) != c.keyBytes {
		return cipher.ErrInvalidKeySize
	}
	words := make([]uint32, len(key)/4)
	for i := range words {
		words[i] = binary.LittleEndian.Uint32(key[4*i:])
	}
	var s [44]uint32
	s[0] = 0xb7e15163
	for i := 1; i < len(s); i++ {
		s[i] = s[i-1] + 0x9e3779b9
	}
	var a, b uint32
	for k, i, j := 0, 0, 0; k < 3*len(s); k++ {
		a = bits.RotateLeft32(s[i]+a+b, 3)
		s[i] = a
		b = bits.RotateLeft32(words[j]+a+b, int(a+b))
		words[j] = b
		i = (i + 1) % len(s)
		j = (j + 1) % len(words)
	}
	c.schedule = &s
	return nil
}
func rc6Mix(x uint32) uint32                             { return bits.RotateLeft32(x*(2*x+1), 5) }
func (c *rc6) EncryptBlock(block []byte) ([]byte, error) { return c.transform(block, false) }
func (c *rc6) DecryptBlock(block []byte) ([]byte, error) { return c.transform(block, true) }
func (c *rc6) transform(block []byte, inverse bool) ([]byte, error) {
	if len(block) != cipher.BlockSize {
		return nil, cipher.ErrInvalidBlockSize
	}
	s := c.schedule
	if s == nil {
		return nil, cipher.ErrKeyNotSet
	}
	le := binary.LittleEndian
	a, b, cw, d := le.Uint32(block), le.Uint32(block[4:]), le.Uint32(block[8:]), le.Uint32(block[12:])
	if inverse {
		cw -= s[43]
		a -= s[42]
		for i := 20; i >= 1; i-- {
			a, b, cw, d = d, a, b, cw
			t, u := rc6Mix(b), rc6Mix(d)
			cw = bits.RotateLeft32(cw-s[2*i+1], -int(t)) ^ u
			a = bits.RotateLeft32(a-s[2*i], -int(u)) ^ t
		}
		d -= s[1]
		b -= s[0]
	} else {
		b += s[0]
		d += s[1]
		for i := 1; i <= 20; i++ {
			t, u := rc6Mix(b), rc6Mix(d)
			a = bits.RotateLeft32(a^t, int(u)) + s[2*i]
			cw = bits.RotateLeft32(cw^u, int(t)) + s[2*i+1]
			a, b, cw, d = b, cw, d, a
		}
		a += s[42]
		cw += s[43]
	}
	out := make([]byte, cipher.BlockSize)
	le.PutUint32(out, a)
	le.PutUint32(out[4:], b)
	le.PutUint32(out[8:], cw)
	le.PutUint32(out[12:], d)
	return out, nil
}
