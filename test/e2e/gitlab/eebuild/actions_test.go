// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// actions_test.go names the catalog actions this package drives, as typed
// constants. A constant is what the static coverage gate can read, so an
// action called by a string literal would be an action the gate says nobody
// tests.

package eebuild

import "github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"

// The Free actions only an Enterprise Edition build has.
const (
	actionAccessTokenExchange                harness.ActionID = "access.token_exchange"
	actionGroupBillableMembersList           harness.ActionID = "group.group_billable_members_list"
	actionGroupBillableMemberMembershipsList harness.ActionID = "group.group_billable_member_memberships_list"
	actionGroupBillableMemberIndirect        harness.ActionID = "group.group_billable_member_indirect_list"
	actionGroupBillableMemberRemove          harness.ActionID = "group.group_billable_member_remove"
	actionGroupPendingMemberList             harness.ActionID = "group.group_pending_member_list"
	actionGroupMemberApprove                 harness.ActionID = "group.group_member_approve"
	actionGroupMemberApproveAll              harness.ActionID = "group.group_member_approve_all"
	actionGroupMemberStateUpdate             harness.ActionID = "group.group_member_state_update"
	actionMRCreateCIConfig                   harness.ActionID = "merge_request.create_ci_config"
	actionReleaseEvidenceCreate              harness.ActionID = "release.evidence_create"
	actionStorageMoveRetrieveAllGroup        harness.ActionID = "storage_move.retrieve_all_group"
	actionStorageMoveRetrieveGroup           harness.ActionID = "storage_move.retrieve_group"
	actionStorageMoveGetGroup                harness.ActionID = "storage_move.get_group"
	actionStorageMoveGetGroupForGroup        harness.ActionID = "storage_move.get_group_for_group"
	actionStorageMoveScheduleGroup           harness.ActionID = "storage_move.schedule_group"
	actionStorageMoveScheduleAllGroup        harness.ActionID = "storage_move.schedule_all_group"
)
