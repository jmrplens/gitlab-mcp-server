// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package compliance implements MCP tools for GitLab compliance frameworks
// through the GraphQL API: the frameworks of a top-level group, the projects
// that carry them, the requirements and controls they are made of, and what
// GitLab reports about them.
//
// GitLab has no REST route for any of it and client-go has no method, so every
// action sends a document of this package. The frameworks and what they apply
// to need a Premium license; requirements, controls, templates and the reports
// need Ultimate.
//
// GitLab documentation:
//
//   - https://docs.gitlab.com/api/graphql/compliance_frameworks/
//   - https://docs.gitlab.com/user/compliance/compliance_frameworks/
package compliance
