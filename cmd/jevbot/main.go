// Command jevbot drives a real PSO client (Flycast in RetroArch) with Jev,
// TypeSafe's decision model: each turn it reads what the server knows about
// the character (GET /api/jev/{session}: state and priced options), takes a
// screenshot of the emulator, asks Jev which option, checks the pick was
// offered, presses the pad (xdotool on the emulator's X display) and
// records the decision, screenshot and cost (POST /api/jev/decisions).
//
//	TYPESAFE_API_KEY=... go run ./cmd/jevbot -player Bogo -display :99
//	go run ./cmd/jevbot -player Bogo -dry-run            # declared stand-in, no Jev calls, no cost
//	go run ./cmd/jevbot -player Bogo -dry-run -no-pad    # just show what would be asked
//
// One jevbot per emulator: give each its own -display and character.
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"bogoma/internal/jev"
)

var (
	dash     = flag.String("dash", "http://localhost:8080", "BoGoma dashboard URL")
	player   = flag.String("player", "", "character name to drive (or -session)")
	session  = flag.Int("session", 0, "session id to drive")
	display  = flag.String("display", ":99", "the emulator's X display (pad and screenshots)")
	dryRun   = flag.Bool("dry-run", false, "ask a declared stand-in instead of Jev (no API key, no cost)")
	noPad    = flag.Bool("no-pad", false, "don't press anything: only ask and record")
	noShots  = flag.Bool("no-shots", false, "don't take screenshots")
	run      = flag.String("run", "", "run name for the flight record (default: player and start time)")
	price    = flag.Float64("price", jev.DefaultPricePerMTok, "Jev's price in USD per million input tokens")
	budget   = flag.Float64("budget", 1.00, "stop after spending this many USD on Jev")
	maxTurns = flag.Int("turns", 0, "stop after this many decisions (0: no limit)")
	record   = flag.String("record", "", "record the emulator's screen to this directory (ffmpeg), with captions of each tier's moves")
	minutes  = flag.Float64("minutes", 0, "stop after this many minutes (0: no limit)")
	verbose  = flag.Bool("v", false, "log the pilot's steering")
	steer    = flag.String("steer", "cruise", `how the pilot walks: "cruise" (keys held, steering on the move) or "measured" (a press, then a look where it went)`)
	goTest   = flag.String("goto", "", "only drive the pilot to x,z (on the current floor) and exit: for testing steering")
)

func main() {
	flag.Parse()
	var decider jev.Decider
	if *dryRun {
		decider = nil // the stand-in is built per context from its priors
	} else {
		c, err := jev.NewClient()
		if err != nil {
			log.Fatal(err)
		}
		decider = c
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *minutes > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(*minutes*float64(time.Minute)))
		defer cancel()
	}
	sid, name, err := findSession()
	if err != nil {
		log.Fatal(err)
	}
	if *run == "" {
		*run = fmt.Sprintf("%s-%s", name, time.Now().Format("20060102-1504"))
	}
	b := &bot{session: sid, name: name, decider: decider, fielded: true} // from Pioneer 2, walk to the warp
	log.Printf("driving %s (session %d) on %s; run %s; %s", name, sid, *display, *run, map[bool]string{true: "dry run (stand-in)", false: "asking Jev"}[*dryRun])
	if *record != "" {
		b.rec = startRecorder(*record, *run)
	}
	if *goTest != "" {
		var tx, tz float64
		if _, err := fmt.Sscanf(*goTest, "%f,%f", &tx, &tz); err != nil {
			log.Fatalf("-goto wants x,z: %v", err)
		}
		var cr contextReply
		if getJSON(fmt.Sprintf("/api/jev/%d", b.session), &cr) == nil && strings.Contains(cr.Context.Why, "Pioneer 2") {
			b.inTown = true
		}
		start := time.Now()
		r := b.goTo(ctx, tx, tz, 20, 60*time.Second)
		x, z, _ := b.pos()
		log.Printf("goto %.0f,%.0f: %s after %.1f s, at %.0f,%.0f", tx, tz, r, time.Since(start).Seconds(), x, z)
		b.rec.finish()
		return
	}
	b.loop(ctx)
	log.Printf("done: %d decisions, %d asked, %d tokens, $%.4f", b.turns, b.asked, b.tokens, b.cost)
	if *strategist == "claude" {
		log.Printf("Claude: %d calls, $%.4f (as the CLI reports it)", b.claudeCalls, b.claudeCost)
	}
	b.rec.finish()
}

