package demo

// The smallest fleet that exercises a vendored CRD schema: one cluster, one
// component, no charts, so it renders offline.
clusters: demo: {
	name:              "demo"
	path:              "demo"
	cloud:             "aws"
	region:            "eu-central-1"
	env:               "dev"
	clusterID:         1
	repoURL:           "https://github.com/example/fleet"
	kubernetesVersion: "v1.36.2"
	waves: [{components: [{name: "cilium-policies"}]}]
}
