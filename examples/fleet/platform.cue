package fleet

import clusterdefs "example.com/fleet/clusters"

// One rasm cluster per fleet cluster, carrying the environment record for
// components to read through cluster.environment. rasm walks the waves itself.
clusters: {
	for c in clusterdefs.All {
		(c.name): {
			name:              c.name
			cloud:             c.cloud
			region:            c.region
			env:               c.environment.tier
			path:              "\(c.cloud)/\(c.region)/\(c.environment.tier)/\(c.name)"
			clusterID:         c.clusterID
			domain:            c.environment.domain
			kubernetesVersion: c.environment.k8sVersion
			repoURL:           "https://github.com/example/fleet"
			waves:             c.waves
			environment:       c.environment

			// The root app-of-apps, at deploy/<path>/<name>.gen.yaml.
			application: {}
		}
	}
}
