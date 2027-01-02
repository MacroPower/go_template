// Ci runs the CI gates and the release pipeline of the go_template repository.
// Most quality gates are Taskfile targets that call local tools from the
// devbox PATH, such as go, golangci-lint, and prettier. These functions run
// the same tasks inside the project's devbox environment through the devbox
// toolchain, so CI runs the same commands that developers run locally. A
// local run skips the container for speed, and CI keeps it for
// reproducibility.
//
// Other functions compose a shared toolchain directly, because its tools are
// not on the devbox PATH. The release pipeline in build.go and publish.go
// runs the goreleaser toolchain, which also installs cosign and syft. It runs
// the image toolchain to publish and sign the container images.
// LintActions runs the zizmor toolchain, and Security runs the security
// toolchain, which wraps Trivy. LintRenovate runs a pinned
// renovate-config-validator in a Node container, because devbox and the
// shared toolchains do not provide the validator.
package ci

import (
	"context"
	"errors"
	"fmt"

	"dagger.io/dagger/core"

	"dagger/ci/internal/dagger/clients/devbox"
	"dagger/ci/internal/dagger/clients/goreleaser"
	"dagger/ci/internal/dagger/clients/image"
	"dagger/ci/internal/dagger/clients/security"
	"dagger/ci/internal/dagger/clients/zizmor"
)

const (
	goreleaserVersion = "v2.20.7" // renovate: datasource=github-releases depName=goreleaser/goreleaser

	// cacheNamespace prefixes this module's cache volumes.
	cacheNamespace = "github.com/MacroPower/go_template/ci"

	defaultRegistry = "ghcr.io/macropower/go_template"

	cloneURL = "https://github.com/MacroPower/go_template.git"

	// renovateConfig is the Renovate configuration file validated by
	// [Ci.LintRenovate], relative to the source root.
	renovateConfig = ".github/renovate.json5"

	// renovateImage is the Docker Official Node image. The module pulls it
	// from a mirror on the GitHub Container Registry, because the upstream
	// registries limit the pull rate.
	renovateImage = "ghcr.io/macropower/mirror/node:26-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e" // renovate: datasource=docker depName=ghcr.io/macropower/mirror/node

	// renovateVersion pins the Renovate release that provides
	// renovate-config-validator.
	renovateVersion = "45.61.2" // renovate: datasource=npm depName=renovate

	// zizmorConfig is the zizmor configuration file used by [Ci.LintActions],
	// relative to the source root.
	zizmorConfig = ".github/zizmor.yaml"

	// devboxHome is the home directory of the devbox image's non-root user,
	// under which the Go and golangci-lint caches are mounted.
	devboxHome = "/home/devbox"
	// devboxUser owns the mounted caches so the containerized tasks can
	// write to them.
	devboxUser = "devbox"
)

// scanExclude lists the source paths that [Ci.Security] and
// [Ci.SecuritySourceSarif] leave out of the Trivy scan. The Dagger modules in
// ci only drive CI and never ship, and their Go SDK dependencies move with
// `task dagger:update` rather than with the vulnerability database.
var scanExclude = []string{"ci"}

// Ci provides CI functions for the go_template repository. Create instances with
// [New].
type Ci struct {
	// Project source directory.
	Source *core.Directory
	// Container image registry address (e.g. "ghcr.io/macropower/go_template").
	Registry string
	// Devbox toolchain instance the task-based checks run inside.
	Devbox *devbox.Devbox // +private
	// Goreleaser toolchain used to build and validate the project. It also
	// installs cosign and syft for GoReleaser (see build.go).
	Goreleaser *goreleaser.Goreleaser // +private
	// Image toolchain used to describe, publish, and sign the container
	// images (see build.go and publish.go).
	Image *image.Image // +private
	// Scanner is the security toolchain (Trivy) backing [Ci.Security]. Named
	// Scanner rather than Security to avoid colliding with that method.
	Scanner *security.Security // +private
	// Zizmor is the zizmor toolchain backing [Ci.LintActions].
	Zizmor *zizmor.Zizmor // +private
}

