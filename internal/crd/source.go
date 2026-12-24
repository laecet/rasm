package crd

import "strings"

// SourceKind is where a vendored schema's CRD came from.
type SourceKind int

const (
	// ManifestSource is a CRD manifest at a URL or path: `rasm vendor crds -f`
	// or a component's `crds`.
	ManifestSource SourceKind = iota
	// ChartSource and KustomizationSource are what a fleet renders; only
	// `rasm vendor crds` can reproduce their CRDs.
	ChartSource
	KustomizationSource
)

const (
	chartPrefix         = "chart "
	kustomizationPrefix = "kustomization "
)

// Source identifies where CRDs come from. Its Label is what the lock and
// the generated headers record.
type Source struct {
	Kind SourceKind
	// Ref is the URL or path of a manifest, a chart's name, version and
	// origin ("cilium 1.20.1 (https://...)"), or what names a kustomization.
	Ref string
}

// Label is the source as the lock records it.
func (s Source) Label() string {
	switch s.Kind {
	case ChartSource:
		return chartPrefix + s.Ref
	case KustomizationSource:
		return kustomizationPrefix + s.Ref
	}
	return s.Ref
}

// ParseSource reads a lock's source label back.
func ParseSource(label string) Source {
	if ref, ok := strings.CutPrefix(label, chartPrefix); ok {
		return Source{Kind: ChartSource, Ref: ref}
	}
	if ref, ok := strings.CutPrefix(label, kustomizationPrefix); ok {
		return Source{Kind: KustomizationSource, Ref: ref}
	}
	return Source{Kind: ManifestSource, Ref: label}
}

// FromFleet reports whether the source is a chart or kustomization of the
// fleet, which `rasm vendor crds` vendors and `rasm vendor update` cannot.
func (s Source) FromFleet() bool { return s.Kind != ManifestSource }

// Short is the source fit for a row: the chart without its origin, the
// kustomization's name, or a manifest's file name.
func (s Source) Short() string {
	switch s.Kind {
	case ChartSource:
		if i := strings.Index(s.Ref, " ("); i > 0 {
			return s.Ref[:i]
		}
		return s.Ref
	case KustomizationSource:
		return s.Ref
	}
	return s.Ref[strings.LastIndex(s.Ref, "/")+1:]
}
