package screen

import (
	"io"
	"testing"
	"time"
)

// Narrow text drawn where a wide rune was must not hang Draw.
func TestDrawWideToNarrow(t *testing.T) {
	tm := &Term{out: io.Discard}
	a := NewCanvas(10, 1, RGB{})
	a.Text(0, 0, "あい", Style{})
	tm.Draw(a)
	b := NewCanvas(10, 1, RGB{})
	b.Text(0, 0, "abcd", Style{})
	done := make(chan struct{})
	go func() { tm.Draw(b); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Draw does not end when narrow text replaces a wide rune")
	}
}
