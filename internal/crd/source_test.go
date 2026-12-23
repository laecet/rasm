package crd

import "testing"

func TestSourceLabelsRoundTrip(t *testing.T) {
	for label, want := range map[string]struct {
		kind  SourceKind
		short string
		fleet bool
	}{
		"chart cilium 1.20.1 (https://helm.cilium.io)": {ChartSource, "cilium 1.20.1", true},
		"chart local": {ChartSource, "local", true},
		"kustomization github.com/x/y//crd?ref=v1": {KustomizationSource, "github.com/x/y//crd?ref=v1", true},
		"https://example.com/crds/policies.yaml":   {ManifestSource, "policies.yaml", false},
		"crds/widget.yaml":                         {ManifestSource, "widget.yaml", false},
		"widget.yaml":                              {ManifestSource, "widget.yaml", false},
	} {
		s := ParseSource(label)
		if s.Kind != want.kind || s.Short() != want.short || s.FromFleet() != want.fleet || s.Label() != label {
			t.Errorf("%q: kind %d, short %q, fleet %v, label %q", label, s.Kind, s.Short(), s.FromFleet(), s.Label())
		}
	}
}
