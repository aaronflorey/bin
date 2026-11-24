package spinner

import (
	"bytes"
	"testing"
)

func track(t *testing.T) *spinner {
	t.Helper()
	s := &spinner{running: true, done: make(chan struct{})}
	manager.mu.Lock()
	manager.current = s
	manager.mu.Unlock()
	t.Cleanup(Stop)
	return s
}

func TestWriterStopsSpinnerBeforeWriting(t *testing.T) {
	s := track(t)

	var out bytes.Buffer
	if _, err := Writer(&out).Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}

	if out.String() != "hello" {
		t.Fatalf("written = %q, want hello", out.String())
	}
	if s.running {
		t.Fatal("spinner kept running after a write")
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.current != nil {
		t.Fatal("manager still tracks the stopped spinner")
	}
}

func TestPauseHidesSpinnerUntilResumed(t *testing.T) {
	s := track(t)

	resume := Pause()
	if !s.paused {
		t.Fatal("spinner not paused")
	}
	resume()
	if s.paused {
		t.Fatal("spinner still paused after resume")
	}
}
