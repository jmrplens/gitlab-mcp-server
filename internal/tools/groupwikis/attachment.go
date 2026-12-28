// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupwikis

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// groupWikiAttachmentsPath is POST /groups/:id/wikis/attachments, with the
// group's escaped ID or path in its segment. client-go uploads a project
// wiki's attachment and not a group's, so the request is built here.
//
//nolint:gosec // G101: a route, not a credential.
const groupWikiAttachmentsPath = "groups/%s/wikis/attachments"

// opUploadAttachment names the upload in every error it wraps.
const opUploadAttachment = "group_wiki_upload_attachment"

// The hints a refused upload carries: the file on a 400, and the role and
// license only where GitLab's answer leaves a missing permission open.
const (
	hintAttachmentInvalid   = "filename must be non-empty and the content valid"
	hintAttachmentForbidden = "uploading a group wiki attachment requires the Planner role, or the Developer role or higher, and a Premium or Ultimate license"
)

// UploadAttachmentInput is a file to upload to a group wiki.
type UploadAttachmentInput struct {
	GroupID       toolutil.StringOrInt `json:"group_id"                 jsonschema:"Group ID or URL-encoded path,required"`
	Filename      string               `json:"filename"                 jsonschema:"Name of the file to upload (e.g. diagram.png),required"`
	ContentBase64 string               `json:"content_base64,omitempty" jsonschema:"Base64-encoded file content. Provide either content_base64 or file_path"`
	FilePath      string               `json:"file_path,omitempty"      jsonschema:"Absolute path to a local file. Provide either file_path or content_base64"`
	Branch        string               `json:"branch,omitempty"         jsonschema:"Branch of the wiki repository to upload the attachment to"`
}

// attachmentFields are the form fields the upload sends beside the file.
type attachmentFields struct {
	Branch string `url:"branch,omitempty" json:"branch,omitempty"`
}

// AttachmentOutput is an attachment uploaded to a group wiki, as
// API::Entities::WikiAttachment renders it.
type AttachmentOutput struct {
	toolutil.HintableOutput
	FileName string `json:"file_name"`
	FilePath string `json:"file_path"`
	Branch   string `json:"branch"`
	URL      string `json:"url"`
	Markdown string `json:"markdown"`
}

// UploadAttachment uploads a file to a group wiki's repository, through
// POST /groups/:id/wikis/attachments as a multipart form whose file field is
// the attachment.
func UploadAttachment(ctx context.Context, client *gitlabclient.Client, input UploadAttachmentInput) (AttachmentOutput, error) {
	if err := ctx.Err(); err != nil {
		return AttachmentOutput{}, err
	}
	if input.GroupID == "" {
		return AttachmentOutput{}, toolutil.ErrRequiredString(opUploadAttachment, "group_id")
	}
	if input.Filename == "" {
		return AttachmentOutput{}, toolutil.ErrRequiredString(opUploadAttachment, "filename")
	}
	reader, err := toolutil.ReadFileOrBase64(opUploadAttachment, input.FilePath, input.ContentBase64)
	if err != nil {
		return AttachmentOutput{}, err
	}
	path := fmt.Sprintf(groupWikiAttachmentsPath, gl.PathEscape(string(input.GroupID)))
	req, err := client.GL().UploadRequest(http.MethodPost, path, reader, input.Filename, gl.UploadFile, &attachmentFields{Branch: input.Branch}, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return AttachmentOutput{}, toolutil.WrapErrWithMessage(opUploadAttachment, err)
	}
	var attachment gl.WikiAttachment
	if _, err = client.GL().Do(req, &attachment); err != nil {
		return AttachmentOutput{}, wrapAttachmentErr(err)
	}
	return AttachmentOutput{
		FileName: attachment.FileName,
		FilePath: attachment.FilePath,
		Branch:   attachment.Branch,
		URL:      attachment.Link.URL,
		Markdown: attachment.Link.Markdown,
	}, nil
}

// wrapAttachmentErr names the file for an upload GitLab refused as invalid
// and the role and license for one it refused as a missing permission.
func wrapAttachmentErr(err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(opUploadAttachment, err, hintAttachmentInvalid)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(opUploadAttachment, err, hintAttachmentForbidden)
	default:
		return toolutil.WrapErrWithMessage(opUploadAttachment, err)
	}
}
