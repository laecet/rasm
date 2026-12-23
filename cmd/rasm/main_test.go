package main

import (
	"os"
	"testing"
)

// The tests cache under a directory of their own, not the developer's.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "rasm-test-cache-*")
	if err != nil {
		panic(err)
	}
	userCacheDir = func() (string, error) { return dir, nil }
	code := m.Run()
	removeScratch()
	os.RemoveAll(dir)
	os.Exit(code)
}
