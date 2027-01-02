// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package placeholderreassignments

import (
	"context"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The operations each error is wrapped with.
const (
	opDownload = "group_placeholder_reassignment_download"
	opUpload   = "group_placeholder_reassignment_upload"
)

// defaultCSVName is the file name an upload sends when the caller gives
// none: GitLab reads the content, and the name only labels the file.
const defaultCSVName = "placeholder_reassignments.csv"

// The hints a refusal carries, one per cause ([refusedErr]).
const (
	hintGroup         = "placeholder reassignment works on a top-level group that received a direct transfer import; verify group_id with group.get"
	hintDownloadLarge = "the CSV file is too large to return in one MCP response; download it from GitLab directly (GET /groups/:id/placeholder_reassignments)"
	hintUpload        = "upload the CSV group.placeholder_reassignment_download answered with the GitLab username (or GitLab public email) column filled in; placeholder reassignment works on a top-level group that received a direct transfer import"
	hintOwnerRole     = "placeholder reassignment requires the Owner role in the group"
)

// refusedErr wraps what GitLab refused a request with: the Owner role when its
// answer leaves a missing permission open, and hint when it found no such
// group, or answered with a 422 that it cannot build the file or does not take
// the one sent. A rate limit, which GitLab puts on the upload, and a failure
// of its own go without one.
func refusedErr(operation string, err error, hint string) error {
	switch {
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(operation, err, hintOwnerRole)
	case toolutil.IsHTTPStatus(err, http.StatusNotFound), toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity):
		return toolutil.WrapErrWithHint(operation, err, hint)
	}
	return toolutil.WrapErrWithMessage(operation, err)
}

// GroupInput names the top-level group whose placeholders are read.
type GroupInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Top-level group ID or URL-encoded path,required"`
}

// DownloadOutput is the CSV file of the placeholder users a group still has
// to reassign, bounded by [toolutil.MaxDownloadBytes].
type DownloadOutput struct {
	toolutil.HintableOutput
	GroupID   string `json:"group_id"`
	SizeBytes int    `json:"size_bytes"`
	CSV       string `json:"csv"`
}

// UploadInput is the filled-in CSV file to reassign placeholders with.
type UploadInput struct {
	GroupID       toolutil.StringOrInt `json:"group_id"                 jsonschema:"Top-level group ID or URL-encoded path,required"`
	Filename      string               `json:"filename,omitempty"       jsonschema:"Name of the CSV file, placeholder_reassignments.csv when left out"`
	ContentBase64 string               `json:"content_base64,omitempty" jsonschema:"Base64-encoded CSV content. Provide either content_base64 or file_path"`
	FilePath      string               `json:"file_path,omitempty"      jsonschema:"Absolute path to a local CSV file. Provide either file_path or content_base64"`
}

// UploadOutput is GitLab's acknowledgement of an upload, which it processes
// asynchronously.
type UploadOutput struct {
	toolutil.HintableOutput
	GroupID string `json:"group_id"`
	Message string `json:"message"`
}

// Download downloads the CSV file of the placeholder users a group still has
// to reassign, through GET /groups/:id/placeholder_reassignments.
func Download(ctx context.Context, client *gitlabclient.Client, input GroupInput) (DownloadOutput, error) {
	if err := ctx.Err(); err != nil {
		return DownloadOutput{}, err
	}
	if input.GroupID.String() == "" {
		return DownloadOutput{}, toolutil.ErrRequiredString(opDownload, "group_id")
	}
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	body, _, err := client.GL().GroupPlaceholderReassignments.DownloadPendingReassignments(input.GroupID.String(), gl.WithContext(limited))
	if err != nil {
		return DownloadOutput{}, refusedErr(opDownload, err, hintGroup)
	}
	defer body.Close()
	// client-go hands the body over unread, so a file above the ceiling is met
	// here and never by the error of the call.
	data, err := toolutil.ReadDownload(opDownload, body, hintDownloadLarge)
	if err != nil {
		return DownloadOutput{}, err
	}
	return DownloadOutput{GroupID: input.GroupID.String(), SizeBytes: len(data), CSV: string(data)}, nil
}

// Upload uploads the filled-in CSV file to reassign a group's placeholder
// users, through POST /groups/:id/placeholder_reassignments. GitLab
// processes it asynchronously. It asks each target user to accept unless an
// administrator bypassed that confirmation or the user is an enterprise user
// on GitLab.com, and a reassignment cannot be undone.
func Upload(ctx context.Context, client *gitlabclient.Client, input UploadInput) (UploadOutput, error) {
	if err := ctx.Err(); err != nil {
		return UploadOutput{}, err
	}
	if input.GroupID.String() == "" {
		return UploadOutput{}, toolutil.ErrRequiredString(opUpload, "group_id")
	}
	// The file is streamed rather than read whole first: client-go buffers
	// the multipart body itself, and a second full copy would sit beside it.
	reader, _, release, err := toolutil.OpenFileOrBase64Source(opUpload, input.FilePath, input.ContentBase64)
	if err != nil {
		return UploadOutput{}, err
	}
	defer release()
	filename := input.Filename
	if filename == "" {
		filename = defaultCSVName
	}
	result, _, err := client.GL().GroupPlaceholderReassignments.ReassignPlaceholders(input.GroupID.String(), reader, filename, gl.WithContext(ctx))
	if err != nil {
		return UploadOutput{}, refusedErr(opUpload, err, hintUpload)
	}
	out := UploadOutput{GroupID: input.GroupID.String()}
	if result != nil {
		out.Message = result.Message
	}
	return out, nil
}
