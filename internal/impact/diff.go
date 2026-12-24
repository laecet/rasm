package impact

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"sort"

	"sigs.k8s.io/yaml"
)

// change is one field that differs between two versions of an object.
type change struct {
	path     []string // map keys, and list items as "[key]"
	kind     string   // Added, Removed, Modified or Reordered
	from, to any
}

// decode reads one manifest, numbers kept as written and Secrets' values hidden.
func decode(text []byte) (map[string]any, error) {
	j, err := yaml.YAMLToJSON(text)
	if err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(j))
	d.UseNumber()
	var m map[string]any
	if err := d.Decode(&m); err != nil {
		return nil, err
	}
	conceal(m)
	return m, nil
}

// opaque marks subtrees reported as a whole: a CRD's schema runs to thousands
// of fields.
func opaque(path []string) bool { return path[len(path)-1] == "openAPIV3Schema" }

func diff(path []string, a, b any, emit func(change)) {
	if reflect.DeepEqual(a, b) {
		return
	}
	at := append([]string{}, path...)
	if len(path) > 0 && opaque(path) {
		emit(change{at, Modified, a, b})
		return
	}
	switch av := a.(type) {
	case map[string]any:
		if bv, ok := b.(map[string]any); ok {
			for _, k := range unionKeys(av, bv) {
				diffEntry(append(at, k), av, bv, k, emit)
			}
			return
		}
	case []any:
		if bv, ok := b.([]any); ok {
			diffList(at, av, bv, emit)
			return
		}
	}
	emit(change{at, Modified, a, b})
}

func diffEntry(path []string, a, b map[string]any, k string, emit func(change)) {
	av, inA := a[k]
	bv, inB := b[k]
	path = append([]string{}, path...)
	switch {
	case !inA:
		emit(change{path, Added, nil, bv})
	case !inB:
		emit(change{path, Removed, av, nil})
	default:
		diff(path, av, bv, emit)
	}
}

// listKeys are the fields that name an item of a Kubernetes list, best first.
var listKeys = []string{"name", "key", "mountPath", "devicePath", "containerPort", "port", "ip", "topologyKey", "type"}

func diffList(path []string, a, b []any, emit func(change)) {
	if am, bm, order, ok := keyed(a, b); ok {
		for _, k := range unionKeys(am, bm) {
			diffEntry(append(path, "["+k+"]"), am, bm, k, emit)
		}
		if order {
			emit(change{path, Reordered, nil, nil})
		}
		return
	}
	gone, came, moved, ok := align(a, b)
	switch plain := scalars(a) && scalars(b); {
	case !ok, plain && (repeats(a, gone) || repeats(b, came)):
		emit(change{path, Modified, a, b})
		return
	case plain:
		for _, n := range gone {
			emit(change{path, Removed, a[n], nil})
		}
		for _, n := range came {
			emit(change{path, Added, nil, b[n]})
		}
	case len(gone) == len(came):
		for i, n := range came {
			diff(append(path, fmt.Sprintf("[%d]", n)), a[gone[i]], b[n], emit)
		}
	default:
		for _, n := range gone {
			emit(change{append(append([]string{}, path...), fmt.Sprintf("[%d]", n)), Removed, a[n], nil})
		}
		for _, n := range came {
			emit(change{append(append([]string{}, path...), fmt.Sprintf("[%d]", n)), Added, nil, b[n]})
		}
	}
	if moved {
		emit(change{path, Reordered, nil, nil})
	}
}

// maxAlign bounds the table align fills, in cells.
const maxAlign = 4_000_000

