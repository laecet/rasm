package emit

import (
	"fmt"
	"strings"

	yamlv3 "gopkg.in/yaml.v3"
)

const syncOptionsKey = "argocd.argoproj.io/sync-options"

// WithCRDSyncOptions merges opts into the sync-options annotation of every
// CustomResourceDefinition in docs, keeping the options already there and
// their order. Edited through yaml.v3 nodes so that scalars keep their
// literal form: a CRD's int64 bounds would not survive a float64 round trip.
func WithCRDSyncOptions(docs []Doc, opts []string) ([]Doc, error) {
	if len(opts) == 0 {
		return docs, nil
	}
	out := make([]Doc, len(docs))
	for i, d := range docs {
		out[i] = d
		if d.Kind != "CustomResourceDefinition" || d.Group != "apiextensions.k8s.io" {
			continue
		}
		text, err := mergeSyncOptions(d.Text, opts)
		if err != nil {
			return nil, fmt.Errorf("CustomResourceDefinition %s: %w", d.Name, err)
		}
		out[i].Text = text
	}
	return out, nil
}

func mergeSyncOptions(text string, opts []string) (string, error) {
	root, err := decodeObject(text)
	if err != nil {
		return "", err
	}
	ann := mapping(mapping(root, "metadata"), "annotations")
	cur := value(ann, syncOptionsKey)
	var have []string
	if cur != nil {
		for _, o := range strings.Split(cur.Value, ",") {
			if o = strings.TrimSpace(o); o != "" {
				have = append(have, o)
			}
		}
	}
	merged := have
	for _, o := range opts {
		if !contains(merged, o) {
			merged = append(merged, o)
		}
	}
	if cur != nil && len(merged) == len(have) {
		return text, nil
	}
	joined := strings.Join(merged, ",")
	if cur != nil {
		cur.Value = joined
		cur.Tag = "!!str"
		cur.Style = 0
	} else {
		ann.Content = append(ann.Content,
			&yamlv3.Node{Kind: yamlv3.ScalarNode, Tag: "!!str", Value: syncOptionsKey},
			&yamlv3.Node{Kind: yamlv3.ScalarNode, Tag: "!!str", Value: joined})
	}
	return encodeObject(root)
}

// mapping returns the mapping under key in m, creating it when it is absent
// or null.
func mapping(m *yamlv3.Node, key string) *yamlv3.Node {
	if v := value(m, key); v != nil {
		if v.Kind == yamlv3.MappingNode {
			return v
		}
		*v = yamlv3.Node{Kind: yamlv3.MappingNode, Tag: "!!map"}
		return v
	}
	v := &yamlv3.Node{Kind: yamlv3.MappingNode, Tag: "!!map"}
	m.Content = append(m.Content, &yamlv3.Node{Kind: yamlv3.ScalarNode, Tag: "!!str", Value: key}, v)
	return v
}

func value(m *yamlv3.Node, key string) *yamlv3.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}
