// Package schema checks rendered Kubernetes objects: field names, types and
// required fields, against the built-in kinds of a Kubernetes release
// (Kubernetes), a CRD manifest (FromCRD) or a vendored CUE schema (FromCUE).
package schema

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
)

// Schema is the part of an OpenAPI schema a check reads. The zero value
// accepts anything.
type Schema struct {
	Ref         string             `json:"$ref"`
	Type        string             `json:"type"`
	Format      string             `json:"format"`
	Properties  map[string]*Schema `json:"properties"`
	Required    []string           `json:"required"`
	Items       *Schema            `json:"items"`
	Additional  *Additional        `json:"additionalProperties"`
	Enum        []any              `json:"enum"`
	Default     json.RawMessage    `json:"default"`
	Preserve    bool               `json:"x-kubernetes-preserve-unknown-fields"`
	Embedded    bool               `json:"x-kubernetes-embedded-resource"`
	IntOrString bool               `json:"x-kubernetes-int-or-string"`

	// defs resolves Ref; set on the schema a check starts from.
	defs func(string) *Schema
}

// Additional is additionalProperties: a schema, or a boolean.
type Additional struct{ Schema }

func (a *Additional) UnmarshalJSON(b []byte) error {
	if string(b) == "true" || string(b) == "false" {
		return nil
	}
	return json.Unmarshal(b, &a.Schema)
}

// Problem is one thing wrong with an object.
type Problem struct {
	Path    string `json:"path"` // spec.containers[0].image
	Message string `json:"message"`
}

func (p Problem) String() string {
	if p.Path == "" {
		return p.Message
	}
	return p.Path + ": " + p.Message
}

// Check lists what is wrong with obj, decoded from JSON or YAML, in a stable
// order. No message holds a value of the object: it may be a Secret.
func (s *Schema) Check(obj any) []Problem {
	c := checker{defs: s.defs}
	c.value("", obj, s)
	return c.problems
}

type checker struct {
	defs     func(string) *Schema
	problems []Problem
}

func (c *checker) add(path, format string, args ...any) {
	c.problems = append(c.problems, Problem{Path: path, Message: fmt.Sprintf(format, args...)})
}

func (c *checker) value(path string, v any, s *Schema) {
	for s != nil && s.Ref != "" {
		// The API accepts a number for a quantity: `cpu: 1`.
		if s.Ref == quantity {
			s = &Schema{IntOrString: true}
			break
		}
		if c.defs == nil {
			return
		}
		s = c.defs(s.Ref)
	}
	// The API server drops a null field.
	if s == nil || v == nil {
		return
	}
	if s.IntOrString || s.Format == "int-or-string" {
		switch v.(type) {
		case map[string]any, []any, bool:
			c.add(path, "must be a number or a string, not %s", typeOf(v))
		}
		return
	}
	if s.Type != "" && !is(v, s.Type) {
		c.add(path, "must be %s, not %s", article(s.Type), typeOf(v))
		return
	}
	if len(s.Enum) > 0 && !slices.ContainsFunc(s.Enum, func(e any) bool { return fmt.Sprint(e) == fmt.Sprint(v) }) {
		var all []string
		for _, e := range s.Enum {
			all = append(all, fmt.Sprintf("%q", fmt.Sprint(e)))
		}
		c.add(path, "must be one of %s", strings.Join(all, ", "))
	}
	switch v := v.(type) {
	case []any:
		for i, e := range v {
			c.value(fmt.Sprintf("%s[%d]", path, i), e, s.Items)
		}
	case map[string]any:
		c.object(path, v, s)
	}
}

func (c *checker) object(path string, m map[string]any, s *Schema) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch p, known := s.Properties[k]; {
		case known:
			c.value(join(path, k), m[k], p)
		case s.Additional != nil:
			c.value(join(path, k), m[k], &s.Additional.Schema)
		case s.Preserve, len(s.Properties) == 0:
		case s.Embedded && (k == "apiVersion" || k == "kind" || k == "metadata"):
		default:
			msg := "unknown field"
			if near := nearest(k, s.Properties); near != "" {
				msg += fmt.Sprintf("; did you mean %q?", near)
			}
			c.add(join(path, k), "%s", msg)
		}
	}
	for _, k := range s.Required {
		if v, set := m[k]; set && v != nil {
			continue
		}
		if p := s.Properties[k]; p == nil || len(p.Default) == 0 {
			c.add(join(path, k), "required field is missing")
		}
	}
}

func join(path, k string) string {
	if strings.ContainsAny(k, "./ []") {
		k = fmt.Sprintf("%q", k)
	}
	if path == "" {
		return k
	}
	return path + "." + k
}

func is(v any, typ string) bool {
	got := typeOf(v)
	switch typ {
	case "integer":
		return got == "an integer"
	case "number":
		return got == "a number" || got == "an integer"
	case "string", "boolean", "object", "array":
		return got == article(typ)
	}
	return true
}

func article(typ string) string {
	switch typ {
	case "integer", "object":
		return "an " + typ
	case "array":
		return "a list"
	}
	return "a " + typ
}

func typeOf(v any) string {
	switch v := v.(type) {
	case string:
		return "a string"
	case bool:
		return "a boolean"
	case []any:
		return "a list"
	case map[string]any:
		return "an object"
	case float64:
		if v == math.Trunc(v) {
			return "an integer"
		}
		return "a number"
	}
	return "an integer"
}

// nearest is the property k most likely misspells, or "".
func nearest(k string, props map[string]*Schema) string {
	best, at := "", max(1, len(k)/4)+1
	for _, p := range sortedKeys(props) {
		if d := distance(strings.ToLower(k), strings.ToLower(p)); d < at {
			best, at = p, d
		}
	}
	return best
}

func sortedKeys(m map[string]*Schema) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// distance is the Levenshtein distance.
func distance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		diag := row[0]
		row[0] = i + 1
		for j := range len(b) {
			cost := diag
			if a[i] != b[j] {
				cost++
			}
			diag = row[j+1]
			row[j+1] = min(cost, row[j]+1, row[j+1]+1)
		}
	}
	return row[len(b)]
}
