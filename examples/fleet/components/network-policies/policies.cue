package fleet

import "example.com/fleet/config/netpol"

Component: #Component & {
	name:             "network-policies"
	declareNamespace: false

	Resources: CiliumClusterwideNetworkPolicy: {
		"allow-dns": (netpol.#Allow & {
			Name:        "allow-dns"
			Description: "All endpoints may resolve via CoreDNS"
			Egress: [{
				toEndpoints: [{matchLabels: {
					"k8s:io.kubernetes.pod.namespace": "kube-system"
					"k8s:k8s-app":                     "kube-dns"
				}}]
				toPorts: [{ports: [
					{port: "53", protocol: "UDP"},
					{port: "53", protocol: "TCP"},
				]}]
			}]
		}).policy

		"allow-host-to-pod": (netpol.#Allow & {
			Name:        "allow-host-to-pod"
			Description: "Kubelet probes and other node-sourced traffic"
			Ingress: [{fromEntities: ["host"]}]
		}).policy
	}
}
