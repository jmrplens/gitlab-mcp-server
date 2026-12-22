// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupreleases

import (
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical output shapes mirrored from client-go sub-objects. Per the 1:1
// audit policy (full nested objects) these surface every field of the SDK
// struct and are replicated here rather than imported from sibling packages
// (notably internal/tools/releases) to preserve the zero-import-cycle
// constraint (C-IMPORTS).
//
// This file covers the release sub-objects surfaced on the canonical json keys
// (author, commit, assets, _links, milestones, evidences) returned by the group
// releases endpoint, which returns the same gl.Release type as project releases.

// AuthorOutput is the documented reference subset of the release author object
// per doc/api/group_releases.md (the documented JSON shows id, name, username,
// state, avatar_url, web_url; created_at is not part of the release author
// subset and is intentionally omitted).

func authorOutput(u gl.BasicUser) *toolutil.AuthorOutput {
	a := toolutil.NewAuthorOutputFromBasicUser(u)
	return &a
}

// CommitOutput is the commit a group release points at: the release entity is
// the project release's, so it is the shared commit shape, every key of
// Entities::Commit.
type CommitOutput = toolutil.CommitOutput

func commitOutput(c gl.Commit) *CommitOutput {
	return toolutil.NewCommitOutput(c)
}

// AssetSourceOutput mirrors gl.ReleaseAssetsSource (an auto-generated archive).

// AssetLinkOutput mirrors gl.ReleaseLink (a release asset link).

// AssetsOutput mirrors gl.ReleaseAssets (the assets object on a release).

// LinksOutput mirrors gl.ReleaseLinks (the release _links object).

// MilestoneIssueStatsOutput mirrors gl.ReleaseMilestoneIssueStats.

// MilestoneOutput mirrors gl.ReleaseMilestone (a milestone associated with a
// release).

// EvidenceOutput mirrors gl.ReleaseEvidence (a release evidence record).