type bot struct {
	session int
	name    string
	decider jev.Decider

	turns, asked, tokens int
	cost                 float64
	last                 *jev.Decision
	lastWhy              string

	stick // which way each stick direction moves the character, learned

	backoff time.Duration // while Jev isn't answering

	// For fights: what the character is, and what the screen showed.
	fightN       int
	hpSeen       []hpAt
	class, floor string
	level        uint32
	maxHP        int
	monomates    int
	fielded      bool // has been on a field floor this run (so Pioneer 2 means it died or left)
	inTown       bool // walking Pioneer 2: no fights to look out for

	// The three tiers (-strategist claude).
	goal           goal
	lastEscalation string // why Claude is to be asked next, when not obvious
	claudeCost     float64
	claudeCalls    int
	stopAll        bool
	rec            *recorder
	fighting       bool      // in a fight: the pilot's drive doesn't hand off on danger
	noEngageUntil  time.Time // after a fight that couldn't reach its enemies
}

type contextReply struct {
	Context jev.Context `json:"context"`
}

func (b *bot) loop(ctx context.Context) {
	for ctx.Err() == nil {
		if *maxTurns > 0 && b.turns >= *maxTurns {
			return
		}
		if b.cost >= *budget {
			log.Printf("budget of $%.2f reached", *budget)
			return
		}
		var cr contextReply
		if err := getJSON(fmt.Sprintf("/api/jev/%d", b.session), &cr); err != nil {
			log.Printf("context: %v", err)
			sleep(ctx, 3*time.Second)
			continue
		}
		c := cr.Context
		// Dead (the HUD's HP bar empty on two looks): answer the prompt; in
		// Pioneer 2 after a field, walk back to the warp.
		if _, s := b.look(); s.HP == 0 {
			time.Sleep(500 * time.Millisecond)
			if _, s2 := b.look(); s2.HP == 0 && !*noPad {
				b.event("pilot", "dead: answering the prompt and walking back")
				b.revive(ctx)
				b.lastEscalation, b.goal.key = "the character died", ""
				continue
			}
		}
		if !c.Playable && b.fielded && strings.Contains(c.Why, "Pioneer 2") && !*noPad {
			if !b.toRagol(ctx) {
				sleep(ctx, 5*time.Second)
			}
			continue
		}
		if c.Playable {
			b.fielded = true
		}
		if !c.Playable {
			if c.Why != b.lastWhy {
				log.Printf("waiting: %s", c.Why)
				b.lastWhy = c.Why
			}
			sleep(ctx, 3*time.Second)
			continue
		}
		b.lastWhy = ""
		b.facts(c)
		// An enemy close on the radar: Jev takes every move until the fight
		// is over (cmd/jevbot/fight.go).
		if _, s := b.look(); s.Radar && nearBlip(s) < engageAt && time.Now().After(b.noEngageUntil) {
			b.event("jev", "enemy close: Jev takes every move")
			r := b.fightLoop(ctx)
			b.event("jev", r)
			b.goal.note("fight: " + r)
			if strings.Contains(r, "died") {
				b.lastEscalation, b.goal.key = "the character died in a fight", ""
			}
			if strings.Contains(r, "stuck") {
				b.lastEscalation, b.goal.key = "stuck in a fight: "+r, ""
			}
			continue
		}
		if *strategist == "claude" {
			b.tiered(ctx, c)
			if b.stopAll {
				return
			}
			continue
		}
		// Hold the last answer while the facts it rested on stand and its
		// fight is not over (jevcraft holds an answer the same way).
		if b.last != nil && b.last.Facts == c.Facts && b.last.Taken != "" && strings.HasPrefix(b.last.Taken, "fight") {
			if o := find(c.Options, b.last.Taken); o != nil && o.Action.Target == actionOf(b.last).Target {
				b.execute(ctx, *o)
				continue
			}
		}
		b.decide(ctx, c)
	}
}

func actionOf(d *jev.Decision) jev.Action {
	if o := find(d.Options, d.Taken); o != nil {
		return o.Action
	}
	return jev.Action{}
}

