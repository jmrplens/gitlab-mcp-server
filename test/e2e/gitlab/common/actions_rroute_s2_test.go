// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// actions_rroute_s2_test.go names the catalog actions the second layer of
// R-ROUTE's final stack added that any instance serves, the group hierarchy
// routes of issue 1605, as typed constants the static gate reads.

package common

import "github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"

// A group's direct members and subgroups, its move to an organization, the
// certificate-based clusters in its hierarchy and its avatar's download.
const (
	actionGroupMemberDirectList       harness.ActionID = "group.member_direct_list"
	actionGroupSubgroupDirectList     harness.ActionID = "group.subgroup_direct_list"
	actionGroupTransferToOrganization harness.ActionID = "group.transfer_to_organization"
	actionGroupCertClusterDiscover    harness.ActionID = "group.cert_cluster_discover"
	actionGroupAvatarDownload         harness.ActionID = "group.avatar_download"
)
