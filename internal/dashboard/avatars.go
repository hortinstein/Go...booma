package dashboard

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"bogoma/internal/avatar"
	"bogoma/internal/protocol"
)

// SetAvatars enables character renders from disc models (nil disables).
// It may be called while serving (models extracted in the background).
func (d *Dashboard) SetAvatars(s *avatar.Set) { d.avatars.Store(s) }

// avatarImage renders a connected player's character:
// GET /api/avatar/{session}?kind=face|body&size=N. 404 when no disc models
// were extracted, so the page falls back to its drawn sketch.
func (d *Dashboard) avatarImage(w http.ResponseWriter, r *http.Request) {
	set := d.avatars.Load()
	if set == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("no character models: run extract with your disc"))
		return
	}
	id, err := strconv.Atoi(r.PathValue("session"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("bad session id"))
		return
	}
	p, ok := d.World.PlayerDetail(id)
	if !ok || p.Class == "" {
		writeErr(w, http.StatusNotFound, fmt.Errorf("session %d has no character", id))
		return
	}
	size, _ := strconv.Atoi(r.URL.Query().Get("size"))
	if size == 0 {
		size = 128
	}
	png, err := set.PNG(avatar.Character{Class: p.Class, Section: slices.Index(protocol.SectionIDNames, p.SectionID), Look: p.Look}, r.URL.Query().Get("kind"), size)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	// The page puts the look in the URL, so a cached image is never stale.
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Write(png)
}
