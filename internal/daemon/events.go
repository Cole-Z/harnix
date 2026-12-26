package daemon

import (
	"sync"
	"time"
)

const maxBufferedEvents = 256

type eventHub struct {
	mu   sync.RWMutex
	subs map[string]map[chan StreamEvent]struct{} // runID → subscribers
	buf  map[string][]StreamEvent                 // runID → history
	seq  map[string]int64                         // runID → last assigned seq
}

func newEventHub() *eventHub {
	return &eventHub{
		subs: map[string]map[chan StreamEvent]struct{}{},
		buf:  map[string][]StreamEvent{},
		seq:  map[string]int64{},
	}
}

func (h *eventHub) publish(runID string, typ string, payload map[string]any) {
	if payload == nil {
		payload = map[string]any{}
	}
	h.mu.Lock()
	h.seq[runID]++
	seq := h.seq[runID]
	if _, ok := payload["seq"]; !ok {
		payload["seq"] = seq
	}
	ev := StreamEvent{
		TS:      time.Now().UTC(),
		Type:    typ,
		RunID:   runID,
		Seq:     seq,
		Payload: payload,
	}
	buf := append(h.buf[runID], ev)
	if len(buf) > maxBufferedEvents {
		buf = append([]StreamEvent(nil), buf[len(buf)-maxBufferedEvents:]...)
	}
	h.buf[runID] = buf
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
	src := h.buf[runID]
	out := make([]StreamEvent, len(src))
	copy(out, src)
	return out
}

// subscribe registers a live subscriber. History is copied under the same lock
// so events published between history snapshot and subscription are not lost
// (subscribe registers first, then copies history for the caller to drain).
func (h *eventHub) subscribe(runID string) (ch <-chan StreamEvent, hist []StreamEvent, unsub func()) {
	c := make(chan StreamEvent, maxBufferedEvents)
	h.mu.Lock()
	if h.subs[runID] == nil {
		h.subs[runID] = map[chan StreamEvent]struct{}{}
	}
	h.subs[runID][c] = struct{}{}
	hist = make([]StreamEvent, len(h.buf[runID]))
	copy(hist, h.buf[runID])
	h.mu.Unlock()

	var once sync.Once
	unsub = func() {
		once.Do(func() {
			h.mu.Lock()
			if m := h.subs[runID]; m != nil {
				delete(m, c)
			}
			h.mu.Unlock()
		})
	}
	return c, hist, unsub
}
