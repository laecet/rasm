package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/laecet/rasm/v2/internal/crd"
	"github.com/laecet/rasm/v2/internal/model"
	"github.com/laecet/rasm/v2/internal/render"
)

func TestCRDSourcesSkipOnlyWhatEveryUserSkips(t *testing.T) {
	ch := model.Chart{Name: "karpenter", Version: "1.15.1", Repo: "oci://public.ecr.aws/karpenter"}
	srcs := crdSources([]model.Instance{
		{Component: "a", Charts: []model.Chart{ch}, VendorSkipCRDs: []string{"nodepools.karpenter.sh", "nodeclaims.karpenter.sh"}},
		{Component: "b", Charts: []model.Chart{ch}, VendorSkipCRDs: []string{"nodepools.karpenter.sh"}},
	})
	if len(srcs) != 1 {
		t.Fatalf("got %d sources", len(srcs))
	}
	if !srcs[0].skip["nodepools.karpenter.sh"] || srcs[0].skip["nodeclaims.karpenter.sh"] {
		t.Fatalf("skip = %v", srcs[0].skip)
	}
}

func generated(paths ...string) *crd.Generated {
	g := &crd.Generated{Files: map[string][]byte{}, Kinds: map[string][]string{}, Input: map[string][]byte{}}
	for n, p := range paths {
		g.Files[p] = []byte("x")
		g.Input[p] = []byte(fmt.Sprintf("crd %p %d", g, n)) // differs between sources
	}
	return g
}

