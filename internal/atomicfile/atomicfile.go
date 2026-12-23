// Package atomicfile writes files through a temp file and a rename, so a
// reader, or an interrupted run, never sees a half-written file.
package atomicfile

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// WriteFile writes data to path with perm, creating its directory.
func WriteFile(path string, data []byte, perm os.FileMode) error {
	return Copy(path, bytes.NewReader(data), perm, int64(len(data)))
}

// Copy writes what r yields to path with perm, creating its directory, and
// fails without writing path when r yields more than max bytes.
func Copy(path string, r io.Reader, perm os.FileMode, max int64) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		tmp.Close()
		os.Remove(name)
		return err
	}
	n, err := io.Copy(tmp, io.LimitReader(r, max+1))
	if err != nil {
		return fail(err)
	}
	if n > max {
		return fail(fmt.Errorf("larger than %d MiB", max>>20))
	}
	if err := tmp.Chmod(perm); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
