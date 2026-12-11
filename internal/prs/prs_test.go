package prs

import (
	"bytes"
	"math/rand"
	"testing"
)

func roundTrip(t *testing.T, name string, in []byte) {
	t.Helper()
	c := Compress(in)
	out, err := Decompress(c, 0)
	if err != nil {
		t.Fatalf("%s: decompress: %v", name, err)
	}
	if !bytes.Equal(in, out) {
		t.Fatalf("%s: round trip mismatch (in %d bytes, out %d bytes)", name, len(in), len(out))
	}
}

func TestRoundTrips(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	random := make([]byte, 20000)
	r.Read(random)
	repetitive := bytes.Repeat([]byte("Booma Gobooma Gigobooma "), 500)
	zeros := make([]byte, 9000)
	mixed := append(append(append([]byte{}, random[:3000]...), zeros[:4000]...), repetitive[:5000]...)
	runs := []byte{}
	for i := 0; i < 3000; i++ {
		runs = append(runs, bytes.Repeat([]byte{byte(i)}, i%300)...)
	}
	cases := map[string][]byte{
		"empty": {}, "one": {0x42}, "two": {1, 2}, "random": random,
		"repetitive": repetitive, "zeros": zeros, "mixed": mixed, "runs": runs,
	}
	for name, in := range cases {
		roundTrip(t, name, in)
	}
	if c := Compress(repetitive); len(c) > len(repetitive)/10 {
		t.Errorf("repetitive data compressed poorly: %d -> %d", len(repetitive), len(c))
	}
}

// TestHandAssembled decodes a stream built by hand from the format rules, to
// verify the decoder independently of the encoder.
func TestHandAssembled(t *testing.T) {
	// Program: literal 'A', literal 'B', short copy len 4 off -2, stop.
	// Control bits in read order: 1, 1, 0,0,1,0, 0,1. Packed LSB-first that is
	// bit7..bit0 = 1 0 0 1 0 0 1 1 = 0x93.
	stream := []byte{0x93, 'A', 'B', 0xFE, 0x00, 0x00}
	out, err := Decompress(stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "ABABAB" {
		t.Fatalf("got %q", out)
	}
}

func TestRejectsBadBackreference(t *testing.T) {
	// short copy before any output exists
	if _, err := Decompress([]byte{0x00, 0xFF}, 0); err == nil {
		t.Fatal("expected error")
	}
}

func FuzzRoundTrip(f *testing.F) {
	f.Add([]byte("hello hello hello"))
	f.Fuzz(func(t *testing.T, in []byte) {
		out, err := Decompress(Compress(in), 0)
		if err != nil || !bytes.Equal(in, out) {
			t.Fatalf("round trip failed: %v", err)
		}
	})
}
