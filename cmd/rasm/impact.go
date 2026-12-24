package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/laecet/rasm/v2/internal/emit"
	"github.com/laecet/rasm/v2/internal/impact"
	"github.com/laecet/rasm/v2/internal/model"
	"github.com/laecet/rasm/v2/internal/ui"
)

type impactOptions struct {
	renderOptions
	from string
}

func impactCmd() *cobra.Command {
	o := impactOptions{renderOptions: newRenderOptions()}
	c := &cobra.Command{
		Use:   "impact",
		Short: "Say what this branch changes in the fleet, and on which clusters",
		Long: `Renders the fleet in memory and compares it with the deploy/ committed where
this branch left --from. The same change on many clusters is reported once,
the riskiest first: removed objects, CRDs, storage, permissions, then chart
versions, replicas, images and restarts. Writes nothing.`,
		Example: `  rasm impact                       # since this branch left main
  rasm impact --from HEAD           # what is not committed yet
  rasm impact --select env=prod     # on the production clusters
  rasm impact --json                # for a script or an agent`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runImpact(&o, cmd.OutOrStdout()) },
	}
	o.fleetOptions.addFlags(c)
	o.addChartsFlag(c)
	c.Flags().StringVar(&o.from, "from", "main", "branch, tag or commit to compare with")
	c.Flags().StringVar(&o.out, "out", ".", "output root, holding the committed deploy/")
	c.Flags().IntVar(&o.concurrency, "concurrency", runtime.NumCPU(), "max parallel renders")
	c.Flags().BoolVar(&o.json, "json", false, "print the result as JSON: every change with its clusters, values, warnings and errors")
	return c
}

// impactReport is what `impact --json` prints, whether or not it succeeded.
type impactReport struct {
	OK         bool              `json:"ok"`
	From       string            `json:"from"`
	Commit     string            `json:"commit"` // what deploy/ was compared with
	Instances  int               `json:"instances"`
	Changed    int               `json:"changed"` // instances with a change, those removed included
	Components []componentReport `json:"components"`
	Changes    []impact.Change   `json:"changes"`
	Warnings   []any             `json:"warnings"` // finding, or messageReport
	Errors     []errorReport     `json:"errors"`
}

// componentReport is a component that changes and its instances that do: the
// ones a change with "all" applies to. The root and group Applications come
// under the name "".
type componentReport struct {
	Component string          `json:"component"`
	Targets   []impact.Target `json:"targets"`
}

