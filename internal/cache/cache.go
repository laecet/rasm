package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/laecet/rasm/v2/internal/atomicfile"
)

// Version salts every key, with the build (see salt); bump it by hand for an
// output change a development build must not serve from cache.
const Version = "4"

// buildVersion and buildCommit are the release's, set by SetBuild.
var buildVersion, buildCommit string

// SetBuild gives the cache the release version and commit, which Go's build
// info lacks outside a checkout; it is called before any key is computed.
func SetBuild(version, commit string) { buildVersion, buildCommit = version, commit }

// salt is Version plus what identifies the build: release, commit and the
// versions of the libraries that evaluate and render.
var salt = sync.OnceValue(func() string {
	parts := []string{Version, buildVersion, buildCommit}
	if bi, ok := debug.ReadBuildInfo(); ok {
		parts = append(parts, bi.Main.Version)
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" {
				parts = append(parts, s.Value)
			}
		}
		for _, d := range bi.Deps {
			switch d.Path {
			case "cuelang.org/go", "helm.sh/helm/v3", "sigs.k8s.io/kustomize/api", "sigs.k8s.io/kustomize/kyaml":
				parts = append(parts, d.Path+"@"+d.Version)
			}
		}
	}
	return strings.Join(parts, "\x00")
})

type Store struct {
	dir      string
	disabled bool

	mu     sync.Mutex
	putErr error // the first failed write
}

func New(dir string, disabled bool) *Store {
	return &Store{dir: dir, disabled: disabled}
}

func (s *Store) Dir() string { return s.dir }

func (s *Store) Disabled() bool { return s.disabled }

func Key(kind string, parts ...[]byte) string {
	h := sha256.New()
	fmt.Fprintf(h, "rasm\x00%s\x00%s\x00", salt(), kind)
	for _, p := range parts {
		fmt.Fprintf(h, "%d\x00", len(p))
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Store) path(key string) string {
	return filepath.Join(s.dir, key[:2], key[2:])
}

func (s *Store) Get(key string) (string, bool) {
	if s.disabled {
		return "", false
	}
	p := s.path(key)
	b, err := os.ReadFile(p)
	if err != nil {
		return "", false
	}
	touch(p)
	return string(b), true
}

// Put writes atomically: a reader sees nothing or the whole value, and two
// processes racing on one key write identical content.
func (s *Store) Put(key, val string) error {
	if s.disabled {
		return nil
	}
	// Readable by the user only: a render can hold the Secrets a chart ships.
	err := atomicfile.WriteFile(s.path(key), []byte(val), 0o600)
	if err != nil {
		s.mu.Lock()
		if s.putErr == nil {
			s.putErr = err
		}
		s.mu.Unlock()
	}
	return err
}

// WriteErr is the first write that failed, if any: a full or read-only
// cache directory otherwise only shows as every run staying cold.
func (s *Store) WriteErr() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.putErr
}

// touchEvery bounds how often a hit refreshes the modification time Sweep
// ages by: once a day keeps a warm run from writing every file.
const touchEvery = 24 * time.Hour

func touch(p string) {
	st, err := os.Stat(p)
	if err != nil || time.Since(st.ModTime()) < touchEvery {
		return
	}
	now := time.Now()
	_ = os.Chtimes(p, now, now)
}

// Sweep removes the entries under dir not used for maxAge and the directories
// that leaves empty, returning how many files went and their size.
func Sweep(dir string, maxAge time.Duration) (removed int, freed int64, err error) {
	cutoff := time.Now().Add(-maxAge)
	var dirs []string
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			if p != dir {
				dirs = append(dirs, p)
			}
			return nil
		}
		// A dotfile is left alone, bar the temp file of a write that was
		// interrupted: nothing else removes those.
		if strings.HasPrefix(d.Name(), ".") && !strings.Contains(d.Name(), ".tmp-") {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			return nil
		}
		if os.Remove(p) == nil {
			removed++
			freed += info.Size()
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Remove(dirs[i]) // only succeeds when empty
	}
	return removed, freed, err
}

// SweepDaily runs Sweep over the stores under root at most once a day, noted
// in root/.swept; errors are ignored, as a render must not fail for housekeeping.
func SweepDaily(root string, maxAge time.Duration, stores ...string) {
	marker := filepath.Join(root, ".swept")
	if st, err := os.Stat(marker); err == nil && time.Since(st.ModTime()) < 24*time.Hour {
		return
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return
	}
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		return
	}
	for _, s := range stores {
		_, _, _ = Sweep(filepath.Join(root, s), maxAge)
	}
}
