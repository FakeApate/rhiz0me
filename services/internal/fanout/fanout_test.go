package fanout

import (
	"testing"
	"time"
)

func TestDeliversToSubscriber(t *testing.T) {
	h := New[string](4)
	sub := h.Subscribe()
	defer h.Unsubscribe(sub)

	h.Publish("a")
	select {
	case v := <-sub:
		if v != "a" {
			t.Fatalf("got %q", v)
		}
	case <-time.After(time.Second):
		t.Fatal("no value delivered")
	}
}

func TestDropsForSlowSubscriber(t *testing.T) {
	h := New[int](4)
	sub := h.Subscribe()
	defer h.Unsubscribe(sub)

	done := make(chan struct{})
	go func() {
		for i := range 1000 {
			h.Publish(i)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Publish blocked on a slow subscriber")
	}
}

func TestUnsubscribeClosesChannel(t *testing.T) {
	h := New[int](1)
	sub := h.Subscribe()
	h.Unsubscribe(sub)
	if _, open := <-sub; open {
		t.Fatal("channel should be closed after Unsubscribe")
	}
	h.Unsubscribe(sub) // second call must be safe
}
