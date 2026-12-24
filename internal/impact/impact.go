// Package impact says what a change to the fleet does to what it deploys:
// the objects and fields that differ between two deploy trees, with the same
// difference on many clusters reported once.
package impact

import (
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/Masterminds/semver/v3"

	"github.com/laecet/rasm/v2/internal/emit"
)

// What happened to an object or a field.
const (
	Added     = "added"
	Removed   = "removed"
	Modified  = "modified"
	Reordered = "reordered"
	Replaced  = "replaced" // under a name that differs only in its hash
)

// The categories, riskiest first.
const (
	CRD      = "crd"
	Storage  = "storage"
	Access   = "access"
	Chart    = "chart"
	Replicas = "replicas"
	Image    = "image"
	Restart  = "restart"
	Other    = "other"
)

var rank = map[string]int{CRD: 1, Storage: 2, Access: 3, Chart: 4, Replicas: 5, Image: 6, Restart: 7, Other: 8}

// Object is one manifest in a deploy tree.
type Object struct {
	Cluster   string
	Env       string // the cluster's env field, if any
	Component string // "" for a cluster's root and group Applications
	Instance  string // the slug: a group's for its Application, "" for the root's
	Path      string // within the instance: the object's identity
	Namespace string // unless it is the instance's own
	Text      []byte
}

type identity struct{ cluster, instance, path string }

func (o Object) identity() identity { return identity{o.Cluster, o.Instance, o.Path} }

// Target is one instance on one cluster.
type Target struct {
	Cluster  string `json:"cluster"`
	Env      string `json:"env,omitempty"`
	Instance string `json:"instance"`
}

// Change is one difference and everywhere it applies. Without a Field it is
// about the whole object.
type Change struct {
	Category  string `json:"category"`
	Change    string `json:"change"`
	Component string `json:"component"`
	Kind      string `json:"kind"`
	Group     string `json:"group,omitempty"`
	// Namespace of the object, unless it is its instance's own.
	Namespace string `json:"namespace,omitempty"`
	// Name of the object. "<instance>" (for a root Application, "<cluster>")
	// stands for each target's own name, when only that sets them apart.
	Name  string `json:"name"`
	Field string `json:"field,omitempty"`
	From  any    `json:"from,omitempty"`
	To    any    `json:"to,omitempty"`
	// Omitted says why From and To are left out: "secret" or "long".
	Omitted string `json:"omitted,omitempty"`
	// Holds names the risky settings inside an added or removed value.
	Holds []string `json:"holds,omitempty"`
	// Bump qualifies a chart's version change: "major" or "downgrade".
	Bump string `json:"bump,omitempty"`
	// Targets are the instances it applies to. All stands for every instance
	// of the component that changes, whose list is then left out of the JSON.
	Targets []Target `json:"targets,omitempty"`
	All     bool     `json:"all,omitempty"`

	digest string // of what was omitted, to tell two edits apart
}

// identity is everything that makes two changes the same but where they apply.
func (c Change) identity() string {
	c.Targets = nil
	b, _ := json.Marshal(c) // plain data always encodes
	return string(b) + c.digest
}

// maxValue is the longest value, as JSON, a Change carries.
const maxValue = 200

// Compare lists what differs between two trees, riskiest first.
func Compare(before, after []Object) ([]Change, error) {
	old := map[identity]Object{}
	for _, o := range before {
		old[o.identity()] = o
	}
	g := grouper{index: map[string]int{}}
	var added []Object
	for _, n := range after {
		o, existed := old[n.identity()]
		delete(old, n.identity())
		if !existed {
			added = append(added, n)
		} else if string(o.Text) != string(n.Text) {
			if err := g.modified(o, n); err != nil {
				return nil, err
			}
		}
	}
	// What is left may be the same object under another path.
	type pair struct{ old, new []Object }
	pairs := map[identity]*pair{}
	at := func(o Object) *pair {
		id := o.identity()
		id.path = lastingPath(o)
		if pairs[id] == nil {
			pairs[id] = &pair{}
		}
		return pairs[id]
	}
	for _, o := range old {
		p := at(o)
		p.old = append(p.old, o)
	}
	for _, o := range added {
		p := at(o)
		p.new = append(p.new, o)
	}
	for _, p := range pairs {
		if len(p.old) == 1 && len(p.new) == 1 {
			if err := g.moved(p.old[0], p.new[0]); err != nil {
				return nil, err
			}
			continue
		}
		for _, o := range p.old {
			if err := g.whole(o, Removed); err != nil {
				return nil, err
			}
		}
		for _, o := range p.new {
			if err := g.whole(o, Added); err != nil {
				return nil, err
			}
		}
	}
	return g.sorted(), nil
}

