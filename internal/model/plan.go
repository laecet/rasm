package model

import (
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strconv"

	"cuelang.org/go/cue"

	"github.com/laecet/rasm/internal/cache"
	"github.com/laecet/rasm/internal/safepath"
)

// waveEntry is one #WaveComponent as a cluster's waves declare it.
type waveEntry struct {
	Name, Instance, Group, Namespace, Path string
	HasNamespace                           bool
	Params                                 cue.Value
	Wave                                   int
}

// slug is the entry's path under components/ and applications/:
// group/instance when grouped, the instance alone otherwise.
func (e waveEntry) slug() string {
	if e.Group == "" {
		return e.Instance
	}
	return e.Group + "/" + e.Instance
}

type clusterPlan struct {
	key     string // the cluster's label under clusters, which may differ from its name
	cl      Cluster
	cv      cue.Value
	entries []waveEntry
}

func (ev *evaluator) waveEntries(cv cue.Value, key, cluster string) ([]waveEntry, error) {
	ev.mu.Lock()
	if es, ok := ev.entries[key]; ok {
		ev.mu.Unlock()
		return es, nil
	}
	ev.mu.Unlock()
	var out []waveEntry
	wi, err := cv.LookupPath(cue.ParsePath("waves")).List()
	if err != nil {
		return nil, fmt.Errorf("cluster %s: waves: %w", cluster, err)
	}
	for wave := 0; wi.Next(); wave++ {
		ci, err := wi.Value().LookupPath(cue.ParsePath("components")).List()
		if err != nil {
			return nil, fmt.Errorf("cluster %s: waves[%d]: %w (a wave is `{components: [{name: ...}]}`)", cluster, wave, err)
		}
		for n := 0; ci.Next(); n++ {
			e := ci.Value()
			var we waveEntry
			we.Wave = wave
			if we.Name, err = e.LookupPath(cue.ParsePath("name")).String(); err != nil {
				return nil, fmt.Errorf("cluster %s: waves[%d].components[%d].name: %w", cluster, wave, n, err)
			}
			if we.Instance, err = e.LookupPath(cue.ParsePath("instance")).String(); err != nil {
				return nil, fmt.Errorf("cluster %s: waves[%d].components[%d].instance: %w", cluster, wave, n, err)
			}
			if !safepath.IsName(we.Instance) {
				return nil, fmt.Errorf("cluster %s: waves[%d].components[%d].instance: %q is not a directory name", cluster, wave, n, we.Instance)
			}
			if we.Path, err = e.LookupPath(cue.ParsePath("path")).String(); err != nil {
				return nil, fmt.Errorf("cluster %s: waves[%d].components[%d].path: %w", cluster, wave, n, err)
			}
			if g := e.LookupPath(cue.ParsePath("group")); g.Exists() {
				if we.Group, err = g.String(); err != nil {
					return nil, fmt.Errorf("cluster %s: waves[%d].components[%d].group: %w", cluster, wave, n, err)
				}
				if !safepath.IsName(we.Group) {
					return nil, fmt.Errorf("cluster %s: waves[%d].components[%d].group: %q is not a directory name", cluster, wave, n, we.Group)
				}
			}
			if ns := e.LookupPath(cue.ParsePath("namespace")); ns.Exists() {
				if we.Namespace, err = ns.String(); err != nil {
					return nil, fmt.Errorf("cluster %s: waves[%d].components[%d].namespace: %w", cluster, wave, n, err)
				}
				we.HasNamespace = true
			}
			we.Params = e.LookupPath(cue.ParsePath("parameters"))
			out = append(out, we)
		}
	}
	ev.mu.Lock()
	ev.entries[key] = out
	ev.mu.Unlock()
	return out, nil
}

// task is one instance to evaluate: a cluster plan and an index into its
// wave entries, which every evaluator can re-derive in its own context.
type task struct {
	plan, entry int
	key         string // evaluation-cache key, "" when caching is off
}

