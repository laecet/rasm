package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/laecet/rasm/v2/internal/crd"
	"github.com/laecet/rasm/v2/internal/emit"
	"github.com/laecet/rasm/v2/internal/model"
	"github.com/laecet/rasm/v2/internal/render"
	"github.com/laecet/rasm/v2/internal/ui"
)

func vendorCRDsCmd() *cobra.Command {
	var (
		o     fleetOptions
		check bool
		files []string
		kinds []string
	)
	c := &cobra.Command{
		Use:   "crds",
		Short: "Vendor the schemas of every CRD the fleet's components ship or list",
		Long: `Renders every chart and kustomization the selected components use, takes
the CustomResourceDefinitions they ship, adds the manifests each component
lists under ` + "`crds`" + `, and generates the CUE schemas for all of them under
cue.mod/gen, recording each source in cue.mod/gen/crds.lock.json. A chart
bump then re-vendors its CRDs with one command, at the version actually
deployed, and drops the packages of CRDs the chart no longer ships.

Every vendored kind is registered under #Resources by rasm itself at render
time, so a kind is declarable the moment its schema is vendored.

--check writes nothing and exits 1 if any schema, or the lock, would change:
the CI assertion that cue.mod/gen matches the charts.

For a CRD that no component ships, -f vendors one manifest and leaves the
fleet alone. A manifest holding many CRDs (a controller's install.yaml) can
be narrowed with --kind.`,
		Example: `  rasm vendor crds
  rasm vendor crds --check              # CI: are the schemas current?
  rasm vendor crds --cluster aws-eu-dev --instance cilium
  rasm vendor crds -f https://github.com/fluxcd/flux2/releases/download/v2.7.0/install.yaml --kind Kustomization,HelmRelease`,
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case len(files) == 0 && len(kinds) > 0:
				return fmt.Errorf("--kind narrows the manifest given with -f")
			case len(files) > 0 && (check || o.filtered()):
				return fmt.Errorf("-f vendors one manifest whatever the fleet: it takes no --check, --cluster, --instance or --select")
			case len(files) > 0:
				return vendorManifests(cmd, o.src, files, kinds)
			}
			return runVendorCRDs(cmd, &o, check)
		},
	}
	o.addFlags(c)
	o.addChartsFlag(c)
	c.Flags().BoolVar(&check, "check", false, "write nothing; exit 1 if any schema or the lock would change")
	c.Flags().StringArrayVarP(&files, "file", "f", nil, "vendor this CRD YAML file or URL instead of the fleet's (repeatable)")
	c.Flags().StringSliceVar(&kinds, "kind", nil, "with -f, only these kinds, as Kind or Kind.group (default: every CRD in the manifest)")
	return c
}

func runVendorCRDs(cmd *cobra.Command, o *fleetOptions, check bool) error {
	o.brief = true
	// The fleet's Resources need the schemas this command vendors; load
	// without them.
	o.withoutResources = true
	rep := o.reporter()
	defer rep.Finish("")
	f, insts, err := o.load(rep)
	if err != nil {
		return err
	}
	r, _ := o.newRenderer(f.ModuleRoot, rep)
	// Sources come from the whole fleet whatever the selection, which only
	// decides which of them this run processes (docs/design.md, "Sources").
	srcs := crdSources(f.Instances)
	fleet := map[string]fleetSource{}
	for n, s := range srcs {
		fleet[s.label] = fleetSource{index: n, chart: s.chart, version: s.version}
	}
	if o.filtered() {
		selected := map[string]bool{}
		for _, s := range crdSources(insts) {
			selected[s.label] = true
		}
		srcs = slices.DeleteFunc(srcs, func(s *crdSource) bool { return !selected[s.label] })
	}
	// One group: the bar is the view, and every source prints its own line
	// as it completes.
	rows := make([]string, 0, len(srcs))
	for _, s := range srcs {
		rows = append(rows, shortSource(s.label))
	}
	rep.StageOf("vendoring", map[string][]string{"sources": rows}, "sources", "")
	v, err := generateAll(cmd.Context(), rep, r, f.ModuleRoot, srcs, skipLists(f.Instances), fleet)
	if err != nil {
		return err
	}
	rep.Finish("")

	out := ui.Output(cmd.OutOrStdout())
	changed, lockUpdated, err := v.apply(out, f.ModuleRoot, check, !o.filtered())
	if err != nil {
		return err
	}
	st := ui.NewStyles()
	switch {
	case check && len(changed) == 0 && lockUpdated:
		fmt.Fprintln(out, st.Warn.Render(fmt.Sprintf("the schemas are current, but %s is not: run `rasm vendor crds` and commit it", crd.LockFile)))
	case len(changed) == 0 && lockUpdated:
		fmt.Fprintln(out, st.Dim.Render(fmt.Sprintf("the schemas are current: %d sources; commit %s", len(v.order), crd.LockFile)))
	case len(changed) == 0:
		fmt.Fprintln(out, st.Dim.Render(fmt.Sprintf("cue.mod/gen is current: %d sources, nothing to vendor", len(v.order))))
	}
	// The lock's own records count: a later run over part of the fleet
	// decides from them what it may remove.
	if check && (len(changed) > 0 || lockUpdated) {
		var why []string
		if len(changed) > 0 {
			why = append(why, fmt.Sprintf("%d schema files would change", len(changed)))
		}
		if lockUpdated {
			why = append(why, crd.LockFile+" would be updated")
		}
		return checkFailed("cue.mod/gen is out of date: " + strings.Join(why, ", "))
	}
	return nil
}

