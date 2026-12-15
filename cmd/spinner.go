package cmd

import (
	"fmt"
	"io"
	"time"
)

var spinnerInterval = 80 * time.Millisecond

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

const (
	ansiReset = "\033[0m"
	ansiDim   = "\033[2m"
	ansiRed   = "\033[31m"
	ansiGreen = "\033[32m"
	ansiCyan  = "\033[36m"
)

// progress renders steps: a spinner while a step runs, a ✓ when it
// completes, and a dim vertical line between steps. Without a terminal it
// prints plain completed lines.
type progress struct {
	out         io.Writer
	interactive bool
	color       bool
	steps       int
}

func newProgress(out io.Writer, interactive, color bool) *progress {
	return &progress{out: out, interactive: interactive, color: color}
}

func paint(color bool, code, s string) string {
	if !color {
		return s
	}
	return code + s + ansiReset
}

func (p *progress) next() {
	if p.steps == 0 {
		fmt.Fprintln(p.out)
	} else {
		fmt.Fprintf(p.out, "%s\n", paint(p.color, ansiDim, "│"))
	}
	p.steps++
}

func (p *progress) line(msg string) {
	p.next()
	fmt.Fprintf(p.out, "%s %s\n", paint(p.color, ansiGreen, "✓"), msg)
}

func (p *progress) end() {
	fmt.Fprintln(p.out)
}

func (p *progress) start(msg string) *spinner {
	p.next()
	s := &spinner{out: p.out, msg: msg, color: p.color}
	if p.interactive {
		s.stop = make(chan struct{})
		s.done = make(chan struct{})
		go s.animate()
	}
	return s
}

type spinner struct {
	out   io.Writer
	msg   string
	color bool
	stop  chan struct{}
	done  chan struct{}
}

func (s *spinner) animate() {
	defer close(s.done)
	ticker := time.NewTicker(spinnerInterval)
	defer ticker.Stop()
	for i := 0; ; i++ {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			frame := paint(s.color, ansiCyan, spinnerFrames[i%len(spinnerFrames)])
			fmt.Fprintf(s.out, "\r\033[2K%s %s", frame, s.msg)
		}
	}
}

func (s *spinner) clear() {
	if s.stop != nil {
		close(s.stop)
		<-s.done
		s.stop = nil
		fmt.Fprint(s.out, "\r\033[2K")
	}
}

func (s *spinner) finish() {
	s.clear()
	fmt.Fprintf(s.out, "%s %s\n", paint(s.color, ansiGreen, "✓"), s.msg)
}

func (s *spinner) fail() {
	s.clear()
	fmt.Fprintf(s.out, "%s %s\n", paint(s.color, ansiRed, "✗"), s.msg)
}
