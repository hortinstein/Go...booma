package protocol

import (
	"fmt"
	"strings"
)

// Subcommands that keep enemies and bosses consistent between clients. The
// layouts are newserv's (src/CommandFormats.hh, checked at 9bdb11d); DC v2
// uses the same numbers as later versions. None of these is checked against
// a real Dreamcast yet, and BoGoma only describes them: they are relayed
// untouched like every other subcommand.
//
// Regular enemies have no movement or targeting subcommand: each client runs
// their AI itself from the same map, the same random seed (64 offset 0x108)
// and everyone's positions. Only outcomes are shared: 6x0A (damage and state
// flags), 6x46 (who each strike hit), 6x9C/6x76, and 6x6B when someone joins.
// Bosses are scripted and announce their actions (6x10-6x19).
const (
	SubDragonActions10   = 0x10 // newserv: the client seems never to send 10/11
	SubDragonActions11   = 0x11
	SubDragonActions12   = 0x12 // phase, attack, target client, x, z
	SubDeRolLeActions    = 0x13 // phase, attack
	SubDeRolLeTarget     = 0x14 // phase, attack, target client
	SubVolOptActions     = 0x15 // action, target entity, param, monitor count
	SubVolOptPillars     = 0x16 // pillar order (first = the live one)
	SubSetEntityPosition = 0x17 // sets any entity's position and angle
	SubVolOptPartsHP     = 0x18 // HP of Vol Opt's phase 2 parts
	SubDarkFalzActions   = 0x19 // phase, packed action
	SubAttackTargets     = 0x46 // after each 6x43/44/45 strike: what it hit
	SubSyncEnemies       = 0x6B // leader -> joining player: every enemy's state (compressed)
	SubSetEntitySetFlags = 0x76 // OR set flags into an enemy's or object's set flags
	SubEnemyStatusUlt    = 0x9C // Ultimate only: adds a status effect to an enemy
)

func init() {
	for k, v := range map[byte]string{
		SubDragonActions10: "DragonActions", SubDragonActions11: "DragonActions", SubDragonActions12: "DragonActions",
		SubDeRolLeActions: "DeRolLeActions", SubDeRolLeTarget: "DeRolLeActions", SubVolOptActions: "VolOptActions",
		SubVolOptPillars: "VolOptPillars", SubSetEntityPosition: "SetEntityPosition", SubVolOptPartsHP: "VolOptPartsHP",
		SubDarkFalzActions: "DarkFalzActions", SubAttackTargets: "AttackTargets", SubSyncEnemies: "SyncEnemyState",
		SubSetEntitySetFlags: "SetEntitySetFlags", SubEnemyStatusUlt: "EnemyStatus",
	} {
		subcommandNames[k] = v
	}
}

// enemyFlagNames names the bits of 6x0A game_flags (newserv's comments; a
// few are only verified on later versions).
var enemyFlagNames = []struct {
	bit  uint32
	name string
}{
	{0x1, "poisoned"}, {0x2, "paralyzed"}, {0x4, "shocked"}, {0x8, "slowed"}, {0x10, "confused"}, {0x20, "frozen"},
	{0x100, "missed"}, {0x200, "hit"}, {0x400, "big hit"}, {0x800, "dead"}, {0x1000, "retreating"}, {0x2000, "charging"},
	{0x4000, "photon blast hold"}, {0x20000, "can't attack"}, {0x40000, "untargetable"}, {0x100000, "active"},
	{0x200000, "attacking"}, {0x800000, "on ground"}, {0x2000000, "invisible"}, {0x4000000, "invincible"},
}

// EnemyFlagText lists the named bits set in a 6x0A game_flags value.
func EnemyFlagText(fl uint32) string {
	var s []string
	for _, f := range enemyFlagNames {
		if fl&f.bit != 0 {
			s = append(s, f.name)
		}
	}
	return strings.Join(s, ", ")
}

// entityName says what a G_EntityIDHeader entity id refers to.
func entityName(id uint16) string {
	switch {
	case id <= 0x0C:
		return fmt.Sprintf("client %d", id)
	case id >= 0x1000 && id < 0x4000:
		return fmt.Sprintf("enemy #%d", id-0x1000)
	case id >= 0x4000:
		return fmt.Sprintf("object #%d", id-0x4000)
	}
	return fmt.Sprintf("entity 0x%04X", id)
}

const noTarget = 0xFFFF // boss commands: no target

func targetName(t uint32) string {
	if t&0xFFFF == noTarget {
		return "no target"
	}
	return fmt.Sprintf("client %d", t)
}

