package fleet

// timeout=300 overrides kustomize's 27s git-fetch limit, which a fleet-wide render exceeds.
Component: #Component & {
	name:             "gateway-api"
	declareNamespace: false
	kustomizations: [{
		resources: ["github.com/kubernetes-sigs/gateway-api//config/crd?ref=v1.6.1&timeout=300"]
	}]
}
