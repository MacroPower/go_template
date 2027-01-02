# ci

This directory holds the repository's own CI module, which the root
`dagger.toml` installs as `ci`. It serves only this repository. It runs the
`dagger -> devbox -> task` flow, so CI runs the same commands as
`task check:all` runs locally, and it owns go_template's release pipeline.

## Functions

### Devbox Checks

- `lint` and `test` (both +check) run the matching Taskfile target inside the
  project's devbox environment through the `devbox` toolchain. The module mounts
  the Go module, Go checksum database, Go build, and golangci-lint caches for
  these runs.
- `test-coverage` runs the coverage target the same way and returns the coverage
  profile file.
- `lint-renovate` (+check) validates the Renovate configuration with
  renovate-config-validator at a pinned version in a Node container. It is the
  one gate that runs through neither devbox nor a shared toolchain, so Renovate
  can bump its own validator.

### Toolchain Checks

These functions compose a shared toolchain directly, because their tools are not
on the devbox PATH.

- `lint-actions` (+check) lints the GitHub Actions workflows by composing the
  `zizmor` toolchain. It pins `.github/zizmor.yaml` as the config path.
- `security` (+check) scans source dependencies for known vulnerabilities by
  composing the `security` toolchain (Trivy). `security-source-sarif` and
  `security-image-sarif` do not fail on findings. They return the SARIF files
  that `security.yaml` uploads to GitHub Code Scanning. `security-image-sarif` builds the runtime image the way
  a release publishes it. The source scans leave out the `ci` directory, because
  its modules never ship.
- `lint-releaser` (+check) runs `goreleaser check` through the `goreleaser`
  toolchain.

### Release Pipeline

The release pipeline builds the binaries with GoReleaser, then builds the
multi-arch runtime images with Dagger. It skips the Docker support of GoReleaser
to avoid Docker-in-Docker. The `goreleaser` toolchain provides GoReleaser,
cosign, and syft. The `image` toolchain sets the image metadata, publishes the
images, and signs them.

- `build` cross-compiles snapshot binaries without publishing. `binary` and
  `binary-snapshot` produce a binary for one platform the same way.
- `release --tag=vX.Y.Z` runs GoReleaser for binaries, archives, SBOMs, and
  signatures, and creates the GitHub release. It then publishes the runtime
  image (a scratch base and the go_template binary) and signs it. Signing is
  keyless (Sigstore Fulcio and Rekor) and uses the OIDC token that the workflow
  forwards. Without a token, the release is unsigned.
- `publish-images` publishes the runtime images under the supplied tags.
- `release-dry-run` builds the snapshot, verifies that the architecture of each
  binary matches its target platform, and builds the runtime images. It is not
  a check, so run it by hand.

## Layout

- `main.go` defines the `Ci` module (Go module path `dagger/ci`), the version
  constants, the devbox helpers, and `Binary`.
- `check.go` holds the +check functions, the SARIF exports, and
  `ReleaseDryRun`.
- `build.go` holds the build functions, the runtime image builder, and
  `releaserBase`, which assembles the release container.
- `publish.go` holds `Release` and `PublishImages`.
- `tests/` holds the integration tests of the build functions. Run them with
  `task dagger:test`. They leave out the checks, which the `check` job in CI
  runs.
- The `ci` scope in the root `dagger.toml` lists the toolchains from
  `github.com/MacroPower/x` under `clients`. `dagger.lock` pins the commit of
  each toolchain.
- `.gitattributes` lists the generated code. Commit it, because Dagger loads the
  module from it. Run `dagger generate -y` after every edit of a Go file here.
  The generated code holds doc comments and line numbers, so an edit of a
  comment or an import can make it stale. The `generated` job in CI fails when
  the generated code is stale.
- The code calls the Dagger API through `dagger.io/dagger/core`, and it calls
  each toolchain through its package in `internal/dagger/clients/`. The module
  does not have a global `dag` client.

The Go SDK that `dagger.lock` pins sets the Dagger API version that the module
targets. `task dagger:update VERSION=<tag>` bumps that SDK together with the CLI
version in `.github/workflows` and the Dagger package in `devbox.json`. It also
moves the toolchains to the latest commit of their repository.
