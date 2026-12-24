package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/laecet/rasm/v2/internal/emit"
	"github.com/laecet/rasm/v2/internal/model"
	"github.com/laecet/rasm/v2/internal/render"
	"github.com/laecet/rasm/v2/internal/ui"
)

// refKind is what a path under deploy/ is.
type refKind string

const (
	refRootApplication  refKind = "root-application"
	refGroupApplication refKind = "group-application"
	refApplication      refKind = "application"
	refDirectory        refKind = "directory"
	refKustomization    refKind = "kustomization"
	refResource         refKind = "resource"
)

// what describes each kind of file an instance owns, bar a resource.
var what = map[refKind]string{
	refApplication:   "the instance's Argo CD Application, generated from the cluster and `application` on the component",
	refDirectory:     "the instance's manifests, one file per resource",
	refKustomization: "lists the instance's manifests so Argo CD reads them as a Kustomize app (applicationSource: kustomize)",
}

// deployRef is what a path under deploy/ refers to.
type deployRef struct {
	cluster  model.Cluster
	instance string          // the instance slug; "" for the cluster's root Application, the group for a group's
	inst     *model.Instance // nil for a root or group Application
	kind     refKind
	resource string // for a resource: its path within the component directory
}

// locate resolves a path under deploy/ against the fleet, by the paths emit
// writes for each instance. rel is relative to the output root and
// slash-separated.
func locate(rel string, insts []model.Instance) (deployRef, error) {
	rel = strings.TrimPrefix(filepath.ToSlash(filepath.Clean(rel)), "./")
	if !strings.HasPrefix(rel, "deploy/") {
		return deployRef{}, fmt.Errorf("%s is not under deploy/", rel)
	}
	// Longest cluster path that prefixes it: cluster paths can nest.
	var best model.Cluster
	for _, cl := range clusters(insts) {
		if strings.HasPrefix(rel, "deploy/"+cl.Path+"/") && len(cl.Path) > len(best.Path) {
			best = cl
		}
	}
	if best.Name == "" {
		return deployRef{}, fmt.Errorf("%s is under no cluster's deploy path", rel)
	}
	ref := deployRef{cluster: best}
	is := func(p string) bool { return filepath.ToSlash(p) == rel }
	if is(emit.RootApplicationPath(best.Path, best.Name)) {
		ref.kind = refRootApplication
		return ref, nil
	}
	for i := range insts {
		inst := &insts[i]
		if inst.Cluster.Name != best.Name {
			continue
		}
		if inst.Group != "" && is(emit.GroupApplicationPath(best.Path, inst.Group)) {
			ref.instance, ref.kind = inst.Group, refGroupApplication
			return ref, nil
		}
		base, slug := inst.OutputBase(), inst.Slug()
		dir := filepath.ToSlash(emit.ComponentDir(base, slug))
		switch {
		case best.WritesApplications() && is(emit.ApplicationPath(base, slug)):
			ref.kind = refApplication
		case rel == dir:
			ref.kind = refDirectory
		case is(emit.KustomizationPath(base, slug)):
			ref.kind = refKustomization
		case strings.HasPrefix(rel, dir+"/"):
			ref.kind, ref.resource = refResource, strings.TrimPrefix(rel, dir+"/")
		default:
			continue
		}
		ref.instance, ref.inst = slug, inst
		return ref, nil
	}
	return deployRef{}, fmt.Errorf("%s: no instance of %s writes this path (a stale file? `rasm render` would remove it; rasm writes components/<instance>/… and applications/<instance>.application.gen.yaml)", rel, best.Name)
}