func find(opts []jev.Option, key string) *jev.Option {
	for i := range opts {
		if opts[i].Key == key {
			return &opts[i]
		}
	}
	return nil
}

// facts keeps what a fight question needs from the floor-level context.
func (b *bot) facts(c jev.Context) {
	if v, ok := c.State.Character["class"].(string); ok {
		b.class = v
	}
	switch v := c.State.Character["level"].(type) {
	case float64:
		b.level = uint32(v)
	case uint32:
		b.level = v
	}
	if v, ok := c.State.Where["floor"].(string); ok {
		b.floor = v
	}
	b.monomates = c.State.Items["Monomate"]
	if hp, ok := c.State.Health["hp"].(string); ok {
		// "23 of about 40 (57%)", or "unknown until ... (about 40 when unhurt)".
		if i := strings.Index(hp, "about "); i >= 0 {
			var m int
			if _, err := fmt.Sscanf(hp[i+6:], "%d", &m); err == nil && m > 0 {
				b.maxHP = m
			}
		}
	}
}

func (b *bot) decide(ctx context.Context, c jev.Context) {
	shot, s := b.look()
	if *noShots {
		shot = nil
	}
	dec, taken := b.ask(ctx, c)
	dec.Sight = &s
	if taken == nil {
		post(dec, shot)
		return
	}
	dec.Outcome = b.execute(ctx, *taken)
	post(dec, shot)
	b.last = &dec
}

// ask puts a context's question to Jev (or the stand-in) and returns the
// decision record and the option to carry out: Jev's pick, or on none_good
// the most likely offered option. No code fallback: when Jev doesn't
// answer, it holds and returns no option.
func (b *bot) ask(ctx context.Context, c jev.Context) (jev.Decision, *jev.Option) {
	dec := jev.Decision{Time: time.Now(), Run: *run, Session: b.session, Name: b.name, Facts: c.Facts, State: c.State, Options: c.Options}
	req := c.Request()
	var d jev.Decider = b.decider
	if d == nil {
		d = jev.StandIn{Priors: c.Priors()}
	}
	dec.By = d.Name()
	start := time.Now()
	resp, err := d.Decide(ctx, req)
	dec.LatencyMs = int(time.Since(start).Milliseconds())
	if err != nil {
		// No code fallback: hold and ask again (jevcraft note 707).
		dec.Error = err.Error()
		b.backoff = min(max(b.backoff*2, 2*time.Second), 30*time.Second)
		log.Printf("Jev not answering (%v); holding %s", err, b.backoff)
		sleep(ctx, b.backoff)
		return dec, nil
	}
	b.backoff = 0
	a := resp.Answers["next"]
	dec.Choice, dec.Probabilities = a.Choice, a.Probabilities
	if dec.Tokens = resp.InputTokens(); dec.Tokens == 0 {
		dec.Tokens, dec.Estimated = jev.EstimateTokens(req), true
	}
	if dec.By == "jev" {
		dec.CostUSD = jev.Cost(dec.Tokens, *price)
	}
	b.turns++
	b.asked++
	b.tokens += dec.Tokens
	b.cost += dec.CostUSD
	// Take only what was offered; on none_good take the most likely listed.
	taken := find(c.Options, a.Choice)
	if taken == nil || a.Choice == "none_good" {
		if taken == nil {
			log.Printf("BUG: Jev chose %q, which was not offered", a.Choice)
		}
		keys := make([]string, 0, len(a.Probabilities))
		for k := range a.Probabilities {
			if k != "none_good" && find(c.Options, k) != nil {
				keys = append(keys, k)
			}
		}
		sort.Slice(keys, func(i, j int) bool { return a.Probabilities[keys[i]] > a.Probabilities[keys[j]] })
		taken = nil
		if len(keys) > 0 {
			taken = find(c.Options, keys[0])
		}
	}
	if taken == nil {
		return dec, nil
	}
	dec.Taken = taken.Key
	mode := "plan"
	if c.Mode != "" {
		mode = c.Mode
	}
	log.Printf("[%s] %s picked %s (%.2f) in %d ms, %d tokens%s, $%.5f; took %s", mode, dec.By, dec.Choice, a.Probabilities[a.Choice], dec.LatencyMs, dec.Tokens,
		map[bool]string{true: " (est.)", false: ""}[dec.Estimated], dec.CostUSD, dec.Taken)
	return dec, taken
}

