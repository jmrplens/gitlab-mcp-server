// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package debiandistributions implements MCP tools for the Debian
// distributions of a project and of a group: the API that configures the
// repository apt reads, listing, reading, creating, updating and deleting a
// distribution and reading the public key GitLab signs its Release file with.
//
// GitLab serves both halves behind feature flags that are off by default
// (debian_packages for a project, debian_group_packages for a group), and
// answers 404 while the flag is off, as it does for a distribution that does
// not exist. client-go models none of the twelve routes, so every request is
// built through NewRequest with the caller's context.
//
// # GitLab API References
//
//   - https://docs.gitlab.com/api/packages/debian_project_distributions/
//   - https://docs.gitlab.com/api/packages/debian_group_distributions/
package debiandistributions
