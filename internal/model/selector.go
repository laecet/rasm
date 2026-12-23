package model

import (
	"fmt"
	"strings"
)

// Selector picks clusters by their fields: `env=prod`, `cloud!=aws`, or
// several joined by commas, all of which must hold. Keys are the flattened
// cluster fields (see Cluster.Fields), so nested records read `a.b`.
type Selector []term

type term struct {
	key, value string
	negate     bool
}

// ParseSelector parses one --select argument.
func ParseSelector(s string) (Selector, error) {
	var sel Selector
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		var k, v string
		var neg bool
		switch i := strings.Index(part, "!="); {
		case i > 0:
			k, v, neg = part[:i], part[i+2:], true
		default:
			j := strings.Index(part, "=")
			if j <= 0 || strings.ContainsAny(part[:j], "!<>") {
				return nil, fmt.Errorf("selector %q: want key=value or key!=value", part)
			}
			k, v = part[:j], part[j+1:]
		}
		sel = append(sel, term{strings.TrimSpace(k), strings.TrimSpace(v), neg})
	}
	if len(sel) == 0 {
		return nil, fmt.Errorf("selector %q: empty", s)
	}
	return sel, nil
}

// Match reports whether every term holds for the cluster. A key the cluster
// does not have equals nothing, so `key!=x` matches it and `key=x` does not.
func (sel Selector) Match(cl Cluster) bool {
	for _, t := range sel {
		got, ok := cl.Fields[t.key]
		eq := ok && got == t.value
		if eq == t.negate {
			return false
		}
	}
	return true
}
