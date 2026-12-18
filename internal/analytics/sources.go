package analytics

import (
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"time"

	"bogoma/internal/history"
	"bogoma/internal/protocol"
	"bogoma/internal/recording"
)

var difficulties = []string{"Normal", "Hard", "Very Hard", "Ultimate"}

func difficulty(h *history.History) string {
	if h.Room != nil && int(h.Room.Difficulty) < len(difficulties) {
		return difficulties[h.Room.Difficulty]
	}
	return ""
}

func gameName(h *history.History) string {
	if h.Room != nil {
		return h.Room.Name
	}
	return ""
}

// Sources builds the queryable sources over hs (newest first). packets is
// optional: the raw recordings, read on demand.
func Sources(hs []*history.History, packets *Source) map[string]*Source {
	out := map[string]*Source{
		"events":  eventSource(hs),
		"games":   gameSource(hs),
		"players": playerSource(hs),
	}
	if packets != nil {
		out["packets"] = packets
	}
	return out
}

func eventSource(hs []*history.History) *Source {
	return &Source{Name: "events", Doc: "one row per thing that happened in a game: kills, hits, deaths, drops, pickups, chat, level-ups, floor changes…",
		Fields: []Field{
			{"time", "when (YYYY-MM-DD hh:mm:ss, local time)"}, {"day", "date (YYYY-MM-DD)"}, {"hour", "hour of day, 0-23"},
			{"game", "the game's name"}, {"file", "its recording"}, {"difficulty", "Normal, Hard, Very Hard or Ultimate"},
			{"kind", "join leave quest chat level hit death box wave revive tech discard pickup use equip drop floor damage kill"},
			{"player", "who (empty for drops)"}, {"floor", "floor name, e.g. Forest 1"},
			{"amount", "damage dealt or taken, level reached, meseta dropped"}, {"text", "the timeline line; free words search it"},
		},
		Each: func(yield func(Row) bool) {
			for _, h := range hs {
				names := map[int]string{}
				for _, p := range h.Players {
					names[p.Session] = p.Name
				}
				for i := len(h.Events) - 1; i >= 0; i-- {
					e := h.Events[i]
					t := h.Start.Add(time.Duration(e.T * float64(time.Second)))
					floor := ""
					if e.Floor >= 0 {
						floor = protocol.FloorName(e.Floor)
					}
					r := Row{"time": timeText(t), "day": t.Local().Format("2006-01-02"), "hour": t.Local().Hour(),
						"game": gameName(h), "file": h.File, "difficulty": difficulty(h), "kind": e.Kind,
						"player": names[e.Session], "floor": floor, "amount": e.Amount, "text": e.Text}
					if !yield(r) {
						return
					}
				}
			}
		}}
}

func gameSource(hs []*history.History) *Source {
	return &Source{Name: "games", Doc: "one row per recorded game",
		Fields: []Field{
			{"time", "when it started"}, {"day", "date"}, {"game", "name"}, {"file", "recording"}, {"difficulty", "difficulty"},
			{"minutes", "how long it lasted"}, {"players", "how many took part"}, {"names", "who, comma-separated"},
			{"kills", "enemies defeated"}, {"deaths", "player deaths"}, {"drops", "items that appeared"},
			{"packets", "packets recorded"}, {"text", "name and players, for free words"},
		},
		Each: func(yield func(Row) bool) {
			for _, h := range hs {
				var kills, deaths int
				names := ""
				for i, p := range h.Players {
					kills += p.Kills
					deaths += p.Deaths
					if i > 0 {
						names += ", "
					}
					names += p.Name
				}
				r := Row{"time": timeText(h.Start), "day": h.Start.Local().Format("2006-01-02"), "game": gameName(h), "file": h.File,
					"difficulty": difficulty(h), "minutes": math.Round(h.Seconds/6) / 10, "players": len(h.Players), "names": names,
					"kills": kills, "deaths": deaths, "drops": len(h.Drops), "packets": h.Packets, "text": gameName(h) + " " + names}
				if !yield(r) {
					return
				}
			}
		}}
}

