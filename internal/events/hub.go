package events

import (
	"sync"
	"time"

	"sc-telemetry-bridge/internal/pb"
)

const keep = 100

// Hub runs the detector over every frame and fans its events out to subscribers.
type Hub struct {
	det Detector

	mu     sync.Mutex
	nextID uint64
	recent []Event
	subs   map[chan Event]struct{}
}

func NewHub() *Hub { return &Hub{nextID: 1, subs: map[chan Event]struct{}{}} }

// OnFrame takes every frame from the telemetry client; nil means the stream ended.
func (h *Hub) OnFrame(f *pb.TelemetryStreamResponse) {
	if f == nil {
		h.det.Reset()
		return
	}
	for _, e := range h.det.Feed(f, time.Now()) {
		h.Publish(e)
	}
}

func (h *Hub) Publish(e Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e.ID = h.nextID
	h.nextID++
	h.recent = append(h.recent, e)
	if len(h.recent) > keep {
		h.recent = h.recent[len(h.recent)-keep:]
	}
	for ch := range h.subs {
		select {
		case ch <- e:
		default: // too slow: drop it, the client reconnects with its last id
			delete(h.subs, ch)
			close(ch)
		}
	}
}

// Recent returns the kept events with an id above after.
func (h *Hub) Recent(after uint64) []Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.since(after)
}

func (h *Hub) since(after uint64) []Event {
	out := []Event{}
	for _, e := range h.recent {
		if e.ID > after {
			out = append(out, e)
		}
	}
	return out
}

// Subscribe returns the kept events after the given id and a channel for new ones; call cancel when done.
func (h *Hub) Subscribe(after uint64) (backlog []Event, ch <-chan Event, cancel func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := make(chan Event, 32)
	h.subs[c] = struct{}{}
	return h.since(after), c, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.subs[c]; ok {
			delete(h.subs, c)
			close(c)
		}
	}
}
