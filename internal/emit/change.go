package emit

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Change says what writing a file did to the tree.
type Change int

const (
	Unchanged Change = iota // same bytes were already there; nothing written
	Added                   // the file did not exist
	Modified                // the file existed with different bytes
)

// Compare reports what writing data to rel under outRoot would do, and
// returns the bytes there now (nil when the file does not exist).
func Compare(outRoot, rel string, data []byte) (Change, []byte, error) {
	old, err := os.ReadFile(filepath.Join(outRoot, rel))
	switch {
	case err == nil:
		if bytes.Equal(old, data) {
			return Unchanged, old, nil
		}
		return Modified, old, nil
	case errors.Is(err, fs.ErrNotExist):
		return Added, nil, nil
	default:
		return Unchanged, nil, err
	}
}

// WriteChanged writes data to rel under outRoot unless the same bytes are
// already there, and reports what it did along with the previous bytes.
// Leaving identical files alone keeps their mtimes -- and the render's
// changed-files list -- honest.
func WriteChanged(outRoot, rel string, data []byte) (Change, []byte, error) {
	ch, old, err := Compare(outRoot, rel, data)
	if err != nil || ch == Unchanged {
		return ch, old, err
	}
	return ch, old, Write(outRoot, rel, data)
}
