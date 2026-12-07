// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// actions_admin_infra_db_test.go names the admin actions of a project's
// infrastructure (issue 1954) and of database and background maintenance
// (issue 1948) that only a licensed instance serves, once each, for the
// reason actions_test.go gives.

package ee

import "github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"

// The URL configurations of an agent for Kubernetes, and the two agent
// actions their scenario registers and removes the agent with.
const (
	actionAdminClusterAgentRegister  harness.ActionID = "admin.cluster_agent_register"
	actionAdminClusterAgentDelete    harness.ActionID = "admin.cluster_agent_delete"
	actionAdminClusterAgentURLList   harness.ActionID = "admin.cluster_agent_url_config_list"
	actionAdminClusterAgentURLGet    harness.ActionID = "admin.cluster_agent_url_config_get"
	actionAdminClusterAgentURLCreate harness.ActionID = "admin.cluster_agent_url_config_create"
	actionAdminClusterAgentURLDelete harness.ActionID = "admin.cluster_agent_url_config_delete"
)

// The data management API (Premium): the records of a model and the two
// checksum recalculations, which a site that is not a Geo primary refuses.
const (
	actionAdminDataList        harness.ActionID = "admin.data_management_list"
	actionAdminDataGet         harness.ActionID = "admin.data_management_get"
	actionAdminDataChecksum    harness.ActionID = "admin.data_management_checksum"
	actionAdminDataChecksumAll harness.ActionID = "admin.data_management_checksum_all"
)
