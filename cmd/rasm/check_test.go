package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderCheckFailsWithItsOwnWording(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"fleet.cue": `package fleet

clusters: demo: {
	name: "demo", cloud: "local", region: "none", env: "dev", clusterID: 1
	path: "demo", repoURL: "https://github.com/example/fleet", kubernetesVersion: "v1.31.0"
	waves: [{components: [{name: "ok"}]}]
}
components: ok: {
	name: "ok", namespace: "demo"
	uncheckedResources: [{apiVersion: "v1", kind: "ConfigMap", metadata: {name: "ok", namespace: "demo"}}]
}
`,
	})
	o := &renderOptions{out: root, concurrency: 1}
	o.src, o.noProgress, o.noCache = root, true, true
	if err := runRender(o); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "deploy", "demo", "components", "ok", "stale.yaml"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	o.check = true
	err := runRender(o)
	var cf checkFailed
	if !errors.As(err, &cf) || !strings.HasPrefix(err.Error(), "deploy/ is out of date") {
		t.Fatalf("want a check failure about deploy/, got %T %v", err, err)
	}
}

// A render served from the evaluation cache writes what a cold one does: a
// cluster without `application` gets no root Application either way.
func TestRenderFromAWarmCacheMatchesAColdOne(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"fleet.cue": `package fleet

clusters: demo: {
	name: "demo", cloud: "local", region: "none", env: "dev", clusterID: 1
	path: "demo", repoURL: "https://github.com/example/fleet", kubernetesVersion: "v1.31.0"
	waves: [{components: [{name: "ok"}]}]
}
components: ok: {
	name: "ok", namespace: "demo"
	uncheckedResources: [{apiVersion: "v1", kind: "ConfigMap", metadata: {name: "ok", namespace: "demo"}}]
}
`,
	})
	o := &renderOptions{out: root, concurrency: 1}
	o.src, o.noProgress = root, true
	if err := runRender(o); err != nil {
		t.Fatal(err)
	}
	o.check = true
	if err := runRender(o); err != nil {
		t.Fatalf("the cached render differs from the cold one: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "deploy", "demo", "demo.gen.yaml")); err == nil {
		t.Fatal("a root Application was written for a cluster that declares none")
	}
}

func TestRenderRejectsAConcurrencyBelowOne(t *testing.T) {
	for _, n := range []int{0, -1} {
		o := &renderOptions{out: t.TempDir(), concurrency: n}
		err := runRender(o)
		if err == nil || !strings.Contains(err.Error(), "--concurrency must be at least 1") {
			t.Errorf("--concurrency %d: err = %v", n, err)
		}
	}
}

func TestWatchRejectsAConcurrencyBelowOneBeforeWatching(t *testing.T) {
	o := &renderOptions{out: t.TempDir(), concurrency: 0}
	o.src = t.TempDir()
	if err := runWatch(o); err == nil || !strings.Contains(err.Error(), "--concurrency must be at least 1") {
		t.Fatalf("err = %v", err)
	}
}

// Without a user cache directory rasm caches nothing and still renders:
// never into a fixed path in the shared temp directory, or a relative one.
func TestRenderWithoutAUserCacheDirectory(t *testing.T) {
	prev := userCacheDir
	userCacheDir = func() (string, error) { return "", errors.New("$HOME is not defined") }
	t.Cleanup(func() { userCacheDir = prev })
	if _, ok := cacheRoot(); ok {
		t.Fatal("cacheRoot reports a directory")
	}
	if _, err := mustCacheRoot(); err == nil {
		t.Fatal("the cache commands have a directory to act on")
	}
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"fleet.cue": `package fleet

clusters: demo: {
	name: "demo", cloud: "local", region: "none", env: "dev", clusterID: 1
	path: "demo", repoURL: "https://github.com/example/fleet", kubernetesVersion: "v1.31.0"
	waves: [{components: [{name: "ok"}]}]
}
components: ok: {
	name: "ok", namespace: "demo"
	uncheckedResources: [{apiVersion: "v1", kind: "ConfigMap", metadata: {name: "ok", namespace: "demo"}}]
}
`,
	})
	t.Chdir(t.TempDir()) // a relative cache path would land here
	o := &renderOptions{out: root, concurrency: 1}
	o.src, o.noProgress = root, true
	if err := runRender(o); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir("."); len(left) != 0 {
		t.Fatalf("the render wrote %d entries into the working directory", len(left))
	}
}
