package daemon

import (
	"sync"
	"time"
)

type eventHub struct {
	mu   sync.RWMutex
	subs map[string]map[chan StreamEvent]struct{} // runID → subscribers
	buf  map[string][]StreamEvent                 // runID → history
}

func newEventHub() *eventHub {
	return &eventHub{
		subs: map[string]map[chan StreamEvent]struct{}{},
		buf:  map[string][]StreamEvent{},
	}
}

func (h *eventHub) publish(runID string, typ string, payload map[string]any) {
	ev := StreamEvent{
		TS:      time.Now().UTC(),
		Type:    typ,
		RunID:   runID,
		Payload: payload,
	}
	h.mu.Lock()
	h.buf[runID] = append(h.buf[runID], ev)
	var targets []chan StreamEvent
	for ch := range h.subs[runID] {
		targets = append(targets, ch)
	}
	h.mu.Unlock()
	for _, ch := range targets {
		select {
		case ch <- ev:
		default:
			// drop if slow consumer; history still available via buffer
		}
	}
}

func (h *eventHub) history(runID string) []StreamEvent {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]StreamEvent, len(h.buf[runID]))
	copy(out, h.buf[runID])
	return out
}

func (h *eventHub) subscribe(runID string) (<-chan StreamEvent, func()) {
	ch := make(chan StreamEvent, 256)
	h.mu.Lock()
	if h.subs[runID] == nil {
		h.subs[runID] = map[chan StreamEvent]struct{}{}
	}
	h.subs[runID][ch] = struct{}{}
	hist := make([]StreamEvent, len(h.buf[runID]))
	copy(hist, h.buf[runID])
	h.mu.Unlock()
	for _, ev := range hist {
		select {
		case ch <- ev:
		default:
		}
	}
	var once sync.Once
	unsub := func() {
		once.Do(func() {
			h.mu.Lock()
			if m := h.subs[runID]; m != nil {
				delete(m, ch)
			}
			h.mu.Unlock()
			// do not close ch — publishers may still race; GC collects after unsub
		})
	}
	return ch, unsub
}
