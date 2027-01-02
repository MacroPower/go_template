package ci

import (
	"context"
	"fmt"
	"strings"

	"dagger.io/dagger/core"

	"dagger/ci/internal/dagger/clients/image"
)

// ReleaseReport captures the results of a release operation including
// image digests, artifact checksums, and a human-readable summary.
// Create instances via [Ci.Release].
type ReleaseReport struct {
	// Dist directory containing release artifacts.
	Dist *core.Directory
	// Tag is the version tag that was released (e.g. "v1.2.3").
	Tag string
	// ImageDigests contains published image digest references
	// (e.g. "registry/image:tag@sha256:hex"), one per tag published.
	ImageDigests []string
	// UniqueDigestCount is the number of unique image digests.
	// Tags may share a manifest, so this can be less than [TagCount].
	UniqueDigestCount int
	// TagCount is the number of tags published.
	TagCount int
}

// Summary returns a Markdown summary of the release suitable for
// $GITHUB_STEP_SUMMARY.
func (r *ReleaseReport) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Release Summary\n\n")
	if r.Tag != "" {
		fmt.Fprintf(&b, "- **Version:** `%s`\n", r.Tag)
	}
	fmt.Fprintf(&b, "- **Tags published:** %d\n", r.TagCount)
	fmt.Fprintf(&b, "- **Unique image digests:** %d\n\n", r.UniqueDigestCount)

	if len(r.ImageDigests) > 0 {
		fmt.Fprintf(&b, "### Published Image Digests\n\n")
		fmt.Fprintf(&b, "| Tag Reference | Digest |\n")
		fmt.Fprintf(&b, "| --- | --- |\n")
		for _, ref := range r.ImageDigests {
			parts := strings.SplitN(ref, "@", 2)
			if len(parts) == 2 {
				fmt.Fprintf(&b, "| `%s` | `%s` |\n", parts[0], parts[1])
			} else {
				fmt.Fprintf(&b, "| `%s` | -- |\n", ref)
			}
		}
	}

	return b.String()
}

// optSecretVariable returns a [core.WithContainerFunc] that conditionally
// adds a secret environment variable. If the secret is nil, the container
// is returned unchanged.
func optSecretVariable(name string, secret *core.Secret) core.WithContainerFunc {
	return func(ctr *core.Container) *core.Container {
		if secret != nil {
			return ctr.WithSecretVariable(name, secret)
		}
		return ctr
	}
}

// PublishImages builds multi-arch container images and publishes them to the
// registry under the supplied tags.
//
// Stable releases are published with multiple tags: :latest, :vX.Y.Z, :vX,
// :vX.Y. Pre-release versions are published with only their exact tag.
//
// +cache="never"
func (m *Ci) PublishImages(
	ctx context.Context,
	// Image tags to publish, with the exact version first (e.g.
	// ["v1.2.3", "v1.2", "v1", "latest"]).
	tags []string,
	// Registry username for authentication.
	// +optional
	registryUsername string,
	// Registry password or token for authentication.
	// +optional
	registryPassword *core.Secret,
	// OIDC token request URL for keyless Sigstore signing. In GitHub Actions
	// this is the ACTIONS_ID_TOKEN_REQUEST_URL environment variable. When
	// provided along with oidcRequestToken, published images are signed
	// using Sigstore keyless verification (Fulcio + Rekor).
	// +optional
	oidcRequestURL string,
	// Bearer token for the OIDC token request. In GitHub Actions this is the
	// ACTIONS_ID_TOKEN_REQUEST_TOKEN environment variable.
	// +optional
	oidcRequestToken *core.Secret,
	// Pre-built GoReleaser dist directory. If not provided, runs a snapshot build.
	// +optional
	dist *core.Directory,
) (string, error) {
	// Use the first non-"latest" tag as the version label, or fall back to "snapshot".
	version := "snapshot"
	for _, t := range tags {
		if t != "latest" {
			version = t
			break
		}
	}

	if dist == nil {
		var err error
		dist, err = m.Build(ctx)
		if err != nil {
			return "", err
		}
	}

	digests, err := m.Image.Publish(ctx, m.Registry, tags, m.runtimeImages(dist, version), image.ImagePublishOpts{
		RegistryUsername: registryUsername,
		RegistryPassword: registryPassword,
		OidcRequestURL:   oidcRequestURL,
		OidcRequestToken: oidcRequestToken,
	})
	if err != nil {
		return "", fmt.Errorf("publish images: %w", err)
	}

	unique, err := m.Image.DeduplicateDigests(ctx, digests)
	if err != nil {
		return "", fmt.Errorf("deduplicate digests: %w", err)
	}
	return fmt.Sprintf("published %d tags (%d unique digests)\n%s", len(tags), len(unique), strings.Join(digests, "\n")), nil
}

