package model

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeModule lays out a fleet in the multi-package shape: root package with the
// schema and registry, components as packages, clusters in their own package.
func writeModule(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	base := map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"schema.cue": `package fleet

#Component: {
	name:     _
	instance: _
	layer:    "infra" | "app" | *"infra"
	application: metadata: labels: "example.com/layer": layer
	application: spec: syncPolicy: automated: prune: true
}
`,
		"resources.cue": `package fleet

#Resources: ConfigMap?: [_]: {apiVersion: "v1", kind: "ConfigMap", metadata: {name: string, namespace: string}, data: [string]: string}
`,
		"clusters/clusters.cue": `package clusters

All: [NAME=string]: {name: NAME, waves: [...]}
All: {
	"c1": waves: [
		{components: [{name: "base"}]},
		{components: [
			{name: "app", instance: "app-a", parameters: tenant: "a"},
			{name: "app", instance: "app-b", namespace: "custom-b", parameters: tenant: "b"},
		]},
	]
}
`,
		"platform.cue": `package fleet

import fleet "example.com/fleet/clusters"

clusters: {
	for c in fleet.All {
		(c.name): {
			name:              c.name
			cloud:             "aws"
			region:            "eu-central-1"
			env:               "dev"
			path:              "aws/\(c.name)"
			clusterID:         1
			repoURL:           "https://example.com/repo"
			kubernetesVersion: "v1.36.2"
			waves:             c.waves
		}
	}
}
`,
		"components/base/base.cue": `package fleet

// data.cluster shadows cluster, hence the alias.
Component: #Component & {
	_cluster:         _
	_namespace:       _
	name:             "base"
	defaultNamespace: "kube-system"
	Resources: ConfigMap: "base-cm": {metadata: namespace: _namespace, data: cluster: _cluster.name}
}
`,
		"components/app/app.cue": `package fleet

Component: #Component & {
	instance:   _
	parameters: _
	layer:      "app"
	name:       "app"
	Resources: ConfigMap: (instance): {metadata: namespace: "ns-\(instance)", data: tenant: parameters.tenant}
}
`,
		"components/app/more.cue": `package fleet

// A second file of the same package contributes to the same Component. It
// redeclares what it reads (instance) rather than reaching for the
// package-level Component, which is the unfilled template.
Component: #Component & {
	instance: _
	Resources: ConfigMap: (instance): data: extra: "from-more"
}
`,
	}
	for k, v := range files {
		if v == "" {
			delete(base, k)
		} else {
			base[k] = v
		}
	}
	for rel, body := range base {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

type cm struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
	Data map[string]string `json:"data"`
}

