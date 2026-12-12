package dashboard

// The Watch tab: a live picture of the emulator's X display and a feed of
// what whoever (or whatever) is driving it is trying to do.
//
//	GET  /api/screen        MJPEG stream (multipart/x-mixed-replace); an <img> shows it
//	GET  /api/screen.jpg    the latest single frame
//	GET  /api/narration     recent narration lines
//	POST /api/narration     {"text": "...", "kind": "say|keys|ok|problem"} adds one
//
// Frames come from ffmpeg's x11grab, started when the first viewer arrives
// and stopped a few seconds after the last one leaves, so an idle server
// doesn't spend CPU encoding video nobody watches.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"bogoma/internal/world"
)

const (
	screenFPS      = 8
	screenIdleStop = 5 * time.Second
	narrationKeep  = 200
)

// Narration is one line in the Watch tab's feed.
type Narration struct {
	Time time.Time `json:"time"`
	Kind string    `json:"kind"` // say (default), keys, ok, problem
	Text string    `json:"text"`
}

// screen owns the ffmpeg capture and fans its frames out to viewers.
type screen struct {
	display string // X display to capture, e.g. ":99"; empty = Watch tab has no video

	mu      sync.Mutex
	frame   []byte        // latest JPEG
	changed chan struct{} // closed and replaced on every new frame
	viewers int
	running bool
	lastErr string

	narrMu sync.Mutex
	narr   []Narration
}

// SetScreen enables the Watch tab's video for an X display (e.g. ":99").
func (d *Dashboard) SetScreen(display string) { d.screen.display = display }

func (s *screen) notify() chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changed == nil {
		s.changed = make(chan struct{})
	}
	return s.changed
}

// join counts a viewer and starts the capture if it isn't running.
func (s *screen) join() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.viewers++
	if !s.running {
		s.running = true
		go s.capture()
	}
}

func (s *screen) leave() {
	s.mu.Lock()
	s.viewers--
	s.mu.Unlock()
}

// capture runs ffmpeg until nobody has watched for screenIdleStop.
func (s *screen) capture() {
	defer func() {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()
	cmd := exec.Command("ffmpeg", "-loglevel", "error", "-f", "x11grab", "-draw_mouse", "0", "-framerate", fmt.Sprint(screenFPS),
		"-i", s.display, "-vf", "scale=640:-2", "-q:v", "6", "-f", "image2pipe", "-c:v", "mjpeg", "-")
	out, err := cmd.StdoutPipe()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		s.setErr(fmt.Sprintf("ffmpeg: %v (install ffmpeg to stream the emulator)", err))
		return
	}
	done := make(chan struct{})
	go func() { // stop when idle
		idle := time.Time{}
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				s.mu.Lock()
				v := s.viewers
				s.mu.Unlock()
				if v > 0 {
					idle = time.Time{}
				} else if idle.IsZero() {
					idle = time.Now()
				} else if time.Since(idle) > screenIdleStop {
					cmd.Process.Kill()
					return
				}
			}
		}
	}()
	err = splitJPEGs(out, s.publish)
	close(done)
	cmd.Process.Kill()
	cmd.Wait()
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		s.setErr("ffmpeg: " + msg)
		log.Printf("dashboard: screen capture of %s stopped: %s", s.display, msg)
	} else if err != nil && err != io.EOF {
		s.setErr(err.Error())
	}
}

func (s *screen) setErr(msg string) {
	s.mu.Lock()
	s.lastErr = msg
	s.mu.Unlock()
}

func (s *screen) publish(jpg []byte) {
	s.mu.Lock()
	s.frame = jpg
	s.lastErr = ""
	if s.changed != nil {
		close(s.changed)
	}
	s.changed = make(chan struct{})
	s.mu.Unlock()
}

