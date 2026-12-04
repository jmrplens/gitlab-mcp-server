// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package groupapplications implements MCP tools for the OAuth applications
// a group owns: listing them, creating one, reading one, renaming or
// rescoping one, and deleting one, which a group owner manages from GitLab
// 19.6. The instance-wide applications an administrator manages are the
// admin.application_* actions of the applications package.
//
// client-go models every route through its GroupApplicationsService, and
// each call carries the caller's context. The application's secret is
// answered by the create alone, the one time GitLab shows it: the create's
// card shows it as a secret to store, and no other output carries it.
//
// # GitLab API References
//
//   - https://docs.gitlab.com/api/group_applications/
package groupapplications
