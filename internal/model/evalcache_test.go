package model

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/laecet/rasm/v2/internal/cache"
)

func instancesJSON(t *testing.T, f *Fleet) string {
	t.Helper()
	b, err := json.Marshal(f.Instances)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Parallel evaluators must produce exactly what a single one does.
func TestParallelEvaluationIsDeterministic(t *testing.T) {
	one, err := LoadWith("../../examples/fleet", Options{Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	many, err := LoadWith("../../examples/fleet", Options{Workers: 4})
	if err != nil {
		t.Fatal(err)
	}
	if instancesJSON(t, one) != instancesJSON(t, many) {
		t.Fatal("instances differ between 1 and 4 workers")
	}
	if many.Evaluated != len(many.Instances) || many.Cached != 0 {
		t.Errorf("evaluated=%d cached=%d of %d", many.Evaluated, many.Cached, len(many.Instances))
	}
}

// A second load with the same sources comes entirely from the evaluation
// cache and is byte-identical; a changed source invalidates only what
// depends on it.
func TestEvaluationCache(t *testing.T) {
	store := cache.New(filepath.Join(t.TempDir(), "eval"), false)
	first, err := LoadWith("../../examples/fleet", Options{Cache: store})
	if err != nil {
		t.Fatal(err)
	}
	if first.Cached != 0 || first.Evaluated != len(first.Instances) {
		t.Fatalf("first load: evaluated=%d cached=%d", first.Evaluated, first.Cached)
	}
	second, err := LoadWith("../../examples/fleet", Options{Cache: store})
	if err != nil {
		t.Fatal(err)
	}
	if second.Evaluated != 0 || second.Cached != len(second.Instances) {
		t.Fatalf("second load: evaluated=%d cached=%d", second.Evaluated, second.Cached)
	}
	if instancesJSON(t, first) != instancesJSON(t, second) {
		t.Fatal("cached instances differ from evaluated ones")
	}
	// Chart fields that are not serialised must be restored from the cluster.
	for _, in := range second.Instances {
		for _, c := range in.Charts {
			if c.KubeVersion != in.Cluster.KubernetesVersion {
				t.Fatalf("%s/%s: KubeVersion %q not restored", in.Cluster.Name, in.Instance, c.KubeVersion)
			}
		}
	}

	// Editing one component package re-evaluates its instances only.
	root := writeModule(t, nil)
	store2 := cache.New(filepath.Join(t.TempDir(), "eval"), false)
	if _, err := LoadWith(root, Options{Cache: store2}); err != nil {
		t.Fatal(err)
	}
	if err := appendFile(filepath.Join(root, "components", "app", "more.cue"), "\n// touched\n"); err != nil {
		t.Fatal(err)
	}
	third, err := LoadWith(root, Options{Cache: store2})
	if err != nil {
		t.Fatal(err)
	}
	// app is deployed twice (app-a, app-b); base is untouched.
	if third.Evaluated != 2 || third.Cached != 1 {
		t.Fatalf("after editing app: evaluated=%d cached=%d", third.Evaluated, third.Cached)
	}
}

func TestCachedInstanceWithAMissingPathChartIsEvaluatedAgain(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "charts", "local"), 0o755); err != nil {
		t.Fatal(err)
	}
	inst := Instance{Charts: []Chart{{Name: "remote", Repo: "https://example.com"}, {Name: "local", Path: "charts/local"}}}
	if !localChartsExist(root, inst) {
		t.Fatal("the chart directory exists")
	}
	if err := os.RemoveAll(filepath.Join(root, "charts")); err != nil {
		t.Fatal(err)
	}
	if localChartsExist(root, inst) {
		t.Fatal("a deleted chart directory must invalidate the cached instance")
	}
}

// An edit to an @embed'ed file, which cue/load does not list, invalidates the
// instances of the package embedding it.
func TestEvaluationCacheSeesEmbeddedFiles(t *testing.T) {
	root := writeModule(t, map[string]string{
		"components/app/embed.cue": `@extern(embed)

package fleet

_data: _ @embed(glob=data/*.txt, type=text)

Component: #Component & {
	instance: _
	Resources: ConfigMap: (instance): data: embedded: _data["data/v.txt"]
}
`,
		"components/app/data/v.txt": "one",
	})
	store := cache.New(filepath.Join(t.TempDir(), "eval"), false)
	if _, err := LoadWith(root, Options{Cache: store}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "components", "app", "data", "v.txt"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	again, err := LoadWith(root, Options{Cache: store})
	if err != nil {
		t.Fatal(err)
	}
	if again.Evaluated != 2 || again.Cached != 1 {
		t.Fatalf("after editing the embedded file: evaluated=%d cached=%d", again.Evaluated, again.Cached)
	}
	if !strings.Contains(instancesJSON(t, again), `"embedded":"two"`) {
		t.Fatal("the instances do not carry the edited embedded file")
	}
}

// A cluster without `application` has no root Application, whether its
// instances were evaluated or read back from the cache.
func TestCachedClusterWithoutApplicationHasNoRootApplication(t *testing.T) {
	root := writeModule(t, nil)
	store := cache.New(filepath.Join(t.TempDir(), "eval"), false)
	for _, run := range []string{"evaluated", "cached"} {
		f, err := LoadWith(root, Options{Cache: store})
		if err != nil {
			t.Fatal(err)
		}
		if run == "cached" && f.Cached != len(f.Instances) {
			t.Fatalf("second load was not served from the cache: cached=%d of %d", f.Cached, len(f.Instances))
		}
		for _, i := range f.Instances {
			if i.Cluster.HasRootApplication() {
				t.Fatalf("%s: cluster %s has a root Application: %q", run, i.Cluster.Name, i.Cluster.Application)
			}
		}
	}
	if !(Cluster{Application: []byte(`{}`)}).HasRootApplication() || (Cluster{Application: []byte(`null`)}).HasRootApplication() {
		t.Fatal("HasRootApplication: want true for {}, false for null")
	}
}
