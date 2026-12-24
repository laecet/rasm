package emit

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"sigs.k8s.io/yaml"
)

// Stale lists, under one cluster's tree, the manifests this render did not
// write: what Prune would remove, relative to outRoot and sorted.
//
// Ownership is by construction, not by ledger: everything under
// deploy/<cluster.path>/components and /applications is rasm's, and so is
// a root Application directly under deploy/<cluster.path>: a *.gen.yaml
// that is an Application over this cluster's applications/. Only .yaml
// files count, and dotfiles and dot-directories are left alone. written
// holds the paths Write was given this run, relative to outRoot.
func Stale(outRoot, clusterPath string, written map[string]bool) ([]string, error) {
	var stale []string
	for _, sub := range []string{"components", "applications"} {
		dir := filepath.Join(outRoot, "deploy", clusterPath, sub)
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if strings.HasPrefix(d.Name(), ".") && p != dir {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(p, ".yaml") && !strings.HasSuffix(p, ".yml") {
				return nil
			}
			rel, err := filepath.Rel(outRoot, p)
			if err != nil {
				return err
			}
			if !written[filepath.Clean(rel)] {
				stale = append(stale, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	// A root Application at the top of the tree, left by a cluster rename
	// or after `application` was removed.
	// ReadDir, not Glob: the path may hold glob characters.
	top, err := os.ReadDir(filepath.Join(outRoot, "deploy", clusterPath))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, d := range top {
		if !d.Type().IsRegular() || !strings.HasSuffix(d.Name(), ".gen.yaml") || strings.HasPrefix(d.Name(), ".") {
			continue
		}
		rel := filepath.Join("deploy", clusterPath, d.Name())
		if written[filepath.Clean(rel)] {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(outRoot, rel)); err == nil && IsRootApplication(b, clusterPath) {
			stale = append(stale, filepath.ToSlash(rel))
		}
	}
	sort.Strings(stale)
	return stale, nil
}

// IsRootApplication reports whether manifest is what RootApplication writes
// for the cluster at clusterPath: an Argo CD Application over its
// applications/ directory. Another tool's *.gen.yaml beside it is not.
func IsRootApplication(manifest []byte, clusterPath string) bool {
	var app struct {
		Kind string `json:"kind"`
		Spec struct {
			Source struct {
				Path string `json:"path"`
			} `json:"source"`
		} `json:"spec"`
	}
	if yaml.Unmarshal(manifest, &app) != nil {
		return false
	}
	return app.Kind == "Application" && app.Spec.Source.Path == filepath.ToSlash(filepath.Join("deploy", clusterPath, "applications"))
}

// Prune removes, under one cluster's tree, the manifests this render did not
// write (see Stale), and the directories that leaves empty. A resource
// dropped from CUE otherwise lives on as an orphan file that Argo CD keeps
// applying: the Application syncs the directory with recurse: true, and the
// default prune: false keeps the object even once the file is gone.
//
// A failed removal does not stop the others: every stale file is attempted
// and the failures are returned together, so one unremovable file never
// leaves the rest of the tree half-pruned.
func Prune(outRoot, clusterPath string, written map[string]bool) (removed []string, err error) {
	stale, err := Stale(outRoot, clusterPath, written)
	if err != nil {
		return nil, err
	}
	var errs []error
	for _, rel := range stale {
		if err := os.Remove(filepath.Join(outRoot, filepath.FromSlash(rel))); err != nil {
			errs = append(errs, err)
			continue
		}
		removed = append(removed, rel)
	}
	for _, sub := range []string{"components", "applications"} {
		RemoveEmptyDirs(filepath.Join(outRoot, "deploy", clusterPath, sub))
	}
	return removed, errors.Join(errs...)
}

// RemoveEmptyDirs removes the empty directories below root, deepest first
// so a chain of now-empty directories collapses. root itself and
// dot-directories stay.
func RemoveEmptyDirs(root string) {
	var dirs []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && p != root && !strings.HasPrefix(d.Name(), ".") {
			dirs = append(dirs, p)
		}
		return nil
	})
	sort.Slice(dirs, func(a, b int) bool { return len(dirs[a]) > len(dirs[b]) })
	for _, d := range dirs {
		if entries, err := os.ReadDir(d); err == nil && len(entries) == 0 {
			_ = os.Remove(d)
		}
	}
}

// Orphans lists the cluster trees under deploy/ that belong to no cluster in
// the fleet: directories holding a components/ or applications/ child whose
// path is not a known cluster path. They are reported, never removed -- a
// cluster leaving the fleet still has live Argo CD Applications pointing at
// its tree, and tearing that down is a decision, not a side effect.
func Orphans(outRoot string, known map[string]bool) ([]string, error) {
	root := filepath.Join(outRoot, "deploy")
	if _, err := os.Stat(root); err != nil {
		return nil, nil
	}
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() || p == root {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if known[rel] {
			return filepath.SkipDir
		}
		if isClusterTree(p) {
			out = append(out, rel)
			return filepath.SkipDir
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

func isClusterTree(dir string) bool {
	for _, sub := range []string{"components", "applications"} {
		if st, err := os.Stat(filepath.Join(dir, sub)); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}