func runImpact(o *impactOptions, w io.Writer) error {
	if err := o.validate(); err != nil {
		return err
	}
	res := &impactReport{From: o.from, Components: []componentReport{}, Changes: []impact.Change{}, Warnings: []any{}, Errors: []errorReport{}}
	err := o.compare(res)
	if !o.json {
		if err != nil {
			return err
		}
		printImpact(ui.Output(w), res)
		return nil
	}
	res.OK = err == nil
	for n, c := range res.Changes {
		if c.All {
			res.Changes[n].Targets = nil
		}
	}
	if err != nil {
		res.Errors = append(res.Errors, errorReports(err)...)
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if werr := enc.Encode(res); werr != nil {
		return werr
	}
	return err
}

func (o *impactOptions) compare(res *impactReport) error {
	base, err := mergeBase(o.out, o.from)
	if err != nil {
		return err
	}
	res.Commit = base
	rep := o.reporter()
	defer rep.Finish("")
	f, insts, err := o.load(rep)
	// An instance may be gone from the whole fleet: that is its change.
	var gone nothingMatches
	if err != nil && (o.instance == "" || !errors.As(err, &gone)) {
		return err
	}
	res.Instances = len(insts)
	t, terr := newTree(&o.fleetOptions, f)
	if terr != nil {
		return terr
	}
	before, cerr := committed(o.out, base)
	if cerr != nil {
		return cerr
	}
	if err != nil && len(t.objects(before)) == 0 {
		return err
	}
	notes := newReport(true)
	warn := func(msg string) { notes.warn(msg); rep.Warn(msg) }
	after, err := o.renderTree(res, f, insts, rep, warn)
	if err != nil {
		return err
	}
	if err := o.keepOrphans(t, before, after, warn); err != nil {
		return err
	}
	if !t.anyRendered(before) {
		warn(fmt.Sprintf("%s holds no rendered files in %s, so everything counts as added; commit deploy/, or name the directory that holds it with --out", o.from, filepath.Join(o.out, "deploy")))
	}
	// Workers warn in any order.
	sort.SliceStable(notes.Warnings, func(i, j int) bool {
		return notes.Warnings[i].(messageReport).Message < notes.Warnings[j].(messageReport).Message
	})
	res.Warnings = append(notes.Warnings, res.Warnings...)
	changes, err := impact.Compare(t.objects(before), t.objects(after))
	if err != nil {
		return err
	}
	res.Changes = append(res.Changes, changes...)
	names, by := byComponent(res.Changes)
	for _, name := range names {
		ts := targets(by[name])
		res.Components = append(res.Components, componentReport{name, ts})
		if name != "" {
			res.Changed += len(ts)
		}
	}
	return nil
}

// renderTree renders the instances in memory: their files by path.
func (o *impactOptions) renderTree(res *impactReport, f *model.Fleet, insts []model.Instance, rep *ui.Reporter, warn func(string)) (map[string][]byte, error) {
	rep.Stage("rendering", perCluster(insts))
	r, disk := o.newRenderer(f.ModuleRoot, rep)
	r.Warn = warn
	checks := newOutputChecker(f.ModuleRoot, disk)
	ch := newChanges(true)
	ch.memory = true
	// Nothing is written, so Ctrl+C may end it at once: no Interrupted here.
	failures, _ := o.renderAll(r, checks, ch, insts, rep, nil)
	for _, f := range checks.sorted() {
		res.Warnings = append(res.Warnings, f)
	}
	if !o.json {
		defer func() {
			rep.Finish("")
			checks.print(os.Stderr, rep.Styles())
		}()
	}
	if len(failures) > 0 {
		sort.Slice(failures, func(i, j int) bool { return failures[i].Error() < failures[j].Error() })
		return nil, model.Errors(failures)
	}
	if o.instance == "" {
		if err := errors.Join(writeGroupApplications(o.out, ch, f.Instances, insts), writeRootApplications(o.out, ch, insts)); err != nil {
			return nil, err
		}
	}
	files := map[string][]byte{}
	for p, c := range ch.content {
		files[p] = c.new
	}
	return files, nil
}

// keepOrphans adds to after the trees of clusters gone from the fleet, which
// stay until someone deletes them, and warns about them.
func (o *impactOptions) keepOrphans(t *tree, before, after map[string][]byte, warn func(string)) error {
	deleted := map[string]bool{}
	for p := range before {
		cluster, _, _, ok := t.split(p)
		if _, known := t.clusters[cluster]; known {
			continue
		}
		b, err := os.ReadFile(filepath.Join(o.out, filepath.FromSlash(p)))
		switch {
		case err == nil:
			after[p] = b
		case !errors.Is(err, fs.ErrNotExist):
			return err
		case ok:
			deleted[cluster] = true
		}
	}
	if o.onClusters() {
		for cluster := range deleted {
			warn(fmt.Sprintf("files were deleted from deploy/%s, which belongs to no cluster in the fleet: %s cannot tell whether to include them; run without it to see them", cluster, o.describe()))
		}
		return nil
	}
	known := map[string]bool{}
	for p := range t.clusters {
		known[p] = true
	}
	orphans, err := emit.Orphans(o.out, known)
	for _, p := range orphans {
		warn(fmt.Sprintf("deploy/%s belongs to no cluster in the fleet, but its files are still there: they do not count as removed until they are deleted", p))
	}
	return err
}

// onClusters reports whether the flags select clusters.
func (o *fleetOptions) onClusters() bool { return o.cluster != "" || len(o.selects) > 0 }

// tree reads the paths of a deploy tree as the objects of its instances.
type tree struct {
	o         *fleetOptions
	sels      []model.Selector
	clusters  map[string]model.Cluster     // by path
	instances map[[2]string]placedInstance // by cluster path and slug
	elsewhere map[string]placedInstance    // by slug, for one a cluster no longer has
}

// placedInstance is what a file's path does not say about its instance.
type placedInstance struct{ component, namespace string }

func newTree(o *fleetOptions, f *model.Fleet) (*tree, error) {
	sels, err := o.selectors()
	if err != nil {
		return nil, err
	}
	t := &tree{o: o, sels: sels, clusters: map[string]model.Cluster{}, instances: map[[2]string]placedInstance{}, elsewhere: map[string]placedInstance{}}
	for _, c := range f.Clusters {
		t.clusters[c.Path] = c
	}
	for _, i := range f.Instances {
		p := placedInstance{i.Component, i.DestinationNamespace()}
		t.instances[[2]string{i.Cluster.Path, i.Slug()}] = p
		t.elsewhere[i.Slug()] = p
	}
	return t, nil
}

// split takes a file's path apart: the cluster's, the instance and the rest.
// ok is false for a file that is not an instance's or a group's object.
func (t *tree) split(p string) (cluster, slug, rest string, ok bool) {
	segs := strings.Split(strings.TrimPrefix(p, "deploy/"), "/")
	// A cluster's path may itself hold a directory named components.
	for n := len(segs) - 1; n > 0; n-- {
		cluster = strings.Join(segs[:n], "/")
		if _, known := t.clusters[cluster]; known {
			slug, rest, ok = splitUnder(segs[n:])
			return cluster, slug, rest, ok
		}
	}
	for n := 1; n < len(segs); n++ {
		if slug, rest, ok = splitUnder(segs[n:]); ok {
			return strings.Join(segs[:n], "/"), slug, rest, true
		}
	}
	return strings.Join(segs[:len(segs)-1], "/"), "", "", false
}

// splitUnder is split for the part below the cluster's directory.
func splitUnder(segs []string) (slug, rest string, ok bool) {
	for _, s := range segs {
		if strings.HasPrefix(s, ".") {
			return "", "", false
		}
	}
	under := segs[1:]
	switch {
	case segs[0] == "components" && (len(under) == 4 || len(under) == 5) && strings.HasSuffix(under[len(under)-1], ".yaml"):
		at := len(under) - 3 // <namespace>/<name>/<Kind>.yaml
		return strings.Join(under[:at], "/"), strings.Join(under[at:], "/"), true
	case segs[0] == "applications" && (len(under) == 1 || len(under) == 2):
		slug, ok = strings.CutSuffix(strings.Join(under, "/"), ".application.gen.yaml")
		return slug, "application", ok
	}
	return "", "", false
}

// isRoot reports whether the file at p is a cluster's root Application.
func (t *tree) isRoot(p, cluster string, text []byte) bool {
	if cl, known := t.clusters[cluster]; known && cl.HasRootApplication() && p == filepath.ToSlash(emit.RootApplicationPath(cl.Path, cl.Name)) {
		return true // whatever source its overrides give it
	}
	return strings.HasSuffix(p, ".gen.yaml") && path.Dir(p) == "deploy/"+cluster && emit.IsRootApplication(text, cluster)
}

func (t *tree) anyRendered(files map[string][]byte) bool {
	for p := range files {
		if _, _, _, ok := t.split(p); ok {
			return true
		}
	}
	return false
}

// objects are the files' objects the flags select, in the order of their paths.
func (t *tree) objects(files map[string][]byte) []impact.Object {
	groups := map[[2]string]bool{}
	for p := range files {
		if cluster, slug, _, ok := t.split(p); ok {
			if g, _, grouped := strings.Cut(slug, "/"); grouped {
				groups[[2]string{cluster, g}] = true
			}
		}
	}
	var out []impact.Object
	for _, p := range slices.Sorted(maps.Keys(files)) {
		cluster, slug, rest, ok := t.split(p)
		if !ok {
			if !t.isRoot(p, cluster, files[p]) {
				continue
			}
			rest = path.Base(p)
		}
		o := impact.Object{Cluster: "deploy/" + cluster, Instance: slug, Path: rest, Text: files[p]}
		cl, known := t.clusters[cluster]
		if known {
			o.Cluster, o.Env = cl.Name, cl.Fields["env"]
		} else if t.o.onClusters() {
			continue
		}
		if slug == "" || rest == "application" && groups[[2]string{cluster, slug}] {
			// The cluster's or a group's Application is no instance's.
			if t.o.instance != "" || known && !t.o.keeps(model.Instance{Cluster: cl}, t.sels) {
				continue
			}
			out = append(out, o)
			continue
		}
		name := path.Base(slug)
		if !t.o.keeps(model.Instance{Cluster: cl, Instance: name, Group: groupOf(slug, name)}, t.sels) {
			continue
		}
		in, placed := t.instances[[2]string{cluster, slug}]
		if !placed {
			in, placed = t.elsewhere[slug]
		}
		if !placed {
			in.component = slug
		}
		o.Component = in.component
		if ns, _, namespaced := strings.Cut(rest, "/"); namespaced && ns != emit.ClusterScoped && ns != in.namespace {
			o.Namespace = ns
		}
		out = append(out, o)
	}
	return out
}

func git(dir string, stdin io.Reader, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var stderr bytes.Buffer
	cmd.Stdin, cmd.Stderr, cmd.Env = stdin, &stderr, append(os.Environ(), chosenRepository...)
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = errors.New(msg)
		}
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out, nil
}

