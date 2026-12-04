// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package groupapprovalrules implements MCP tools for a group's merge
// request approval rules: listing them, creating one and updating one. A
// group rule applies to every project of the group, where a project's rules
// (project.approval_rule_*) apply to that project alone.
//
// GitLab serves the routes behind the development flag approval_group_rules,
// off by default, and answers 404 while it is off. GitLab mounts no delete
// route for a group rule. client-go models none of the three routes, so each
// request is built through NewRequest with the caller's context.
//
// # GitLab API References
//
//   - https://docs.gitlab.com/api/merge_request_approvals/#group-approval-rules
package groupapprovalrules