// align finds the items only a has, those only b has, and whether any that
// both have moved. ok is false for lists too long to tell.
func align(a, b []any) (gone, came []int, moved, ok bool) {
	ka, kb := itemKeys(a), itemKeys(b)
	lo := 0
	for lo < len(ka) && lo < len(kb) && ka[lo] == kb[lo] {
		lo++
	}
	ea, eb := len(ka), len(kb)
	for ea > lo && eb > lo && ka[ea-1] == kb[eb-1] {
		ea, eb = ea-1, eb-1
	}
	ka, kb = ka[lo:ea], kb[lo:eb]
	if len(ka)*len(kb) > maxAlign {
		return nil, nil, false, false
	}
	// common[i][j] is the longest common subsequence of ka[i:] and kb[j:].
	common := make([][]int, len(ka)+1)
	for i := range common {
		common[i] = make([]int, len(kb)+1)
	}
	for i := len(ka) - 1; i >= 0; i-- {
		for j := len(kb) - 1; j >= 0; j-- {
			if ka[i] == kb[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	var outA, outB []int
	for i, j := 0, 0; i < len(ka) || j < len(kb); {
		switch {
		case i < len(ka) && j < len(kb) && ka[i] == kb[j]:
			i, j = i+1, j+1
		case j == len(kb) || i < len(ka) && common[i+1][j] >= common[i][j+1]:
			outA, i = append(outA, i), i+1
		default:
			outB, j = append(outB, j), j+1
		}
	}
	// What is out of both in turn has moved.
	n := map[string]int{}
	for _, j := range outB {
		n[kb[j]]++
	}
	for _, i := range outA {
		if n[ka[i]] > 0 {
			n[ka[i]]--
			moved = true
			continue
		}
		gone = append(gone, lo+i)
	}
	for _, j := range slices.Backward(outB) {
		if n[kb[j]] > 0 {
			n[kb[j]]--
			came = append(came, lo+j)
		}
	}
	slices.Reverse(came)
	return gone, came, moved, true
}

func itemKeys(list []any) []string {
	keys := make([]string, len(list))
	for n, v := range list {
		b, _ := json.Marshal(v) // plain data always encodes
		keys[n] = string(b)
	}
	return keys
}

// repeats reports whether the items at these positions hold one twice.
func repeats(list []any, at []int) bool {
	seen := map[any]bool{}
	for _, n := range at {
		if seen[list[n]] {
			return true
		}
		seen[list[n]] = true
	}
	return false
}

// keyed indexes both lists by the first field that names every item once, and
// reports whether the items they share changed order.
func keyed(a, b []any) (am, bm map[string]any, reordered, ok bool) {
	for _, key := range listKeys {
		am, ao, aok := index(a, key)
		bm, bo, bok := index(b, key)
		if !aok || !bok {
			continue
		}
		return am, bm, !reflect.DeepEqual(shared(ao, bm), shared(bo, am)), true
	}
	return nil, nil, false, false
}

func index(list []any, key string) (map[string]any, []string, bool) {
	m := map[string]any{}
	var order []string
	for _, item := range list {
		o, ok := item.(map[string]any)
		if !ok || !scalar(o[key]) || o[key] == nil {
			return nil, nil, false
		}
		k := fmt.Sprint(o[key])
		if _, dup := m[k]; dup {
			return nil, nil, false
		}
		m[k] = item
		order = append(order, k)
	}
	return m, order, true
}

func shared(order []string, other map[string]any) []string {
	var out []string
	for _, k := range order {
		if _, ok := other[k]; ok {
			out = append(out, k)
		}
	}
	return out
}

func scalar(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return false
	}
	return true
}

func scalars(list []any) bool {
	for _, v := range list {
		if !scalar(v) {
			return false
		}
	}
	return true
}

func unionKeys(a, b map[string]any) []string {
	var keys []string
	for k := range a {
		keys = append(keys, k)
	}
	for k := range b {
		if _, both := a[k]; !both {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

var plainKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// fieldPath writes a path as spec.containers[web].image, a key that would be
// ambiguous as metadata.labels["a.b/c"].
func fieldPath(path []string) string {
	s := ""
	for _, p := range path {
		switch {
		case p[:min(1, len(p))] == "[":
			s += p
		case !plainKey.MatchString(p):
			s += fmt.Sprintf("[%q]", p)
		case s == "":
			s = p
		default:
			s += "." + p
		}
	}
	return s
}
