package model

import (
	_ "embed"
	"fmt"
	"path/filepath"
	"runtime/debug"
	"sort"
	"sync"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"

	"github.com/laecet/rasm/v2/internal/cache"
	"github.com/laecet/rasm/v2/internal/crd"
)

//go:embed schema.cue
var schemaSrc string

// evaluator is one CUE context with the entry package and the component
// packages compiled into it. CUE evaluation does not parallelise within a
// context but does across contexts, so a render builds one evaluator per
// worker -- compiling is cheap (hundreds of milliseconds), evaluating 364
// instances is not.
type evaluator struct {
	ctx        *cue.Context
	ModuleRoot string
	entryRel   string
	// withoutResources: see Options.WithoutResources.
	withoutResources bool
	entry            *pkg
	clusters         cue.Value
	comps            cue.Value // inline `components`, when the entry package has one
	dirs             map[string]*pkg

	mu      sync.Mutex
	entries map[string][]waveEntry // per cluster key, parsed once per evaluator
}

func newEvaluator(mod, entryRel string, withoutResources bool) (*evaluator, error) {
	ev := &evaluator{ctx: cuecontext.New(), ModuleRoot: mod, entryRel: entryRel, dirs: map[string]*pkg{}, entries: map[string][]waveEntry{}, withoutResources: withoutResources}
	pkgs, err := ev.loadPackages([]string{entryRel})
	if err != nil {
		return nil, err
	}
	ev.entry = pkgs[entryRel]
	v := ev.entry.value
	ev.clusters = v.LookupPath(cue.ParsePath("clusters"))
	ev.comps = v.LookupPath(cue.ParsePath("components"))
	if !ev.clusters.Exists() {
		return nil, fmt.Errorf("no top-level `clusters` field in %s", filepath.Join(mod, entryRel))
	}
	// Typing the map here, rather than asking every fleet to write
	// `clusters: [_]: #Cluster`, is what gives wave entries their defaults.
	ev.clusters = ev.clusters.Unify(v.LookupPath(cue.ParsePath("#Clusters")))
	if err := ev.clusters.Err(); err != nil {
		return nil, err
	}
	return ev, nil
}

// loadDirs compiles the component packages at the given module-relative
// directories into this evaluator.
func (ev *evaluator) loadDirs(dirs []string) error {
	if len(dirs) == 0 {
		return nil
	}
	pkgs, err := ev.loadPackages(dirs)
	if err != nil {
		return err
	}
	for d, p := range pkgs {
		if !p.value.LookupPath(cue.ParsePath("Component")).Exists() {
			return fmt.Errorf("component package %s declares no top-level `Component`", d)
		}
		ev.dirs[d] = p
	}
	return nil
}

// Fleet is the evaluated fleet: every (cluster, instance) the waves declare.
type Fleet struct {
	// ModuleRoot is the root of the CUE module the fleet was loaded from.
	ModuleRoot string
	Instances  []Instance
	// Clusters are those with instances, whatever Options.Only keeps.
	Clusters []Cluster

	// How each instance's evaluation was obtained.
	Evaluated, Cached int

	registered []string
	// ev holds the CUE context while the fleet loads and is nil afterwards:
	// nothing can then read a value whose context has been released.
	ev *evaluator
}

// RegisteredKinds lists the kinds the entry package's #Resources accepts
// besides Kubernetes' own.
func (f *Fleet) RegisteredKinds() []string { return f.registered }

// Options tune Load. The zero value evaluates on two workers with no cache
// and no progress.
type Options struct {
	// KeepGoing evaluates every instance even after one fails, and returns
	// all the failures together (see Errors).
	KeepGoing bool
	// WithoutResources skips a component's `resources` and `Resources`,
	// and the schema checks they imply, so a fleet can be loaded before its
	// schemas are vendored -- which is what vendors them. Instances carry
	// charts, kustomizations and crds only, and are not cached.
	WithoutResources bool

	// Workers is the number of CUE contexts evaluating instances in parallel.
	// 0 means two. Each holds its own compiled copy of every package, about
	// 0.9 GB on a fleet of 500 instances, and the heap peaks well above what
	// is live: four evaluators peaked at 7.4 GB there, two at 4.4 GB, for 20
	// seconds more.
	Workers int
	// Only, when set, limits evaluation to the instances it keeps, together
	// with the other members of their groups: a group's Application takes
	// its sync wave from every member. Fleet.Instances then holds only those.
	Only func(cl Cluster, instance, slug string) bool
	// Cache stores each instance's evaluation, keyed by the hash of every CUE
	// source it depends on, so an unchanged instance is not evaluated again.
	Cache *cache.Store
	// Begin is told, before evaluation starts, the instances of each
	// cluster in wave order; Progress is told each instance as it
	// completes, from the evaluating goroutines, so it must be safe for
	// concurrent use.
	Begin    func(perCluster map[string][]string)
	Progress func(cluster, instance string)
}

// Load evaluates the entry package at root -- the one declaring `clusters` --
// and every component package the clusters' waves name.
func Load(root string) (*Fleet, error) { return LoadWith(root, Options{}) }

// LoadWith is Load with Options.
func LoadWith(root string, o Options) (*Fleet, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	mod, err := findModuleRoot(abs)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(mod, abs)
	if err != nil {
		return nil, err
	}
	if _, err := packageName(abs); err != nil {
		return nil, fmt.Errorf("%w; `rasm render` expects a CUE package declaring `clusters` there (see --src)", err)
	}
	// cue.mod/gen may have changed since this process last loaded the module,
	// as it does under `rasm watch`.
	crd.Forget(mod)
	ev, err := newEvaluator(mod, rel, o.WithoutResources)
	if err != nil {
		return nil, err
	}
	f := &Fleet{ModuleRoot: mod, registered: ev.entry.RegisteredKinds(), ev: ev}
	return f, f.expand(o)
}

func (f *Fleet) expand(o Options) error {
	plans, dirs, err := f.plan()
	if err != nil {
		return err
	}
	for _, pl := range plans {
		if len(pl.entries) > 0 {
			f.Clusters = append(f.Clusters, pl.cl)
		}
	}
	tasks, err := f.tasks(o, plans, dirs)
	if err != nil {
		return err
	}
	results := make([]Instance, len(tasks))
	if o.Begin != nil {
		per := map[string][]string{}
		for _, t := range tasks {
			pl := plans[t.plan]
			per[pl.cl.Name] = append(per[pl.cl.Name], pl.entries[t.entry].slug())
		}
		o.Begin(per)
	}
	progress := func(t task) {
		if o.Progress != nil {
			pl := plans[t.plan]
			o.Progress(pl.cl.Name, pl.entries[t.entry].slug())
		}
	}
	misses := f.fromCache(o, tasks, results, progress)
	if len(misses) > 0 {
		if err := f.evaluateAll(o, plans, dirs, tasks, misses, results, progress); err != nil {
			return err
		}
	}
	f.Instances = results
	f.release()
	sort.Slice(f.Instances, func(a, b int) bool {
		x, y := f.Instances[a], f.Instances[b]
		if x.Cluster.Name != y.Cluster.Name {
			return x.Cluster.Name < y.Cluster.Name
		}
		return x.Slug() < y.Slug()
	})
	return checkApplicationNames(f.Instances)
}

// release drops the CUE context and every value compiled into it, which
// nothing reads once the instances are evaluated, and hands the memory back
// before the renders start.
func (f *Fleet) release() {
	f.ev = nil
	debug.FreeOSMemory()
}
