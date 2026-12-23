package crd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const ciliumCRD = "importer/testdata/ciliumclusterwidenetworkpolicies.yaml"

func newModule(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "cue.mod"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "cue.mod", "module.cue"), []byte("module: \"example.com/x\"\nlanguage: version: \"v0.9.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// A package `rasm vendor update` finds new under a fleet source takes the
// fleet's mark, and the lock's word that every shipper is recorded goes with
// it: whether another source ships it is not known.
func TestWriteOfANewFleetPackageForgetsTheFleetsSources(t *testing.T) {
	root := newModule(t)
	lock := Lock{Version: ShippersVersion, FleetSources: "fleet", Schemas: map[string]Entry{"a.io/x/v1": {Source: "https://u", Fleet: true}}}
	if err := lock.Write(root); err != nil {
		t.Fatal(err)
	}
	g := &Generated{Source: "https://u", KeepFleet: true,
		Files: map[string][]byte{"a.io/y/v1": []byte("package v1\n")}, Kinds: map[string][]string{"a.io/y/v1": {"Y"}}, Input: map[string][]byte{"a.io/y/v1": []byte("crd")}}
	if _, err := g.Write(root); err != nil {
		t.Fatal(err)
	}
	got, err := ReadLock(root)
	if err != nil || !got.Schemas["a.io/y/v1"].Fleet || got.FleetSources != "" {
		t.Fatalf("lock = %+v, err %v", got, err)
	}
}

// recorded is how Vendor records a path given to it for the module at root.
func recorded(t *testing.T, root, path string) string {
	t.Helper()
	rel, err := moduleRelative(root, path)
	if err != nil {
		t.Fatal(err)
	}
	return rel
}

func TestVendorWritesOnePackagePerKindAndVersion(t *testing.T) {
	root := newModule(t)
	src, _ := filepath.Abs(ciliumCRD)
	keys, _, err := Vendor(context.Background(), root, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || keys[0] != "cilium.io/ciliumclusterwidenetworkpolicy/v2" {
		t.Fatalf("keys = %v", keys)
	}
	rel := "cilium.io/ciliumclusterwidenetworkpolicy/v2/types_gen.cue"
	b, err := os.ReadFile(filepath.Join(root, "cue.mod", "gen", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(b), Marker+"\n\n"+Directive+recorded(t, root, src)+"\n") {
		t.Errorf("header:\n%s", string(b)[:200])
	}
	// What the command prints comes from Parse; it must read what Vendor wrote.
	schemas, err := Parse(filepath.Join(root, "cue.mod", "gen"), rel)
	if err != nil || len(schemas) != 1 || schemas[0].Kind != "CiliumClusterwideNetworkPolicy" || schemas[0].APIVersion != "cilium.io/v2" {
		t.Fatalf("Parse: %+v, %v", schemas, err)
	}
}

func TestVendorSelectsKinds(t *testing.T) {
	root := newModule(t)
	src, _ := filepath.Abs(ciliumCRD)
	if _, _, err := Vendor(context.Background(), root, src, []string{"ciliumclusterwidenetworkpolicy.cilium.io"}); err != nil {
		t.Fatalf("kind by Kind.group, case-insensitive: %v", err)
	}
	_, _, err := Vendor(context.Background(), root, src, []string{"Certificate"})
	if err == nil || !strings.Contains(err.Error(), `kind "Certificate" not in`) || !strings.Contains(err.Error(), "CiliumClusterwideNetworkPolicy.cilium.io") {
		t.Errorf("unknown kind should name what the manifest has, got: %v", err)
	}
}

func TestVendorRejectsManifestsWithoutCRDs(t *testing.T) {
	root := newModule(t)
	f := filepath.Join(root, "cm.yaml")
	os.WriteFile(f, []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n"), 0o644)
	if _, _, err := Vendor(context.Background(), root, f, nil); err == nil || !strings.Contains(err.Error(), "no CustomResourceDefinition") {
		t.Errorf("got %v", err)
	}
	if _, _, err := Vendor(context.Background(), root, "http://example.com/crd.yaml", nil); err == nil || !strings.Contains(err.Error(), "https only") {
		t.Errorf("plain http: got %v", err)
	}
}

func TestMalformedCRDIsSkippedNotFatal(t *testing.T) {
	good, err := os.ReadFile(ciliumCRD)
	if err != nil {
		t.Fatal(err)
	}
	bad := "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata:\n  name: broken.example.com\nspec:\n  names: {}\n"
	gen, err := Generate([]byte(bad+"---\n"+string(good)), "chart demo 1.0.0 (https://example.com)", nil)
	if err != nil {
		t.Fatalf("one malformed CRD must not abort the source: %v", err)
	}
	if len(gen.Files) == 0 || len(gen.Skipped) != 1 || !strings.Contains(gen.Skipped[0], "broken.example.com") {
		t.Fatalf("files %d, skipped %v", len(gen.Files), gen.Skipped)
	}
	if _, err := Generate([]byte(bad), "chart demo 1.0.0 (https://example.com)", nil); err == nil || !strings.Contains(err.Error(), "no usable CustomResourceDefinition") {
		t.Fatalf("a source with only malformed CRDs is an error, got %v", err)
	}
}

func TestGeneratedHeaderIsARunnableCommand(t *testing.T) {
	good, err := os.ReadFile(ciliumCRD)
	if err != nil {
		t.Fatal(err)
	}
	for source, want := range map[string]string{
		"chart demo 1.0.0 (https://example.com)":   FleetDirective + "\n// source: chart demo 1.0.0 (https://example.com)",
		"kustomization github.com/x/y//crd?ref=v1": FleetDirective + "\n// source: kustomization github.com/x/y//crd?ref=v1",
		"https://example.com/crds/policies.yaml":   Directive + "https://example.com/crds/policies.yaml",
	} {
		gen, err := Generate(good, source, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range gen.Files {
			if !strings.Contains(string(f), want+"\n") {
				t.Errorf("%s: header lacks %q:\n%.300s", source, want, f)
			}
		}
	}
}

func TestGenerateInReusesOnlyWhatRegeneratingWouldProduce(t *testing.T) {
	root := newModule(t)
	data, err := os.ReadFile(ciliumCRD)
	if err != nil {
		t.Fatal(err)
	}
	const source = "chart cilium 1.0.0 (https://example.com)"
	gen, err := Generate(data, source, nil)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := gen.Write(root)
	if err != nil || len(keys) != 1 {
		t.Fatalf("write: %v %v", keys, err)
	}
	p := filepath.Join(root, "cue.mod", "gen", filepath.FromSlash(keys[0]), "types_gen.cue")
	// Mark the file so a reuse is visible: same header, different body.
	orig, _ := os.ReadFile(p)
	if err := os.WriteFile(p, append(append([]byte{}, orig...), "// reused\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	lock, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}

	got, err := GenerateIn(root, lock, data, source, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(got.Files[keys[0]]), "// reused\n") {
		t.Error("an unchanged CRD was generated again")
	}

	changed := []byte(strings.Replace(string(data), "metadata:\n", "metadata:\n  labels:\n    changed: \"yes\"\n", 1))
	if got, _ := GenerateIn(root, lock, changed, source, nil); got != nil && strings.HasSuffix(string(got.Files[keys[0]]), "// reused\n") {
		t.Error("a changed CRD was reused")
	}
	if got, _ := GenerateIn(root, lock, data, "chart cilium 1.0.1 (https://example.com)", nil); strings.HasSuffix(string(got.Files[keys[0]]), "// reused\n") {
		t.Error("a file with another header was reused")
	}
	partial := Lock{Schemas: map[string]Entry{}}
	if got, _ := GenerateIn(root, partial, data, source, nil); strings.HasSuffix(string(got.Files[keys[0]]), "// reused\n") {
		t.Error("a version missing from the lock was reused")
	}
	stale := lock
	stale.Schemas = map[string]Entry{}
	for k, e := range lock.Schemas {
		e.Generator = "older"
		stale.Schemas[k] = e
	}
	if got, _ := GenerateIn(root, stale, data, source, nil); strings.HasSuffix(string(got.Files[keys[0]]), "// reused\n") {
		t.Error("a file from another generator was reused")
	}
}

func TestGenerateInRegeneratesWhenTheLockMissesAVersion(t *testing.T) {
	root := newModule(t)
	data, err := os.ReadFile(ciliumCRD)
	if err != nil {
		t.Fatal(err)
	}
	two := strings.Replace(string(data), "  versions:\n", "  versions:\n  - name: v9\n    served: true\n    storage: false\n    schema:\n      openAPIV3Schema:\n        type: object\n", 1)
	if two == string(data) {
		t.Fatal("test CRD has no versions list to extend")
	}
	const source = "chart cilium 1.0.0 (https://example.com)"
	gen, err := Generate([]byte(two), source, nil)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := gen.Write(root)
	if err != nil || len(keys) != 2 {
		t.Fatalf("want two packages, got %v %v", keys, err)
	}
	lock, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	delete(lock.Schemas, keys[0])
	got, err := GenerateIn(root, lock, []byte(two), source, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Files) != 2 {
		t.Fatalf("a version missing from the lock was not regenerated: %d files", len(got.Files))
	}
}

// A path given relative to the working directory is recorded relative to the
// module, where `rasm vendor update` reads it from.
func TestVendorRecordsALocalPathRelativeToTheModule(t *testing.T) {
	root, err := filepath.EvalSymlinks(newModule(t))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(ciliumCRD)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "crds"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "crds", "policy.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(root, "crds"))
	if _, _, err := Vendor(context.Background(), root, "policy.yaml", nil); err != nil {
		t.Fatal(err)
	}
	lock, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := lock.Sources(); len(got) != 1 || got[0] != "crds/policy.yaml" {
		t.Fatalf("sources = %v; want crds/policy.yaml", got)
	}
	t.Chdir(t.TempDir())
	if _, err := ReadManifest(context.Background(), root, "crds/policy.yaml"); err != nil {
		t.Fatalf("the recorded source cannot be read back: %v", err)
	}
}

// `rasm vendor update` regenerates a source with the --kind filter it was
// vendored with, which only the generated header records.
func TestKindFiltersReadTheGeneratedHeaders(t *testing.T) {
	root := newModule(t)
	src, _ := filepath.Abs(ciliumCRD)
	kinds := []string{"CiliumClusterwideNetworkPolicy"}
	if _, _, err := Vendor(context.Background(), root, src, kinds); err != nil {
		t.Fatal(err)
	}
	lock, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	label := recorded(t, root, src)
	got, err := KindFilters(root, lock, label)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || strings.Join(got[0].Kinds, ",") != "CiliumClusterwideNetworkPolicy" {
		t.Fatalf("filters = %+v", got)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	gen, err := Generate(data, label, got[0].Kinds)
	if err != nil {
		t.Fatal(err)
	}
	if diff := gen.Changed(root); len(diff) != 0 {
		t.Fatalf("regenerating with the recorded filter changes %v", diff)
	}
	if got, err := KindFilters(root, lock, "https://example.com/unknown.yaml"); err != nil || len(got) != 1 || got[0].Kinds != nil {
		t.Fatalf("unknown source: filters = %v; want one unfiltered pass", got)
	}
}

// A package belongs to the filter whose header it carries: a pass with
// another filter of the same source leaves it alone, and anything new is
// any pass's to add.
func TestKindFilterOwnsOnlyWhatItVendored(t *testing.T) {
	root := newModule(t)
	src, _ := filepath.Abs(ciliumCRD)
	if _, _, err := Vendor(context.Background(), root, src, []string{"CiliumClusterwideNetworkPolicy"}); err != nil {
		t.Fatal(err)
	}
	label := recorded(t, root, src)
	lock, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	const pkg = "cilium.io/ciliumclusterwidenetworkpolicy/v2"
	// A second package of the source, vendored with another filter.
	lock.Schemas["cilium.io/other/v2"] = Entry{Source: label}
	other := filepath.Join(root, "cue.mod", "gen", "cilium.io", "other", "v2", "types_gen.cue")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte(header(label, []string{"Other", "CiliumClusterwideNetworkPolicy"})+"\n\npackage v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	filters, err := KindFilters(root, lock, label)
	if err != nil {
		t.Fatal(err)
	}
	if len(filters) != 2 {
		t.Fatalf("filters = %+v; want two", filters)
	}
	for _, f := range filters {
		mine, theirs := pkg, "cilium.io/other/v2"
		if len(f.Kinds) == 2 {
			mine, theirs = theirs, mine
		}
		if !f.Owns(mine) || f.Owns(theirs) || !f.Owns("cilium.io/new/v1") {
			t.Errorf("filter %v: owns mine=%v theirs=%v new=%v", f.Kinds, f.Owns(mine), f.Owns(theirs), f.Owns("cilium.io/new/v1"))
		}
	}
}

// A kind upstream dropped is reported, and the filter's other kinds are
// still regenerated.
func TestGenerateFilteredGoesOnWithoutAMissingKind(t *testing.T) {
	data, err := os.ReadFile(ciliumCRD)
	if err != nil {
		t.Fatal(err)
	}
	gen, missing, err := GenerateFiltered(data, "x.yaml", KindFilter{Kinds: []string{"Gone", "CiliumClusterwideNetworkPolicy"}})
	if err != nil || len(missing) != 1 || missing[0] != "Gone" || len(gen.Files) != 1 {
		t.Fatalf("gen %v, missing %v, err %v; want the cilium package and Gone missing", gen, missing, err)
	}
	gen, missing, err = GenerateFiltered(data, "x.yaml", KindFilter{Kinds: []string{"Gone"}})
	if err != nil || gen != nil || len(missing) != 1 {
		t.Fatalf("gen %v, missing %v, err %v; want nothing generated, not the whole manifest", gen, missing, err)
	}
}

// A file outside the module is recorded relative to it, not as an absolute
// path of the machine that vendored it.
func TestModuleRelativeLeavesTheModuleWithDotDot(t *testing.T) {
	root := t.TempDir()
	mod := filepath.Join(root, "fleet")
	for in, want := range map[string]string{
		filepath.Join(mod, "crds", "x.yaml"):            "crds/x.yaml",
		filepath.Join(root, "vendor", "crds", "x.yaml"): "../vendor/crds/x.yaml",
		"https://example.com/x.yaml":                    "https://example.com/x.yaml",
	} {
		if got, err := moduleRelative(mod, in); err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", in, got, err, want)
		}
	}
}

// A package whose generated file is gone belongs to the filter of the
// source's other packages; it never turns the source into an unfiltered one,
// whose pass would vendor every kind of the manifest.
func TestKindFiltersNeverTakeAnUnreadablePackageForUnfiltered(t *testing.T) {
	root := newModule(t)
	src, _ := filepath.Abs(ciliumCRD)
	if _, _, err := Vendor(context.Background(), root, src, []string{"CiliumClusterwideNetworkPolicy"}); err != nil {
		t.Fatal(err)
	}
	label := recorded(t, root, src)
	lock, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	// A second package of the source, in the lock but with no file.
	lock.Schemas["cilium.io/lost/v2"] = Entry{Source: label}
	filters, err := KindFilters(root, lock, label)
	if err != nil || len(filters) != 1 || strings.Join(filters[0].Kinds, ",") != "CiliumClusterwideNetworkPolicy" {
		t.Fatalf("filters %+v, err %v; want the one filter of the readable package", filters, err)
	}
	if !filters[0].Owns("cilium.io/lost/v2") {
		t.Error("the unreadable package is not under that filter")
	}
	// With no readable package there is nothing to go by.
	only := Lock{Schemas: map[string]Entry{"cilium.io/lost/v2": {Source: label}}}
	if _, err := KindFilters(root, only, label); err == nil || !strings.Contains(err.Error(), "cannot tell which --kind filter") {
		t.Fatalf("err = %v; want a refusal to guess", err)
	}
}

const crdTemplate = `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: %s}
spec:
  group: a.io
  names: {kind: %s, plural: %s, singular: %s}
  scope: Namespaced
  versions: [{name: %s, served: true, storage: true, schema: {openAPIV3Schema: {type: object}}}]
`

func crdDoc(kind, version string) []byte {
	lower := strings.ToLower(kind)
	return []byte(fmt.Sprintf(crdTemplate, lower+"s.a.io", kind, lower+"s", lower, version))
}

// Merge keeps one CRD of each name, the first, and adds to it the versions
// only a later manifest declares.
func TestMergeKeepsTheFirstCRDOfEachNameWithEveryVersion(t *testing.T) {
	m, err := Merge(nil, crdDoc("Widget", "v1"), append(crdDoc("Widget", "v2"), append([]byte("---\n"), crdDoc("Gadget", "v1")...)...), crdDoc("Widget", "v1"))
	if err != nil {
		t.Fatal(err)
	}
	crds, _, err := extract(m)
	if err != nil || len(crds) != 2 || crds[0].kind != "Widget" || crds[1].kind != "Gadget" {
		t.Fatalf("merged %d CRDs, err %v", len(crds), err)
	}
	v, _, _ := unstructured.NestedSlice(crds[0].Object, "spec", "versions")
	if len(v) != 2 || asMap(v[0])["name"] != "v1" || asMap(v[0])["storage"] != true || asMap(v[1])["name"] != "v2" || asMap(v[1])["storage"] != false {
		t.Errorf("Widget versions = %v; want v1 stored, then v2 not stored", v)
	}
	gen, err := Generate(m, "x.yaml", nil)
	if err != nil || gen.Files["a.io/widget/v1"] == nil || gen.Files["a.io/widget/v2"] == nil {
		t.Fatalf("generated %v, err %v; want a package per version", gen.Paths(), err)
	}
	if m, err := Merge(nil, nil); m != nil || err != nil {
		t.Errorf("no CRDs: %q, %v", m, err)
	}
}

// A version name becomes a directory under cue.mod/gen like the group does.
func TestCRDWithAVersionThatLeavesTheGenDirectoryIsSkipped(t *testing.T) {
	_, skipped, err := extract(crdDoc("Widget", "../../../x"))
	if err != nil || len(skipped) != 1 || !strings.Contains(skipped[0], `"../../../x" is not a valid path segment`) {
		t.Fatalf("skipped %v, err %v", skipped, err)
	}
}

// The header is read the same from a checkout with CRLF line endings.
func TestKindFiltersReadACRLFHeader(t *testing.T) {
	root := newModule(t)
	src, _ := filepath.Abs(ciliumCRD)
	for _, kinds := range [][]string{nil, {"CiliumClusterwideNetworkPolicy"}} {
		if _, _, err := Vendor(context.Background(), root, src, kinds); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(root, "cue.mod", "gen", "cilium.io", "ciliumclusterwidenetworkpolicy", "v2", "types_gen.cue")
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(strings.ReplaceAll(string(b), "\n", "\r\n")), 0o644); err != nil {
			t.Fatal(err)
		}
		lock, err := ReadLock(root)
		if err != nil {
			t.Fatal(err)
		}
		filters, err := KindFilters(root, lock, recorded(t, root, src))
		if err != nil || len(filters) != 1 || strings.Join(filters[0].Kinds, ",") != strings.Join(kinds, ",") {
			t.Fatalf("--kind %v: filters %+v, err %v", kinds, filters, err)
		}
	}
}

// A package the lock gives to another source is that source's: update does
// not take it, so it and `rasm vendor crds` do not rewrite each other.
func TestKindFilterLeavesAnotherSourcesPackage(t *testing.T) {
	root := newModule(t)
	src, _ := filepath.Abs(ciliumCRD)
	const pkg = "cilium.io/ciliumclusterwidenetworkpolicy/v2"
	lock := Lock{Schemas: map[string]Entry{pkg: {Source: "chart cilium 1.20.1 (https://helm.cilium.io)"}}}
	filters, err := KindFilters(root, lock, recorded(t, root, src))
	if err != nil || len(filters) != 1 {
		t.Fatalf("filters %+v, err %v", filters, err)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	gen, _, err := GenerateFiltered(data, recorded(t, root, src), filters[0])
	if err != nil || len(gen.Files) != 0 {
		t.Fatalf("generated %v, err %v; want the chart's package left alone", gen.Paths(), err)
	}
}

// A lock entry from before scopes were recorded is written again for them.
func TestUnrecordedIncludesEntriesWithoutAScope(t *testing.T) {
	g := &Generated{Source: "s", Input: map[string][]byte{"a.io/x/v1": []byte("crd")}, Files: map[string][]byte{"a.io/x/v1": nil}}
	sum := sha256.Sum256(g.Input["a.io/x/v1"])
	l := Lock{Schemas: map[string]Entry{"a.io/x/v1": {Source: "s", SHA256: hex.EncodeToString(sum[:])}}}
	if got := g.Unrecorded(l); len(got) != 1 {
		t.Fatalf("an entry without a scope is not unrecorded: %v", got)
	}
	e := l.Schemas["a.io/x/v1"]
	e.Scope = "Namespaced"
	l.Schemas["a.io/x/v1"] = e
	if got := g.Unrecorded(l); len(got) != 0 {
		t.Fatalf("a complete entry is unrecorded: %v", got)
	}
}
