package model

import (
	"path/filepath"
	"testing"

	"github.com/laecet/rasm/v2/internal/cache"
)

const twoClusters = `package clusters

All: [NAME=string]: {name: NAME, waves: [...]}
All: {
	"c1": waves: [
		{components: [{name: "base"}]},
		{components: [
			{name: "app", instance: "app-a", parameters: tenant: "a"},
			{name: "app", instance: "app-b", namespace: "custom-b", parameters: tenant: "b"},
		]},
	]
	"c2": waves: [{components: [{name: "base"}]}]
}
`

// loadTwice loads root into a fresh cache, applies edit, and loads it again.
func loadTwice(t *testing.T, root string, edit func()) *Fleet {
	t.Helper()
	store := cache.New(filepath.Join(t.TempDir(), "eval"), false)
	first, err := LoadWith(root, Options{Cache: store})
	if err != nil {
		t.Fatal(err)
	}
	if first.Cached != 0 {
		t.Fatalf("first load: cached=%d", first.Cached)
	}
	edit()
	again, err := LoadWith(root, Options{Cache: store})
	if err != nil {
		t.Fatal(err)
	}
	return again
}

const c2Edit = `"c2": waves: [{components: [{name: "base"}]}]`
const c2Edited = `"c2": waves: [{components: [{name: "base"}]}, {components: [{name: "app", instance: "app-c", parameters: tenant: "c"}]}]`

// Editing one cluster re-evaluates that cluster's instances only: the entry
// package uses the clusters package only to build `clusters`.
func TestEditingOneClusterKeepsTheOthersCached(t *testing.T) {
	root := writeModule(t, map[string]string{"clusters/clusters.cue": twoClusters})
	again := loadTwice(t, root, func() { replaceInFile(t, filepath.Join(root, "clusters", "clusters.cue"), c2Edit, c2Edited) })
	// c1's three instances are untouched; c2 has base and the new app-c.
	if again.Evaluated != 2 || again.Cached != 3 {
		t.Fatalf("evaluated=%d cached=%d, want 2 and 3", again.Evaluated, again.Cached)
	}
}

// A comment changes no cluster's value, so nothing is evaluated again.
func TestACommentInTheClustersPackageInvalidatesNothing(t *testing.T) {
	root := writeModule(t, map[string]string{"clusters/clusters.cue": twoClusters})
	again := loadTwice(t, root, func() {
		if err := appendFile(filepath.Join(root, "clusters", "clusters.cue"), "\n// touched\n"); err != nil {
			t.Fatal(err)
		}
	})
	if again.Evaluated != 0 || again.Cached != 4 {
		t.Fatalf("evaluated=%d cached=%d, want 0 and 4", again.Evaluated, again.Cached)
	}
}

// A component that imports the fleet itself can read every cluster, so any
// cluster's edit re-evaluates its instances on every cluster.
func TestAComponentImportingTheFleetKeysOnAllOfIt(t *testing.T) {
	root := writeModule(t, map[string]string{
		"clusters/clusters.cue": twoClusters,
		"components/base/base.cue": `package fleet

import fleet "example.com/fleet/clusters"

Component: #Component & {
	_cluster:         _
	_namespace:       _
	name:             "base"
	defaultNamespace: "kube-system"
	Resources: ConfigMap: "base-cm": {metadata: namespace: _namespace, data: {cluster: _cluster.name, count: "\(len(fleet.All))"}}
}
`,
	})
	again := loadTwice(t, root, func() { replaceInFile(t, filepath.Join(root, "clusters", "clusters.cue"), c2Edit, c2Edited) })
	// base on c1 and c2 and the new app-c are evaluated; app-a and app-b are not.
	if again.Evaluated != 3 || again.Cached != 2 {
		t.Fatalf("evaluated=%d cached=%d, want 3 and 2", again.Evaluated, again.Cached)
	}
}

// A component reading the entry package's `clusters` field sees every
// cluster, so it keys on the whole fleet too.
func TestAComponentReadingClustersKeysOnAllOfIt(t *testing.T) {
	root := writeModule(t, map[string]string{
		"clusters/clusters.cue": twoClusters,
		"components/base/base.cue": `package fleet

Component: #Component & {
	_cluster:         _
	_namespace:       _
	name:             "base"
	defaultNamespace: "kube-system"
	Resources: ConfigMap: "base-cm": {metadata: namespace: _namespace, data: {cluster: _cluster.name, count: "\(len(clusters))"}}
}
`,
	})
	again := loadTwice(t, root, func() { replaceInFile(t, filepath.Join(root, "clusters", "clusters.cue"), c2Edit, c2Edited) })
	if again.Evaluated != 3 || again.Cached != 2 {
		t.Fatalf("evaluated=%d cached=%d, want 3 and 2", again.Evaluated, again.Cached)
	}
}

// When the entry package reads `clusters` outside the field, every instance
// may depend on every cluster, and nothing is left out of the keys.
func TestAnEntryReadingClustersElsewhereKeysEverythingOnTheFleet(t *testing.T) {
	root := writeModule(t, map[string]string{
		"clusters/clusters.cue": twoClusters,
		"count.cue": `package fleet

#Component: fleetSize: len(clusters)
`,
	})
	again := loadTwice(t, root, func() { replaceInFile(t, filepath.Join(root, "clusters", "clusters.cue"), c2Edit, c2Edited) })
	if again.Evaluated != 5 || again.Cached != 0 {
		t.Fatalf("evaluated=%d cached=%d, want 5 and 0", again.Evaluated, again.Cached)
	}
}