// plan reads every cluster, validates it and its wave entries, and lists the
// component directories the waves need, sorted.
func (f *Fleet) plan() ([]clusterPlan, []string, error) {
	it, err := f.ev.clusters.Fields()
	if err != nil {
		return nil, nil, err
	}
	var plans []clusterPlan
	seenPath := map[string]string{}
	seenName := map[string]string{}
	need := map[string]bool{}
	for it.Next() {
		cv := it.Value()
		key := it.Selector().Unquoted()
		cl, err := f.ev.cluster(cv)
		if err != nil {
			return nil, nil, fmt.Errorf("cluster %s: %w", it.Selector(), err)
		}
		if prev, dup := seenName[cl.Name]; dup {
			return nil, nil, fmt.Errorf("clusters %q and %q are both named %q; each cluster needs a distinct `name`", prev, key, cl.Name)
		}
		seenName[cl.Name] = key
		// The name is a file name too: deploy/<path>/<name>.gen.yaml.
		if !safepath.IsName(cl.Name) {
			return nil, nil, fmt.Errorf("cluster %s: `name` %q is not a file name", it.Selector(), cl.Name)
		}
		clean, err := validatePath(cl.Name, cl.Path)
		if err != nil {
			return nil, nil, err
		}
		if err := validateRepoURL(cl.Name, cl.RepoURL); err != nil {
			return nil, nil, err
		}
		if err := validateKubernetesVersion(cl.Name, cl.KubernetesVersion); err != nil {
			return nil, nil, err
		}
		if cl.ManifestLayout == "" {
			cl.ManifestLayout = "split"
		}
		if cl.ManifestLayout != "split" && cl.ManifestLayout != "single" {
			return nil, nil, fmt.Errorf("cluster %q: `manifestLayout` %q must be \"split\" or \"single\"", cl.Name, cl.ManifestLayout)
		}
		if prev, dup := seenPath[clean]; dup {
			return nil, nil, fmt.Errorf("clusters %q and %q both resolve to deploy/%s; each cluster needs a distinct `path`", prev, cl.Name, clean)
		}
		seenPath[clean] = cl.Name
		cl.Path = clean
		entries, err := f.ev.waveEntries(cv, key, cl.Name)
		if err != nil {
			return nil, nil, err
		}
		for _, e := range entries {
			if !f.ev.inline(e.Name) {
				need[e.Path] = true
			}
		}
		plans = append(plans, clusterPlan{key: key, cl: cl, cv: cv, entries: entries})
	}

	var dirs []string
	for d := range need {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for _, d := range dirs {
		if _, err := packageName(filepath.Join(f.ModuleRoot, d)); err != nil {
			return nil, nil, fmt.Errorf("component %q: %w; a wave names it, so either create that package or declare `components: %q` in the entry package", d, err, path.Base(d))
		}
	}

	return plans, dirs, nil
}

// tasks turns the plans into one task per instance, each with its
// evaluation-cache key, and catches an instance deployed twice before
// anything evaluates.
func (f *Fleet) tasks(o Options, plans []clusterPlan, dirs []string) ([]task, error) {
	var err error
	var hashes map[string]string
	// Partial instances are never cached, so their sources are not hashed.
	if o.Cache != nil && !o.Cache.Disabled() && !o.WithoutResources {
		if hashes, err = sourceHashes(f.ModuleRoot, f.ev.entryRel, append([]string{f.ev.entryRel}, dirs...)); err != nil {
			return nil, err
		}
	}
	var tasks []task
	for pi, pl := range plans {
		ch := ""
		if hashes != nil {
			if ch, err = clusterHash(pl.cv); err != nil {
				return nil, fmt.Errorf("cluster %q: %w", pl.cl.Name, err)
			}
		}
		var keptGroups map[string]bool
		if o.Only != nil {
			keptGroups = map[string]bool{}
			for _, e := range pl.entries {
				if e.Group != "" && o.Only(pl.cl, e.Instance, e.slug()) {
					keptGroups[e.Group] = true
				}
			}
		}
		seen := map[string]string{}
		groups := map[string]bool{}
		for ei, e := range pl.entries {
			if prev, dup := seen[e.slug()]; dup {
				where := ""
				if e.Group != "" {
					where = fmt.Sprintf(" in group %q", e.Group)
				}
				return nil, fmt.Errorf("cluster %q: instance %q is deployed twice%s (components %q and %q); give one a distinct `instance`", pl.cl.Name, e.Instance, where, prev, e.Name)
			}
			seen[e.slug()] = e.Name
			if e.Group != "" {
				groups[e.Group] = true
			}
			key := ""
			if hashes != nil {
				owner := hashes[e.Path]
				if f.ev.inline(e.Name) {
					owner = hashes[f.ev.entryRel]
				}
				key = cache.Key("eval", []byte(hashes[f.ev.entryRel]), []byte(owner), []byte(pl.key), []byte(pl.cl.Name), []byte(ch),
					[]byte(e.slug()), []byte(strconv.Itoa(e.Wave)), []byte(fmt.Sprintf("%t\x00%s", e.HasNamespace, e.Namespace)))
			}
			if o.Only != nil && !o.Only(pl.cl, e.Instance, e.slug()) && !keptGroups[e.Group] {
				continue
			}
			tasks = append(tasks, task{plan: pi, entry: ei, key: key})
		}
		// A group and an ungrouped instance of one name would share
		// applications/<name>.application.gen.yaml and components/<name>/.
		for _, e := range pl.entries {
			if e.Group == "" && groups[e.Instance] {
				return nil, fmt.Errorf("cluster %q: instance %q (component %q) and group %q share a name; rename one", pl.cl.Name, e.Instance, e.Name, e.Instance)
			}
		}
	}

	return tasks, nil
}

// checkApplicationNames fails when two of a cluster's Applications -- an
// instance's, by its instance or its application.metadata.name override, or
// a group's -- would carry one name: Argo CD holds them in one namespace,
// and the later apply would silently take over the earlier.
func checkApplicationNames(insts []Instance) error {
	type owner struct{ cluster, what string }
	seen := map[owner]string{}
	claim := func(cluster, name, by string) error {
		k := owner{cluster, name}
		if prev, dup := seen[k]; dup {
			return fmt.Errorf("cluster %q: Application %q is produced twice (%s and %s); set application.metadata.name on one", cluster, name, prev, by)
		}
		seen[k] = by
		return nil
	}
	groups := map[owner]bool{}
	roots := map[string]bool{}
	for _, i := range insts {
		if i.Cluster.HasRootApplication() && !roots[i.Cluster.Name] {
			roots[i.Cluster.Name] = true
			if err := claim(i.Cluster.Name, i.Cluster.RootApplicationName(), "the cluster's root Application"); err != nil {
				return err
			}
		}
		if i.Group != "" && !groups[owner{i.Cluster.Name, i.Group}] {
			groups[owner{i.Cluster.Name, i.Group}] = true
			if err := claim(i.Cluster.Name, i.Group, "group "+strconv.Quote(i.Group)); err != nil {
				return err
			}
		}
	}
	for _, i := range insts {
		if err := claim(i.Cluster.Name, i.ApplicationName(), "instance "+strconv.Quote(i.Slug())); err != nil {
			return err
		}
	}
	return nil
}