func TestComponentPackagesAndInstances(t *testing.T) {
	f, err := Load(writeModule(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Instances) != 3 {
		t.Fatalf("instances = %d, want 3", len(f.Instances))
	}
	byName := map[string]Instance{}
	for _, i := range f.Instances {
		byName[i.Instance] = i
	}

	base := byName["base"]
	if base.Namespace != "kube-system" || base.SyncWave != 0 || base.Component != "base" {
		t.Errorf("base: ns=%q wave=%d comp=%q", base.Namespace, base.SyncWave, base.Component)
	}
	var c cm
	json.Unmarshal(base.Resources[0], &c)
	if c.Metadata.Namespace != "kube-system" || c.Data["cluster"] != "c1" {
		t.Errorf("base ConfigMap = %+v; want _namespace and cluster resolved", c)
	}

	a, b := byName["app-a"], byName["app-b"]
	if a.Component != "app" || b.Component != "app" {
		t.Errorf("both instances should come from component app: %q %q", a.Component, b.Component)
	}
	if a.Namespace != "app-a" {
		t.Errorf("app-a namespace = %q; want the instance name by default", a.Namespace)
	}
	if b.Namespace != "custom-b" {
		t.Errorf("app-b namespace = %q; want the wave entry's override", b.Namespace)
	}
	if a.SyncWave != 1 || b.SyncWave != 1 {
		t.Errorf("sync waves = %d %d; want 1", a.SyncWave, b.SyncWave)
	}
	json.Unmarshal(b.Resources[0], &c)
	if c.Metadata.Name != "app-b" || c.Data["tenant"] != "b" || c.Data["extra"] != "from-more" {
		t.Errorf("app-b ConfigMap = %+v; want instance key, parameters, and the second file merged", c)
	}

	var app map[string]any
	if err := json.Unmarshal(a.Application, &app); err != nil {
		t.Fatalf("application overrides: %v", err)
	}
	labels := app["metadata"].(map[string]any)["labels"].(map[string]any)
	if labels["example.com/layer"] != "app" {
		t.Errorf("application labels = %v; want the root schema's layer label", labels)
	}
}

func TestDuplicateInstanceIsAnError(t *testing.T) {
	root := writeModule(t, map[string]string{
		"clusters/clusters.cue": `package clusters

All: [NAME=string]: {name: NAME, waves: [...]}
All: "c1": waves: [{components: [{name: "base"}, {name: "base"}]}]
`,
	})
	_, err := Load(root)
	if err == nil || !strings.Contains(err.Error(), `instance "base" is deployed twice`) {
		t.Fatalf("err = %v", err)
	}
}

func TestMissingComponentPackageNamesTheFix(t *testing.T) {
	root := writeModule(t, map[string]string{"components/base/base.cue": ""})
	_, err := Load(root)
	if err == nil || !strings.Contains(err.Error(), `component "components/base"`) || !strings.Contains(err.Error(), "declare `components: \"base\"`") {
		t.Fatalf("err = %v", err)
	}
}

func TestInlineComponentWinsOverDirectory(t *testing.T) {
	root := writeModule(t, map[string]string{
		"platform.cue": `package fleet

import fleet "example.com/fleet/clusters"

clusters: {
	for c in fleet.All {
		(c.name): {
			name: c.name, cloud: "aws", region: "r", env: "dev", path: "aws/\(c.name)", clusterID: 1
			repoURL: "https://example.com/repo", kubernetesVersion: "v1.36.2", waves: c.waves
		}
	}
}

components: base: #Component & {
	name:  "base"
	uncheckedResources: [{apiVersion: "v1", kind: "ConfigMap", metadata: name: "inline"}]
}
`,
	})
	f, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range f.Instances {
		if i.Instance == "base" {
			if !strings.Contains(string(i.Unchecked[0]), `"inline"`) {
				t.Fatalf("base came from the directory, not the inline declaration: %s", i.Unchecked[0])
			}
			return
		}
	}
	t.Fatal("no base instance")
}

func TestEntryPackageBelowModuleRoot(t *testing.T) {
	root := writeModule(t, map[string]string{
		"platform.cue": "",
		"platform/platform.cue": `package platform

import fleet "example.com/fleet/clusters"

clusters: {
	for c in fleet.All {
		(c.name): {
			name: c.name, cloud: "aws", region: "r", env: "dev", path: "aws/\(c.name)", clusterID: 1
			repoURL: "https://example.com/repo", kubernetesVersion: "v1.36.2", waves: c.waves
		}
	}
}
`,
	})
	f, err := Load(filepath.Join(root, "platform"))
	if err != nil {
		t.Fatal(err)
	}
	if f.ModuleRoot != root {
		t.Errorf("module root = %s; want %s", f.ModuleRoot, root)
	}
	if len(f.Instances) != 3 {
		t.Errorf("instances = %d; component dirs should resolve against the module root, not --src", len(f.Instances))
	}
}

// Fields rasm reads are checked on read: an error there fails the render
// instead of quietly taking the fallback. (What is *not* read is left to CUE's
// laziness, which is what lets a json.Marshal-only hidden value
// through; that case does not reduce to a toy.)
func TestErrorInAReadFieldFails(t *testing.T) {
	root := writeModule(t, map[string]string{
		"components/base/base.cue": `package fleet

Component: #Component & {
	name:      "base"
	namespace: "a" & "b"
	uncheckedResources: [{apiVersion: "v1", kind: "ConfigMap", metadata: name: "x"}]
}
`,
	})
	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "namespace") {
		t.Fatalf("a conflict in a field rasm reads must fail: %v", err)
	}
}

// A component that does not unify with #Component may still say `resources`;
// its objects are not dropped in silence.
func TestAComponentSayingResourcesIsAnError(t *testing.T) {
	root := writeModule(t, map[string]string{
		"components/base/base.cue": `package fleet

Component: {
	name: "base"
	resources: [{apiVersion: "v1", kind: "ConfigMap", metadata: name: "x"}]
	uncheckedResources: [{apiVersion: "v1", kind: "ConfigMap", metadata: name: "y"}]
}
`,
	})
	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "uncheckedResources") {
		t.Fatalf("got: %v", err)
	}
}

// An object without a kind is an error, not a document to drop.
func TestAnObjectWithoutAKindIsAnError(t *testing.T) {
	for body, want := range map[string]string{
		`Resources: ConfigMap: x: data: a: "b"`:                         "#Component",
		`uncheckedResources: [{apiVersion: "v1", metadata: name: "x"}]`: "uncheckedResources[0]",
	} {
		root := writeModule(t, map[string]string{
			"components/base/base.cue": "package fleet\n\nComponent: {\n\tname: \"base\"\n\t" + body + "\n}\n",
		})
		if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "has no kind") || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", body, err)
		}
	}
}

func appendFile(path, text string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(text)
	return err
}
