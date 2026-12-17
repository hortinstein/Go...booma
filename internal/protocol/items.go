package protocol

import "encoding/binary"

// Item subcommands: items appearing on the floor and being picked up.
//
// In PSO Ver.2 the game leader's client decides drops: another client asks
// with 6x60, the leader answers everyone with 6x5F. The server only forwards
// these, so it can watch them without changing anything. Layouts follow
// newserv's CommandFormats.hh (DC v2 sizes); the ones marked "checked" were
// compared with a real PSO Ver.2 client.
const (
	SubDeleteItem    = 0x29 // header, u32 item_id (0xFFFFFFFF: meseta), u32 amount (checked)
	SubPlayerDrop    = 0x2A // header, u16 unknown, u16 floor, u32 item_id, f32 x, y, z
	SubPickUp        = 0x59 // header, u16 client_id, u16 floor, u32 item_id (checked)
	SubPickUpRequest = 0x5A // header, u32 item_id, u8 floor, 3 unused (checked)
	SubDropStacked   = 0x5D // header, u16 floor, u16 unused, f32 x, z, item (20 bytes) (checked)
	SubDropItem      = 0x5F // header, u8 floor, u8 source, u16 entity, f32 x, z, u32, item (20 bytes) (checked)
	SubDropRequest   = 0x60 // header, u8 floor, u8 rare table, u16 entity, f32 x, z, ... (checked)
	SubSyncPlayer    = 0x70 // extended header, then the joining player's view of an existing player (G_SyncPlayerDispAndInventory_DC_PC_6x70)
)

// FloorItem is the 20-byte ItemData of an item on the floor: data1[12],
// u32 item_id, data2[4]. For meseta (data1[0] == 4) data2 is the amount.
type FloorItem struct {
	Data1  [12]byte
	ID     uint32
	Data2  [4]byte // mags: photon blasts and colour; meseta: the amount
	Amount int     // meseta only
}

// Raw is the item's 20 bytes as sent: data1, item ID, data2.
func (f FloorItem) Raw() [20]byte {
	var b [20]byte
	copy(b[:12], f.Data1[:])
	binary.LittleEndian.PutUint32(b[12:], f.ID)
	copy(b[16:], f.Data2[:])
	return b
}

// Meseta reports whether the item is a pile of meseta.
func (f FloorItem) Meseta() bool { return f.Data1[0] == 0x04 }

// FloorItemAt reads a FloorItem at off.
func FloorItemAt(d []byte, off int) (FloorItem, bool) {
	if len(d) < off+20 {
		return FloorItem{}, false
	}
	var f FloorItem
	copy(f.Data1[:], d[off:off+12])
	f.ID = U32At(d, off+12)
	copy(f.Data2[:], d[off+16:off+20])
	if f.Meseta() {
		f.Amount = int(U32At(d, off+16))
	}
	return f, true
}

// Drop sources in 6x5F.
const (
	DropFromEnemy = 1
	DropFromBox   = 2
)

// ItemDrop is an item appearing on the floor: 6x5F (an enemy or box drop,
// decided by the leader) or 6x5D (part of a stack dropped by a player).
type ItemDrop struct {
	Floor  int
	Source int // DropFromEnemy, DropFromBox, or 0 for a player's 6x5D
	Entity int // enemy index or object number for 6x5F
	X, Z   float32
	Item   FloorItem
}

// ItemDrop decodes 6x5F and 6x5D.
func (s Subcommand) ItemDrop() (ItemDrop, bool) {
	d := s.Data
	switch s.Num {
	case SubDropItem:
		it, ok := FloorItemAt(d, 0x14)
		if !ok {
			return ItemDrop{}, false
		}
		return ItemDrop{Floor: int(d[4]), Source: int(d[5]), Entity: int(U16At(d, 6)), X: F32At(d, 8), Z: F32At(d, 12), Item: it}, true
	case SubDropStacked:
		it, ok := FloorItemAt(d, 0x10)
		if !ok {
			return ItemDrop{}, false
		}
		return ItemDrop{Floor: int(U16At(d, 4)), X: F32At(d, 8), Z: F32At(d, 12), Item: it}, true
	}
	return ItemDrop{}, false
}

// PlayerDrop is 6x2A: a player puts an inventory item on the floor. Only the
// item ID is sent; the item itself is in the player's inventory.
type PlayerDrop struct {
	ClientID int
	Floor    int
	ItemID   uint32
	X, Z     float32
}

