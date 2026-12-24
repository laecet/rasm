package fleet

// Open: a fleet may carry anything else it wants components to read through
// `cluster` (the environment record, account ids, ...). rasm reads the
// fields below, except cloud to podCIDR: those are typed here only for the
// components that read them, and a fleet without the notion leaves them out.
//
// No defaults on the optional fields: fleets default them themselves
// (`repoURL: string | *argocd.repoURL`), and two different defaults for one
// field leave CUE unable to pick either. rasm supplies the fallbacks.
#Cluster: {
	name:            string
	path:            string
	cloud?:          string
	region?:         string
	env?:            string
	clusterID?:      int
	domain?:         string
	podCIDR?:        string
	repoURL?:        string
	project?:        string // "default"
	targetRevision?: string // "HEAD"

	// Reaches Helm as .Capabilities.KubeVersion; charts gate features on it.
	kubernetesVersion?: string
	// Extra entries for .Capabilities.APIVersions, appended to Helm's defaults.
	apiVersions?: [...string]

	// false writes no Argo CD Applications for the cluster, for a fleet that
	// another tool syncs; repoURL is then not needed.
	applications?: bool // true

	// Deployment order. A wave's index becomes the sync-wave annotation of
	// every component in it. An instance may appear once per cluster, or
	// once per group.
	waves: [...#Wave]

	// Per-instance parameters, unified with the wave entry's `parameters`.
	// Keyed by instance, or "group/instance" for a grouped entry.
	parameters: [string]: {...}

	// Declare it, even as {}, and rasm writes the cluster's root Application
	// -- the app-of-apps whose source is this cluster's applications/
	// directory -- to deploy/<path>/<name>.gen.yaml. Deep-merged over the
	// generated one, like a component's `application`.
	application?: {...}
	...
}

// rasm unifies the entry package's `clusters` with this, so wave entries get
// their defaults without every fleet spelling out `clusters: [_]: #Cluster`.
#Clusters: [string]: #Cluster

#Wave: components: [...#WaveComponent]

// One deployment of a component onto a cluster.
#WaveComponent: {
	name: string
	// Names the output directory and the Argo CD Application. Lets one
	// component deploy twice on a cluster (an app once per tenant).
	instance: string | *name
	// Nests this deployment under a parent Application named after the
	// group, which rasm writes to applications/<group>.application.gen.yaml
	// with the cluster's `application` overrides merged over it. The
	// instance then renders to components/<group>/<instance> and its
	// Application to applications/<group>/, and its name need only be
	// unique within the group. The Application itself is still named after
	// the instance; set application.metadata.name in the component when
	// two groups would otherwise produce the same name.
	group?: string
	// Overrides the component's defaultNamespace for this deployment.
	namespace?: string
	// Package directory, relative to the module root. Not consulted when the
	// entry package declares `components: <name>` inline.
	path: string | *"components/\(name)"
	parameters: {...}
}

#ChartGit: {
	url:  string
	ref:  string
	path: string | *""
}

// Exactly one source must be set; rasm validates this and reports which.
// `version` selects a chart from repo/oci only -- for url, git and path the
// archive, ref or files on disk are themselves the pin.
#Chart: {
	name:    string
	version: string | *""

	repo?: string    // classic HTTP(S) Helm repo, or an oci:// registry
	url?:  string    // direct .tgz archive
	git?:  #ChartGit // git repository, chart in an optional subdirectory
	path?: string    // local dir or .tgz, relative to the module root

	release:    string | *name
	namespace?: string
	values: {...}

	// A kustomization built over the rendered chart, which is its one
	// resource: patches, labels, annotations, anything a kustomization
	// takes. `resources`, and any other key that would add objects, is
	// rejected: rasm sets the rendered chart as the one resource. Inline
	// patches render from memory; a `path` resolves against the module root.
	kustomize?: {...}
}

#Kustomization: {
	resources: [...string]
	...
}

// Kind -> name -> object. rasm registers Kubernetes' own kinds and every kind
// vendored under cue.mod/gen; an object is checked against its kind's schema,
// and a kind with no schema is rejected.
#Resources: {
	// Open on purpose: a registered kind is closed by its vendored definition,
	// and an unregistered one is reported by rasm with what to do about it
	// rather than failing here as "field not allowed".
	[Kind=string]: [Name=string]: {
		kind: Kind
		metadata: {
			name: string | *Name
			...
		}
		...
	}
}

// A component is a function of the deployment rasm fills in: the cluster,
// the instance name, the wave index and the parameters. A file reads them by
// redeclaring them (`cluster: _`, `parameters: _`), which brings the names
// into its scope.
#Component: {
	cluster:  #Cluster
	instance: string
	wave:     int
	// The wave entry's `parameters`, unified with cluster.parameters[instance].
	parameters: {...}

	name: string

	// The component's own namespace, the instance name unless set. A wave
	// entry's `namespace` lands in `namespace`, which is always the effective
	// one and what charts and resources should reference.
	defaultNamespace: string | *instance
	namespace:        string | *defaultNamespace

	// For use where a nested struct shadows the name: Helm values with a
	// `cluster` field, or `metadata: namespace:` inside Resources. Declare
	// `_cluster: _` / `_namespace: _` in the component to bring them into
	// scope.
	_cluster:   cluster
	_namespace: namespace

	charts: [...#Chart]
	kustomizations: [...#Kustomization]
	// CRD manifests -- https URLs or module-relative paths -- whose schemas
	// `rasm vendor crds` generates for Resources, beyond the CRDs the charts
	// and kustomizations above ship, which it finds on its own.
	crds: [...string]
	// CustomResourceDefinition names, like nodepools.karpenter.sh, that
	// `rasm vendor crds` leaves out of this component's charts and
	// kustomizations, for a CRD two charts ship in different versions. The
	// charts still render them; only the vendored schema comes from elsewhere.
	vendorSkipCRDs: [...string]
	// Argo CD sync options merged into the argocd.argoproj.io/sync-options
	// annotation of every CustomResourceDefinition this component renders,
	// whatever produced it. ["Prune=false"] keeps a prune from deleting a CRD,
	// and with it every object of that kind.
	crdSyncOptions: [...string]
	Resources: #Resources
	// Whole objects that nothing checks, for what Resources cannot hold.
	uncheckedResources: [...{...}]

	// What a problem in the charts' and kustomizations' output does: print a
	// warning, fail the render, or nothing. A problem in Resources always
	// fails it.
	checkOutput: *"warn" | "error" | "off"

	// The wave index unless the component says otherwise.
	syncWave: int | *wave

	// How Argo CD reads the instance's directory. "kustomize" writes a
	// kustomization.yaml listing the rendered files, so the Application is a
	// Kustomize one and Argo CD's image overrides apply to it.
	applicationSource?: "directory" | "kustomize"

	// Deep-merged over the Argo CD Application rasm generates for this
	// instance: maps merge, lists and scalars replace. The place for labels,
	// annotations, syncPolicy and ignoreDifferences.
	application: {...}
}
