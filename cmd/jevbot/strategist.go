package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"

	"bogoma/internal/jev"
)

// The strategist is the top tier (-strategist claude): Claude, through the
// Claude Code CLI (claude -p), picks a standing goal from the same priced
// floor-level options Jev is offered. The pilot then carries that goal out
// again and again against fresh state, with no model in the loop, and Jev
// takes over for fights. Claude is asked again only when the pilot can't
// go on: at the start, when the goal stops being offered, after two
// failures in a row (stuck), after a death, or after goalTTL as a check-in.

const (
	goalTTL      = 4 * time.Minute
	goalFailures = 2
)

const strategistPrompt = `You are the strategist for a bot playing Phantasy Star Online Ver.2 on a real Dreamcast client.
Three tiers run the character:
1. You pick a standing goal: one of the option keys listed, each priced by code.
2. A deterministic pilot carries that goal out over and over (walking the map's routes, opening doors), re-reading state each time, with no model in the loop.
3. A fast decision model picks every move once an enemy is close.
You are asked again only when the pilot can't go on: at the start, when your goal is no longer offered, when it failed twice in a row (stuck), after a death, or every few minutes as a check-in.
Pick the option that best serves the goal in the state, using what happened since you were last asked. If the pilot got stuck doing something, prefer a different option unless the events show why it will work now. Reply with the option key and one or two sentences of reasoning.`

var (
	strategist  = flag.String("strategist", "jev", `who picks floor-level goals: "jev" (Jev, every turn) or "claude" (Claude picks a standing goal; a pilot carries it out; Jev fights)`)
	claudeModel = flag.String("claude-model", "", "model for the claude CLI (default: the CLI's)")
	claudeMax   = flag.Float64("claude-budget", 2.00, "stop after Claude's calls add up to this many USD (as the CLI reports them)")
)

// goal is the standing goal and what has happened to it.
type goal struct {
	key    string
	since  time.Time
	fails  int
	events []string // since Claude was last asked, oldest first
}

func (g *goal) note(s string) {
	g.events = append(g.events, time.Now().Format("15:04:05")+" "+s)
	if len(g.events) > 20 {
		g.events = g.events[len(g.events)-20:]
	}
}

// tiered is one turn of the three-tier loop for a playable context.
func (b *bot) tiered(ctx context.Context, c jev.Context) {
	g := &b.goal
	asked := ""
	switch {
	case g.key == "":
		asked = "start"
		if b.lastEscalation != "" {
			asked, b.lastEscalation = b.lastEscalation, ""
		}
	case find(c.Options, g.key) == nil:
		asked = fmt.Sprintf("the goal %s is no longer offered", g.key)
	case g.fails >= goalFailures:
		asked = fmt.Sprintf("stuck: %s failed %d times in a row", g.key, g.fails)
	case time.Since(g.since) > goalTTL:
		asked = fmt.Sprintf("check-in: %s has been the goal for %.0f minutes", g.key, time.Since(g.since).Minutes())
	}
	if asked != "" {
		if b.claudeCost >= *claudeMax {
			log.Printf("Claude budget of $%.2f reached", *claudeMax)
			b.stopAll = true
			return
		}
		b.event("claude", "asked: "+asked)
		shot, s := b.look()
		dec, o := b.askClaude(ctx, c, asked)
		dec.Sight = &s
		if o == nil {
			post(dec, shot)
			sleep(ctx, 5*time.Second)
			return
		}
		*g = goal{key: o.Key, since: time.Now()}
		b.event("claude", fmt.Sprintf("goal: %s (%s)", o.Key, dec.Why))
		dec.Outcome = b.pilot(ctx, *o)
		post(dec, shot)
		return
	}
	o := find(c.Options, g.key)
	shot, s := b.look()
	dec := jev.Decision{Time: time.Now(), Run: *run, Session: b.session, Name: b.name, By: "pilot", Mode: "pilot",
		Facts: c.Facts, State: c.State, Options: []jev.Option{*o}, Choice: o.Key, Taken: o.Key, Sight: &s}
	start := time.Now()
	dec.Outcome = b.pilot(ctx, *o)
	dec.LatencyMs = int(time.Since(start).Milliseconds())
	post(dec, shot)
}

