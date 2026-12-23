package cache

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSweepRemovesOnlyEntriesUnusedForMaxAge(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, false)
	old, fresh := Key("t", []byte("old")), Key("t", []byte("fresh"))
	for _, k := range []string{old, fresh} {
		if err := s.Put(k, "v"); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-40 * 24 * time.Hour)
	if err := os.Chtimes(s.path(old), past, past); err != nil {
		t.Fatal(err)
	}
	removed, _, err := Sweep(dir, 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("removed %d, want 1", removed)
	}
	if _, ok := s.Get(old); ok {
		t.Error("the old entry survived")
	}
	if _, ok := s.Get(fresh); !ok {
		t.Error("the fresh entry was removed")
	}
	if _, err := os.Stat(filepath.Dir(s.path(old))); old[:2] != fresh[:2] && !os.IsNotExist(err) {
		t.Error("the emptied shard directory was kept")
	}
}

func TestGetRefreshesAnEntryItReads(t *testing.T) {
	s := New(t.TempDir(), false)
	k := Key("t", []byte("x"))
	if err := s.Put(k, "v"); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-40 * 24 * time.Hour)
	if err := os.Chtimes(s.path(k), past, past); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get(k); !ok {
		t.Fatal("miss")
	}
	st, err := os.Stat(s.path(k))
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(st.ModTime()) > time.Hour {
		t.Errorf("a read entry still looks %v old", time.Since(st.ModTime()).Round(time.Hour))
	}
}

func TestSweepDailyRunsOncePerDay(t *testing.T) {
	root := t.TempDir()
	s := New(filepath.Join(root, "renders"), false)
	k := Key("t", []byte("x"))
	if err := s.Put(k, "v"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".swept"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-40 * 24 * time.Hour)
	os.Chtimes(s.path(k), past, past)
	SweepDaily(root, 30*24*time.Hour, "renders")
	if _, err := os.Stat(s.path(k)); err != nil {
		t.Fatal("swept although a sweep ran today")
	}
	yesterday := time.Now().Add(-25 * time.Hour)
	os.Chtimes(filepath.Join(root, ".swept"), yesterday, yesterday)
	SweepDaily(root, 30*24*time.Hour, "renders")
	if _, err := os.Stat(s.path(k)); !os.IsNotExist(err) {
		t.Fatal("not swept after a day")
	}
}

func TestWriteErrKeepsTheFirstFailedPut(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	s := New(dir, false)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if s.WriteErr() != nil {
		t.Fatal("no write yet")
	}
	if err := s.Put(Key("t", []byte("x")), "v"); err == nil {
		t.Fatal("want the write to fail")
	}
	if s.WriteErr() == nil {
		t.Fatal("the failure was not kept")
	}
}
