// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package branches

import (
	"cmp"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical output/input shapes mirrored from client-go sub-objects. Per the
// 1:1 audit policy (full nested objects) these surface every field of the SDK
// struct and are replicated here as local types rather than imported from
// sibling packages to preserve the zero-import-cycle constraint (C-IMPORTS).
//
// This file covers:
//   - CommitOutput (gl.Commit), surfaced on Output.commit;
//   - BranchAccessDescriptionOutput (gl.BranchAccessDescription), surfaced on
//     ProtectedOutput.{push,merge,unprotect}_access_levels;
//   - BranchPermissionInput (gl.BranchPermissionOptions), the nested
//     allowed_to_push permission input of an update, and
//     BranchRolePermissionInput, the allowed_to_{merge,unprotect} one, which
//     takes no deploy key;
//   - NewBranchPermissionInput and NewBranchRolePermissionInput, the same two
//     for a new rule, which has no entry to name.

// CommitOutput is the commit embedded on a branch payload as commit, which
// lib/api/entities/branch.rb renders with ::API::Entities::Commit. That entity
// carries no status, project_id, last_pipeline or stats (those are
// Entities::CommitDetail's, which no branch route presents), so gl.Commit's
// fields for them are left out rather than published empty.
// extended_trailers maps each trailer to the list of its values, which is how
// Gitlab::Git::Commit#parse_commit_trailers builds it and how
// lib/api/entities/commit.rb documents it.
type CommitOutput struct {
	ID               string              `json:"id"`
	ShortID          string              `json:"short_id"`
	Title            string              `json:"title"`
	Message          string              `json:"message,omitempty"`
	AuthorName       string              `json:"author_name"`
	AuthorEmail      string              `json:"author_email"`
	AuthoredDate     string              `json:"authored_date,omitempty"`
	CommitterName    string              `json:"committer_name"`
	CommitterEmail   string              `json:"committer_email"`
	CommittedDate    string              `json:"committed_date,omitempty"`
	CreatedAt        string              `json:"created_at,omitempty"`
	WebURL           string              `json:"web_url"`
	ParentIDs        []string            `json:"parent_ids,omitempty"`
	Trailers         map[string]string   `json:"trailers,omitempty"`
	ExtendedTrailers map[string][]string `json:"extended_trailers,omitempty"`
}

// commitToOutput maps gl.Commit to *CommitOutput, or nil when the branch has no
// embedded commit.
//
// The three timestamps go out in RFC 3339, the form every other date this
// server publishes takes and the one toolutil.FormatTime reads back. They used
// to be written with time.Time.String(), which is not RFC 3339, so nothing
// could parse them: the card's Committed line fell through to the display
// helper's escape branch and printed "2024-01-02 10:00:00 +0000 UTC" where
// every other card shows a date a reader can read.
func commitToOutput(c *gl.Commit) *CommitOutput {
	if c == nil {
		return nil
	}
	return &CommitOutput{
		ID:               c.ID,
		ShortID:          c.ShortID,
		Title:            c.Title,
		Message:          c.Message,
		AuthorName:       c.AuthorName,
		AuthorEmail:      c.AuthorEmail,
		AuthoredDate:     toolutil.RFC3339Ptr(c.AuthoredDate),
		CommitterName:    c.CommitterName,
		CommitterEmail:   c.CommitterEmail,
		CommittedDate:    toolutil.RFC3339Ptr(c.CommittedDate),
		CreatedAt:        toolutil.RFC3339Ptr(c.CreatedAt),
		WebURL:           c.WebURL,
		ParentIDs:        c.ParentIDs,
		Trailers:         c.Trailers,
		ExtendedTrailers: c.ExtendedTrailers,
	}
}

// BranchAccessDescriptionOutput mirrors gl.BranchAccessDescription, an entry in
// a protected branch's push/merge/unprotect access-level arrays. GitLab sends
// member_role_id and member_role_name on an entry that grants a custom role,
// which needs an Ultimate license (ee/lib/ee/api/entities/protected_ref_access.rb).
// client-go does not model the name, so it is read off the captured response
// (toolutil.ProtectedRefAccessExtra).
type BranchAccessDescriptionOutput struct {
	ID                     int64  `json:"id"`
	AccessLevel            int    `json:"access_level"`
	AccessLevelDescription string `json:"access_level_description"`
	DeployKeyID            int64  `json:"deploy_key_id,omitempty"`
	UserID                 int64  `json:"user_id,omitempty" build:"ee"`
	GroupID                int64  `json:"group_id,omitempty" build:"ee"`
	MemberRoleID           int64  `json:"member_role_id,omitempty" tier:"ultimate"`
	MemberRoleName         string `json:"member_role_name,omitempty" tier:"ultimate"`
}

// branchAccessDescriptionsToOutput maps a slice of gl.BranchAccessDescription to
// the output shape, with the custom role name of each entry taken from the
// captured extra at the same index. It never returns nil: a list with no entry
// is an answer, that nobody may push or merge, and is published as one.
func branchAccessDescriptionsToOutput(in []*gl.BranchAccessDescription, extras []toolutil.ProtectedRefAccessExtra) []BranchAccessDescriptionOutput {
	out := make([]BranchAccessDescriptionOutput, 0, len(in))
	for i, d := range in {
		if d == nil {
			continue
		}
		out = append(out, BranchAccessDescriptionOutput{
			ID:                     d.ID,
			AccessLevel:            int(d.AccessLevel),
			AccessLevelDescription: d.AccessLevelDescription,
			DeployKeyID:            d.DeployKeyID,
			UserID:                 d.UserID,
			GroupID:                d.GroupID,
			MemberRoleID:           d.MemberRoleID,
			MemberRoleName:         toolutil.MemberRoleNameAt(extras, i),
		})
	}
	return out
}

// BranchPermissionInput mirrors gl.BranchPermissionOptions, a single fine-grained
// allowed_to_push permission entry. Each entry grants access either by a coarse
// access level or by a specific user, group, custom member role, or deploy key.
//
// Community Edition declares deploy_key_id from 18.11, id and _destroy from
// 19.7, and drops the rest (lib/api/helpers/protected_branches_helpers.rb). An
// Enterprise Edition instance takes a role without a license, and refuses a
// user or a group without Premium and a custom role without Ultimate
// (doc/api/protected_branches.md).
type BranchPermissionInput struct {
	ID           *int64 `json:"id,omitempty"             jsonschema:"ID of an existing access entry, which the rule lists, to change or to remove"`
	UserID       *int64 `json:"user_id,omitempty"        jsonschema:"Grant access to a specific user by ID" tier:"premium"`
	GroupID      *int64 `json:"group_id,omitempty"       jsonschema:"Grant access to a specific group by ID" tier:"premium"`
	MemberRoleID *int64 `json:"member_role_id,omitempty" jsonschema:"Grant access to a custom member role by ID (Ultimate only)" tier:"ultimate"`
	DeployKeyID  *int64 `json:"deploy_key_id,omitempty"  jsonschema:"Grant access via a specific deploy key by ID. The person who created the key may then push as well"`
	AccessLevel  *int   `json:"access_level,omitempty"   jsonschema:"Role granted the access" build:"ee"`
	Destroy      *bool  `json:"_destroy,omitempty"       jsonschema:"When true, remove the existing access entry that id names"`
}

// BranchRolePermissionInput is a single allowed_to_merge or
// allowed_to_unprotect permission entry: what [BranchPermissionInput] is
// without the deploy key, which pushes and does neither of the two, and which
// GitLab does not declare there and drops.
type BranchRolePermissionInput struct {
	ID           *int64 `json:"id,omitempty"             jsonschema:"ID of an existing access entry, which the rule lists, to change or to remove"`
	UserID       *int64 `json:"user_id,omitempty"        jsonschema:"Grant access to a specific user by ID" tier:"premium"`
	GroupID      *int64 `json:"group_id,omitempty"       jsonschema:"Grant access to a specific group by ID" tier:"premium"`
	MemberRoleID *int64 `json:"member_role_id,omitempty" jsonschema:"Grant access to a custom member role by ID (Ultimate only)" tier:"ultimate"`
	AccessLevel  *int   `json:"access_level,omitempty"   jsonschema:"Role granted the access"`
	Destroy      *bool  `json:"_destroy,omitempty"       jsonschema:"When true, remove the existing access entry that id names"`
}

// NewBranchPermissionInput is an allowed_to_push entry of a rule that does not
// exist yet: what [BranchPermissionInput] is without the id and _destroy, which
// name an entry a rule already has. The route declares both for a new rule too,
// answers a bare 404 to the id, and drops the entry _destroy marks.
type NewBranchPermissionInput struct {
	UserID       *int64 `json:"user_id,omitempty"        jsonschema:"Grant access to a specific user by ID" tier:"premium"`
	GroupID      *int64 `json:"group_id,omitempty"       jsonschema:"Grant access to a specific group by ID" tier:"premium"`
	MemberRoleID *int64 `json:"member_role_id,omitempty" jsonschema:"Grant access to a custom member role by ID (Ultimate only)" tier:"ultimate"`
	DeployKeyID  *int64 `json:"deploy_key_id,omitempty"  jsonschema:"Grant access via a specific deploy key by ID. The person who created the key may then push as well"`
	AccessLevel  *int   `json:"access_level,omitempty"   jsonschema:"Role granted the access" build:"ee"`
}

// NewBranchRolePermissionInput is an allowed_to_merge or allowed_to_unprotect
// entry of a rule that does not exist yet, as [NewBranchPermissionInput] is an
// allowed_to_push one.
type NewBranchRolePermissionInput struct {
	UserID       *int64 `json:"user_id,omitempty"        jsonschema:"Grant access to a specific user by ID" tier:"premium"`
	GroupID      *int64 `json:"group_id,omitempty"       jsonschema:"Grant access to a specific group by ID" tier:"premium"`
	MemberRoleID *int64 `json:"member_role_id,omitempty" jsonschema:"Grant access to a custom member role by ID (Ultimate only)" tier:"ultimate"`
	AccessLevel  *int   `json:"access_level,omitempty"   jsonschema:"Role granted the access"`
}

// roleEntryHint says what a deploy key given to a merge or an unprotect list
// is for, since neither type of their entries has a field for one.
func roleEntryHint(field string) string {
	if field != "deploy_key_id" {
		return ""
	}
	return "GitLab takes a deploy key for pushing alone: give it in " + paramAllowedToPush + ", and name who may merge or unprotect by another member of the entry"
}

// UnknownFieldHint implements [toolutil.UnknownFieldHinter].
func (ProtectInput) UnknownFieldHint(field string) string {
	return cmp.Or(toolutil.NewProtectedRefEntryHint(field, actionBranchUpdateProtected), roleEntryHint(field))
}

// UnknownFieldHint implements [toolutil.UnknownFieldHinter].
func (ProtectedUpdateInput) UnknownFieldHint(field string) string { return roleEntryHint(field) }

// newPushEntries returns the push entries of a new rule as the ones an update
// takes, none of them naming one that is there, so both are sent and compared
// by the same code.
func newPushEntries(in []NewBranchPermissionInput) []BranchPermissionInput {
	out := make([]BranchPermissionInput, 0, len(in))
	for _, p := range in {
		out = append(out, BranchPermissionInput{
			UserID: p.UserID, GroupID: p.GroupID, MemberRoleID: p.MemberRoleID, DeployKeyID: p.DeployKeyID, AccessLevel: p.AccessLevel,
		})
	}
	return out
}

// newRoleEntries does the same with the merge or unprotect entries of a new
// rule, which have no deploy key.
func newRoleEntries(in []NewBranchRolePermissionInput) []BranchPermissionInput {
	out := make([]BranchPermissionInput, 0, len(in))
	for _, p := range in {
		out = append(out, BranchPermissionInput{
			UserID: p.UserID, GroupID: p.GroupID, MemberRoleID: p.MemberRoleID, AccessLevel: p.AccessLevel,
		})
	}
	return out
}

// withDeployKey returns the entries of a merge or unprotect list as the ones of
// a push list, none of them with a deploy key, so both are sent and compared by
// the same code.
func withDeployKey(in []BranchRolePermissionInput) []BranchPermissionInput {
	out := make([]BranchPermissionInput, 0, len(in))
	for _, p := range in {
		out = append(out, BranchPermissionInput{
			ID: p.ID, UserID: p.UserID, GroupID: p.GroupID, MemberRoleID: p.MemberRoleID, AccessLevel: p.AccessLevel, Destroy: p.Destroy,
		})
	}
	return out
}

// branchPermissionOptions maps a slice of BranchPermissionInput to the SDK
// *[]*gl.BranchPermissionOptions form, returning nil when no entries are given.
func branchPermissionOptions(in []BranchPermissionInput) *[]*gl.BranchPermissionOptions {
	if len(in) == 0 {
		return nil
	}
	out := make([]*gl.BranchPermissionOptions, 0, len(in))
	for _, p := range in {
		opt := &gl.BranchPermissionOptions{
			ID:           p.ID,
			UserID:       p.UserID,
			GroupID:      p.GroupID,
			MemberRoleID: p.MemberRoleID,
			DeployKeyID:  p.DeployKeyID,
			Destroy:      p.Destroy,
		}
		if p.AccessLevel != nil {
			opt.AccessLevel = new(gl.AccessLevelValue(*p.AccessLevel))
		}
		out = append(out, opt)
	}
	return &out
}
