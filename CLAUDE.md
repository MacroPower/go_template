# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Build & Test Commands

```bash
task format    # Format and tidy code, run generators
task lint      # golangci-lint, go mod tidy check, prettier
task test      # Run unit tests
task check     # Local gate: lint + test (tools on the devbox PATH, no Dagger)
task check:all # Everything CI runs (adds security + GitHub config + releaser + generated bindings, via Dagger)
task build     # Cross-compile snapshot binaries via Dagger
```

Devbox provides all required tools on PATH automatically.

When you run `golangci-lint run --fix` directly, always add `--disable govet`.
The fix of the `fieldalignment` check of govet reorders the fields of a struct
and deletes their comments. `task format` passes the flag. When `task lint`
reports `fieldalignment`, reorder the fields by hand and keep their comments.

The Go tasks set `GOFLAGS=-trimpath`, so that git worktrees share builds and
test results. To share them with a direct `go test` too, pass the same flags as
`task test`:

```bash
GOFLAGS=-trimpath go test -race ./cmd/go_template
```

CI runs these same tasks inside the devbox environment via the `ci` Dagger
module (`dagger check dag://ci/<task>`), so local and CI execute identical
commands. Use the devbox tools directly for local work. Only the checks whose
tools are not on the devbox PATH call Dagger locally. The commit-msg hook runs
`commitlint` from devbox.

The `ci` module composes the shared toolchains from github.com/MacroPower/x
(devbox, goreleaser, image, security, zizmor). The root `dagger.toml` lists
them, and `dagger.lock` pins their commits. The `ci/tests` module holds the
integration tests of `ci`.

```bash
task dagger:generate:check           # Fail when the committed Dagger bindings are stale
task dagger:test                     # Run the integration tests of the ci module
task dagger:update VERSION=<tag>     # Bump every Dagger version pin, and move the toolchains to main
```

Dagger loads both modules from their committed generated code. After every edit
of a Go file or a `go.mod` in `ci` or `ci/tests`, run `dagger generate -y` and
commit the result. Renovate does not run the command, so run it on the branch of
a Renovate pull request that fails the `generated` job.

## Code Style

### Go Conventions

- Document all exported items with doc comments.
- Package documentation in `doc.go` files.
- Wrap errors with `fmt.Errorf("context: %w", err)`, or `fmt.Errorf("%w: %w", ErrSentinel, err)`.
- Avoid using "failed" or "error" in library error messages.
- Use global error variables for common errors.
- Use constructors with functional options.
- Accept interfaces, return concrete types.
- Prefer consistency over performance, avoid "fast paths" that could lead to unpredictable behavior.

### Documentation

- Use `[Name]` syntax for Go doc links. Use `[*Name]` for pointer types.
- Constructors should always begin: `// NewThing creates a new [Thing].`
- Types with constructors should always note: `// Create instances with [NewThing].`
- Interfaces should note: `// See [Thing] for an implementation.`
- Interfaces should have sensible names: `type Builder interface { Build() Thing } // Builder builds [Thing]s.`
- Functional option types should have a list linking to all functions of that type.
- Functional options should always have a link to their type.
- Package docs should explain concepts and usage patterns; **do not enumerate exports**.

### Testing

- Use `github.com/stretchr/testify/assert` and `require`.
- Table-driven tests with `map[string]struct{}` format.
- Field names: prefer `want` for expected output, `err` for expected errors.
- For inputs, use clear contextual names (e.g., `before`/`after` for diffs, `line`/`col` for positions).
- Always use `t.Parallel()` in all tests.
- Create test packages (`package foo_test`) testing public API.
- Use `require.ErrorIs` for sentinel error checking.
- Use `require.ErrorAs` for error type extraction.
