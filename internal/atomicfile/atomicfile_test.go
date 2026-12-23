package atomicfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteFileReplacesAndLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "f.json")
	for _, body := range []string{"one", "two"} {
		if err := WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(p); string(b) != body {
			t.Fatalf("contents %q, want %q", b, body)
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Fatalf("want only f.json, found %d entries", len(entries))
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", st.Mode().Perm())
	}
}

func TestCopyRefusesMoreThanMaxAndLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.tgz")
	if err := Copy(p, strings.NewReader("12345"), 0o644, 5); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "12345" {
		t.Fatalf("contents %q", b)
	}
	big := filepath.Join(dir, "b.tgz")
	if err := Copy(big, strings.NewReader("123456"), 0o644, 5); err == nil {
		t.Fatal("six bytes passed a limit of five")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("want only a.tgz, found %d entries", len(entries))
	}
}