// The owner of a shared CRD is the first source in the fleet's order that
// ships it, the newest version of a chart standing for the chart. A run over
// part of the fleet reaches the same answer through the lock.
func TestChooseOwners(t *testing.T) {
	const k = "gw.io/httproute/v1"
	const a, a2, b = "chart a 1.0.0 (r)", "chart a 1.1.0 (r)", "chart b 1.0.0 (r)"
	const git1, git2 = "chart g (git https://x/y@v1.0.0 charts/g)", "chart g (git https://x/y@v1.1.0 charts/g)"
	const listed, byHand = "https://example.com/listed.yaml", "https://example.com/by-hand.yaml"
	chart := func(id, version string) fleetSource { return fleetSource{chart: id, version: version} }
	known := map[string]fleetSource{
		a: chart("a", "1.0.0"), a2: chart("a", "1.1.0"), b: chart("b", "1.0.0"),
		git1: chart("g", "v1.0.0"), git2: chart("g", "v1.1.0"), listed: {},
	}
	for name, tc := range map[string]struct {
		lock     string   // the source the lock names for k, if any
		lockMark bool     // whether the lock marks it as the fleet's
		also     string   // another source the lock says ships k
		fleet    []string // every source of the fleet, in its order
		run      []string // the sources of this run, all shipping k
		noFile   bool     // the generated file is gone
		want     string   // the running source k stays with; "" when left to one outside
		dups     int
	}{
		"no lock: the first in the fleet's order":                     {fleet: []string{a, b}, run: []string{a, b}, want: a, dups: 1},
		"the fleet's order, not the run's":                            {fleet: []string{a, b}, run: []string{b, a}, want: a, dups: 1},
		"the lock does not hold a CRD against the order":              {lock: b, lockMark: true, fleet: []string{a, b}, run: []string{a, b}, want: a, dups: 1},
		"a selection leaves it to an earlier source outside it":       {lock: a, lockMark: true, fleet: []string{a, b}, run: []string{b}, want: ""},
		"a selection takes it from a later source outside it":         {lock: b, lockMark: true, fleet: []string{a, b}, run: []string{a}, want: a},
		"a lock source the fleet no longer has does not compete":      {lock: "chart c 1.0.0 (r)", lockMark: true, fleet: []string{a, b}, run: []string{b}, want: b},
		"the owning chart bumped everywhere keeps its CRD":            {lock: a, lockMark: true, fleet: []string{a2, b}, run: []string{a2, b}, want: a2, dups: 1},
		"the newer version of a chart, in a full run":                 {lock: a, lockMark: true, fleet: []string{a, a2}, run: []string{a, a2}, want: a2},
		"and in a run over only the cluster that was bumped":          {lock: a, lockMark: true, fleet: []string{a, a2}, run: []string{a2}, want: a2},
		"an older version does not take it back":                      {lock: a2, lockMark: true, fleet: []string{a, a2}, run: []string{a}, want: ""},
		"the lock's owner keeps it from a newer version not vendored": {lock: a, lockMark: true, fleet: []string{a, a2}, run: []string{a}, want: a},
		"a new CRD is vendored, whatever a newer version may ship":    {fleet: []string{a, a2}, run: []string{a}, want: a},
		"a git chart at a newer ref, too":                             {lock: git1, lockMark: true, fleet: []string{git1, git2}, run: []string{git2}, want: git2},
		"a source between two versions of a chart does not take it":   {lock: a, lockMark: true, fleet: []string{a, b, a2}, run: []string{a, b, a2}, want: a2, dups: 1},
		"nor in a run over the cluster with the new version":          {lock: a, lockMark: true, fleet: []string{a, b, a2}, run: []string{a2}, want: a2},
		"another shipper the lock knows, outside the run, wins":       {lock: b, lockMark: true, also: a, fleet: []string{a, b, a2}, run: []string{b}, want: ""},
		"a URL taken off a crds list gives way to the chart":          {lock: listed, lockMark: true, fleet: []string{a}, run: []string{a}, want: a},
		"a URL still on a crds list competes by order":                {lock: listed, lockMark: true, fleet: []string{a, listed}, run: []string{a}, want: a},
		"a manifest vendored by hand keeps it, and says so":           {lock: byHand, fleet: []string{a}, run: []string{a}, want: "", dups: 1},
		"an older version does not write over a newer one outside":    {lock: "chart a 1.0.5 (r)", lockMark: true, fleet: []string{a, a2}, run: []string{a}, want: ""},
		"unless its generated file was deleted":                       {lock: byHand, fleet: []string{a}, run: []string{a}, noFile: true, want: a},
		"and then a newer version outside does not take it either":    {lock: byHand, fleet: []string{a, a2}, run: []string{a}, noFile: true, want: a},
	} {
		fleet := map[string]fleetSource{}
		for n, label := range tc.fleet {
			f := known[label]
			f.index = n
			fleet[label] = f
		}
		gens, ran := map[string]*crd.Generated{}, map[string]bool{}
		for _, label := range tc.run {
			gens[label], ran[label] = generated(k), true
		}
		lock := crd.Lock{Version: crd.ShippersVersion, Schemas: map[string]crd.Entry{}}
		if tc.lock != "" {
			lock.Schemas[k] = crd.Entry{Source: tc.lock, Fleet: tc.lockMark}
		}
		if tc.lock != "" && tc.also != "" {
			e := lock.Schemas[k]
			e.Also = []string{tc.also}
			lock.Schemas[k] = e
		}
		dups, _ := chooseOwners(tc.run, gens, lock, ran, fleet, func(string) bool { return !tc.noFile })
		got := ""
		for _, label := range tc.run {
			if gens[label].Files[k] != nil {
				got += label
			}
		}
		if got != tc.want || len(dups) != tc.dups {
			t.Errorf("%s: vendored from %q with %d reports; want %q with %d", name, got, len(dups), tc.want, tc.dups)
		}
	}
}

