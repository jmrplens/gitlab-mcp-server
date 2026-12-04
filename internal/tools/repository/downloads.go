// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package repository

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The labels the errors of the two downloads carry.
const (
	opArchiveDownload  = "repositoryArchiveDownload"
	opSnapshotDownload = "repositorySnapshotDownload"
)

// The ways out of a download this action will not carry, whichever ceiling
// stopped it: the shared download ceiling, or the client-wide response
// ceiling. Each names what fetches the same bytes outside an MCP response.
const (
	errArchiveTooLarge  = "the archive is too large to return in one MCP response; narrow it with path or exclude_paths, or fetch the URL repository.archive builds"
	errSnapshotTooLarge = "the snapshot is too large to return in one MCP response; download it from GitLab directly (GET /projects/:id/snapshot) or clone the repository"
)

// archiveFormats are the formats GitLab's archive route accepts as the
// suffix of its path (Gitlab::PathRegex.archive_formats_regex).
var archiveFormats = []string{"bz2", "gz", "tar", "tar.bz2", "tar.gz", "tb2", "tbz", "tbz2", "tgz", "zip"}

// archiveRefTypes are the values GitLab accepts for ref_type.
var archiveRefTypes = []string{"heads", "tags"}

// ArchiveDownloadInput defines the parameters of a repository archive
// download, GET /projects/:id/repository/archive[.format].
type ArchiveDownloadInput struct {
	ProjectID       toolutil.StringOrInt `json:"project_id"                  jsonschema:"Project ID or URL-encoded path,required"`
	SHA             string               `json:"sha,omitempty"               jsonschema:"Commit SHA, branch or tag to archive (default: the tip of the default branch)"`
	RefType         string               `json:"ref_type,omitempty"          jsonschema:"Type of the ref in sha when a branch and a tag share its name: heads (the branch) or tags (the tag)"`
	Format          string               `json:"format,omitempty"            jsonschema:"Archive format: tar.gz, tar.bz2, tbz, tbz2, tb2, bz2, tar, gz, tgz or zip (default: tar.gz)"`
	Path            string               `json:"path,omitempty"              jsonschema:"Subdirectory of the repository to archive (default: the whole repository)"`
	ExcludePaths    []string             `json:"exclude_paths,omitempty"     jsonschema:"Paths to leave out of the archive, each one the commit holds: GitLab answers 404 for a path it does not"`
	IncludeLFSBlobs *bool                `json:"include_lfs_blobs,omitempty" jsonschema:"Include the objects of Git LFS files rather than their pointers (default true)"`
}

// ArchiveDownloadOutput is a downloaded repository archive: what it was
// asked by, the media type GitLab declared, and its bytes base64-encoded.
type ArchiveDownloadOutput struct {
	toolutil.HintableOutput
	ProjectID     string   `json:"project_id"`
	SHA           string   `json:"sha,omitempty"`
	Format        string   `json:"format"`
	Path          string   `json:"path,omitempty"`
	ExcludePaths  []string `json:"exclude_paths,omitempty"`
	ContentType   string   `json:"content_type,omitempty"`
	ContentBase64 string   `json:"content_base64"`
	SizeBytes     int      `json:"size_bytes"`
}

// DownloadArchive downloads a repository's archive through client-go's
// StreamArchive, read under the shared download ceiling
// ([toolutil.MaxDownloadBytes]) set as a response limit on this request, so
// an archive over it stops the read there and is answered with the way to
// narrow it rather than truncated.
//
// client-go's ArchiveOptions models sha and path only, so ref_type,
// exclude_paths and include_lfs_blobs travel in the query through
// [archiveQueryOption], each only when the caller set it.
func DownloadArchive(ctx context.Context, client *gitlabclient.Client, input ArchiveDownloadInput) (ArchiveDownloadOutput, error) {
	if err := ctx.Err(); err != nil {
		return ArchiveDownloadOutput{}, err
	}
	if input.ProjectID == "" {
		return ArchiveDownloadOutput{}, errors.New(opArchiveDownload + ": project_id is required")
	}
	format := input.Format
	if format == "" {
		format = "tar.gz"
	}
	if !slices.Contains(archiveFormats, format) {
		return ArchiveDownloadOutput{}, fmt.Errorf("%s: format %q is not one GitLab archives in; use one of %s", opArchiveDownload, format, strings.Join(archiveFormats, ", "))
	}
	if input.RefType != "" && !slices.Contains(archiveRefTypes, input.RefType) {
		return ArchiveDownloadOutput{}, fmt.Errorf("%s: ref_type %q is neither heads nor tags", opArchiveDownload, input.RefType)
	}
	opts := &gl.ArchiveOptions{Format: new(format)}
	if input.SHA != "" {
		opts.SHA = new(input.SHA)
	}
	if input.Path != "" {
		opts.Path = new(input.Path)
	}
	excluded := nonBlank(input.ExcludePaths)
	var body bytes.Buffer
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	resp, err := client.GL().Repositories.StreamArchive(string(input.ProjectID), &body, opts,
		gl.WithContext(limited), archiveQueryOption(input.RefType, excluded, input.IncludeLFSBlobs))
	if err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return ArchiveDownloadOutput{}, toolutil.WrapErrWithHint(opArchiveDownload, err, errArchiveTooLarge)
		}
		return ArchiveDownloadOutput{}, toolutil.WrapErrWithStatusHint(opArchiveDownload, err, http.StatusNotFound,
			"verify project_id with project.get and sha with branch.list or tag.list; path and every exclude_paths entry must exist at sha, and an empty repository has no archive")
	}
	return ArchiveDownloadOutput{
		ProjectID:     string(input.ProjectID),
		SHA:           input.SHA,
		Format:        format,
		Path:          input.Path,
		ExcludePaths:  excluded,
		ContentType:   resp.Header.Get("Content-Type"),
		ContentBase64: base64.StdEncoding.EncodeToString(body.Bytes()),
		SizeBytes:     body.Len(),
	}, nil
}

