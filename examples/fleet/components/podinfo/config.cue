package fleet

// A second file of the same component: it unifies with podinfo.cue. It reads
// what it needs by redeclaring it, never through the package-level Component.
Component: #Component & {
	cluster:    _
	instance:   _
	_namespace: _

	Resources: ConfigMap: (instance): {
		metadata: namespace: _namespace
		data: {
			clusterName: cluster.name
			domain:      cluster.domain
		}
	}
}
