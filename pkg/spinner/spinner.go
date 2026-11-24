// Package spinner draws a progress indicator on stderr while a command works,
// and gets out of the way when anything else writes to the terminal.
package spinner

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"
)

const (
	message        = "Processing..."
	renderInterval = 100 * time.Millisecond
	// startDelay keeps commands that finish quickly from flashing a spinner.
	startDelay = 200 * time.Millisecond
)

var frames = []string{"-", "\\", "|", "/"}

var manager struct {
	mu      sync.Mutex
	current *spinner
}

type spinner struct {
	mu      sync.Mutex
	running bool
	paused  bool
	done    chan struct{}
}

// Start shows the spinner until Stop. It does nothing unless Enabled.
func Start() {
	if !Enabled() {
		return
	}
	Stop()

	s := &spinner{running: true, done: make(chan struct{})}
	manager.mu.Lock()
	manager.current = s
	manager.mu.Unlock()

	go s.loop()
}

// Stop removes the spinner from the terminal.
func Stop() {
	manager.mu.Lock()
	current := manager.current
	manager.current = nil
	manager.mu.Unlock()

	if current != nil {
		current.stop()
	}
}

// Pause hides the spinner so a prompt can use the terminal; the returned
// function shows it again.
func Pause() func() {
	manager.mu.Lock()
	current := manager.current
	manager.mu.Unlock()

	if current == nil {
		return func() {}
	}

	current.pause()
	return current.resume
}

// Writer wraps w so that every write first removes the spinner.
func Writer(w io.Writer) io.Writer {
	return stopWriter{writer: w}
}

func (s *spinner) stop() {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	s.running = false
	close(s.done)
	s.mu.Unlock()

	clearLine()
}

func (s *spinner) pause() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.running || s.paused {
		return
	}

	s.paused = true
	clearLine()
}

func (s *spinner) resume() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.paused = false
}

func (s *spinner) loop() {
	timer := time.NewTimer(startDelay)
	defer timer.Stop()

	select {
	case <-s.done:
		return
	case <-timer.C:
	}

	ticker := time.NewTicker(renderInterval)
	defer ticker.Stop()

	for frame := 0; ; frame = (frame + 1) % len(frames) {
		select {
		case <-s.done:
			return
		case <-ticker.C:
			s.mu.Lock()
			if s.running && !s.paused {
				fmt.Fprintf(os.Stderr, "\r%s %s", frames[frame], message)
			}
			s.mu.Unlock()
		}
	}
}

func clearLine() {
	fmt.Fprintf(os.Stderr, "\r%s\r", strings.Repeat(" ", len(message)+2))
}

// Enabled reports whether stderr is an interactive terminal that can show
// the spinner and progress bars.
func Enabled() bool {
	if os.Getenv("TERM") == "dumb" {
		return false
	}

	return term.IsTerminal(int(os.Stderr.Fd()))
}

type stopWriter struct {
	writer io.Writer
}

func (w stopWriter) Write(p []byte) (int, error) {
	Stop()
	return w.writer.Write(p)
}
