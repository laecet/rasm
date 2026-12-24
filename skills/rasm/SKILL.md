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

In an empty directory, `rasm init` writes a small fleet to start from.

## Workflow for any change

1. Edit the CUE (`clusters`, `components`, or a package under `components/`).
2. `rasm render`, or `rasm render --cluster <name>` while iterating.
3. Read the summary: `changed:` lists what `git status deploy/` will show.
   `--diff` prints each changed file's diff; `--changes` lists every path.
   `--json` prints it all as one JSON document, errors with their file, line
   and field: prefer it when you parse the result.
4. Fix the problems it reports in rendered objects. One in `Resources` fails
   the render; one from a chart is a warning, usually a wrong value.
5. Before finishing, run `rasm render --check --diff` for the whole fleet.
   It writes nothing and exits 1 if `deploy/` is out of date. If the change
   touched charts, kustomizations or CRDs, also run `rasm vendor crds --check`.
6. Run `rasm impact` and compare it with what was asked: every change it lists
   must be intended, on exactly those clusters. A default changed in a
   component reaches every cluster; to change one, set its wave `parameters` or
   test a field of `cluster`. Tell the user about removed objects, CRD, storage
   or access changes, and major chart versions, and put the output in the pull
   request. `--from <branch>` if the main branch is not `main`; `--json` to
   parse it.
7. Commit the CUE and the regenerated `deploy/` (and `cue.mod/gen/`) together.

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
- `charts`, `kustomizations` and `uncheckedResources` are lists; a component may use
  any mix. `application: {...}` is merged over the generated Application.
- `repoURL` on the cluster is where Argo CD reads `deploy/` from. Without Argo
  CD, set `applications: false` instead.
- Large fleets keep each component in `components/<name>/` as its own package.

## Charts and kustomizations

- Chart sources: `repo` + `version`, an `oci://` repo, a `url` to a .tgz,
  `git` with a pinned `ref`, or a module-relative `path`. Pin versions, tags
  or commits: a branch ref is cached indefinitely and rasm warns.
- `values` are not type-checked by rasm; what the chart renders from them is. A chart that ships
  `values.schema.json` is validated by Helm at render time.
- Remote kustomize resources must pin a tag or commit (`?ref=v1.2.3`, or a
  commit in a raw URL).

## Typed resources and CRD schemas

- `Resources: <Kind>: <name>: {...}` is checked, and any problem fails the
  render. Kubernetes' own kinds are built in, at the cluster's
  `kubernetesVersion`; a custom kind needs its schema vendored.
- `uncheckedResources: [...]` is a plain list of whole objects nothing checks.
  Use it only for what `Resources` cannot hold.
- What charts and kustomizations render is checked too: `checkOutput` on the
  component is `"warn"` (default), `"error"` or `"off"`.
- `rasm vendor crds` vendors the CRDs every chart and kustomization ships,
  plus manifests listed under a component's `crds`, into `cue.mod/gen/`, and
  records them in `cue.mod/gen/crds.lock.json`. Rerun it after a chart bump.
- `rasm vendor crds -f <file|url>` vendors one manifest that no component ships.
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
- `rasm impact`: what the branch changes against `main`, by component, riskiest
  first; `--from HEAD` for what is not committed yet. In `--json`, a change
  with `all` applies to every target its component has under `components`.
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
- `unknown field; did you mean ...`, `required field is missing`, `must be a
  string, not an integer`: a rendered object does not fit its kind. The
  message names the source, the object and the field.
- `rasm render --check` exiting 1 means `deploy/` is stale: render and commit.
- Two Applications with one name: set a distinct `instance`, or `group`, or
  `application: metadata: name:`.