// New creates a new [Ci] module with the given project source directory.
func New(
	// Project source directory.
	// +defaultPath="/"
	// +ignore=[".git", ".claude", ".worktrees", ".workmux", ".devbox", ".task", ".test", ".tmp", "dist"]
	source *core.Directory,
	// Container image registry address.
	// +optional
	registry string,
) *Ci {
	if registry == "" {
		registry = defaultRegistry
	}
	return &Ci{
		Source:   source,
		Registry: registry,
		Devbox: devbox.New(devbox.DevboxOpts{
			Source:         source,
			CacheNamespace: cacheNamespace,
		}),
		Goreleaser: goreleaser.New(goreleaser.GoreleaserOpts{
			Source:    source,
			Version:   goreleaserVersion,
			RemoteURL: cloneURL,
		}),
		Image: image.New(),
		Scanner: security.New(security.SecurityOpts{
			Source:         source.Filter(core.DirectoryFilterOpts{Exclude: scanExclude}),
			CacheNamespace: cacheNamespace + ":security",
		}),
		Zizmor: zizmor.New(zizmor.ZizmorOpts{
			Source:     source,
			ConfigPath: zizmorConfig,
		}),
	}
}

// env returns the devbox environment container with the project source
// overlaid and the Go module, Go checksum database, Go build, and
// golangci-lint caches mounted. [Ci.task] queues a Taskfile target on it. The
// caches persist across runs, so the containerized tasks reuse work the way
// the local toolchain does.
//
// Go keeps its checksum database state in pkg/sumdb beside the module cache,
// in a directory that the devbox user cannot create. The mount gives Go a
// directory that it can write when it verifies a checksum that go.sum lacks.
func (m *Ci) env() *core.Container {
	owner := core.ContainerWithMountedCacheOpts{Owner: devboxUser}
	return m.Devbox.WithSource().
		WithMountedCache(devboxHome+"/go/pkg/mod", core.NewCacheVolume(cacheNamespace+":gomod"), owner).
		WithEnvVariable("GOMODCACHE", devboxHome+"/go/pkg/mod").
		WithMountedCache(devboxHome+"/go/pkg/sumdb", core.NewCacheVolume(cacheNamespace+":gosumdb"), owner).
		WithMountedCache(devboxHome+"/.cache/go-build", core.NewCacheVolume(cacheNamespace+":gobuild"), owner).
		WithEnvVariable("GOCACHE", devboxHome+"/.cache/go-build").
		WithMountedCache(devboxHome+"/.cache/golangci-lint", core.NewCacheVolume(cacheNamespace+":golangci-lint"), owner)
}

// task returns the devbox environment with `devbox run -- task <target>`
// queued as its next exec. Every task-based function calls it, directly or
// through [Ci.runTask], so they all run their targets the same way.
func (m *Ci) task(target string) *core.Container {
	return m.env().WithExec([]string{"devbox", "run", "--", "task", target})
}

// runTask runs a Taskfile target inside the devbox environment, failing if it
// exits non-zero.
func (m *Ci) runTask(ctx context.Context, target string) error {
	_, err := m.task(target).Sync(ctx)
	return err
}

// checkError runs a check of another module and returns the failure of the
// check as an error. It returns nil when the check passes.
func checkError(ctx context.Context, check *core.Check) error {
	failure, err := check.Error(ctx)
	if err != nil {
		return fmt.Errorf("run check: %w", err)
	}
	if failure == nil {
		return nil
	}
	message, err := failure.Message(ctx)
	if err != nil {
		return fmt.Errorf("read check failure: %w", err)
	}
	return errors.New(message)
}

// Binary compiles the go_template binary for the given platform via GoReleaser
// in snapshot mode, so it builds the same artifact that a release ships.
func (m *Ci) Binary(
	ctx context.Context,
	// Target build platform (e.g. "linux/arm64"). Defaults to linux/amd64.
	// +optional
	platform core.Platform,
) (*core.File, error) {
	if platform == "" {
		platform = core.Platform("linux/amd64")
	}
	return m.BinarySnapshot(ctx, platform)
}
