package dashboard

import (
	"encoding/json"
	"errors"
	"net/http"

	"bogoma/internal/bots"
	"bogoma/internal/protocol"
	"bogoma/internal/server"
)

// Bots tab: create, script and drive server-side bots (internal/bots,
// run by server.Bots).
//
//	GET    /api/bots               every bot, its state, activity, queued drops, tagged items held
//	GET    /api/bots/example       a starting definition for "New bot", class names, section IDs, look limits per class
//	POST   /api/bots               create or update (bots.Def; empty id creates)
//	DELETE /api/bots/{id}
//	POST   /api/bots/{id}/{action} start, stop, say {text}, drop {item, target},
//	                               goto {target}, follow {target}, home

// SetBots enables the Bots tab's API.
func (d *Dashboard) SetBots(b *server.Bots) { d.bots = b }

func (d *Dashboard) routeBots() {
	d.mux.HandleFunc("GET /api/bots", d.withBots(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, d.bots.View())
	}))
	d.mux.HandleFunc("GET /api/bots/example", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"bot": bots.Example(), "classes": protocol.ClassNames, "section_ids": protocol.SectionIDNames, "look_limits": protocol.ClassLookLimits})
	})
	d.mux.HandleFunc("POST /api/bots", d.withBots(func(w http.ResponseWriter, r *http.Request) {
		var def bots.Def
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&def); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		saved, err := d.bots.Put(def)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, saved)
	}))
	d.mux.HandleFunc("DELETE /api/bots/{id}", d.withBots(func(w http.ResponseWriter, r *http.Request) {
		if err := d.bots.Delete(r.PathValue("id")); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
	d.mux.HandleFunc("POST /api/bots/{id}/{action}", d.withBots(d.botAction))
}

func (d *Dashboard) withBots(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if d.bots == nil {
			writeErr(w, http.StatusServiceUnavailable, errors.New("bots are not enabled on this server"))
			return
		}
		h(w, r)
	}
}

func (d *Dashboard) botAction(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text   string `json:"text"`
		Item   string `json:"item"`
		Target string `json:"target"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	id := r.PathValue("id")
	var err error
	out := map[string]any{"ok": true}
	switch r.PathValue("action") {
	case "start":
		err = d.bots.Start(id)
	case "stop":
		err = d.bots.Stop(id)
	case "say":
		err = d.bots.Say(id, in.Text)
	case "drop":
		var name string
		name, err = d.bots.Drop(id, in.Item, in.Target)
		out["item"] = name
	case "goto":
		err = d.bots.Goto(id, in.Target)
	case "follow":
		err = d.bots.Follow(id, in.Target)
	case "home":
		err = d.bots.Home(id)
	default:
		writeErr(w, http.StatusNotFound, errors.New("unknown action"))
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
