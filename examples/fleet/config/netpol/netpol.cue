package netpol

// A cluster-wide allow rule; the CiliumClusterwideNetworkPolicy schema in
// cue.mod/gen checks the result.
#Allow: {
	Name:        string
	Description: string
	Egress: [...] | *[]
	Ingress: [...] | *[]

	policy: {
		metadata: name: Name
		spec: {
			description: Description
			endpointSelector: {}
			enableDefaultDeny: {ingress: false, egress: false}
			if len(Egress) > 0 {
				egress: Egress
			}
			if len(Ingress) > 0 {
				ingress: Ingress
			}
		}
	}
}
