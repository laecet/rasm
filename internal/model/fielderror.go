package model

import (
	"errors"
	"strings"

	cueerrors "cuelang.org/go/cue/errors"
)

// FieldError says what a component's field takes, where CUE's own message
// does not.
type FieldError struct {
	Path, Message string
	Err           error
}

func (e *FieldError) Error() string { return e.Path + ": " + e.Message }

func (e *FieldError) Unwrap() error { return e.Err }

var fieldMessages = map[string]string{
	"resources":      "not a field of a component; declare the objects under `Resources`, or under `uncheckedResources` to leave them unchecked",
	"manifestLayout": "not a field of a component; rasm always writes one file per object",
	"checkOutput":    `must be "warn", "error" or "off"`,
}

// explain replaces CUE's message for the fields of a component in
// fieldMessages, written as Component.<field> or components.<name>.<field>.
func explain(err error) error {
	var ce cueerrors.Error
	if !errors.As(err, &ce) {
		return err
	}
	for _, one := range cueerrors.Errors(ce) {
		p := one.Path()
		if !(len(p) == 2 && p[0] == "Component" || len(p) == 3 && p[0] == "components") {
			continue
		}
		name := p[len(p)-1]
		msg, ok := fieldMessages[name]
		if !ok || name != "checkOutput" && !strings.Contains(one.Error(), "not allowed") {
			continue
		}
		return &FieldError{Path: strings.Join(p, "."), Message: msg, Err: err}
	}
	return err
}
