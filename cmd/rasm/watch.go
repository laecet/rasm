package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/spf13/cobra"

	"github.com/laecet/rasm/v2/internal/model"
	"github.com/laecet/rasm/v2/internal/ui"
)

func watchCmd() *cobra.Command {
	o := newRenderOptions()
	c := &cobra.Command{
		Use:   "watch",
		Short: "Re-render whenever the fleet's sources change",
		Long: `watch renders once, then watches the CUE module for changes and renders again
each time something under it is saved -- CUE files, vendored schemas, local
charts, the .env and .helmignore files they read. deploy/ and hidden
directories are not watched, nor is whatever watch's own output is redirected
to. With the evaluation and render caches warm a change shows up in deploy/ in
about a second. Every render flag applies; --diff makes it a live preview of
what each edit changes.`,
		Example: `  rasm watch
  rasm watch --cluster aws-eu-central-1-dev --diff`,
		RunE: func(cmd *cobra.Command, args []string) error { return runWatch(&o) },
	}
	o.addFlags(c)
	return c
}

// ignoredDir says whether a directory is left unwatched: the output tree,
// VCS state and anything hidden.
func ignoredDir(rel string) bool {
	base := filepath.Base(rel)
	return rel == "deploy" || strings.HasPrefix(rel, "deploy/") || (strings.HasPrefix(base, ".") && base != ".")
}

// inIgnoredDir says whether a changed path lies under a directory left
// unwatched; the path itself is isSource's to judge (.env counts).
func inIgnoredDir(rel string) bool {
	for dir := path.Dir(rel); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if ignoredDir(dir) {
			return true
		}
	}
	return false
}

// sourceExts are the extensions of the files that can affect a render: a list
// of what counts, never of what does not (docs/design.md, "watch").
var sourceExts = map[string]bool{
	".cue": true, ".yaml": true, ".yml": true, ".json": true, ".toml": true, ".txt": true, ".md": true,
	".tpl": true, ".tmpl": true, ".gotmpl": true, ".tgz": true,
	".conf": true, ".cfg": true, ".ini": true, ".properties": true, ".env": true, ".xml": true,
	".sh": true, ".py": true, ".js": true, ".lua": true, ".rego": true, ".sql": true,
	".pem": true, ".crt": true,
}

// isSource says whether a changed file can affect a render: one with a
// source extension that is not an editor's swap or backup file.
func isSource(rel string) bool {
	base := filepath.Base(rel)
	// An editor's backup or safe-write copy, of a dotfile too.
	if strings.HasSuffix(base, "~") || strings.Contains(base, "___jb_") {
		return false
	}
	// The dotfiles a kustomize generator or a chart reads.
	if base == ".env" || strings.HasPrefix(base, ".env.") || base == ".helmignore" {
		return true
	}
	if strings.HasPrefix(base, ".") {
		return false
	}
	return sourceExts[strings.ToLower(filepath.Ext(base))]
}

// isOwnOutput reports whether path is the file standard output or standard
// error is redirected to.
func isOwnOutput(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	for _, f := range []*os.File{os.Stdout, os.Stderr} {
		if st, err := f.Stat(); err == nil && os.SameFile(fi, st) {
			return true
		}
	}
	return false
}

// watchTree watches dir and every directory under it that is not ignored,
// and returns the source files it holds, relative to mod.
func watchTree(w *fsnotify.Watcher, mod, dir string) ([]string, error) {
	var sources []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(mod, p)
		rel = filepath.ToSlash(rel)
		if !d.IsDir() {
			if isSource(rel) {
				sources = append(sources, rel)
			}
			return nil
		}
		if rel != "." && ignoredDir(rel) {
			return filepath.SkipDir
		}
		_ = w.Add(p)
		return nil
	})
	return sources, err
}

func runWatch(o *renderOptions) error {
	// Before the loop, which reports a failed render and carries on.
	if err := o.validate(); err != nil {
		return err
	}
	mod, err := model.ModuleRoot(o.src)
	if err != nil {
		return err
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer w.Close()
	// Every directory under the module: fsnotify is not recursive.
	if _, err := watchTree(w, mod, mod); err != nil {
		return err
	}
	st := ui.NewStyles()
	run := func(why string) error {
		if why != "" {
			fmt.Fprintln(os.Stderr)
			fmt.Fprintln(ui.Output(os.Stderr), st.Dim.Render(fmt.Sprintf("── %s · %s", time.Now().Format("15:04:05"), why)))
		}
		err := runRender(o)
		if errors.Is(err, ui.ErrInterrupted) {
			return err
		}
		if err != nil {
			fmt.Fprintln(ui.Output(os.Stderr), st.Err.Render("error:"), err)
		}
		return nil
	}
	if err := run(""); err != nil {
		return err
	}
	fmt.Fprintln(ui.Output(os.Stderr), st.Dim.Render("watching "+mod+" (Ctrl+C to stop)"))

	// Saves arrive as bursts of events; one render per burst.
	const settle = 300 * time.Millisecond
	var (
		timer   *time.Timer
		changed = map[string]bool{}
	)
	for {
		var due <-chan time.Time
		if timer != nil {
			due = timer.C
		}
		select {
		case ev, ok := <-w.Events:
			if !ok {
				return nil
			}
			rel, _ := filepath.Rel(mod, ev.Name)
			rel = filepath.ToSlash(rel)
			// A change of mode or times alone changes no render.
			if ev.Op == fsnotify.Chmod || inIgnoredDir(rel) {
				continue
			}
			// What watch itself writes is no source, whatever its name:
			// `rasm watch > preview.txt` would render without end.
			if isOwnOutput(ev.Name) {
				continue
			}
			var sources []string
			if fi, err := os.Stat(ev.Name); ev.Has(fsnotify.Create) && err == nil && fi.IsDir() {
				// What the directory already holds was written before it
				// was watched, and sends no events of its own.
				sources, _ = watchTree(w, mod, ev.Name)
			} else if isSource(rel) {
				sources = []string{rel}
			}
			if len(sources) == 0 {
				continue
			}
			for _, s := range sources {
				changed[s] = true
			}
			if timer == nil {
				timer = time.NewTimer(settle)
			} else {
				timer.Reset(settle)
			}
		case err, ok := <-w.Errors:
			if !ok {
				return nil
			}
			fmt.Fprintln(ui.Output(os.Stderr), st.Warn.Render("watch:"), err)
		case <-due:
			timer = nil
			names := make([]string, 0, len(changed))
			for n := range changed {
				names = append(names, n)
			}
			changed = map[string]bool{}
			why := strings.Join(names, ", ")
			if len(names) > 3 {
				why = fmt.Sprintf("%s and %d more", strings.Join(names[:3], ", "), len(names)-3)
			}
			if err := run("changed: " + why); err != nil {
				return err
			}
		}
	}
}
