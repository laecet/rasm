package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"

	"github.com/laecet/rasm/v2/internal/crd"
	"github.com/laecet/rasm/v2/internal/emit"
	"github.com/laecet/rasm/v2/internal/model"
	"github.com/laecet/rasm/v2/internal/render"
)

// declaredSource labels the objects a component declares under Resources.
const declaredSource = "Resources"

// writeRootApplications writes one root Application per cluster that asked
// for one.
func writeRootApplications(out string, ch *changes, insts []model.Instance) error {
	for _, cl := range clusters(insts) {
		if !cl.HasRootApplication() {
			continue
		}
		app, err := emit.RootApplication(cl)
		if err != nil {
			return fmt.Errorf("%s: root application: %w", cl.Name, err)
		}
		if err := ch.write(out, emit.RootApplicationPath(cl.Path, cl.Name), app); err != nil {
			return err
		}
	}
	return nil
}

// writeGroupApplications writes the parent Application of every group the
// rendered instances belong to. The wave comes from every member in the
// fleet, not only the rendered ones: a --instance render of one member
// must not move the group to that member's wave.
func writeGroupApplications(out string, ch *changes, all, rendered []model.Instance) error {
	type key struct{ cluster, group string }
	waves := map[key]int{}
	for _, i := range all {
		if i.Group == "" {
			continue
		}
		k := key{i.Cluster.Name, i.Group}
		if w, seen := waves[k]; !seen || i.SyncWave < w {
			waves[k] = i.SyncWave
		}
	}
	cls := map[string]model.Cluster{}
	var keys []key
	seen := map[key]bool{}
	for _, i := range rendered {
		k := key{i.Cluster.Name, i.Group}
		if i.Group == "" || seen[k] || !i.Cluster.WritesApplications() {
			continue
		}
		seen[k] = true
		keys = append(keys, k)
		cls[i.Cluster.Name] = i.Cluster
	}
	sort.Slice(keys, func(a, b int) bool {
		if keys[a].cluster != keys[b].cluster {
			return keys[a].cluster < keys[b].cluster
		}
		return keys[a].group < keys[b].group
	})
	for _, k := range keys {
		cl := cls[k.cluster]
		app, err := emit.GroupApplication(cl, k.group, waves[k])
		if err != nil {
			return fmt.Errorf("%s: group %s: %w", cl.Name, k.group, err)
		}
		if err := ch.write(out, emit.GroupApplicationPath(cl.Path, k.group), app); err != nil {
			return err
		}
	}
	return nil
}

// eachSource renders an instance's charts, then its kustomizations, in
// declared order, passing each output to fn with a label naming its source.
// fn returning true stops the walk.
func eachSource(r *render.Renderer, inst model.Instance, fn func(label, out string) (bool, error)) error {
	for n, c := range inst.Charts {
		out, err := r.Helm(c)
		if err != nil {
			return err
		}
		if stop, err := fn(fmt.Sprintf("chart %d: %s", n+1, describeChart(c)), out); stop || err != nil {
			return err
		}
	}
	for n, kz := range inst.Kustomizations {
		out, err := r.Kustomize(kz)
		if err != nil {
			return err
		}
		if stop, err := fn(fmt.Sprintf("kustomization %d", n+1), out); stop || err != nil {
			return err
		}
	}
	return nil
}

// scopesFor gives the scopes of the custom kinds docs may hold: by the CRDs
// among them, else by the lock.
func scopesFor(r *render.Renderer, docs []emit.Doc) (map[string]bool, error) {
	scopes := emit.CRDScopes(docs)
	if r.Scopes == nil {
		return scopes, nil
	}
	locked, err := r.Scopes()
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", crd.LockFile, err)
	}
	for k, v := range locked {
		if _, own := scopes[k]; !own {
			scopes[k] = v
		}
	}
	return scopes, nil
}

