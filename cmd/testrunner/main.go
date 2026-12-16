// Command testrunner runs the visual test loop from PROMPT.md:
//
//  1. start the BoGoma server (or use one that is already running),
//  2. load a RetroArch save state (Dreamcast at PSO's main menu),
//  3. drive the menus with padbot,
//  4. take RetroArch screenshots and dashboard screenshots,
//  5. check the server saw the expected state (EXPECT lines),
//
// and writes everything to test_artifacts/.
//
//	go run ./cmd/testrunner                                 # all milestone scenarios
//	go run ./cmd/testrunner testdata/scenarios/milestone1_login.pad
//	go run ./cmd/testrunner -server=false                  # server already running
//
// The server it starts keeps its state in test_artifacts/data.
//
//	go run ./cmd/testrunner -mock                          # no emulator: mock client stands in
//
// Extra script commands (besides padbot's):
//
//	SCREENSHOT name    RetroArch screenshot, saved as test_artifacts/screenshots/<scenario>-<name>.png
//	DASHBOARD name [tab]  headless Chromium screenshot of a dashboard tab
//	                   (overview, sessions, characters, combat, controls, runtime, ...)
//	EXPECT cond ...    wait up to 30s for the server snapshot to satisfy cond:
//	                   players>=N  stage=lobby|game|ship|block|login  room~text
//	                   quest=<id>  kills>=N  chat~text
//	MOCK scenario ...  run the mock client (cmd/mockclient) to completion
//	MOCKBG scenario .. start a mock client that stays connected until the scenario ends
//	SET key text...    live config edit through the dashboard API
//	                   (banner, ship, block, greeting, ticker, servername)
//	QUEST_TITLE id text...  rename a quest through the quest editor API
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"bogoma/internal/padbot"
	"bogoma/internal/retroarch"
	"bogoma/internal/world"
)

var (
	startServer = flag.Bool("server", true, "start the server (go run ./cmd/bogoma) for the run")
	loginAddr   = flag.String("login", "127.0.0.1:9100", "login port to wait for")
	dashURL     = flag.String("dashboard", "http://127.0.0.1:8080", "dashboard URL")
	raAddr      = flag.String("retroarch", retroarch.DefaultAddr, "RetroArch command address")
	raShots     = flag.String("ra-screenshots", "test_artifacts/screenshots", "directory RetroArch saves screenshots to (screenshot_directory)")
	outDir      = flag.String("out", "test_artifacts", "artifact directory")
	backend     = flag.String("backend", "auto", "padbot back end: auto | uinput | xdotool | dry")
	mock        = flag.Bool("mock", false, "no emulator: skip pad/RetroArch commands, run MOCK lines and EXPECTs only")
	chromium    = flag.String("chromium", "", "Chromium/Chrome binary for dashboard screenshots (auto-detected)")
	timeout     = flag.Duration("expect-timeout", 30*time.Second, "how long EXPECT waits")
)

type result struct {
	scenario string
	err      error
	shots    []string
	took     time.Duration
}