// hashSuffix is what a name generated from its contents ends with: ten
// characters of Kustomize's alphabet, or hex.
var hashSuffix = regexp.MustCompile(`-([2456789bcdfghkmt]{10}|[0-9a-f]{8,10})$`)

// lastingPath is an object's path without what can change while it stays the
// same object: a hash in its name, and whether its own namespace is written.
// Storage keeps its name: another name there is other data.
func lastingPath(o Object) string {
	segs := strings.Split(o.Path, "/")
	if len(segs) != 3 {
		return o.Path
	}
	if o.Namespace == "" {
		segs[0] = emit.ClusterScoped
	}
	if kind, _, _ := strings.Cut(segs[2], "."); categoryOfKind(header{kind: kind}) != Storage {
		segs[1] = nameWithoutHash(segs[1])
	}
	return strings.Join(segs, "/")
}

func nameWithoutHash(name string) string {
	return hashSuffix.ReplaceAllString(name, "-<hash>")
}

// surelyHashed reports whether a name's end can only be a hash: digits alone
// may be a date, and hex letters alone a word.
func surelyHashed(name string) bool {
	h := hashSuffix.FindString(name)
	word := strings.Trim(h, "-abcdef") == ""
	number := strings.Trim(h, "-0123456789") == ""
	return !word && !number
}

// grouper merges the same change on different instances.
type grouper struct {
	changes []Change
	index   map[string]int
}

func (g *grouper) add(o Object, c Change) {
	c.Component = o.Component
	if c.Category != Chart {
		c.Namespace = o.Namespace
	}
	id := c.identity()
	n, seen := g.index[id]
	if !seen {
		n = len(g.changes)
		g.index[id] = n
		g.changes = append(g.changes, c)
	}
	t := Target{o.Cluster, o.Env, o.Instance}
	// Several objects of an instance can make the same change to its chart.
	for _, have := range g.changes[n].Targets {
		if have == t {
			return
		}
	}
	g.changes[n].Targets = append(g.changes[n].Targets, t)
}

// merge joins the changes that differ only in objects named after their
// instance, as podinfo's and podinfo-canary's ConfigMap.
func (g *grouper) merge() {
	index := map[string]int{}
	var out []Change
	for _, c := range g.changes {
		name, ok := generic(c)
		if !ok || c.Category == Chart {
			out = append(out, c)
			continue
		}
		like := c
		like.Name = name
		id := like.identity()
		if n, seen := index[id]; seen {
			out[n].Name = name
			out[n].Targets = append(out[n].Targets, c.Targets...)
			continue
		}
		index[id] = len(out)
		out = append(out, c)
	}
	g.changes = out
}

// generic is a change's object name with the instance's taken out, if every
// target's object is named after its instance.
func generic(c Change) (string, bool) {
	name := ""
	for _, t := range c.Targets {
		own, stand := t.Instance[strings.LastIndex(t.Instance, "/")+1:], "<instance>"
		if t.Instance == "" {
			own, stand = t.Cluster, "<cluster>"
		}
		rest, ok := strings.CutPrefix(c.Name, own)
		if !ok || rest != "" && rest[0] != '-' || name != "" && name != stand+rest {
			return "", false
		}
		name = stand + rest
	}
	return name, name != ""
}

type header struct{ kind, group, namespace, name string }

func headerOf(o Object) (header, map[string]any, error) {
	m, err := decode(o.Text)
	if err != nil {
		return header{}, nil, fmt.Errorf("%s/%s: %s: %w", o.Cluster, o.Instance, o.Path, err)
	}
	h := header{}
	h.kind, _ = m["kind"].(string)
	if api, _ := m["apiVersion"].(string); strings.Contains(api, "/") {
		h.group, _, _ = strings.Cut(api, "/")
	}
	meta, _ := m["metadata"].(map[string]any)
	h.name, _ = meta["name"].(string)
	h.namespace, _ = meta["namespace"].(string)
	return h, m, nil
}

