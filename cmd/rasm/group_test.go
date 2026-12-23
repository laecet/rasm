package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/laecet/rasm/internal/model"
)

func groupedFixture() []model.Instance {
	dev := model.Cluster{Name: "aws-eu-dev", Path: "aws/eu-central-1/dev/aws-eu-dev"}
	return []model.Instance{
		{Cluster: dev, Component: "amplify", Instance: "amplify", Namespace: "amplify", SyncWave: 1},
		{Cluster: dev, Component: "app", Instance: "amplify", Group: "tenants", Namespace: "tenant-amplify", SyncWave: 2},
		{Cluster: dev, Component: "app", Instance: "test", Group: "tenants", Namespace: "tenant-test", SyncWave: 2},
	}
}

func TestInstanceFlagSelectsBySlug(t *testing.T) {
	insts := groupedFixture()
	matching := func(sel string) []string {
		o := fleetOptions{instance: sel}
		var got []string
		for _, i := range insts {
			if o.keeps(i, nil) {
				got = append(got, i.Slug())
			}
		}
		return got
	}
	if got := matching("amplify"); strings.Join(got, " ") != "amplify tenants/amplify" {
		t.Errorf("--instance amplify: %v; want both, the bare name is ambiguous on purpose", got)
	}
	if got := matching("tenants/amplify"); strings.Join(got, " ") != "tenants/amplify" {
		t.Errorf("--instance tenants/amplify: %v", got)
	}
}

func TestLocateResolvesGroupedPaths(t *testing.T) {
	insts := groupedFixture()
	base := "deploy/aws/eu-central-1/dev/aws-eu-dev/"
	for _, tc := range []struct{ path, instance, kind, resource string }{
		{base + "applications/tenants.application.gen.yaml", "tenants", "group-application", ""},
		{base + "applications/tenants/amplify.application.gen.yaml", "tenants/amplify", "application", ""},
		{base + "applications/amplify.application.gen.yaml", "amplify", "application", ""},
		{base + "components/tenants/test", "tenants/test", "directory", ""},
		{base + "components/tenants/test/test.gen.yaml", "tenants/test", "bundle", ""},
		{base + "components/tenants/test/kustomization.yaml", "tenants/test", "kustomization", ""},
		{base + "components/tenants/test/tenant-test-web/Deployment.apps.yaml", "tenants/test", "resource", "tenant-test-web/Deployment.apps.yaml"},
		{base + "components/amplify/amplify-api/Deployment.apps.yaml", "amplify", "resource", "amplify-api/Deployment.apps.yaml"},
	} {
		ref, err := locate(tc.path, insts)
		if err != nil {
			t.Errorf("%s: %v", tc.path, err)
			continue
		}
		if ref.instance != tc.instance || string(ref.kind) != tc.kind || ref.resource != tc.resource {
			t.Errorf("%s: got %s %s %q", tc.path, ref.instance, ref.kind, ref.resource)
		}
	}
}

func TestRenderWritesGroupApplicationsAndKeepsThem(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"fleet.cue": `package fleet

clusters: "c": {
	name: "c", cloud: "local", region: "none", env: "dev", clusterID: 1
	path: "c", repoURL: "https://github.com/example/fleet", kubernetesVersion: "v1.31.0"
	application: metadata: labels: tier: "dev"
	waves: [
		{components: [{name: "base"}]},
		{components: [{name: "app", instance: "a", group: "tenants"}]},
		{components: [{name: "app", instance: "b", group: "tenants"}]},
	]
}

components: base: {
	name:      "base"
	namespace: "base"
	resources: [{apiVersion: "v1", kind: "ConfigMap", metadata: {name: "base", namespace: "base"}}]
}

components: app: {
	instance: _
	name:     "app"
	namespace: "ns-\(instance)"
	application: metadata: name: "tenant-\(instance)"
	resources: [{apiVersion: "v1", kind: "ConfigMap", metadata: {name: instance, namespace: "ns-\(instance)"}}]
}
`,
	})
	o := &renderOptions{out: root, concurrency: 2}
	o.src = root
	o.noProgress = true
	o.noCache = true
	if err := runRender(o); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{
		"deploy/c/applications/tenants.application.gen.yaml",
		"deploy/c/applications/tenants/a.application.gen.yaml",
		"deploy/c/applications/tenants/b.application.gen.yaml",
		"deploy/c/applications/base.application.gen.yaml",
		"deploy/c/components/tenants/a/ns-a/a/ConfigMap.yaml",
		"deploy/c/components/base/base/base/ConfigMap.yaml",
		"deploy/c/c.gen.yaml",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			t.Errorf("%s: %v", rel, err)
		}
	}
	group, _ := os.ReadFile(filepath.Join(root, "deploy/c/applications/tenants.application.gen.yaml"))
	for _, want := range []string{"name: tenants\n", "sync-wave: \"1\"", "path: deploy/c/applications/tenants\n", "tier: dev"} {
		if !strings.Contains(string(group), want) {
			t.Errorf("group Application lacks %q:\n%s", want, group)
		}
	}
	check := &renderOptions{out: root, concurrency: 2}
	check.src = root
	check.noProgress = true
	check.noCache = true
	check.check = true
	if err := runRender(check); err != nil {
		t.Fatalf("a second render must find nothing to change or prune: %v", err)
	}

	one := &renderOptions{out: root, concurrency: 2}
	one.src = root
	one.noProgress = true
	one.noCache = true
	one.instance = "tenants/b"
	if err := runRender(one); err != nil {
		t.Fatal(err)
	}
	group, _ = os.ReadFile(filepath.Join(root, "deploy/c/applications/tenants.application.gen.yaml"))
	if !strings.Contains(string(group), "sync-wave: \"1\"") {
		t.Errorf("a --instance render of the wave-2 member moved the group off wave 1:\n%s", group)
	}
}