// Release runs GoReleaser for binaries/archives/signing, then builds the
// container images and publishes them through the image toolchain.
// GoReleaser's Docker support is skipped entirely to avoid Docker-in-Docker.
//
// Both binary archives and container images are signed using Sigstore keyless
// verification when OIDC request credentials are provided. Cosign's built-in
// GitHub Actions provider fetches fresh tokens on demand, avoiding expiry
// issues with pre-fetched tokens.
//
// Returns a [ReleaseReport] containing the dist/ directory (with checksums.txt
// and digests.txt for attestation), published image digests, and a Markdown
// summary suitable for $GITHUB_STEP_SUMMARY.
//
// +cache="never"
func (m *Ci) Release(
	ctx context.Context,
	// GitHub token for creating the release.
	githubToken *core.Secret,
	// Registry username for container image authentication.
	registryUsername string,
	// Registry password or token for container image authentication.
	registryPassword *core.Secret,
	// Version tag to release (e.g. "v1.2.3").
	tag string,
	// OIDC token request URL for keyless Sigstore signing. In GitHub Actions
	// this is the ACTIONS_ID_TOKEN_REQUEST_URL environment variable.
	// +optional
	oidcRequestURL string,
	// Bearer token for the OIDC token request. In GitHub Actions this is the
	// ACTIONS_ID_TOKEN_REQUEST_TOKEN environment variable.
	// +optional
	oidcRequestToken *core.Secret,
) (*ReleaseReport, error) {
	ctr, err := m.releaserBase(ctx)
	if err != nil {
		return nil, err
	}
	ctr = ctr.WithSecretVariable("GITHUB_TOKEN", githubToken)

	// The source excludes .git, so releaserBase bootstraps a repository that has
	// no tags. GORELEASER_CURRENT_TAG gives GoReleaser the version, and the skip
	// of validate turns off its check that the tag exists.
	//
	// Conditionally forward OIDC credentials for GoReleaser blob signing.
	// Cosign (invoked by GoReleaser's signs section) detects
	// ACTIONS_ID_TOKEN_REQUEST_URL/TOKEN and fetches fresh OIDC tokens
	// on demand via its built-in GitHub Actions provider.
	skipFlags := "docker,validate"
	if oidcRequestToken == nil {
		skipFlags = "docker,validate,sign"
	}
	ctr = ctr.
		WithEnvVariable("GORELEASER_CURRENT_TAG", tag).
		WithEnvVariable("ACTIONS_ID_TOKEN_REQUEST_URL", oidcRequestURL).
		With(optSecretVariable("ACTIONS_ID_TOKEN_REQUEST_TOKEN", oidcRequestToken))

	// Run GoReleaser for binaries, archives, and signing (when OIDC creds
	// are provided). Docker is always skipped -- images are published through
	// the image toolchain below.
	dist := ctr.
		WithExec([]string{"goreleaser", "release", "--clean", "--skip=" + skipFlags}).
		Directory("/src/dist")

	// Derive image tags from the version tag.
	tags, err := m.Image.VersionTags(ctx, tag)
	if err != nil {
		return nil, fmt.Errorf("derive version tags: %w", err)
	}

	// Build, publish, and sign the runtime images for all platforms. The image
	// toolchain signs only when it gets an OIDC request token.
	digests, err := m.Image.Publish(ctx, m.Registry, tags, m.runtimeImages(dist, tag), image.ImagePublishOpts{
		RegistryUsername: registryUsername,
		RegistryPassword: registryPassword,
		OidcRequestURL:   oidcRequestURL,
		OidcRequestToken: oidcRequestToken,
	})
	if err != nil {
		return nil, fmt.Errorf("publish images: %w", err)
	}

	// Write digests in checksums format for attest-build-provenance.
	if len(digests) > 0 {
		checksums, err := m.Image.FormatDigestChecksums(ctx, digests)
		if err != nil {
			return nil, fmt.Errorf("format digest checksums: %w", err)
		}
		dist = dist.WithNewFile("digests.txt", checksums)
	}

	unique, err := m.Image.DeduplicateDigests(ctx, digests)
	if err != nil {
		return nil, fmt.Errorf("deduplicate digests: %w", err)
	}
	return &ReleaseReport{
		Dist:              dist,
		Tag:               tag,
		ImageDigests:      digests,
		UniqueDigestCount: len(unique),
		TagCount:          len(tags),
	}, nil
}
