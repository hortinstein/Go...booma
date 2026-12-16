package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// recorder films the emulator's display with ffmpeg for the length of a run
// and captions it: each tier's moves (Claude's goals, the pilot's legs, Jev's
// fights) become subtitles, written as an .srt beside the video and burned
// into a second copy. Videos hold game frames: they stay local (data/ is
// git-ignored).
type recorder struct {
	mu     sync.Mutex
	start  time.Time
	base   string // path without extension
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	events []capEvent
}

type capEvent struct {
	at   time.Duration
	text string
}

func startRecorder(dir, run string) *recorder {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("record: %v", err)
		return nil
	}
	r := &recorder{base: filepath.Join(dir, run)}
	// 1280x960 Xvfb, scaled to 640x480 at 15 frames a second: enough to
	// see a fight, light enough to leave the emulator its CPU.
	r.cmd = exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "x11grab", "-framerate", "15", "-i", *display,
		"-vf", "scale=640:480", "-c:v", "libx264", "-preset", "ultrafast", "-crf", "28", "-pix_fmt", "yuv420p",
		r.base+".mp4")
	r.cmd.Stderr = os.Stderr
	var err error
	if r.stdin, err = r.cmd.StdinPipe(); err == nil {
		err = r.cmd.Start()
	}
	if err != nil {
		log.Printf("record: %v", err)
		return nil
	}
	r.start = time.Now()
	log.Printf("recording the screen to %s.mp4", r.base)
	return r
}

func (r *recorder) add(tier, text string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, capEvent{time.Since(r.start), fmt.Sprintf("[%s] %s", tier, text)})
}

// event logs a tier's move and captions it in the video.
func (b *bot) event(tier, text string) {
	log.Printf("{%s} %s", tier, text)
	b.rec.add(tier, text)
}

// finish stops ffmpeg (q lets it close the file properly), writes the
// captions and burns them into <run>-captioned.mp4.
func (r *recorder) finish() {
	if r == nil {
		return
	}
	io.WriteString(r.stdin, "q")
	r.stdin.Close()
	done := make(chan error, 1)
	go func() { done <- r.cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		r.cmd.Process.Kill()
		<-done
	}
	total := time.Since(r.start)
	r.mu.Lock()
	ev := append([]capEvent(nil), r.events...)
	r.mu.Unlock()
	var srt strings.Builder
	for i, e := range ev {
		end := e.at + 8*time.Second
		if i+1 < len(ev) && ev[i+1].at < end {
			end = ev[i+1].at
		}
		if end > total {
			end = total
		}
		if end <= e.at {
			end = e.at + time.Second
		}
		fmt.Fprintf(&srt, "%d\n%s --> %s\n%s\n\n", i+1, srtTime(e.at), srtTime(end), wrap(e.text, 60))
	}
	if err := os.WriteFile(r.base+".srt", []byte(srt.String()), 0o644); err != nil {
		log.Printf("record: %v", err)
		return
	}
	burn := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-i", r.base+".mp4",
		"-vf", "subtitles="+r.base+".srt:force_style='FontSize=13,Alignment=6,MarginV=8'",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "26", r.base+"-captioned.mp4")
	burn.Stderr = os.Stderr
	if err := burn.Run(); err != nil {
		log.Printf("record: captions: %v", err)
		return
	}
	// The captioned copy is the one to watch; the raw one is several times
	// its size (it was encoded fast to spare the emulator's CPU).
	os.Remove(r.base + ".mp4")
	log.Printf("video: %s-captioned.mp4, captions %s.srt (%.0f s, %d captions)", r.base, r.base, total.Seconds(), len(ev))
}

func srtTime(d time.Duration) string {
	ms := d.Milliseconds()
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

// wrap breaks text into lines of at most n characters at spaces.
func wrap(s string, n int) string {
	var out, line strings.Builder
	for _, w := range strings.Fields(s) {
		if line.Len() > 0 && line.Len()+1+len(w) > n {
			out.WriteString(line.String() + "\n")
			line.Reset()
		}
		if line.Len() > 0 {
			line.WriteString(" ")
		}
		line.WriteString(w)
	}
	out.WriteString(line.String())
	return out.String()
}