// describeEnemySync annotates the subcommands above; ok is false for others.
func describeEnemySync(a *annotator, base int, s Subcommand) (sum string, ok bool) {
	entity := func() uint16 {
		return a.u16(base+2, "entity_id", "0x1000+ = enemy, 0x4000+ = object, 0-12 = client")
	}
	switch s.Num {
	case SubDragonActions10, SubDragonActions11, SubDragonActions12:
		entity()
		ph := a.u16(base+4, "phase", "")
		at := a.u16(base+6, "attack", "index into the boss's attack sequence")
		t := a.u32(base+8, "target_client_id", "0xFFFF = no target")
		if s.Num == SubDragonActions12 {
			a.f32(base+12, "x", "")
			a.f32(base+16, "z", "")
		}
		return fmt.Sprintf("Dragon: phase %d, attack %d at %s", ph, at, targetName(t)), true
	case SubDeRolLeActions, SubDeRolLeTarget:
		entity()
		ph := a.u16(base+4, "phase", "")
		at := a.u16(base+6, "attack", "")
		if s.Num == SubDeRolLeTarget {
			t := a.u32(base+8, "target_client_id", "0xFFFF = no target")
			return fmt.Sprintf("De Rol Le: phase %d, attack %d at %s", ph, at, targetName(t)), true
		}
		return fmt.Sprintf("De Rol Le: phase %d, attack %d", ph, at), true
	case SubVolOptActions:
		entity()
		act := a.u16(base+4, "action", "0 monitors, 1-2 pillars, 3 missiles, 4 laser, 5 heal, 6 capture")
		t := a.u16(base+6, "target_entity_id", "used by actions 3, 4, 6")
		a.u16(base+8, "action_param", "")
		a.u16(base+10, "monitor_count", "")
		names := []string{"traverse monitors", "retract pillars", "pillar lightning", "missiles", "laser + pillar", "heal", "capture + laser"}
		what := fmt.Sprintf("action %d", act)
		if int(act) < len(names) {
			what = names[act]
		}
		if act >= 3 && act != 5 {
			what += " at " + entityName(t)
		}
		return "Vol Opt: " + what, true
	case SubVolOptPillars:
		entity()
		a.raw(base+4, 6, "pillar_order", "first entry is the live (red) pillar")
		a.u16(base+10, "count", "")
		return "Vol Opt: shuffle the pillars", true
	case SubSetEntityPosition:
		id := entity()
		x := a.f32(base+4, "x", "")
		a.f32(base+8, "y", "")
		z := a.f32(base+12, "z", "")
		a.u32(base+16, "angle", "")
		return fmt.Sprintf("Place %s at (%s, %s)", entityName(id), fmtFloat(x), fmtFloat(z)), true
	case SubVolOptPartsHP:
		entity()
		for i, n := range []string{"capture_hp", "pillar_hp", "healing_hp", "missile_hp"} {
			a.u16(base+4+2*i, n, "")
		}
		return "Vol Opt: parts' HP", true
	case SubDarkFalzActions:
		entity()
		ph := a.u16(base+4, "phase", "0xFFFF = no change")
		a.x32(base+8, "packed_action", "0xFFFFFFFF = no change")
		return fmt.Sprintf("Dark Falz: phase %d", ph), true
	case SubAttackTargets:
		cid := a.u16(base+2, "client_id", "the attacker")
		n := a.u32(base+4, "target_count", "the client expects at most 10")
		var hit []string
		for i := 0; i < int(min(n, 10)); i++ {
			off := base + 8 + 4*i
			if 8+4*i+4 > len(s.Data) || !a.has(off, 4) {
				break
			}
			id := a.u16(off, fmt.Sprintf("target %d", i+1), "entity id")
			a.u16(off+2, "hitbox", "")
			hit = append(hit, entityName(id))
		}
		if len(hit) == 0 {
			return fmt.Sprintf("Client %d's strike hit nothing", cid), true
		}
		return fmt.Sprintf("Client %d's strike hit %s", cid, strings.Join(hit, ", ")), true
	case SubSyncEnemies:
		a.u16(base+2, "unused", "")
		a.u32(base+4, "size", "extended subcommand size")
		n := a.u32(base+8, "decompressed_size", "0x0C bytes per enemy: flags, drop id, damage, buffs")
		a.u32(base+12, "compressed_size", "BC0 compression")
		if len(s.Data) > 16 {
			a.raw(base+16, len(s.Data)-16, "enemy_states", "compressed")
		}
		return fmt.Sprintf("Leader sends every enemy's state to the joining player (%d enemies)", n/0x0C), true
	case SubSetEntitySetFlags:
		id := entity()
		a.u16(base+4, "floor", "")
		fl := a.u16(base+6, "flags", "ORed into the entity's set flags")
		return fmt.Sprintf("Set flags 0x%04X on %s", fl, entityName(id)), true
	case SubEnemyStatusUlt:
		id := entity()
		fl := a.x32(base+4, "status_effect", "2 paralysis, 4 shock, 0x10 confuse, 0x20 freeze")
		return fmt.Sprintf("%s: %s (Ultimate)", entityName(id), EnemyFlagText(fl)), true
	}
	return "", false
}
