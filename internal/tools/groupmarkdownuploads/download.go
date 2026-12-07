// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupmarkdownuploads

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The spec names and canonical IDs of the two downloads.
const (
	actionGroupUploadDownloadByID     = "group_upload_download_by_id"
	actionGroupUploadDownloadBySecret = "group_upload_download_by_secret"

	idGroupUploadDownloadByID     = groupDomainPrefix + actionGroupUploadDownloadByID
	idGroupUploadDownloadBySecret = groupDomainPrefix + actionGroupUploadDownloadBySecret
)

// The operations the two downloads report under.
const (
	opDownloadByID     = "group_upload_download_by_id"
	opDownloadBySecret = "group_upload_download_by_secret"
)

// The hints a refusal of a download carries: a file too large for one
// response, and a 404, which GitLab answers for an upload or a group it does
// not find alike.
const (
	hintDownloadTooLarge = "the upload is too large to return in one MCP response; download it from GitLab directly"
	hintDownloadNotFound = "verify upload_id, or the secret and filename, with group.group_upload_list (the secret and filename are the two segments of an upload's URL after /uploads/); reading a group's uploads requires access to the group"
)

// DownloadByIDInput names one upload of a group by its ID.
type DownloadByIDInput struct {
	GroupID  toolutil.StringOrInt `json:"group_id"  jsonschema:"The ID or URL-encoded path of the group,required"`
	UploadID int64                `json:"upload_id" jsonschema:"The ID of the upload, as group.group_upload_list answers it,required"`
}

// DownloadBySecretInput names one upload of a group by its secret and file
// name, the two segments of its URL after /uploads/.
type DownloadBySecretInput struct {
	GroupID  toolutil.StringOrInt `json:"group_id" jsonschema:"The ID or URL-encoded path of the group,required"`
	Secret   string               `json:"secret"   jsonschema:"The 32-character secret of the upload, the segment of its URL after /uploads/,required"`
	Filename string               `json:"filename" jsonschema:"The file name of the upload, the last segment of its URL,required"`
}

// DownloadOutput is one downloaded upload, its bytes base64-encoded and
// bounded by [toolutil.MaxDownloadBytes].
type DownloadOutput struct {
	toolutil.HintableOutput
	GroupID       string `json:"group_id"`
	UploadID      int64  `json:"upload_id,omitempty"`
	Filename      string `json:"filename,omitempty"`
	SizeBytes     int    `json:"size_bytes"`
	ContentBase64 string `json:"content_base64"`
}

// DownloadByID downloads a group's upload by its ID, through GET
// /groups/:id/uploads/:upload_id. The body is read under the shared download
// ceiling and refused whole above it.
func DownloadByID(ctx context.Context, client *gitlabclient.Client, input DownloadByIDInput) (DownloadOutput, error) {
	if err := ctx.Err(); err != nil {
		return DownloadOutput{}, err
	}
	if input.GroupID.String() == "" {
		return DownloadOutput{}, toolutil.ErrRequiredString(opDownloadByID, "group_id")
	}
	if input.UploadID <= 0 {
		return DownloadOutput{}, toolutil.ErrRequiredInt64(opDownloadByID, "upload_id")
	}
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	body, _, err := client.GL().GroupMarkdownUploads.DownloadGroupMarkdownUploadByID(input.GroupID.String(), input.UploadID, gl.WithContext(limited))
	data, err := readUpload(opDownloadByID, body, err)
	if err != nil {
		return DownloadOutput{}, err
	}
	return DownloadOutput{GroupID: input.GroupID.String(), UploadID: input.UploadID, SizeBytes: len(data), ContentBase64: base64.StdEncoding.EncodeToString(data)}, nil
}

// DownloadBySecret downloads a group's upload by its secret and file name,
// through GET /groups/:id/uploads/:secret/:filename. The body is read under
// the shared download ceiling and refused whole above it.
func DownloadBySecret(ctx context.Context, client *gitlabclient.Client, input DownloadBySecretInput) (DownloadOutput, error) {
	if err := ctx.Err(); err != nil {
		return DownloadOutput{}, err
	}
	if input.GroupID.String() == "" {
		return DownloadOutput{}, toolutil.ErrRequiredString(opDownloadBySecret, "group_id")
	}
	if strings.TrimSpace(input.Secret) == "" {
		return DownloadOutput{}, toolutil.ErrRequiredString(opDownloadBySecret, "secret")
	}
	if strings.TrimSpace(input.Filename) == "" {
		return DownloadOutput{}, toolutil.ErrRequiredString(opDownloadBySecret, "filename")
	}
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	body, _, err := client.GL().GroupMarkdownUploads.DownloadGroupMarkdownUploadBySecretAndFilename(input.GroupID.String(), input.Secret, input.Filename, gl.WithContext(limited))
	data, err := readUpload(opDownloadBySecret, body, err)
	if err != nil {
		return DownloadOutput{}, err
	}
	return DownloadOutput{GroupID: input.GroupID.String(), Filename: input.Filename, SizeBytes: len(data), ContentBase64: base64.StdEncoding.EncodeToString(data)}, nil
}

// readUpload turns the answer of a download into its bytes: GitLab's
// refusal into an error with the hint its status names, and the body into
// bytes read under the ceiling, closed once read.
func readUpload(op string, body io.ReadCloser, err error) ([]byte, error) {
	if err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return nil, toolutil.WrapErrWithHint(op, err, hintDownloadTooLarge)
		}
		return nil, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, hintDownloadNotFound)
	}
	defer body.Close()
	return toolutil.ReadDownload(op, body, hintDownloadTooLarge)
}

// FormatDownloadMarkdown renders a downloaded upload as the card of one
// object; the bytes travel in the structured output.
func FormatDownloadMarkdown(out DownloadOutput) string {
	var b strings.Builder
	heading := "Group Upload"
	if out.UploadID > 0 {
		heading = fmt.Sprintf("Group Upload %d", out.UploadID)
	}
	c := toolutil.NewCard(&b, heading)
	c.Field("Group", out.GroupID)
	c.Field("File Name", out.Filename)
	c.Field("Size", fmt.Sprintf("%d bytes", out.SizeBytes))
	c.Note("_Content is base64-encoded in the structured JSON output._")
	c.End(toolutil.HintAction(idGroupUploadList, "list the group's other uploads"))
	return b.String()
}