func (g *grouper) whole(o Object, what string) error {
	h, _, err := headerOf(o)
	if err != nil {
		return err
	}
	g.add(o, Change{Category: categoryOfKind(h), Change: what, Kind: h.kind, Group: h.group, Name: h.name})
	return nil
}

// moved is an object that may be the same under another path: replaced, if a
// hash in its name is what differs.
func (g *grouper) moved(o, n Object) error {
	h, _, err := headerOf(n)
	if err != nil {
		return err
	}
	was, is := path.Base(path.Dir(o.Path)), path.Base(path.Dir(n.Path))
	if was != is && !surelyHashed(was) && !surelyHashed(is) {
		if err := g.whole(o, Removed); err != nil {
			return err
		}
		return g.whole(n, Added)
	}
	if was != is {
		g.add(n, Change{Category: categoryOfKind(h), Change: Replaced, Kind: h.kind, Group: h.group, Name: nameWithoutHash(h.name)})
	}
	return g.modified(o, n)
}

func (g *grouper) modified(o, n Object) error {
	was, before, err := headerOf(o)
	if err != nil {
		return err
	}
	h, after, err := headerOf(n)
	if err != nil {
		return err
	}
	// One path can hold another object: an Application's does not say its name.
	if o.Path == n.Path && was != h {
		if err := g.whole(o, Removed); err != nil {
			return err
		}
		return g.whole(n, Added)
	}
	renamed := was.name != h.name
	if renamed {
		h.name = nameWithoutHash(h.name)
	}
	bumped := g.chart(n, chartLabel(before), chartLabel(after))
	restarted := restarts(h, after) && !reflect.DeepEqual(template(before), template(after))
	diff(nil, before, after, func(c change) {
		if noise(c.path, bumped, restarted) || renamed && fieldPath(c.path) == "metadata.name" {
			return
		}
		out := Change{Change: c.kind, Kind: h.kind, Group: h.group, Name: h.name, Field: fieldPath(c.path)}
		out.Category, out.Holds = category(h, c)
		if c.kind != Reordered {
			if out.Omitted = omit(c); out.Omitted == "" {
				out.From, out.To = c.from, c.to
			} else {
				out.digest = digest([]any{c.from, c.to})
			}
		}
		g.add(n, out)
	})
	if restarted {
		g.add(n, Change{Category: Restart, Change: Modified, Kind: h.kind, Group: h.group, Name: h.name})
	}
	return nil
}

// omit says why a change's values cannot be shown, if so.
func omit(c change) string {
	if holdsHidden(c.from) || holdsHidden(c.to) {
		return "secret"
	}
	for _, v := range []any{c.from, c.to} {
		var b strings.Builder
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(v) // plain data always encodes
		if b.Len()-1 > maxValue {
			return "long"
		}
	}
	return ""
}

var chartName = regexp.MustCompile(`^(.+?)-(v?[0-9]+\.[0-9]+.*)$`)

const chartLabelKey = "helm.sh/chart"

func chartLabel(m map[string]any) string {
	meta, _ := m["metadata"].(map[string]any)
	labels, _ := meta["labels"].(map[string]any)
	s, _ := labels[chartLabelKey].(string)
	return s
}

// chart records a chart's new version, read from the label charts put on
// their objects, and reports whether there is one.
func (g *grouper) chart(o Object, before, after string) bool {
	a, b := chartName.FindStringSubmatch(before), chartName.FindStringSubmatch(after)
	if before == after || a == nil || b == nil || a[1] != b[1] {
		return false
	}
	// A label value cannot hold the + of a version's build metadata.
	from, to := strings.ReplaceAll(a[2], "_", "+"), strings.ReplaceAll(b[2], "_", "+")
	g.add(o, Change{Category: Chart, Change: Modified, Kind: "Chart", Name: a[1], From: from, To: to, Bump: bump(from, to)})
	return true
}

func bump(from, to string) string {
	a, err := semver.NewVersion(from)
	if err != nil {
		return ""
	}
	b, err := semver.NewVersion(to)
	switch {
	case err != nil:
		return ""
	case b.LessThan(a):
		return "downgrade"
	case b.Major() > a.Major():
		return "major"
	}
	return ""
}

