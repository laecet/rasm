package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"sigs.k8s.io/kustomize/api/krusty"
	"sigs.k8s.io/kustomize/kyaml/filesys"
)

func TestRenderWritesAKustomizationArgoCDCanBuild(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"fleet.cue": `package fleet

clusters: "c": {
	name: "c", cloud: "local", region: "none", env: "dev", clusterID: 1
	path: "c", repoURL: "https://github.com/example/fleet", kubernetesVersion: "v1.31.0"
	waves: [{components: [{name: "split"}, {name: "single"}, {name: "plain"}, {name: "app", instance: "a", group: "tenants"}]}]
}

components: split: {
	name:              "split"
	namespace:         "split"
	applicationSource: "kustomize"
	resources: [
		{apiVersion: "apps/v1", kind: "Deployment", metadata: {name: "web", namespace: "split"}, spec: template: spec: containers: [{name: "web", image: "example.com/web:1.0.0"}]},
		{apiVersion: "v1", kind: "ConfigMap", metadata: {name: "web", namespace: "split"}},
		{apiVersion: "v1", kind: "Namespace", metadata: name: "split"},
	]
}

components: single: {
	name:              "single"
	namespace:         "single"
	manifestLayout:    "single"
	applicationSource: "kustomize"
	resources: [{apiVersion: "v1", kind: "ConfigMap", metadata: {name: "one", namespace: "single"}}]
}

components: plain: {
	name:      "plain"
	namespace: "plain"
	resources: [{apiVersion: "v1", kind: "ConfigMap", metadata: {name: "p", namespace: "plain"}}]
}

components: app: {
	instance:          _
	name:              "app"
	namespace:         "ns-\(instance)"
	applicationSource: "kustomize"
	resources: [{apiVersion: "v1", kind: "ConfigMap", metadata: {name: instance, namespace: "ns-\(instance)"}}]
}
`,
	})
	render := func(check bool) error {
		o := &renderOptions{out: root, concurrency: 2}
		o.src = root
		o.noProgress = true
		o.noCache = true
		o.check = check
		return runRender(o)
	}
	if err := render(false); err != nil {
		t.Fatal(err)
	}
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	want := "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n" +
		"- _cluster_scoped/split/Namespace.yaml\n" +
		"- split/web/ConfigMap.yaml\n" +
		"- split/web/Deployment.apps.yaml\n"
	if got := read("deploy/c/components/split/kustomization.yaml"); got != want {
		t.Errorf("split kustomization:\n%s\nwant:\n%s", got, want)
	}
	if got := read("deploy/c/components/single/kustomization.yaml"); !strings.Contains(got, "resources:\n- single.gen.yaml\n") {
		t.Errorf("single kustomization lists the bundle only:\n%s", got)
	}
	if got := read("deploy/c/components/tenants/a/kustomization.yaml"); !strings.Contains(got, "- ns-a/a/ConfigMap.yaml\n") {
		t.Errorf("grouped instance kustomization:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(root, "deploy/c/components/plain/kustomization.yaml")); !os.IsNotExist(err) {
		t.Errorf("a directory instance must not get a kustomization: %v", err)
	}

	for _, app := range []string{"split", "single", "tenants/a"} {
		if got := read("deploy/c/applications/" + app + ".application.gen.yaml"); strings.Contains(got, "directory:") {
			t.Errorf("%s: a Kustomize source must not also be a directory source:\n%s", app, got)
		}
	}
	if got := read("deploy/c/applications/plain.application.gen.yaml"); !strings.Contains(got, "recurse: true") {
		t.Errorf("plain: directory source lost recurse:\n%s", got)
	}

	res, err := krusty.MakeKustomizer(krusty.MakeDefaultOptions()).Run(filesys.MakeFsOnDisk(), filepath.Join(root, "deploy/c/components/split"))
	if err != nil {
		t.Fatalf("kustomize build of the split instance: %v", err)
	}
	var ids []string
	for _, r := range res.Resources() {
		ids = append(ids, r.GetKind()+"/"+r.GetName())
	}
	sort.Strings(ids)
	if got := strings.Join(ids, " "); got != "ConfigMap/web Deployment/web Namespace/split" {
		t.Errorf("kustomize build = %s", got)
	}

	if err := render(true); err != nil {
		t.Fatalf("a second render must find nothing to change or prune: %v", err)
	}
}
