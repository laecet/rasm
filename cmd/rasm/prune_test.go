package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVendorPruneRefusesASelection(t *testing.T) {
	dir := t.TempDir()
	keep := filepath.Join(dir, "cue.mod", "gen", "example.com", "widget", "v1", "types_gen.go.cue")
	if err := os.MkdirAll(filepath.Dir(keep), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, []byte("package v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--cluster", "aws-eu-dev"}, {"--instance", "podinfo"}, {"--select", "env=prod"}} {
		c := vendorPruneCmd()
		c.SetOut(io.Discard)
		c.SetErr(io.Discard)
		c.SetArgs(append([]string{"--src", dir, "--no-progress"}, args...))
		err := c.Execute()
		if err == nil || !strings.Contains(err.Error(), "whole fleet") {
			t.Fatalf("%v: want a refusal, got %v", args, err)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("a refused prune removed %s: %v", keep, err)
	}
}
