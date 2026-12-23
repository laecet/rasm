package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/laecet/rasm/internal/cache"
	"github.com/laecet/rasm/internal/crd"
	"github.com/laecet/rasm/internal/model"
	"github.com/laecet/rasm/internal/render"
	"github.com/laecet/rasm/internal/ui"
)

// fleetOptions are the flags every command that evaluates the fleet shares:
// where it is, how to evaluate it, and which part of it the command is about.
type fleetOptions struct {
	src         string
	noCache     bool
	evalWorkers int
	noProgress  bool
	keepGoing   bool

	cluster  string
	instance string
	selects  []string
	// chartDirs are searched for vendored charts by the commands that render.
	chartDirs []string

	// brief shows a spinner while loading rather than the per-cluster view,
	// for commands whose own stage is what matters.
	brief bool
	// withoutResources loads charts and kustomizations only (vendor crds).
	withoutResources bool
	// evalSelectedOnly evaluates only the selection, for the commands that
	// use the selected instances alone.
	evalSelectedOnly bool
}

func (o *fleetOptions) addFlags(c *cobra.Command) {
	c.Flags().StringVar(&o.src, "src", ".", "path to the CUE fleet module")
	c.Flags().BoolVar(&o.noCache, "no-cache", false, "disable the evaluation and render caches")
	c.Flags().IntVar(&o.evalWorkers, "eval-workers", 0, "CUE evaluators running in parallel (default: 2; each holds its own copy of the packages, so memory grows with it)")
	c.Flags().BoolVar(&o.noProgress, "no-progress", false, "plain progress lines instead of the live view (automatic when not a terminal)")
	c.Flags().BoolVar(&o.keepGoing, "keep-going", false, "carry on past a failing instance and report every failure at the end")
	c.Flags().StringVar(&o.cluster, "cluster", "", "only this cluster")
	c.Flags().StringVar(&o.instance, "instance", "", "only this instance (the component name unless the wave renamed it)")
	c.Flags().StringArrayVar(&o.selects, "select", nil, "only clusters whose fields match, e.g. env=prod or cloud=aws,environment.name!=dev (repeatable; all must hold)")
}

// filtered reports whether any selection flag is set.
func (o *fleetOptions) filtered() bool {
	return o.cluster != "" || o.instance != "" || len(o.selects) > 0
}

// selectors parses the --select flags.
func (o *fleetOptions) selectors() ([]model.Selector, error) {
	var sels []model.Selector
	for _, s := range o.selects {
		sel, err := model.ParseSelector(s)
		if err != nil {
			return nil, err
		}
		sels = append(sels, sel)
	}
	return sels, nil
}

// load evaluates the fleet, reporting progress to rep, and returns it with
// the instances the selection flags keep.
func (o *fleetOptions) load(rep *ui.Reporter) (*model.Fleet, []model.Instance, error) {
	sels, err := o.selectors()
	if err != nil {
		return nil, nil, err
	}
	root, cached := cacheRoot()
	if !cached {
		warnNoCacheDir.Do(func() { rep.Warn(noCacheDirWarning) })
	}
	if cached && !o.noCache {
		go cache.SweepDaily(root, cacheMaxAge, "eval", "renders")
	}
	evalCache := cache.New(filepath.Join(root, "eval"), o.noCache || !cached)
	defer warnCacheWrites(rep.Warn, evalCache)
	rep.Phase("Evaluating the fleet")
	f, err := model.LoadWith(o.src, model.Options{
		Workers:          o.evalWorkers,
		KeepGoing:        o.keepGoing,
		WithoutResources: o.withoutResources,
		Cache:            evalCache,
		Only:             o.only(sels),
		Begin: func(per map[string][]string) {
			if !o.brief {
				rep.Stage("evaluating", per)
			}
		},
		Progress: func(cluster, instance string) {
			if !o.brief {
				rep.Done(cluster, instance)
			}
		},
	})
	if err != nil {
		return nil, nil, err
	}
	insts := f.Instances
	if o.filtered() {
		var keep []model.Instance
		for _, i := range insts {
			if o.keeps(i, sels) {
				keep = append(keep, i)
			}
		}
		insts = keep
		if len(insts) == 0 {
			return nil, nil, fmt.Errorf("nothing matches %s", o.describe())
		}
	}
	return f, insts, nil
}