// crdSource is one place CRDs come from: a chart, a kustomization, or a
// manifest a component lists under crds.
type crdSource struct {
	label string
	// chart and version identify a chart source whatever its version (see
	// chartIdentity); both are empty for the other sources.
	chart, version string
	// charts holds the chart as each cluster configures it, one entry per
	// distinct values: the values decide whether the chart ships its CRDs.
	charts []model.Chart
	// from names, for each of charts, the first instance configured so;
	// kzFrom does for each of kzs.
	from, kzFrom []string
	// kzs holds each distinct kustomization under the label; their CRDs are
	// merged like a chart's configurations'.
	kzs []json.RawMessage
	url string
	// skip holds the CRD names left out of this source: those every
	// component using it lists under vendorSkipCRDs.
	skip map[string]bool
}

// crdSources lists every distinct source once, by label, with each distinct
// configuration of a chart and each distinct kustomization under it.
func crdSources(insts []model.Instance) []*crdSource {
	var srcs []*crdSource
	seen := map[string]*crdSource{}
	add := func(s *crdSource, skip []string) *crdSource {
		set := map[string]bool{}
		for _, n := range skip {
			set[n] = true
		}
		prev, ok := seen[s.label]
		if !ok {
			s.skip = set
			seen[s.label] = s
			srcs = append(srcs, s)
			return s
		}
		for n := range prev.skip {
			if !set[n] {
				delete(prev.skip, n)
			}
		}
		return prev
	}
	for _, inst := range insts {
		for _, ch := range inst.Charts {
			id, version := chartIdentity(ch)
			s := add(&crdSource{label: crd.Source{Kind: crd.ChartSource, Ref: ch.Source()}.Label(), chart: id, version: version}, inst.VendorSkipCRDs)
			if !slices.ContainsFunc(s.charts, func(have model.Chart) bool { return sameRender(have, ch) }) {
				s.charts = append(s.charts, ch)
				s.from = append(s.from, inst.Cluster.Name+"/"+inst.Slug())
			}
		}
		for n, kz := range inst.Kustomizations {
			ref := kustomizationSource(inst.Component, n, kz)
			s := add(&crdSource{label: crd.Source{Kind: crd.KustomizationSource, Ref: ref}.Label()}, inst.VendorSkipCRDs)
			if !slices.ContainsFunc(s.kzs, func(have json.RawMessage) bool { return bytes.Equal(have, kz) }) {
				s.kzs = append(s.kzs, kz)
				s.kzFrom = append(s.kzFrom, inst.Cluster.Name+"/"+inst.Slug())
			}
		}
		for _, u := range inst.CRDs {
			add(&crdSource{label: u, url: u}, nil)
		}
	}
	return srcs
}

// skipList is one instance's vendorSkipCRDs with the sources it applies to:
// the instance's charts and kustomizations, by label.
type skipList struct {
	component string
	names     []string
	sources   []string
}

// skipLists returns the vendorSkipCRDs of every instance that has one.
func skipLists(insts []model.Instance) []skipList {
	var out []skipList
	for _, inst := range insts {
		if len(inst.VendorSkipCRDs) == 0 {
			continue
		}
		l := skipList{component: inst.Component, names: inst.VendorSkipCRDs}
		for _, ch := range inst.Charts {
			l.sources = append(l.sources, crd.Source{Kind: crd.ChartSource, Ref: ch.Source()}.Label())
		}
		for n, kz := range inst.Kustomizations {
			l.sources = append(l.sources, crd.Source{Kind: crd.KustomizationSource, Ref: kustomizationSource(inst.Component, n, kz)}.Label())
		}
		out = append(out, l)
	}
	return out
}

