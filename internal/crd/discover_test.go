package crd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBrokenGeneratedPackageIsReportedNotSkipped(t *testing.T) {
	root := newModule(t)
	write := func(rel, body string) {
		p := filepath.Join(root, "cue.mod", "gen", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	schema := "package v1\n\n#Widget: {\n\tapiVersion: \"a.io/v1\"\n\tkind: \"Widget\"\n\tmetadata: name: string\n}\n"
	write("a.io/widget/v1/types_gen.cue", schema)
	write("helpers/broken/broken.cue", "package broken\n\nx: 1 & 2\n")

	Forget(root)
	got, err := Vendored(root)
	if err != nil {
		t.Fatalf("a broken package that is not generated must be skipped: %v", err)
	}
	if len(got) != 1 || got[0].Kind != "Widget" {
		t.Fatalf("schemas = %+v", got)
	}

	write("a.io/widget/v1/template_specs.cue", "package v1\n\n#Widget: kind: \"Gadget\"\n")
	Forget(root)
	_, err = Vendored(root)
	if err == nil || !strings.Contains(err.Error(), "cue.mod/gen/a.io/widget/v1") {
		t.Fatalf("want the overlay's error naming the package, got %v", err)
	}
}
