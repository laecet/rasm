package fleet

import lbl "example.com/fleet/config/labels"

// Fleet-wide additions to rasm's #Component. Same package, so the two
// definitions unify, and every component package picks this up through the
// ancestor-directory merge. Fields referenced below are redeclared as `_` to
// bring them into this file's scope.
#Component: {
	namespace: _

	// Declares the component's namespace unless it is one Kubernetes owns.
	declareNamespace: bool | *true
	if declareNamespace {
		Resources: Namespace: (namespace): metadata: labels: lbl.Common
	}

	layer: "platform" | "app" | *"platform"

	application: {
		metadata: labels: "example.com/layer": layer
		spec: syncPolicy: syncOptions: ["ServerSideApply=true", "CreateNamespace=true"]
	}
}
