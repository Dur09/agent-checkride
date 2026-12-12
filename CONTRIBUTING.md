# Contributing

- Standard library only in library packages unless discussed first (keeps the dependency tree near zero).
- `make all` must pass (gofmt, vet, `go test -race`).
- Commits follow [Conventional Commits](https://www.conventionalcommits.org/) (`feat:`, `fix:`, `docs:`, `test:`, `chore:`; `!` for breaking).
- Branch from `main`, open a PR, squash-merge.
- `report.RunResult` is a public contract: additive changes bump `SchemaVersion` minor, breaking ones bump major.

## Releasing
1. Move `[Unreleased]` entries in `CHANGELOG.md` under the new version and date.
2. `git tag -a v0.1.0 -m "v0.1.0" && git push origin v0.1.0`
3. `go list -m github.com/Dur09/agent-checkride@v0.1.0` (warms the Go proxy / pkg.go.dev).
Never move or delete a pushed tag; ship a new patch instead. From v2 on, the module path needs a `/v2` suffix.
