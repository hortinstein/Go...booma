package dns

import (
	"net"
	"testing"
	"time"
)

func TestRespond(t *testing.T) {
	s := New(net.IPv4(192, 168, 1, 50), DefaultHostnames, false)
	resp, q, err := s.Respond(BuildQuery(0x1234, "pso-us01.sonic.sega.jp"))
	if err != nil {
		t.Fatal(err)
	}
	if resp[0] != 0x12 || resp[1] != 0x34 {
		t.Fatal("ID not echoed")
	}
	ip, ok := ParseAnswerIP(resp)
	if !ok || !ip.Equal(net.IPv4(192, 168, 1, 50)) || !q.Answered {
		t.Fatalf("got %v %v", ip, ok)
	}
	resp, _, _ = s.Respond(BuildQuery(1, "www.example.com"))
	if _, ok := ParseAnswerIP(resp); ok || resp[3]&0x0F != rcodeNX {
		t.Fatal("unexpected answer for non-PSO host")
	}
	s.Configure(net.IPv4(10, 0, 0, 1), nil, true)
	resp, _, _ = s.Respond(BuildQuery(1, "anything.at.all"))
	if ip, ok := ParseAnswerIP(resp); !ok || !ip.Equal(net.IPv4(10, 0, 0, 1)) {
		t.Fatal("catch-all failed")
	}
}

func TestOverUDP(t *testing.T) {
	s := New(net.IPv4(127, 0, 0, 9), nil, true)
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Skip("no UDP:", err)
	}
	addr := pc.LocalAddr().String()
	pc.Close()
	go s.ListenAndServe(addr)
	defer s.Close()
	time.Sleep(50 * time.Millisecond)
	c, err := net.Dial("udp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(2 * time.Second))
	c.Write(BuildQuery(7, "auth01.dricas.com"))
	buf := make([]byte, 512)
	n, err := c.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	if ip, ok := ParseAnswerIP(buf[:n]); !ok || !ip.Equal(net.IPv4(127, 0, 0, 9)) {
		t.Fatalf("got %v", ip)
	}
}
