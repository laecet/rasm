package emit

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteIsAtomicAndLeavesNoTempFile(t *testing.T) {
	root := t.TempDir()
	rel := filepath.Join("deploy", "c", "big.yaml")
	body := bytes.Repeat([]byte("key: value\n"), 500000) // ~5 MB
	if err := Write(root, rel, body); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("content mismatch (%d vs %d bytes, err %v)", len(got), len(body), err)
	}
	entries, _ := os.ReadDir(filepath.Join(root, "deploy", "c"))
	if len(entries) != 1 || entries[0].Name() != "big.yaml" {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("only the target may remain, got %v", names)
	}
	if fi, _ := os.Stat(filepath.Join(root, rel)); fi.Mode().Perm() != 0o644 {
		t.Errorf("mode = %v, want 0644", fi.Mode().Perm())
	}
	// Overwriting goes through the same path and replaces, never truncates.
	if err := Write(root, rel, []byte("small\n")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, rel)); string(got) != "small\n" {
		t.Errorf("after overwrite: %q", got)
	}
}
