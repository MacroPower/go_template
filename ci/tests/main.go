// Package tests holds the integration tests of the ci module. The tests do not
// have the +check annotation, because `dagger check -m ci/tests` also runs the
// checks of every module that dagger.toml installs. Run [Tests.All] instead:
//
//	dagger api call -m ci/tests all
package tests

import (
	"context"
	"fmt"
	"strings"

	"dagger.io/dagger/core"
	"golang.org/x/sync/errgroup"

	"dagger/tests/internal/dagger/clients/ci"
)

// Tests provides integration tests for the ci module. It leaves out the checks
// of that module, because the check job in validate.yaml runs them.
type Tests struct{}

// All runs all tests in parallel.
func (m *Tests) All(ctx context.Context) error {
	g, ctx := errgroup.WithContext(ctx)

	g.Go(func() error { return m.TestBuildDist(ctx) })
	g.Go(func() error { return m.TestBuildImageMetadata(ctx) })
	g.Go(func() error { return m.TestImageRuns(ctx) })
	g.Go(func() error { return m.TestBinary(ctx) })

	return g.Wait()
}

// TestBuildDist verifies that [Ci.Build] returns a dist directory containing
// expected entries (checksums and at least one platform archive).
func (m *Tests) TestBuildDist(ctx context.Context) error {
	entries, err := ci.New().Build().Entries(ctx)
	if err != nil {
		return fmt.Errorf("list dist entries: %w", err)
	}

	hasChecksums := false
	hasArchive := false
	for _, entry := range entries {
		if strings.Contains(entry, "checksums") {
			hasChecksums = true
		}
		if strings.Contains(entry, "linux_amd64") || strings.Contains(entry, "linux_arm64") {
			hasArchive = true
		}
	}

	if !hasChecksums {
		return fmt.Errorf("dist missing checksums file (entries: %v)", entries)
	}
	if !hasArchive {
		return fmt.Errorf("dist missing platform archive (entries: %v)", entries)
	}
	return nil
}

// TestBuildImageMetadata verifies that [Ci.BuildImages] produces
// containers with expected OCI labels and entrypoint for each platform.
func (m *Tests) TestBuildImageMetadata(ctx context.Context) error {
	dist := ci.New().Build()

	containers, err := ci.New().BuildImages(ctx, ci.CiBuildImagesOpts{
		Version: "v0.0.0-test",
		Dist:    dist,
	})
	if err != nil {
		return fmt.Errorf("build images: %w", err)
	}
	if len(containers) != 2 {
		return fmt.Errorf("expected 2 platform containers, got %d", len(containers))
	}

	for i, ctr := range containers {
		version, err := ctr.Label(ctx, "org.opencontainers.image.version")
		if err != nil {
			return fmt.Errorf("[%d]: version label: %w", i, err)
		}
		if version != "v0.0.0-test" {
			return fmt.Errorf("[%d]: version label = %q, want %q", i, version, "v0.0.0-test")
		}

		title, err := ctr.Label(ctx, "org.opencontainers.image.title")
		if err != nil {
			return fmt.Errorf("[%d]: title label: %w", i, err)
		}
		if title != "go_template" {
			return fmt.Errorf("[%d]: title label = %q, want %q", i, title, "go_template")
		}

		created, err := ctr.Label(ctx, "org.opencontainers.image.created")
		if err != nil {
			return fmt.Errorf("[%d]: created label: %w", i, err)
		}
		if created == "" {
			return fmt.Errorf("[%d]: created label is empty", i)
		}

		ep, err := ctr.Entrypoint(ctx)
		if err != nil {
			return fmt.Errorf("[%d]: entrypoint: %w", i, err)
		}
		if len(ep) != 1 || ep[0] != "go_template" {
			return fmt.Errorf("[%d]: entrypoint = %v, want [go_template]", i, ep)
		}
	}

	return nil
}

// TestImageRuns verifies that the image for the platform of the engine starts
// the go_template binary. The image has a scratch base, so a binary that needs
// a dynamic loader does not start there.
func (m *Tests) TestImageRuns(ctx context.Context) error {
	native, err := core.DefaultPlatform(ctx)
	if err != nil {
		return fmt.Errorf("read engine platform: %w", err)
	}

	containers, err := ci.New().BuildImages(ctx)
	if err != nil {
		return fmt.Errorf("build images: %w", err)
	}

	for _, ctr := range containers {
		platform, err := ctr.Platform(ctx)
		if err != nil {
			return fmt.Errorf("read image platform: %w", err)
		}
		if platform != native {
			continue
		}

		_, err = ctr.
			WithExec([]string{"version"}, core.ContainerWithExecOpts{UseEntrypoint: true}).
			Sync(ctx)
		if err != nil {
			return fmt.Errorf("run image for %s: %w", platform, err)
		}

		return nil
	}

	return fmt.Errorf("no image for engine platform %s", native)
}

// TestBinary verifies that [Ci.Binary] compiles the go_template binary.
func (m *Tests) TestBinary(ctx context.Context) error {
	size, err := ci.New().Binary().Size(ctx)
	if err != nil {
		return fmt.Errorf("binary: %w", err)
	}
	if size == 0 {
		return fmt.Errorf("binary has zero size")
	}
	return nil
}
