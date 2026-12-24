package model

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const example = "../../examples/crd-schema"

func TestResourcesRenderFromVendoredSchema(t *testing.T) {
	f, err := Load(example)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Instances) != 1 {
		t.Fatalf("instances = %d, want 1", len(f.Instances))
	}
	if got := f.RegisteredKinds(); len(got) != 1 || got[0] != "CiliumClusterwideNetworkPolicy" {
		t.Fatalf("registered kinds = %v", got)
	}
	inst := f.Instances[0]
	if len(inst.Resources) != 2 {
		t.Fatalf("resources = %d, want 2", len(inst.Resources))
	}
	var names []string
	for _, r := range inst.Resources {
		var m struct {
			APIVersion string `json:"apiVersion"`
			Kind       string `json:"kind"`
			Metadata   struct {
				Name string `json:"name"`
			} `json:"metadata"`
		}
		if err := json.Unmarshal(r, &m); err != nil {
			t.Fatal(err)
		}
		if m.APIVersion != "cilium.io/v2" || m.Kind != "CiliumClusterwideNetworkPolicy" {
			t.Errorf("schema did not fill apiVersion/kind: %s %s", m.APIVersion, m.Kind)
		}
		names = append(names, m.Metadata.Name)
	}
	if strings.Join(names, ",") != "allow-dns,allow-host-to-pod" {
		t.Errorf("names = %v; want label-derived, sorted", names)
	}
}

func TestResourcesRejectWhatTheSchemaRejects(t *testing.T) {
	cases := []struct {
		name, body string
		want       []string
	}{
		{"wrong type",
			`components: "cilium-policies": Resources: CiliumClusterwideNetworkPolicy: "allow-dns": spec: enableDefaultDeny: ingress: "yes"`,
			[]string{"enableDefaultDeny.ingress", "conflicting values"}},
		{"wrong type, nested",
			`components: "cilium-policies": Resources: CiliumClusterwideNetworkPolicy: "allow-dns": spec: egress: [{toPorts: [{ports: [{port: 53}]}]}]`,
			[]string{"port", "conflicting values"}},
		{"unknown field",
			`components: "cilium-policies": Resources: CiliumClusterwideNetworkPolicy: "allow-dns": bogus: true`,
			[]string{`"allow-dns".bogus`, "not allowed"}},
		{"unknown field in metadata",
			`components: "cilium-policies": Resources: CiliumClusterwideNetworkPolicy: "allow-dns": metadata: bogus: true`,
			[]string{"metadata.bogus", "not allowed"}},
		{"unregistered kind",
			`components: "cilium-policies": Resources: Certificate: foo: spec: {}`,
			[]string{`kind "Certificate" has no schema`, "rasm vendor crds", "the kinds with a schema are: CiliumClusterwideNetworkPolicy"}},
		// A dynamic key whose expression is incomplete is not a field: iterating
		// the kind would skip the object and the render would silently lose it.
		{"incomplete object name",
			`components: "cilium-policies": Resources: CiliumClusterwideNetworkPolicy: {_n: string, "\(_n)": spec: {}}`,
			[]string{"Resources.CiliumClusterwideNetworkPolicy", "key value of dynamic field must be concrete"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := copyExample(t)
			if err := os.WriteFile(filepath.Join(dir, "broken.cue"), []byte("package demo\n\n"+tc.body+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := Load(dir)
			if err == nil {
				t.Fatal("Load succeeded; the schema should have rejected it")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q\n  does not mention %q", err, w)
				}
			}
		})
	}
}

// The other examples use `package fleet` and declare resources positionally;
// they must keep loading unchanged.
func TestExistingExamplesLoad(t *testing.T) {
	for _, e := range []string{"bench", "chart-sources"} {
		f, err := Load(filepath.Join("../../examples", e))
		if err != nil {
			t.Errorf("%s: %v", e, err)
			continue
		}
		if len(f.Instances) == 0 {
			t.Errorf("%s: no instances", e)
		}
	}
}

func TestLoadErrorsOnEmptyDir(t *testing.T) {
	dir := t.TempDir()
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "no cue.mod/module.cue") {
		t.Fatalf("err = %v; want a missing-module error", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cue.mod"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cue.mod", "module.cue"), []byte("module: \"example.com/x\"\nlanguage: version: \"v0.15.1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = Load(dir)
	if err == nil || !strings.Contains(err.Error(), "no .cue files") {
		t.Fatalf("err = %v; want a no .cue files error", err)
	}
}

// A default inside an object is concrete enough to render; the incompleteness
// check must not reject it.
func TestResourcesRenderDefaults(t *testing.T) {
	dir := copyExample(t)
	body := "package demo\n\ncomponents: \"cilium-policies\": Resources: CiliumClusterwideNetworkPolicy: \"defaulted\": spec: {endpointSelector: {}, enableDefaultDeny: ingress: bool | *true, ingress: [{fromEntities: [\"host\"]}]}\n"
	if err := os.WriteFile(filepath.Join(dir, "defaulted.cue"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range f.Instances[0].Resources {
		if strings.Contains(string(r), `"defaulted"`) {
			if !strings.Contains(string(r), `"ingress":true`) {
				t.Fatalf("default not rendered: %s", r)
			}
			return
		}
	}
	t.Fatal("the defaulted object was not rendered")
}

// A kind registered under two API groups makes every object a disjunction of
// the two schemas; one naming neither group fails. That failure must be the
// object's own, before the kind-level concreteness check gets to speak.
func TestReachableObjectFailsWithItsOwnError(t *testing.T) {
	dir := copyExample(t)
	gen := filepath.Join(dir, "cue.mod", "gen", "other.io", "ciliumclusterwidenetworkpolicy", "v1")
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}
	schema := "package v1\n\n#CiliumClusterwideNetworkPolicy: {\n\tapiVersion: \"other.io/v1\"\n\tkind: \"CiliumClusterwideNetworkPolicy\"\n\tmetadata: name: string\n\tspec?: {...}\n}\n"
	if err := os.WriteFile(filepath.Join(gen, "types_gen.cue"), []byte(schema), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(dir)
	if err == nil {
		t.Fatal("Load succeeded; the objects name neither API group")
	}
	// Unquoted: the apiVersion path prints the name bare, CUE's marshal error quotes it.
	if !strings.Contains(err.Error(), "allow-dns") {
		t.Fatalf("error %q\n  does not name the object", err)
	}
	if strings.Contains(err.Error(), "key value of dynamic field must be concrete") {
		t.Fatalf("error %q\n  is the kind-level error, not the object's", err)
	}
}
