package crd

import (
	"os"
	"path/filepath"
	"testing"
)

const gen = "../../examples/crd-schema/cue.mod/gen"

func TestParseVendoredSchema(t *testing.T) {
	schemas, err := Parse(gen, "cilium.io/ciliumclusterwidenetworkpolicy/v2/types_gen.cue")
	if err != nil {
		t.Fatal(err)
	}
	if len(schemas) != 1 {
		t.Fatalf("schemas = %+v, want exactly the object type", schemas)
	}
	s := schemas[0]
	want := Schema{
		ImportPath: "cilium.io/ciliumclusterwidenetworkpolicy/v2",
		Package:    "v2",
		Kind:       "CiliumClusterwideNetworkPolicy",
		APIVersion: "cilium.io/v2",
	}
	if s != want {
		t.Fatalf("got %+v\nwant %+v", s, want)
	}
	if s.Alias() != "cilium_io_ciliumclusterwidenetworkpolicy_v2" || s.Definition() != "#CiliumClusterwideNetworkPolicy" {
		t.Errorf("alias %q, definition %q", s.Alias(), s.Definition())
	}
}

func TestSnapshotChanged(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gen")
	before, err := Take(dir)
	if err != nil || len(before) != 0 {
		t.Fatalf("missing dir: %v, %v", before, err)
	}
	p := filepath.Join(dir, "g", "k", "v1", "types_gen.cue")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("package v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	after, err := Take(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := before.Changed(after); len(got) != 1 || got[0] != "g/k/v1/types_gen.cue" {
		t.Fatalf("changed = %v", got)
	}
	if got := after.Changed(after); len(got) != 0 {
		t.Fatalf("unchanged snapshot reported %v", got)
	}
	if err := os.WriteFile(p, []byte("package v1\n\n#K: kind: \"K\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	again, _ := Take(dir)
	if got := after.Changed(again); len(got) != 1 {
		t.Fatalf("rewrite not detected: %v", got)
	}
}
