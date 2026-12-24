package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aymanbagabas/go-udiff"
	"github.com/spf13/cobra"

	"github.com/laecet/rasm/v2/internal/cache"
	"github.com/laecet/rasm/v2/internal/emit"
	"github.com/laecet/rasm/v2/internal/model"
	"github.com/laecet/rasm/v2/internal/render"
	"github.com/laecet/rasm/v2/internal/ui"
)

// checkFailed is what a --check returns when something would change: the
// command has already said what, so only the exit code repeats it. The
// message is the command's own.
type checkFailed string

func (c checkFailed) Error() string { return string(c) }

// renderOptions are render's flags: the fleet's, plus where and how to
// write.
type renderOptions struct {
	fleetOptions
	out         string
	concurrency int
	keepStale   bool
	listChanges bool
	showDiff    bool
	check       bool
	json        bool
}

// maxWarnings is how many problems in rendered objects are listed in full.
const maxWarnings = 20

func (o *renderOptions) addFlags(c *cobra.Command) {
	o.fleetOptions.addFlags(c)
	c.Flags().StringVar(&o.out, "out", ".", "output root (deploy/ is created under it)")
	o.addChartsFlag(c)
	c.Flags().BoolVar(&o.keepStale, "keep-stale", false, "leave files in deploy/ that this render did not write")
	c.Flags().BoolVar(&o.listChanges, "changes", false, "list every file this render added, modified or removed")
	c.Flags().BoolVar(&o.showDiff, "diff", false, "print a unified diff of every changed file after the summary")
	c.Flags().BoolVar(&o.check, "check", false, "write and prune nothing; report what would change and exit 1 if anything would")
	c.Flags().IntVar(&o.concurrency, "concurrency", runtime.NumCPU(), "max parallel renders")
}

// validate rejects flag values no render can run with.
func (o *renderOptions) validate() error {
	if o.concurrency < 1 {
		return fmt.Errorf("--concurrency must be at least 1, not %d", o.concurrency)
	}
	return nil
}

// newRenderOptions is what render and watch start from: a --cluster or
// --select evaluates only the selection.
func newRenderOptions() renderOptions {
	return renderOptions{fleetOptions: fleetOptions{evalSelectedOnly: true}}
}

func renderCmd() *cobra.Command {
	o := newRenderOptions()
	c := &cobra.Command{
		Use:   "render",
		Short: "Render all clusters to the deploy tree",
		Example: `  rasm render
  rasm render --cluster aws-eu-central-1-dev
  rasm render --select env=prod                # every cluster whose env field is prod
  rasm render --changes                        # list every file that changed
  rasm render --diff                           # and show the diff of each
  rasm render --check                          # write nothing; exit 1 if deploy/ is out of date
  rasm render --json                           # the result for a script or an agent
  rasm render --keep-going                     # report every failing instance, not just the first
  rasm render --src examples/crd-schema --out /tmp/out`,
		RunE: func(cmd *cobra.Command, args []string) error { return runRender(&o) },
	}
	o.addFlags(c)
	c.Flags().BoolVar(&o.json, "json", false, "print the result as JSON: changes, warnings, and errors with their file and field")
	return c
}

// runRender is one render of the fleet (or the selected part of it) into
// deploy/, reported as the flags ask.
func runRender(o *renderOptions) error {
	if err := o.validate(); err != nil {
		return err
	}
	if !o.json {
		return renderFleet(o, nil)
	}
	res := newReport(o.check)
	err := renderFleet(o, res)
	if werr := res.write(os.Stdout, err); werr != nil {
		return werr
	}
	return err
}

