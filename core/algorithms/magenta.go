package algorithms

import "cryptochat/core/cipher"

// Jacobson and Huber, section 2, equations (1)–(10).
var magentaF = func() [256]byte {
	var table [256]byte
	value := byte(1)
	for i := 0; i < 255; i++ {
		table[i] = value
		carry := value & 0x80
		value <<= 1
		if carry != 0 {
			value ^= 0x65
		}
	}
	return table
}()

type magenta struct {
	keyBytes int
	rounds   [][8]byte
}

func (c *magenta) BlockSize() int { return cipher.BlockSize }
func (c *magenta) SetKey(key []byte) error {
	if len(key) != c.keyBytes {
		return cipher.ErrInvalidKeySize
	}
	var order []int
	switch len(key) {
	case 16:
		order = []int{0, 0, 1, 1, 0, 0}
	case 24:
		order = []int{0, 1, 2, 2, 1, 0}
	case 32:
		order = []int{0, 1, 2, 3, 3, 2, 1, 0}
	}
	rounds := make([][8]byte, len(order))
	for i, index := range order {
		copy(rounds[i][:], key[8*index:])
	}
	c.rounds = rounds
	return nil
}

func magentaE(right, key [8]byte) [8]byte {
	var input, state [16]byte
	copy(input[:8], right[:])
	copy(input[8:], key[:])
	state = input
	for j := 0; j < 3; j++ {
		if j > 0 {
			var next [16]byte
			for i := 0; i < 8; i++ {
				next[i] = input[i] ^ state[2*i]
				next[i+8] = input[i+8] ^ state[2*i+1]
			}
			state = next
		}
		for step := 0; step < 4; step++ {
			var next [16]byte
			for i := 0; i < 8; i++ {
				x, y := state[i], state[i+8]
				next[2*i] = magentaF[x^magentaF[y]]
				next[2*i+1] = magentaF[y^magentaF[x]]
			}
			state = next
		}
	}
	var even [8]byte
	for i := range even {
		even[i] = state[2*i]
	}
	return even
}

func (c *magenta) EncryptBlock(block []byte) ([]byte, error) { return c.transform(block, false) }
func (c *magenta) DecryptBlock(block []byte) ([]byte, error) { return c.transform(block, true) }
func (c *magenta) transform(block []byte, inverse bool) ([]byte, error) {
	if len(block) != cipher.BlockSize {
		return nil, cipher.ErrInvalidBlockSize
	}
	if c.rounds == nil {
		return nil, cipher.ErrKeyNotSet
	}
	left, right := [8]byte(block[:8]), [8]byte(block[8:])
	if inverse {
		left, right = right, left
	}
	for _, key := range c.rounds {
		f := magentaE(right, key)
		for i := range left {
			left[i] ^= f[i]
		}
		left, right = right, left
	}
	if inverse {
		left, right = right, left
	}
	out := make([]byte, 16)
	copy(out, left[:])
	copy(out[8:], right[:])
	return out, nil
}
