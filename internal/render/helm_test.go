package render

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/laecet/rasm/v2/internal/cache"
	"github.com/laecet/rasm/v2/internal/model"
)

func writeChart(t *testing.T, dir, data string) {
	t.Helper()
	files := map[string]string{
		"Chart.yaml":        "apiVersion: v2\nname: local\nversion: 0.1.0\n",
		"templates/cm.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cm\ndata:\n  v: " + data + "\n",
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEditedPathChartIsNotServedFromCache(t *testing.T) {
	root := t.TempDir()
	writeChart(t, filepath.Join(root, "charts", "local"), "one")
	store := cache.New(filepath.Join(t.TempDir(), "renders"), false)
	c := model.Chart{Name: "local", Path: "charts/local", Release: "local", Namespace: "default", Values: []byte("{}"), KubeVersion: "1.33.0"}

	render := func() string {
		t.Helper()
		r := New(nil, t.TempDir(), root, store, false)
		out, err := r.Helm(c)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := render(); !strings.Contains(out, "v: one") {
		t.Fatalf("first render:\n%s", out)
	}
	writeChart(t, filepath.Join(root, "charts", "local"), "two")
	if out := render(); !strings.Contains(out, "v: two") {
		t.Fatalf("the edit was served from cache:\n%s", out)
	}
}

func TestRepoEntryMatchesHelmRepoAddByURL(t *testing.T) {
	repos := filepath.Join(t.TempDir(), "repositories.yaml")
	os.WriteFile(repos, []byte(`repositories:
- name: private
  url: https://charts.example.com/stable/
  username: helm-user
  password: helm-pass
  caFile: /etc/ca.pem
`), 0o600)
	e := repoEntry(repos, "https://charts.example.com/stable")
	if e == nil || e.Username != "helm-user" || e.Password != "helm-pass" || e.CAFile != "/etc/ca.pem" {
		t.Errorf("want the helm repo add entry, got %+v", e)
	}
	if e := repoEntry(repos, "https://public.example.com"); e != nil {
		t.Errorf("an unknown repository has no entry, got %+v", e)
	}
	if e := repoEntry(filepath.Join(t.TempDir(), "missing.yaml"), "https://charts.example.com"); e != nil {
		t.Errorf("a missing repositories file is no entry either, got %+v", e)
	}
}

// A chart's kustomization applies to the rendered chart alone, changes the
// render key, and reads a patch file from the module root like a
// kustomization does.
func TestChartKustomizationBuildsOverTheRenderedChart(t *testing.T) {
	root := t.TempDir()
	writeChart(t, filepath.Join(root, "charts", "local"), "one")
	if err := os.WriteFile(filepath.Join(root, "annotate.yaml"), []byte("- op: add\n  path: /metadata/labels\n  value: {tier: patched}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := cache.New(filepath.Join(t.TempDir(), "renders"), false)
	plain := model.Chart{Name: "local", Path: "charts/local", Release: "local", Namespace: "default", Values: []byte("{}"), KubeVersion: "1.33.0"}
	inline := plain
	inline.Kustomize = []byte(`{"patches":[{"target":{"kind":"ConfigMap","name":"cm"},"patch":"- op: add\n  path: /metadata/annotations\n  value: {argocd.argoproj.io/hook: Sync}\n"}]}`)
	fromFile := plain
	fromFile.Kustomize = []byte(`{"patches":[{"target":{"kind":"ConfigMap","name":"cm"},"path":"annotate.yaml"}]}`)

	r := New(nil, t.TempDir(), root, store, false)
	render := func(c model.Chart) string {
		t.Helper()
		out, err := r.Helm(c)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := render(plain); strings.Contains(out, "argocd.argoproj.io/hook") {
		t.Fatalf("the plain chart carries the patch:\n%s", out)
	}
	if out := render(inline); !strings.Contains(out, "argocd.argoproj.io/hook: Sync") || !strings.Contains(out, "v: one") {
		t.Fatalf("the inline patch did not apply over the chart:\n%s", out)
	}
	if out := render(fromFile); !strings.Contains(out, "tier: patched") {
		t.Fatalf("the patch file was not read from the module root:\n%s", out)
	}
	if s := r.Stats(); s.HelmRendered != 3 {
		t.Fatalf("three distinct renders expected, got %+v", s)
	}
	// The inline build is kept on disk; the one that read a module file is not.
	for _, tc := range []struct {
		c    model.Chart
		kept bool
	}{{inline, true}, {fromFile, false}} {
		k, err := r.helmKey(tc.c)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := store.Get(k); ok != tc.kept {
			t.Errorf("kustomize %s: on disk = %v, want %v", tc.c.Kustomize, ok, tc.kept)
		}
	}
}

func TestChartKustomizationTransformersApply(t *testing.T) {
	root := t.TempDir()
	writeChart(t, filepath.Join(root, "charts", "local"), "one")
	c := model.Chart{Name: "local", Path: "charts/local", Release: "local", Namespace: "default", Values: []byte("{}"), KubeVersion: "1.33.0",
		Kustomize: []byte(`{"namePrefix":"x-"}`)}
	r := New(nil, t.TempDir(), root, cache.New(filepath.Join(t.TempDir(), "renders"), false), false)
	out, err := r.Helm(c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "name: x-cm") {
		t.Fatalf("namePrefix did not apply:\n%s", out)
	}
}

func TestDisabledSubchartDoesNotLeakIntoLaterRenders(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"Chart.yaml":                   "apiVersion: v2\nname: parent\nversion: 0.1.0\ndependencies:\n- name: sub\n  version: 0.1.0\n  condition: sub.enabled\n",
		"templates/cm.yaml":            "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: parent\n",
		"charts/sub/Chart.yaml":        "apiVersion: v2\nname: sub\nversion: 0.1.0\n",
		"charts/sub/templates/cm.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: sub\n",
	}
	for name, body := range files {
		p := filepath.Join(root, "charts", "parent", name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := New(nil, t.TempDir(), root, cache.New(filepath.Join(t.TempDir(), "renders"), false), false)
	c := model.Chart{Name: "parent", Path: "charts/parent", Release: "parent", Namespace: "default", KubeVersion: "1.33.0"}

	c.Values = []byte(`{"sub":{"enabled":false}}`)
	off, err := r.Helm(c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(off, "name: sub") {
		t.Fatalf("disabled subchart rendered:\n%s", off)
	}
	c.Values = []byte(`{"sub":{"enabled":true}}`)
	on, err := r.Helm(c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(on, "name: sub") {
		t.Fatalf("enabled subchart missing after a render that disabled it:\n%s", on)
	}
}

// With no chart directory a download fails; it never lands in the working
// directory.
func TestFetchURLNeedsAChartDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	r := New(nil, "", t.TempDir(), nil, true)
	_, err := r.Helm(model.Chart{Name: "x", URL: "https://example.invalid/x.tgz", Release: "x", Namespace: "default", KubeVersion: "1.33.0"})
	if err == nil || !strings.Contains(err.Error(), "no directory to download charts to") {
		t.Fatalf("err = %v", err)
	}
	if left, _ := os.ReadDir("."); len(left) != 0 {
		t.Fatalf("%d entries were written to the working directory", len(left))
	}
}

func TestSweepPartialRemovesOnlyOldLeftovers(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-48 * time.Hour)
	for name, aged := range map[string]bool{".url-abc.tgz.tmp-1": true, ".pull-9": true, ".url-new.tgz.tmp-2": false, "url-abc.tgz": true, ".keep": true} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if aged {
			os.Chtimes(p, old, old)
		}
	}
	sweepPartial(dir, 24*time.Hour)
	left, _ := os.ReadDir(dir)
	var names []string
	for _, e := range left {
		names = append(names, e.Name())
	}
	if got := strings.Join(names, " "); got != ".keep .url-new.tgz.tmp-2 url-abc.tgz" {
		t.Errorf("left = %q", got)
	}
}
