---
name: rasm
description: Operate rasm, which renders a fleet of Kubernetes clusters from CUE to committed YAML under deploy/ for Argo CD. Use when a repository has a CUE module declaring `clusters` and `components`, a deploy/ tree of *.gen.yaml Applications, or cue.mod/gen/crds.lock.json; or when asked to add or change a component, chart, kustomization or CRD schema, render the fleet, or explain where a deploy file comes from.
---

# rasm

rasm evaluates a CUE module that declares `clusters` and `components`,
renders every component's Helm charts, Kustomize builds and CUE resources,
and writes one file per Kubernetes object under `deploy/`. Argo CD syncs that
tree. The CUE is the source of truth: never edit files under `deploy/` by
hand, change the CUE and render.

Run every command from the module root (the directory holding `cue.mod/`).
`rasm --help` and `rasm <command> --help` are authoritative for flags.

## Workflow for any change

1. Edit the CUE (`clusters`, `components`, or a package under `components/`).
2. `rasm render`, or `rasm render --cluster <name>` while iterating.
3. Read the summary: `changed:` lists what `git status deploy/` will show.
   `--diff` prints each changed file's diff; `--changes` lists every path.
4. Before finishing, run `rasm render --check --diff` for the whole fleet.
   It writes nothing and exits 1 if `deploy/` is out of date. If the change
   touched charts, kustomizations or CRDs, also run `rasm vendor crds --check`.
5. Commit the CUE and the regenerated `deploy/` (and `cue.mod/gen/`) together.

Use `--no-progress` when output is not a terminal; it is automatic when
stderr is piped.

## The model

```cue
clusters: "prod-1": {
    name: "prod-1"
    path: "aws/eu-central-1/prod-1"   // deploy/<path>/
    kubernetesVersion: "v1.31.0"
    waves: [                          // index = Argo CD sync-wave
        {components: [{name: "gateway-api"}]},
        {components: [
            {name: "podinfo"},
            {name: "podinfo", instance: "podinfo-canary", parameters: {replicas: 1}},
        ]},
    ]
}

components: podinfo: #Component & {
    parameters: _                     // redeclare to read: cluster, instance, wave, parameters
    name: "podinfo"
    charts: [{
        name: "podinfo", version: "6.7.1", repo: "https://stefanprodan.github.io/podinfo"
        values: replicaCount: parameters.replicas
    }]
}
```

- A wave entry deploys a component; `instance` names the deployment (default:
  the component name) so one component can run twice on a cluster.
- The namespace defaults to the instance name. `defaultNamespace` on the
  component or `namespace` on the wave entry overrides it; read `namespace`
  in charts and resources.
- `charts`, `kustomizations` and `resources` are lists; a component may use
  any mix. `application: {...}` is merged over the generated Application.
- Large fleets keep each component in `components/<name>/` as its own package.

## Charts and kustomizations

- Chart sources: `repo` + `version`, an `oci://` repo, a `url` to a .tgz,
  `git` with a pinned `ref`, or a module-relative `path`. Pin versions, tags
  or commits: a branch ref is cached indefinitely and rasm warns.
- `values` are not type-checked by rasm. A chart that ships
  `values.schema.json` is validated by Helm at render time.
- Remote kustomize resources must pin a tag or commit (`?ref=v1.2.3`, or a
  commit in a raw URL).

## Typed resources and CRD schemas

- `resources: [...]` is a plain list of objects, unchecked.
- `Resources: <Kind>: <name>: {...}` is checked: each object is unified with
  the vendored schema for its kind, and a kind with no schema is an error.
- `rasm vendor crds` vendors the CRDs every chart and kustomization ships,
  plus manifests listed under a component's `crds`, into `cue.mod/gen/`, and
  records them in `cue.mod/gen/crds.lock.json`. Rerun it after a chart bump.
- `rasm vendor crd -f <file|url>` vendors one manifest by hand.
- `rasm vendor list|update|prune` inspect, refresh and clean up; `update` and
  `prune` ask before changing files unless given `--yes`.
- Never edit `cue.mod/gen/` or the lock by hand.

## Output layout

```
deploy/<cluster.path>/
    components/<instance>/<namespace|_cluster_scoped>/<name>/<Kind>[.<group>].yaml
    applications/<instance>.application.gen.yaml
```

A namespaced object with no namespace gets the instance's, or the
`spec.destination.namespace` set in `application`. An object whose
kind's scope is unknown stays under `_cluster_scoped` with a warning; vendor
its CRD or set `metadata.namespace`. Stale files are pruned on a full render.
The objects they described stay on the cluster: Applications have `prune: false`
unless `application: spec: syncPolicy: automated: prune: true` is set.

## Investigating

- `rasm list` (or `--json`): clusters, their selectable fields, and instances
  in wave order.
- `rasm show --cluster X --instance Y`: rendered manifests to stdout, nothing
  written; `--values` prints what the instance evaluated to.
- `rasm explain deploy/<...>.yaml`: which cluster, instance, CUE package and
  chart, kustomization or `Resources` entry produced a file.
- `--select env=prod` picks clusters by field; `--keep-going` reports every
  failing instance instead of stopping at the first.
- `rasm render --no-cache` bypasses the caches when a result looks stale.

## Errors

- A CUE error names the field path (`...spec.port: conflicting values "80"
  and int`): fix the CUE at that path.
- `rasm render --check` exiting 1 means `deploy/` is stale: render and commit.
- Two Applications with one name: set a distinct `instance`, or `group`, or
  `application: metadata: name:`.
