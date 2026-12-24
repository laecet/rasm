package fleet

components: {
	"from-url": #Component & {
		name:      "from-url"
		namespace: "demo"
		charts: [{
			name: "podinfo"
			url:  "https://stefanprodan.github.io/podinfo/podinfo-6.7.1.tgz"
			values: {}
		}]
	}
	"from-git": #Component & {
		name:      "from-git"
		namespace: "demo"
		charts: [{
			name: "podinfo"
			git: {
				url:  "https://github.com/stefanprodan/podinfo"
				ref:  "6.7.1"
				path: "charts/podinfo"
			}
			values: {}
		}]
	}
	"from-path": #Component & {
		name:      "from-path"
		namespace: "demo"
		charts: [{
			name: "podinfo"
			path: "vendor/podinfo"
			values: {}
			// Built over the rendered chart: what the values cannot reach.
			kustomize: {
				commonAnnotations: "example.com/source": "vendored"
				patches: [{
					target: {kind: "Deployment", name: "podinfo"}
					patch: """
						- op: replace
						  path: /spec/replicas
						  value: 2
						"""
				}]
			}
		}]
	}
	// One component drawing on three transports plus a bare manifest.
	"mixed": #Component & {
		name:      "mixed"
		namespace: "demo"
		charts: [{
			name:    "podinfo"
			release: "from-archive"
			url:     "https://stefanprodan.github.io/podinfo/podinfo-6.7.1.tgz"
			values: ui: message: "archive"
		}, {
			name:    "podinfo"
			release: "from-repo"
			repo:    "https://stefanprodan.github.io/podinfo"
			version: "6.7.1"
			values: ui: message: "repo"
		}]
		kustomizations: [{
			// The commit of the kustomize/v5.8.3 tag: a tag with a slash cannot pin a raw URL.
			resources: ["https://raw.githubusercontent.com/kubernetes-sigs/kustomize/6e4452f7b136fb9a261afe60830867a875183a71/examples/helloWorld/configMap.yaml"]
		}]
		Resources: ConfigMap: bare: {
			metadata: namespace: "demo"
			data: source: "bare-cue"
		}
	}
}
