package main

import (
	"os"
	"strings"
	"testing"
)

// The tests cache under a directory of their own, not the developer's, and a
// git hook's variables must not point their git at the developer's repository.
func TestMain(m *testing.M) {
	for _, v := range os.Environ() {
		if name, _, _ := strings.Cut(v, "="); strings.HasPrefix(name, "GIT_") {
			os.Unsetenv(name)
		}
	}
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
