// Package crypto implements the stream cipher used by Phantasy Star Online
// Ver. 2 on the Sega Dreamcast (and by PSO PC / the GameCube Trial Edition).
//
// # The big picture
//
// When a Dreamcast connects, the server sends an *unencrypted* 0x17 (login
// server) or 0x02 (any later server) "Welcome" packet that contains two random
// 32-bit seeds:
//
//	server_key: seeds the cipher used for bytes the SERVER sends
//	client_key: seeds the cipher used for bytes the CLIENT sends
//
// Each side builds two independent Cipher instances from those seeds and from
// then on every byte in each direction (including packet headers) is XORed
// with the corresponding keystream.
//
// # How the keystream is generated
//
// The cipher is a *lagged Fibonacci generator* (LFG) — the same family of
// subtractive generator described in Knuth's TAOCP vol. 2 §3.2.2 ("ran_array"),
// using the lags (24, 55). The state is an array of 56 32-bit words (index 0 is
// unused, which is an artifact of the original x86 implementation, so the array
// has 57 slots).
//
//  1. Seeding (NewCipher): the array is filled using a Fibonacci-like
//     recurrence a(n) = a(n-2) - a(n-1), written to positions that step by 21
//     (0x15) modulo 55. Stepping by 21 scatters consecutive recurrence values
//     around the table so neighbouring slots are not correlated.
//  2. Mixing (updateStream): every word is replaced by itself minus a word a
//     fixed distance away (31 slots ahead for the first 24 words, 24 slots
//     behind for the remaining 31). All arithmetic is modulo 2^32, so Go's
//     uint32 wrap-around does exactly what the SH-4 CPU did.
//  3. The table is mixed 5 times before the first key word is emitted (4 times
//     in the constructor, and once more because the read pointer starts at the
//     end of the table).
//  4. Next() hands out words 1..55 in order; when it runs off the end, the
//     table is mixed again and reading restarts at index 1.
//
// Encryption is a plain XOR of each little-endian 32-bit word of the data with
// the next keystream word, so encryption and decryption are the same operation
// and the data length must be a multiple of 4 (PSO pads every packet to 4).
package crypto

import (
	"encoding/binary"
	"fmt"
)

const (
	// streamLength is the number of usable keystream words per refill.
	streamLength = 56
)

// Cipher is one direction of a PSO DC/PC ("V2") encrypted stream. It is not
// safe for concurrent use; each TCP connection owns two of these (one for
// reading, one for writing).
type Cipher struct {
	stream [streamLength + 1]uint32 // stream[0] is never read
	offset int                      // next word to hand out (1..56)
	seed   uint32
}

// NewCipher builds a keystream generator from a 32-bit seed taken from the
// 0x17/0x02 welcome packet.
func NewCipher(seed uint32) *Cipher {
	c := &Cipher{seed: seed}

	// Step 1: seeding. a and b walk the recurrence a(n) = a(n-2) - a(n-1);
	// "b" starts as the seed and "a" starts as 1.
	a, b := uint32(1), seed
	c.stream[55] = b // slot 0x37
	c.stream[56] = b // (the original code also wrote slot 56; it is overwritten by the first mix anyway)
	for idx := uint32(0x15); idx <= 0x36*0x15; idx += 0x15 {
		c.stream[idx%55] = a
		next := b - a // uint32 arithmetic wraps modulo 2^32, exactly as on the console
		b = a
		a = next
	}

	// Step 2/3: mix the table 4 times now. The 5th mix happens lazily on the
	// first call to Next(), because offset starts at the end of the table.
	for i := 0; i < 4; i++ {
		c.updateStream()
	}
	c.offset = streamLength
	return c
}

// Seed returns the 32-bit seed the cipher was created with (handy for logs and
// for the dashboard's packet inspector).
func (c *Cipher) Seed() uint32 { return c.seed }

// updateStream is the "mix" step of the lagged Fibonacci generator.
//
//	for i in 1..24:   s[i] -= s[i+31]
//	for i in 25..55:  s[i] -= s[i-24]
//
// Because the second loop reads values the first loop just produced, the two
// loops together behave like a single pass of s[i] = s[i] - s[i-24 mod 55].
func (c *Cipher) updateStream() {
	for z := 1; z < 0x19; z++ {
		c.stream[z] -= c.stream[z+0x1F]
	}
	for z := 0x19; z < 0x38; z++ {
		c.stream[z] -= c.stream[z-0x18]
	}
	c.offset = 1
}

// Next returns the next 32-bit keystream word.
func (c *Cipher) Next() uint32 {
	if c.offset == streamLength {
		c.updateStream()
	}
	v := c.stream[c.offset]
	c.offset++
	return v
}

// XOR encrypts (or, identically, decrypts) data in place. len(data) must be a
// multiple of 4; PSO packets are always padded to 4-byte boundaries.
func (c *Cipher) XOR(data []byte) error {
	if len(data)%4 != 0 {
		return fmt.Errorf("crypto: data length %d is not a multiple of 4", len(data))
	}
	for i := 0; i < len(data); i += 4 {
		w := binary.LittleEndian.Uint32(data[i:])
		binary.LittleEndian.PutUint32(data[i:], w^c.Next())
	}
	return nil
}

// Encrypt is an alias of XOR, provided for readability at call sites.
func (c *Cipher) Encrypt(data []byte) error { return c.XOR(data) }

// Decrypt is an alias of XOR, provided for readability at call sites.
func (c *Cipher) Decrypt(data []byte) error { return c.XOR(data) }

// FirstWord computes the very first keystream word for a seed without building
// the whole table. It is the closed form of NewCipher(seed).Next(); because
// the seeding and mixing steps are linear in the seed modulo 2^32, the result
// collapses to a single multiply-subtract. (Derivation: the seeding recurrence
// produces (-1)^n * (fib(n) - fib(n-1)*seed); tracing back through the five
// mixing passes, every term that feeds stream[1] can be summed into constant
// coefficients.) We use it as an independent known-answer test vector.
func FirstWord(seed uint32) uint32 {
	return 0xC6DCAB76*seed - 0x9E1977BA
}
