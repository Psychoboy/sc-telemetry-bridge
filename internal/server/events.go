package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"sc-telemetry-bridge/internal/events"
)

func eventCursor(r *http.Request) uint64 {
	id := r.Header.Get("Last-Event-ID")
	if id == "" {
		id = r.URL.Query().Get("since")
	}
	n, _ := strconv.ParseUint(id, 10, 64)
	return n
}

func (s *Server) recentEvents(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.hub.Recent(eventCursor(r)))
}

// streamEvents is Server-Sent Events: kept events after Last-Event-ID (or ?since=), then live ones.
func (s *Server) streamEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	backlog, ch, cancel := s.hub.Subscribe(eventCursor(r))
	defer cancel()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	_, _ = fmt.Fprint(w, "retry: 2000\n\n")
	for _, e := range backlog {
		writeEvent(w, e)
	}
	flusher.Flush()

	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case e, ok := <-ch:
			if !ok {
				return
			}
			writeEvent(w, e)
		case <-ping.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
		}
		flusher.Flush()
	}
}

func writeEvent(w http.ResponseWriter, e events.Event) {
	data, _ := json.Marshal(e)
	_, _ = fmt.Fprintf(w, "id: %d\ndata: %s\n\n", e.ID, data)
}
