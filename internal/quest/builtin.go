package quest

// Built-in starter quests, generated entirely in Go so the Hunter's Guild
// counter works before any quest pack is imported.
//
// Geometry notes: positions in a .dat are relative to a room of the floor's
// map, and the map (Forest 1, layout variation 0) ships on the GD-ROM. The
// room numbers and coordinates below are valid locations in that map: player
// spawn points near the Ragol warp arrival, event-trigger spheres on the main
// path, and enemy spots in rooms 10 and 11. Event-trigger objects
// (TObjEvtCollision, type 0x0008) start a wave event when a player walks into
// their radius; each wave event spawns every enemy with a matching
// (room, wave) pair and, once they are all dead, runs a tiny action script
// (0x0C <event id> = trigger the next wave, 0x01 = stop).

// Object type numbers.
const (
	objPlayerSet   = 0x0000
	objEvtCollide  = 0x0008
	objCityWarp    = 0x0043
	objDoorShop    = 0x0046
	objDoorGuild   = 0x0047
	objDoorWarp    = 0x0048
	objDoorMedical = 0x0049
	enemyHildebear = 0x0040
	enemyRappy     = 0x0041
	enemyWolf      = 0x0043
	enemyBooma     = 0x0044
	boomaGo        = 1 // Booma param6 variants
	boomaGigo      = 2
	angleQuarter   = 0x4000 // angles are 16-bit fractions of a full turn
)

func playerSets(room uint16, source int32, pts [4]Vec3, angle uint32) []Object {
	var out []Object
	for i, p := range pts {
		out = append(out, Object{Type: objPlayerSet, Room: room, Pos: p, Angle: [3]uint32{0, angle, 0},
			Params: [3]float32{float32(i), 1, 1}, IParams: [3]int32{source, 0, 0}})
	}
	return out
}

// pioneer2 returns a minimal Pioneer 2 floor: spawn points, the Ragol warp and
// the four doors (Shop, Hunter's Guild, warp area, Medical Center).
func pioneer2() FloorData {
	objs := playerSets(10, 0, [4]Vec3{{1, 0, -37}, {3, 0, -24}, {2, 0, -50}, {5, 0, -62}}, 0xC000)
	objs = append(objs, playerSets(10, 1, [4]Vec3{{57.8, 0, -268.5}, {66.8, 0, -252.4}, {67.4, 0, -284.9}, {77.1, 0, -269.3}}, 0xC000)...)
	objs = append(objs,
		Object{Type: objCityWarp, Room: 10, Pos: Vec3{132, 1, -265}, Angle: [3]uint32{0, 0x1400, 0}, Params: [3]float32{1, 1, 1}, IParams: [3]int32{1, 0, 0}},
		Object{Type: objDoorMedical, Room: 10, Pos: Vec3{-34.5, 0, -384.5}, Angle: [3]uint32{0, 0xE000, 0}, Params: [3]float32{3, 1, 1}, IParams: [3]int32{1, 0, 0}},
		Object{Type: objDoorShop, Room: 10, Pos: Vec3{-393, 0, -143.5}, Angle: [3]uint32{0, 0x8000, 0}, Params: [3]float32{3, 1, 1}, IParams: [3]int32{1, 0, 0}},
		Object{Type: objDoorGuild, Room: 10, Pos: Vec3{-43, 0, -118}, Angle: [3]uint32{0, 0x8000, 0}, Params: [3]float32{3, 1, 1}, IParams: [3]int32{1, 0, 0}},
		Object{Type: objDoorWarp, Room: 10, Pos: Vec3{26, 0, -266}, Angle: [3]uint32{0, 0x8000, 0}, Params: [3]float32{3, 1, 1}, IParams: [3]int32{1, 0, 0}},
	)
	return FloorData{Floor: 0, Objects: objs}
}

// forest1Base returns Forest 1 spawn points plus two trigger spheres:
// event 111 (near the arrival point, feeds room 11) and 101 (further along
// the path, feeds room 10).
func forest1Base() FloorData {
	objs := playerSets(16, 0, [4]Vec3{{52.7, 7.2, 3.3}, {48.8, 6.5, 27.7}, {53.3, 4.5, 78.4}, {43.4, 5.7, 56.6}}, 0xD000)
	objs = append(objs,
		Object{Type: objEvtCollide, Room: 16, Pos: Vec3{-129.6, 20.1, 74.0}, Angle: [3]uint32{10, 0, 0}, Params: [3]float32{35, 1, 1}, IParams: [3]int32{111, 0, 0}},
		Object{Type: objEvtCollide, Room: 16, Pos: Vec3{-492.9, 9.8, -107.0}, Angle: [3]uint32{10, 0, 0}, Params: [3]float32{35, 1, 1}, IParams: [3]int32{101, 0, 0}},
	)
	return FloorData{Floor: 1, Objects: objs}
}

// actionsChain encodes post-wave actions: trigger `next` (if non-zero), then stop.
func actionsChain(next uint32) []byte {
	if next == 0 {
		return []byte{ActionStop}
	}
	return []byte{ActionTriggerEvent, byte(next), byte(next >> 8), byte(next >> 16), byte(next >> 24), ActionStop}
}

func e(typ uint16, room, wave uint16, x, y, z float32, angle uint32, param6 int16) Enemy {
	return Enemy{Type: typ, Room: room, Wave: wave, Wave2: wave, Pos: Vec3{x, y, z}, Angle: [3]uint32{0, angle, 0}, Param6: param6}
}

