package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/laecet/rasm/v2/internal/model"
)

func TestChangesTracksWhatARenderDidToTheTree(t *testing.T) {
	out := t.TempDir()
	if err := os.MkdirAll(filepath.Join(out, "deploy", "c"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "deploy", "c", "same.yaml"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "deploy", "c", "old.yaml"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ch := newChanges(false)
	for _, w := range []struct{ rel, body string }{
		{"deploy/c/same.yaml", "x\n"},
		{"deploy/c/old.yaml", "y\n"},
		{"deploy/c/new.yaml", "z\n"},
	} {
		if err := ch.write(out, w.rel, []byte(w.body)); err != nil {
			t.Fatal(err)
		}
	}
	ch.remove([]string{"deploy/c/gone.yaml"}, map[string][]byte{"deploy/c/gone.yaml": []byte("g\n")})
	if got, want := ch.summary(), "3 files · 1 new, 1 modified, 1 removed"; got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
	want := []string{"D deploy/c/gone.yaml", "A deploy/c/new.yaml", "M deploy/c/old.yaml"}
	if got := ch.list(0); !reflect.DeepEqual(got, want) {
		t.Errorf("list = %v, want %v", got, want)
	}
	if got := ch.list(1); len(got) != 2 || got[1] != "… and 2 more (--changes lists all)" {
		t.Errorf("truncated list = %v", got)
	}
	if !ch.written["deploy/c/same.yaml"] {
		t.Error("an unchanged file is still owned by the run, or Prune would remove it")
	}
	if newChanges(false).summary() != "none (deploy/ already matched)" {
		t.Error("empty summary")
	}
	if c := ch.content["deploy/c/old.yaml"]; string(c.old) != "x\n" || string(c.new) != "y\n" {
		t.Errorf("content for the diff = %q -> %q", c.old, c.new)
	}
	if c := ch.content["deploy/c/gone.yaml"]; string(c.old) != "g\n" || c.new != nil {
		t.Errorf("removed content = %q -> %q", c.old, c.new)
	}

	ch.timed(model.Instance{Cluster: model.Cluster{Name: "a"}, Instance: "fast"}, 10*time.Millisecond)
	ch.timed(model.Instance{Cluster: model.Cluster{Name: "a"}, Instance: "slow"}, 2*time.Second)
	if got := ch.slowest(1); !reflect.DeepEqual(got, []string{"a/slow 2s"}) {
		t.Errorf("slowest = %v", got)
	}
}

func TestCheckModeWritesNothing(t *testing.T) {
	out := t.TempDir()
	if err := os.MkdirAll(filepath.Join(out, "deploy", "c"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "deploy", "c", "old.yaml"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ch := newChanges(true)
	if err := ch.write(out, "deploy/c/old.yaml", []byte("y\n")); err != nil {
		t.Fatal(err)
	}
	if err := ch.write(out, "deploy/c/new.yaml", []byte("z\n")); err != nil {
		t.Fatal(err)
	}
	if got, want := ch.summary(), "2 files · 1 new, 1 modified"; got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "deploy", "c", "old.yaml")); string(b) != "x\n" {
		t.Errorf("check mode modified a file: %q", b)
	}
	if _, err := os.Stat(filepath.Join(out, "deploy", "c", "new.yaml")); err == nil {
		t.Error("check mode created a file")
	}
}
