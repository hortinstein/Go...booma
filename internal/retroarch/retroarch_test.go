package retroarch

import (
	"net"
	"testing"
	"time"
)

// fakeRA is a minimal stand-in for RetroArch's UDP command port.
func fakeRA(t *testing.T) (*net.UDPConn, chan string) {
	pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 64)
	go func() {
		buf := make([]byte, 512)
		for {
			n, from, err := pc.ReadFromUDP(buf)
			if err != nil {
				return
			}
			cmd := string(buf[:n])
			got <- cmd
			if cmd == "GET_STATUS\n" {
				pc.WriteToUDP([]byte("GET_STATUS PLAYING flycast,PSO,crc32=0\n"), from)
			}
		}
	}()
	t.Cleanup(func() { pc.Close() })
	return pc, got
}

func TestCommands(t *testing.T) {
	pc, got := fakeRA(t)
	c := New(pc.LocalAddr().String())
	status, err := c.Ping()
	if err != nil || status != "GET_STATUS PLAYING flycast,PSO,crc32=0" {
		t.Fatalf("ping %q %v", status, err)
	}
	<-got
	c.Screenshot()
	select {
	case cmd := <-got:
		if cmd != "SCREENSHOT\n" {
			t.Fatalf("got %q", cmd)
		}
	case <-time.After(time.Second):
		t.Fatal("no command")
	}
}
