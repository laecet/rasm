package environments

#Environment: {
	name:       string
	tier:       "dev" | "prod"
	domain:     string
	k8sVersion: "v1.36.2"
}

All: [NAME=string]: #Environment & {name: NAME}
All: {
	dev: {tier: "dev", domain: "dev.example.com"}
	prod: {tier: "prod", domain: "example.com"}
}
