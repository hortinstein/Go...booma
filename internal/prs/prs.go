// Package prs implements Sega's PRS compression, an LZ77 variant used by PSO
// for quest files (.bin/.dat), and many other Sega titles of the era.
//
// # Stream layout
//
// A PRS stream interleaves two logical streams in one byte sequence:
//
//   - a CONTROL stream, consumed one bit at a time (least-significant bit
//     first). Whenever the decoder needs a control bit and has none left, it
//     reads the next byte of input as 8 new control bits.
//   - a DATA stream, consumed one byte at a time.
//
// Because the decoder only fetches a control byte at the moment it needs a
// bit, the encoder must reserve a control byte at exactly that moment too
// (lazily). Getting this ordering wrong is the classic PRS encoder bug.
//
// # Opcodes (control bits shown in the order they are read)
//
//	1            literal: copy one data byte to the output
//	0 0 b1 b0    short copy: length = (b1<<1 | b0) + 2   (2..5)
//	             offset = one data byte, as a negative number (-256..-1)
//	0 1          long copy: read u16 LE "a" from data
//	             offset = (a >> 3) - 0x2000             (-8191..-1)
//	             if a&7 != 0: length = (a&7) + 2       (3..9)
//	             else:        length = next data byte + 1 (1..256)
//	             a == 0 (offset field zero) is the STOP opcode.
//
// Copies are performed one byte at a time, so a copy may overlap the bytes it
// is producing (offset -1, length 10 repeats one byte ten times).
package prs

import (
	"errors"
	"fmt"
)

// ErrTruncated is returned when the input ends in the middle of an opcode.
var ErrTruncated = errors.New("prs: truncated input")

type controlReader struct {
	data  []byte
	pos   *int
	bits  byte
	nbits int
}

func (c *controlReader) bit() (int, error) {
	if c.nbits == 0 {
		if *c.pos >= len(c.data) {
			return 0, ErrTruncated
		}
		c.bits = c.data[*c.pos]
		*c.pos++
		c.nbits = 8
	}
	b := int(c.bits & 1)
	c.bits >>= 1
	c.nbits--
	return b, nil
}

// Decompress expands a PRS stream. maxOutput (if > 0) bounds the output size
// to protect against malicious input.
func Decompress(in []byte, maxOutput int) ([]byte, error) {
	out := make([]byte, 0, len(in)*3)
	pos := 0
	cr := &controlReader{data: in, pos: &pos}
	readByte := func() (byte, error) {
		if pos >= len(in) {
			return 0, ErrTruncated
		}
		b := in[pos]
		pos++
		return b, nil
	}

	for pos < len(in) || cr.nbits > 0 {
		bit, err := cr.bit()
		if err != nil {
			// Running out of input exactly at an opcode boundary is how some
			// streams without a stop opcode end; accept it.
			if pos >= len(in) {
				return out, nil
			}
			return nil, err
		}
		if bit == 1 { // literal
			b, err := readByte()
			if err != nil {
				return nil, err
			}
			out = append(out, b)
		} else {
			var offset, count int
			long, err := cr.bit()
			if err != nil {
				return nil, err
			}
			if long == 1 {
				lo, err := readByte()
				if err != nil {
					return nil, err
				}
				hi, err := readByte()
				if err != nil {
					return nil, err
				}
				a := int(lo) | int(hi)<<8
				if a>>3 == 0 {
					return out, nil // stop opcode
				}
				offset = (a >> 3) - 0x2000
				if a&7 != 0 {
					count = a&7 + 2
				} else {
					n, err := readByte()
					if err != nil {
						return nil, err
					}
					count = int(n) + 1
				}
			} else {
				b1, err := cr.bit()
				if err != nil {
					return nil, err
				}
				b0, err := cr.bit()
				if err != nil {
					return nil, err
				}
				count = (b1<<1 | b0) + 2
				o, err := readByte()
				if err != nil {
					return nil, err
				}
				offset = int(o) - 0x100
			}
			start := len(out) + offset
			if start < 0 {
				return nil, fmt.Errorf("prs: backreference %d before start of output (len %d)", offset, len(out))
			}
			for i := 0; i < count; i++ {
				out = append(out, out[start+i])
			}
		}
		if maxOutput > 0 && len(out) > maxOutput {
			return nil, fmt.Errorf("prs: output exceeds %d bytes", maxOutput)
		}
	}
	return out, nil
}

