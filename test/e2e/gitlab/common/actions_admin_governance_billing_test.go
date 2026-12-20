// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// actions_admin_governance_billing_test.go names the admin actions of
// governance and offline transfer (issue 1952) and of licensing and
// namespace billing (issue 1950) that any instance serves, once each, for the
// reason actions_test.go gives: the static gate reads typed constants and a
// literal would be invisible to it.

package common

import "github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"

// The instance SSH certificate authorities, the token information API, a
// system hook's custom headers, the topic merge, the Service Ping increments
// and the offline transfer export list. The read and the creation of one
// offline export and the offline import are exempted (they need an object
// storage bucket) and named in cmd/audit_e2e_coverage/exemptions.go instead.
const (
	actionAdminSSHCertList          harness.ActionID = "admin.ssh_cert_list"
	actionAdminSSHCertCreate        harness.ActionID = "admin.ssh_cert_create"
	actionAdminSSHCertDelete        harness.ActionID = "admin.ssh_cert_delete"
	actionAdminTokenIdentify        harness.ActionID = "admin.token_identify"
	actionAdminTokenRevoke          harness.ActionID = "admin.token_revoke"
	actionAdminSystemHookSetHeader  harness.ActionID = "admin.system_hook_set_custom_header"
	actionAdminSystemHookDelHeader  harness.ActionID = "admin.system_hook_delete_custom_header"
	actionAdminTopicMerge           harness.ActionID = "admin.topic_merge"
	actionAdminUsageIncrement       harness.ActionID = "admin.usage_data_increment_counter"
	actionAdminUsageIncrementUnique harness.ActionID = "admin.usage_data_increment_unique_users"
	actionAdminOfflineExportList    harness.ActionID = "admin.offline_export_list"
	actionAdminOfflineExportCancel  harness.ActionID = "admin.offline_export_cancel"
	actionAdminOfflineImportList    harness.ActionID = "admin.offline_import_list"
)

// The record of a user's credit card validation, the one billing route the
// Community Edition mounts.
const actionAdminCreditCardValidation harness.ActionID = "admin.credit_card_validation_update"
