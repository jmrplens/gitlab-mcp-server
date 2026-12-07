// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// actions_s3_test.go names the catalog actions the third layer of the
// R-ROUTE stack adds that only a licensed instance serves, once each, for
// the same reason actions_test.go does: the static gate reads typed
// constants and a literal would be invisible to it.

package ee

import "github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"

// The LDAP link delete by common name and the two listings of the LDAP
// directory's groups, a group's SAML identities and its approval rules. The
// credentials inventory actions and the group Secrets Manager token have no
// constant: a self-managed instance answers them only with the plain 404 of
// an unmounted route, so they are exempted in cmd/audit_e2e_coverage.
const (
	actionGroupLDAPLinkDeleteByCN       harness.ActionID = "group.ldap_link_delete_by_cn"
	actionGroupLDAPGroupList            harness.ActionID = "group.ldap_group_list"
	actionGroupLDAPGroupListForProvider harness.ActionID = "group.ldap_group_list_for_provider"
	actionGroupSAMLIdentityList         harness.ActionID = "group.saml_identity_list"
	actionGroupSAMLIdentityGet          harness.ActionID = "group.saml_identity_get"
	actionGroupSAMLIdentityUpdate       harness.ActionID = "group.saml_identity_update"
	actionGroupSAMLIdentityDelete       harness.ActionID = "group.saml_identity_delete"
	actionGroupApprovalRuleList         harness.ActionID = "group.approval_rule_list"
	actionGroupApprovalRuleCreate       harness.ActionID = "group.approval_rule_create"
	actionGroupApprovalRuleUpdate       harness.ActionID = "group.approval_rule_update"
)

// The comments on a group wiki page and the upload of an attachment to a
// group wiki.
const (
	actionGroupWikiNoteList         harness.ActionID = "group.wiki_note_list"
	actionGroupWikiNoteGet          harness.ActionID = "group.wiki_note_get"
	actionGroupWikiNoteCreate       harness.ActionID = "group.wiki_note_create"
	actionGroupWikiNoteUpdate       harness.ActionID = "group.wiki_note_update"
	actionGroupWikiNoteDelete       harness.ActionID = "group.wiki_note_delete"
	actionGroupWikiUploadAttachment harness.ActionID = "group.wiki_upload_attachment"
)