// ---------- the pad ----------

// Flycast's RetroArch keyboard map (scripts/retroarch-bogoma.cfg and the
// RetroArch defaults): z = A (attack/confirm), x = B, keypad = analog
// stick, q = camera behind the player.
func key(k string, hold time.Duration) {
	if *noPad {
		return
	}
	keyDown(k)
	time.Sleep(hold)
	keyUp(k)
	time.Sleep(120 * time.Millisecond)
}

func (b *bot) execute(ctx context.Context, o jev.Option) string {
	a := o.Action
	if *noPad {
		sleep(ctx, 3*time.Second) // pace the questions when nothing moves
		return "not carried out (-no-pad)"
	}
	limit := time.Duration((a.Seconds*2 + 3) * float64(time.Second))
	switch a.Kind {
	case "hold":
		sleep(ctx, time.Duration(a.Seconds*float64(time.Second)))
		return "held"
	case "walk":
		return b.goTo(ctx, a.X, a.Z, a.Radius, limit)
	case "fight":
		return b.fight(ctx, a, limit)
	case "item":
		// The action palette's B slot holds the Monomates on a new
		// character's palette.
		key("x", 90*time.Millisecond)
		time.Sleep(1500 * time.Millisecond)
		return "used the B palette slot (Monomate)"
	case "use":
		// A console: get to it, face it, press A (twice: the first can be
		// eaten by the end of a run).
		if r := b.goTo(ctx, a.X, a.Z, a.Radius, limit); r == "lost position" {
			return r
		}
		b.face(a.X, a.Z)
		for i := 0; i < 2; i++ {
			key("z", 90*time.Millisecond)
			time.Sleep(700 * time.Millisecond)
		}
		return fmt.Sprintf("pressed A at the console for switch flag %d", a.Target)
	}
	return "unknown action " + a.Kind
}

type snapPlayer struct {
	SessionID int        `json:"session_id"`
	Name      string     `json:"name"`
	Floor     string     `json:"floor"`
	RoomID    uint32     `json:"room_id"`
	Position  [3]float64 `json:"position"`
}

func players() ([]snapPlayer, error) {
	var s struct {
		Players []snapPlayer `json:"players"`
	}
	err := getJSON("/api/snapshot", &s)
	return s.Players, err
}

func (b *bot) me() (snapPlayer, bool) {
	ps, err := players()
	if err != nil {
		return snapPlayer{}, false
	}
	for _, p := range ps {
		if p.SessionID == b.session {
			return p, true
		}
	}
	return snapPlayer{}, false
}

func (b *bot) pos() (float64, float64, bool) {
	p, ok := b.me()
	return p.Position[0], p.Position[2], ok
}

// heading steps forward briefly to learn which way the character faces

// The stick moves the character relative to the camera, and the camera
// swings slowly behind a running character, so no fixed key means a fixed
// direction until the camera-reset trigger (cameraBehind) puts it behind.
// stick learns it instead: each press is measured, and what it did updates
// the camera's direction and which side the left key goes. It only needs a
// forward press and one sideways press to start.
type stick struct {
	cam   float64 // world direction (atan2 z, x) that up moves toward
	known bool
	side  float64 // +1 if right moves toward cam+90 degrees, -1 if cam-90; 0 unknown
	// The way the character last moved (it faces that way): after the
	// camera-reset trigger the camera looks that way too.
	lastMove float64
	moved    bool
	movedAt  time.Time
}

var stickOffset = map[string]float64{"KP_8": 0, "KP_6": math.Pi / 2, "KP_2": math.Pi, "KP_4": -math.Pi / 2}

func (s *stick) dir(k string) float64 {
	// Two keys held together (a diagonal): the stick goes between them.
	if ks := strings.Fields(k); len(ks) == 2 {
		a, b := s.dir(ks[0]), s.dir(ks[1])
		return math.Atan2(math.Sin(a)+math.Sin(b), math.Cos(a)+math.Cos(b))
	}
	off := stickOffset[k]
	if k == "KP_4" || k == "KP_6" {
		off *= s.side
	}
	return angleTo(0, s.cam+off)
}

