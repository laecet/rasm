package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/laecet/rasm/v2/internal/emit"
	"github.com/laecet/rasm/v2/internal/model"
)

// changes is what a render did -- or, in check mode, would do -- to
// deploy/: which files it added, modified or removed, their old and new
// bytes for the diff, and how long each instance took. Safe for concurrent
// use.
type changes struct {
	check  bool // compare only; write nothing
	memory bool // neither write nor compare; keep every file in content

	mu       sync.Mutex
	written  map[string]bool // every path owned by this run; what Prune keeps
	added    []string
	modified []string
	removed  []string
	content  map[string]pair // old and new bytes of every changed path
	timings  []timing
}

type pair struct{ old, new []byte }

type timing struct {
	cluster, instance string
	dur               time.Duration
}

func newChanges(check bool) *changes {
	return &changes{check: check, written: map[string]bool{}, content: map[string]pair{}}
}

// write puts body at rel under out -- or only compares, in check mode --
// recording the path and what changed.
func (c *changes) write(out, rel string, body []byte) error {
	rel = filepath.Clean(rel)
	if c.memory {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.content[filepath.ToSlash(rel)] = pair{nil, body}
		return nil
	}
	var (
		ch  emit.Change
		old []byte
		err error
	)
	if c.check {
		ch, old, err = emit.Compare(out, rel, body)
	} else {
		ch, old, err = emit.WriteChanged(out, rel, body)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.written[rel] = true
	slash := filepath.ToSlash(rel)
	switch ch {
	case emit.Added:
		c.added = append(c.added, slash)
		c.content[slash] = pair{nil, body}
	case emit.Modified:
		c.modified = append(c.modified, slash)
		c.content[slash] = pair{old, body}
	}
	return err
}

// remove records files pruned (or, in check mode, that would be), with
// their last contents.
func (c *changes) remove(paths []string, contents map[string][]byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range paths {
		c.removed = append(c.removed, p)
		c.content[p] = pair{contents[p], nil}
	}
}

func (c *changes) timed(inst model.Instance, d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.timings = append(c.timings, timing{inst.Cluster.Name, inst.Slug(), d})
}

func (c *changes) total() int { return len(c.added) + len(c.modified) + len(c.removed) }

// summary is the one-line count for the summary row.
func (c *changes) summary() string {
	if c.total() == 0 {
		return "none (deploy/ already matched)"
	}
	var parts []string
	for _, p := range []struct {
		n    int
		what string
	}{{len(c.added), "new"}, {len(c.modified), "modified"}, {len(c.removed), "removed"}} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.what))
		}
	}
	return fmt.Sprintf("%d files · %s", c.total(), strings.Join(parts, ", "))
}

type entry struct{ mark, path string }

// entries lists every change with its mark, sorted by path.
func (c *changes) entries() []entry {
	var all []entry
	for _, p := range c.added {
		all = append(all, entry{"A", p})
	}
	for _, p := range c.modified {
		all = append(all, entry{"M", p})
	}
	for _, p := range c.removed {
		all = append(all, entry{"D", p})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].path < all[j].path })
	return all
}

// list returns one `M path` line per change, sorted by path, truncated to
// limit (0 for all) with a closing hint.
func (c *changes) list(limit int) []string {
	all := c.entries()
	var out []string
	for i, e := range all {
		if limit > 0 && i == limit {
			out = append(out, fmt.Sprintf("… and %d more (--changes lists all)", len(all)-limit))
			break
		}
		out = append(out, e.mark+" "+e.path)
	}
	return out
}

// slowest returns the n longest instance renders as `cluster/instance dur`.
func (c *changes) slowest(n int) []string {
	ts := append([]timing(nil), c.timings...)
	sort.Slice(ts, func(i, j int) bool { return ts[i].dur > ts[j].dur })
	var out []string
	for i, t := range ts {
		if i == n {
			break
		}
		out = append(out, fmt.Sprintf("%s/%s %s", t.cluster, t.instance, t.dur.Round(time.Millisecond)))
	}
	return out
}
