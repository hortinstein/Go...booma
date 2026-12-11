package crypto

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// TestFirstWordClosedForm checks the table-driven generator against the
// algebraic closed form of its first output. The closed form was derived
// independently of this implementation, so agreement across many seeds is a
// strong signal that the seeding and mixing steps match the Dreamcast client.
func TestFirstWordClosedForm(t *testing.T) {
	seeds := []uint32{0, 1, 2, 0x12345678, 0xDEADBEEF, 0xFFFFFFFF, 0x80000000, 0x0BADF00D}
	for s := uint32(0); s < 2000; s++ {
		seeds = append(seeds, s*0x9E3779B9)
	}
	for _, seed := range seeds {
		got := NewCipher(seed).Next()
		want := FirstWord(seed)
		if got != want {
			t.Fatalf("seed %08X: first keystream word %08X, closed form says %08X", seed, got, want)
		}
	}
}

// TestKnownVectors pins a few concrete first-word values so regressions are
// obvious in review.
func TestKnownVectors(t *testing.T) {
	cases := map[uint32]uint32{
		0x00000000: 0x61E68846, // == -0x9E1977BA mod 2^32
		0x00000001: 0x28C333BC, // 0xC6DCAB76 - 0x9E1977BA
	}
	for seed, want := range cases {
		if got := NewCipher(seed).Next(); got != want {
			t.Errorf("seed %08X: got %08X want %08X", seed, got, want)
		}
	}
}

func TestRoundTrip(t *testing.T) {
	plain := make([]byte, 4*500) // > 9 refills of the 55-word table
	for i := range plain {
		plain[i] = byte(i * 7)
	}
	data := append([]byte(nil), plain...)
	if err := NewCipher(0xCAFEBABE).Encrypt(data); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(data, plain) {
		t.Fatal("ciphertext equals plaintext")
	}
	if err := NewCipher(0xCAFEBABE).Decrypt(data); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, plain) {
		t.Fatal("round trip mismatch")
	}
}

// TestStreamingEqualsBulk verifies that encrypting packet-by-packet (as the
// network layer does) is identical to encrypting one big buffer.
func TestStreamingEqualsBulk(t *testing.T) {
	buf := make([]byte, 4*300)
	for i := range buf {
		buf[i] = byte(i)
	}
	bulk := append([]byte(nil), buf...)
	NewCipher(42).XOR(bulk)

	c := NewCipher(42)
	chunked := append([]byte(nil), buf...)
	for i := 0; i < len(chunked); {
		n := 4 * (1 + i%13)
		if i+n > len(chunked) {
			n = len(chunked) - i
		}
		c.XOR(chunked[i : i+n])
		i += n
	}
	if !bytes.Equal(bulk, chunked) {
		t.Fatal("chunked encryption differs from bulk")
	}
}

func TestRejectsUnaligned(t *testing.T) {
	if err := NewCipher(1).XOR(make([]byte, 3)); err == nil {
		t.Fatal("expected error for unaligned length")
	}
}

// TestWelcomeHeader shows what the client does with the first encrypted
// packet: the 4-byte header XORed with the first key word.
func TestWelcomeHeader(t *testing.T) {
	hdr := []byte{0x9A, 0x00, 0xE0, 0x00} // command 9A, flag 0, size 0xE0
	enc := append([]byte(nil), hdr...)
	NewCipher(7).XOR(enc)
	want := binary.LittleEndian.Uint32(hdr) ^ FirstWord(7)
	if binary.LittleEndian.Uint32(enc) != want {
		t.Fatal("header encryption mismatch")
	}
}
