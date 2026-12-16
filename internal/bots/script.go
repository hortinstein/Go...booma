package bots

import (
	"fmt"
	"strconv"
	"strings"
)

// A bot's behaviour script is one command per line, run top to bottom and
// then from the top again (unless it ends with "stop"). Blank lines and
// lines starting with # are ignored.
//
//	say <text>              chat to the bot's room ({bot} is its name)
//	wait <seconds>          pause (decimals allowed, at least 0.1)
//	move <x> <z>            run to a spot on the bot's floor
//	goto <player|nearest>   run to stand next to a player in the room
//	face <degrees>          turn on the spot
//	drop <item> [for <player|nearest|everyone>]
//	                        drop an item next to a player (see ParseItem).
//	                        Items only exist in games: a player in a lobby
//	                        gets it the next time they stand in a game.
//	follow <player|nearest> join the game a player is in (the bot leaves
//	                        again when the last real player does)
//	home                    go back to the bot's lobby
//	stop                    end the script (the bot stays and keeps
//	                        answering chat)
const ScriptHelp = `say <text> · wait <seconds> · move <x> <z> · goto <player|nearest> · face <degrees> · drop <item> [for <player|nearest|everyone>] · follow <player|nearest> · home · stop`

// Step is one parsed script line.
type Step struct {
	Line int       `json:"line"`
	Op   string    `json:"op"`
	Text string    `json:"text,omitempty"` // say: the text; goto/drop: the target
	Item string    `json:"item,omitempty"` // drop
	Num  []float64 `json:"num,omitempty"`  // wait: seconds; move: x, z; face: degrees
}

// ParseScript parses a behaviour script; errors name the line.
func ParseScript(src string) ([]Step, error) {
	var out []Step
	for i, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		op, rest, _ := strings.Cut(line, " ")
		op, rest = strings.ToLower(op), strings.TrimSpace(rest)
		st := Step{Line: i + 1, Op: op}
		bad := func(format string, a ...any) ([]Step, error) {
			return nil, fmt.Errorf("script line %d (%s): %s", i+1, line, fmt.Sprintf(format, a...))
		}
		nums := func(n int) error {
			f := strings.Fields(rest)
			if len(f) != n {
				return fmt.Errorf("needs %d number(s)", n)
			}
			for _, s := range f {
				v, err := strconv.ParseFloat(s, 64)
				if err != nil {
					return fmt.Errorf("%q is not a number", s)
				}
				st.Num = append(st.Num, v)
			}
			return nil
		}
		switch op {
		case "say":
			if rest == "" {
				return bad("say what?")
			}
			st.Text = rest
		case "wait":
			if err := nums(1); err != nil {
				return bad("%v", err)
			}
			if st.Num[0] < 0.1 {
				st.Num[0] = 0.1
			}
		case "move":
			if err := nums(2); err != nil {
				return bad("%v", err)
			}
		case "face":
			if err := nums(1); err != nil {
				return bad("%v", err)
			}
		case "goto", "follow":
			if rest == "" {
				return bad("%s whom? (a player's name, or nearest)", op)
			}
			st.Text = rest
		case "drop":
			item, target := rest, "nearest"
			if i := strings.LastIndex(strings.ToLower(rest), " for "); i >= 0 {
				item, target = strings.TrimSpace(rest[:i]), strings.TrimSpace(rest[i+5:])
			}
			if item == "" || target == "" {
				return bad("usage: drop <item> [for <player|nearest|everyone>]")
			}
			st.Item, st.Text = item, target
		case "stop", "home":
		default:
			return bad("unknown command %q (%s)", op, ScriptHelp)
		}
		out = append(out, st)
	}
	return out, nil
}
