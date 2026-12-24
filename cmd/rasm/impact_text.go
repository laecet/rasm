package main

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/laecet/rasm/v2/internal/impact"
	"github.com/laecet/rasm/v2/internal/ui"
)

// maxImpactLines is how many changes of one sort are listed per component.
const maxImpactLines = 12

func targets(changes []impact.Change) []impact.Target {
	seen := map[impact.Target]bool{}
	var out []impact.Target
	for _, c := range changes {
		for _, t := range c.Targets {
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Cluster != out[b].Cluster {
			return out[a].Cluster < out[b].Cluster
		}
		return out[a].Instance < out[b].Instance
	})
	return out
}

// byComponent splits changes, sorted by risk, by component: the names in the
// order of their riskiest change.
func byComponent(changes []impact.Change) ([]string, map[string][]impact.Change) {
	var names []string
	by := map[string][]impact.Change{}
	for _, c := range changes {
		if _, seen := by[c.Component]; !seen {
			names = append(names, c.Component)
		}
		by[c.Component] = append(by[c.Component], c)
	}
	return names, by
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// clusterCount is "3 clusters (1 prod, 2 dev)".
func clusterCount(ts []impact.Target) string {
	envs := map[string]string{}
	for _, t := range ts {
		envs[t.Cluster] = t.Env
	}
	n := map[string]int{}
	for _, e := range envs {
		n[e]++
	}
	s := plural(len(envs), "cluster")
	var parts []string
	for e, k := range n {
		if e != "" {
			parts = append(parts, fmt.Sprintf("%d %s", k, e))
		}
	}
	sort.Strings(parts)
	if len(parts) > 0 {
		s += " (" + strings.Join(parts, ", ") + ")"
	}
	return s
}

// where names a change's targets, against the ones its component changes on.
func where(ts, all []impact.Target, component string) string {
	if len(ts) != len(all) {
		if s, ok := listed(ts, all, component); ok {
			return s
		}
		if !namesInstances(all, component) {
			return clusterCount(ts)
		}
		return plural(len(ts), "instance") + " on " + clusterCount(ts)
	}
	if len(all) == 1 {
		return ""
	}
	return fmt.Sprintf("all %d", len(all))
}

// maxNamed is how many targets, or else clusters, are named one by one.
const maxNamed = 6

// namesInstances reports whether naming the clusters is not enough: some
// target of the component is not the instance of its name.
func namesInstances(all []impact.Target, component string) bool {
	return slices.ContainsFunc(all, func(t impact.Target) bool { return t.Instance != component })
}

// listed names the targets, or their clusters when that is shorter; ok is
// false if there are too many of both.
func listed(ts, all []impact.Target, component string) (s string, ok bool) {
	instances := namesInstances(all, component)
	var names, clusters []string
	for _, t := range ts {
		n := t.Cluster
		if instances && t.Instance != "" {
			n += "/" + t.Instance
		}
		names = append(names, n)
		if len(clusters) == 0 || clusters[len(clusters)-1] != t.Cluster { // sorted by cluster
			clusters = append(clusters, t.Cluster)
		}
	}
	switch {
	case len(names) <= maxNamed:
		return strings.Join(names, ", "), true
	case len(clusters) <= maxNamed:
		return plural(len(ts), "instance") + " on " + strings.Join(clusters, ", "), true
	}
	return "", false
}

// printable spells out what a terminal would act on: the values come from the
// branch under review.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return '⏎'
		case r < ' ':
			return '␀' + r // ␛ for ESC, ␍ for CR
		case !unicode.IsPrint(r):
			return unicode.ReplacementChar
		}
		return r
	}, s)
}

// composite is a map or a list, shown in full only for permissions.
func composite(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return true
	}
	return false
}

func shown(v any) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return asJSON(v)
}

func asJSON(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v) // plain data always encodes
	return strings.TrimSpace(b.String())
}

// delta is a change's values, a common image name said once.
func delta(c impact.Change) string {
	switch {
	case c.Omitted == "secret":
		return c.Change + " (secret value not shown)"
	case c.Omitted == "long" && c.Change == impact.Modified:
		return "modified (long)"
	case c.Change == impact.Reordered:
		return "order changed"
	case c.Omitted == "long", c.Category != impact.Access && (composite(c.From) || composite(c.To)):
		return c.Change
	case c.Change == impact.Added:
		return "+ " + shown(c.To)
	case c.Change == impact.Removed:
		return "- " + shown(c.From)
	}
	from, to := shown(c.From), shown(c.To)
	if from == to { // 80 and "80"
		from, to = asJSON(c.From), asJSON(c.To)
	}
	a, aok := c.From.(string)
	b, bok := c.To.(string)
	if c.Category == impact.Image && aok && bok {
		// The digest only says something when the tag does not.
		oldTag, _, _ := strings.Cut(a, "@")
		newTag, _, _ := strings.Cut(b, "@")
		if oldTag != newTag {
			from, to = oldTag, newTag
		}
		// A colon before the last slash is a registry's port.
		i, j := strings.LastIndex(from, ":"), strings.LastIndex(to, ":")
		if i > strings.LastIndex(from, "/") && j > strings.LastIndex(to, "/") && from[:i] == to[:j] {
			return from + " → " + to[j+1:]
		}
	}
	return from + " → " + to
}