// renderFleet renders and prints the live view, summary and diff, or fills res
// when it is not nil.
func renderFleet(o *renderOptions, res *report) error {
	t := renderTimes{start: time.Now()}
	rep := o.reporter()
	var disk *cache.Store
	defer func() {
		rep.Finish("")
		// After the live view has ended, so on every return it can print.
		if disk != nil {
			warnCacheWrites(func(msg string) { fmt.Fprintln(ui.Output(os.Stderr), rep.Styles().Warn.Render("warning:")+" "+msg) }, disk)
		}
	}()
	f, insts, err := o.load(rep)
	if err != nil {
		return err
	}
	t.load = time.Since(t.start)
	rep.Stage("rendering", perCluster(insts))

	var r *render.Renderer
	r, disk = o.newRenderer(f.ModuleRoot, rep)
	if res != nil {
		r.Warn = func(msg string) { res.warn(msg); rep.Warn(msg) }
	}
	checks := newOutputChecker(f.ModuleRoot, disk)
	t1 := time.Now()
	ch := newChanges(o.check)
	interrupted := rep.Interrupted()
	failures, failed := o.renderAll(r, checks, ch, insts, rep, interrupted)
	if res != nil {
		res.Clusters, res.Instances = countClusters(insts), len(insts)
		res.Checked = checkedReport{Objects: checks.objects, WithoutSchema: checks.withoutSchema()}
		for _, f := range checks.sorted() {
			res.Warnings = append(res.Warnings, f)
		}
		defer func() { res.changed(ch, o.showDiff) }()
	} else {
		defer func() {
			rep.Finish("")
			checks.print(os.Stderr, rep.Styles())
		}()
	}
	select {
	case <-interrupted:
		return fmt.Errorf("%w: the instances rendered so far are written in full; nothing was pruned", ui.ErrInterrupted)
	default:
	}
	if len(failures) > 0 && !o.keepGoing {
		return failures[0]
	}
	// With --keep-going, the clusters whose every instance passed are
	// finished; a cluster with a failure keeps its stale files.
	whole := insts
	if len(failed) > 0 {
		whole = nil
		for _, i := range insts {
			if !failed[i.Cluster.Path] {
				whole = append(whole, i)
			}
		}
	}
	if err := writeGroupApplications(o.out, ch, f.Instances, whole); err != nil {
		return err
	}
	if err := writeRootApplications(o.out, ch, whole); err != nil {
		return err
	}
	t.render = time.Since(t1)

	t2 := time.Now()
	if err := o.pruneStale(ch, whole, rep); err != nil {
		return err
	}
	t.prune = time.Since(t2)
	if len(failures) > 0 {
		sort.Slice(failures, func(i, j int) bool { return failures[i].Error() < failures[j].Error() })
		return model.Errors(failures)
	}
	if err := o.warnOrphans(f, rep); err != nil {
		return err
	}

	changed := "no changes"
	switch n := ch.total(); {
	case n > 0 && o.check:
		changed = fmt.Sprintf("%d files would change", n)
	case n > 0:
		changed = fmt.Sprintf("%d files changed", n)
	}
	rep.Finish(fmt.Sprintf("%s %d clusters · %d instances · %s · %s", rep.Styles().OK.Render("✓"),
		countClusters(insts), len(insts), changed, time.Since(t.start).Round(time.Millisecond)))
	if res == nil {
		o.printSummary(f, r.Stats(), checks, ch, insts, t)
	}
	if o.showDiff && res == nil {
		for _, e := range ch.entries() {
			c := ch.content[e.path]
			fmt.Println()
			ui.Diff(os.Stdout, udiff.Unified("a/"+e.path, "b/"+e.path, string(c.old), string(c.new)))
		}
	}
	if o.check && ch.total() > 0 {
		return checkFailed(fmt.Sprintf("deploy/ is out of date: %d files would change", ch.total()))
	}
	return nil
}

// renderTimes are the phases the summary reports.
type renderTimes struct {
	start               time.Time
	load, render, prune time.Duration
}

// renderAll renders every instance, --concurrency at a time. After Ctrl+C
// nothing new starts; without --keep-going nothing new starts after the
// first failure. It returns the failures and the cluster paths they hit.
func (o *renderOptions) renderAll(r *render.Renderer, checks *outputChecker, ch *changes, insts []model.Instance, rep *ui.Reporter, interrupted <-chan struct{}) ([]error, map[string]bool) {
	sem := make(chan struct{}, o.concurrency)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failures []error
	failed := map[string]bool{}
	for _, inst := range insts {
		inst := inst
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			// After Ctrl+C nothing new starts; what is in flight finishes
			// its writes, which are atomic, so deploy/ holds whole files.
			select {
			case <-interrupted:
				return
			default:
			}
			mu.Lock()
			stop := len(failures) > 0 && !o.keepGoing
			mu.Unlock()
			if stop {
				return
			}
			began := time.Now()
			rep.Working(inst.Cluster.Name, inst.Slug())
			if err := renderInstance(r, checks, ch, o.out, inst); err != nil {
				mu.Lock()
				failures = append(failures, err)
				failed[inst.Cluster.Path] = true
				mu.Unlock()
				return
			}
			ch.timed(inst, time.Since(began))
			rep.Done(inst.Cluster.Name, inst.Slug())
		}()
	}
	wg.Wait()
	return failures, failed
}