func TestChartIdentityIsTheChartWhateverItsVersion(t *testing.T) {
	same := func(x, y model.Chart) bool {
		a, _ := chartIdentity(x)
		b, _ := chartIdentity(y)
		return a == b
	}
	repo := model.Chart{Name: "a", Repo: "https://r", Version: "1.0.0"}
	bumped := repo
	bumped.Version = "1.1.0"
	git := model.Chart{Name: "g", Git: &model.ChartGit{URL: "https://x/y", Ref: "v1.0.0", Path: "charts/g"}}
	gitBumped := model.Chart{Name: "g", Git: &model.ChartGit{URL: "https://x/y", Ref: "v1.1.0", Path: "charts/g"}}
	rc := model.Chart{Name: "p", URL: "https://10.0.0.5/charts/p-1.0.0-rc.1.tgz"}
	release := model.Chart{Name: "p", URL: "https://10.0.0.5/charts/p-1.0.0.tgz"}
	if _, v := chartIdentity(rc); !same(rc, release) || v != "1.0.0-rc.1" {
		t.Errorf("a pre-release archive on a numbered host: same chart %v, version %q", same(rc, release), v)
	}
	url := model.Chart{Name: "u", URL: "https://x/releases/download/v1.0.0/u-1.0.0.tgz"}
	urlBumped := model.Chart{Name: "u", URL: "https://x/releases/download/v1.1.0/u-1.1.0.tgz"}
	if !same(repo, bumped) || !same(git, gitBumped) || !same(url, urlBumped) || same(repo, git) {
		t.Fatal("chart identity should ignore the version and nothing else")
	}
	if _, v := chartIdentity(gitBumped); v != "v1.1.0" {
		t.Errorf("git version = %q", v)
	}
	if _, v := chartIdentity(urlBumped); v != "1.1.0" {
		t.Errorf("url version = %q", v)
	}
}

// Kustomizations are one source when they list the same resources, and two
// when they only start alike. A label comes from the kustomization alone, so
// it is the same whichever instances the run covers.
func TestCRDSourcesTellKustomizationsApartByEveryResource(t *testing.T) {
	one := []byte(`{"resources":["github.com/x/y//crd?ref=v1"]}`)
	two := []byte(`{"resources":["github.com/x/y//crd?ref=v1","github.com/x/z//crd?ref=v2"]}`)
	a := model.Instance{Component: "a", Kustomizations: []json.RawMessage{one}}
	b := model.Instance{Component: "b", Kustomizations: []json.RawMessage{one}}
	c := model.Instance{Component: "c", Kustomizations: []json.RawMessage{two}}
	srcs := crdSources([]model.Instance{a, b, c})
	if len(srcs) != 2 {
		t.Fatalf("got %d sources; want 2", len(srcs))
	}
	if srcs[0].label != "kustomization github.com/x/y//crd?ref=v1" {
		t.Errorf("first label = %q", srcs[0].label)
	}
	if !strings.HasPrefix(srcs[1].label, srcs[0].label+" (with 1 more, ") {
		t.Errorf("second label = %q; want the first resource, the count and a hash", srcs[1].label)
	}
	if alone := crdSources([]model.Instance{c}); alone[0].label != srcs[1].label {
		t.Errorf("label on a run of c alone = %q; whole fleet = %q", alone[0].label, srcs[1].label)
	}
}

// A chart is one source however many clusters deploy it, and keeps each
// distinct configuration: the values decide whether it ships its CRDs.
func TestCRDSourcesKeepEachConfigurationOfAChart(t *testing.T) {
	ch := model.Chart{Name: "cert-manager", Version: "1.19.0", Repo: "https://charts.jetstack.io"}
	off, on := ch, ch
	off.Values, on.Values = []byte(`{"crds":{"enabled":false}}`), []byte(`{"crds":{"enabled":true}}`)
	srcs := crdSources([]model.Instance{
		{Component: "a", Charts: []model.Chart{off}},
		{Component: "b", Charts: []model.Chart{on}},
		{Component: "c", Charts: []model.Chart{on}},
	})
	if len(srcs) != 1 || len(srcs[0].charts) != 2 {
		t.Fatalf("got %d sources with %d configurations; want 1 with 2", len(srcs), len(srcs[0].charts))
	}
}

// Two clusters with the same values still render differently when their
// Kubernetes versions differ: charts gate CRDs on .Capabilities.
func TestCRDSourcesTellConfigurationsApartByKubeVersion(t *testing.T) {
	ch := model.Chart{Name: "x", Version: "1.0.0", Repo: "https://example.com", Values: []byte(`{}`)}
	old, cur := ch, ch
	old.KubeVersion, cur.KubeVersion = "v1.30.0", "v1.36.2"
	srcs := crdSources([]model.Instance{{Component: "a", Charts: []model.Chart{old}}, {Component: "b", Charts: []model.Chart{cur}}})
	if len(srcs) != 1 || len(srcs[0].charts) != 2 {
		t.Fatalf("got %d sources with %d configurations; want 1 with 2", len(srcs), len(srcs[0].charts))
	}
}

