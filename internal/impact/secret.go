package impact

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
)

// hidden stands for a value that must not be shown, by its digest: enough to
// tell two apart.
type hidden string

func digest(v any) string {
	b, _ := json.Marshal(v) // plain data always encodes
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// secretText is a manifest of a Secret kept in a string, as in the
// last-applied-configuration annotation.
var secretText = regexp.MustCompile(`(?m)["']?\bkind["']?\s*:\s*["']?Secret\b`)

// conceal hides the values of every Secret in v, itself or one that another
// object wraps.
func conceal(v any) any {
	switch v := v.(type) {
	case string:
		if secretText.MatchString(v) {
			return hidden(digest(v))
		}
	case []any:
		for n := range v {
			v[n] = conceal(v[n])
		}
	case map[string]any:
		if v["kind"] == "Secret" {
			hideValues(v, "data")
			hideValues(v, "stringData")
			if meta, ok := v["metadata"].(map[string]any); ok {
				hideValues(meta, "annotations")
			}
		}
		for k := range v {
			v[k] = conceal(v[k])
		}
	}
	return v
}

// hideValues hides what m holds under key, leaving the names of its fields.
func hideValues(m map[string]any, key string) {
	switch v := m[key].(type) {
	case nil:
	case map[string]any:
		for k := range v {
			v[k] = hidden(digest(v[k]))
		}
	default:
		m[key] = hidden(digest(v))
	}
}

// holdsHidden reports whether any part of v is hidden.
func holdsHidden(v any) bool {
	switch v := v.(type) {
	case hidden:
		return true
	case []any:
		for _, x := range v {
			if holdsHidden(x) {
				return true
			}
		}
	case map[string]any:
		for _, x := range v {
			if holdsHidden(x) {
				return true
			}
		}
	}
	return false
}