// pruneStale removes, from the trees of the clusters rendered in full, the
// files this render did not write. Only those clusters are pruned, so
// --cluster never reaches another's tree; --instance renders a partial
// tree, so nothing is pruned.
func (o *renderOptions) pruneStale(ch *changes, whole []model.Instance, rep *ui.Reporter) error {
	if o.keepStale || o.instance != "" {
		return nil
	}
	styles := rep.Styles()
	verb := "removed"
	if o.check {
		verb = "would remove"
	}
	var pruneErrs []error
	for _, p := range clusterPaths(whole) {
		stale, err := emit.Stale(o.out, p, ch.written)
		if err != nil {
			pruneErrs = append(pruneErrs, fmt.Errorf("prune deploy/%s: %w", p, err))
			continue
		}
		// Their last contents, for the diff.
		contents := map[string][]byte{}
		for _, f := range stale {
			contents[f], _ = os.ReadFile(filepath.Join(o.out, filepath.FromSlash(f)))
			rep.Info(fmt.Sprintf("  %s %s", styles.Warn.Render("✂ "+verb), styles.Dim.Render(f)))
		}
		ch.remove(stale, contents)
		if !o.check {
			if _, err := emit.Prune(o.out, p, ch.written); err != nil {
				pruneErrs = append(pruneErrs, fmt.Errorf("prune deploy/%s: %w", p, err))
			}
		}
	}
	return errors.Join(pruneErrs...)
}

// warnOrphans reports the cluster trees under deploy/ that belong to no
// cluster in the fleet, when the whole fleet was rendered.
func (o *renderOptions) warnOrphans(f *model.Fleet, rep *ui.Reporter) error {
	if o.filtered() {
		return nil
	}
	known := map[string]bool{}
	for _, i := range f.Instances {
		known[i.Cluster.Path] = true
	}
	orphans, err := emit.Orphans(o.out, known)
	if err != nil {
		return err
	}
	for _, orphan := range orphans {
		rep.Warn(fmt.Sprintf("deploy/%s belongs to no cluster in the fleet; left in place (its Applications may still be live -- remove it by hand once they are gone)", orphan))
	}
	return nil
}

// printSummary prints the rows under the finished view.
func (o *renderOptions) printSummary(f *model.Fleet, st render.Stats, checks *outputChecker, ch *changes, insts []model.Instance, t renderTimes) {
	loadDur, renderDur, pruneDur := t.load, t.render, t.prune
	t0 := t.start
	limit := 8
	if o.listChanges {
		limit = 0
	}
	rows := []ui.Row{
		{Key: "clusters", Value: fmt.Sprint(countClusters(insts))},
		{Key: "instances", Value: fmt.Sprint(len(insts))},
		{Key: "helm", Value: fmt.Sprintf("%d rendered, %d mem hits, %d disk hits", st.HelmRendered, st.HelmMem, st.HelmDisk)},
		{Key: "kustomize", Value: fmt.Sprintf("%d rendered, %d mem hits, %d disk hits", st.KustRendered, st.KustMem, st.KustDisk)},
	}
	checked, notes := checks.summary()
	rows = append(rows, ui.Row{Key: "checked", Value: checked, Notes: notes})
	switch {
	case o.instance != "":
		rows = append(rows, ui.Row{Key: "stale", Value: "not checked (--instance renders a partial tree)"})
	case o.keepStale:
		rows = append(rows, ui.Row{Key: "stale", Value: "kept (--keep-stale)"})
	}
	if o.noCache {
		rows = append(rows, ui.Row{Key: "cache", Value: "disabled (--no-cache)"})
	}
	changedKey := "changed"
	if o.check {
		changedKey = "would change"
	}
	rows = append(rows,
		ui.Row{Key: changedKey, Value: ch.summary(), Notes: ch.list(limit)},
		ui.Row{Key: "evaluate", Value: fmt.Sprintf("%v (%d evaluated, %d cached)", loadDur.Round(time.Millisecond), f.Evaluated, f.Cached)},
		ui.Row{Key: "render", Value: renderDur.Round(time.Millisecond).String()})
	if slow := ch.slowest(3); len(slow) > 0 && renderDur > time.Second {
		rows = append(rows, ui.Row{Key: "slowest", Value: strings.Join(slow, " · ")})
	}
	rows = append(rows, ui.Row{Key: "total", Value: time.Since(t0).Round(time.Millisecond).String()})
	if ui.Interactive(os.Stdout) {
		// Plain output already lists the phases as rows; the bar is for eyes.
		rows = append(rows, ui.Row{Key: "phases", Value: ui.Phases(os.Stdout, []ui.Segment{
			{Label: "evaluate", Dur: loadDur}, {Label: "render", Dur: renderDur}, {Label: "prune", Dur: pruneDur}})})
	}
	ui.Summary(os.Stdout, rows)
}
