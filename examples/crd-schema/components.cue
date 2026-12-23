package demo

// apiVersion, kind and metadata.name come from the schema and the label; a
// field the CRD does not define, or a wrong type, fails `rasm render`.
components: "cilium-policies": #Component & {
	name:      "cilium-policies"
	namespace: "kube-system"
	Resources: CiliumClusterwideNetworkPolicy: {
		"allow-dns": spec: {
			description: "All endpoints may resolve via CoreDNS"
			endpointSelector: {}
			egress: [{
				toEndpoints: [{matchLabels: {
					"k8s:io.kubernetes.pod.namespace": "kube-system"
					"k8s:k8s-app":                     "kube-dns"
				}}]
				toPorts: [{ports: [
					{port: "53", protocol: "UDP"},
					{port: "53", protocol: "TCP"},
				]}]
			}]
		}
		"allow-host-to-pod": spec: {
			description: "Kubelet probes and node-sourced traffic"
			endpointSelector: {}
			ingress: [{fromEntities: ["host"]}]
		}
	}
}
