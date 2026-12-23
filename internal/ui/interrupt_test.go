package ui

import (
	"errors"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func runningReporter(t *testing.T, exit func(int)) *Reporter {
	t.Helper()
	var out syncBuffer
	r := &Reporter{w: &out, styles: NewStyles(), start: time.Now(), interrupted: make(chan struct{}), exit: exit}
	m := newModel(r.styles, r.start)
	r.prog = tea.NewProgram(m, tea.WithOutput(&out), tea.WithInput(nil), tea.WithWindowSize(100, 24))
	r.done = make(chan struct{})
	go func() {
		defer close(r.done)
		if _, err := r.prog.Run(); errors.Is(err, tea.ErrInterrupted) {
			r.interrupt()
		}
	}()
	r.Phase("Evaluating the fleet")
	time.Sleep(100 * time.Millisecond)
	return r
}

// A caller that claimed Ctrl+C is signalled and the process is left alone;
// Finish still returns.
func TestClaimedInterruptIsSignalledNotExited(t *testing.T) {
	r := runningReporter(t, func(int) { t.Error("a claimed interrupt must not exit") })
	interrupted := r.Interrupted()
	r.prog.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	select {
	case <-interrupted:
	case <-time.After(3 * time.Second):
		t.Fatal("Ctrl+C did not close Interrupted()")
	}
	finished := make(chan struct{})
	go func() { r.Finish(""); close(finished) }()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("Finish hung after an interrupt")
	}
}

// Without a claim, as in evaluation, list or show, Ctrl+C exits 130.
func TestUnclaimedInterruptExits130(t *testing.T) {
	code := make(chan int, 1)
	r := runningReporter(t, func(c int) { code <- c })
	r.prog.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	select {
	case c := <-code:
		if c != 130 {
			t.Fatalf("exit code %d", c)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Ctrl+C did not exit")
	}
}

// StopLive on a view that Finish is already ending waits for it: the process
// must not exit while the terminal is being restored.
func TestStopLiveWaitsForAFinishingView(t *testing.T) {
	r := runningReporter(t, func(int) {})
	live.Store(r)
	defer live.Store(nil)
	r.finished.Store(true) // Finish, first past the post
	go func() {
		time.Sleep(200 * time.Millisecond)
		r.prog.Send(finishMsg(""))
	}()
	StopLive()
	select {
	case <-r.done:
	default:
		t.Fatal("StopLive returned before the view ended")
	}
}