// PlayerDrop decodes 6x2A.
func (s Subcommand) PlayerDrop() (PlayerDrop, bool) {
	d := s.Data
	if s.Num != SubPlayerDrop || len(d) < 0x18 {
		return PlayerDrop{}, false
	}
	return PlayerDrop{ClientID: s.ClientID(), Floor: int(U16At(d, 6)), ItemID: U32At(d, 8), X: F32At(d, 12), Z: F32At(d, 20)}, true
}

// PickUp is 6x59: the leader tells everyone that a player picked an item up.
type PickUp struct {
	ClientID int // who picked it up
	Floor    int
	ItemID   uint32
}

// PickUp decodes 6x59.
func (s Subcommand) PickUp() (PickUp, bool) {
	d := s.Data
	if s.Num != SubPickUp || len(d) < 0x0C {
		return PickUp{}, false
	}
	return PickUp{ClientID: int(U16At(d, 4)), Floor: int(U16At(d, 6)), ItemID: U32At(d, 8)}, true
}

// PlayerSync is the part of 6x70 BoGoma reads. When a player joins a game,
// each player already in it describes itself to the newcomer with 6x70,
// including transient state that 61 character data lacks: current HP.
//
// Layout (newserv G_SyncPlayerDispAndInventory_DC_PC_6x70, 0x490 bytes):
// 8-byte extended header {0x70, 0, client_id u16, u32 size}, then
// G_6x70_Base_V1 whose first part is client_id u16, room_id u16,
// game_flags u32, pos xyz f32, angle xyz i32, phase u16, current_hp u16 (at
// 0x22 of the base, 0x2A of the subcommand), bonus HP and TP from materials.
// Not yet checked against a real client.
type PlayerSync struct {
	ClientID  int
	X, Y, Z   float32
	CurrentHP int
}

// PlayerSyncSize is the DC v2 size of 6x70.
const PlayerSyncSize = 0x490

// PlayerSync decodes 6x70.
func (s Subcommand) PlayerSync() (PlayerSync, bool) {
	d := s.Data
	if s.Num != SubSyncPlayer || len(d) < 0x2C || d[1] != 0 {
		return PlayerSync{}, false
	}
	return PlayerSync{ClientID: int(U16At(d, 2)), X: F32At(d, 0x10), Y: F32At(d, 0x14), Z: F32At(d, 0x18), CurrentHP: int(U16At(d, 0x2A))}, true
}

// Builders for the mock client and tests.

// BuildDropItem builds 6x5F: an item dropping from an enemy or box.
func BuildDropItem(floor, source int, entity uint16, x, z float32, it FloorItem) []byte {
	b := &Builder{}
	b.U8(SubDropItem).U8(0x2C / 4).U16(0).U8(byte(floor)).U8(byte(source)).U16(entity).F32(x).F32(z).U32(0)
	b.Bytes(it.Data1[:]).U32(it.ID).Bytes(it.data2())
	return b.U32(0).B
}

// data2 is the item's last four bytes: the amount for meseta, else Data2.
func (f FloorItem) data2() []byte {
	if f.Meseta() {
		return (&Builder{}).U32(uint32(f.Amount)).B
	}
	return f.Data2[:]
}

// BuildDropStacked builds the DC v2 6x5D (newserv G_DropStackedItem_DC_6x5D,
// 0x24 bytes): an item appearing on the floor that no enemy or box dropped.
// newserv's $item sends this from the server with client ID 0 in the header
// and an item ID from 0xCC000000 up, a range no client allocates from.
func BuildDropStacked(floor int, x, z float32, it FloorItem) []byte {
	b := &Builder{}
	b.U8(SubDropStacked).U8(0x24 / 4).U16(0).U16(uint16(floor)).U16(0).F32(x).F32(z)
	return b.Bytes(it.Data1[:]).U32(it.ID).Bytes(it.data2()).B
}

// BuildPickUp builds 6x59: client picked up item id.
func BuildPickUp(clientID, floor int, id uint32) []byte {
	return (&Builder{}).U8(SubPickUp).U8(3).U16(uint16(clientID)).U16(uint16(clientID)).U16(uint16(floor)).U32(id).B
}

// BuildPlayerSync builds a minimal 6x70 (DC v2 size) carrying client's
// position and current HP; the rest is zero.
func BuildPlayerSync(clientID int, x, y, z float32, hp int) []byte {
	d := make([]byte, PlayerSyncSize)
	b := &Builder{}
	b.U8(SubSyncPlayer).U8(0).U16(uint16(clientID)).U32(PlayerSyncSize).U16(uint16(clientID)).U16(0).U32(0).F32(x).F32(y).F32(z)
	copy(d, b.B)
	d[0x2A], d[0x2B] = byte(hp), byte(hp>>8)
	return d
}
