package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"
	"sigs.k8s.io/yaml"

	"github.com/laecet/rasm/v2/internal/cache"
	"github.com/laecet/rasm/v2/internal/crd"
	"github.com/laecet/rasm/v2/internal/emit"
	"github.com/laecet/rasm/v2/internal/model"
	"github.com/laecet/rasm/v2/internal/schema"
	"github.com/laecet/rasm/v2/internal/ui"
)

// finding is one problem in one rendered object, as `render --json` prints it.
type finding struct {
	Cluster    string `json:"cluster"`
	Instance   string `json:"instance"`
	Source     string `json:"source"` // "chart 1: ...", "kustomization 2", "Resources"
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name"`
	schema.Problem
}

// where names the object, without the instance.
func (f finding) where() string {
	name := f.Name
	if f.Namespace != "" {
		name = f.Namespace + "/" + name
	}
	return f.Kind + " " + name
}

func (f finding) String() string {
	return fmt.Sprintf("%s: %s: %s", f.Source, f.where(), f.Problem)
}

// findingsError fails an instance whose objects have problems.
type findingsError []finding

func (e findingsError) Error() string {
	lines := make([]string, len(e))
	for i, f := range e {
		lines[i] = f.String()
	}
	return strings.Join(lines, "\n")
}

// outputChecker checks rendered objects against their kinds' schemas and keeps
// the problems that do not fail the render. Safe for concurrent use.
type outputChecker struct {
	moduleRoot string
	disk       *cache.Store // results by stream, so an unchanged chart is not read again
	lock       func() (crd.Lock, error)

	mu       sync.Mutex
	memo     map[string]*checkedStream
	vendored map[string]*vendoredSchema
	warnings []finding
	objects  int
	unknown  map[string]bool // "group/Kind" of the objects no schema covers
}

type checkedStream struct {
	once sync.Once
	docs []checkedDoc
	err  error
}

// checkedDoc is stored as JSON in the cache.
type checkedDoc struct {
	Finding  finding // of the object, Problem unset
	Problems []schema.Problem
	Unknown  string
	// Guess marks problems found with another release's schema than the
	// cluster's, which may be the schema's fault.
	Guess bool
}

type vendoredSchema struct {
	once sync.Once
	s    *schema.Schema
	err  error
}

func newOutputChecker(moduleRoot string, disk *cache.Store) *outputChecker {
	return &outputChecker{
		moduleRoot: moduleRoot,
		disk:       disk,
		lock:       sync.OnceValues(func() (crd.Lock, error) { return crd.ReadLock(moduleRoot) }),
		memo:       map[string]*checkedStream{},
		vendored:   map[string]*vendoredSchema{},
		unknown:    map[string]bool{},
	}
}

// check checks one source's documents. A problem in Resources is an error; in
// a chart's or a kustomization's output, what the component's checkOutput says.
func (c *outputChecker) check(inst model.Instance, source, stream string) error {
	declared := source == declaredSource
	if c == nil || !declared && inst.CheckOutput == "off" {
		return nil
	}
	rel, err := schema.Kubernetes(inst.Cluster.KubernetesVersion)
	if err != nil {
		return err
	}
	// Clusters share a chart's output: check it once per release.
	key := fmt.Sprintf("%s %t %t\x00%s", rel.Version, rel.Exact, declared, stream)
	c.mu.Lock()
	e := c.memo[key]
	if e == nil {
		e = &checkedStream{}
		c.memo[key] = e
	}
	c.mu.Unlock()
	e.once.Do(func() { e.docs, e.err = c.cached(key, rel, stream, declared) })
	if e.err != nil {
		return e.err
	}
	var failed findingsError
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, d := range e.docs {
		if d.Unknown != "" {
			c.unknown[d.Unknown] = true
			continue
		}
		c.objects++
		for _, p := range d.Problems {
			f := d.Finding
			f.Cluster, f.Instance, f.Source, f.Problem = inst.Cluster.Name, inst.Slug(), source, p
			if !d.Guess && (declared || inst.CheckOutput == "error") {
				failed = append(failed, f)
			} else {
				c.warnings = append(c.warnings, f)
			}
		}
	}
	if len(failed) > 0 {
		return failed
	}
	return nil
}

