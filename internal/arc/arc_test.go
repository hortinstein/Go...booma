package arc

import (
	"encoding/binary"
	"testing"

	"bogoma/internal/prs"
)

func TestBMLAndGSL(t *testing.T) {
	model, tex := []byte("NJCM model bytes, repeated repeated repeated"), []byte("PVMH textures")
	cm, ct := prs.Compress(model), prs.Compress(tex)
	bml := make([]byte, 0x800)
	binary.LittleEndian.PutUint32(bml[4:], 2)
	entry := func(i int, name string, cs, size, ts, tsize int) {
		e := bml[0x40+i*0x40:]
		copy(e, name)
		binary.LittleEndian.PutUint32(e[0x20:], uint32(cs))
		binary.LittleEndian.PutUint32(e[0x28:], uint32(size))
		binary.LittleEndian.PutUint32(e[0x2C:], uint32(ts))
		binary.LittleEndian.PutUint32(e[0x30:], uint32(tsize))
	}
	entry(0, "a.nj", len(cm), len(model), len(ct), len(tex))
	entry(1, "b.njm", len(cm), len(model), 0, 0)
	pad := func() {
		for len(bml)%0x20 != 0 {
			bml = append(bml, 0)
		}
	}
	bml = append(bml, cm...)
	pad()
	bml = append(bml, ct...)
	pad()
	bml = append(bml, cm...)
	files, err := BML(bml)
	if err != nil {
		t.Fatal(err)
	}
	f, ok := Find(files, "A.NJ")
	if !ok {
		t.Fatal("a.nj not found")
	}
	if d, err := f.Unpack(); err != nil || string(d) != string(model) {
		t.Errorf("unpack: %q %v", d, err)
	}
	if d, err := f.TexData(); err != nil || string(d) != string(tex) {
		t.Errorf("textures: %q %v", d, err)
	}
	if d, _ := files[1].TexData(); d != nil || files[1].Size() != len(model) {
		t.Error("b.njm has textures or wrong size")
	}

	gsl := make([]byte, 0x1000)
	copy(gsl, "x.bml")
	binary.LittleEndian.PutUint32(gsl[0x20:], 1) // sector 1
	binary.LittleEndian.PutUint32(gsl[0x24:], 3)
	copy(gsl[0x800:], "abc")
	g, err := GSL(gsl)
	if err != nil || len(g) != 1 || string(g[0].Data) != "abc" {
		t.Errorf("GSL: %v %v", g, err)
	}
	binary.LittleEndian.PutUint32(gsl[0x24:], 0x9000)
	if _, err := GSL(gsl); err == nil {
		t.Error("member outside the archive accepted")
	}
}
