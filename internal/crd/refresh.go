package crd

import (
	"context"
	"slices"
	"strings"
)

// Refreshed is one manifest source fetched again and regenerated with one
// of the --kind filters it was vendored with.
type Refreshed struct {
	Source  string
	Filter  KindFilter
	Gen     *Generated // nil when every kind of the filter is gone upstream
	Changed []string   // import paths whose file under the module differs
	Stale   []Stale    // packages of the source the manifest no longer has
}

// Stale is a vendored package its source no longer ships: a kind, or one
// version of a kind, that upstream dropped.
type Stale struct {
	Path  string
	Kinds string // the kinds the package was vendored for, for the report
}

// Refresh re-fetches every URL and path source in the lock and regenerates
// without writing, once per --kind filter (docs/design.md, "vendor update").
func Refresh(ctx context.Context, moduleRoot string, warn func(source, skipped string)) (checked int, out []Refreshed, err error) {
	lock, err := ReadLock(moduleRoot)
	if err != nil {
		return 0, nil, err
	}
	for _, source := range lock.Sources() {
		if ParseSource(source).FromFleet() {
			continue
		}
		checked++
		manifest, err := ReadManifest(ctx, moduleRoot, source)
		if err != nil {
			return checked, nil, err
		}
		filters, err := KindFilters(moduleRoot, lock, source)
		if err != nil {
			return checked, nil, err
		}
		generated := map[string]bool{}
		// From the manifest itself: a pass whose only kind is the malformed
		// CRD generates nothing and so reports nothing.
		_, unusable, err := Extract(manifest)
		if err != nil {
			return checked, nil, err
		}
		malformed := len(unusable) > 0
		for _, sk := range unusable {
			warn(source, sk)
		}
		var passes []Refreshed
		for _, filter := range filters {
			gen, _, err := GenerateFiltered(manifest, source, filter)
			if err != nil {
				return checked, nil, err
			}
			r := Refreshed{Source: source, Filter: filter, Gen: gen}
			if gen != nil {
				gen.KeepFleet = true
				for _, sk := range gen.Skipped {
					if !slices.Contains(unusable, sk) {
						malformed = true
						warn(source, sk)
					}
				}
				// A package new to the lock that two filters both name is
				// the first pass's.
				for _, p := range gen.Paths() {
					if generated[p] {
						gen.Drop(p)
					}
					generated[p] = true
				}
				r.Changed = gen.Changed(moduleRoot)
			}
			passes = append(passes, r)
		}
		if !malformed && len(passes) > 0 {
			for _, p := range lock.Packages(source) {
				if !generated[p] {
					passes[0].Stale = append(passes[0].Stale, Stale{Path: p, Kinds: strings.Join(lock.Schemas[p].Kinds, ", ")})
				}
			}
		}
		out = append(out, slices.DeleteFunc(passes, func(r Refreshed) bool { return len(r.Changed) == 0 && len(r.Stale) == 0 })...)
	}
	return checked, out, nil
}
