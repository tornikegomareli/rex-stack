package monitor

import (
	"io"
	"testing"
	"time"
)

// Narrow text drawn where a wide rune was must not hang draw.
func TestDrawWideToNarrow(t *testing.T) {
	tm := &term{out: io.Discard}
	a := newCanvas(10, 1, rgb{})
	a.text(0, 0, "あい", style{})
	tm.draw(a)
	b := newCanvas(10, 1, rgb{})
	b.text(0, 0, "abcd", style{})
	done := make(chan struct{})
	go func() { tm.draw(b); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("draw does not end when narrow text replaces a wide rune")
	}
}