func main() {
	flag.Parse()
	log.SetFlags(log.Ltime)
	scenarios := flag.Args()
	if len(scenarios) == 0 {
		scenarios, _ = filepath.Glob("testdata/scenarios/milestone*.pad")
		sort.Strings(scenarios)
	}
	if len(scenarios) == 0 {
		log.Fatal("no scenarios")
	}
	os.MkdirAll(filepath.Join(*outDir, "screenshots"), 0o755)
	// Build the binaries once: `go run` does not forward signals to its
	// child, which would leave servers and bots running after the test.
	log.Printf("building bogoma and mockclient into %s", filepath.Join(*outDir, "bin"))
	build := exec.Command("go", "build", "-o", filepath.Join(*outDir, "bin")+string(filepath.Separator), "./cmd/bogoma", "./cmd/mockclient")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		log.Fatalf("build: %v (run testrunner from the repository root)", err)
	}

	if *startServer {
		stop, err := runServer()
		if err != nil {
			log.Fatal(err)
		}
		defer stop()
	}
	if err := waitPort(*loginAddr, 30*time.Second); err != nil {
		log.Fatalf("server not reachable: %v", err)
	}

	ra := retroarch.New(*raAddr)
	var pad padbot.Pad = &padbot.DryPad{}
	if !*mock {
		if st, err := ra.Ping(); err != nil {
			log.Fatalf("%v\nstart RetroArch with scripts/retroarch-bogoma.cfg, or use -mock", err)
		} else {
			log.Printf("retroarch: %s", st)
		}
		p, err := padbot.Open(*backend)
		if err != nil {
			log.Fatal(err)
		}
		pad = p
		defer pad.Close()
	}

	var results []result
	for _, sc := range scenarios {
		res := runScenario(sc, ra, pad)
		results = append(results, res)
		if res.err != nil {
			log.Printf("FAIL %s: %v", sc, res.err)
		} else {
			log.Printf("PASS %s (%v)", sc, res.took.Round(time.Millisecond))
		}
	}
	writeReport(results)
	for _, r := range results {
		if r.err != nil {
			os.Exit(1)
		}
	}
}