// writer builds a PRS stream, reserving control bytes lazily (see package doc).
type writer struct {
	out      []byte
	ctrlPos  int
	ctrlBits int
}

func (w *writer) bit(b int) {
	if w.ctrlBits == 0 || w.ctrlBits == 8 {
		w.ctrlPos = len(w.out)
		w.out = append(w.out, 0)
		w.ctrlBits = 0
	}
	if b != 0 {
		w.out[w.ctrlPos] |= 1 << w.ctrlBits
	}
	w.ctrlBits++
}

func (w *writer) data(b ...byte) { w.out = append(w.out, b...) }

const (
	maxLongOffset  = 0x1FFF // 8191
	maxShortOffset = 0x100  // 256
	maxCopyLen     = 0x100  // 256
	minMatch       = 2
	hashBits       = 14
	maxChain       = 64 // search depth; higher = smaller output, slower
)

// Compress produces a PRS stream terminated with a stop opcode. It uses a
// greedy LZ77 match finder with hash chains — easy to read, and good enough for
// quest files which are a few KB to a few tens of KB.
func Compress(in []byte) []byte {
	w := &writer{out: make([]byte, 0, len(in)/2+16)}
	head := make([]int32, 1<<hashBits)
	for i := range head {
		head[i] = -1
	}
	prev := make([]int32, len(in))
	hash := func(i int) int {
		return int((uint32(in[i])<<16|uint32(in[i+1])<<8|uint32(in[i+2]))*2654435761>>(32-hashBits)) & (1<<hashBits - 1)
	}
	insert := func(i int) {
		if i+2 < len(in) {
			h := hash(i)
			prev[i] = head[h]
			head[h] = int32(i)
		}
	}

	i := 0
	for i < len(in) {
		bestLen, bestOff := 0, 0
		// Hash-chain search for 3+ byte matches.
		if i+2 < len(in) {
			cand := head[hash(i)]
			for depth := 0; cand >= 0 && depth < maxChain; depth++ {
				off := i - int(cand)
				if off > maxLongOffset {
					break
				}
				l := 0
				for l < maxCopyLen && i+l < len(in) && in[int(cand)+l] == in[i+l] {
					l++
				}
				if l > bestLen {
					bestLen, bestOff = l, off
					if l == maxCopyLen {
						break
					}
				}
				cand = prev[cand]
			}
		}
		// Short (2-byte) matches nearby are also worth encoding.
		if bestLen < 2 && i+1 < len(in) {
			for off := 1; off <= maxShortOffset && off <= i; off++ {
				if in[i-off] == in[i] && in[i-off+1] == in[i+1] {
					bestLen, bestOff = 2, off
					break
				}
			}
		}

		switch {
		case bestLen >= 2 && bestLen <= 5 && bestOff <= maxShortOffset:
			w.bit(0)
			w.bit(0)
			n := bestLen - 2
			w.bit((n >> 1) & 1)
			w.bit(n & 1)
			w.data(byte(0x100 - bestOff))
		case bestLen >= 3:
			a := (0x2000 - bestOff) << 3
			w.bit(0)
			w.bit(1)
			if bestLen <= 9 {
				a |= bestLen - 2
				w.data(byte(a), byte(a>>8))
			} else {
				w.data(byte(a), byte(a>>8), byte(bestLen-1))
			}
		default:
			bestLen = 1
			w.bit(1)
			w.data(in[i])
		}
		for k := 0; k < bestLen; k++ {
			insert(i + k)
		}
		i += bestLen
	}
	// Stop opcode: long copy with zero offset.
	w.bit(0)
	w.bit(1)
	w.data(0, 0)
	return w.out
}
