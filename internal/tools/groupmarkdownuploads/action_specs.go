// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupmarkdownuploads

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The spec names, and the canonical catalog IDs built from them. These actions
// are aggregated into the group catalog group, so the ID a model is given is
// the spec name behind that group's prefix; the two are derived from one
// another here rather than spelled twice, since a related-action entry naming
// the bare spec name resolves to nothing.
const (
	groupDomainPrefix = "group."

	actionGroupUpload               = "group_upload"
	actionGroupUploadList           = "group_upload_list"
	actionGroupUploadDeleteByID     = "group_upload_delete_by_id"
	actionGroupUploadDeleteBySecret = "group_upload_delete_by_secret"

	idGroupUpload               = groupDomainPrefix + actionGroupUpload
	idGroupUploadList           = groupDomainPrefix + actionGroupUploadList
	idGroupUploadDeleteByID     = groupDomainPrefix + actionGroupUploadDeleteByID
	idGroupUploadDeleteBySecret = groupDomainPrefix + actionGroupUploadDeleteBySecret

	actionGroupGet = groupDomainPrefix + "get"
)

// ActionSpecs returns canonical specs for group markdown upload actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		groupUploadCreateSpec(actionGroupUpload, toolutil.RouteActionWithRequest(client, Upload), opGroupUpload,
			"Use to upload a file into a group's Markdown attachments store (GitLab 19.0 and later) and obtain a Markdown-embeddable reference for a group or epic description.",
			"Upload a file (via local file_path or base64 content) to a group's Markdown attachments store. Returns: the upload's id, alt text, relative and full URLs, full path, and a Markdown embed reference. See also: gitlab_list_group_markdown_uploads, gitlab_delete_group_markdown_upload_by_id, gitlab_group_get.",
			[]string{idGroupUploadList, idGroupUploadDeleteByID, actionGroupGet},
			[]string{"upload file to group markdown", "attach file to group description", "add markdown image to group", "upload group attachment"}),
		groupUploadReadSpec(actionGroupUploadList, toolutil.RouteAction(client, List), "gitlab_list_group_markdown_uploads",
			"Use to enumerate files uploaded into a group's Markdown attachments store.",
			"List all Markdown uploads in a group. Returns: each upload's id, filename, size, creation time, and uploader (id, username, name, state, avatar, web URL), plus pagination metadata. See also: gitlab_group_markdown_upload, gitlab_delete_group_markdown_upload_by_id, gitlab_delete_group_markdown_upload_by_secret, gitlab_group_get.",
			[]string{actionGroupGet, idGroupUpload, idGroupUploadDeleteByID, idGroupUploadDeleteBySecret},
			[]string{"list group markdown uploads", "show a group's uploaded attachments", "enumerate group description attachments", "browse group markdown files"}),
		groupUploadDeleteSpec(actionGroupUploadDeleteByID, toolutil.DestructiveAction(client, deleteByIDOutput), "gitlab_delete_group_markdown_upload_by_id",
			"Use to permanently remove a group Markdown upload identified by its numeric upload ID.",
			"Delete a group Markdown upload by its numeric upload ID. Returns: a success confirmation. See also: gitlab_list_group_markdown_uploads, gitlab_delete_group_markdown_upload_by_secret.",
			[]string{idGroupUploadList, idGroupUploadDeleteBySecret, actionGroupGet},
			[]string{"delete group markdown upload by id", "remove group attachment by upload id", "purge group markdown file by numeric id"}),
		groupUploadDeleteSpec(actionGroupUploadDeleteBySecret, toolutil.DestructiveAction(client, deleteBySecretAndFilenameOutput), "gitlab_delete_group_markdown_upload_by_secret",
			"Use to permanently remove a group Markdown upload identified by its secret and filename.",
			"Delete a group Markdown upload by its 32-character secret and filename. Returns: a success confirmation. See also: gitlab_list_group_markdown_uploads, gitlab_delete_group_markdown_upload_by_id.",
			[]string{idGroupUploadList, idGroupUploadDeleteByID, actionGroupGet},
			[]string{"delete group markdown upload by secret", "remove group attachment by secret and filename", "purge group markdown file by secret"}),
		groupUploadReadSpec(actionGroupUploadDownloadByID, toolutil.RouteAction(client, DownloadByID), "gitlab_group_markdown_upload_download_by_id",
			"Use to download a file from a group's Markdown attachments store by its numeric upload ID, as group.group_upload_list answers it. The content is returned base64-encoded, up to the size one response carries.",
			"Download a group Markdown upload by its numeric upload ID. Returns: the group, the upload ID, the size and the base64-encoded content. See also: gitlab_list_group_markdown_uploads, gitlab_group_markdown_upload_download_by_secret.",
			[]string{idGroupUploadList, idGroupUploadDownloadBySecret, idGroupUploadDeleteByID},
			[]string{"download group markdown upload", "get group attachment content by id", "fetch group upload file", "read group description attachment"}),
		groupUploadReadSpec(actionGroupUploadDownloadBySecret, toolutil.RouteAction(client, DownloadBySecret), "gitlab_group_markdown_upload_download_by_secret",
			"Use to download a file from a group's Markdown attachments store by its secret and file name, the two segments of its URL after /uploads/. The content is returned base64-encoded, up to the size one response carries.",
			"Download a group Markdown upload by its 32-character secret and file name. Returns: the group, the file name, the size and the base64-encoded content. See also: gitlab_list_group_markdown_uploads, gitlab_group_markdown_upload_download_by_id.",
			[]string{idGroupUploadList, idGroupUploadDownloadByID, idGroupUploadDeleteBySecret},
			[]string{"download group markdown upload by secret", "get group attachment from its url", "fetch group upload by secret and filename"}),
	}
}

func groupUploadCreateSpec(name string, route toolutil.ActionRoute, individualTool, usage, description string, related, aliases []string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, groupUploadOptions(individualTool, usage, description, related, aliases))
}

func groupUploadReadSpec(name string, route toolutil.ActionRoute, individualTool, usage, description string, related, aliases []string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, groupUploadOptions(individualTool, usage, description, related, aliases))
}

func groupUploadDeleteSpec(name string, route toolutil.ActionRoute, individualTool, usage, description string, related, aliases []string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, groupUploadOptions(individualTool, usage, description, related, aliases))
}

func groupUploadOptions(individualTool, usage, description string, related, aliases []string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases: append([]string{individualTool}, aliases...), Usage: usage, Tags: []string{"group", "upload"},
		RelatedActions: related,
		OpenWorld:      true,
		OwnerPackage:   "groupmarkdownuploads",
		IndividualTool: toolutil.IndividualToolSpec{
			Name:        individualTool,
			Title:       toolutil.TitleFromName(individualTool),
			Description: description,
		},
	}
}
