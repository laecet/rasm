package model

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// examples/crd-schema has a vendored schema and no registry file: rasm
// registers the kind itself.
func TestVendoredKindsAreRegisteredWithoutAFile(t *testing.T) {
	f, err := Load("../../examples/crd-schema")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.RegisteredKinds(); len(got) != 1 || got[0] != "CiliumClusterwideNetworkPolicy" {
		t.Fatalf("registered = %v", got)
	}
	if n := len(f.Instances[0].Resources); n != 2 {
		t.Errorf("resources = %d, want the two policies", n)
	}

	root := t.TempDir()
	copyTree(t, "../../examples/crd-schema", root)
	broken := "package demo\n\ncomponents: \"cilium-policies\": Resources: CiliumClusterwideNetworkPolicy: \"allow-dns\": spec: enableDefaultDeny: ingress: \"yes\"\n"
	if err := os.WriteFile(filepath.Join(root, "broken.cue"), []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = Load(root)
	if err == nil || !strings.Contains(err.Error(), "conflicting values") {
		t.Fatalf("a wrong type must still fail through the generated registry, got: %v", err)
	}
	os.Remove(filepath.Join(root, "broken.cue"))

	// A kind nobody vendored is still an error that names the command.
	unknown := "package demo\n\ncomponents: \"cilium-policies\": Resources: Certificate: \"x\": spec: {}\n"
	os.WriteFile(filepath.Join(root, "unknown.cue"), []byte(unknown), 0o644)
	_, err = Load(root)
	if err == nil || !strings.Contains(err.Error(), "has no schema") || !strings.Contains(err.Error(), "rasm vendor crds") {
		t.Fatalf("got: %v", err)
	}
	os.Remove(filepath.Join(root, "unknown.cue"))

	// A package that pins the kind by hand keeps its entry: the generated
	// registry skips it, so the two never disagree.
	pin := "package demo\n\nimport x \"cilium.io/ciliumclusterwidenetworkpolicy/v2\"\n\n#Resources: CiliumClusterwideNetworkPolicy?: [_]: x.#CiliumClusterwideNetworkPolicy\n"
	os.WriteFile(filepath.Join(root, "resources.cue"), []byte(pin), 0o644)
	if _, err := Load(root); err != nil {
		t.Fatalf("hand registration alongside the generated one: %v", err)
	}
}

// A fleet whose schemas are not vendored yet loads WithoutResources, so the
// command that vendors them can run; with Resources it fails as it should.
func TestWithoutResourcesLoadsAFleetMissingItsSchemas(t *testing.T) {
	root := t.TempDir()
	copyTree(t, "../../examples/crd-schema", root)
	os.RemoveAll(filepath.Join(root, "cue.mod", "gen"))
	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "has no schema") {
		t.Fatalf("without the schema the kind is an error, got: %v", err)
	}
	f, err := LoadWith(root, Options{WithoutResources: true})
	if err != nil {
		t.Fatalf("WithoutResources: %v", err)
	}
	if len(f.Instances) != 1 || len(f.Instances[0].Resources) != 0 {
		t.Errorf("instances = %+v", f.Instances)
	}
}
