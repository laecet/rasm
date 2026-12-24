package crd

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/laecet/rasm/v2/internal/atomicfile"
)

// LockFile records, for every package rasm generated under cue.mod/gen, where
// its CRD came from and what it was (docs/design.md, "The lock").
const LockFile = "cue.mod/gen/crds.lock.json"

// Generator names the generator so a lock says which produced each file.
const Generator = "rasm (timoni importer v0.35.0)"

// ShippersVersion is the lock version from which entries have Also and the
// lock has Sources (docs/design.md, "The lock").
const ShippersVersion = 2

// Lock is the contents of LockFile.
type Lock struct {
	Version int `json:"version"`
	// FleetSources is SourcesHash of the fleet at the last whole-fleet run, which
	// recorded every shipper of every CRD; empty when that is not known.
	FleetSources string           `json:"fleetSources,omitempty"`
	Schemas      map[string]Entry `json:"schemas"` // by import path
}

// SourcesHash names a fleet by its sources, whatever their order.
func SourcesHash(fleet map[string]bool) string {
	labels := make([]string, 0, len(fleet))
	for label := range fleet {
		labels = append(labels, label)
	}
	sort.Strings(labels)
	return ShortHash(labels, 16)
}

// ShortHash fingerprints a list of strings in n hex digits; the lock records
// these, so what it hashes must not change between releases.
func ShortHash(parts []string, n int) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])[:n]
}

// Entry is one generated package.
type Entry struct {
	Source        string   `json:"source"`                  // URL, path, or "chart <name> <version> (<from>)"
	SourceVersion string   `json:"sourceVersion,omitempty"` // the version parsed from Source, when it has one
	Kinds         []string `json:"kinds"`
	// Group and Scope are the CRD's spec.group and spec.scope; rendering reads
	// them to place objects of the kind (docs/design.md, "Namespaces").
	Group string `json:"group,omitempty"`
	Scope string `json:"scope,omitempty"`
	// Fleet marks a package `rasm vendor crds` vendored; without it, a URL or
	// path source was vendored by hand.
	Fleet bool `json:"fleet,omitempty"`
	// Also lists the other sources of the fleet that ship the same CRD, as the
	// last run that covered them found; a run over part of the fleet reads it.
	Also       []string `json:"also,omitempty"`
	SHA256     string   `json:"sha256"` // of the CRD manifest the package was generated from
	Generator  string   `json:"generator"`
	VendoredAt string   `json:"vendoredAt"`
}

// ReadLock reads the lock under moduleRoot; a missing lock is empty. A lock
// without a version, like a missing one, is version 1: nothing says more.
func ReadLock(moduleRoot string) (Lock, error) {
	l := Lock{Version: 1, Schemas: map[string]Entry{}}
	b, err := os.ReadFile(filepath.Join(moduleRoot, filepath.FromSlash(LockFile)))
	if errors.Is(err, fs.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return l, err
	}
	var read Lock
	if err := json.Unmarshal(b, &read); err != nil {
		return l, err
	}
	if read.Version > 1 {
		l.Version = read.Version
	}
	l.FleetSources = read.FleetSources
	if read.Schemas != nil {
		l.Schemas = read.Schemas
	}
	return l, nil
}

