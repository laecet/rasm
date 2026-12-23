package fleet

// Hand-written schemas for core kinds with no vendored package. rasm
// registers what is under cue.mod/gen (here, the Cilium CRD) by itself.
#Namespace: {
	apiVersion: "v1"
	kind:       "Namespace"
	metadata: {
		name: string
		labels?: [string]:      string
		annotations?: [string]: string
	}
}

#ConfigMap: {
	apiVersion: "v1"
	kind:       "ConfigMap"
	metadata: {
		name:      string
		namespace: string
		labels?: [string]: string
	}
	data?: [string]: string
}

#Resources: {
	Namespace?: [_]: #Namespace
	ConfigMap?: [_]: #ConfigMap
}
