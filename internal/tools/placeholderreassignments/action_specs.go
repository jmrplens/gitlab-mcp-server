// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package placeholderreassignments

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ownerPackage is this package, the owner every spec names.
const ownerPackage = "placeholderreassignments"

// The action names, individual tools and canonical IDs of the two actions.
const (
	nameDownload = "placeholder_reassignment_download"
	nameUpload   = "placeholder_reassignment_upload"

	toolDownload = "gitlab_group_placeholder_reassignment_download"
	toolUpload   = "gitlab_group_placeholder_reassignment_upload"

	actionDownload = "group." + nameDownload
	actionUpload   = "group." + nameUpload
)

// ActionSpecs returns the canonical specs of a group's placeholder
// reassignment actions, which join the gitlab_group catalog group. Both are
// Free, and the upload is classified destructive (see uploadSpec).
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		toolutil.NewReadActionSpec(nameDownload, toolutil.RouteAction(client, Download), toolutil.ActionSpecOptions{
			Aliases: []string{toolDownload, "download placeholder reassignments csv", "list placeholder users to reassign", "import placeholder users file", "pending contribution reassignments"},
			Tags:    []string{"group", "import", "placeholder"},
			Usage: "Download the CSV file listing the placeholder users a direct transfer import left in a top-level group, with the columns to fill in with the user each placeholder's contributions go to. " +
				"Fill in the file and send it back with group.placeholder_reassignment_upload. Requires the Owner role.",
			RelatedActions: []string{actionUpload, "group.get"},
			OpenWorld:      true,
			OwnerPackage:   ownerPackage,
			IndividualTool: toolutil.IndividualToolSpec{
				Name: toolDownload, Title: toolutil.TitleFromName(toolDownload),
				Description: "Download a top-level GitLab group's pending placeholder reassignments as CSV. Returns: the group, the size and the CSV text. See also: gitlab_group_placeholder_reassignment_upload.",
			},
		}),
		uploadSpec(client),
	}
}

// uploadSpec is the upload of the filled-in CSV file, classified destructive
// so every call is confirmed first. It creates rather than deletes, but GitLab
// asks a target user to accept only by default: an instance whose
// administrators may bypass that confirmation, and an enterprise user on
// GitLab.com, are reassigned at once. A reassignment cannot be undone, and the
// memberships it moves give the target users access to the group, the kind of
// effect mirror_add and saml_identity_update are confirmed for.
func uploadSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{toolUpload, "upload placeholder reassignments csv", "reassign placeholder users", "map imported contributions to users", "submit placeholder reassignment file"},
		Tags:    []string{"group", "import", "placeholder"},
		Usage: "Upload the filled-in CSV file of group.placeholder_reassignment_download to reassign a top-level group's placeholder users to real users, from a local file or base64 content. " +
			"GitLab processes it asynchronously. It usually asks each target user to accept first, but an administrator can turn that confirmation off and GitLab.com skips it for enterprise users, so the reassignment may happen at once. " +
			"A reassignment cannot be undone, and the memberships it moves give the target users access to the group. Requires the Owner role.",
		RelatedActions: []string{actionDownload, "group.get"},
		OpenWorld:      true,
		OwnerPackage:   ownerPackage,
		IndividualTool: toolutil.IndividualToolSpec{
			Name: toolUpload, Title: toolutil.TitleFromName(toolUpload),
			Description: "Upload a filled-in CSV file to reassign a top-level GitLab group's placeholder users, permanently. Returns: GitLab's acknowledgement message. See also: gitlab_group_placeholder_reassignment_download.",
		},
	}
	options.Destructive = true
	return toolutil.NewCreateActionSpec(nameUpload, toolutil.RouteAction(client, Upload), options)
}
