package monitor

import "sync"

// Hub fans events out to subscribers (one per open UI). A slow subscriber loses events rather
// than holding the monitor up; the next poll brings it up to date.
type Hub struct {
	mu   sync.Mutex
	subs map[chan Event]struct{}
}

func newHub() *Hub { return &Hub{subs: map[chan Event]struct{}{}} }

func (h *Hub) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 2048) // a fleet round publishes hundreds within a second
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		if _, ok := h.subs[ch]; ok {
			delete(h.subs, ch)
			close(ch)
		}
		h.mu.Unlock()
	}
}

func (h *Hub) Publish(e Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- e:
		default:
		}
	}
}