// nonBlank returns the values that hold more than white space, trimmed.
func nonBlank(values []string) []string {
	var out []string
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// archiveQueryOption writes the archive parameters client-go's
// ArchiveOptions does not model into the query of the GET: ref_type,
// exclude_paths, which GitLab reads as a comma-separated list
// (CommaSeparatedToArray), and include_lfs_blobs, sent only when the caller
// set it since GitLab defaults it to true. With none of them set the request
// goes out as client-go built it.
func archiveQueryOption(refType string, excludePaths []string, includeLFSBlobs *bool) gl.RequestOptionFunc {
	return func(req *retryablehttp.Request) error {
		if refType == "" && len(excludePaths) == 0 && includeLFSBlobs == nil {
			return nil
		}
		query := req.URL.Query()
		if refType != "" {
			query.Set("ref_type", refType)
		}
		if len(excludePaths) > 0 {
			query.Set("exclude_paths", strings.Join(excludePaths, ","))
		}
		if includeLFSBlobs != nil {
			query.Set("include_lfs_blobs", strconv.FormatBool(*includeLFSBlobs))
		}
		req.URL.RawQuery = query.Encode()
		return nil
	}
}

// snapshotPathFormat is GET /projects/:id/snapshot, with the project's
// escaped ID or path in its segment.
const snapshotPathFormat = "projects/%s/snapshot"

// SnapshotDownloadInput defines the parameters of a repository snapshot
// download, GET /projects/:id/snapshot.
type SnapshotDownloadInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"     jsonschema:"Project ID or URL-encoded path,required"`
	Wiki      bool                 `json:"wiki,omitempty" jsonschema:"Download the snapshot of the project's wiki repository instead of its code repository"`
}

// SnapshotDownloadOutput is a downloaded repository snapshot, an
// uncompressed tar of the Git repository itself, base64-encoded.
type SnapshotDownloadOutput struct {
	toolutil.HintableOutput
	ProjectID     string `json:"project_id"`
	Wiki          bool   `json:"wiki"`
	ContentType   string `json:"content_type,omitempty"`
	ContentBase64 string `json:"content_base64"`
	SizeBytes     int    `json:"size_bytes"`
}

// snapshotQuery is the query of the snapshot route. wiki is sent only when
// the caller asked for the wiki repository.
type snapshotQuery struct {
	Wiki *bool `url:"wiki,omitempty" json:"wiki,omitempty"`
}

// DownloadSnapshot downloads a snapshot of a project's Git repository, or of
// its wiki's, as GitLab streams it: an uncompressed tar of the repository
// directory, which an administrator reads to recover what git clone no
// longer can. GitLab serves it to administrators only. The body is read
// under the shared download ceiling, as [DownloadArchive] reads its own.
//
// client-go has no method for the route, so the GET is built here.
func DownloadSnapshot(ctx context.Context, client *gitlabclient.Client, input SnapshotDownloadInput) (SnapshotDownloadOutput, error) {
	if err := ctx.Err(); err != nil {
		return SnapshotDownloadOutput{}, err
	}
	if input.ProjectID == "" {
		return SnapshotDownloadOutput{}, errors.New(opSnapshotDownload + ": project_id is required")
	}
	query := snapshotQuery{}
	if input.Wiki {
		query.Wiki = new(true)
	}
	path := fmt.Sprintf(snapshotPathFormat, gl.PathEscape(string(input.ProjectID)))
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	req, err := client.GL().NewRequest(http.MethodGet, path, &query, []gl.RequestOptionFunc{gl.WithContext(limited)})
	if err != nil {
		return SnapshotDownloadOutput{}, toolutil.WrapErr(opSnapshotDownload, err)
	}
	var body bytes.Buffer
	resp, err := client.GL().Do(req, &body)
	if err != nil {
		return SnapshotDownloadOutput{}, snapshotDownloadError(err)
	}
	return SnapshotDownloadOutput{
		ProjectID:     string(input.ProjectID),
		Wiki:          input.Wiki,
		ContentType:   resp.Header.Get("Content-Type"),
		ContentBase64: base64.StdEncoding.EncodeToString(body.Bytes()),
		SizeBytes:     body.Len(),
	}, nil
}

// snapshotDownloadError names the way out of each refusal: a body over a
// response ceiling, a caller who is not an administrator, and a project or
// wiki that has no repository to snapshot.
func snapshotDownloadError(err error) error {
	switch {
	case toolutil.IsDownloadTooLarge(err):
		return toolutil.WrapErrWithHint(opSnapshotDownload, err, errSnapshotTooLarge)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(opSnapshotDownload, err,
			"GitLab serves a repository snapshot to administrators only; use repository.archive_download for the files of a ref")
	}
	return toolutil.WrapErrWithStatusHint(opSnapshotDownload, err, http.StatusNotFound,
		"verify project_id with project.get; a project whose repository (or wiki, with wiki=true) was never created has no snapshot")
}
