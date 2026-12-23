package ui

import (
	"context"
	"errors"
	"os"
	"sync/atomic"

	"charm.land/huh/v2"
	"golang.org/x/term"
)

// CanPrompt reports whether a question can be put to the user: a terminal
// on stderr to draw it and one on stdin to answer it, outside CI.
func CanPrompt() bool {
	return Interactive(os.Stderr) && term.IsTerminal(int(os.Stdin.Fd()))
}

// prompt is a question on the terminal: what ends it, and when it has.
type prompt struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// current is the prompt on the terminal, if any.
var current atomic.Pointer[prompt]

// prompting reports whether a prompt is on the terminal.
func prompting() bool { return current.Load() != nil }

// StopPrompting ends the prompt on the terminal, if any, and waits for the
// terminal to be restored: for a process about to exit on a signal.
func StopPrompting() {
	p := current.Load()
	if p == nil {
		return
	}
	p.cancel()
	awaitBriefly(p.done)
}

// run puts f to the user; answered is false after Esc or Ctrl+C, and a prompt
// ended from outside (SIGTERM, StopPrompting) is ErrInterrupted.
func run(f *huh.Form) (answered bool, err error) {
	ctx, cancel := context.WithCancel(context.Background())
	p := &prompt{cancel: cancel, done: make(chan struct{})}
	current.Store(p)
	defer func() {
		current.CompareAndSwap(p, nil)
		cancel()
		close(p.done)
	}()
	err = f.RunWithContext(ctx)
	switch {
	case ctx.Err() != nil: // StopPrompting
		return false, ErrInterrupted
	case errors.Is(err, huh.ErrUserAborted) && f.State == huh.StateAborted: // the key
		return false, nil
	case errors.Is(err, huh.ErrUserAborted): // a SIGINT from outside
		return false, ErrInterrupted
	case err != nil:
		return false, err
	case f.State != huh.StateCompleted:
		return false, ErrInterrupted
	}
	return true, nil
}

// Confirm asks a yes/no question on stderr. Esc and Ctrl+C answer no.
func Confirm(title, description string) (bool, error) {
	ok := false
	answered, err := run(huh.NewForm(huh.NewGroup(
		huh.NewConfirm().Title(title).Description(description).Affirmative("Yes").Negative("No").Value(&ok),
	)).WithTheme(promptTheme).WithOutput(os.Stderr).WithInput(os.Stdin))
	return ok && answered, err
}

// Select has the user pick one of the options on stderr, filtering as they
// type. Esc and Ctrl+C return ErrInterrupted.
func Select(title string, options []string) (string, error) {
	var picked string
	answered, err := run(huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().Title(title).Options(huh.NewOptions(options...)...).
			Filtering(true).Height(min(len(options)+2, 16)).Value(&picked),
	)).WithTheme(promptTheme).WithOutput(os.Stderr).WithInput(os.Stdin))
	if err != nil {
		return "", err
	}
	if !answered {
		return "", ErrInterrupted
	}
	return picked, nil
}