// only narrows evaluation to the selection, for the commands that use the
// selected instances alone; explain and vendor need the whole fleet.
func (o *fleetOptions) only(sels []model.Selector) func(model.Cluster, string, string) bool {
	if !o.evalSelectedOnly || !o.filtered() {
		return nil
	}
	return func(cl model.Cluster, instance, slug string) bool {
		return o.keeps(model.Instance{Cluster: cl, Instance: instance, Group: groupOf(slug, instance)}, sels)
	}
}

// groupOf recovers the group from a slug, group/instance or instance.
func groupOf(slug, instance string) string {
	if g, ok := strings.CutSuffix(slug, "/"+instance); ok {
		return g
	}
	return ""
}

func (o *fleetOptions) keeps(i model.Instance, sels []model.Selector) bool {
	if o.cluster != "" && i.Cluster.Name != o.cluster {
		return false
	}
	if o.instance != "" && i.Instance != o.instance && i.Slug() != o.instance {
		return false
	}
	for _, s := range sels {
		if !s.Match(i.Cluster) {
			return false
		}
	}
	return true
}

// describe spells the selection flags out, for messages.
func (o *fleetOptions) describe() string {
	var parts []string
	if o.cluster != "" {
		parts = append(parts, "--cluster "+o.cluster)
	}
	if o.instance != "" {
		parts = append(parts, "--instance "+o.instance)
	}
	for _, s := range o.selects {
		parts = append(parts, "--select "+s)
	}
	return strings.Join(parts, " ")
}

// reporter starts progress reporting on stderr as the flags ask.
func (o *fleetOptions) reporter() *ui.Reporter {
	return ui.Start(os.Stderr, !o.noProgress && ui.Interactive(os.Stderr))
}

// addChartsFlag registers --charts, for the commands that render charts.
func (o *fleetOptions) addChartsFlag(c *cobra.Command) {
	c.Flags().StringSliceVar(&o.chartDirs, "charts", nil, "directories to search for vendored charts")
}

// Said once per process, by whichever of load and newRenderer comes first,
// and whatever --no-cache says: charts are downloaded again either way.
var warnNoCacheDir sync.Once

const noCacheDirWarning = "no user cache directory (is $HOME set?): nothing is cached, and charts are downloaded again on every run"

// newRenderer is the renderer every rendering command uses: the shared chart
// store and render cache, warnings through rep.
func (o *fleetOptions) newRenderer(moduleRoot string, rep *ui.Reporter) (*render.Renderer, *cache.Store) {
	root, cached := cacheRoot()
	disk := cache.New(filepath.Join(root, "renders"), o.noCache || !cached)
	var r *render.Renderer
	if !cached {
		warnNoCacheDir.Do(func() { rep.Warn(noCacheDirWarning) })
		r = render.New(o.chartDirs, "", moduleRoot, disk, o.noCache)
		// Downloads still need somewhere to land: made on the first one.
		r.ChartDirFunc = scratchDir
	} else {
		r = render.New(o.chartDirs, filepath.Join(root, "charts"), moduleRoot, disk, o.noCache)
	}
	r.Warn = rep.Warn
	r.Scopes = sync.OnceValues(func() (map[string]bool, error) {
		lock, err := crd.ReadLock(moduleRoot)
		return lock.Scopes(), err
	})
	return r, disk
}

// warnCacheWrites reports the first failed write of each store once: a full
// or read-only cache directory otherwise only shows as every run staying cold.
func warnCacheWrites(warn func(string), stores ...*cache.Store) {
	for _, s := range stores {
		if err := s.WriteErr(); err != nil {
			warn(fmt.Sprintf("cache %s is not writable, so later runs will not be faster: %v", s.Dir(), err))
		}
	}
}

// pickInstance has the user choose an instance on the terminal: the cluster
// first when there is more than one, then the instance.
func pickInstance(insts []model.Instance) (model.Instance, error) {
	cls := clusters(insts)
	if len(cls) == 0 {
		return model.Instance{}, fmt.Errorf("the fleet has no instances to choose from")
	}
	cluster := cls[0].Name
	if len(cls) > 1 {
		names := make([]string, len(cls))
		for i, c := range cls {
			names[i] = c.Name
		}
		var err error
		if cluster, err = ui.Select("Which cluster?", names); err != nil {
			return model.Instance{}, err
		}
	}
	var names []string
	byName := map[string]model.Instance{}
	for _, i := range insts {
		if i.Cluster.Name == cluster {
			names = append(names, i.Slug())
			byName[i.Slug()] = i
		}
	}
	sort.Strings(names)
	name, err := ui.Select("Which instance on "+cluster+"?", names)
	if err != nil {
		return model.Instance{}, err
	}
	return byName[name], nil
}