// unmatchedSkips lists, sorted, the vendorSkipCRDs names no source of their
// component ships; a name with a source outside the run is left alone.
func unmatchedSkips(lists []skipList, shipped map[string]map[string]bool, ran map[string]bool) []string {
	type entry struct{ component, name string }
	sources := map[entry][]string{}
	for _, l := range lists {
		for _, name := range l.names {
			e := entry{l.component, name}
			sources[e] = append(sources[e], l.sources...)
		}
	}
	var out []string
	for e, labels := range sources {
		if len(labels) == 0 || slices.ContainsFunc(labels, func(label string) bool { return !ran[label] }) {
			continue
		}
		if !slices.ContainsFunc(labels, func(label string) bool { return shipped[label][e.name] }) {
			out = append(out, e.name)
		}
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// sameRender reports whether two configurations of one chart render the
// same: everything Helm is given besides the chart itself.
func sameRender(a, b model.Chart) bool {
	return bytes.Equal(a.Values, b.Values) && bytes.Equal(a.Kustomize, b.Kustomize) &&
		a.KubeVersion == b.KubeVersion && slices.Equal(a.APIVersions, b.APIVersions) &&
		a.Release == b.Release && a.Namespace == b.Namespace
}

// manifest returns the CRDs a source ships, and those left out as malformed.
func (s *crdSource) manifest(ctx context.Context, r *render.Renderer, moduleRoot string) ([]byte, []string, error) {
	switch {
	case len(s.charts) > 0:
		return s.chartCRDs(r)
	case len(s.kzs) > 0:
		return mergedCRDs(len(s.kzs), func(n int) (string, error) { return r.Kustomize(s.kzs[n]) }, s.kzFrom)
	}
	m, err := crd.ReadManifest(ctx, moduleRoot, s.url)
	return m, nil, err
}

// chartCRDs returns the CRDs the chart ships under any configuration, merged
// by name; a chart that holds no CRD at all is rendered once.
func (s *crdSource) chartCRDs(r *render.Renderer) (manifest []byte, skipped []string, err error) {
	configs := s.charts
	if len(configs) > 1 {
		may, err := s.mayShipCRDs(r)
		if err != nil {
			return nil, nil, err
		}
		if !may {
			configs = configs[:1]
		}
	}
	return mergedCRDs(len(configs), func(n int) (string, error) { return r.Helm(configs[n]) }, s.from)
}

// mergedCRDs renders n configurations and merges the CRDs they ship by name;
// from names an instance per configuration, for a failed render's error.
func mergedCRDs(n int, render func(int) (string, error), from []string) (manifest []byte, skipped []string, err error) {
	var manifests [][]byte
	for i := range n {
		out, err := render(i)
		if err != nil {
			if i < len(from) {
				return nil, nil, fmt.Errorf("as configured on %s: %w", from[i], err)
			}
			return nil, nil, err
		}
		m, sk, err := crd.Extract([]byte(out))
		if err != nil {
			return nil, nil, err
		}
		manifests = append(manifests, m)
		for _, x := range sk {
			if !slices.Contains(skipped, x) {
				skipped = append(skipped, x)
			}
		}
	}
	manifest, err = crd.Merge(manifests...)
	return manifest, skipped, err
}

// mayShipCRDs reports whether any configuration could render a CRD: the chart
// or a dependency holds one, or a cluster's values name the kind.
func (s *crdSource) mayShipCRDs(r *render.Renderer) (bool, error) {
	for _, ch := range s.charts {
		if bytes.Contains(ch.Values, []byte(render.CRDKind)) {
			return true, nil
		}
	}
	return r.HoldsCRDs(s.charts[0])
}

// vendoredCRDs is what one vendor crds run generated, by source.
type vendoredCRDs struct {
	sources   map[string]*crd.Generated
	order     []string
	ran       map[string]bool // every source label this run processed
	generated map[string]bool // every import path a source produced
	// shippers is, per import path, every source of this run that ships it.
	shippers map[string][]string
	fleet    map[string]bool // every source of the fleet, by label
}

// generateAll generates the schemas of every source, printing each source's
// kinds as it completes.
func generateAll(ctx context.Context, rep *ui.Reporter, r *render.Renderer, moduleRoot string, srcs []*crdSource, skips []skipList, fleet map[string]fleetSource) (*vendoredCRDs, error) {
	lock, err := crd.ReadLock(moduleRoot)
	if err != nil {
		return nil, err
	}
	styles := rep.Styles()
	v := &vendoredCRDs{sources: map[string]*crd.Generated{}, ran: map[string]bool{}, generated: map[string]bool{}}
	shipped := map[string]map[string]bool{} // source label -> the CRD names it ships
	gens := map[string]*crd.Generated{}
	var order []string
	for _, s := range srcs {
		v.ran[s.label] = true
		rep.Working("sources", shortSource(s.label))
		manifest, skipped, err := s.manifest(ctx, r, moduleRoot)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.label, err)
		}
		names, err := crd.Names(manifest)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.label, err)
		}
		shipped[s.label] = map[string]bool{}
		for _, n := range names {
			shipped[s.label][n] = true
		}
		manifest, dropped, err := crd.Without(manifest, s.skip)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.label, err)
		}
		if len(dropped) > 0 {
			rep.Info(fmt.Sprintf("  %s %s", styles.Key.Render(shortSource(s.label)), styles.Dim.Render("skips "+strings.Join(dropped, ", ")+" (vendorSkipCRDs)")))
		}
		if manifest == nil && len(skipped) > 0 {
			return nil, fmt.Errorf("%s: no usable CustomResourceDefinition: %s", s.label, strings.Join(skipped, "; "))
		}
		for _, sk := range skipped {
			rep.Warn(fmt.Sprintf("%s: skipped %s", shortSource(s.label), sk))
		}
		if manifest == nil {
			rep.Done("sources", shortSource(s.label))
			continue
		}
		gen, err := crd.GenerateIn(moduleRoot, lock, manifest, s.label, nil)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.label, err)
		}
		for _, sk := range gen.Skipped {
			rep.Warn(fmt.Sprintf("%s: skipped %s", shortSource(s.label), sk))
		}
		gens[s.label] = gen
		order = append(order, s.label)
		rep.Done("sources", shortSource(s.label))
	}
	handVendored := func(path string) bool {
		_, err := os.Stat(filepath.Join(moduleRoot, "cue.mod", "gen", filepath.FromSlash(path), "types_gen.cue"))
		return err == nil
	}
	dups, shippers := chooseOwners(order, gens, lock, v.ran, fleet, handVendored)
	v.shippers, v.fleet = shippers, map[string]bool{}
	for label := range fleet {
		v.fleet[label] = true
	}
	for _, d := range dups {
		if d.byHand {
			rep.Info(fmt.Sprintf("  %s %s", styles.Key.Render(shortSource(d.source)), styles.Dim.Render(fmt.Sprintf(
				"leaves %s to %s, vendored by hand (delete cue.mod/gen/%s/types_gen.cue to vendor it from here)", d.path, shortSource(d.owner), d.path))))
			continue
		}
		rep.Warn(fmt.Sprintf("%s also ships %s; kept the one from %s (vendorSkipCRDs picks another)", shortSource(d.source), d.path, shortSource(d.owner)))
	}
	for _, label := range order {
		gen := gens[label]
		if len(gen.Files) == 0 {
			continue
		}
		v.sources[label] = gen
		v.order = append(v.order, label)
		var kinds []string
		for _, k := range gen.Paths() {
			v.generated[k] = true
			kinds = append(kinds, gen.Kinds[k]...)
		}
		sort.Strings(kinds)
		kinds = slices.Compact(kinds)
		rep.Info(fmt.Sprintf("  %s %s", styles.Key.Render(shortSource(label)), styles.Dim.Render(strings.Join(kinds, ", "))))
	}
	if unmatched := unmatchedSkips(skips, shipped, v.ran); len(unmatched) > 0 {
		return nil, fmt.Errorf("vendorSkipCRDs names CRDs no chart or kustomization of its component ships: %s", strings.Join(unmatched, ", "))
	}
	return v, nil
}

