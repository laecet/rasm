package render

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/laecet/rasm/v2/internal/cache"
)

func writeFile(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestKustomizationResolvesLocalPathsFromTheModuleRoot(t *testing.T) {
	root := t.TempDir()
	cm := func(v string) string {
		return "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cm\ndata:\n  v: " + v + "\n"
	}
	writeFile(t, filepath.Join(root, "kustomization.yml"), "resources: [ignored.yaml]\n")
	writeFile(t, filepath.Join(root, "components", "app", "base", "cm.yaml"), cm("one"))
	writeFile(t, filepath.Join(root, "components", "app", "base", "kustomization.yaml"), "resources: [cm.yaml]\n")
	writeFile(t, filepath.Join(root, "components", "app", "extra.yaml"), "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: app\n")
	store := cache.New(filepath.Join(t.TempDir(), "renders"), false)
	kz := []byte(`{"resources":["components/app/base","components/app/extra.yaml"]}`)

	build := func() string {
		t.Helper()
		out, err := New(nil, t.TempDir(), root, store, false).Kustomize(kz)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := build()
	if !strings.Contains(out, "v: one") || !strings.Contains(out, "kind: Namespace") {
		t.Fatalf("local resources missing:\n%s", out)
	}
	writeFile(t, filepath.Join(root, "components", "app", "base", "cm.yaml"), cm("two"))
	if out := build(); !strings.Contains(out, "v: two") {
		t.Fatalf("the edit was served from cache:\n%s", out)
	}
}

func TestKustomizationReadingNoModuleFileIsCachedOnDisk(t *testing.T) {
	root := t.TempDir()
	store := cache.New(filepath.Join(t.TempDir(), "renders"), false)
	kz := []byte(`{"configMapGenerator":[{"name":"g","literals":["a=b"]}]}`)
	for i := range 2 {
		r := New(nil, t.TempDir(), root, store, false)
		if _, err := r.Kustomize(kz); err != nil {
			t.Fatal(err)
		}
		if got := r.Stats().KustDisk; got != i {
			t.Fatalf("build %d: %d disk hits", i+1, got)
		}
	}
}

func TestRemoteRefRecognisesPinnedAndUnpinnedResources(t *testing.T) {
	for res, want := range map[string]struct {
		ref    string
		remote bool
	}{
		"github.com/kubernetes-sigs/gateway-api//config/crd?ref=v1.6.1&timeout=300":                  {"v1.6.1", true},
		"https://github.com/org/repo//base?ref=main":                                                 {"main", true},
		"git::https://example.com/repo.git//deploy?version=0123456789abcdef0123456789abcdef01234567": {"0123456789abcdef0123456789abcdef01234567", true},
		"github.com/org/repo//base":                                                                  {"", true},
		"https://github.com/org/repo?ref=main":                                                       {"main", true},
		"https://gitlab.com/org/repo":                                                                {"", true},
		"components/app/base":                                                                        {"", false},
		"https://example.com/manifests/configmap.yaml":                                               {"", false},
		"https://raw.githubusercontent.com/org/repo/v1.2.3/install.yaml":                             {"v1.2.3", true},
		"https://raw.githubusercontent.com/org/repo/v1.2.3/deploy/master/rbac.yaml":                  {"v1.2.3", true},
		"https://raw.githubusercontent.com/org/repo/refs/heads/main/install.yaml":                    {"main", true},
		"https://github.com/org/repo/releases/download/v1.2.3/install.yaml":                          {"v1.2.3", true},
		"https://gitlab.example.com/group/sub/repo/-/raw/main/install.yaml":                          {"main", true},
		"https://github.com/org/repo/raw/refs/tags/v1.2.3/install.yaml":                              {"v1.2.3", true},
		"https://github.com/org/repo/raw/refs/heads/main/install.yaml":                               {"main", true},
		"https://bitbucket.org/org/repo/raw/master/install.yaml":                                     {"master", true},
		"https://example.com/main/install.yaml":                                                      {"", false},
		"https://github.com/org/repo.git//deploy?ref=v1":                                             {"v1", true},
		"https://raw.githubusercontent.com/org/repo/main/install.yaml":                               {"main", true},
		"https://github.com/org/repo/releases/latest/download/install.yaml":                          {"latest", true},
	} {
		ref, remote := remoteRef(res)
		if ref != want.ref || remote != want.remote {
			t.Errorf("%s: got %q %v, want %q %v", res, ref, remote, want.ref, want.remote)
		}
	}
}

func TestUnpinnedKustomizeResourceWarnsOnce(t *testing.T) {
	r := New(nil, t.TempDir(), t.TempDir(), nil, true)
	var got []string
	r.Warn = func(msg string) { got = append(got, msg) }
	kz := []byte(`{"resources":["github.com/org/repo//base?ref=main","github.com/org/repo//crd?ref=v1.2.3"]}`)
	r.warnUnpinnedResources(kz)
	r.warnUnpinnedResources(kz)
	if len(got) != 1 || !strings.Contains(got[0], `ref "main"`) {
		t.Fatalf("warnings = %q", got)
	}
}
