package main

import (
	"context"
	"log"
	"math"
	"time"
)

// After a death the game asks "return to Pioneer 2?", revives the
// character at the Medical Center, and the floor-level questions stop: the
// harness plays field floors only. revive answers the prompt and walks back
// to the Ragol warp, so a run carries on unattended. Pioneer 2 has no route
// grid (its doors are solid in the mesh), so the way is fixed waypoints,
// measured on a real client in December 2026.
var (
	fromHospital = [][2]float64{{212, -200}, {212, -140}, {205, -80}, {205, -40}, {205, 20}, {300, 24}, {355, 26}}
	fromSpawn    = [][2]float64{{300, 230}, {185, 230}, {185, 190}, {185, 150}, {205, 60}, {205, 20}, {300, 24}, {355, 26}}
)

// revive answers the death prompt (Yes) and closes the Medical Center's
// greeting and menu.
func (b *bot) revive(ctx context.Context) {
	log.Printf("dead: returning to Pioneer 2")
	b.fielded = true
	// The cursor to Yes (menus take the d-pad, not the stick). Up stops at
	// Yes rather than wrapping, so pressing it twice, with a pause, is safe
	// even when the first press lands before the prompt is ready.
	for i := 0; i < 2; i++ {
		sleep(ctx, 600*time.Millisecond)
		key("Up", 120*time.Millisecond)
	}
	sleep(ctx, 400*time.Millisecond)
	key("z", 90*time.Millisecond)
	sleep(ctx, 20*time.Second)
	b.leaveCounter(ctx)
}

// leaveCounter clears the Medical Center's greeting ("Are you OK?") and
// the menu that A opens after it. At the counter with nothing open, A
// opens the menu and B closes it again, so it is safe to repeat.
func (b *bot) leaveCounter(ctx context.Context) {
	key("z", 90*time.Millisecond)
	sleep(ctx, 1500*time.Millisecond)
	for i := 0; i < 3; i++ {
		key("x", 90*time.Millisecond)
		sleep(ctx, time.Second)
	}
}

// toRagol walks from Pioneer 2's Medical Center or spawn point to the
// warp and takes it.
func (b *bot) toRagol(ctx context.Context) bool {
	x, z, ok := b.pos()
	if !ok {
		return false
	}
	route := fromSpawn
	if z < -100 {
		route = fromHospital
	}
	if math.Hypot(x-213, z+280) < 15 { // at the Medical Center counter
		b.leaveCounter(ctx)
	}
	// Start from the waypoint nearest the character.
	best := 0
	for i, p := range route {
		if math.Hypot(p[0]-x, p[1]-z) < math.Hypot(route[best][0]-x, route[best][1]-z) {
			best = i
		}
	}
	log.Printf("walking from Pioneer 2 (%.0f, %.0f) to the Ragol warp", x, z)
	b.inTown = true
	defer func() { b.inTown = false }()
	for i, p := range route[best:] {
		rad := 15.0
		if i == len(route[best:])-1 {
			rad = 12
		}
		if r := b.walkTo(ctx, p[0], p[1], rad, 50*time.Second); r != "arrived" {
			log.Printf("warp walk: %s at waypoint %v", r, p)
			return false
		}
	}
	key("z", 90*time.Millisecond)
	sleep(ctx, 15*time.Second)
	return true
}
