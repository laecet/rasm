package emit

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWriteChangedReportsAndSkipsIdentical(t *testing.T) {
	root := t.TempDir()
	rel := filepath.Join("deploy", "c", "a.yaml")
	c, old, err := WriteChanged(root, rel, []byte("one\n"))
	if err != nil || c != Added || old != nil {
		t.Fatalf("first write: %v, %v; want Added", c, err)
	}
	p := filepath.Join(root, rel)
	then := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(p, then, then); err != nil {
		t.Fatal(err)
	}
	c, _, err = WriteChanged(root, rel, []byte("one\n"))
	if err != nil || c != Unchanged {
		t.Fatalf("same bytes: %v, %v; want Unchanged", c, err)
	}
	if fi, _ := os.Stat(p); !fi.ModTime().Equal(then) {
		t.Errorf("identical content must not be rewritten (mtime moved to %v)", fi.ModTime())
	}
	c, old, err = WriteChanged(root, rel, []byte("two\n"))
	if err != nil || c != Modified || string(old) != "one\n" {
		t.Fatalf("new bytes: %v, %q, %v; want Modified with the old bytes", c, old, err)
	}
	if c, _, err := Compare(root, rel, []byte("three\n")); err != nil || c != Modified {
		t.Fatalf("compare: %v, %v; want Modified", c, err)
	}
	if b, _ := os.ReadFile(p); string(b) != "two\n" {
		t.Errorf("Compare must not write (content = %q)", b)
	}
	if b, _ := os.ReadFile(p); string(b) != "two\n" {
		t.Errorf("content = %q", b)
	}
}
