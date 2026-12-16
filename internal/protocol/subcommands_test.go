package protocol

import "testing"

func TestSwitchFlag(t *testing.T) {
	// 6x05, size 3: entity 0xFFFF, client 0, flag 0x1e on floor 1, set.
	s := Subcommand{Num: SubWriteSwitchFlag, Data: []byte{0x05, 0x03, 0xFF, 0xFF, 0, 0, 0, 0, 0x1e, 0, 1, 1}}
	f, floor, set, ok := s.SwitchFlag()
	if !ok || f != 0x1e || floor != 1 || !set {
		t.Errorf("got %d %d %v %v", f, floor, set, ok)
	}
	s.Data[11] = 0
	if _, _, set, _ := s.SwitchFlag(); set {
		t.Error("cleared flag read as set")
	}
}
