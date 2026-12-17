package protocol

import "testing"

func TestSetLook(t *testing.T) {
	raw := NewCharacterRaw("Robo", 2, 4, 10, 0) // HUcast
	SetLook(raw, Appearance{Costume: 5, Skin: 11, Face: 3, Head: 7, Hair: 4, HairRGB: [3]uint16{300, 20, 30}, ProportionX: 2, ProportionY: 0.25})
	c, err := ParseCharacter(raw)
	if err != nil {
		t.Fatal(err)
	}
	l := c.Look
	// HUcast: no costumes, faces or hair; 9 body colours, 5 heads.
	if l.Costume != 0 || l.Skin != 2 || l.Face != 0 || l.Head != 2 || l.Hair != 0 {
		t.Errorf("not clamped to HUcast: %+v", l)
	}
	if l.HairRGB != [3]uint16{255, 20, 30} || l.ProportionX != 1 || l.ProportionY != 0.25 {
		t.Errorf("colour/proportions: %+v", l)
	}
	if l.ClassFlags != 0x31 || l.NameColor != 0xFFFFFFFF {
		t.Errorf("class flags %#x, name colour %#x", l.ClassFlags, l.NameColor)
	}
	// Every class's default look fits its limits.
	for cl := range ClassLookLimits {
		c, _ := ParseCharacter(NewCharacterRaw("Somebody", byte(cl), 0, 1, 0))
		if c.Look != c.Look.Clamp(cl) {
			t.Errorf("class %d default look %+v is out of range", cl, c.Look)
		}
	}
}

func TestNameColorChecksum(t *testing.T) {
	// Only the 5-bit colour fields count; the x/y mask cancels out.
	a, b := NameColorChecksum(0xFFFF0000, 1, 2), NameColorChecksum(0xFFFF0000, 3, 4)
	if a^0x01020102 != b^0x03040304 {
		t.Errorf("mask does not cancel: %#x %#x", a, b)
	}
	if v := NameColorChecksum(0xFFFF0000, 1, 1) ^ 0x01010101; v != 0x0003E000 {
		t.Errorf("red: %#x", v)
	}
}
