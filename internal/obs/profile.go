package obs

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime/pprof"
	"sort"
	"sync"
	"time"
)

// Profiles: the dashboard captures a pprof profile, keeps the raw file (for
// `go tool pprof`) and turns it into a flame graph tree. A flame graph stacks
// call paths: each box is a function, its width the share of samples (CPU
// time, bytes, goroutines) spent in it and everything it called, and the
// boxes above it are its callees.

// FlameNode is one box of a flame graph.
type FlameNode struct {
	Name     string       `json:"n"`
	Value    int64        `json:"v"`
	Children []*FlameNode `json:"c,omitempty"`
	kids     map[string]*FlameNode
}

// TopRow is one function's share: Flat is time in the function itself, Cum
// includes its callees.
type TopRow struct {
	Name string `json:"name"`
	Flat int64  `json:"flat"`
	Cum  int64  `json:"cum"`
}

// ProfileSnap is one captured profile.
type ProfileSnap struct {
	ID      int        `json:"id"`
	Kind    string     `json:"kind"` // cpu, heap, allocs, goroutine
	Time    time.Time  `json:"time"`
	Seconds int        `json:"seconds,omitempty"`
	Sample  string     `json:"sample"` // which sample type the tree shows, e.g. cpu, inuse_space
	Unit    string     `json:"unit"`   // nanoseconds, bytes, count
	Total   int64      `json:"total"`
	Bytes   int        `json:"bytes"`
	Tree    *FlameNode `json:"tree,omitempty"`
	Top     []TopRow   `json:"top,omitempty"`
	raw     []byte
}

// Profiler captures and keeps profiles.
type Profiler struct {
	mu    sync.Mutex
	snaps []*ProfileSnap
	next  int
	busy  bool
}

// Profiles is the server's profiler.
var Profiles = &Profiler{next: 1}

const keepProfiles = 12

// ProfileKinds lists what Capture accepts.
var ProfileKinds = []string{"cpu", "heap", "allocs", "goroutine"}

// Capture records a profile. cpu samples for seconds; the others are
// instantaneous.
func (p *Profiler) Capture(ctx context.Context, kind string, seconds int) (*ProfileSnap, error) {
	var buf bytes.Buffer
	switch kind {
	case "cpu":
		if seconds < 1 || seconds > 60 {
			seconds = 10
		}
		p.mu.Lock()
		if p.busy {
			p.mu.Unlock()
			return nil, errors.New("a CPU profile is already being captured")
		}
		p.busy = true
		p.mu.Unlock()
		defer func() { p.mu.Lock(); p.busy = false; p.mu.Unlock() }()
		if err := pprof.StartCPUProfile(&buf); err != nil {
			return nil, err
		}
		select {
		case <-time.After(time.Duration(seconds) * time.Second):
		case <-ctx.Done():
		}
		pprof.StopCPUProfile()
	case "heap", "allocs", "goroutine":
		seconds = 0
		if err := pprof.Lookup(kind).WriteTo(&buf, 0); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unknown profile kind %q", kind)
	}
	want := map[string]string{"cpu": "cpu", "heap": "inuse_space", "allocs": "alloc_space", "goroutine": "goroutine"}[kind]
	snap, err := Flame(buf.Bytes(), want)
	if err != nil {
		return nil, err
	}
	snap.Kind, snap.Time, snap.Seconds, snap.raw, snap.Bytes = kind, time.Now(), seconds, buf.Bytes(), buf.Len()
	p.mu.Lock()
	snap.ID = p.next
	p.next++
	p.snaps = append(p.snaps, snap)
	if len(p.snaps) > keepProfiles {
		p.snaps = p.snaps[len(p.snaps)-keepProfiles:]
	}
	p.mu.Unlock()
	return snap, nil
}

// List returns the kept profiles without their trees, newest first.
func (p *Profiler) List() []ProfileSnap {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]ProfileSnap, 0, len(p.snaps))
	for i := len(p.snaps) - 1; i >= 0; i-- {
		s := *p.snaps[i]
		s.Tree, s.Top = nil, nil
		out = append(out, s)
	}
	return out
}

// Get returns a kept profile.
func (p *Profiler) Get(id int) (*ProfileSnap, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.snaps {
		if s.ID == id {
			return s, true
		}
	}
	return nil, false
}

// Raw returns the profile file as captured (gzipped protobuf).
func (s *ProfileSnap) Raw() []byte { return s.raw }

// ---------------------------------------------------------------------------
// A minimal decoder for the pprof format (profile.proto, gzipped):
// https://github.com/google/pprof/blob/main/proto/profile.proto

type pbReader struct {
	b   []byte
	err error
}

func (r *pbReader) varint() uint64 {
	var v uint64
	for shift := uint(0); shift < 64; shift += 7 {
		if len(r.b) == 0 {
			r.err = io.ErrUnexpectedEOF
			return 0
		}
		c := r.b[0]
		r.b = r.b[1:]
		v |= uint64(c&0x7F) << shift
		if c < 0x80 {
			return v
		}
	}
	r.err = errors.New("varint too long")
	return 0
}

// field reads the next key and, for length-delimited fields, the payload.
func (r *pbReader) field() (num int, wire int, v uint64, data []byte) {
	key := r.varint()
	num, wire = int(key>>3), int(key&7)
	switch wire {
	case 0:
		v = r.varint()
	case 1:
		if len(r.b) < 8 {
			r.err = io.ErrUnexpectedEOF
			return
		}
		r.b = r.b[8:]
	case 2:
		n := r.varint()
		if n > uint64(len(r.b)) {
			r.err = io.ErrUnexpectedEOF
			return
		}
		data, r.b = r.b[:n], r.b[n:]
	case 5:
		if len(r.b) < 4 {
			r.err = io.ErrUnexpectedEOF
			return
		}
		r.b = r.b[4:]
	default:
		r.err = fmt.Errorf("unsupported wire type %d", wire)
	}
	return
}

