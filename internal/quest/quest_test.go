package quest

import (
	"bytes"
	"testing"

	"bogoma/internal/prs"
)

func TestBuiltinsBuildAndReimport(t *testing.T) {
	for _, q := range Builtins() {
		f, err := q.Build()
		if err != nil {
			t.Fatal(err)
		}
		// The compressed files must decompress back to the plain ones.
		bin, err := prs.Decompress(f.Bin, 0)
		if err != nil || !bytes.Equal(bin, f.BinPlain) {
			t.Fatalf("%s: bin PRS round trip failed: %v", q.ID, err)
		}
		re, err := Import(q.ID, f.Bin, f.Dat)
		if err != nil {
			t.Fatal(err)
		}
		if re.Name != q.Name || re.Number != q.Number || re.Long != q.Long {
			t.Fatalf("%s: header mismatch: %+v", q.ID, re)
		}
		if re.EnemyCount() != q.EnemyCount() || re.EnemyCount() == 0 {
			t.Fatalf("%s: enemy count %d vs %d", q.ID, re.EnemyCount(), q.EnemyCount())
		}
		if len(re.Strings) != 2 {
			t.Fatalf("%s: expected 2 dialogue strings, found %+v", q.ID, re.Strings)
		}
		// Re-serializing the parsed .dat must give identical bytes.
		if !bytes.Equal(SerializeDat(re.Floors), f.DatPlain) {
			t.Fatalf("%s: dat round trip differs", q.ID)
		}
		// Every event's action offset must land inside the action stream.
		for _, fl := range re.Floors {
			for _, ev := range fl.Events {
				if int(ev.ActionOffset) >= len(fl.Actions) {
					t.Fatalf("%s: event %d action offset out of range", q.ID, ev.ID)
				}
			}
		}
	}
}

func TestEditImportedDialogue(t *testing.T) {
	q := Builtins()[0]
	f, _ := q.Build()
	imp, err := Import("x", f.Bin, f.Dat)
	if err != nil {
		t.Fatal(err)
	}
	origLabels := append([]uint32(nil), imp.Labels...)
	oldLen := imp.Strings[0].Length
	imp.Strings[0].Text = "A much longer replacement line of dialogue for testing."
	imp.Name = "Edited Patrol"
	f2, err := imp.Build()
	if err != nil {
		t.Fatal(err)
	}
	re, err := Import("y", f2.Bin, f2.Dat)
	if err != nil {
		t.Fatal(err)
	}
	if re.Name != "Edited Patrol" || re.Strings[0].Text != imp.Strings[0].Text {
		t.Fatalf("edit not applied: %q / %+v", re.Name, re.Strings)
	}
	if re.Strings[1].Text != imp.Strings[1].Text {
		t.Fatal("second string corrupted")
	}
	// Label 0 (start) precedes the strings and must not move; labels after the
	// edited string must shift by exactly the change in length.
	delta := len(imp.Strings[0].Text) - oldLen
	if re.Labels[0] != origLabels[0] || int(re.Labels[2]) != int(origLabels[2])+delta {
		t.Fatalf("labels not fixed up: %v -> %v", origLabels, re.Labels)
	}
}

func TestCatalogSaveAndReload(t *testing.T) {
	dir := t.TempDir()
	c, errs := NewCatalog(dir)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	q, _ := c.Get("bogoma-booma-hunt")
	q.Name = "Booma Mayhem"
	q.Floors[1].Enemies[0].Type = enemyHildebear
	if _, err := c.Save(q); err != nil {
		t.Fatal(err)
	}
	c2, _ := NewCatalog(dir)
	q2, ok := c2.Get("bogoma-booma-hunt")
	if !ok || q2.Name != "Booma Mayhem" || q2.Floors[1].Enemies[0].Type != enemyHildebear {
		t.Fatalf("edit not persisted: %+v", q2)
	}
	if err := c2.Reset("bogoma-booma-hunt"); err != nil {
		t.Fatal(err)
	}
	q3, _ := c2.Get("bogoma-booma-hunt")
	if q3.Name != "Booma Hunt" {
		t.Fatal("reset failed")
	}
	if _, err := c.Save(&Quest{ID: "x", Name: "this title is far too long for the 32 byte field"}); err == nil {
		t.Fatal("expected length validation error")
	}
}