func (s *stick) learn(k string, moved float64) {
	s.lastMove, s.moved, s.movedAt = moved, true, time.Now()
	if strings.Contains(k, " ") {
		return // a diagonal: only the facing is learned
	}
	switch k {
	case "KP_8", "KP_2":
		s.cam, s.known = angleTo(0, moved-stickOffset[k]), true
	default:
		if !s.known {
			return
		}
		side := 1.0
		if angleTo(s.cam, moved) < 0 {
			side = -1
		}
		if k == "KP_4" {
			side = -side
		}
		s.side = side
		s.cam = angleTo(0, moved-s.dir(k)+s.cam)
	}
}

// press holds a stick key and reports which way the character went.
func (b *bot) press(k string, hold time.Duration) (dir, x, z float64, moved bool) {
	x0, z0, _ := b.pos()
	key(k, hold)
	time.Sleep(250 * time.Millisecond)
	x, z, _ = b.pos()
	if math.Hypot(x-x0, z-z0) < 2 {
		return 0, x, z, false
	}
	return math.Atan2(z-z0, x-x0), x, z, true
}

// best lists the stick keys by how close each goes to direction want.
func (b *bot) best(want float64) []string {
	ks := []string{"KP_8", "KP_6", "KP_2", "KP_4"}
	sort.Slice(ks, func(i, j int) bool {
		return math.Abs(angleTo(b.dir(ks[i]), want)) < math.Abs(angleTo(b.dir(ks[j]), want))
	})
	return ks
}

// calibrate makes sure the camera direction and the sideways sign are known.
func (b *bot) calibrate() {
	for tries := 0; tries < 4 && (!b.known || b.side == 0); tries++ {
		k := "KP_8"
		if b.known {
			k = "KP_6"
		}
		if d, _, _, ok := b.press(k, 250*time.Millisecond); ok {
			b.learn(k, d)
		} else {
			key("KP_2", 300*time.Millisecond)
		}
	}
}

// face turns toward (tx, tz) with a tap of the stick key that goes nearest
// it (a quarter-turn's accuracy; a three-hit combo's arc covers the rest).
func (b *bot) face(tx, tz float64) {
	b.calibrate()
	x, z, ok := b.pos()
	if !ok || b.side == 0 {
		return
	}
	k := b.best(math.Atan2(tz-z, tx-x))[0]
	if d, _, _, ok := b.press(k, 90*time.Millisecond); ok {
		b.learn(k, d)
	}
}

func angleTo(from, to float64) float64 { return math.Mod(to-from+3*math.Pi, 2*math.Pi) - math.Pi }

// fight walks toward the target enemy's spawn point until an enemy shows
// close on the radar, then hands every move to Jev (fightLoop).
func (b *bot) fight(ctx context.Context, a jev.Action, limit time.Duration) string {
	r := b.goTo(ctx, a.X, a.Z, 50, limit)
	if r == "lost position" {
		return r
	}
	if _, s := b.look(); s.Radar && nearBlip(s) < fightOver {
		b.event("jev", "enemy close: Jev takes every move")
		r := b.fightLoop(ctx)
		b.event("jev", r)
		return r
	}
	return r + "; no enemy on the radar there"
}

type roomEnemy struct {
	Name   string `json:"name"`
	Dead   bool   `json:"dead"`
	Damage int    `json:"damage"`
}

type roomState struct {
	enemies map[int]roomEnemy
	hp      *int
}

func (r roomState) dealt() (n int) {
	for _, e := range r.enemies {
		n += e.Damage
	}
	return
}

// room reads the game's enemy state and this character's last HP.
func (b *bot) room() (roomState, bool) {
	p, ok := b.me()
	if !ok || p.RoomID == 0 {
		return roomState{}, false
	}
	var r struct {
		Room struct {
			Enemies []struct {
				Index int `json:"index"`
				roomEnemy
			} `json:"enemies"`
			Members []struct {
				Session int  `json:"session"`
				HP      *int `json:"current_hp"`
			} `json:"members"`
		} `json:"room"`
	}
	if getJSON(fmt.Sprintf("/api/rooms/%d?since=%d", p.RoomID, math.MaxInt32), &r) != nil {
		return roomState{}, false
	}
	st := roomState{enemies: map[int]roomEnemy{}}
	for _, e := range r.Room.Enemies {
		st.enemies[e.Index] = e.roomEnemy
	}
	for _, m := range r.Room.Members {
		if m.Session == b.session {
			st.hp = m.HP
		}
	}
	return st, true
}