// ints appends a repeated integer field, packed or not.
func ints(dst []uint64, wire int, v uint64, data []byte) ([]uint64, error) {
	if wire == 0 {
		return append(dst, v), nil
	}
	r := pbReader{b: data}
	for len(r.b) > 0 && r.err == nil {
		dst = append(dst, r.varint())
	}
	return dst, r.err
}

type pbSample struct{ locs, vals []uint64 }
type pbLocation struct{ funcs []uint64 } // innermost (inlined) first
type pbType struct{ typ, unit int }

// Flame decodes a pprof profile and builds the flame tree for the sample
// type named want (or the profile's default, or its last).
func Flame(gz []byte, want string) (*ProfileSnap, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	var (
		types    []pbType
		samples  []pbSample
		locs     = map[uint64]pbLocation{}
		funcName = map[uint64]int{}
		strs     []string
		defType  = -1
	)
	r := pbReader{b: raw}
	for len(r.b) > 0 && r.err == nil {
		num, _, v, data := r.field()
		if r.err != nil {
			break
		}
		switch num {
		case 1: // sample_type
			var t pbType
			m := pbReader{b: data}
			for len(m.b) > 0 && m.err == nil {
				n, _, x, _ := m.field()
				if n == 1 {
					t.typ = int(x)
				} else if n == 2 {
					t.unit = int(x)
				}
			}
			types = append(types, t)
		case 2: // sample
			var s pbSample
			m := pbReader{b: data}
			for len(m.b) > 0 && m.err == nil {
				n, w, x, d := m.field()
				switch n {
				case 1:
					s.locs, err = ints(s.locs, w, x, d)
				case 2:
					s.vals, err = ints(s.vals, w, x, d)
				}
				if err != nil {
					return nil, err
				}
			}
			samples = append(samples, s)
		case 4: // location
			var id uint64
			var l pbLocation
			m := pbReader{b: data}
			for len(m.b) > 0 && m.err == nil {
				n, _, x, d := m.field()
				switch n {
				case 1:
					id = x
				case 4: // line
					ln := pbReader{b: d}
					for len(ln.b) > 0 && ln.err == nil {
						if k, _, fx, _ := ln.field(); k == 1 {
							l.funcs = append(l.funcs, fx)
						}
					}
				}
			}
			locs[id] = l
		case 5: // function
			var id uint64
			name := 0
			m := pbReader{b: data}
			for len(m.b) > 0 && m.err == nil {
				n, _, x, _ := m.field()
				switch n {
				case 1:
					id = x
				case 2:
					name = int(x)
				}
			}
			funcName[id] = name
		case 6: // string_table
			strs = append(strs, string(data))
		case 14: // default_sample_type
			defType = int(v)
		}
	}
	if r.err != nil {
		return nil, fmt.Errorf("pprof: %w", r.err)
	}
	str := func(i int) string {
		if i >= 0 && i < len(strs) {
			return strs[i]
		}
		return ""
	}
	if len(types) == 0 {
		return nil, errors.New("pprof: no sample types")
	}
	idx := len(types) - 1
	for i, t := range types {
		if str(t.typ) == want || (want == "" && defType > 0 && t.typ == defType) {
			idx = i
		}
	}
	snap := &ProfileSnap{Sample: str(types[idx].typ), Unit: str(types[idx].unit)}
	root := &FlameNode{Name: "all", kids: map[string]*FlameNode{}}
	flat, cum := map[string]int64{}, map[string]int64{}
	for _, s := range samples {
		if idx >= len(s.vals) {
			continue
		}
		v := int64(s.vals[idx])
		if v == 0 {
			continue
		}
		root.Value += v
		// s.locs is leaf first; walk from the outermost caller.
		var stack []string
		for i := len(s.locs) - 1; i >= 0; i-- {
			l := locs[s.locs[i]]
			for j := len(l.funcs) - 1; j >= 0; j-- {
				stack = append(stack, str(funcName[l.funcs[j]]))
			}
		}
		n := root
		seen := map[string]bool{}
		for _, name := range stack {
			c := n.kids[name]
			if c == nil {
				c = &FlameNode{Name: name, kids: map[string]*FlameNode{}}
				n.kids[name] = c
			}
			c.Value += v
			n = c
			if !seen[name] { // recursion counts once toward cum
				cum[name] += v
				seen[name] = true
			}
		}
		if len(stack) > 0 {
			flat[stack[len(stack)-1]] += v
		}
	}
	snap.Total = root.Value
	finish(root, root.Value/500) // drop boxes under 0.2%: too thin to see
	snap.Tree = root
	for name, c := range cum {
		snap.Top = append(snap.Top, TopRow{Name: name, Flat: flat[name], Cum: c})
	}
	sort.Slice(snap.Top, func(i, j int) bool {
		if snap.Top[i].Flat != snap.Top[j].Flat {
			return snap.Top[i].Flat > snap.Top[j].Flat
		}
		return snap.Top[i].Cum > snap.Top[j].Cum
	})
	if len(snap.Top) > 30 {
		snap.Top = snap.Top[:30]
	}
	return snap, nil
}

// finish turns the child maps into sorted slices, dropping boxes below min.
func finish(n *FlameNode, min int64) {
	for _, c := range n.kids {
		if c.Value >= min && c.Value > 0 {
			finish(c, min)
			n.Children = append(n.Children, c)
		}
	}
	n.kids = nil
	sort.Slice(n.Children, func(i, j int) bool { return n.Children[i].Name < n.Children[j].Name })
}