func runScenario(path string, ra *retroarch.Client, pad padbot.Pad) (res result) {
	name := strings.TrimSuffix(filepath.Base(path), ".pad")
	res.scenario = name
	start := time.Now()
	defer func() { res.took = time.Since(start) }()
	r := padbot.NewRunner(pad)
	r.Logf = func(f string, a ...any) { log.Printf("  "+name+": "+f, a...) }
	if *mock {
		// No emulator: ignore everything that needs one.
		for _, k := range []string{"LOAD_STATE", "SAVE_STATE", "RESET", "SCREENSHOT"} {
			r.Hooks[k] = func([]string) error { return nil }
		}
		r.Pad = &padbot.DryPad{}
		r.Tap, r.Gap = 0, 0
	} else {
		r.AddRetroArchHooks(ra)
		r.Hooks["SCREENSHOT"] = func(a []string) error {
			label := strings.Join(a, "_")
			if label == "" {
				label = "shot"
			}
			before := time.Now()
			if err := ra.Screenshot(); err != nil {
				return err
			}
			p, err := collectScreenshot(before, fmt.Sprintf("%s-%s.png", name, label))
			if err != nil {
				return err
			}
			res.shots = append(res.shots, p)
			return nil
		}
	}
	r.Hooks["DASHBOARD"] = func(a []string) error {
		label := "dashboard"
		if len(a) > 0 {
			label = a[0]
		}
		p := filepath.Join(*outDir, "screenshots", fmt.Sprintf("%s-dash-%s.png", name, label))
		tab := "sessions"
		if len(a) > 1 {
			tab = a[1]
		}
		if err := dashboardShot(p, tab); err != nil {
			log.Printf("  dashboard screenshot skipped: %v", err)
			return nil
		}
		res.shots = append(res.shots, p)
		return nil
	}
	r.Hooks["EXPECT"] = func(a []string) error { return expect(a) }
	r.Hooks["MOCK"] = func(a []string) error {
		args := []string{"-q", "-login", *loginAddr}
		if len(a) > 0 {
			args = append(args, "-scenario", a[0])
		}
		args = append(args, a[min(1, len(a)):]...)
		cmd := exec.Command(binPath("mockclient"), args...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return cmd.Run()
	}
	var bg []*exec.Cmd
	defer func() {
		for _, c := range bg {
			c.Process.Signal(os.Interrupt)
			c.Wait()
		}
	}()
	r.Hooks["MOCKBG"] = func(a []string) error {
		args := []string{"-q", "-stay", "-login", *loginAddr}
		if len(a) > 0 {
			args = append(args, "-scenario", a[0])
		}
		args = append(args, a[min(1, len(a)):]...)
		cmd := exec.Command(binPath("mockclient"), args...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Start(); err != nil {
			return err
		}
		bg = append(bg, cmd)
		return nil
	}
	r.Hooks["SET"] = func(a []string) error {
		if len(a) < 2 {
			return fmt.Errorf("SET key text")
		}
		return setConfig(a[0], strings.Join(a[1:], " "))
	}
	r.Hooks["QUEST_TITLE"] = func(a []string) error {
		if len(a) < 2 {
			return fmt.Errorf("QUEST_TITLE id text")
		}
		return editQuest(a[0], func(q map[string]any) { q["name"] = strings.Join(a[1:], " ") })
	}
	res.err = r.RunFile(path)
	return res
}

func binPath(name string) string {
	p, _ := filepath.Abs(filepath.Join(*outDir, "bin", name))
	return p
}

func apiJSON(method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, *dashURL+path, body)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s %s: %s", method, path, data)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// setConfig edits one field of the live configuration, like the Server
// Controls tab does.
func setConfig(key, text string) error {
	var c map[string]any
	if err := apiJSON("GET", "/api/config", nil, &c); err != nil {
		return err
	}
	w := c["welcome"].(map[string]any)
	ships := c["ships"].([]any)
	switch key {
	case "banner":
		w["banner"] = text
	case "greeting":
		w["lobby_greeting"] = text
	case "ticker":
		w["ticker_message"] = text
	case "ship":
		ships[0].(map[string]any)["name"] = text
	case "block":
		ships[0].(map[string]any)["blocks"].([]any)[0] = text
	case "servername":
		c["server_name"] = text
	default:
		return fmt.Errorf("unknown key %q", key)
	}
	return apiJSON("PUT", "/api/config", c, nil)
}

func editQuest(id string, fn func(map[string]any)) error {
	var q map[string]any
	if err := apiJSON("GET", "/api/quests/"+id, nil, &q); err != nil {
		return err
	}
	fn(q)
	return apiJSON("PUT", "/api/quests/"+id, q, nil)
}

// collectScreenshot finds the PNG RetroArch wrote after `after` and moves it
// to its final name.
func collectScreenshot(after time.Time, final string) (string, error) {
	dst := filepath.Join(*outDir, "screenshots", final)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(250 * time.Millisecond)
		entries, _ := os.ReadDir(*raShots)
		var newest string
		var newestT time.Time
		for _, e := range entries {
			info, err := e.Info()
			if err != nil || !strings.HasSuffix(e.Name(), ".png") || info.ModTime().Before(after.Add(-time.Second)) {
				continue
			}
			if strings.Contains(e.Name(), "-dash-") || filepath.Join(*raShots, e.Name()) == dst {
				continue
			}
			if info.ModTime().After(newestT) {
				newest, newestT = e.Name(), info.ModTime()
			}
		}
		if newest != "" {
			return dst, os.Rename(filepath.Join(*raShots, newest), dst)
		}
	}
	return "", fmt.Errorf("RetroArch wrote no screenshot to %s (check screenshot_directory)", *raShots)
}

func findChromium() string {
	if *chromium != "" {
		return *chromium
	}
	for _, c := range []string{"/opt/pw-browsers/chromium", "chromium", "chromium-browser", "google-chrome", "google-chrome-stable"} {
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	// Playwright installs (npx playwright install chromium-headless-shell).
	home, _ := os.UserHomeDir()
	for _, pattern := range []string{
		"/opt/pw-browsers/chromium-*/chrome-linux/chrome",
		filepath.Join(home, ".cache/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-linux64/chrome-headless-shell"),
		filepath.Join(home, ".cache/ms-playwright/chromium-*/chrome-linux*/chrome"),
	} {
		if matches, _ := filepath.Glob(pattern); len(matches) > 0 {
			return matches[len(matches)-1]
		}
	}
	return ""
}

func dashboardShot(path, tab string) error {
	bin := findChromium()
	if bin == "" {
		return fmt.Errorf("no chromium found (use -chromium)")
	}
	abs, _ := filepath.Abs(path)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--headless", "--no-sandbox", "--disable-gpu", "--hide-scrollbars",
		"--window-size=1400,900", "--virtual-time-budget=4000", "--screenshot="+abs, *dashURL+"/?static&tab="+tab)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, out)
	}
	return nil
}

