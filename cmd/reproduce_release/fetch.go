// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/releaseassets"
)

const (
	// defaultRepository is the repository a release is downloaded from when
	// neither REPO nor GITHUB_REPOSITORY names one.
	defaultRepository = "jmrplens/gitlab-mcp-server"
	// oidcIssuer is the issuer of the certificate that signs checksums.txt:
	// GitHub Actions' OIDC provider.
	oidcIssuer = "https://token.actions.githubusercontent.com"
	// checksumsName and checksumsBundle are the checksum file every release
	// publishes and its Sigstore bundle.
	checksumsName   = "checksums.txt"
	checksumsBundle = "checksums.txt.sigstore.json"
	// noticesName is the notices file every release since 3.2.0 publishes
	// beside its binaries, listed in its checksum file.
	noticesName = "THIRD_PARTY_NOTICES"
)

// fetchPatterns are the assets a reproduction downloads: the binaries of
// each operating system and the notices, and never the Claude Desktop
// bundles (gitlab-mcp-server-<os>.mcpb), which are no binary GoReleaser
// built and which one glob for the whole prefix would also take.
var fetchPatterns = []string{
	"gitlab-mcp-server-darwin-*", "gitlab-mcp-server-linux-*", "gitlab-mcp-server-windows-*",
	noticesName, checksumsName, checksumsBundle,
}

// runTool runs a program found on PATH with its output on stderr, behind a
// seam so a test can stand in for gh and cosign.
var runTool = func(ctx context.Context, stderr io.Writer, name string, args ...string) error {
	bin, err := exec.LookPath(name)
	if err != nil {
		return fmt.Errorf("%s is not on PATH, and fetching a release needs it: %w", name, err)
	}
	cmd := exec.CommandContext(ctx, bin, args...) //#nosec G204 -- gh or cosign from PATH, with arguments this file builds
	cmd.Stdout, cmd.Stderr = stderr, stderr
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, args[0], err)
	}
	return nil
}

// emptyFetchDir empties dest for a download, refusing a directory that holds
// anything and no checksums.txt: only one an earlier fetch wrote is emptied,
// so a -fetch naming the wrong directory, the repository itself among them,
// loses nothing.
func emptyFetchDir(dest string) error {
	entries, err := os.ReadDir(dest)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	if _, err = os.Stat(filepath.Join(dest, checksumsName)); err != nil {
		return fmt.Errorf("%s holds files and no %s, so it is not a directory an earlier fetch wrote; name a new or empty one", dest, checksumsName)
	}
	return os.RemoveAll(dest)
}

// fetchRelease downloads the assets of release tag into dest, which it
// empties first when an earlier fetch wrote it, and verifies them the way scripts/fetch-release-assets.sh
// does: checksums.txt against its Sigstore bundle, signed by the release
// workflow at that tag, and the notices against checksums.txt. Each binary
// is held to checksums.txt later, when it is read. The repository is REPO,
// then GITHUB_REPOSITORY, then this one; gh reads its own credentials.
func fetchRelease(ctx context.Context, tag, dest string, getenv func(string) string, stderr io.Writer) error {
	repo := firstNonEmpty(getenv("REPO"), getenv("GITHUB_REPOSITORY"), defaultRepository)
	if err := emptyFetchDir(dest); err != nil {
		return err
	}
	if err := os.MkdirAll(dest, 0o750); err != nil {
		return err
	}
	fmt.Fprintf(stderr, "Downloading %s assets from %s into %s\n", tag, repo, dest)
	args := []string{"release", "download", tag, "--repo", repo, "--dir", dest, "--clobber"}
	for _, pattern := range fetchPatterns {
		args = append(args, "--pattern", pattern)
	}
	if err := runTool(ctx, stderr, "gh", args...); err != nil {
		return err
	}
	for _, required := range []string{checksumsName, checksumsBundle} {
		if _, err := os.Stat(filepath.Join(dest, required)); errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%s published no %s, so nothing it published can be verified", tag, required)
		} else if err != nil {
			return err
		}
	}
	fmt.Fprintf(stderr, "Verifying %s against its Sigstore bundle\n", checksumsName)
	identity := "https://github.com/" + repo + "/.github/workflows/release.yml@refs/tags/" + tag
	if err := runTool(ctx, stderr, "cosign", "verify-blob",
		"--bundle", filepath.Join(dest, checksumsBundle),
		"--certificate-identity", identity,
		"--certificate-oidc-issuer", oidcIssuer,
		filepath.Join(dest, checksumsName)); err != nil {
		return err
	}
	sums, err := releaseassets.ReadChecksums(filepath.Join(dest, checksumsName))
	if err != nil {
		return err
	}
	// gh says nothing about a pattern that matched nothing, so the notices
	// are required by name: listed, present, and the file the list names.
	if _, err = readPublished(sums, dest, noticesName); err != nil {
		return fmt.Errorf("%s: %w (a release before 3.2.0 published none, and is not covered)", tag, err)
	}
	return nil
}

// firstNonEmpty returns the first of values that is not empty, or "".
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