func explainCmd() *cobra.Command {
	var (
		o   fleetOptions
		out string
	)
	c := &cobra.Command{
		Use:   "explain <path under deploy/>",
		Short: "Say which cluster, instance and source a deploy file comes from",
		Long: `explain resolves a path under deploy/ to the cluster and instance that own
it, the CUE package that declares the component, its wave and namespace, and
for a resource file, which chart, kustomization or CUE Resources entry
produced it. Without a path, on a terminal, it asks which instance and
file.`,
		Example: `  rasm explain deploy/aws/eu-central-1/dev/aws-eu-central-1-dev/components/argocd/argocd/Deployment.apps.yaml
  rasm explain deploy/aws/eu-central-1/dev/aws-eu-central-1-dev/applications/argocd.application.gen.yaml
  rasm explain --cluster aws-eu-central-1-dev`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rel := ""
			if len(args) == 1 {
				var err error
				if rel, err = relToOut(args[0], out); err != nil {
					return err
				}
			} else if !ui.CanPrompt() {
				return fmt.Errorf("explain needs a path under deploy/ (on a terminal it offers a choice)")
			}
			rows, err := explain(&o, out, rel)
			if err != nil {
				return err
			}
			ui.Summary(os.Stdout, rows)
			return nil
		},
	}
	o.addFlags(c)
	o.addChartsFlag(c)
	c.Flags().StringVar(&out, "out", ".", "output root the path is under (deploy/ lives beneath it)")
	return c
}

// explain loads the fleet and describes the file at rel, asking which file
// when rel is empty. The live view is over before it returns or asks.
func explain(o *fleetOptions, out, rel string) ([]ui.Row, error) {
	rep := o.reporter()
	defer func() { rep.Finish("") }()
	f, selected, err := o.load(rep)
	if err != nil {
		return nil, err
	}
	if rel == "" {
		rep.Finish("")
		if rel, err = pickDeployPath(selected, out); err != nil {
			return nil, err
		}
		rep = o.reporter()
	}
	// A file belongs where it belongs, whatever the selection.
	ref, err := locate(rel, f.Instances)
	if err != nil {
		return nil, err
	}
	rows := []ui.Row{{Key: "file", Value: rel}}
	if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(rel))); err != nil {
		rows = append(rows, ui.Row{Key: "note", Value: "not present in deploy/ right now (explaining what would own it)"})
	}
	rows = append(rows, ui.Row{Key: "cluster", Value: ref.cluster.Name, Notes: []string{"deploy/" + ref.cluster.Path, describeFields(ref.cluster.Fields)}})
	switch ref.kind {
	case refRootApplication:
		return append(rows, ui.Row{Key: "what", Value: "the cluster's root Application (app of apps), from `application` on the cluster"}), nil
	case refGroupApplication:
		return append(rows,
			ui.Row{Key: "group", Value: ref.instance},
			ui.Row{Key: "what", Value: "the group's parent Application (app of apps over applications/" + ref.instance + "/), from `group` on its wave entries"}), nil
	}
	rows = append(rows, instanceRows(f.ModuleRoot, *ref.inst)...)
	if ref.kind != refResource {
		return append(rows, ui.Row{Key: "what", Value: what[ref.kind]}), nil
	}
	rows = append(rows, ui.Row{Key: "resource", Value: ref.resource})
	rep.Stage("rendering", perCluster([]model.Instance{*ref.inst}))
	r, _ := o.newRenderer(f.ModuleRoot, rep)
	src, err := sourceOf(r, *ref.inst, ref.resource)
	if err != nil {
		return nil, err
	}
	return append(rows, ui.Row{Key: "source", Value: src}), nil
}

