package dashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"bogoma/internal/bots"
	"bogoma/internal/gamedata"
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
//
// and the item library the item workshop saves to (bots drop them as "@id"):
//
//	GET    /api/items/library      saved items, each with its name and which bots drop it
//	POST   /api/items/library      create or update (bots.CustomItem; empty id creates)
//	DELETE /api/items/library/{id} refused while a bot drops it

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

	d.mux.HandleFunc("GET /api/items/library", d.withLibrary(func(w http.ResponseWriter, r *http.Request) {
		type entry struct {
			bots.CustomItem
			Item   gamedata.Described `json:"item"`
			UsedBy []string           `json:"used_by"`
		}
		cat := d.catalog.Load()
		out := []entry{}
		for _, it := range d.bots.Store.Library.List() {
			e := entry{CustomItem: it, UsedBy: d.bots.Store.UsesItem(it.ID)}
			if raw, err := gamedata.ParseItemHex(it.Hex); err == nil {
				var d1 [12]byte
				copy(d1[:], raw[:12])
				e.Item = cat.Describe(d1)
			}
			out = append(out, e)
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": out})
	}))
	d.mux.HandleFunc("POST /api/items/library", d.withLibrary(func(w http.ResponseWriter, r *http.Request) {
		var it bots.CustomItem
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&it); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		saved, err := d.bots.Store.Library.Put(it)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, saved)
	}))
	d.mux.HandleFunc("DELETE /api/items/library/{id}", d.withLibrary(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if used := d.bots.Store.UsesItem(id); len(used) > 0 {
			writeErr(w, http.StatusConflict, fmt.Errorf("@%s is dropped by %s: change their answers or scripts first", id, strings.Join(used, ", ")))
			return
		}
		if err := d.bots.Store.Library.Delete(id); err != nil {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
}

func (d *Dashboard) withLibrary(h http.HandlerFunc) http.HandlerFunc {
	return d.withBots(func(w http.ResponseWriter, r *http.Request) {
		if d.bots.Store.Library == nil {
			writeErr(w, http.StatusServiceUnavailable, errors.New("the item library is not enabled on this server"))
			return
		}
		h(w, r)
	})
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