func writeLocalChart(t *testing.T, root, name string, files map[string]string) {
	t.Helper()
	files["Chart.yaml"] = "apiVersion: v2\nname: " + name + "\nversion: 0.1.0\n"
	for rel, body := range files {
		writeTree(t, root, map[string]string{"charts/" + name + "/" + rel: body})
	}
}

const gatedCRD = `{{ if .Values.crds }}
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: widgets.a.io
spec:
  group: a.io
  names: {kind: Widget, plural: widgets, singular: widget}
  scope: Namespaced
  versions: [{name: v1, served: true, storage: true, schema: {openAPIV3Schema: {type: object}}}]
{{ end }}
`

// A chart's CRDs are those of all its configurations: one cluster turning
// them off -- by a value, by disabling the subchart that holds them under
// crds/, or by an overlay that deletes them -- hides nothing. Only a chart
// that holds no CRD is rendered once however many configurations it has.
func TestChartSourceMergesTheCRDsOfEveryConfiguration(t *testing.T) {
	root := t.TempDir()
	cm := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cm\ndata:\n  v: {{ .Values.v | quote }}\n"
	static := strings.NewReplacer("{{ if .Values.crds }}\n", "", "{{ end }}\n", "").Replace(gatedCRD)
	writeLocalChart(t, root, "gated", map[string]string{"templates/crd.yaml": gatedCRD})
	writeLocalChart(t, root, "plain", map[string]string{"templates/cm.yaml": cm})
	writeLocalChart(t, root, "static", map[string]string{"crds/widget.yaml": static, "templates/cm.yaml": cm})
	writeLocalChart(t, root, "umbrella", map[string]string{
		"templates/cm.yaml":            cm,
		"charts/crds/Chart.yaml":       "apiVersion: v2\nname: crds\nversion: 0.1.0\n",
		"charts/crds/crds/widget.yaml": static,
	})
	// writeLocalChart wrote a Chart.yaml without the dependency.
	writeTree(t, root, map[string]string{"charts/umbrella/Chart.yaml": "apiVersion: v2\nname: umbrella\nversion: 0.1.0\ndependencies:\n- name: crds\n  version: 0.1.0\n  condition: crds.enabled\n"})
	config := func(name, values, kustomize string) model.Chart {
		c := model.Chart{Name: name, Path: "charts/" + name, Release: name, Namespace: "default", KubeVersion: "1.33.0", Values: []byte(values)}
		if kustomize != "" {
			c.Kustomize = []byte(kustomize)
		}
		return c
	}
	deleteCRD := `{"patches":[{"patch":"$patch: delete\napiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata:\n  name: widgets.a.io\n"}]}`
	r := render.New(nil, t.TempDir(), root, nil, true)
	for name, charts := range map[string][]model.Chart{
		"a value turns the CRD off":           {config("gated", `{"crds":false}`, ""), config("gated", `{"crds":true}`, "")},
		"the subchart holding it is disabled": {config("umbrella", `{"crds":{"enabled":false}}`, ""), config("umbrella", `{"crds":{"enabled":true}}`, "")},
		"an overlay deletes it":               {config("static", `{}`, deleteCRD), config("static", `{}`, "")},
	} {
		s := &crdSource{label: "chart " + charts[0].Name, charts: charts}
		m, _, err := s.manifest(context.Background(), r, root)
		if err != nil || !strings.Contains(string(m), "widgets.a.io") {
			t.Errorf("%s on the first cluster: manifest %q, err %v; want the CRD of the second", name, m, err)
		}
	}
	before := r.Stats().HelmRendered
	plain := &crdSource{label: "chart plain", charts: []model.Chart{config("plain", `{"v":"1"}`, ""), config("plain", `{"v":"2"}`, ""), config("plain", `{"v":"3"}`, "")}}
	if m, _, err := plain.manifest(context.Background(), r, root); err != nil || m != nil {
		t.Fatalf("plain chart: manifest %q, err %v", m, err)
	}
	if n := r.Stats().HelmRendered - before; n != 1 {
		t.Errorf("a chart without CRDs was rendered %d times; want once", n)
	}
}

