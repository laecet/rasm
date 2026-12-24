package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/laecet/rasm/v2/internal/crd"
)

func updateCRD(kind string) string {
	lower := strings.ToLower(kind)
	return fmt.Sprintf(`---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: %ss.a.io}
spec:
  group: a.io
  names: {kind: %s, plural: %ss, singular: %s}
  scope: Namespaced
  versions: [{name: v1, served: true, storage: true, schema: {openAPIV3Schema: {type: object}}}]
`, lower, kind, lower, lower)
}

// When upstream drops a kind a source was vendored with, update removes its
// package and keeps the rest, and the check that failed passes afterwards.
func TestVendorUpdateRemovesAKindUpstreamDropped(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"crds/all.yaml":      updateCRD("Widget") + updateCRD("Gadget"),
	})
	manifest := filepath.Join(root, "crds", "all.yaml")
	if _, _, err := crd.Vendor(context.Background(), root, manifest, []string{"Widget", "Gadget"}); err != nil {
		t.Fatal(err)
	}
	update := func(args ...string) (string, error) {
		c := vendorUpdateCmd()
		var out bytes.Buffer
		c.SetOut(&out)
		c.SetErr(&out)
		c.SetArgs(append([]string{"--src", root}, args...))
		err := c.Execute()
		return out.String(), err
	}
	if out, err := update("--check"); err != nil {
		t.Fatalf("nothing changed upstream: %v\n%s", err, out)
	}
	if err := os.WriteFile(manifest, []byte(updateCRD("Gadget")), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := update("--check")
	var cf checkFailed
	if !errors.As(err, &cf) || !strings.Contains(out, "a.io/widget/v1") {
		t.Fatalf("Widget is gone upstream: err %v\n%s", err, out)
	}
	if out, err := update("--yes"); err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, "cue.mod", "gen", "a.io", "widget", "v1", "types_gen.cue")); err == nil {
		t.Error("the dropped kind's schema is still there")
	}
	lock, err := crd.ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := lock.Schemas["a.io/widget/v1"]; ok || len(lock.Schemas) != 1 {
		t.Errorf("lock = %v; want only the Gadget package", lock.Schemas)
	}
	if out, err := update("--check"); err != nil {
		t.Fatalf("after the update the check still fails: %v\n%s", err, out)
	}
}

func vendorModule(t *testing.T, manifest string) (root, file string, update func(args ...string) (string, error)) {
	t.Helper()
	root = t.TempDir()
	writeTree(t, root, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"crds/all.yaml":      manifest,
	})
	file = filepath.Join(root, "crds", "all.yaml")
	return root, file, func(args ...string) (string, error) {
		c := vendorUpdateCmd()
		var out bytes.Buffer
		c.SetOut(&out)
		c.SetErr(&out)
		c.SetArgs(append([]string{"--src", root}, args...))
		err := c.Execute()
		return out.String(), err
	}
}

// A source vendored whole loses a kind upstream like a filtered one does.
func TestVendorUpdateRemovesAKindDroppedFromAnUnfilteredSource(t *testing.T) {
	root, file, update := vendorModule(t, updateCRD("Widget")+updateCRD("Gadget"))
	if _, _, err := crd.Vendor(context.Background(), root, file, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(updateCRD("Gadget")), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := update("--check")
	var cf checkFailed
	if !errors.As(err, &cf) || !strings.Contains(out, "a.io/widget/v1") || !strings.Contains(out, "no longer ships Widget") || strings.Contains(out, "Gadget") {
		t.Fatalf("Widget is gone upstream: err %v\n%s", err, out)
	}
	if out, err := update("--yes"); err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	lock, err := crd.ReadLock(root)
	if err != nil || len(lock.Schemas) != 1 {
		t.Fatalf("lock = %v, err %v; want only the Gadget package", lock.Schemas, err)
	}
	if out, err := update("--check"); err != nil {
		t.Fatalf("after the update the check still fails: %v\n%s", err, out)
	}
}

// A package new upstream that two --kind filters of one source both name is
// reported and written once.
func TestVendorUpdateListsANewPackageOnce(t *testing.T) {
	v2 := strings.Replace(updateCRD("Widget"), "versions: [", "versions: [{name: v2, served: true, storage: false, schema: {openAPIV3Schema: {type: object}}}, ", 1)
	root, file, update := vendorModule(t, updateCRD("Widget")+updateCRD("Gadget"))
	if _, _, err := crd.Vendor(context.Background(), root, file, []string{"Gadget"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := crd.Vendor(context.Background(), root, file, []string{"Widget"}); err != nil {
		t.Fatal(err)
	}
	// Gadget's package now says --kind Gadget, Widget's --kind Widget; a
	// third filter naming both is what a re-vendor with both leaves on one.
	if _, _, err := crd.Vendor(context.Background(), root, file, []string{"Widget", "Gadget"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := crd.Vendor(context.Background(), root, file, []string{"Widget"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(v2+updateCRD("Gadget")), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _ := update("--check")
	if n := strings.Count(out, "a.io/widget/v2"); n != 1 {
		t.Fatalf("the new package is listed %d times:\n%s", n, out)
	}
}
