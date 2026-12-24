// Package render turns an instance's charts and kustomizations into
// manifests, and caches what it rendered in this process and on disk.
package render

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/laecet/rasm/v2/internal/cache"
)

type Renderer struct {
	ChartDirs []string
	ChartDir  string
	// ChartDirFunc, when ChartDir is empty, gives the directory to download
	// charts to on the first download: one that need not exist until then.
	ChartDirFunc func() (string, error)
	sweepOnce    sync.Once
	ModuleRoot   string
	NoCache      bool

	disk *cache.Store

	// Warn, when set, receives one-line warnings; by default they go to
	// stderr.
	Warn func(msg string)
	// Scopes, when set, gives by "group/Kind" whether custom kinds the render
	// itself defines no CRD for are namespaced: the CRD lock's record.
	Scopes func() (map[string]bool, error)

	mu     sync.Mutex
	memo   map[string]*entry
	charts map[string]*chartEntry
	hashes map[string]*hashEntry
	warned map[string]bool
	stats  Stats
}

// chartEntry single-flights chart resolution: several render keys can share one
// chart, and without this each would fetch it independently.
type chartEntry struct {
	once sync.Once
	path string
	err  error
}

// hashEntry single-flights hashing one local chart's files.
type hashEntry struct {
	once sync.Once
	sum  string
	err  error
}

type Stats struct {
	HelmRendered int
	HelmMem      int
	HelmDisk     int
	KustRendered int
	KustMem      int
	KustDisk     int
}

type entry struct {
	once sync.Once
	val  string
	err  error
}

func New(chartDirs []string, chartDir, moduleRoot string, disk *cache.Store, noCache bool) *Renderer {
	return &Renderer{
		ChartDirs:  chartDirs,
		ChartDir:   chartDir,
		ModuleRoot: moduleRoot,
		disk:       disk,
		NoCache:    noCache,
		memo:       map[string]*entry{},
		charts:     map[string]*chartEntry{},
		hashes:     map[string]*hashEntry{},
		warned:     map[string]bool{},
	}
}

// warn is the nil-safe form of Warn.
func (r *Renderer) warn(msg string) {
	if r.Warn == nil {
		fmt.Fprintln(os.Stderr, "warning: "+msg)
		return
	}
	r.Warn(msg)
}

// WarnOnce warns with msg the first time it sees key.
func (r *Renderer) WarnOnce(key, msg string) {
	r.mu.Lock()
	seen := r.warned[key]
	r.warned[key] = true
	r.mu.Unlock()
	if !seen {
		r.warn(msg)
	}
}

func (r *Renderer) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

// counters are the stats one kind of render keeps; a nil field is not counted.
type counters struct{ rendered, mem, disk *int }

func (r *Renderer) count(n *int) {
	if n == nil {
		return
	}
	r.mu.Lock()
	*n++
	r.mu.Unlock()
}

// cached returns what build produces, from the memo or the disk cache when the
// key is there; a local result (files the key does not cover) stays off disk.
func (r *Renderer) cached(key func() (string, error), n counters, build func() (out string, local bool, err error)) (string, error) {
	if r.NoCache {
		r.count(n.rendered)
		out, _, err := build()
		return out, err
	}
	k, err := key()
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	e, found := r.memo[k]
	if !found {
		e = &entry{}
		r.memo[k] = e
	}
	r.mu.Unlock()
	if found {
		r.count(n.mem)
	}

	e.once.Do(func() {
		if v, ok := r.disk.Get(k); ok {
			r.count(n.disk)
			e.val = v
			return
		}
		r.count(n.rendered)
		var local bool
		e.val, local, e.err = build()
		if e.err == nil && !local {
			_ = r.disk.Put(k, e.val)
		}
	})
	return e.val, e.err
}

// chartDir is the directory charts are downloaded to, created if need be.
// Never the working directory, which an empty path would mean.
func (r *Renderer) chartDir() (string, error) {
	dir := r.ChartDir
	if dir == "" && r.ChartDirFunc != nil {
		d, err := r.ChartDirFunc()
		if err != nil {
			return "", fmt.Errorf("no directory to download charts to: %w", err)
		}
		dir = d
	}
	if dir == "" {
		return "", fmt.Errorf("no directory to download charts to")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	r.sweepOnce.Do(func() { sweepPartial(dir, 24*time.Hour) })
	return dir, nil
}

// sweepPartial removes what an interrupted download left in dir, untouched for
// maxAge: temp files and the private directories of a pull or a clone.
func sweepPartial(dir string, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, e := range entries {
		name := e.Name()
		partial := strings.HasPrefix(name, ".") && (strings.Contains(name, ".tmp-") || strings.HasPrefix(name, ".pull-") || strings.HasPrefix(name, ".clone-"))
		if info, err := e.Info(); partial && err == nil && info.ModTime().Before(cutoff) {
			os.RemoveAll(filepath.Join(dir, name))
		}
	}
}