// Two sources shipping the very same CRD is nothing to warn about.
func TestChooseOwnersIsSilentAboutIdenticalCRDs(t *testing.T) {
	const k, a, b = "gw.io/httproute/v1", "kustomization x", "kustomization x (with 1 more, abcd1234)"
	gens := map[string]*crd.Generated{a: generated(k), b: generated(k)}
	gens[b].Input[k] = gens[a].Input[k]
	ran := map[string]bool{a: true, b: true}
	fleet := map[string]fleetSource{a: {index: 0}, b: {index: 1}}
	dups, shippers := chooseOwners([]string{a, b}, gens, crd.Lock{}, ran, fleet, func(string) bool { return true })
	if len(shippers[k]) != 2 {
		t.Errorf("shippers = %v; want both sources", shippers[k])
	}
	if len(dups) != 0 || gens[b].Files[k] != nil || gens[a].Files[k] == nil {
		t.Fatalf("dups %v; want none, with the CRD vendored from the first", dups)
	}
}

// A vendorSkipCRDs name is wrong only when no source of its component ships
// it, on any instance that lists it. A chart shared with an instance that
// does not list the name still vendors it, which is no fault of the list;
// a name with a source outside the run cannot be judged.
func TestUnmatchedSkipsJudgeAComponentByWhatItsSourcesShip(t *testing.T) {
	const a, b, old = "chart a 1 (r)", "chart b 2 (r)", "chart b 1 (r)"
	const foo = "foo.example.io"
	shipped := map[string]map[string]bool{a: {}, b: {foo: true}, old: {}}
	all := map[string]bool{a: true, b: true, old: true}
	for name, tc := range map[string]struct {
		lists []skipList
		ran   map[string]bool
		want  string
	}{
		"its instance's chart ships it":                         {[]skipList{{"c", []string{foo}, []string{a, b}}}, all, ""},
		"no source ships it":                                    {[]skipList{{"c", []string{"fooo.example.io", foo}, []string{a, b}}}, all, "fooo.example.io"},
		"a source is outside the run":                           {[]skipList{{"c", []string{"fooo.example.io"}, []string{a, b}}}, map[string]bool{a: true}, ""},
		"only the newer chart version, on another cluster":      {[]skipList{{"c", []string{foo}, []string{b}}, {"c", []string{foo}, []string{old}}}, all, ""},
		"an instance with no chart or kustomization":            {[]skipList{{"c", []string{foo}, nil}}, all, ""},
		"another component's chart does not vouch for this one": {[]skipList{{"c", []string{foo}, []string{old}}, {"d", []string{foo}, []string{b}}}, all, foo},
	} {
		if got := strings.Join(unmatchedSkips(tc.lists, shipped, tc.ran), ","); got != tc.want {
			t.Errorf("%s: unmatched = %q; want %q", name, got, tc.want)
		}
	}
}

// Kustomizations over the same resources are one source, and each distinct
// one is built: a patch on the first cluster that deletes a CRD hides
// nothing from the others.
func TestKustomizationSourceMergesItsVariants(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"crds/w.yaml": updateCRD("Widget")})
	plain := []byte(`{"resources":["crds/w.yaml"]}`)
	deleting := []byte(`{"resources":["crds/w.yaml"],"patches":[{"patch":"$patch: delete\napiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata:\n  name: widgets.a.io\n"}]}`)
	srcs := crdSources([]model.Instance{
		{Component: "a", Kustomizations: []json.RawMessage{deleting}},
		{Component: "b", Kustomizations: []json.RawMessage{plain}},
		{Component: "c", Kustomizations: []json.RawMessage{plain}},
	})
	if len(srcs) != 1 || len(srcs[0].kzs) != 2 {
		t.Fatalf("got %d sources with %d kustomizations; want 1 with 2", len(srcs), len(srcs[0].kzs))
	}
	r := render.New(nil, t.TempDir(), root, nil, true)
	m, _, err := srcs[0].manifest(context.Background(), r, root)
	if err != nil || !strings.Contains(string(m), "widgets.a.io") {
		t.Fatalf("manifest %q, err %v; want the CRD the second kustomization keeps", m, err)
	}
}
