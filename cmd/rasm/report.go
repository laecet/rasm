package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	cueerrors "cuelang.org/go/cue/errors"
	"github.com/aymanbagabas/go-udiff"

	"github.com/laecet/rasm/v2/internal/model"
)

// report is what `render --json` prints, whether or not the render succeeded.
type report struct {
	OK        bool           `json:"ok"`
	Check     bool           `json:"check"` // nothing was written (--check)
	Clusters  int            `json:"clusters"`
	Instances int            `json:"instances"`
	Changes   []changeReport `json:"changes"`
	Checked   checkedReport  `json:"checked"`
	Warnings  []any          `json:"warnings"` // finding, or messageReport
	Errors    []errorReport  `json:"errors"`

	mu sync.Mutex
}

type changeReport struct {
	Path   string `json:"path"`
	Change string `json:"change"` // added, modified, removed
	Diff   string `json:"diff,omitempty"`
}

type checkedReport struct {
	Objects       int      `json:"objects"`
	WithoutSchema []string `json:"withoutSchema"`
}

type messageReport struct {
	Message string `json:"message"`
}

// errorReport is one error. Object is set for a problem in a rendered object;
// File and Line for one in the CUE, where Path is the CUE path.
type errorReport struct {
	Message  string   `json:"message"`
	Cluster  string   `json:"cluster,omitempty"`
	Instance string   `json:"instance,omitempty"`
	Path     string   `json:"path,omitempty"`
	File     string   `json:"file,omitempty"`
	Line     int      `json:"line,omitempty"`
	Column   int      `json:"column,omitempty"`
	Object   *finding `json:"object,omitempty"`
}

func newReport(check bool) *report {
	return &report{Check: check, Changes: []changeReport{}, Checked: checkedReport{WithoutSchema: []string{}}, Warnings: []any{}, Errors: []errorReport{}}
}

func (r *report) warn(msg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Warnings = append(r.Warnings, messageReport{msg})
}

func (r *report) changed(ch *changes, diffs bool) {
	names := map[string]string{"A": "added", "M": "modified", "D": "removed"}
	for _, e := range ch.entries() {
		c := changeReport{Path: filepath.ToSlash(e.path), Change: names[e.mark]}
		if diffs {
			p := ch.content[e.path]
			c.Diff = udiff.Unified("a/"+e.path, "b/"+e.path, string(p.old), string(p.new))
		}
		r.Changes = append(r.Changes, c)
	}
}

// write prints the report; err is what the render returned.
func (r *report) write(w io.Writer, err error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.OK = err == nil
	var stale checkFailed
	if err != nil && !errors.As(err, &stale) {
		r.Errors = append(r.Errors, errorReports(err)...)
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

// errorReports takes an error apart: one entry per instance, per problem and
// per CUE error.
func errorReports(err error) []errorReport {
	var all model.Errors
	if errors.As(err, &all) {
		var out []errorReport
		for _, e := range all {
			out = append(out, errorReports(e)...)
		}
		return out
	}
	base := errorReport{}
	var inst *model.InstanceError
	if errors.As(err, &inst) {
		base.Cluster, base.Instance, err = inst.Cluster, inst.Instance, inst.Err
	}
	var found findingsError
	if errors.As(err, &found) {
		var out []errorReport
		for _, f := range found {
			e := base
			e.Message, e.Path, e.Object = f.String(), f.Path, &f
			out = append(out, e)
		}
		return out
	}
	var ce cueerrors.Error
	if !errors.As(err, &ce) {
		base.Message = err.Error()
		return []errorReport{base}
	}
	var fe *model.FieldError
	explained := errors.As(err, &fe)
	seen := false
	var out []errorReport
	for _, one := range cueerrors.Errors(ce) {
		e := base
		e.Message, e.Path = one.Error(), strings.Join(one.Path(), ".")
		if explained && e.Path == fe.Path {
			if seen {
				continue
			}
			seen, e.Message = true, fe.Error()
		}
		for _, p := range cueerrors.Positions(one) {
			if file, own := ownFile(p.Filename()); own {
				e.File, e.Line, e.Column = file, p.Line(), p.Column()
				break
			}
		}
		out = append(out, e)
	}
	return out
}

// ownFile makes a CUE position relative to the working directory, and reports
// whether it is in a file the user edits: not rasm's own, nor a vendored one.
func ownFile(name string) (string, bool) {
	base := filepath.Base(name)
	if name == "" || strings.HasPrefix(base, "rasm_") || strings.Contains(filepath.ToSlash(name), "/cue.mod/") {
		return "", false
	}
	if wd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(wd, name); err == nil && !strings.HasPrefix(rel, "..") {
			name = rel
		}
	}
	return filepath.ToSlash(name), true
}
