package protocol

import "math"

// Subcommand is one game subcommand inside a 60/62/6C/6D packet.
//
// Header forms:
//
//	XX SS ....               SS = size in 4-byte words (whole subcommand)
//	XX 00 ?? ?? TT TT TT TT  extended form: TT = size in bytes (for >= 0x400)
type Subcommand struct {
	Num  byte
	Data []byte // the whole subcommand, including its header
}

// SplitSubcommands splits a game-command payload into its subcommands.
// Clients normally send one per packet, but the format allows several.
func SplitSubcommands(p []byte) []Subcommand {
	var out []Subcommand
	for len(p) >= 4 {
		size := int(p[1]) * 4
		if size == 0 {
			size = int(U32At(p, 4))
		}
		if size < 4 || size > len(p) {
			// Malformed or padded tail: treat the rest as one subcommand.
			out = append(out, Subcommand{Num: p[0], Data: p})
			break
		}
		out = append(out, Subcommand{Num: p[0], Data: p[:size]})
		p = p[size:]
	}
	return out
}

// ClientIDOf returns the client ID in a G_ClientIDHeader-style subcommand.
func (s Subcommand) ClientID() int { return int(U16At(s.Data, 2)) }

// EnemyHit decodes 6x0A: entity_id(enemy, 0x1000+), enemy_index, total_damage, game_flags.
type EnemyHit struct {
	EntityID    uint16
	EnemyIndex  uint16
	TotalDamage uint16
	Flags       uint32
}

func (s Subcommand) EnemyHit() (EnemyHit, bool) {
	if s.Num != SubEnemyState || len(s.Data) < 12 {
		return EnemyHit{}, false
	}
	return EnemyHit{
		EntityID:    U16At(s.Data, 2),
		EnemyIndex:  U16At(s.Data, 4),
		TotalDamage: U16At(s.Data, 6),
		Flags:       U32At(s.Data, 8),
	}, true
}

// Dead reports whether the enemy flagged itself as dead.
func (e EnemyHit) Dead() bool { return e.Flags&EnemyFlagDead != 0 }

// PlayerHit decodes 6x4B/6x4C: client_id, angle, current_hp, velocity.
type PlayerHit struct {
	ClientID  int
	CurrentHP uint16
}

func (s Subcommand) PlayerHit() (PlayerHit, bool) {
	if (s.Num != SubHitMinor && s.Num != SubHitMajor) || len(s.Data) < 8 {
		return PlayerHit{}, false
	}
	return PlayerHit{ClientID: s.ClientID(), CurrentHP: U16At(s.Data, 6)}, true
}

// Position is decoded from 6x3E/6x3F (floor + xyz), 6x40/6x42 (xz only),
// and 6x20 (floor + xyz).
type Position struct {
	ClientID int
	Floor    int // -1 if not present in this subcommand
	X, Y, Z  float32
}

func (s Subcommand) Position() (Position, bool) {
	d := s.Data
	switch s.Num {
	case SubStopMoving, SubSetPosition:
		if len(d) < 0x18 {
			return Position{}, false
		}
		return Position{ClientID: s.ClientID(), Floor: int(int16(U16At(d, 8))), X: F32At(d, 0x0C), Y: F32At(d, 0x10), Z: F32At(d, 0x14)}, true
	case SubSetPosition20:
		if len(d) < 0x18 {
			return Position{}, false
		}
		return Position{ClientID: s.ClientID(), Floor: int(int32(U32At(d, 4))), X: F32At(d, 8), Y: F32At(d, 12), Z: F32At(d, 16)}, true
	case SubWalk, SubRun:
		if len(d) < 0x0C {
			return Position{}, false
		}
		return Position{ClientID: s.ClientID(), Floor: -1, X: F32At(d, 4), Z: F32At(d, 8), Y: float32(math.NaN())}, true
	}
	return Position{}, false
}

// FloorChange decodes 6x1F / 6x21 (client_id, i32 floor).
func (s Subcommand) FloorChange() (clientID, floor int, ok bool) {
	if (s.Num != SubSetFloor && s.Num != SubInterLevelWarp) || len(s.Data) < 8 {
		return 0, 0, false
	}
	return s.ClientID(), int(int32(U32At(s.Data, 4))), true
}

// Builders used by the mock client to generate realistic traffic.

func BuildSetPosition(clientID int, floor int16, x, y, z float32) []byte {
	b := &Builder{}
	b.U8(SubSetPosition).U8(0x18 / 4).U16(uint16(clientID)).U16(0).U16(0).U16(uint16(floor)).U16(0).F32(x).F32(y).F32(z)
	return b.B
}