func playerSource(hs []*history.History) *Source {
	return &Source{Name: "players", Doc: "one row per player per game: what they did there",
		Fields: []Field{
			{"time", "when the game started"}, {"day", "date"}, {"game", "name"}, {"file", "recording"}, {"difficulty", "difficulty"},
			{"player", "character name"}, {"class", "HUmar, FOnewearl…"}, {"section_id", "Section ID"}, {"bot", "yes for mock clients and server bots"},
			{"minutes", "time in the game"}, {"level_start", "level on joining"}, {"level_end", "level on leaving"},
			{"kills", "enemies defeated"}, {"damage", "damage dealt"}, {"hits", "hits landed"}, {"times_hit", "hits taken"},
			{"damage_taken", "damage taken"}, {"deaths", "deaths"}, {"distance", "world units walked"}, {"picked_up", "items picked up"},
			{"techs", "techniques cast"}, {"chat", "chat lines"}, {"text", "name, class and game, for free words"},
		},
		Each: func(yield func(Row) bool) {
			for _, h := range hs {
				for _, p := range h.Players {
					left := p.Left
					if left < 0 {
						left = h.Seconds
					}
					bot := "no"
					if p.Bot {
						bot = "yes"
					}
					r := Row{"time": timeText(h.Start), "day": h.Start.Local().Format("2006-01-02"), "game": gameName(h), "file": h.File,
						"difficulty": difficulty(h), "player": p.Name, "class": p.Class, "section_id": p.SectionID, "bot": bot,
						"minutes": math.Round((left-p.Joined)/6) / 10, "level_start": p.LevelStart, "level_end": p.LevelEnd,
						"kills": p.Kills, "damage": p.Damage, "hits": p.Hits, "times_hit": p.TimesHit, "damage_taken": p.DamageTaken,
						"deaths": p.Deaths, "distance": int(math.Round(p.Distance)), "picked_up": p.PickedUp, "techs": p.Techs,
						"chat": p.Chat, "text": p.Name + " " + p.Class + " " + gameName(h)}
					if !yield(r) {
						return
					}
				}
			}
		}}
}

// PacketSource reads packets from the game recordings in files (newest
// first), relative to root. Game commands (60, 62, 6C, 6D) give one row per
// subcommand.
func PacketSource(root *os.Root, files []string) *Source {
	return &Source{Name: "packets", Doc: "one row per packet in the game recordings (one per subcommand inside 60/62/6C/6D); slow over many games, so filter",
		Fields: []Field{
			{"time", "when"}, {"day", "date"}, {"file", "recording"}, {"session", "connection number"}, {"player", "character name"},
			{"dir", "C (client to server) or S (server to client)"}, {"cmd", "command, two hex digits, e.g. 60"}, {"name", "command name"},
			{"sub", "subcommand, two hex digits, e.g. 0A (game commands only)"}, {"subname", "subcommand name"},
			{"size", "bytes"}, {"text", "hex of the (sub)command's first 48 bytes; free words search it"},
		},
		Each: func(yield func(Row) bool) {
			for _, f := range files {
				names := map[int]string{}
				stop := false
				var buf []Row
				err := recording.Read(root, f, func(l recording.Line) error {
					if l.Player != nil {
						names[l.Player.Session] = l.Player.Name
					}
					pkt, ok := l.Packet()
					if !ok {
						return nil
					}
					t := l.Time()
					base := Row{"time": timeText(t), "day": t.Local().Format("2006-01-02"), "file": f, "session": l.S,
						"player": names[l.S], "dir": l.Dir, "cmd": fmt.Sprintf("%02X", pkt.Command), "name": protocol.CommandName(pkt.Command)}
					sub := pkt.Command == protocol.CmdGameCommand || pkt.Command == protocol.CmdTargetCommand ||
						pkt.Command == protocol.CmdLargeBcast || pkt.Command == protocol.CmdLargeTarget
					if !sub {
						r := clone(base)
						r["size"], r["sub"], r["subname"], r["text"] = len(pkt.Payload)+protocol.HeaderSize, "", "", hexHead(pkt.Payload)
						buf = append(buf, r)
						return nil
					}
					for _, s := range protocol.SplitSubcommands(pkt.Payload) {
						r := clone(base)
						r["sub"], r["subname"] = fmt.Sprintf("%02X", s.Num), protocol.SubcommandName(s.Num)
						r["size"], r["text"] = len(s.Data)+2, hexHead(append([]byte{s.Num}, s.Data...))
						buf = append(buf, r)
					}
					return nil
				})
				if err != nil {
					continue
				}
				for i := len(buf) - 1; i >= 0 && !stop; i-- { // newest first, like the other sources
					stop = !yield(buf[i])
				}
				if stop {
					return
				}
			}
		}}
}

func clone(r Row) Row {
	out := make(Row, len(r)+4)
	for k, v := range r {
		out[k] = v
	}
	return out
}

func hexHead(b []byte) string {
	if len(b) > 48 {
		b = b[:48]
	}
	return hex.EncodeToString(b)
}