// mergeBase is the commit where the current branch left from: what from has
// gained since is not this branch's doing.
func mergeBase(dir, from string) (string, error) {
	if _, err := git(dir, nil, "rev-parse", "--git-dir"); err != nil {
		return "", err
	}
	// While a merge is being resolved, the files already hold the other side.
	ours := []string{"HEAD"}
	if _, err := resolve(dir, "MERGE_HEAD"); err == nil {
		ours = append(ours, "MERGE_HEAD")
	}
	// The local branch may be behind the remote's, or missing, as in CI.
	found := false
	var bases []string
	for _, ref := range []string{from, from + "@{upstream}", "origin/" + from} {
		commit, err := resolve(dir, ref)
		if err != nil {
			continue
		}
		found = true
		if out, err := git(dir, nil, append([]string{"merge-base", commit}, ours...)...); err == nil {
			bases = append(bases, strings.TrimSpace(string(out)))
		}
	}
	if !found {
		return "", fmt.Errorf("--from %s: no such branch, tag or commit here; name another, or fetch it first (in CI, check out the full history)", from)
	}
	if len(bases) == 0 {
		return "", fmt.Errorf("--from %s: no common history with HEAD; fetch the full history (git fetch --unshallow)", from)
	}
	// The latest of them.
	out, err := git(dir, nil, append([]string{"merge-base", "--independent"}, bases...)...)
	if err != nil {
		return "", err
	}
	return strings.Fields(string(out))[0], nil
}

