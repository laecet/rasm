package emit

import (
	"bytes"
	"fmt"
	"strings"

	yamlv3 "gopkg.in/yaml.v3"
)

// decodeObject parses a Doc's text into its top-level mapping. The newline
// Parse trimmed is put back: a block scalar ending the text needs it.
func decodeObject(text string) (*yamlv3.Node, error) {
	var root yamlv3.Node
	if err := yamlv3.Unmarshal([]byte(text+"\n"), &root); err != nil {
		return nil, err
	}
	if root.Kind != yamlv3.DocumentNode || len(root.Content) != 1 || root.Content[0].Kind != yamlv3.MappingNode {
		return nil, fmt.Errorf("not a mapping")
	}
	return root.Content[0], nil
}

// encodeObject is the inverse of decodeObject. Block scalars are written
// double-quoted: yaml.v3 drops a leading blank line from them, and trimming
// the text would drop trailing ones. The canonical pass restores the style.
func encodeObject(m *yamlv3.Node) (string, error) {
	quoteBlocks(m)
	var b bytes.Buffer
	enc := yamlv3.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(m); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return strings.TrimSpace(b.String()), nil
}

func quoteBlocks(n *yamlv3.Node) {
	if n.Style&(yamlv3.LiteralStyle|yamlv3.FoldedStyle) != 0 {
		n.Style = n.Style&^(yamlv3.LiteralStyle|yamlv3.FoldedStyle) | yamlv3.DoubleQuotedStyle
	}
	for _, c := range n.Content {
		quoteBlocks(c)
	}
}

// withoutAliases copies n with every alias replaced by what it names, so that
// a part of a document can stand alone. n must be free of cycles, which
// parseDoc has checked.
func withoutAliases(n *yamlv3.Node) *yamlv3.Node {
	if n.Kind == yamlv3.AliasNode {
		return withoutAliases(n.Alias)
	}
	c := *n
	c.Anchor, c.Content = "", make([]*yamlv3.Node, len(n.Content))
	for i, x := range n.Content {
		c.Content[i] = withoutAliases(x)
	}
	return &c
}