// cached is stream through the disk cache. The vendored schemas are part of
// the key, as the lock records them.
func (c *outputChecker) cached(key string, rel schema.Release, stream string, declared bool) ([]checkedDoc, error) {
	lock, err := c.lock()
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", crd.LockFile, err)
	}
	vendored, err := json.Marshal(lock)
	if err != nil {
		return nil, err
	}
	key = cache.Key("check", []byte(key), vendored)
	if v, ok := c.disk.Get(key); ok {
		var docs []checkedDoc
		if json.Unmarshal([]byte(v), &docs) == nil {
			return docs, nil
		}
	}
	docs, err := c.stream(rel, stream, declared)
	if err != nil {
		return nil, err
	}
	if b, err := json.Marshal(docs); err == nil {
		_ = c.disk.Put(key, string(b))
	}
	return docs, nil
}

// stream checks every object of a stream.
func (c *outputChecker) stream(rel schema.Release, stream string, declared bool) ([]checkedDoc, error) {
	docs, err := emit.Parse(stream)
	if err != nil {
		return nil, err
	}
	defs := sync.OnceValue(func() map[string]emit.Doc { return definitions(docs) })
	var out []checkedDoc
	for _, d := range docs {
		// Large, and written by a generator: only one's own is worth the time.
		if !declared && isCRD(d) {
			continue
		}
		var obj map[string]any
		if err := yaml.Unmarshal([]byte(d.Text), &obj); err != nil {
			return nil, fmt.Errorf("%s %s: %w", d.Kind, d.Name, err)
		}
		api, _ := obj["apiVersion"].(string)
		cd := checkedDoc{Finding: finding{APIVersion: api, Kind: d.Kind, Namespace: d.Namespace, Name: d.Name}}
		s, builtin := rel.Kind(api, d.Kind)
		switch {
		case s != nil:
			cd.Guess = !rel.Exact
			cd.Problems = s.Check(obj)
		case builtin && rel.Exact:
			msg := fmt.Sprintf("Kubernetes %s does not serve %s %s", rel.Version, api, d.Kind)
			if served := rel.Served(d.Group, d.Kind); len(served) > 0 {
				msg += "; it serves " + strings.Join(served, ", ")
			}
			cd.Problems = []schema.Problem{{Path: "apiVersion", Message: msg}}
		default:
			if !builtin {
				if s, err = c.custom(rel, defs(), d, path.Base(api)); err != nil {
					return nil, err
				}
			}
			if s == nil {
				cd.Unknown = d.Group + "/" + d.Kind
			} else {
				cd.Problems = s.Check(obj)
			}
		}
		out = append(out, cd)
	}
	return out, nil
}

func isCRD(d emit.Doc) bool {
	return d.Kind == "CustomResourceDefinition" && d.Group == "apiextensions.k8s.io"
}

// definitions indexes the CRDs among docs by the "group/Kind" they define.
func definitions(docs []emit.Doc) map[string]emit.Doc {
	out := map[string]emit.Doc{}
	for _, d := range docs {
		if isCRD(d) {
			for kind := range emit.CRDScopes([]emit.Doc{d}) {
				out[kind] = d
			}
		}
	}
	return out
}

