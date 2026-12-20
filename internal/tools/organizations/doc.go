// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package organizations implements MCP tools for GitLab organizations, the
// level above top-level groups: creating and soft-deleting one, listing its
// users and adding, updating and removing one, and the two administrator
// operations GitLab 19.6 added, restoring a soft-deleted organization and
// transferring users into one. It reads the Artifact Central an organization
// is activated for as well, which GitLab 19.7 serves over GraphQL.
//
// The actions any caller can make join the gitlab_group catalog group
// (ActionSpecs) and the two administrator ones the gitlab_admin group
// (AdminActionSpecs). client-go models none of the REST routes, so every REST
// request is built through NewRequest, or UploadRequest for a create that
// carries an avatar, with the caller's context; the Artifact Central read is
// client-go's.
//
// A self-managed instance holds one organization, the default one (ID 1),
// to which every user belongs; GitLab creates organizations only on
// GitLab.com. Most writes are therefore refused there, each with a reason of
// its own, which the hints carry.
//
// # GitLab API References
//
//   - https://docs.gitlab.com/api/organizations/
//   - https://docs.gitlab.com/api/graphql/reference/objects/#artifactcentral
package organizations
