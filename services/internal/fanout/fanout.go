// Package fanout is the in-process pub/sub both services use for live streams: one
// buffered channel per subscriber, and a full buffer drops the value rather than
// blocking the producer. A dropped value is healed by the consumer's next snapshot or
// reconcile.
package fanout

import "sync"

// Hub fans values of type T out to subscribers. Safe for concurrent use.
type Hub[T any] struct {
	buf  int
	mu   sync.Mutex
	subs map[chan T]struct{}
}

// New returns a hub whose subscriber channels buffer buf values.
func New[T any](buf int) *Hub[T] {
	return &Hub[T]{buf: buf, subs: make(map[chan T]struct{})}
}

// Subscribe registers a new subscriber and returns its channel.
func (h *Hub[T]) Subscribe() chan T {
	ch := make(chan T, h.buf)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch
}

// Unsubscribe removes and closes a subscriber's channel. Safe to call more than once.
func (h *Hub[T]) Unsubscribe(ch chan T) {
	h.mu.Lock()
	if _, ok := h.subs[ch]; ok {
		delete(h.subs, ch)
		close(ch)
	}
	h.mu.Unlock()
}

// Publish delivers v to every subscriber, dropping it for any whose buffer is full.
func (h *Hub[T]) Publish(v T) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- v:
		default:
		}
	}
}
