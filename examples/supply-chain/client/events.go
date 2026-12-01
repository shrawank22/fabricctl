package client

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
)

// Event is a chaincode event as pushed to browsers.
type Event struct {
	Name    string          `json:"name"`
	Block   uint64          `json:"block"`
	TxID    string          `json:"txID"`
	Payload json.RawMessage `json:"payload"`
}

// broker fans chaincode events out to connected SSE clients.
type broker struct {
	mu   sync.Mutex
	subs map[chan Event]struct{}
}

func newBroker() *broker { return &broker{subs: map[chan Event]struct{}{}} }

func (b *broker) publish(e Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- e:
		default: // slow client: drop rather than block the ledger listener
		}
	}
}

func (b *broker) subscribe() chan Event {
	ch := make(chan Event, 32)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch
}

func (b *broker) unsubscribe(ch chan Event) {
	b.mu.Lock()
	delete(b.subs, ch)
	b.mu.Unlock()
}

// serveEvents streams chaincode events as server-sent events.
func (a *API) serveEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		a.fail(w, &httpError{500, "streaming unsupported"})
		return
	}
	ch := a.events.subscribe()
	defer a.events.unsubscribe(ch)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	fl.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case e := <-ch:
			data, _ := json.Marshal(e)
			_, _ = fmt.Fprintf(w, "event: chaincode\ndata: %s\n\n", data)
			fl.Flush()
		}
	}
}
