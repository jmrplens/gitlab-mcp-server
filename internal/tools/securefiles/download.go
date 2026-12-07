// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package securefiles

import (
	"context"
	"encoding/base64"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opDownload labels every error the download reports.
const opDownload = "gitlab_admin_secure_file_download"

// hintDownloadTooLarge is the way out of a file too large for one response.
const hintDownloadTooLarge = "the file is too large to return in one MCP response; download it from GitLab directly (GET /projects/:id/secure_files/:secure_file_id/download)"

// DownloadInput names one secure file of a project.
type DownloadInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	FileID    int64                `json:"file_id"    jsonschema:"Secure file ID, as admin.secure_file_list returns it,required"`
}

// DownloadOutput is one secure file's content, base64-encoded and bounded by
// [toolutil.MaxDownloadBytes]. A secure file is a certificate, a key or a
// provisioning profile, so its bytes travel in the structured output alone
// and the Markdown card never shows them.
type DownloadOutput struct {
	toolutil.HintableOutput
	ProjectID     string `json:"project_id"`
	FileID        int64  `json:"file_id"`
	SizeBytes     int    `json:"size_bytes"`
	ContentBase64 string `json:"content_base64"`
}

// Download downloads a secure file's content through
// SecureFiles.DownloadSecureFile, GET
// /projects/:id/secure_files/:secure_file_id/download, under the shared
// download ceiling.
func Download(ctx context.Context, client *gitlabclient.Client, input DownloadInput) (DownloadOutput, error) {
	if err := toolutil.RequireProjectItem(ctx, opDownload, input.ProjectID, "file_id", input.FileID); err != nil {
		return DownloadOutput{}, err
	}
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	body, _, err := client.GL().SecureFiles.DownloadSecureFile(input.ProjectID.String(), input.FileID, gl.WithContext(limited))
	if err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return DownloadOutput{}, toolutil.WrapErrWithHint(opDownload, err, hintDownloadTooLarge)
		}
		return DownloadOutput{}, toolutil.WrapErrWithStatusHint(opDownload, err, http.StatusNotFound, "verify file_id with admin.secure_file_list")
	}
	defer func() { _ = body.Close() }()
	data, err := toolutil.ReadDownload(opDownload, body, hintDownloadTooLarge)
	if err != nil {
		return DownloadOutput{}, err
	}
	return DownloadOutput{
		ProjectID:     input.ProjectID.String(),
		FileID:        input.FileID,
		SizeBytes:     len(data),
		ContentBase64: base64.StdEncoding.EncodeToString(data),
	}, nil
}
