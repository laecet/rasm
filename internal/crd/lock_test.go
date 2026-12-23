package crd

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestGoneDropsWhatASourceStoppedShipping(t *testing.T) {
	const chart, oldChart, list, removed, byHand = "chart a 1.1.0 (https://a.io)", "chart a 1.0.0 (https://a.io)",
		"https://b.io/crds.yaml", "https://gone.io/crds.yaml", "https://c.io/crd.yaml"
	l := Lock{Version: ShippersVersion, Schemas: map[string]Entry{
		"a.io/widget/v1":  {Source: chart, Fleet: true},
		"a.io/gadget/v1":  {Source: chart, Fleet: true},
		"a.io/old/v1":     {Source: oldChart, Fleet: true},
		"a.io/legacy/v1":  {Source: chart}, // written by a rasm that set no mark
		"b.io/thing/v1":   {Source: list, Fleet: true},
		"b.io/dropped/v1": {Source: list, Fleet: true},
		"g.io/listed/v1":  {Source: removed, Fleet: true}, // its URL left the crds list
		"c.io/manual/v1":  {Source: byHand},               // rasm vendor crd
		"k.io/kustom/v1":  {Source: "kustomization https://k.io/base?ref=v1"},
	}}
	generated := map[string]bool{"a.io/widget/v1": true, "b.io/thing/v1": true}
	ran := map[string]bool{chart: true, list: true}

	// A whole-fleet run speaks for every package of the fleet.
	want := []string{"a.io/gadget/v1", "a.io/legacy/v1", "a.io/old/v1", "b.io/dropped/v1", "g.io/listed/v1", "k.io/kustom/v1"}
	fleet := map[string]bool{chart: true, list: true, "chart b 1.0.0 (https://b.io)": true}
	l.FleetSources = SourcesHash(fleet)
	if got := l.Gone(generated, ran, fleet, true); !reflect.DeepEqual(got, want) {
		t.Errorf("whole fleet: got %v, want %v", got, want)
	}
	// A selection speaks for the marked packages of the sources it ran.
	want = []string{"a.io/gadget/v1", "b.io/dropped/v1"}
	if got := l.Gone(generated, ran, fleet, false); !reflect.DeepEqual(got, want) {
		t.Errorf("a selection: got %v, want %v", got, want)
	}
	// Nothing from a lock that does not yet say who else ships what.
	older := l
	older.Version = 1
	if got := older.Gone(generated, ran, fleet, false); len(got) != 0 {
		t.Errorf("a selection, on an older lock: got %v", got)
	}
	// Nor once the fleet has a source the whole-fleet run did not see.
	grown := map[string]bool{"chart new 1.0.0 (r)": true}
	for s := range fleet {
		grown[s] = true
	}
	if got := l.Gone(generated, ran, grown, false); len(got) != 0 {
		t.Errorf("a selection, after the fleet gained a source: got %v", got)
	}
	// Not for a package a source outside the selection also ships: the
	// whole-fleet run would vendor it from there.
	e := l.Schemas["a.io/gadget/v1"]
	e.Also = []string{"chart b 1.0.0 (https://b.io)", "chart gone 1.0.0 (r)"}
	l.Schemas["a.io/gadget/v1"] = e
	if got := l.Gone(generated, ran, fleet, false); !reflect.DeepEqual(got, []string{"b.io/dropped/v1"}) {
		t.Errorf("a selection, with another shipper outside it: got %v", got)
	}
}

