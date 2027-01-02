# go_template

A template for my Go projects.

## Features

- Linting and formatting (golangci-lint v2, prettier).
- Reproducible dev environment (devbox), auto-activated with direnv.
- CI on Dagger v1. Every gate is a check of the local `ci` module
  (`dagger check dag://ci/<task>`), which composes shared toolchains from
  [go.jacobcolvin.com/x][x] (devbox, goreleaser, image, security, zizmor).
- Conventional-commit enforcement (commitlint + lefthook git hooks).
- Build and release automation (goreleaser binaries plus multi-arch images
  that Dagger publishes, with cosign keyless signing).
- Cobra command-line interface with [fang][fang]; structured logging and
  profiling from [go.jacobcolvin.com/x][x].
- Taskfile with format, lint, test, check, and build targets.

## Install

```bash
task build          # cross-compile snapshot binaries to ./dist via Dagger
go install ./cmd/go_template
```

## Usage

```bash
go_template hello
go_template version
```

## Development

```bash
devbox install      # provision the toolchain (or run `direnv allow`)
task check          # local gate: lint + test
task check:all      # everything CI runs (adds the Dagger-backed gates)
```

[x]: https://github.com/MacroPower/x
[fang]: https://github.com/charmbracelet/fang
