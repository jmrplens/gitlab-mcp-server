// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package securityfindings implements MCP tools for the security findings of a
// GitLab pipeline: reading them, and acting on one before or after it becomes
// a vulnerability.
//
// A finding is named by the UUID its report gave it, which is what every
// action but the list takes. Confirming, dismissing or resolving a finding that
// has no vulnerability creates the vulnerability, and so does changing its
// severity or opening an issue, a Jira issue or a merge request from it, so
// these actions are how a finding of a branch not merged yet is triaged, where
// package vulnerabilities reaches only what the default branch already holds.
//
// Everything here goes over GraphQL. The REST route it replaces is documented
// at:
//
//   - https://docs.gitlab.com/api/vulnerability_findings/
//
// and the mutations at:
//
//   - https://docs.gitlab.com/api/graphql/reference/#mutationsecurityfindingconfirm
package securityfindings