// instanceRows describes an instance: where it is declared and what it
// renders from.
func instanceRows(moduleRoot string, inst model.Instance) []ui.Row {
	files, _ := filepath.Glob(filepath.Join(moduleRoot, filepath.FromSlash(inst.Path), "*.cue"))
	sort.Strings(files)
	var notes []string
	for _, p := range files {
		if r, err := filepath.Rel(moduleRoot, p); err == nil {
			notes = append(notes, filepath.ToSlash(r))
		}
	}
	rows := []ui.Row{{Key: "instance", Value: inst.Instance}}
	if inst.Group != "" {
		rows = append(rows, ui.Row{Key: "group", Value: inst.Group})
	}
	rows = append(rows,
		ui.Row{Key: "component", Value: inst.Component},
		ui.Row{Key: "wave", Value: fmt.Sprint(inst.SyncWave)},
		ui.Row{Key: "namespace", Value: inst.Namespace},
		ui.Row{Key: "package", Value: inst.Path, Notes: notes},
	)
	for n, c := range inst.Charts {
		rows = append(rows, ui.Row{Key: fmt.Sprintf("chart %d", n+1), Value: describeChart(c)})
	}
	if n := len(inst.Kustomizations); n > 0 {
		rows = append(rows, ui.Row{Key: "kustomize", Value: fmt.Sprintf("%d kustomization(s)", n)})
	}
	if n := len(inst.Resources); n > 0 {
		rows = append(rows, ui.Row{Key: "resources", Value: fmt.Sprintf("%d declared under Resources in CUE", n)})
	}
	if n := len(inst.Unchecked); n > 0 {
		rows = append(rows, ui.Row{Key: "unchecked", Value: fmt.Sprintf("%d declared under uncheckedResources in CUE", n)})
	}
	return rows
}

// pickDeployPath asks which instance, then which of its files on disk, and
// returns the path relative to out.
func pickDeployPath(insts []model.Instance, out string) (string, error) {
	inst, err := pickInstance(insts)
	if err != nil {
		return "", err
	}
	dir := filepath.ToSlash(emit.ComponentDir(inst.OutputBase(), inst.Slug()))
	files := []string{dir, filepath.ToSlash(emit.ApplicationPath(inst.OutputBase(), inst.Slug()))}
	filepath.WalkDir(filepath.Join(out, filepath.FromSlash(dir)), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if r, err := filepath.Rel(out, p); err == nil {
				files = append(files, filepath.ToSlash(r))
			}
		}
		return nil
	})
	return ui.Select("Which file?", files)
}

// relToOut makes p relative to the output root, slash-separated.
func relToOut(p, out string) (string, error) {
	absOut, err := filepath.Abs(out)
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absOut, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("%s is not under %s (pass --out)", p, absOut)
	}
	return filepath.ToSlash(rel), nil
}

func describeChart(c model.Chart) string {
	s := fmt.Sprintf("%s as release %s in %s", c.Source(), c.Release, c.Namespace)
	if c.Kustomize != nil {
		s += ", with a kustomization over it"
	}
	return s
}

// sourceOf renders each of the instance's sources on its own and reports
// which produced the resource at resPath within the component directory.
func sourceOf(r *render.Renderer, inst model.Instance, resPath string) (string, error) {
	// A custom kind's scope may come from another source's CRD: read them all.
	all, err := renderDocs(r, nil, inst)
	if err != nil {
		return "", err
	}
	scopes, err := scopesFor(r, all)
	if err != nil {
		return "", err
	}
	match := func(stream string) (bool, error) {
		docs, err := emit.Parse(stream)
		if err != nil {
			return false, err
		}
		if docs, _, err = emit.WithNamespace(docs, inst.DestinationNamespace(), scopes); err != nil {
			return false, err
		}
		for _, d := range docs {
			if d.IsResource() && filepath.ToSlash(emit.ResourcePath(d)) == resPath {
				return true, nil
			}
		}
		return false, nil
	}
	var found string
	err = eachSource(r, inst, func(label, out string) (bool, error) {
		ok, err := match(out)
		if ok {
			found = label
		}
		return ok, err
	})
	if err != nil || found != "" {
		return found, err
	}
	for _, declared := range []struct {
		field string
		inst  model.Instance
	}{
		{"Resources", model.Instance{Resources: inst.Resources}},
		{"uncheckedResources", model.Instance{Unchecked: inst.Unchecked}},
	} {
		docs, err := emit.Docs(declared.inst, nil)
		if err != nil {
			return "", err
		}
		if ok, _ := match(string(emit.Single(docs))); ok {
			return "declared under " + declared.field + " in CUE", nil
		}
	}
	return "no source produces this file now (stale? `rasm render` would remove it)", nil
}
