package main

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestKeepGoingFinishesTheClustersThatPassed(t *testing.T) {
	root := t.TempDir()
	cluster := func(name string, comps string) string {
		return `clusters: "` + name + `": {
	name: "` + name + `", cloud: "local", region: "none", env: "dev", clusterID: 1
	path: "` + name + `", repoURL: "https://github.com/example/fleet", kubernetesVersion: "v1.31.0"
	waves: [for c in [` + comps + `] {components: [{name: c}]}]
}
`
	}
	writeTree(t, root, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"clusters.cue":       "package fleet\n\n" + cluster("good", `"ok"`) + cluster("bad", `"ok", "broken"`),
		"components.cue": `package fleet

components: {
	ok: {
		name: "ok", namespace: "demo"
		uncheckedResources: [{apiVersion: "v1", kind: "ConfigMap", metadata: {name: "ok", namespace: "demo"}}]
	}
	broken: {
		name: "broken", namespace: "demo"
		charts: [{name: "broken", path: "chart", values: {}}]
	}
}
`,
		"chart/Chart.yaml":                       "apiVersion: v2\nname: broken\nversion: 0.1.0\n",
		"chart/templates/cm.yaml":                `{{ fail "boom" }}` + "\n",
		"deploy/good/components/gone/stale.yaml": "x\n",
		"deploy/bad/components/gone/stale.yaml":  "x\n",
	})
	o := &renderOptions{out: root, concurrency: 2}
	o.src = root
	o.noProgress = true
	o.noCache = true
	o.keepGoing = true
	if err := runRender(o); err == nil {
		t.Fatal("want the broken instance's error")
	}
	if _, err := os.Stat(filepath.Join(root, "deploy/good/components/gone/stale.yaml")); !os.IsNotExist(err) {
		t.Errorf("the cluster that passed was not pruned: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "deploy/bad/components/gone/stale.yaml")); err != nil {
		t.Errorf("the failing cluster's stale file must stay: %v", err)
	}
}
