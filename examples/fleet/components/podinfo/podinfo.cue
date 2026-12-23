package fleet

import "strconv"

Component: #Component & {
	cluster:    _
	parameters: _
	name:       "podinfo"
	layer:      "app"

	// Wave parameters are strings; convert where a number is meant.
	_replicas: *1 | int
	if parameters.replicas != _|_ {
		_replicas: strconv.Atoi(parameters.replicas)
	}
	_message: string | *"hello from \(cluster.name)"
	if parameters.message != _|_ {
		_message: parameters.message
	}

	charts: [{
		name:    "podinfo"
		version: "6.7.1"
		repo:    "https://stefanprodan.github.io/podinfo"
		values: {
			replicaCount: _replicas
			ui: message: _message
		}
	}]
}