// Write stores the lock, keys sorted so the file diffs cleanly.
func (l Lock) Write(moduleRoot string) error {
	if l.Version < 1 {
		l.Version = 1
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // URLs with & stay readable
	enc.SetIndent("", "  ")
	if err := enc.Encode(l); err != nil {
		return err
	}
	return atomicfile.WriteFile(filepath.Join(moduleRoot, filepath.FromSlash(LockFile)), b.Bytes(), 0o644)
}

// Record notes a generated package; a fleet package keeps who else ships it,
// and one taken from the fleet by hand clears FleetSources.
func (l *Lock) Record(importPath, source string, kinds []string, manifest []byte, fleet bool) {
	sum := sha256.Sum256(manifest)
	sort.Strings(kinds)
	var crd struct {
		Spec struct{ Group, Scope string }
	}
	_ = yaml.Unmarshal(manifest, &crd) // a CRD that does not parse records no scope
	var also []string
	prev := l.Schemas[importPath]
	if fleet && prev.Source == source {
		also = prev.Also
	}
	if prev.Fleet && !fleet {
		l.FleetSources = ""
	}
	l.Schemas[importPath] = Entry{
		Also:          also,
		Fleet:         fleet,
		Source:        source,
		SourceVersion: versionIn(source),
		Kinds:         kinds,
		Group:         crd.Spec.Group,
		Scope:         crd.Spec.Scope,
		SHA256:        hex.EncodeToString(sum[:]),
		Generator:     Generator,
		VendoredAt:    time.Now().UTC().Format("2006-01-02"),
	}
}

var versionRe = regexp.MustCompile(`v?\d+\.\d+\.\d+`)

// versionIn pulls a semantic version out of a source string, when there is one.
func versionIn(source string) string {
	return versionRe.FindString(source)
}

// Scopes reports, by "group/Kind", whether each kind the lock records is
// namespaced; kinds whose entry has no scope are left out.
func (l Lock) Scopes() map[string]bool {
	out := map[string]bool{}
	for _, e := range l.Schemas {
		if e.Scope == "" {
			continue
		}
		for _, k := range e.Kinds {
			out[e.Group+"/"+k] = e.Scope != "Cluster"
		}
	}
	return out
}

// Sources lists the distinct sources in the lock, sorted.
func (l Lock) Sources() []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range l.Schemas {
		if !seen[e.Source] {
			seen[e.Source] = true
			out = append(out, e.Source)
		}
	}
	sort.Strings(out)
	return out
}

// Packages lists the import paths generated from source, sorted.
func (l Lock) Packages(source string) []string {
	var out []string
	for p, e := range l.Schemas {
		if e.Source == source {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// FromFleet reports whether `rasm vendor crds` owns the entry: marked so, or
// from a chart or kustomization, which only that command vendors.
func (e Entry) FromFleet() bool { return e.Fleet || ParseSource(e.Source).FromFleet() }

// Gone lists the packages a `rasm vendor crds` run should drop: those nothing
// generated this run and that it can speak for (docs/design.md, "The lock").
func (l Lock) Gone(generated, ran, fleet map[string]bool, wholeFleet bool) []string {
	var out []string
	current := l.Version >= ShippersVersion && l.FleetSources == SourcesHash(fleet)
	for p, e := range l.Schemas {
		if generated[p] {
			continue
		}
		if wholeFleet {
			if ran[e.Source] || e.FromFleet() {
				out = append(out, p)
			}
			continue
		}
		elsewhere := slices.ContainsFunc(e.Also, func(s string) bool { return fleet[s] && !ran[s] })
		if current && ran[e.Source] && e.Fleet && !elsewhere {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// SetAlso records the other sources that ship the package at path, and
// reports whether that changed the entry.
func (l *Lock) SetAlso(path string, also []string) (changed bool) {
	e, ok := l.Schemas[path]
	if !ok {
		return false
	}
	also = slices.Clone(also)
	sort.Strings(also)
	also = slices.Compact(also)
	if len(also) == 0 {
		also = nil
	}
	if slices.Equal(e.Also, also) {
		return false
	}
	e.Also = also
	l.Schemas[path] = e
	return true
}

// MarkFleet marks the packages at paths as `rasm vendor crds`' and reports
// how many were not marked already.
func (l *Lock) MarkFleet(paths map[string]bool) (marked int) {
	for p := range paths {
		if e, ok := l.Schemas[p]; ok && !e.Fleet {
			e.Fleet = true
			l.Schemas[p] = e
			marked++
		}
	}
	return marked
}

// Drop removes packages' generated files and their lock entries, and the lock
// itself once it is empty. Other files in a package directory are left alone.
func Drop(moduleRoot string, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	lock, err := ReadLock(moduleRoot)
	if err != nil {
		return err
	}
	for _, p := range paths {
		dir := filepath.Join(moduleRoot, "cue.mod", "gen", filepath.FromSlash(p))
		if err := os.Remove(filepath.Join(dir, "types_gen.cue")); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		delete(lock.Schemas, p)
	}
	if len(lock.Schemas) == 0 {
		err := os.Remove(filepath.Join(moduleRoot, filepath.FromSlash(LockFile)))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return lock.Write(moduleRoot)
}

// Package is the import path of the package recorded for a kind at a version,
// or "".
func (l Lock) Package(group, version, kind string) string {
	var found string
	for p, e := range l.Schemas {
		if e.Group == group && path.Base(p) == version && slices.Contains(e.Kinds, kind) && (found == "" || p < found) {
			found = p
		}
	}
	return found
}
