package emit

import (
	"strings"
	"testing"
)

func crd(meta string) Doc {
	return Doc{Kind: "CustomResourceDefinition", Group: "apiextensions.k8s.io", Name: "widgets.example.com",
		Text: "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata:\n  name: widgets.example.com\n" + meta +
			"spec:\n  versions:\n  - schema:\n      openAPIV3Schema:\n        properties:\n          n:\n            maximum: 9223372036854775807\n            type: integer\n"}
}

func annotation(t *testing.T, d Doc) string {
	t.Helper()
	for _, line := range strings.Split(d.Text, "\n") {
		if l := strings.TrimSpace(line); strings.HasPrefix(l, syncOptionsKey+":") {
			return strings.TrimSpace(strings.TrimPrefix(l, syncOptionsKey+":"))
		}
	}
	return ""
}

func TestWithCRDSyncOptions(t *testing.T) {
	cm := Doc{Kind: "ConfigMap", Name: "c", Text: "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: c\n"}
	cases := []struct {
		name, meta, want string
	}{
		{"no annotations", "", "Prune=false"},
		{"null annotations", "  annotations:\n", "Prune=false"},
		{"other annotations", "  annotations:\n    a: b\n", "Prune=false"},
		{"existing options kept first", "  annotations:\n    " + syncOptionsKey + ": ServerSideApply=true\n", "ServerSideApply=true,Prune=false"},
		{"already present", "  annotations:\n    " + syncOptionsKey + ": Prune=false, ServerSideApply=true\n", "Prune=false, ServerSideApply=true"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			docs, err := WithCRDSyncOptions([]Doc{cm, crd(c.meta)}, []string{"Prune=false"})
			if err != nil {
				t.Fatal(err)
			}
			if docs[0].Text != cm.Text {
				t.Errorf("ConfigMap changed:\n%s", docs[0].Text)
			}
			if got := annotation(t, docs[1]); got != c.want {
				t.Errorf("sync-options = %q, want %q", got, c.want)
			}
			if !strings.Contains(docs[1].Text, "maximum: 9223372036854775807") {
				t.Errorf("int64 bound not kept literally:\n%s", docs[1].Text)
			}
		})
	}
}

func TestWithCRDSyncOptionsNoOptionsIsIdentity(t *testing.T) {
	in := []Doc{crd("")}
	out, err := WithCRDSyncOptions(in, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out[0].Text != in[0].Text {
		t.Errorf("changed without options")
	}
}
