package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVendorCRDsFailsAChartWithOnlyMalformedCRDs(t *testing.T) {
	root := t.TempDir()
	for rel, body := range map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"fleet.cue": `package fleet

clusters: demo: {
	name: "demo", cloud: "local", region: "none", env: "dev", clusterID: 1
	path: "demo", repoURL: "https://github.com/example/fleet", kubernetesVersion: "v1.31.0"
	waves: [{components: [{name: "op"}]}]
}
components: op: {
	name: "op", namespace: "demo"
	charts: [{name: "op", path: "chart", values: {}}]
}
`,
		"chart/Chart.yaml":         "apiVersion: v2\nname: op\nversion: 0.1.0\n",
		"chart/templates/crd.yaml": "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata:\n  name: broken.example.com\nspec:\n  names: {}\n",
	} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := vendorCRDsCmd()
	c.SetOut(io.Discard)
	c.SetErr(io.Discard)
	c.SetArgs([]string{"--src", root, "--no-progress", "--no-cache"})
	err := c.Execute()
	if err == nil || !strings.Contains(err.Error(), "no usable CustomResourceDefinition") {
		t.Fatalf("want the source to fail, got %v", err)
	}
}
