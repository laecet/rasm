package clusters

import (
	"list"

	"example.com/fleet/environments"
)

// One line per cluster; everything else is derived.
_Fleet: [
	{name: "aws-eu-dev", cloud: "aws", region: "eu-central-1", env: "dev"},
	{name: "aws-eu-prod", cloud: "aws", region: "eu-central-1", env: "prod"},
	{name: "gcp-eu-dev", cloud: "gcp", region: "europe-west3", env: "dev"},
]

// Deployment order. gateway-api installs CRDs the policies' chart expects.
Baseline: [
	{components: [{name: "gateway-api"}]},
	{components: [{name: "network-policies"}]},
	{components: [{name: "podinfo"}]},
]

// Per-cluster additions. The dev cluster runs podinfo a second time, as its
// own instance, so in a namespace of its own, with parameters of its own.
ByCluster: [string]: {...}
ByCluster: "aws-eu-dev": waves: list.Concat([Baseline, [
	{components: [{
		name:     "podinfo"
		instance: "podinfo-canary"
		parameters: {replicas: "2", message: "canary"}
	}]},
]])

All: {
	for i, c in _Fleet {
		(c.name): {
			name:        c.name
			cloud:       c.cloud
			region:      c.region
			environment: environments.All[c.env]
			clusterID:   i + 1
			waves: [...] | *Baseline
			if ByCluster[c.name] != _|_ {
				ByCluster[c.name]
			}
		}
	}
}