// A lock file without a version is read as version 1, like a missing one:
// only a whole-fleet run may say that every shipper is recorded.
func TestReadLockDefaultsAMissingVersionToOne(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "cue.mod", "gen"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(LockFile)), []byte(`{"schemas":{"a.io/x/v1":{"source":"s","fleet":true}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := ReadLock(root)
	if err != nil || l.Version != 1 || len(l.Schemas) != 1 {
		t.Fatalf("version %d, schemas %v, err %v", l.Version, l.Schemas, err)
	}
	if l, err := ReadLock(t.TempDir()); err != nil || l.Version != 1 {
		t.Fatalf("a missing lock: version %d, err %v", l.Version, err)
	}
}

// Who else ships a package is the fleet's to know: a package vendored by hand
// drops the list, and with it the lock's word that every shipper is recorded.
func TestRecordKeepsAlsoForTheFleetOnly(t *testing.T) {
	l := Lock{FleetSources: "fleet", Schemas: map[string]Entry{"a.io/x/v1": {Source: "s", Fleet: true, Also: []string{"chart a 1.0.0 (r)"}}}}
	l.Record("a.io/x/v1", "s", nil, nil, true)
	if len(l.Schemas["a.io/x/v1"].Also) != 1 || l.FleetSources != "fleet" {
		t.Fatal("a fleet package lost who else ships it")
	}
	l.Record("a.io/x/v1", "s", nil, nil, false)
	if l.Schemas["a.io/x/v1"].Also != nil || l.FleetSources != "" {
		t.Fatalf("a package vendored by hand kept who else ships it: %+v, sources %q", l.Schemas["a.io/x/v1"], l.FleetSources)
	}
	l.Record("a.io/y/v1", "t", nil, nil, true)
	l.FleetSources = "fleet"
	l.Record("a.io/z/v1", "u", nil, nil, false)
	if l.FleetSources != "fleet" {
		t.Fatal("a package new to the lock, vendored by hand, made the fleet's record incomplete")
	}
}

// Dropping the last package removes the lock: an empty one records nothing.
func TestDropRemovesAnEmptiedLock(t *testing.T) {
	root := t.TempDir()
	l := Lock{Schemas: map[string]Entry{"a.io/x/v1": {Source: "s"}}}
	if err := l.Write(root); err != nil {
		t.Fatal(err)
	}
	if err := Drop(root, []string{"a.io/x/v1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(LockFile))); err == nil {
		t.Fatal("the emptied lock is still there")
	}
}

func TestMarkFleet(t *testing.T) {
	l := Lock{Schemas: map[string]Entry{"a.io/x/v1": {Source: "s"}, "a.io/y/v1": {Source: "s", Fleet: true}}}
	if l.MarkFleet(map[string]bool{"a.io/x/v1": true, "a.io/y/v1": true, "a.io/absent/v1": true}) != 1 || !l.Schemas["a.io/x/v1"].Fleet || len(l.Schemas) != 2 {
		t.Fatalf("first marking: %+v", l.Schemas)
	}
	if l.MarkFleet(map[string]bool{"a.io/x/v1": true}) != 0 {
		t.Error("marking again reports a change")
	}
}

func TestDropRemovesFilesAndEntries(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "cue.mod", "gen", "a.io", "old", "v1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"types_gen.cue", "overlay.cue"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("package v1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l := Lock{Schemas: map[string]Entry{"a.io/old/v1": {Source: "x"}, "a.io/new/v1": {Source: "x"}}}
	if err := l.Write(root); err != nil {
		t.Fatal(err)
	}
	if err := Drop(root, []string{"a.io/old/v1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "types_gen.cue")); !os.IsNotExist(err) {
		t.Errorf("types_gen.cue still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "overlay.cue")); err != nil {
		t.Errorf("a hand-written file was removed: %v", err)
	}
	got, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.Schemas["a.io/old/v1"]; ok || len(got.Schemas) != 1 {
		t.Errorf("lock after drop: %v", got.Schemas)
	}
}

// Record keeps each CRD's group and scope, and Scopes reads them back by
// "group/Kind"; an entry recorded without a scope is left out.
func TestRecordKeepsTheScope(t *testing.T) {
	l := Lock{Schemas: map[string]Entry{}}
	l.Record("a.io/issuer/v1", "s", []string{"Issuer"}, []byte("spec: {group: a.io, scope: Namespaced}"), true)
	l.Record("a.io/clusterissuer/v1", "s", []string{"ClusterIssuer"}, []byte("spec: {group: a.io, scope: Cluster}"), true)
	l.Schemas["b.io/old/v1"] = Entry{Kinds: []string{"Old"}}
	want := map[string]bool{"a.io/Issuer": true, "a.io/ClusterIssuer": false}
	if got := l.Scopes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("scopes %v, want %v", got, want)
	}
}
