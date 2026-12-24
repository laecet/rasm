package main

import (
	"bytes"
	"net/url"
	"regexp"
	"slices"

	"github.com/Masterminds/semver/v3"

	"github.com/laecet/rasm/v2/internal/crd"
	"github.com/laecet/rasm/v2/internal/model"
)

// duplicate is a CRD a source ships that is vendored from another source.
type duplicate struct {
	source, path, owner string
	byHand              bool // the owner is a manifest vendored with `rasm vendor crds -f`
}

// fleetSource is what choosing an owner needs of a source: its place in the
// fleet's order and, for a chart, which chart it is and at what version.
type fleetSource struct {
	index          int
	chart, version string
}

// chooseOwners picks each CRD's one source and drops it from the other gens
// (docs/design.md, "Who owns a shared CRD"); shippers feeds the lock's `also`.
func chooseOwners(order []string, gens map[string]*crd.Generated, lock crd.Lock, ran map[string]bool, fleet map[string]fleetSource, handVendored func(path string) bool) (dups []duplicate, shippers map[string][]string) {
	candidates := map[string][]string{} // import path -> the running sources that ship it, in order
	var paths []string
	for _, label := range order {
		for _, k := range gens[label].Paths() {
			if candidates[k] == nil {
				paths = append(paths, k)
			}
			candidates[k] = append(candidates[k], label)
		}
	}
	// newerOutside is, per source of this run, the fleet's newer versions
	// of its chart that are outside the run.
	newerOutside := map[string][]string{}
	for _, label := range order {
		for other, f := range fleet {
			if !ran[other] && newerChart(f, fleet[label]) {
				newerOutside[label] = append(newerOutside[label], other)
			}
		}
	}
	for _, k := range paths {
		locked := lock.Schemas[k]
		_, inFleet := fleet[locked.Source]
		// Vendored by hand: stays with its manifest while its file is there.
		if locked.Source != "" && !inFleet && !locked.FromFleet() && handVendored(k) {
			for _, label := range candidates[k] {
				gens[label].Drop(k)
				dups = append(dups, duplicate{source: label, path: k, owner: locked.Source, byHand: true})
			}
			continue
		}
		// The sources outside the run that the lock says ship it too.
		pool := slices.Clone(candidates[k])
		for _, outside := range append([]string{locked.Source}, locked.Also...) {
			if _, in := fleet[outside]; in && !ran[outside] && !slices.Contains(pool, outside) {
				pool = append(pool, outside)
			}
		}
		// A newer version of a candidate chart outside the run competes too,
		// unless the lock gives the package to this run or to no fleet source.
		if locked.Source != "" && !ran[locked.Source] && (inFleet || locked.FromFleet()) {
			for _, c := range candidates[k] {
				for _, label := range newerOutside[c] {
					if !slices.Contains(pool, label) {
						pool = append(pool, label)
					}
				}
			}
		}
		owner := first(pool, fleet)
		for _, label := range candidates[k] {
			if label == owner {
				continue
			}
			// Nothing to report when the owner ships the very same CRD.
			same := gens[owner] != nil && bytes.Equal(gens[owner].Input[k], gens[label].Input[k])
			gens[label].Drop(k)
			if ran[owner] && !same && !sameChart(fleet[label], fleet[owner]) {
				dups = append(dups, duplicate{source: label, path: k, owner: owner})
			}
		}
	}
	return dups, candidates
}

// first is the source of pool earliest in the fleet's order, a chart standing
// at its earliest version's place, never one pool holds a newer version of.
func first(pool []string, fleet map[string]fleetSource) string {
	rank := func(label string) int {
		at := fleet[label].index
		for _, other := range fleet {
			if sameChart(other, fleet[label]) && other.index < at {
				at = other.index
			}
		}
		return at
	}
	best := ""
	for _, label := range pool {
		if slices.ContainsFunc(pool, func(other string) bool { return newerChart(fleet[other], fleet[label]) }) {
			continue
		}
		if best == "" || rank(label) < rank(best) || rank(label) == rank(best) && fleet[label].index < fleet[best].index {
			best = label
		}
	}
	return best
}

// sameChart reports whether two sources are one chart, at any versions.
func sameChart(a, b fleetSource) bool { return a.chart != "" && a.chart == b.chart }

// newerChart reports whether a is the same chart as b at a newer semantic
// version; a branch or a commit is neither newer nor older.
func newerChart(a, b fleetSource) bool {
	if !sameChart(a, b) {
		return false
	}
	va, erra := semver.NewVersion(a.version)
	vb, errb := semver.NewVersion(b.version)
	return erra == nil && errb == nil && va.GreaterThan(vb)
}

// versionInPath finds the versions in a URL's path: 1.2.3, v1.2.3, and a
// pre-release such as 1.2.3-rc.1, which stops before a file extension.
var versionInPath = regexp.MustCompile(`v?\d+\.\d+\.\d+(-[0-9A-Za-z]+(\.\d+)*)?`)

// urlChart splits an archive URL into what stays the same between versions
// and the version, the last one in the path. The host is never a version.
func urlChart(raw string) (identity, version string) {
	u, err := url.Parse(raw)
	if err != nil || u.Path == "" {
		return raw, ""
	}
	all := versionInPath.FindAllString(u.Path, -1)
	if len(all) == 0 {
		return raw, ""
	}
	return u.Scheme + "://" + u.Host + versionInPath.ReplaceAllString(u.Path, "*"), all[len(all)-1]
}

// chartIdentity names the chart c is whatever its version, and that version;
// a git or URL chart's label carries the version inside its origin.
func chartIdentity(c model.Chart) (chart, version string) {
	switch {
	case c.Git != nil:
		return c.Name + "\x00git\x00" + c.Git.URL + "\x00" + c.Git.Path, c.Git.Ref
	case c.URL != "":
		id, v := urlChart(c.URL)
		return c.Name + "\x00url\x00" + id, v
	case c.Path != "":
		return c.Name + "\x00path\x00" + c.Path, ""
	}
	return c.Name + "\x00repo\x00" + c.Repo, c.Version
}
