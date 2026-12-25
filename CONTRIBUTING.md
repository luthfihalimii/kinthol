# Contributing to ETHOLD

Use the Go version in `go.mod`. Keep application logic in `internal/ethol`. Use temporary directories and loopback servers for tests. Never include real credentials, cookies, Telegram messages or attendance records in a change.

1. Run `make bench` before editing. Add a regression test beside the affected file.
2. Run `gofmt` on changed Go files, then `make test` and `make lint` for both build tags.
3. Run `make build`, `go build -tags dev ./...` and the dead code checks in [AGENTS.md](AGENTS.md). Compare `make bench` with the baseline using [the performance guide](docs/performance.md).
4. Update the affected docs. Keep commits focused and use `subsystem: imperative summary`. Include test results and any migration steps in the pull request.

Dependabot checks Go modules, GitHub Actions and Docker weekly. Review each update with both build variants.

## Release rehearsal

Run `make release` with GoReleaser 2.8.2, Syft and an empty output directory. The local snapshot skips signing and publishing. Verify it with `(cd dist && sha256sum -c checksums.txt)`.

For an authorized release, the tag workflow runs checks, generates the changelog and archives, attaches a software bill of materials per archive and signs the checksum file using Cosign. Follow [deployment](docs/deployment.md) to verify a published binary or roll back.
