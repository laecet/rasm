package model

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKeepGoingReportsEveryFailingInstance(t *testing.T) {
	root := t.TempDir()
	copyTree(t, "../../examples/fleet", root)
	// Fails per instance (Resources are evaluated per fill), for every
	// podinfo instance but the canary.
	broken := "package fleet\n\nComponent: {\n\tnamespace: _\n\tResources: ConfigMap: check: data: ns: namespace & =~\"canary$\"\n}\n"
	if err := os.WriteFile(filepath.Join(root, "components", "podinfo", "broken.cue"), []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := LoadWith(root, Options{Workers: 1})
	if err == nil {
		t.Fatal("want an error")
	}
	var many Errors
	if errors.As(err, &many) {
		t.Fatalf("without KeepGoing the first error alone is returned, got %d", len(many))
	}

	_, err = LoadWith(root, Options{Workers: 2, KeepGoing: true})
	if !errors.As(err, &many) {
		t.Fatalf("with KeepGoing want Errors, got %T: %v", err, err)
	}
	if len(many) < 3 {
		t.Fatalf("want at least the three podinfo instances to fail, got %d:\n%v", len(many), err)
	}
	msg := err.Error()
	for _, want := range []string{"instances failed", "aws-eu-dev/podinfo", "aws-eu-prod/podinfo", "gcp-eu-dev/podinfo"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}
}
