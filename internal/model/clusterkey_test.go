package model

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestClusterKeyMayDifferFromName(t *testing.T) {
	root := t.TempDir()
	copyTree(t, "../../examples/fleet", root)
	replaceInFile(t, filepath.Join(root, "platform.cue"), "\t\t(c.name): {", "\t\t(\"k-\" + c.name): {")

	for _, workers := range []int{1, 3} {
		f, err := LoadWith(root, Options{Workers: workers})
		if err != nil {
			t.Fatalf("workers=%d: %v", workers, err)
		}
		got := map[string]int{}
		for _, in := range f.Instances {
			got[in.Cluster.Name]++
		}
		if got["aws-eu-dev"] != 4 || got["aws-eu-prod"] != 3 || got["gcp-eu-dev"] != 3 {
			t.Fatalf("workers=%d: instances per cluster %v", workers, got)
		}
	}
}

func TestTwoClusterKeysWithOneNameAreRejected(t *testing.T) {
	root := t.TempDir()
	copyTree(t, "../../examples/fleet", root)
	replaceInFile(t, filepath.Join(root, "platform.cue"), "name:              c.name", "name:              \"same\"")

	_, err := LoadWith(root, Options{Workers: 1})
	if err == nil || !strings.Contains(err.Error(), "are both named \"same\"") {
		t.Fatalf("want a duplicate-name error, got %v", err)
	}
}