func snapshot() (*world.Snapshot, error) {
	r, err := http.Get(*dashURL + "/api/snapshot")
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	var s world.Snapshot
	return &s, json.NewDecoder(r.Body).Decode(&s)
}

// expect polls the snapshot until every condition holds.
func expect(conds []string) error {
	deadline := time.Now().Add(*timeout)
	var last string
	for {
		s, err := snapshot()
		if err == nil {
			ok := true
			for _, c := range conds {
				if good, why := check(s, c); !good {
					ok, last = false, why
					break
				}
			}
			if ok {
				return nil
			}
		} else {
			last = err.Error()
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("not satisfied after %v: %s", *timeout, last)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func check(s *world.Snapshot, cond string) (bool, string) {
	num := func(prefix string) int {
		n, _ := strconv.Atoi(strings.TrimPrefix(cond, prefix))
		return n
	}
	switch {
	case strings.HasPrefix(cond, "players>="):
		return len(s.Players) >= num("players>="), fmt.Sprintf("%d players", len(s.Players))
	case strings.HasPrefix(cond, "stage="):
		want := strings.TrimPrefix(cond, "stage=")
		for _, p := range s.Players {
			if p.Stage == want && !p.Bot {
				return true, ""
			}
		}
		return false, "no (non-bot) player in stage " + want
	case strings.HasPrefix(cond, "room~"):
		for _, r := range s.Rooms {
			if strings.Contains(r.Label, strings.TrimPrefix(cond, "room~")) {
				return true, ""
			}
		}
		return false, "no matching room"
	case strings.HasPrefix(cond, "quest="):
		for _, r := range s.Rooms {
			if r.Quest == strings.TrimPrefix(cond, "quest=") {
				return true, ""
			}
		}
		return false, "quest not running"
	case strings.HasPrefix(cond, "kills>="):
		k := 0
		for _, r := range s.Leaderboard {
			k += r.Kills
		}
		return k >= num("kills>="), fmt.Sprintf("%d kills", k)
	case strings.HasPrefix(cond, "chat~"):
		for _, c := range s.Chat {
			if strings.Contains(c.Message, strings.TrimPrefix(cond, "chat~")) {
				return true, ""
			}
		}
		return false, "no matching chat"
	}
	return false, "unknown condition " + cond
}

func runServer() (func(), error) {
	if c, err := net.DialTimeout("tcp", *loginAddr, 300*time.Millisecond); err == nil {
		c.Close()
		log.Printf("server already running on %s; using it", *loginAddr)
		return func() {}, nil
	}
	logf, _ := os.Create(filepath.Join(*outDir, "server.log"))
	cmd := exec.Command(binPath("bogoma"), "-data", filepath.Join(*outDir, "data"))
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	log.Printf("server started (log: %s)", logf.Name())
	return func() {
		cmd.Process.Signal(os.Interrupt)
		done := make(chan struct{})
		go func() { cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			cmd.Process.Kill()
		}
		logf.Close()
	}, nil
}

func waitPort(addr string, d time.Duration) error {
	deadline := time.Now().Add(d)
	for {
		c, err := net.DialTimeout("tcp", addr, 500*time.Millisecond)
		if err == nil {
			c.Close()
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func writeReport(results []result) {
	f, err := os.Create(filepath.Join(*outDir, "report.md"))
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "# BoGoma test run %s\n\n", time.Now().Format(time.RFC1123))
	for _, r := range results {
		status := "PASS"
		if r.err != nil {
			status = "FAIL: " + r.err.Error()
		}
		fmt.Fprintf(f, "## %s — %s (%v)\n\n", r.scenario, status, r.took.Round(time.Millisecond))
		for _, s := range r.shots {
			rel, _ := filepath.Rel(*outDir, s)
			fmt.Fprintf(f, "![%s](%s)\n\n", filepath.Base(s), rel)
		}
	}
	io.WriteString(f, "\n")
	log.Printf("report: %s", f.Name())
}