// noise is a field that only repeats another change: a bumped chart's version
// labels, a restart's checksums, a CRD's generator stamp.
func noise(path []string, bumped, restarted bool) bool {
	if len(path) < 3 {
		return false
	}
	key, parent := path[len(path)-1], path[len(path)-2]
	switch parent {
	case "labels":
		// Kubernetes refuses any change to a volumeClaimTemplate.
		return bumped && (key == chartLabelKey || key == "app.kubernetes.io/version") && !slices.Contains(path, "volumeClaimTemplates")
	case "annotations":
		return restarted && path[1] == "template" && strings.HasPrefix(key, "checksum/") || key == "controller-gen.kubebuilder.io/version"
	}
	return false
}

// restarts reports whether a new pod template replaces the object's pods.
func restarts(h header, m map[string]any) bool {
	switch h.group + "/" + h.kind {
	case "apps/Deployment", "argoproj.io/Rollout":
		return true
	case "apps/StatefulSet", "apps/DaemonSet":
		spec, _ := m["spec"].(map[string]any)
		strategy, _ := spec["updateStrategy"].(map[string]any)
		return strategy["type"] != "OnDelete"
	}
	return false
}

func template(m map[string]any) any {
	spec, _ := m["spec"].(map[string]any)
	return spec["template"]
}

func categoryOfKind(h header) string {
	switch {
	case h.kind == "CustomResourceDefinition":
		return CRD
	case h.kind == "PersistentVolumeClaim", h.kind == "PersistentVolume", h.kind == "StorageClass":
		return Storage
	case h.group == "rbac.authorization.k8s.io":
		return Access
	}
	return Other
}

// accessKeys are the pod settings that reach outside the pod.
var accessKeys = map[string]bool{"securityContext": true, "privileged": true, "hostNetwork": true, "hostPID": true, "hostIPC": true, "hostPath": true}

// category sorts a change by its field, or by what the value holds, and names
// the access settings in that value.
func category(h header, c change) (string, []string) {
	if of := categoryOfKind(h); of != Other {
		return of, nil
	}
	found := map[string]bool{}
	access(c.from, found)
	access(c.to, found)
	holds := slices.Sorted(maps.Keys(found))
	for _, p := range c.path {
		switch {
		case p == "volumeClaimTemplates", p == "persistentVolumeClaimRetentionPolicy":
			return Storage, holds
		case accessKeys[p]:
			return Access, holds
		}
	}
	if len(holds) > 0 {
		return Access, holds
	}
	switch c.path[len(c.path)-1] {
	case "replicas", "minReplicas", "maxReplicas":
		return Replicas, nil
	case "image":
		return Image, nil
	}
	return Other, nil
}

// access collects the access settings v holds, unless turned off.
func access(v any, found map[string]bool) {
	switch v := v.(type) {
	case []any:
		for _, x := range v {
			access(x, found)
		}
	case map[string]any:
		for k, x := range v {
			if accessKeys[k] && x != false && x != nil {
				found[k] = true
			}
			access(x, found)
		}
	}
}

func (g *grouper) sorted() []Change {
	g.merge()
	all := map[string]map[Target]bool{}
	for _, c := range g.changes {
		if all[c.Component] == nil {
			all[c.Component] = map[Target]bool{}
		}
		for _, t := range c.Targets {
			all[c.Component][t] = true
		}
	}
	for i := range g.changes {
		g.changes[i].All = len(g.changes[i].Targets) == len(all[g.changes[i].Component])
		ts := g.changes[i].Targets
		sort.Slice(ts, func(a, b int) bool {
			if ts[a].Cluster != ts[b].Cluster {
				return ts[a].Cluster < ts[b].Cluster
			}
			return ts[a].Instance < ts[b].Instance
		})
	}
	key := func(c Change) string {
		b, _ := json.Marshal([]any{c.Component, c.Kind, c.Group, c.Name, c.Namespace, c.Field, c.Change, c.From, c.To, c.Omitted, c.Targets, c.digest})
		return string(b)
	}
	sort.Slice(g.changes, func(i, j int) bool {
		a, b := g.changes[i], g.changes[j]
		if x, y := order(a), order(b); x != y {
			return x < y
		}
		return key(a) < key(b)
	})
	return g.changes
}

// order puts whole objects that go first, then the categories, in each what
// goes before the rest.
func order(c Change) int {
	n := 2 * rank[c.Category]
	switch {
	case c.Change == Removed && c.Field == "":
		return n - 2*len(rank)
	case c.Change == Removed && c.Category != Other:
		return n
	}
	return n + 1
}