// Builtins returns fresh copies of the built-in quests.
func Builtins() []*Quest {
	// --- Quest 1: Forest 1 Patrol -------------------------------------------------
	patrol := forest1Base()
	patrol.Enemies = []Enemy{
		// room 11, wave 1: Rappies and Boomas just past the landing zone
		e(enemyRappy, 11, 1, -19.1, 20.1, 181.5, angleQuarter, 0),
		e(enemyBooma, 11, 1, 19.0, 22.4, 181.2, angleQuarter, 0),
		e(enemyBooma, 11, 1, 57.8, 23.5, 181.4, angleQuarter, 0),
		e(enemyRappy, 11, 1, 101.3, 24.5, 183.5, angleQuarter, 0),
		// room 11, wave 2: Goboomas
		e(enemyBooma, 11, 2, -19.3, 18.5, 127.2, angleQuarter, boomaGo),
		e(enemyBooma, 11, 2, 18.6, 20.3, 127.0, angleQuarter, boomaGo),
		e(enemyBooma, 11, 2, 60.4, 22.2, 126.7, angleQuarter, boomaGo),
		// room 10, wave 1: Savage Wolves further down the path
		e(enemyWolf, 10, 1, 108.6, 32.6, 0.3, 0xF600, 0),
		e(enemyWolf, 10, 1, 74.9, 28.8, -23.7, 0xF600, 0),
		e(enemyWolf, 10, 1, 31.8, 26.2, -38.7, 0xF600, 0),
		// room 10, wave 2: a Hildebear guards the end of the patrol
		e(enemyHildebear, 10, 2, 79.1, 23.5, -102.9, 0xF400, 0),
	}
	patrol.Events = []Event{
		{ID: 111, Room: 11, Wave: 1, Delay: 30, ActionOffset: 0},
		{ID: 1111, Room: 11, Wave: 2, Delay: 30, ActionOffset: 6},
		{ID: 101, Room: 10, Wave: 1, Delay: 1, ActionOffset: 7},
		{ID: 1011, Room: 10, Wave: 2, Delay: 1, ActionOffset: 13},
	}
	patrol.Actions = append(append(append(actionsChain(1111), actionsChain(0)...), actionsChain(1011)...), actionsChain(0)...)

	// --- Quest 2: Booma Hunt --------------------------------------------------------
	hunt := forest1Base()
	hunt.Enemies = []Enemy{
		e(enemyBooma, 11, 1, -19.1, 20.1, 181.5, 0x10000, 0),
		e(enemyBooma, 11, 1, 19.0, 22.4, 181.2, 0x10000, 0),
		e(enemyBooma, 11, 1, 57.8, 23.5, 181.4, 0x10000, 0),
		e(enemyBooma, 11, 1, 101.3, 24.5, 183.5, 0x10000, 0),
		e(enemyBooma, 11, 1, 147.8, 25.4, 189.1, 0x10000, 0),
		e(enemyBooma, 11, 2, 107.6, 23.2, 126.3, 0x10000, boomaGo),
		e(enemyBooma, 11, 2, -19.3, 18.5, 127.2, 0x10000, boomaGo),
		e(enemyBooma, 11, 2, 18.6, 20.3, 127.0, 0x10000, boomaGo),
		e(enemyBooma, 11, 2, 60.4, 22.2, 126.7, 0x10000, boomaGo),
		e(enemyBooma, 11, 3, -15.0, 15.7, 63.8, 0x10000, boomaGigo),
		e(enemyBooma, 11, 3, 63.2, 19.4, 68.1, 0x10000, boomaGigo),
		e(enemyBooma, 11, 3, 145.7, 23.7, 79.8, 0x10000, boomaGigo),
	}
	hunt.Events = []Event{
		{ID: 111, Room: 11, Wave: 1, Delay: 30, ActionOffset: 0},
		{ID: 1111, Room: 11, Wave: 2, Delay: 30, ActionOffset: 6},
		{ID: 1112, Room: 11, Wave: 3, Delay: 30, ActionOffset: 12},
	}
	hunt.Actions = append(append(actionsChain(1111), actionsChain(1112)...), actionsChain(0)...)

	// Dialogue is shown with window_msg, which on a real Ver.2 client draws a
	// white box: $C7 (white) text is invisible there, so lines use $C0
	// (black). Checked on the Pixelbook Go client, 2026-12: $C0-$C6 and $C8
	// show, $C7 doesn't, and $C9 draws nothing at all.
	return []*Quest{
		{
			ID: "bogoma-forest-patrol", Number: 201, Category: "Retrieval", Generated: true, Source: "builtin",
			Name:  "Forest 1 Patrol",
			Short: "Sweep Forest 1\nfor hostiles.",
			Long:  "Client: BoGoma Guild\nQuest:\n Patrol the first\n Forest area and clear\n out Rappies, Boomas\n and Wolves.\nReward: 500 Meseta",
			Dialogue: []string{
				"$C6Guild Clerk:$C0 Thanks for taking\nthe patrol. Use the Ragol warp\nto descend to Forest 1.",
				"$C6Radio:$C0 You're on the ground.\nHostiles reported just ahead.",
			},
			Floors: []FloorData{pioneer2(), patrol},
		},
		{
			ID: "bogoma-booma-hunt", Number: 202, Category: "Extermination", Generated: true, Source: "builtin",
			Name:  "Booma Hunt",
			Short: "Three waves of\nBoomas await.",
			Long:  "Client: BoGoma Guild\nQuest:\n Boomas, Goboomas and\n Gigoboomas are\n overrunning the\n forest. Thin them out.\nReward: 800 Meseta",
			Dialogue: []string{
				"$C6Guild Clerk:$C0 The Boomas are\nrestless. Head to Forest 1.",
				"$C6Radio:$C0 Booma pack detected.\nWatch out for the Gigobooma!",
			},
			Floors: []FloorData{pioneer2(), hunt},
		},
	}
}