// splitJPEGs cuts a stream of concatenated JPEGs at their end-of-image
// markers. Inside a JPEG's entropy-coded data a 0xFF byte is always
// followed by 0x00 (or a restart marker), so FF D9 only appears at the end.
// ffmpeg's mjpeg frames carry no embedded thumbnails that could contain it.
func splitJPEGs(r io.Reader, frame func([]byte)) error {
	br := bufio.NewReaderSize(r, 64<<10)
	var cur []byte
	prevFF := false
	for {
		b, err := br.ReadByte()
		if err != nil {
			return err
		}
		cur = append(cur, b)
		if prevFF && b == 0xD9 {
			if len(cur) > 4 && cur[0] == 0xFF && cur[1] == 0xD8 {
				frame(cur)
			}
			cur = nil
			prevFF = false
			continue
		}
		prevFF = b == 0xFF
	}
}

// screenStream serves the MJPEG stream.
func (d *Dashboard) screenStream(w http.ResponseWriter, r *http.Request) {
	s := &d.screen
	if s.display == "" {
		http.Error(w, "no emulator display: start bogoma with -screen :99", http.StatusNotFound)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	s.join()
	defer s.leave()
	const boundary = "bogomaframe"
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
	w.Header().Set("Cache-Control", "no-store")
	for {
		wait := s.notify()
		s.mu.Lock()
		jpg := s.frame
		s.mu.Unlock()
		if jpg != nil {
			if _, err := fmt.Fprintf(w, "--%s\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", boundary, len(jpg)); err != nil {
				return
			}
			if _, err := w.Write(append(jpg, '\r', '\n')); err != nil {
				return
			}
			flusher.Flush()
		}
		select {
		case <-r.Context().Done():
			return
		case <-wait:
		case <-time.After(10 * time.Second): // re-check (capture may have restarted)
			s.mu.Lock()
			running := s.running
			s.mu.Unlock()
			if !running {
				s.join() // restart the capture for this viewer
				s.leave()
			}
		}
	}
}

// screenFrame serves the latest frame as a single JPEG.
func (d *Dashboard) screenFrame(w http.ResponseWriter, r *http.Request) {
	s := &d.screen
	if s.display == "" {
		http.Error(w, "no emulator display", http.StatusNotFound)
		return
	}
	s.join()
	defer s.leave()
	deadline := time.After(3 * time.Second)
	for {
		wait := s.notify()
		s.mu.Lock()
		jpg, msg := s.frame, s.lastErr
		s.mu.Unlock()
		if jpg != nil {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(jpg)
			return
		}
		select {
		case <-wait:
		case <-r.Context().Done():
			return
		case <-deadline:
			if msg == "" {
				msg = "no frame yet"
			}
			http.Error(w, msg, http.StatusServiceUnavailable)
			return
		}
	}
}

// screenStatus tells the Watch tab whether video is configured.
func (d *Dashboard) screenStatus(w http.ResponseWriter, r *http.Request) {
	s := &d.screen
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"display": s.display, "running": s.running,
		"viewers": s.viewers, "error": s.lastErr})
}

func (d *Dashboard) listNarration(w http.ResponseWriter, r *http.Request) {
	s := &d.screen
	s.narrMu.Lock()
	defer s.narrMu.Unlock()
	writeJSON(w, http.StatusOK, append([]Narration{}, s.narr...))
}

// addNarration accepts a JSON body or, for quick use from a shell, a
// text/plain body (curl -d 'Walking to the counter' .../api/narration).
func (d *Dashboard) addNarration(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var n Narration
	if json.Unmarshal(body, &n) != nil || n.Text == "" {
		n = Narration{Text: string(body)}
	}
	n.Text = strings.TrimSpace(n.Text)
	switch n.Kind {
	case "say", "keys", "ok", "problem":
	default:
		n.Kind = "say"
	}
	if n.Text == "" {
		http.Error(w, "empty text", http.StatusBadRequest)
		return
	}
	d.narrate(n.Kind, n.Text)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// narrate adds a line to the Watch tab's feed.
func (d *Dashboard) narrate(kind, text string) {
	n := Narration{Time: time.Now(), Kind: kind, Text: text}
	s := &d.screen
	s.narrMu.Lock()
	s.narr = append(s.narr, n)
	if len(s.narr) > narrationKeep {
		s.narr = s.narr[len(s.narr)-narrationKeep:]
	}
	s.narrMu.Unlock()
	d.World.Broker.Publish(world.EvNarration, n)
}
