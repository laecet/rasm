package fleet

clusters: "demo": {
	name:              "demo"
	cloud:             "local"
	region:            "none"
	env:               "dev"
	clusterID:         1
	path:              "demo"
	repoURL:           "https://github.com/example/fleet"
	kubernetesVersion: "v1.31.0"
	waves: [for c in ["from-url", "from-git", "from-path", "mixed"] {components: [{name: c}]}]
}
