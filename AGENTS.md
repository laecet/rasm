# AGENTS.md

Instructions for coding agents working on rasm itself. Agents *using* rasm in
a fleet repository want [`skills/rasm/SKILL.md`](skills/rasm/SKILL.md)
instead.

rasm is a Go CLI that renders a fleet of Kubernetes clusters from CUE to
committed YAML for Argo CD. [README.md](README.md) is the user-facing
reference; [docs/design.md](docs/design.md) holds the reasons behind the
behavior.

## Layout

| Path | What lives there |
|---|---|
| `cmd/rasm/` | Cobra commands and the render pipeline (`pipeline.go`, `render.go`, `vendor_*.go`) |
| `internal/model/` | CUE loading and evaluation; `schema.cue` is the `#Cluster` / `#Component` schema |
| `internal/schema/` | Checking rendered objects; `kubernetes.json.gz` is written by `scripts/kubeschemas` from pinned Kubernetes releases |
| `internal/render/` | Helm, kustomize, chart fetching, the canonical kustomize pass |
| `internal/emit/` | Splitting output into one file per object, paths, namespaces, pruning |
| `internal/impact/` | Comparing two deploy trees for `rasm impact` |
| `internal/crd/` | CRD vendoring and `crds.lock.json`; `importer/` is vendored from timoni (Apache 2.0, keep its header) |
| `internal/cache/` | On-disk render and evaluation caches |
| `internal/ui/` | Live view, prompts, summary; colors live only in `theme.go` |
| `scripts/` | The Homebrew formula generator, run by CI after a release; `kubeschemas/`, run by hand to add a Kubernetes release |
| `skills/` | The user-facing agent skill, embedded in the binary for `rasm --skill` |
| `examples/` | Runnable fleets with their rendered `deploy/` committed |

## Checks

Run all of these before calling a change done. CI on GitHub repeats the Go
checks, renders the examples on pull requests, looks for known vulnerabilities,
and releases `main` (`.github/workflows/ci.yml`).

```
test -z "$(gofmt -l .)"
go vet ./...
go test ./...
```

If the change can alter rendered output, re-render every example and look at
the diff; `deploy/` in `examples/` is committed and must stay current:

```
for d in examples/fleet examples/chart-sources examples/crd-schema; do
  (cd "$d" && go run ../../cmd/rasm render --no-progress)
done
git status examples/
```

If it touches `.goreleaser.yaml`, also run `goreleaser check` and
`goreleaser build --snapshot --clean`.

## Conventions

- **Comments are short.** A comment says what the code alone cannot, in one
  or two lines. Rationale, trade-offs and history go in `docs/design.md`;
  a comment may point there (`docs/design.md, "The lock"`).
- **Docs move with the code.** A change to user-visible behavior updates
  README.md; a change to why or how updates docs/design.md; a change to
  commands, flags or the workflow updates `skills/rasm/SKILL.md`.
- **Every fix gets a test** that fails without it. Test names state the
  behavior (`TestRecordKeepsTheScope`), with a one-line comment above.
- **Output is deterministic.** Same input, byte-identical files: no map
  iteration, timestamps or randomness may reach rendered YAML.
- **Match the surrounding code**: naming, error wrapping
  (`fmt.Errorf("%s: %w", ...)`), imports grouped stdlib / third party /
  `github.com/laecet/rasm/v2/...`.
- Pin every external source in examples and tests to a tag or commit, never
  a branch.

## Git and releases

- **Never commit or push unless asked.** Pushing `main` to GitHub publishes a
  release with public binaries (README, "Releasing").
- Commit messages follow Conventional Commits. Every push of `main` to
  GitHub ships: a breaking change is a major release, `feat:` a minor, anything
  else a patch (`.releaserc.cjs`).
- The Go module is `github.com/laecet/rasm/v2`: a new major version needs its
  own suffix, or `go install` does not find it.
- The main repository is `laecet/rasm` on GitHub.
- Renovate (`renovate.json`) opens the dependency updates. Helm, Kustomize and
  CUE come in pull requests of their own: read the example diffs before
  merging.