// renderDocs renders one instance to its canonical documents. Emission
// order is declared order: every chart, then every kustomization, then
// bare resources. Both loops walk slices built from CUE lists, so no map
// iteration can reach the output.
//
// What each source rendered is checked by c, unless c is nil.
func renderDocs(r *render.Renderer, c *outputChecker, inst model.Instance) ([]emit.Doc, error) {
	fail := func(err error) error {
		return &model.InstanceError{Cluster: inst.Cluster.Name, Instance: inst.Slug(), Err: err}
	}
	var rendered []string
	var problems findingsError
	check := func(source, out string) error {
		err := c.check(inst, source, out)
		var found findingsError
		if errors.As(err, &found) {
			problems = append(problems, found...)
			return nil
		}
		return err
	}
	if err := eachSource(r, inst, func(label, out string) (bool, error) {
		rendered = append(rendered, out)
		return false, check(label, out)
	}); err != nil {
		return nil, fail(err)
	}
	if len(inst.Resources) > 0 {
		declared, err := emit.Docs(model.Instance{Resources: inst.Resources}, nil)
		if err != nil {
			return nil, fail(err)
		}
		if err := check(declaredSource, string(emit.Single(declared))); err != nil {
			return nil, fail(err)
		}
	}
	if len(problems) > 0 {
		return nil, fail(problems)
	}
	docs, err := emit.Docs(inst, rendered)
	if err != nil {
		return nil, fail(err)
	}
	if docs, err = emit.WithCRDSyncOptions(docs, inst.CRDSyncOptions); err != nil {
		return nil, fail(err)
	}
	scopes, err := scopesFor(r, docs)
	if err != nil {
		return nil, fail(err)
	}
	docs, unknown, err := emit.WithNamespace(docs, inst.DestinationNamespace(), scopes)
	if err != nil {
		return nil, fail(err)
	}
	for _, k := range unknown {
		r.WarnOnce("scope\x00"+k, fmt.Sprintf("kind %s has no known scope, so objects of it without a namespace are "+
			"filed under _cluster_scoped; vendor its CRD or set metadata.namespace", k))
	}
	// One kustomize pass over everything the component produced: canonical
	// keys and order, whatever the source. See render.Normalize.
	norm, err := r.Normalize(string(emit.Single(docs)))
	if err != nil {
		return nil, fail(err)
	}
	if docs, err = emit.Parse(norm); err != nil {
		return nil, fail(err)
	}
	return docs, nil
}

// renderInstance renders one instance to its files under out.
func renderInstance(r *render.Renderer, c *outputChecker, ch *changes, out string, inst model.Instance) error {
	docs, err := renderDocs(r, c, inst)
	if err != nil {
		return err
	}
	dir := emit.ComponentDir(inst.OutputBase(), inst.Slug())
	var written []string
	files, err := emit.Split(docs)
	if err != nil {
		return fmt.Errorf("%s/%s: %w", inst.Cluster.Name, inst.Slug(), err)
	}
	for rel, body := range files {
		if err := ch.write(out, filepath.Join(dir, rel), body); err != nil {
			return err
		}
		written = append(written, rel)
	}
	kustomize := inst.ApplicationSource == "kustomize"
	if kustomize {
		k, err := emit.Kustomization(written)
		if err != nil {
			return fmt.Errorf("%s/%s: %w", inst.Cluster.Name, inst.Slug(), err)
		}
		if err := ch.write(out, emit.KustomizationPath(inst.OutputBase(), inst.Slug()), k); err != nil {
			return err
		}
	}
	if !inst.Cluster.WritesApplications() {
		return nil
	}
	// Argo CD refuses a source that is both a directory and a Kustomize app.
	app, err := emit.Application(inst, !kustomize)
	if err != nil {
		return fmt.Errorf("%s/%s: %w", inst.Cluster.Name, inst.Slug(), err)
	}
	return ch.write(out, emit.ApplicationPath(inst.OutputBase(), inst.Slug()), app)
}

// perCluster lists the instances of each cluster, in wave order, for the
// progress view.
func perCluster(insts []model.Instance) map[string][]string {
	per := map[string][]string{}
	for _, i := range insts {
		per[i.Cluster.Name] = append(per[i.Cluster.Name], i.Slug())
	}
	return per
}

// clusters lists the distinct clusters of the instances, by name.
func clusters(insts []model.Instance) []model.Cluster {
	seen := map[string]bool{}
	var out []model.Cluster
	for _, i := range insts {
		if !seen[i.Cluster.Name] {
			seen[i.Cluster.Name] = true
			out = append(out, i.Cluster)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

// clusterPaths lists the distinct deploy paths of the instances, sorted.
func clusterPaths(insts []model.Instance) []string {
	var out []string
	for _, c := range clusters(insts) {
		out = append(out, c.Path)
	}
	sort.Strings(out)
	return out
}

func countClusters(insts []model.Instance) int {
	return len(clusters(insts))
}