// route asks the dashboard for a route from the character to (tx, tz)
// around walls and closed doors; nil when there is none (no grid).
func (b *bot) route(tx, tz float64) [][2]float64 {
	var r struct {
		Path [][2]float64 `json:"path"`
	}
	if err := getJSON(fmt.Sprintf("/api/jev/path/%d?x=%.0f&z=%.0f", b.session, tx, tz), &r); err != nil {
		return nil
	}
	return r.Path
}

// goTo follows the dashboard's route to (tx, tz) around walls, leg by leg,
// asking for a new route when a leg fails. Without a route (no grid
// extracted) it walks straight. The time limit grows with the route.
func (b *bot) goTo(ctx context.Context, tx, tz, radius float64, limit time.Duration) string {
	start := time.Now()
	for tries := 0; tries < 3 && ctx.Err() == nil; tries++ {
		path := b.route(tx, tz)
		if len(path) == 0 {
			return b.walkTo(ctx, tx, tz, radius, limit)
		}
		r := struct{ Path [][2]float64 }{path}
		x, z, ok := b.pos()
		if !ok {
			return "lost position"
		}
		long := 0.0
		for _, p := range r.Path {
			long += math.Hypot(p[0]-x, p[1]-z)
			x, z = p[0], p[1]
		}
		if tries == 0 {
			// Room for turns, blocks and the odd measured press.
			limit = max(limit, time.Duration((long/jev.RunSpeed*1.6+10)*float64(time.Second)))
		}
		result := b.follow(ctx, r.Path, radius, limit-time.Since(start))
		if result == "arrived" || result == "lost position" || result == "enemy close" || result == "hurt" || result == "stopped" || time.Since(start) >= limit {
			return result
		}
	}
	return "gave up walking"
}

// RunPerMs is world units a millisecond at a run.
const RunPerMs = jev.RunSpeed / 1000

// ---------- screenshots and the dashboard ----------

// screenshot grabs the emulator's display at half size as a JPEG.
func screenshot() []byte {
	c := exec.Command("import", "-window", "root", "-resize", "50%", "-quality", "70", "jpg:-")
	c.Env = append(os.Environ(), "DISPLAY="+*display)
	out, err := c.Output()
	if err != nil {
		log.Printf("screenshot: %v", err)
		return nil
	}
	return out
}

func post(d jev.Decision, shot []byte) {
	body := struct {
		jev.Decision
		ShotJPEG string `json:"screenshot_jpeg,omitempty"`
	}{Decision: d}
	if len(shot) > 0 {
		body.ShotJPEG = base64.StdEncoding.EncodeToString(shot)
	}
	b, _ := json.Marshal(body)
	res, err := http.Post(*dash+"/api/jev/decisions", "application/json", bytes.NewReader(b))
	if err != nil {
		log.Printf("record: %v", err)
		return
	}
	res.Body.Close()
}

func getJSON(path string, v any) error {
	res, err := http.Get(*dash + path)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		var e struct {
			Error string `json:"error"`
		}
		json.NewDecoder(res.Body).Decode(&e)
		return fmt.Errorf("%s: %d %s", path, res.StatusCode, e.Error)
	}
	return json.NewDecoder(res.Body).Decode(v)
}

func findSession() (int, string, error) {
	ps, err := players()
	if err != nil {
		return 0, "", fmt.Errorf("dashboard at %s: %v", *dash, err)
	}
	for _, p := range ps {
		if (*session != 0 && p.SessionID == *session) || (*player != "" && strings.EqualFold(p.Name, *player)) {
			return p.SessionID, p.Name, nil
		}
	}
	var names []string
	for _, p := range ps {
		names = append(names, fmt.Sprintf("%s (session %d)", p.Name, p.SessionID))
	}
	return 0, "", fmt.Errorf("no connected player matches -player %q / -session %d; connected: %s", *player, *session, strings.Join(names, ", "))
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
