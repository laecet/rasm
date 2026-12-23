package crd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// vendorLocal vendors the cilium CRD from a file inside a new module.
func vendorLocal(t *testing.T) (root, manifest string) {
	t.Helper()
	root = newModule(t)
	data, err := os.ReadFile(ciliumCRD)
	if err != nil {
		t.Fatal(err)
	}
	manifest = filepath.Join(root, "crds", "policy.yaml")
	if err := os.MkdirAll(filepath.Dir(manifest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Vendor(context.Background(), root, manifest, nil); err != nil {
		t.Fatal(err)
	}
	Forget(root)
	return root, manifest
}

func TestRefreshReportsOnlySourcesWhoseSchemasChanged(t *testing.T) {
	root, manifest := vendorLocal(t)
	warn := func(source, skipped string) { t.Errorf("%s: skipped %s", source, skipped) }
	checked, changed, err := Refresh(context.Background(), root, warn)
	if err != nil || checked != 1 || len(changed) != 0 {
		t.Fatalf("unchanged source: checked %d, changed %v, err %v", checked, changed, err)
	}
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(data), "description: ", "description: Edited. ", 1)
	if edited == string(data) {
		t.Fatal("the fixture has no description to edit")
	}
	if err := os.WriteFile(manifest, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	_, changed, err = Refresh(context.Background(), root, warn)
	if err != nil || len(changed) != 1 || len(changed[0].Changed) != 1 || changed[0].Changed[0] != "cilium.io/ciliumclusterwidenetworkpolicy/v2" {
		t.Fatalf("edited source: changed %+v, err %v", changed, err)
	}
}

func TestUnusedKeepsWhatIsUsedOrInTheLock(t *testing.T) {
	root, _ := vendorLocal(t)
	const pkg = "cilium.io/ciliumclusterwidenetworkpolicy/v2"
	if unused, kept, err := Unused(root, nil); err != nil || len(unused) != 0 || kept != 1 {
		t.Fatalf("in the lock: unused %v, kept %d, err %v", unused, kept, err)
	}
	// Out of the lock, as a schema vendored by other means is.
	lock, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	delete(lock.Schemas, pkg)
	if err := lock.Write(root); err != nil {
		t.Fatal(err)
	}
	if unused, kept, err := Unused(root, nil); err != nil || len(unused) != 1 || unused[0] != pkg || kept != 0 {
		t.Fatalf("out of the lock and unused: unused %v, kept %d, err %v", unused, kept, err)
	}
	used := map[string]bool{KindKey("cilium.io/v2", "CiliumClusterwideNetworkPolicy"): true}
	if unused, kept, err := Unused(root, used); err != nil || len(unused) != 0 || kept != 1 {
		t.Fatalf("used by a component: unused %v, kept %d, err %v", unused, kept, err)
	}
}
