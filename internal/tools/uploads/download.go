// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package uploads

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The operations the two downloads wrap their errors with.
const (
	opDownload         = "projectUploadDownload"
	opDownloadBySecret = "projectUploadDownloadBySecret"
)

// The hints a refused or oversized download carries.
const (
	hintDownloadNotFound = "verify the upload with project.upload_list; an upload GitLab keeps for a deleted note or a project the caller cannot read answers 404"
	hintDownloadTooLarge = "the upload is larger than the server downloads; open the attachment's link, the /uploads/ URL in the Markdown that references it, in a browser instead"
)

// DownloadInput names an upload by its numeric ID.
type DownloadInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	UploadID  int64                `json:"upload_id"  jsonschema:"ID of the upload, as project.upload_list lists it,required"`
}

// DownloadBySecretInput names an upload by the secret and filename of its
// /uploads/<secret>/<filename> URL.
type DownloadBySecretInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Secret    string               `json:"secret"     jsonschema:"32-character upload secret from the upload URL (/uploads/<secret>/<filename>),required"`
	Filename  string               `json:"filename"   jsonschema:"Filename of the upload as it appears in the upload URL,required"`
}

// DownloadOutput is an upload's content, base64-encoded.
type DownloadOutput struct {
	toolutil.HintableOutput
	ProjectID     string `json:"project_id"`
	UploadID      int64  `json:"upload_id,omitempty"`
	Filename      string `json:"filename,omitempty"`
	ContentType   string `json:"content_type,omitempty"`
	SizeBytes     int    `json:"size_bytes"`
	ContentBase64 string `json:"content_base64"`
}

// Download reads a project Markdown upload by its numeric ID, through
// ProjectMarkdownUploads.DownloadProjectMarkdownUploadByID (GET
// /projects/:id/uploads/:upload_id), under the shared download ceiling.
func Download(ctx context.Context, client *gitlabclient.Client, input DownloadInput) (DownloadOutput, error) {
	if err := ctx.Err(); err != nil {
		return DownloadOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return DownloadOutput{}, toolutil.ErrRequiredString(opDownload, "project_id")
	}
	if input.UploadID <= 0 {
		return DownloadOutput{}, toolutil.ErrRequiredInt64(opDownload, "upload_id")
	}
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	body, resp, err := client.GL().ProjectMarkdownUploads.DownloadProjectMarkdownUploadByID(string(input.ProjectID), input.UploadID, gl.WithContext(limited))
	out, err := readUpload(opDownload, body, resp, err)
	if err != nil {
		return DownloadOutput{}, err
	}
	out.ProjectID, out.UploadID = string(input.ProjectID), input.UploadID
	return out, nil
}

// DownloadBySecret reads a project Markdown upload by the secret and
// filename of its URL, through
// ProjectMarkdownUploads.DownloadProjectMarkdownUploadBySecretAndFilename
// (GET /projects/:id/uploads/:secret/:filename), under the shared download
// ceiling.
func DownloadBySecret(ctx context.Context, client *gitlabclient.Client, input DownloadBySecretInput) (DownloadOutput, error) {
	if err := ctx.Err(); err != nil {
		return DownloadOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return DownloadOutput{}, toolutil.ErrRequiredString(opDownloadBySecret, "project_id")
	}
	if strings.TrimSpace(input.Secret) == "" {
		return DownloadOutput{}, toolutil.ErrRequiredString(opDownloadBySecret, "secret")
	}
	if strings.TrimSpace(input.Filename) == "" {
		return DownloadOutput{}, toolutil.ErrRequiredString(opDownloadBySecret, "filename")
	}
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	body, resp, err := client.GL().ProjectMarkdownUploads.DownloadProjectMarkdownUploadBySecretAndFilename(
		string(input.ProjectID), input.Secret, input.Filename, gl.WithContext(limited),
	)
	out, err := readUpload(opDownloadBySecret, body, resp, err)
	if err != nil {
		return DownloadOutput{}, err
	}
	out.ProjectID, out.Filename = string(input.ProjectID), input.Filename
	return out, nil
}

// readUpload reads what a download answered, closing the body, and refuses
// one above the ceiling.
func readUpload(op string, body io.ReadCloser, resp *gl.Response, err error) (DownloadOutput, error) {
	if err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return DownloadOutput{}, toolutil.WrapErrWithHint(op, err, hintDownloadTooLarge)
		}
		return DownloadOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, hintDownloadNotFound)
	}
	defer body.Close()
	data, err := toolutil.ReadDownload(op, body, hintDownloadTooLarge)
	if err != nil {
		return DownloadOutput{}, err
	}
	out := DownloadOutput{SizeBytes: len(data), ContentBase64: base64.StdEncoding.EncodeToString(data)}
	if resp != nil && resp.Response != nil {
		out.ContentType = resp.Header.Get("Content-Type")
	}
	return out, nil
}

// FormatDownloadMarkdown renders a downloaded upload as the card of one
// object; the bytes travel in the structured output.
func FormatDownloadMarkdown(out DownloadOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Project Upload")
	c.Field("Project", out.ProjectID)
	if out.UploadID > 0 {
		c.Int("Upload ID", out.UploadID)
	}
	c.Field("Filename", out.Filename)
	c.Field("Content type", out.ContentType)
	c.Int("Size (bytes)", int64(out.SizeBytes))
	c.Note("The content is in content_base64 of the structured output.")
	c.End(toolutil.HintAction(actionUploadList, "list the project's other uploads"))
	return b.String()
}
