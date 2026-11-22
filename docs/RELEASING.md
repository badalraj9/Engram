# Releasing Engram

One tag produces ONE archive per platform containing BOTH binaries.

## Preconditions

- `gofmt -l .` empty, `go build ./...`, `go vet ./...`, `go test ./...` green.
- Working tree clean; the tag points at the commit that was tested.
- GoReleaser v2 installed locally (`go install github.com/goreleaser/goreleaser/v2@latest`).
- `GITHUB_TOKEN` exported only when publishing; snapshot runs need no token.

## Snapshot (no publish)

```sh
goreleaser check
goreleaser release --snapshot --clean
```

Expected in `dist/`:

- `engram_<version>_<os>_<arch>.zip` for windows/linux/darwin on amd64+arm64.
- Each archive contains `engram`, `engramd`, `LICENSE`, `README.md`.
- `checksums.txt`.

Verify one archive by extracting it and running:

```sh
engram --version      # stamped tag, never "dev"
engramd --version
go version -m engram  # CGO_ENABLED=0
```

## Cut the pre-release (v0.1.0 and later)

Only after the clean-machine gate passes (see below):

```sh
git tag v0.1.0
goreleaser release --clean
```

The release is drafted (`release.draft: true` in `.goreleaser.yaml`); publish it
only after the notes are checked.

## Clean-machine gate

A machine with no Go installed:

1. Download the Windows archive, extract both binaries.
2. `engram setup` (one prompt: data dir; scope question; prints the MCP snippet).
3. Paste the snippet into the host (Claude Code / OpenCode).
4. `remember` in one session.
5. Start a second session and `recall` the fact.

All five must pass before v0.1.0 is published.

## Release notes must state

- The GC-aging change (junk ages out via ticks by design).
- Windows is supported; linux/darwin archives are EXPERIMENTAL
  (cross-built and CI-compiled, not clean-machine tested).
- Upgrade step: restart a holder left running from an older build before
  using the new CLI.
