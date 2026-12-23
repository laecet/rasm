package ui

import (
	"errors"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
)

// A prompt ended from outside, as SIGTERM does, is interrupted rather than
// answered, and gives the terminal back before StopPrompting returns.
func TestStopPromptingEndsThePromptAsInterrupted(t *testing.T) {
	var out syncBuffer
	var picked string
	f := huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().Title("Which?").Options(huh.NewOptions("a", "b")...).Value(&picked),
	)).WithProgramOptions(tea.WithOutput(&out), tea.WithInput(nil), tea.WithWindowSize(80, 24)) // replaces huh's own
	type result struct {
		answered bool
		err      error
	}
	res := make(chan result, 1)
	go func() {
		answered, err := run(f)
		res <- result{answered, err}
	}()
	deadline := time.Now().Add(3 * time.Second)
	for !prompting() {
		if time.Now().After(deadline) {
			t.Fatal("the prompt never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	StopPrompting()
	select {
	case r := <-res:
		if r.answered || !errors.Is(r.err, ErrInterrupted) {
			t.Fatalf("answered %v, err %v; want interrupted", r.answered, r.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the prompt did not end after StopPrompting")
	}
	if prompting() {
		t.Error("Prompting after the prompt ended")
	}
}
