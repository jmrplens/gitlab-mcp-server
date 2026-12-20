// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// actions_s3_test.go names the catalog actions the third layer of the
// R-ROUTE stack adds that any instance serves, once each, for the same
// reason actions_test.go does: the static gate reads typed constants and a
// literal would be invisible to it.

package common

import "github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"

// The organization actions: the seven on the group domain and the two an
// administrator calls on the admin one.
const (
	actionOrganizationCreate        harness.ActionID = "group.organization_create"
	actionOrganizationDelete        harness.ActionID = "group.organization_delete"
	actionOrganizationUserList      harness.ActionID = "group.organization_user_list"
	actionOrganizationUserGet       harness.ActionID = "group.organization_user_get"
	actionOrganizationUserAdd       harness.ActionID = "group.organization_user_add"
	actionOrganizationUserUpdate    harness.ActionID = "group.organization_user_update"
	actionOrganizationUserRemove    harness.ActionID = "group.organization_user_remove"
	actionOrganizationRestore       harness.ActionID = "admin.organization_restore"
	actionOrganizationTransferUsers harness.ActionID = "admin.organization_transfer_users"
)

// The downloads of a group's Markdown upload and of a finished relations
// export, and the two label routes that name the label in the body.
const (
	actionGroupUploadDownloadByID     harness.ActionID = "group.group_upload_download_by_id"
	actionGroupUploadDownloadBySecret harness.ActionID = "group.group_upload_download_by_secret"
	actionGroupRelationsDownload      harness.ActionID = "group.group_relations_download"
	actionGroupLabelUpdateByBody      harness.ActionID = "group.group_label_update_by_body"
	actionGroupLabelDeleteByName      harness.ActionID = "group.group_label_delete_by_name"
)

// The download and the upload of a top-level group's placeholder
// reassignments.
const (
	actionGroupPlaceholderReassignmentDownload harness.ActionID = "group.placeholder_reassignment_download"
	actionGroupPlaceholderReassignmentUpload   harness.ActionID = "group.placeholder_reassignment_upload"
)

// The OAuth applications a group owns, from create to delete.
const (
	actionGroupApplicationList   harness.ActionID = "group.application_list"
	actionGroupApplicationGet    harness.ActionID = "group.application_get"
	actionGroupApplicationCreate harness.ActionID = "group.application_create"
	actionGroupApplicationUpdate harness.ActionID = "group.application_update"
	actionGroupApplicationDelete harness.ActionID = "group.application_delete"
)
