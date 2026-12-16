package core

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// hub fans events out to SSE subscribers.
type hub struct {
	mu   sync.Mutex
	subs map[chan [2]string]bool
}

func (h *hub) publish(event, data string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.subs {
		select {
		case c <- [2]string{event, data}:
		default: // slow client: drop rather than block the core
		}
	}
}

func (h *hub) subscribe() chan [2]string {
	c := make(chan [2]string, 16)
	h.mu.Lock()
	if h.subs == nil {
		h.subs = map[chan [2]string]bool{}
	}
	h.subs[c] = true
	h.mu.Unlock()
	return c
}

func (h *hub) unsubscribe(c chan [2]string) {
	h.mu.Lock()
	delete(h.subs, c)
	h.mu.Unlock()
}

// Handler is the local HTTP API XLR and the host page use (subset of electron's express.ts):
//
//	/files/*                library (layouts, media, widget HTML, html-package/...)
//	/info                   player info
//	GET  /events            SSE: "layouts", "status" and "power" (current values on connect), "xmr", "control"
//	POST /trigger, /duration/expire|extend|set   re-broadcast on /events as "control"
//	POST /stats, /fault(s)  accepted and dropped (proof-of-play comes later)
//	/                       Config.WebDir, if set
func (p *Player) Handler() http.Handler {
	h := &hub{}
	emit := p.Emit
	p.Emit = func(event, data string) {
		h.publish(event, data)
		if emit != nil {
			emit(event, data)
		}
	}

	mux := http.NewServeMux()
	files := http.StripPrefix("/files/", http.FileServer(http.Dir(p.Cfg.LibraryDir)))
	mux.HandleFunc("/files/", func(w http.ResponseWriter, r *http.Request) {
		// No dotfiles (.identity.json) and no half-written .part files.
		for _, seg := range strings.Split(r.URL.Path, "/") {
			if strings.HasPrefix(seg, ".") || strings.HasSuffix(seg, ".part") {
				http.NotFound(w, r)
				return
			}
		}
		files.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /info", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		cmsURL := p.Cfg.CMSURL // set later by display-code activation
		p.mu.Unlock()
		writeJSON(w, map[string]any{
			"version": p.Cfg.ClientVersion, "displayName": p.Cfg.DisplayName,
			"hardwareKey": p.Cfg.HardwareKey, "cmsUrl": cmsURL,
		})
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		fl, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", 500)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		c := h.subscribe()
		defer h.unsubscribe(c)
		if l := p.LastLayouts(); l != "" {
			fmt.Fprintf(w, "event: layouts\ndata: %s\n\n", l)
		}
		if l := p.LastPower(); l != "" {
			fmt.Fprintf(w, "event: power\ndata: %s\n\n", l)
		}
		p.mu.Lock()
		st := p.lastStatus
		p.mu.Unlock()
		if st != "" {
			fmt.Fprintf(w, "event: status\ndata: %s\n\n", st)
		}
		fl.Flush()
		ping := time.NewTicker(15 * time.Second)
		defer ping.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ping.C:
				io.WriteString(w, ": ping\n\n")
			case e := <-c:
				fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e[0], e[1]) // JSON is single-line
			}
			fl.Flush()
		}
	})
	control := func(w http.ResponseWriter, r *http.Request) {
		var body any
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
			http.Error(w, `{"success":false,"error":"bad JSON"}`, 400)
			return
		}
		b, _ := json.Marshal(map[string]any{"route": r.URL.Path, "body": body})
		p.Emit("control", string(b))
		writeJSON(w, map[string]any{"success": true})
	}
	for _, route := range []string{"/trigger", "/duration/expire", "/duration/extend", "/duration/set"} {
		mux.HandleFunc("POST "+route, control)
	}
	drop := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }
	for _, route := range []string{"/stats", "/fault", "/faults"} {
		mux.HandleFunc("POST "+route, drop)
	}
	if p.Cfg.WebDir != "" {
		mux.Handle("/", http.FileServer(http.Dir(p.Cfg.WebDir)))
	}
	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