// pilot carries out one option and keeps the goal's failure count.
func (b *bot) pilot(ctx context.Context, o jev.Option) string {
	b.event("pilot", "carrying out "+o.Key)
	out := b.execute(ctx, o)
	b.event("pilot", o.Key+": "+out)
	g := &b.goal
	g.note(o.Key + ": " + out)
	failed := false
	for _, w := range []string{"stalled", "gave up", "blocked", "lost position", "no enemy on the radar"} {
		if strings.Contains(out, w) {
			failed = true
		}
	}
	if failed {
		g.fails++
	} else {
		g.fails = 0
	}
	switch {
	case strings.Contains(out, "died"):
		b.lastEscalation = "the character died doing " + o.Key
		g.key = ""
	case strings.Contains(out, "stuck"):
		b.lastEscalation = "stuck: " + o.Key + " led to a fight whose enemies can't be reached"
		g.key = ""
	}
	return out
}

type claudeReply struct {
	Result           string          `json:"result"`
	StructuredOutput json.RawMessage `json:"structured_output"`
	TotalCostUSD     float64         `json:"total_cost_usd"`
	IsError          bool            `json:"is_error"`
	Usage            struct {
		InputTokens  int `json:"input_tokens"`
		CacheRead    int `json:"cache_read_input_tokens"`
		CacheCreated int `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

// askClaude puts the floor-level question to Claude and returns the
// decision record and the option it chose.
func (b *bot) askClaude(ctx context.Context, c jev.Context, asked string) (jev.Decision, *jev.Option) {
	dec := jev.Decision{Time: time.Now(), Run: *run, Session: b.session, Name: b.name, By: "claude", Mode: "goal",
		Facts: c.Facts, State: c.State, Options: c.Options, Asked: asked}
	keys := []string{}
	var opts strings.Builder
	for _, o := range c.Options {
		if o.Key == "none_good" {
			continue
		}
		keys = append(keys, o.Key)
		fmt.Fprintf(&opts, "- %s: %s\n", o.Key, o.Description)
	}
	if len(keys) == 0 {
		dec.Error = "no options"
		return dec, nil
	}
	state, _ := json.MarshalIndent(c.State, "", " ")
	events := "(none yet)"
	if len(b.goal.events) > 0 {
		events = strings.Join(b.goal.events, "\n")
	}
	q := fmt.Sprintf("Why you are being asked: %s\nYour last goal: %s\n\nWhat happened since you were last asked:\n%s\n\nState:\n%s\n\nOptions:\n%s",
		asked, map[bool]string{true: "(none)", false: b.goal.key}[b.goal.key == ""], events, state, opts.String())
	schema, _ := json.Marshal(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"choice": map[string]any{"type": "string", "enum": keys},
			"why":    map[string]any{"type": "string"},
		},
		"required": []string{"choice", "why"},
	})
	args := []string{"-p", "--output-format", "json", "--tools", "", "--no-session-persistence",
		"--setting-sources", "", "--strict-mcp-config", "--system-prompt", strategistPrompt, "--json-schema", string(schema)}
	if *claudeModel != "" {
		args = append(args, "--model", *claudeModel)
	}
	cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "claude", args...)
	cmd.Stdin = strings.NewReader(q)
	cmd.Dir = os.TempDir() // no project files, CLAUDE.md or settings
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	start := time.Now()
	err := cmd.Run()
	dec.LatencyMs = int(time.Since(start).Milliseconds())
	var r claudeReply
	if err == nil {
		err = json.Unmarshal(out.Bytes(), &r)
	}
	if err == nil && r.IsError {
		err = fmt.Errorf("%s", r.Result)
	}
	var pick struct{ Choice, Why string }
	if err == nil {
		raw := r.StructuredOutput
		if len(raw) == 0 {
			raw = json.RawMessage(r.Result)
		}
		err = json.Unmarshal(raw, &pick)
	}
	if err != nil {
		dec.Error = fmt.Sprintf("claude: %v %s", err, strings.TrimSpace(errb.String()))
		log.Printf("Claude not answering: %s", dec.Error)
		return dec, nil
	}
	dec.Choice, dec.Why = pick.Choice, pick.Why
	dec.Probabilities = map[string]float64{pick.Choice: 1}
	dec.Tokens = r.Usage.InputTokens + r.Usage.CacheRead + r.Usage.CacheCreated
	dec.CostUSD = r.TotalCostUSD
	b.claudeCost += r.TotalCostUSD
	b.claudeCalls++
	o := find(c.Options, pick.Choice)
	if o == nil {
		dec.Error = "Claude chose an option that was not offered: " + pick.Choice
		return dec, nil
	}
	dec.Taken = o.Key
	log.Printf("[goal] claude picked %s in %d ms, $%.4f (asked: %s): %s", o.Key, dec.LatencyMs, r.TotalCostUSD, asked, pick.Why)
	return dec, o
}
