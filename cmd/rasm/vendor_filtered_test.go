package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/laecet/rasm/internal/crd"
)

// A run over part of the fleet agrees with a whole-fleet run about a CRD two
// sources ship: after a full vendor, the check passes for each instance
// alone and for the fleet again.
func TestVendorCRDsFilteredRunsAgreeWithAFullRun(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"crds/w1.yaml":       updateCRD("Widget"),
		"crds/w2.yaml":       updateCRD("Gadget"),
		"fleet.cue": `package fleet

clusters: "c": {
	name: "c", cloud: "local", region: "none", env: "dev", clusterID: 1
	path: "c", repoURL: "https://github.com/example/fleet", kubernetesVersion: "v1.31.0"
	waves: [{components: [{name: "k"}, {name: "s"}]}]
}

components: k: {
	name: "k", namespace: "k"
	kustomizations: [{resources: ["crds/w1.yaml", "crds/w2.yaml"]}]
}

components: s: {
	name: "s", namespace: "s"
	kustomizations: [{resources: ["crds/w1.yaml"]}]
}
`,
	})
	run := vendorCRDsRunner(root)
	if out, err := run(); err != nil {
		t.Fatalf("vendor crds: %v\n%s", err, out)
	}
	for _, pkg := range []string{"widget", "gadget"} {
		if _, err := os.Stat(filepath.Join(root, "cue.mod", "gen", "a.io", pkg, "v1", "types_gen.cue")); err != nil {
			t.Fatalf("the full run did not vendor %s: %v", pkg, err)
		}
	}
	lock, err := crd.ReadLock(root)
	if err != nil || len(lock.Schemas) != 2 {
		t.Fatalf("lock %v, err %v", lock.Schemas, err)
	}
	for p, e := range lock.Schemas {
		if !e.Fleet {
			t.Errorf("%s is not marked as the fleet's", p)
		}
	}
	for _, args := range [][]string{{"--check"}, {"--check", "--instance", "s"}, {"--check", "--instance", "k"}, {"--instance", "s"}, {"--check"}} {
		if out, err := run(args...); err != nil {
			t.Fatalf("vendor crds %s after a full run: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
}

// A lock written before packages were marked gets its marks from the next
// run, without any schema changing; and a run over part of the fleet then
// drops what its source stopped shipping.
func TestVendorCRDsMarksAnOlderLockAndThenDropsOnAFilteredRun(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"crds/w.yaml":        updateCRD("Widget") + updateCRD("Gadget"),
		"fleet.cue": `package fleet

clusters: "c": {
	name: "c", cloud: "local", region: "none", env: "dev", clusterID: 1
	path: "c", repoURL: "https://github.com/example/fleet", kubernetesVersion: "v1.31.0"
	waves: [{components: [{name: "k"}]}]
}

components: k: {
	name: "k", namespace: "k"
	kustomizations: [{resources: ["crds/w.yaml"]}]
}
`,
	})
	run := vendorCRDsRunner(root)
	if out, err := run(); err != nil {
		t.Fatalf("vendor crds: %v\n%s", err, out)
	}
	// As an earlier rasm left it: no marks, the old version.
	lock, err := crd.ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	for p, e := range lock.Schemas {
		e.Fleet = false
		lock.Schemas[p] = e
	}
	lock.Version = 1
	if err := lock.Write(root); err != nil {
		t.Fatal(err)
	}
	// The check asks for the run that brings it up to date, and says so
	// rather than calling cue.mod/gen current.
	var cf checkFailed
	out, err := run("--check")
	if !errors.As(err, &cf) || !strings.Contains(out, "crds.lock.json is not") || strings.Contains(out, "nothing to vendor") {
		t.Fatalf("an older lock passes the check, or the output says it is current: %v\n%s", err, out)
	}
	// A run over part of the fleet marks what it generates, but leaves the
	// version: only a whole-fleet run knows every shipper.
	if out, err := run("--instance", "k"); err != nil {
		t.Fatalf("vendor crds --instance k: %v\n%s", err, out)
	}
	if lock, _ = crd.ReadLock(root); !lock.Schemas["a.io/widget/v1"].Fleet || lock.Version != 1 {
		t.Fatalf("after a run over k: version %d, entries %v", lock.Version, lock.Schemas)
	}
	out, err = run()
	if err != nil {
		t.Fatalf("vendor crds: %v\n%s", err, out)
	}
	if strings.Contains(out, "nothing to vendor") {
		t.Fatalf("the run that updated the lock calls cue.mod/gen current:\n%s", out)
	}
	if lock, _ = crd.ReadLock(root); lock.Version != crd.ShippersVersion {
		t.Fatalf("the whole-fleet run left the lock at version %d", lock.Version)
	}
	if out, err := run("--check"); err != nil {
		t.Fatalf("the check fails after the whole-fleet run: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(root, "crds", "w.yaml"), []byte(updateCRD("Gadget")), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run("--instance", "k"); err != nil {
		t.Fatalf("vendor crds --instance k: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, "cue.mod", "gen", "a.io", "widget", "v1", "types_gen.cue")); err == nil {
		t.Fatal("a run over k does not drop what k stopped shipping")
	}
	if lock, _ = crd.ReadLock(root); len(lock.Schemas) != 1 {
		t.Fatalf("lock = %v; want only the Gadget package", lock.Schemas)
	}
}

func twoKustomizations(t *testing.T) (root string, run func(args ...string) (string, error)) {
	t.Helper()
	root = t.TempDir()
	writeTree(t, root, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"crds/a.yaml":        updateCRD("Gadget"),
		"crds/b.yaml":        updateCRD("Widget"),
		"fleet.cue": `package fleet

clusters: "c": {
	name: "c", cloud: "local", region: "none", env: "dev", clusterID: 1
	path: "c", repoURL: "https://github.com/example/fleet", kubernetesVersion: "v1.31.0"
	waves: [{components: [{name: "a"}, {name: "b"}]}]
}

components: a: {
	name: "a", namespace: "a"
	kustomizations: [{resources: ["crds/a.yaml"]}]
}

components: b: {
	name: "b", namespace: "b"
	kustomizations: [{resources: ["crds/b.yaml"]}]
}
`,
	})
	return root, vendorCRDsRunner(root)
}

// vendorCRDsRunner runs `rasm vendor crds` on the module at root with args,
// returning what it printed.
func vendorCRDsRunner(root string) func(args ...string) (string, error) {
	return func(args ...string) (string, error) {
		c := vendorCRDsCmd()
		var out bytes.Buffer
		c.SetOut(&out)
		c.SetErr(&out)
		c.SetArgs(append([]string{"--src", root, "--no-progress", "--no-cache"}, args...))
		err := c.Execute()
		return out.String(), err
	}
}

// A run over part of the fleet that takes a CRD over remembers who shipped
// it before, and so does not remove it when its own source drops it again.
func TestVendorCRDsFilteredRunKeepsTheFormerOwnerAsAShipper(t *testing.T) {
	root, run := twoKustomizations(t)
	if out, err := run(); err != nil {
		t.Fatalf("vendor crds: %v\n%s", err, out)
	}
	widget := filepath.Join(root, "cue.mod", "gen", "a.io", "widget", "v1", "types_gen.cue")
	// a, first in the fleet's order, starts shipping b's Widget too.
	if err := os.WriteFile(filepath.Join(root, "crds", "a.yaml"), []byte(updateCRD("Gadget")+strings.Replace(updateCRD("Widget"), "type: object", "type: object, description: from a", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run("--instance", "a"); err != nil {
		t.Fatalf("vendor crds --instance a: %v\n%s", err, out)
	}
	lock, err := crd.ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	if e := lock.Schemas["a.io/widget/v1"]; e.Source != "kustomization crds/a.yaml" || len(e.Also) != 1 || e.Also[0] != "kustomization crds/b.yaml" {
		t.Fatalf("widget entry = %+v; want a's, with b recorded as also shipping it", e)
	}
	// a drops it again: b still ships it, so a run over a leaves it.
	if err := os.WriteFile(filepath.Join(root, "crds", "a.yaml"), []byte(updateCRD("Gadget")), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run("--instance", "a"); err != nil {
		t.Fatalf("vendor crds --instance a: %v\n%s", err, out)
	}
	if _, err := os.Stat(widget); err != nil {
		t.Fatal("a run over a removed the Widget schema b still ships")
	}
}

// A CRD vendored by hand over a package the fleet owned is the hand's: the
// fleet neither takes it back nor removes it.
func TestVendorCRDsLeavesAPackageVendoredByHandOverTheFleets(t *testing.T) {
	root, run := twoKustomizations(t)
	if out, err := run(); err != nil {
		t.Fatalf("vendor crds: %v\n%s", err, out)
	}
	byHand := filepath.Join(root, "hand", "w.yaml")
	writeTree(t, root, map[string]string{"hand/w.yaml": strings.Replace(updateCRD("Widget"), "type: object", "type: object, description: by hand", 1)})
	if _, _, err := crd.Vendor(context.Background(), root, byHand, nil); err != nil {
		t.Fatal(err)
	}
	widget := filepath.Join(root, "cue.mod", "gen", "a.io", "widget", "v1", "types_gen.cue")
	want, err := os.ReadFile(widget)
	if err != nil {
		t.Fatal(err)
	}
	if lock, _ := crd.ReadLock(root); lock.Schemas["a.io/widget/v1"].Fleet {
		t.Fatal("the hand-vendored package kept the fleet's mark")
	}
	if out, err := run(); err != nil {
		t.Fatalf("vendor crds: %v\n%s", err, out)
	}
	if got, _ := os.ReadFile(widget); !bytes.Equal(got, want) {
		t.Fatal("vendor crds rewrote the hand-vendored schema from the fleet's source")
	}
	// The lock has nothing to add about a hand-vendored package, so the
	// check passes over it.
	if lock, _ := crd.ReadLock(root); lock.Schemas["a.io/widget/v1"].Also != nil {
		t.Fatalf("the hand-vendored entry records who else ships it: %+v", lock.Schemas["a.io/widget/v1"])
	}
	if out, err := run("--check"); err != nil {
		t.Fatalf("the check fails over a hand-vendored package: %v\n%s", err, out)
	}
	// The fleet stops shipping it: still the hand's.
	if err := os.WriteFile(filepath.Join(root, "crds", "b.yaml"), []byte(updateCRD("Other")), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run(); err != nil {
		t.Fatalf("vendor crds: %v\n%s", err, out)
	}
	if _, err := os.Stat(widget); err != nil {
		t.Fatal("vendor crds removed the hand-vendored schema")
	}
}

// A CRD vendored by hand into a module without a lock yet is the hand's from
// the first whole-fleet run on: a missing lock is not an old one.
func TestVendorCRDsLeavesAHandVendoredPackageInAFreshModule(t *testing.T) {
	root, run := twoKustomizations(t)
	writeTree(t, root, map[string]string{"hand/w.yaml": strings.Replace(updateCRD("Widget"), "type: object", "type: object, description: by hand", 1)})
	if _, _, err := crd.Vendor(context.Background(), root, filepath.Join(root, "hand", "w.yaml"), nil); err != nil {
		t.Fatal(err)
	}
	widget := filepath.Join(root, "cue.mod", "gen", "a.io", "widget", "v1", "types_gen.cue")
	want, err := os.ReadFile(widget)
	if err != nil {
		t.Fatal(err)
	}
	if lock, _ := crd.ReadLock(root); lock.Version != 1 {
		t.Fatalf("a lock no whole-fleet run has seen is at version %d", lock.Version)
	}
	out, err := run()
	if err != nil {
		t.Fatalf("vendor crds: %v\n%s", err, out)
	}
	if got, _ := os.ReadFile(widget); !bytes.Equal(got, want) {
		t.Fatal("the first vendor crds rewrote the hand-vendored schema from the fleet's source")
	}
	if out, err := run("--check"); err != nil {
		t.Fatalf("the check fails after: %v\n%s", err, out)
	}
}

// A fleet with no source of CRDs gets no lock file: there is nothing for
// one to record, and the check has nothing to ask for.
func TestVendorCRDsWithoutSourcesWritesNoLock(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"fleet.cue": `package fleet

clusters: "c": {
	name: "c", cloud: "local", region: "none", env: "dev", clusterID: 1
	path: "c", repoURL: "https://github.com/example/fleet", kubernetesVersion: "v1.31.0"
	waves: [{components: [{name: "k"}]}]
}

components: k: {
	name: "k", namespace: "k"
	resources: [{apiVersion: "v1", kind: "ConfigMap", metadata: name: "k"}]
}
`,
	})
	run := vendorCRDsRunner(root)
	for _, args := range [][]string{{"--check"}, {}, {"--check"}} {
		if out, err := run(args...); err != nil {
			t.Fatalf("vendor crds %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(crd.LockFile))); err == nil {
		t.Fatal("a fleet without CRDs got a lock file")
	}
}

// A schema current on disk whose lock entry is gone is recorded again, and
// the check asks for it: a deleted lock does not pass as current.
func TestVendorCRDsRecordsAgainWhatTheLockLost(t *testing.T) {
	root, run := twoKustomizations(t)
	if out, err := run(); err != nil {
		t.Fatalf("vendor crds: %v\n%s", err, out)
	}
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(crd.LockFile))); err != nil {
		t.Fatal(err)
	}
	var cf checkFailed
	if out, err := run("--check"); !errors.As(err, &cf) || !strings.Contains(out, "would record") {
		t.Fatalf("a deleted lock passes the check: %v\n%s", err, out)
	}
	if out, err := run(); err != nil || !strings.Contains(out, "recorded again") {
		t.Fatalf("vendor crds: %v\n%s", err, out)
	}
	if lock, _ := crd.ReadLock(root); len(lock.Schemas) != 2 || lock.FleetSources == "" {
		t.Fatalf("lock after the run: %+v", lock)
	}
	if out, err := run("--check"); err != nil {
		t.Fatalf("the check fails after: %v\n%s", err, out)
	}
}

// A URL the fleet lists, vendored by hand and listed still, loses what the
// fleet knew of its shippers: a run over part of the fleet removes nothing
// until a whole-fleet run has looked again.
func TestVendorCRDsHandVendoringAListedURLMakesPartialRunsCautious(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"crds/u.yaml":        updateCRD("Widget"),
		"crds/c.yaml":        updateCRD("Widget") + updateCRD("Gadget"),
		"fleet.cue": `package fleet

clusters: "c": {
	name: "c", cloud: "local", region: "none", env: "dev", clusterID: 1
	path: "c", repoURL: "https://github.com/example/fleet", kubernetesVersion: "v1.31.0"
	waves: [{components: [{name: "a"}, {name: "k"}]}]
}

components: a: {
	name: "a", namespace: "a"
	crds: ["crds/u.yaml"]
}

components: k: {
	name: "k", namespace: "k"
	kustomizations: [{resources: ["crds/c.yaml"]}]
}
`,
	})
	run := vendorCRDsRunner(root)
	if out, err := run(); err != nil {
		t.Fatalf("vendor crds: %v\n%s", err, out)
	}
	widget := filepath.Join(root, "cue.mod", "gen", "a.io", "widget", "v1", "types_gen.cue")
	if lock, _ := crd.ReadLock(root); lock.Schemas["a.io/widget/v1"].Source != "crds/u.yaml" || len(lock.Schemas["a.io/widget/v1"].Also) != 1 {
		t.Fatalf("widget entry = %+v", lock.Schemas["a.io/widget/v1"])
	}
	if _, _, err := crd.Vendor(context.Background(), root, filepath.Join(root, "crds", "u.yaml"), nil); err != nil {
		t.Fatal(err)
	}
	// The URL stops shipping Widget; a run over a alone cannot know k still does.
	if err := os.WriteFile(filepath.Join(root, "crds", "u.yaml"), []byte(updateCRD("Other")), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run("--instance", "a"); err != nil {
		t.Fatalf("vendor crds --instance a: %v\n%s", err, out)
	}
	if _, err := os.Stat(widget); err != nil {
		t.Fatal("a run over a removed the Widget schema k still ships")
	}
	// The whole-fleet run settles it: k's now.
	if out, err := run(); err != nil {
		t.Fatalf("vendor crds: %v\n%s", err, out)
	}
	if lock, _ := crd.ReadLock(root); lock.Schemas["a.io/widget/v1"].Source != "kustomization crds/c.yaml" {
		t.Fatalf("widget entry after the whole-fleet run = %+v", lock.Schemas["a.io/widget/v1"])
	}
	if out, err := run("--check"); err != nil {
		t.Fatalf("the check fails after: %v\n%s", err, out)
	}
}

// A run over part of the fleet that vendors a new package leaves a lock the
// whole-fleet check accepts.
func TestVendorCRDsFilteredRunLeavesALockTheFullCheckAccepts(t *testing.T) {
	root, run := twoKustomizations(t)
	if out, err := run(); err != nil {
		t.Fatalf("vendor crds: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(root, "crds", "a.yaml"), []byte(updateCRD("Gadget")+updateCRD("Extra")), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run("--instance", "a"); err != nil {
		t.Fatalf("vendor crds --instance a: %v\n%s", err, out)
	}
	if out, err := run("--check"); err != nil {
		t.Fatalf("the whole-fleet check fails after a run over a: %v\n%s", err, out)
	}
}

// A manifest taken off a component's crds list and then vendored by hand is
// the hand's: the next vendor crds does not remove it.
func TestVendorCRDsKeepsAManifestMovedFromACRDSListToTheHand(t *testing.T) {
	root := t.TempDir()
	fleet := func(crds string) string {
		return `package fleet

clusters: "c": {
	name: "c", cloud: "local", region: "none", env: "dev", clusterID: 1
	path: "c", repoURL: "https://github.com/example/fleet", kubernetesVersion: "v1.31.0"
	waves: [{components: [{name: "k"}]}]
}

components: k: {
	name: "k", namespace: "k"
	` + crds + `
}
`
	}
	writeTree(t, root, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"crds/w.yaml":        updateCRD("Widget"),
		"fleet.cue":          fleet(`crds: ["crds/w.yaml"]`),
	})
	run := vendorCRDsRunner(root)
	if out, err := run(); err != nil {
		t.Fatalf("vendor crds: %v\n%s", err, out)
	}
	widget := filepath.Join(root, "cue.mod", "gen", "a.io", "widget", "v1", "types_gen.cue")
	if lock, _ := crd.ReadLock(root); !lock.Schemas["a.io/widget/v1"].Fleet {
		t.Fatal("the listed manifest's package is not marked")
	}
	writeTree(t, root, map[string]string{"fleet.cue": fleet("")})
	if _, _, err := crd.Vendor(context.Background(), root, filepath.Join(root, "crds", "w.yaml"), nil); err != nil {
		t.Fatal(err)
	}
	if out, err := run(); err != nil {
		t.Fatalf("vendor crds: %v\n%s", err, out)
	}
	if _, err := os.Stat(widget); err != nil {
		t.Fatal("vendor crds removed the manifest vendored by hand")
	}
}
