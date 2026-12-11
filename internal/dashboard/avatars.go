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
func (d *Dashboard) SetAvatars(s *avatar.Set) { d.avatars = s }

// avatarImage renders a connected player's character:
// GET /api/avatar/{session}?kind=face|body&size=N. 404 when no disc models
// were extracted, so the page falls back to its drawn sketch.
func (d *Dashboard) avatarImage(w http.ResponseWriter, r *http.Request) {
	if d.avatars == nil {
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
	png, err := d.avatars.PNG(p.Class, slices.Index(protocol.SectionIDNames, p.SectionID), p.Look, r.URL.Query().Get("kind"), size)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	// The page puts the look in the URL, so a cached image is never stale.
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Write(png)
}