// apply writes the schemas that changed and drops those no source ships any
// more, or with check only reports them; changed is what it wrote or dropped.
func (v *vendoredCRDs) apply(out io.Writer, moduleRoot string, check, wholeFleet bool) (changed []string, lockUpdated bool, err error) {
	st := ui.NewStyles()
	// The lock as it was: a package written under a new owner starts afresh,
	// and who else shipped it must come from here.
	before, err := crd.ReadLock(moduleRoot)
	if err != nil {
		return nil, false, err
	}
	recordedAgain := 0
	for _, source := range v.order {
		gen := v.sources[source]
		gen.Fleet = true
		diff := gen.Changed(moduleRoot)
		// A schema current on disk but missing or wrong in the lock (a
		// deleted lock) is written for its entry's sake.
		unrecorded := slices.DeleteFunc(gen.Unrecorded(before), func(k string) bool { return slices.Contains(diff, k) })
		if len(diff) == 0 && len(unrecorded) == 0 {
			continue
		}
		changed = append(changed, diff...)
		verb, record := "wrote", "recorded"
		if check {
			verb, record = "would write", "would record"
		}
		for _, k := range diff {
			fmt.Fprintf(out, "%s cue.mod/gen/%s/types_gen.cue %s\n", st.OK.Render(verb), k, st.Dim.Render("from "+source))
		}
		for _, k := range unrecorded {
			fmt.Fprintf(out, "%s cue.mod/gen/%s/types_gen.cue %s\n", st.OK.Render(record), k, st.Dim.Render("in "+crd.LockFile+" from "+source))
			recordedAgain++
		}
		if !check {
			if _, err := gen.Write(moduleRoot); err != nil {
				return nil, false, err
			}
		}
	}
	lock, err := crd.ReadLock(moduleRoot)
	if err != nil {
		return nil, false, err
	}
	// Whose each package is, and who else ships the fleet's (never the
	// hand's): docs/design.md, "The lock".
	mine := map[string]bool{}
	for label, gen := range v.sources {
		for _, k := range gen.Paths() {
			if lock.Schemas[k].Source == label {
				mine[k] = true
			}
		}
	}
	marked, shippers := lock.MarkFleet(mine), 0
	for k, labels := range v.shippers {
		e, ok := lock.Schemas[k]
		if !ok || !v.fleet[e.Source] {
			continue
		}
		var also []string
		for _, label := range append([]string{before.Schemas[k].Source}, before.Schemas[k].Also...) {
			if label != e.Source && v.fleet[label] && !v.ran[label] {
				also = append(also, label)
			}
		}
		for _, label := range labels {
			if label != e.Source {
				also = append(also, label)
			}
		}
		if lock.SetAlso(k, also) {
			shippers++
		}
	}
	gone := lock.Gone(v.generated, v.ran, v.fleet, wholeFleet)
	// A lock that is or ends up empty is left alone: a fleet without CRDs
	// gets no lock file.
	sources := crd.SourcesHash(v.fleet)
	recorded := wholeFleet && len(lock.Schemas) > len(gone) && (lock.Version < crd.ShippersVersion || lock.FleetSources != sources)
	if recorded {
		lock.Version, lock.FleetSources = crd.ShippersVersion, sources
	}
	lockUpdated = marked > 0 || shippers > 0 || recorded || recordedAgain > 0
	if lockUpdated {
		if check {
			// Against the lock as it is; a write re-sources packages first,
			// so what it records is not told in advance.
			fmt.Fprintln(out, st.Dim.Render("would update "+crd.LockFile))
		} else {
			if err := lock.Write(moduleRoot); err != nil {
				return nil, false, err
			}
			var what []string
			if recordedAgain > 0 {
				what = append(what, fmt.Sprintf("%d packages recorded again", recordedAgain))
			}
			if marked > 0 {
				what = append(what, fmt.Sprintf("%d packages marked as the fleet's", marked))
			}
			if shippers > 0 {
				what = append(what, fmt.Sprintf("%d given who else ships them", shippers))
			}
			if recorded {
				what = append(what, "the fleet's sources, whose every shipper is now recorded")
			}
			fmt.Fprintln(out, st.Dim.Render(fmt.Sprintf("updated %s: %s", crd.LockFile, strings.Join(what, ", "))))
		}
	}
	for _, k := range gone {
		verb := "removed"
		if check {
			verb = "would remove"
		}
		fmt.Fprintf(out, "%s cue.mod/gen/%s/types_gen.cue %s\n", st.Warn.Render(verb), k, st.Dim.Render("no longer shipped by "+lock.Schemas[k].Source))
	}
	if !check && len(gone) > 0 {
		if err := crd.Drop(moduleRoot, gone); err != nil {
			return nil, false, err
		}
		emit.RemoveEmptyDirs(filepath.Join(moduleRoot, "cue.mod", "gen"))
		crd.Forget(moduleRoot)
	}
	return append(changed, gone...), lockUpdated, nil
}

// kustomizationSource names a kustomization by what it alone says, so the name
// does not depend on the run: its one resource, or its first with a hash.
func kustomizationSource(component string, n int, kz json.RawMessage) string {
	var k struct {
		Resources []string `json:"resources"`
	}
	if json.Unmarshal(kz, &k) != nil || len(k.Resources) == 0 {
		return fmt.Sprintf("%d of %s", n+1, component)
	}
	if len(k.Resources) == 1 {
		return k.Resources[0]
	}
	return fmt.Sprintf("%s (with %d more, %s)", k.Resources[0], len(k.Resources)-1, crd.ShortHash(k.Resources, 8))
}
