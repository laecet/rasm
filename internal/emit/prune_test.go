package emit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/laecet/rasm/v2/internal/model"
)

func touch(t *testing.T, root, rel string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// touchRoot writes a root Application, as RootApplication would, for the
// cluster at clusterPath under the file name given.
func touchRoot(t *testing.T, root, clusterPath, name string) {
	t.Helper()
	app, err := RootApplication(model.Cluster{Name: "any", Path: clusterPath, RepoURL: "https://example.com/repo", Application: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "deploy", clusterPath, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, app, 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(root, rel string) bool {
	_, err := os.Stat(filepath.Join(root, rel))
	return err == nil
}

func TestPruneRemovesOnlyUnwrittenManifestsInTheClusterTree(t *testing.T) {
	out := t.TempDir()
	c1 := "deploy/aws/c1"
	kept := []string{
		c1 + "/components/cilium/kube-system/configmap/cilium-config.yaml",
		c1 + "/applications/cilium.application.gen.yaml",
		c1 + "/c1.gen.yaml",
	}
	stale := []string{
		c1 + "/old-name.gen.yaml",                                  // root Application of the cluster's former name
		c1 + "/components/cilium/kube-system/configmap/old.yaml",   // resource dropped
		c1 + "/components/gone/_cluster_scoped/clusterrole/x.yaml", // instance left the waves
		c1 + "/applications/gone.application.gen.yaml",             // its Application
		c1 + "/components/cilium/cilium.gen.yaml",                  // layout switched single -> split
	}
	untouched := []string{
		c1 + "/bootstrap.yaml",                   // hand-written, beside the root Application
		c1 + "/bootstrap.gen.yaml",               // another generator's, not a root Application
		c1 + "/components/cilium/README.md",      // not a manifest
		c1 + "/components/.hidden/secret.yaml",   // dot directory
		c1 + "/applications/.keep",               // dotfile
		"deploy/aws/c2/components/cilium/x.yaml", // another cluster, not rendered this run
		"deploy/aws/c2/applications/cilium.application.gen.yaml",
	}
	for _, rel := range append(append(append([]string{}, kept...), stale...), untouched...) {
		touch(t, out, rel)
	}
	touchRoot(t, out, "aws/c1", "old-name.gen.yaml")
	written := map[string]bool{}
	for _, rel := range kept {
		written[filepath.Clean(rel)] = true
	}

	removed, err := Prune(out, "aws/c1", written)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != len(stale) {
		t.Errorf("removed %d: %v; want %d", len(removed), removed, len(stale))
	}
	for _, rel := range stale {
		if exists(out, rel) {
			t.Errorf("stale file survived: %s", rel)
		}
	}
	for _, rel := range append(kept, untouched...) {
		if !exists(out, rel) {
			t.Errorf("file removed that should stay: %s", rel)
		}
	}
	if exists(out, c1+"/components/gone") {
		t.Errorf("emptied instance directory should be gone")
	}
	if !exists(out, c1+"/components/cilium/kube-system/configmap") {
		t.Errorf("directory still holding a written file must stay")
	}
}

func TestPruneIsIdempotentAndQuietOnAFreshTree(t *testing.T) {
	out := t.TempDir()
	written := map[string]bool{}
	for _, rel := range []string{"deploy/c/components/a/ns/kind/x.yaml", "deploy/c/applications/a.application.gen.yaml"} {
		touch(t, out, rel)
		written[rel] = true
	}
	for i := 0; i < 2; i++ {
		removed, err := Prune(out, "c", written)
		if err != nil || len(removed) != 0 {
			t.Fatalf("run %d: removed %v err %v", i, removed, err)
		}
	}
	if removed, err := Prune(out, "no-such-cluster", written); err != nil || len(removed) != 0 {
		t.Fatalf("missing tree: removed %v err %v", removed, err)
	}
}

func TestOrphansReportsTreesOfUnknownClusters(t *testing.T) {
	out := t.TempDir()
	touch(t, out, "deploy/aws/eu/dev/known/components/a/x.yaml")
	touch(t, out, "deploy/aws/eu/dev/retired/applications/a.application.gen.yaml")
	touch(t, out, "deploy/aws/eu/dev/retired/components/a/x.yaml")
	touch(t, out, "deploy/notes/README.md") // no components/ or applications/: not a cluster tree
	touch(t, out, "deploy/.git/HEAD")
	got, err := Orphans(out, map[string]bool{"aws/eu/dev/known": true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "aws/eu/dev/retired" {
		t.Errorf("orphans = %v", got)
	}
	if !exists(out, "deploy/aws/eu/dev/retired/components/a/x.yaml") {
		t.Errorf("orphans must only be reported, never removed")
	}
}

func TestStaleListsWithoutRemoving(t *testing.T) {
	out := t.TempDir()
	written := map[string]bool{"deploy/c/components/a/ns/kind/x.yaml": true}
	touch(t, out, "deploy/c/components/a/ns/kind/x.yaml")
	touch(t, out, "deploy/c/components/b/ns/kind/y.yaml")
	touch(t, out, "deploy/c/applications/b.application.gen.yaml")
	stale, err := Stale(out, "c", written)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"deploy/c/applications/b.application.gen.yaml", "deploy/c/components/b/ns/kind/y.yaml"}
	if len(stale) != 2 || stale[0] != want[0] || stale[1] != want[1] {
		t.Errorf("stale = %v, want %v", stale, want)
	}
	for _, rel := range want {
		if !exists(out, rel) {
			t.Errorf("Stale removed %s", rel)
		}
	}
}

func TestPruneRemovesWhatItCanAndReportsTheRest(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	root := t.TempDir()
	locked := "deploy/c/components/a/x.yaml"
	free := "deploy/c/components/b/y.yaml"
	touch(t, root, locked)
	touch(t, root, free)
	dir := filepath.Join(root, "deploy/c/components/a")
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })

	removed, err := Prune(root, "c", map[string]bool{})
	if err == nil || !strings.Contains(err.Error(), "x.yaml") {
		t.Fatalf("want the locked file's error, got %v", err)
	}
	if len(removed) != 1 || removed[0] != free || exists(root, free) {
		t.Fatalf("removed %v; the free file must go even though another failed", removed)
	}
}

// The output root and a cluster's path may hold characters a glob would
// read as a pattern.
func TestStaleRootApplicationUnderAPathWithGlobCharacters(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out[1]")
	touchRoot(t, out, "eu/[shared", "old.gen.yaml")
	touchRoot(t, out, "eu/[shared", "c1.gen.yaml")
	written := map[string]bool{filepath.Clean("deploy/eu/[shared/c1.gen.yaml"): true}
	stale, err := Stale(out, "eu/[shared", written)
	if err != nil || len(stale) != 1 || stale[0] != "deploy/eu/[shared/old.gen.yaml" {
		t.Fatalf("stale = %v, err = %v", stale, err)
	}
}
