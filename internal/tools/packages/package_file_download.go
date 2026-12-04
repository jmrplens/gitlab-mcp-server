// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package packages

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opFileDownload names the download of a package file by its ID in every
// error it wraps.
const opFileDownload = "package_file_download"

// packageFileDownloadPathFormat is GET /projects/:id/packages/:package_id/
// package_files/:package_file_id/download, with the project's escaped ID or
// path and the two IDs in its segments. client-go has no method for it, so
// the request is built here.
const packageFileDownloadPathFormat = "projects/%s/packages/%d/package_files/%d/download"

// The hints a refusal of the download carries: a file too large for one
// response, and a 404, which GitLab answers for a package, a file or a
// project it does not find alike, and for a file that is not installable.
const (
	hintFileDownloadTooLarge = "the file is too large to return in one MCP response; for a generic package use package.download, which streams the file to a local path, or download it from GitLab directly (GET /projects/:id/packages/:package_id/package_files/:package_file_id/download)"
	hintFileDownloadNotFound = "verify package_id with package.list and package_file_id with package.file_list; GitLab serves only a file of a package in the default or deprecated status, and answers 404 for any other"
)

// FileDownloadInput names one file of a package by the two IDs package.list
// and package.file_list return, which works for a package of every type.
type FileDownloadInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	PackageID     int64                `json:"package_id"              jsonschema:"Package ID, as package.list or package.group_list returns it,required"`
	PackageFileID int64                `json:"package_file_id"         jsonschema:"Package file ID, as package.file_list returns it,required"`
	DownloadMode  string               `json:"download_mode,omitempty" jsonschema:"How GitLab hands over a file kept in object storage: proxy streams it through GitLab, direct redirects to object storage or a CDN, which the server follows without the credential headers once the redirect leaves the instance's host and its subdomains. GitLab honors it only when its object storage configuration allows that mode. Leave it out to keep that default"`
}

// FileDownloadOutput is one downloaded package file, its bytes base64-encoded
// and bounded by [toolutil.MaxDownloadBytes].
type FileDownloadOutput struct {
	toolutil.HintableOutput
	ProjectID     string `json:"project_id"`
	PackageID     int64  `json:"package_id"`
	PackageFileID int64  `json:"package_file_id"`
	ContentType   string `json:"content_type,omitempty"`
	SizeBytes     int    `json:"size_bytes"`
	ContentBase64 string `json:"content_base64"`
}

// FileDownload downloads one file of a package by its ID, through GET
// /projects/:id/packages/:package_id/package_files/:package_file_id/download,
// and returns its bytes base64-encoded. The body is read under the shared
// download ceiling and refused whole above it.
func FileDownload(ctx context.Context, client *gitlabclient.Client, input FileDownloadInput) (FileDownloadOutput, error) {
	if err := toolutil.RequireProjectItem(ctx, opFileDownload, input.ProjectID, paramPackageID, input.PackageID); err != nil {
		return FileDownloadOutput{}, err
	}
	if input.PackageFileID <= 0 {
		return FileDownloadOutput{}, toolutil.ErrRequiredInt64(opFileDownload, "package_file_id")
	}
	path := fmt.Sprintf(packageFileDownloadPathFormat, gl.PathEscape(input.ProjectID.String()), input.PackageID, input.PackageFileID)
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	query := fileDownloadOptions{DownloadMode: input.DownloadMode}
	req, err := client.GL().NewRequest(http.MethodGet, path, query, []gl.RequestOptionFunc{gl.WithContext(limited)})
	if err != nil {
		return FileDownloadOutput{}, toolutil.WrapErr(opFileDownload, err)
	}
	var body bytes.Buffer
	resp, err := client.GL().Do(req, &body)
	if err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return FileDownloadOutput{}, toolutil.WrapErrWithHint(opFileDownload, err, hintFileDownloadTooLarge)
		}
		return FileDownloadOutput{}, toolutil.WrapErrWithStatusHint(opFileDownload, err, http.StatusNotFound, hintFileDownloadNotFound)
	}
	data, err := toolutil.ReadDownload(opFileDownload, &body, hintFileDownloadTooLarge)
	if err != nil {
		return FileDownloadOutput{}, err
	}
	out := FileDownloadOutput{
		ProjectID:     input.ProjectID.String(),
		PackageID:     input.PackageID,
		PackageFileID: input.PackageFileID,
		SizeBytes:     len(data),
		ContentBase64: base64.StdEncoding.EncodeToString(data),
	}
	if resp != nil && resp.Response != nil {
		out.ContentType = resp.Header.Get("Content-Type")
	}
	return out, nil
}

// fileDownloadOptions is the query of the download: the transfer mode the
// route declares, left out when empty so GitLab applies its default.
type fileDownloadOptions struct {
	DownloadMode string `url:"download_mode,omitempty"`
}

// FormatFileDownloadMarkdown renders a package file downloaded by its ID as
// the card of one object; the bytes travel in the structured output.
func FormatFileDownloadMarkdown(out FileDownloadOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Package File %d", out.PackageFileID))
	c.Field("Project", out.ProjectID)
	c.Int("Package ID", out.PackageID)
	c.Int("Package File ID", out.PackageFileID)
	c.Code("Content Type", out.ContentType)
	c.Field("Size", fmt.Sprintf("%d bytes", out.SizeBytes))
	c.Note("_Content is base64-encoded in the structured JSON output._")
	c.End(toolutil.HintAction(actionPackageFileList, "list the package's other files"))
	return b.String()
}
