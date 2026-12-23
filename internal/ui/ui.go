// Package ui is what rasm shows while it works: an inline Bubble Tea view on
// a terminal, one line per phase anywhere else, and the prompts.
package ui

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"golang.org/x/term"
)

// Styles is the palette; one instance per output so color handling follows
// the terminal it writes to.
type Styles struct {
	Title, Dim, Key, Value, OK, Warn, Err lipgloss.Style
}

// Interactive reports whether w is a terminal worth animating on.
func Interactive(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok || os.Getenv("CI") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}

// Reporter receives what the render is doing. Every method is safe to call
// from any goroutine.
type Reporter struct {
	w      io.Writer
	styles Styles
	start  time.Time

	// interactive mode
	prog *tea.Program
	done chan struct{}
	// interrupted is closed by Ctrl+C in the live view, which sees the key in
	// raw mode instead of SIGINT; unclaimed (Interrupted), it exits 130 at once.
	interrupted chan struct{}
	claimed     atomic.Bool
	finished    atomic.Bool
	stopped     atomic.Bool // by StopLive
	exit        func(code int)

	// plain mode
	mu sync.Mutex
}

// Start begins reporting on w: an inline view when interactive, the arrow keys
// opening it up when stdin is a terminal; one line per phase otherwise.
func Start(w io.Writer, interactive bool) *Reporter {
	r := &Reporter{w: w, styles: NewStyles(), start: time.Now(), interrupted: make(chan struct{}), exit: os.Exit}
	if !interactive {
		return r
	}
	keys := term.IsTerminal(int(os.Stdin.Fd()))
	m := newModel(r.styles, r.start)
	m.keys = keys
	opts := []tea.ProgramOption{tea.WithOutput(w), tea.WithFPS(30)}
	if keys {
		opts = append(opts, tea.WithInput(os.Stdin))
	} else {
		opts = append(opts, tea.WithInput(nil))
	}
	r.prog = tea.NewProgram(m, opts...)
	r.done = make(chan struct{})
	live.Store(r)
	go func() {
		defer close(r.done)
		_, err := r.prog.Run()
		switch {
		case errors.Is(err, tea.ErrInterrupted):
			r.interrupt()
		case r.stopped.Load():
			// StopLive: the process is ending.
		case err != nil:
			// The view is a convenience; say why it is missing and carry on.
			fmt.Fprintln(w, "ui:", err)
		}
	}()
	return r
}

// Phase names what is happening before anything is counted ("Evaluating the
// fleet").
func (r *Reporter) Phase(title string) {
	if r.prog != nil {
		r.prog.Send(phaseMsg(title))
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	lipgloss.Fprintf(r.w, "%s %s\n", r.styles.Dim.Render("•"), title)
}

// Stage starts a counted stage ("evaluating", "rendering") over instances per
// cluster; the bar and the per-cluster view restart under that label.
func (r *Reporter) Stage(label string, perCluster map[string][]string) {
	r.StageOf(label, perCluster, "instances", "clusters")
}

// StageOf is Stage for things other than instances on clusters: groups of
// items, with the nouns that name them ("sources", "kinds of source").
func (r *Reporter) StageOf(label string, perGroup map[string][]string, items, groups string) {
	if r.prog != nil {
		r.prog.Send(stageMsg{label: label, perCluster: perGroup, nouns: [2]string{items, groups}})
		return
	}
	n := 0
	for _, c := range perGroup {
		n += len(c)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if groups == "" { // one group: the count is the whole story
		lipgloss.Fprintf(r.w, "%s %s %d %s\n", r.styles.Dim.Render("•"), label, n, items)
		return
	}
	prep := "in"
	if groups == "clusters" {
		prep = "on"
	}
	lipgloss.Fprintf(r.w, "%s %s %d %s %s %d %s\n", r.styles.Dim.Render("•"), label, n, items, prep, len(perGroup), groups)
}

// Working marks an instance as being rendered.
func (r *Reporter) Working(cluster, instance string) {
	if r.prog != nil {
		r.prog.Send(workMsg{cluster, instance})
	}
}

// Done counts an instance as finished.
func (r *Reporter) Done(cluster, instance string) {
	if r.prog != nil {
		r.prog.Send(doneMsg{cluster, instance})
	}
}

// Info prints a line that stays above the view.
func (r *Reporter) Info(line string) {
	if r.prog != nil {
		r.prog.Send(printMsg(line))
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	lipgloss.Fprintln(r.w, line)
}

// Warn prints a warning without disturbing the view.
func (r *Reporter) Warn(msg string) {
	r.Info(r.styles.Warn.Render("warning:") + " " + msg)
}

// Finish ends the view with a closing line, an empty one silently, and waits
// for it to be drawn. Only the first call does anything.
func (r *Reporter) Finish(line string) {
	if r.finished.Swap(true) {
		return
	}
	if r.prog != nil {
		r.prog.Send(finishMsg(line))
		<-r.done
		return
	}
	if line == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	lipgloss.Fprintln(r.w, line)
}

// ErrInterrupted is what a command returns after Ctrl+C: the work already
// done is complete, the rest was not started.
var ErrInterrupted = errors.New("interrupted")

// live is the reporter whose view is on the terminal, if any.
var live atomic.Pointer[Reporter]

// Live reports whether a reporter's view is on the terminal. It then reads
// the keyboard and handles SIGINT itself.
func Live() bool {
	r := live.Load()
	if r == nil || r.finished.Load() {
		return false
	}
	// Ended already, by Ctrl+C or an error: the terminal is the shell's
	// again and the next Ctrl+C is this process's to act on.
	select {
	case <-r.done:
		return false
	default:
		return true
	}
}

// StopLive ends the view on the terminal, if any, and waits for the terminal
// to be restored: for a process about to exit on a signal.
func StopLive() {
	r := live.Load()
	if r == nil {
		return
	}
	if !r.finished.Swap(true) {
		r.stopped.Store(true)
		r.prog.Kill()
	}
	awaitBriefly(r.done)
}

// awaitBriefly waits for done, or gives up after the grace a terminal is
// given to be restored before the process exits.
func awaitBriefly(done <-chan struct{}) {
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}

// BeforeExit, when set, runs before a reporter ends the process on Ctrl+C.
var BeforeExit func()

// interrupt signals a claiming caller, or exits 130 as SIGINT would have.
func (r *Reporter) interrupt() {
	close(r.interrupted)
	if !r.claimed.Load() {
		fmt.Fprintln(r.w, r.styles.Err.Render("interrupted"))
		if BeforeExit != nil {
			BeforeExit()
		}
		r.exit(130)
	}
}

// Interrupted claims Ctrl+C for a caller whose writes must not be cut short:
// the key then closes the channel instead of exiting. Plain mode never closes it.
func (r *Reporter) Interrupted() <-chan struct{} {
	r.claimed.Store(true)
	return r.interrupted
}

// Styles exposes the palette for callers that print their own lines.
func (r *Reporter) Styles() Styles { return r.styles }