func resolve(dir, ref string) (string, error) {
	out, err := git(dir, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	return strings.TrimSpace(string(out)), err
}

// committed reads every file of deploy/ under dir as of commit.
func committed(dir, commit string) (map[string][]byte, error) {
	list, err := git(dir, nil, "ls-tree", "-r", "-z", commit, "--", "deploy/")
	if err != nil {
		return nil, err
	}
	var paths []string
	var want strings.Builder
	for _, line := range strings.Split(string(list), "\x00") {
		meta, p, ok := strings.Cut(line, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 3 || f[1] != "blob" || !strings.HasSuffix(p, ".yaml") {
			continue
		}
		paths = append(paths, p)
		want.WriteString(f[2] + "\n")
	}
	files := make(map[string][]byte, len(paths))
	if len(paths) == 0 {
		return files, nil
	}
	blobs, err := git(dir, strings.NewReader(want.String()), "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	// Each is "<id> blob <size>\n<contents>\n".
	r := bufio.NewReader(bytes.NewReader(blobs))
	for _, p := range paths {
		head, err := r.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("git cat-file: %s: %w", p, err)
		}
		f := strings.Fields(head)
		size, err := strconv.Atoi(f[len(f)-1])
		if err != nil {
			return nil, fmt.Errorf("git cat-file: %s: %s", p, strings.TrimSpace(head))
		}
		body := make([]byte, size+1)
		if _, err := io.ReadFull(r, body); err != nil {
			return nil, fmt.Errorf("git cat-file: %s: %w", p, err)
		}
		files[p] = body[:size]
	}
	return files, nil
}