// custom finds the schema of a custom object: from the CRD beside it, else
// from the schema vendored for it.
func (c *outputChecker) custom(rel schema.Release, defs map[string]emit.Doc, d emit.Doc, version string) (*schema.Schema, error) {
	if o, ok := defs[d.Group+"/"+d.Kind]; ok {
		var def any
		if err := yaml.Unmarshal([]byte(o.Text), &def); err != nil {
			return nil, fmt.Errorf("%s %s: %w", o.Kind, o.Name, err)
		}
		return rel.FromCRD(def, version)
	}
	key := strings.Join([]string{rel.Version, d.Group, version, d.Kind}, "/")
	c.mu.Lock()
	v := c.vendored[key]
	if v == nil {
		v = &vendoredSchema{}
		c.vendored[key] = v
	}
	c.mu.Unlock()
	v.once.Do(func() {
		lock, err := c.lock()
		if err != nil {
			v.err = fmt.Errorf("reading %s: %w", crd.LockFile, err)
			return
		}
		p := lock.Package(d.Group, version, d.Kind)
		if p == "" {
			return
		}
		file := filepath.Join(c.moduleRoot, "cue.mod", "gen", filepath.FromSlash(p), "types_gen.cue")
		if v.s, v.err = rel.FromCUE(file, d.Kind); errors.Is(v.err, os.ErrNotExist) {
			v.err = nil
		}
	})
	return v.s, v.err
}

// sorted returns the warnings in a stable order.
func (c *outputChecker) sorted() []finding {
	c.mu.Lock()
	defer c.mu.Unlock()
	sort.SliceStable(c.warnings, func(i, j int) bool {
		a, b := c.warnings[i], c.warnings[j]
		for _, p := range [][2]string{{a.Cluster, b.Cluster}, {a.Instance, b.Instance}, {a.Source, b.Source},
			{a.Kind, b.Kind}, {a.Namespace, b.Namespace}, {a.Name, b.Name}, {a.Path, b.Path}, {a.Message, b.Message}} {
			if p[0] != p[1] {
				return p[0] < p[1]
			}
		}
		return false
	})
	return c.warnings
}

// print lists the warnings on w, once the live view is over.
func (c *outputChecker) print(w io.Writer, st ui.Styles) {
	for _, l := range c.lines(maxWarnings) {
		lipgloss.Fprintln(w, st.Warn.Render("warning:")+" "+l)
	}
}

// lines are the warnings for a person: a problem several instances share is
// one line, and only the first limit are listed.
func (c *outputChecker) lines(limit int) []string {
	type group struct {
		first finding
		more  int
	}
	var order []string
	groups := map[string]*group{}
	for _, f := range c.sorted() {
		// The namespace often differs where nothing else does.
		k := strings.Join([]string{f.Source, f.Kind, f.Name, f.Problem.String()}, "\x00")
		if g := groups[k]; g != nil {
			g.more++
			continue
		}
		groups[k] = &group{first: f}
		order = append(order, k)
	}
	var out []string
	for i, k := range order {
		if i == limit {
			out = append(out, fmt.Sprintf("… and %d more problems in rendered objects (--json lists all)", len(order)-limit))
			break
		}
		g := groups[k]
		where := g.first.Cluster + "/" + g.first.Instance
		if g.more > 0 {
			where += fmt.Sprintf(" and %d more", g.more)
		}
		f := g.first
		f.Source, _, _ = strings.Cut(f.Source, " (") // a chart's origin
		out = append(out, fmt.Sprintf("%s: %s", where, f))
	}
	return out
}

// withoutSchema lists the kinds of the objects nothing could check.
func (c *outputChecker) withoutSchema() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.unknown))
	for k := range c.unknown {
		out = append(out, strings.TrimPrefix(k, "/"))
	}
	sort.Strings(out)
	return out
}

// summary is the value of the `checked` row, and its notes.
func (c *outputChecker) summary() (string, []string) {
	s := fmt.Sprintf("%d objects", c.objects)
	if c.objects == 1 {
		s = "1 object"
	}
	switch n := len(c.warnings); n {
	case 0:
		s += ", no problems"
	case 1:
		s += ", 1 problem"
	default:
		s += fmt.Sprintf(", %d problems", n)
	}
	var notes []string
	if u := c.withoutSchema(); len(u) > 0 {
		notes = append(notes, "no schema for "+strings.Join(u, ", "))
	}
	return s, notes
}