func BuildEnemyHit(enemyIndex, totalDamage uint16, dead bool) []byte {
	flags := uint32(0x20000200)
	if dead {
		flags |= EnemyFlagDead
	}
	b := &Builder{}
	b.U8(SubEnemyState).U8(3).U16(0x1000 + enemyIndex).U16(enemyIndex).U16(totalDamage).U32(flags)
	return b.B
}

func BuildPlayerHit(clientID int, currentHP uint16) []byte {
	b := &Builder{}
	b.U8(SubHitMinor).U8(4).U16(uint16(clientID)).U16(0).U16(currentHP).F32(0).F32(0)
	return b.B
}

func BuildPlayerDied(clientID int) []byte {
	b := &Builder{}
	b.U8(SubPlayerDied).U8(2).U16(uint16(clientID)).U32(0)
	return b.B
}

func BuildFloorChange(clientID int, floor int32) []byte {
	b := &Builder{}
	b.U8(SubSetFloor).U8(2).U16(uint16(clientID)).U32(uint32(floor))
	return b.B
}

// FloorNames maps Episode 1 floor numbers to names.
var FloorNames = []string{
	"Pioneer 2", "Forest 1", "Forest 2", "Caves 1", "Caves 2", "Caves 3",
	"Mines 1", "Mines 2", "Ruins 1", "Ruins 2", "Ruins 3",
	"Dragon", "De Rol Le", "Vol Opt", "Dark Falz", "Lobby", "Battle 1", "Battle 2",
}

func FloorName(f int) string {
	if f >= 0 && f < len(FloorNames) {
		return FloorNames[f]
	}
	return "Floor ?"
}

// BuildWarp builds 6x94, which makes the receiving client warp to floor (Forest
// 1 is 1, Pioneer 2 is 0). Layout from newserv's G_InterLevelWarp_6x94:
// header {0x94, size 2, 0x0000}, u16 floor, 2 unused bytes. Send it with 62
// (flag = the client's ID) so only that client moves.
func BuildWarp(floor uint16) []byte {
	return (&Builder{}).U8(SubWarp).U8(2).U16(0).U16(floor).U16(0).B
}

// BuildUnlockFloor builds 256 6x05 "write switch flag" subcommands that set
// every switch flag on floor, which opens its laser fences and doors (send the
// result with 6C, as it is over 0x400 bytes). It is newserv's $swsetall: each
// entry is {0x05, size 3, entity 0xFFFF (no object), client_id u16, unused
// u16, flag number u16, floor u8, flags u8}; flags 01 = set, 02 = play the room
// unlock sound (only on the first, so it plays once).
func BuildUnlockFloor(floor uint8) []byte {
	b := &Builder{}
	for n := 0; n < 0x100; n++ {
		flags := uint8(0x01)
		if n == 0 {
			flags = 0x03
		}
		b.U8(SubWriteSwitchFlag).U8(3).U16(0xFFFF).U16(0).U16(0).U16(uint16(n)).U8(floor).U8(flags)
	}
	return b.B
}

// Movement builders for server-side bots (newserv CommandFormats.hh).

// BuildStopAt builds 6x3E (G_StopAtPosition_6x3E, 0x18): the player stands
// at a position, facing angle (0x10000 is a full turn).
func BuildStopAt(clientID int, floor int16, x, y, z float32, angle uint16) []byte {
	b := &Builder{}
	b.U8(SubStopMoving).U8(0x18 / 4).U16(uint16(clientID)).U16(0).U16(angle).U16(uint16(floor)).U16(0).F32(x).F32(y).F32(z)
	return b.B
}

// BuildRun builds 6x42 (G_MoveToPosition_6x41_6x42, 0x0C): the player runs
// towards x, z on its floor. Clients send one every few frames while
// running, so a long run is a series of these followed by a 6x3E.
func BuildRun(clientID int, x, z float32) []byte {
	return (&Builder{}).U8(SubRun).U8(0x0C / 4).U16(uint16(clientID)).F32(x).F32(z).B
}

// BuildPlacePlayer builds 6x20 (G_SetPosition_6x20, 0x18): what players
// already in a room answer when a newcomer's 6x1F asks where they are.
func BuildPlacePlayer(clientID int, floor int32, x, y, z float32, angle uint32) []byte {
	b := &Builder{}
	b.U8(SubSetPosition20).U8(0x18 / 4).U16(uint16(clientID)).U32(uint32(floor)).F32(x).F32(y).F32(z).U32(angle)
	return b.B
}