func shortField(f string) string {
	return strings.TrimPrefix(strings.TrimPrefix(f, "spec.template.spec."), "spec.")
}

func printImpact(w io.Writer, res *impactReport) {
	st := ui.NewStyles()
	if len(res.Changes) == 0 {
		fmt.Fprintf(w, "no change to what %s deploys · %s\n", res.From, plural(res.Instances, "instance"))
		return
	}
	names, by := byComponent(res.Changes)
	for _, name := range names {
		printComponent(w, st, name, by[name])
	}
	removed := 0
	for _, c := range res.Changes {
		if c.Field == "" && c.Change == impact.Removed {
			removed += len(c.Targets)
		}
	}
	total := plural(res.Changed, "instance") + " changed"
	if n := len(targets(by[""])); n > 0 {
		total += " · " + plural(n, "root or group Application") + " changed"
	}
	if removed > 0 {
		total += " · " + st.Warn.Render(plural(removed, "object")+" removed")
	} else {
		total += " · nothing removed"
	}
	fmt.Fprintf(w, "%s · compared with %s (%s)\n", total, res.From, res.Commit[:min(9, len(res.Commit))])
}

func printComponent(w io.Writer, st ui.Styles, name string, changes []impact.Change) {
	all := targets(changes)
	title, count := name, plural(len(all), "instance")
	if name == "" {
		title, count = "root and group Applications", fmt.Sprint(len(all))
	}
	fmt.Fprintf(w, "%s  %s on %s\n", st.Title.Render(printable(title)), count, printable(clusterCount(all)))
	on, ok := listed(all, all, name)
	if !ok {
		on = "--json lists them"
	}
	fmt.Fprintf(w, "  %s\n\n", st.Dim.Render(printable(on)))
	var keys []string
	lines := map[string][][3]string{} // object, text, where
	seen := map[[3]string]bool{}
	for _, c := range changes {
		key, object, text := row(c)
		object, text = printable(object), printable(text)
		at := printable(where(c.Targets, all, name))
		if at != "" {
			at = "  " + st.Dim.Render("["+at+"]")
		}
		// An image several containers share.
		if id := [3]string{object, text, at}; c.Category == impact.Image {
			if seen[id] {
				continue
			}
			seen[id] = true
		}
		if lines[key] == nil {
			keys = append(keys, key)
		}
		lines[key] = append(lines[key], [3]string{object, text, at})
	}
	for _, key := range keys {
		label, last := fmt.Sprintf("%-9s", key), ""
		if key == impact.Removed {
			label = st.Warn.Render(label)
		} else {
			label = st.Key.Render(label)
		}
		for n, l := range lines[key] {
			if n == maxImpactLines {
				fmt.Fprintf(w, "  %9s … and %d more (--json lists all)\n", "", len(lines[key])-n)
				break
			}
			if n > 0 {
				label = strings.Repeat(" ", 9)
			}
			object, text, at := l[0], l[1], l[2]
			if key != "also" {
				fmt.Fprintf(w, "  %s %s%s\n", label, strings.TrimSpace(object+"  "+text), at)
				continue
			}
			// The object once, its fields beneath.
			if object+at != last {
				fmt.Fprintf(w, "  %s %s%s\n", label, object, at)
			}
			fmt.Fprintf(w, "  %9s   %s\n", "", text)
			last = object + at
		}
	}
	fmt.Fprintln(w)
}

// row is a change's label, its object, and what changed.
func row(c impact.Change) (key, object, text string) {
	object = c.Kind + " " + c.Name
	if c.Namespace != "" {
		object += " (" + c.Namespace + ")"
	}
	field := shortField(c.Field)
	switch {
	case c.Category == impact.Chart:
		text = delta(c)
		if c.Bump != "" {
			text += " (" + c.Bump + ")"
		}
		return c.Category, c.Name, text
	case c.Category == impact.Restart:
		return "restarts", object, ""
	case c.Field == "" && c.Category != impact.Other && c.Change != impact.Removed:
		return c.Category, object, c.Change
	case c.Field == "":
		return c.Change, object, ""
	case c.Field == "spec.replicas", c.Category == impact.Image:
		return c.Category, object, delta(c)
	case c.Category == impact.Other:
		key = "also"
	default:
		key = c.Category
	}
	text = field + ": " + delta(c)
	if len(c.Holds) > 0 {
		text += " (" + strings.Join(c.Holds, ", ") + ")"
	}
	return key, object, text
}
