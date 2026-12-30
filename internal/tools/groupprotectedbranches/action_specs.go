// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupprotectedbranches

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical action IDs for group protected branch cross-links. They are
// projected under the gitlab_group meta-tool, so RelatedActions reference the
// group.-qualified form consistent with the rest of the group surface.
const (
	actionList      = "group.protected_branch_list"
	actionGet       = "group.protected_branch_get"
	actionProtect   = "group.protected_branch_protect"
	actionUpdate    = "group.protected_branch_update"
	actionUnprotect = "group.protected_branch_unprotect"
	actionGroupGet  = "group.get"
)

// ActionSpecs returns canonical specs for group protected branch actions.
//
// Each action carries action-specific Usage, distinctive natural-language
// aliases (group-scoped branch-protection phrasing, kept distinct from the
// per-project branches domain and from group protected environments), and
// non-empty canonical RelatedActions cross-links so discovery surfaces and the
// individual-tool descriptions stay non-generic (R-META, 1:1 audit).
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		groupProtectedBranchReadSpec("protected_branch_list", toolutil.RouteAction(client, List), "gitlab_group_protected_branch_list",
			"List group-level protected branches with search and offset pagination. Returns: protected branches with push, merge, and unprotect access levels (access_level, access_level_description, user_id, group_id, member_role_id, member_role_name), force-push and code-owner-approval flags, plus pagination metadata. See also: gitlab_group_protected_branch_get, gitlab_group_protected_branch_protect, gitlab_group_get.",
			"List the protected-branch rules defined on a group so subgroup projects inherit them. Use params.group_id. Supports search plus offset pagination. Prefer this over inspecting a single rule when enumerating or auditing a group's inherited branch protections.",
			[]string{"list group protected branches", "show group branch protection rules", "audit inherited branch protections"},
			[]string{actionGet, actionProtect, actionGroupGet}),
		groupProtectedBranchReadSpec("protected_branch_get", toolutil.RouteAction(client, Get), "gitlab_group_protected_branch_get",
			"Get a single group-level protected branch by name or wildcard. Returns: the protected branch with push, merge, and unprotect access levels (access_level, access_level_description, user_id, group_id, member_role_id, member_role_name) and force-push and code-owner-approval flags. See also: gitlab_group_protected_branch_list, gitlab_group_protected_branch_update, gitlab_group_protected_branch_unprotect.",
			"Fetch one group-level protected-branch rule by exact name or wildcard via params.group_id plus params.branch. Use after a list call or when the rule name is already known. Prefer this over list when inspecting a single inherited rule's access levels.",
			[]string{"get group protected branch", "show group branch protection details", "inspect inherited branch rule"},
			[]string{actionList, actionUpdate, actionUnprotect}),
		groupProtectedBranchProtectSpec("protected_branch_protect", toolutil.RouteAction(client, Protect).WithInsteadOfPruned(roleInstead), "gitlab_group_protected_branch_protect",
			"Protect a group-level branch or wildcard, optionally with allowed-to-push, merge, and unprotect entries that each name a role. Returns: the protected branch with its push, merge, and unprotect access levels and force-push and code-owner-approval flags, marked as an error that names the part when GitLab left one out. Idempotent: a name already protected is not changed, and the answer says what of the call its rule does not hold. See also: gitlab_group_protected_branch_get, gitlab_group_protected_branch_update, gitlab_group_protected_branch_unprotect.",
			"Create a group-level protected-branch rule that cascades to subgroup projects. Use params.group_id plus params.name for the branch or wildcard (e.g. 'release/*'). Optionally pass allowed-to-push, merge, and unprotect entries, each with an access_level or a custom role (member_role_id, Ultimate only). A group's rule takes no user, group or deploy key. Numeric access levels: 0 no access, 30 developer, 40 maintainer. A rule that is already there is not changed: the answer shows it, and says what of the call it does not hold.",
			[]string{"protect group branch", "create group branch protection rule", "restrict pushes across subgroup projects"},
			[]string{actionGet, actionUpdate, actionUnprotect}),
		groupProtectedBranchUpdateSpec("protected_branch_update", toolutil.RouteAction(client, Update).WithInsteadOfPruned(roleInstead), "gitlab_group_protected_branch_update",
			"Update a group-level protected branch, adding or removing (_destroy) allowed-to-push, merge, and unprotect entries. Returns: the updated protected branch with its push, merge, and unprotect access levels and force-push and code-owner-approval flags, marked as an error that names the part when GitLab left one out. See also: gitlab_group_protected_branch_get, gitlab_group_protected_branch_list, gitlab_group_protected_branch_unprotect.",
			"Modify an existing group-level protected-branch rule via params.group_id plus params.branch. An update adds the allowed-to-push, merge, and unprotect entries it is given and never narrows the rule by itself: to replace a role, add the new entry and remove the old one in the same call, with its id and _destroy=true. It never renames the rule: another name takes a new rule. Unset fields keep their current values.",
			[]string{"update group protected branch", "edit group branch protection rule", "change inherited push or merge access"},
			[]string{actionGet, actionList, actionUnprotect}),
		groupProtectedBranchDeleteSpec("protected_branch_unprotect", toolutil.DestructiveVoidAction(client, Unprotect), "gitlab_group_protected_branch_unprotect",
			"Unprotect a group-level branch, cascading the removal to all subgroup projects. Returns: a success confirmation naming the unprotected branch. See also: gitlab_group_protected_branch_get, gitlab_group_protected_branch_list, gitlab_group_protected_branch_protect.",
			"Remove a group-level protected-branch rule via params.group_id plus params.branch. The removal cascades to every subgroup project and is irreversible. Requires Owner plus Premium/Ultimate. Verify the rule name with the list action first.",
			[]string{"unprotect group branch", "delete group branch protection rule", "remove inherited branch protection"},
			[]string{actionGet, actionList, actionProtect}),
	}
}

func groupProtectedBranchReadSpec(name string, route toolutil.ActionRoute, individualTool, description, usage string, aliases, related []string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, groupProtectedBranchOptions(individualTool, description, usage, aliases, related))
}

// groupProtectedBranchProtectSpec is the spec of the protect, an idempotent
// write: a name the group has a rule for is answered with that rule, unchanged.
func groupProtectedBranchProtectSpec(name string, route toolutil.ActionRoute, individualTool, description, usage string, aliases, related []string) toolutil.ActionSpec {
	options := groupProtectedBranchOptions(individualTool, description, usage, aliases, related)
	options.InputSchemaOverrides = append(toolutil.BranchPermissionLevelOverrides(),
		toolutil.ProtectedRefAccessLevels.DescribedSchemaOverride("push_access_level", "Role allowed to push"),
		toolutil.ProtectedRefAccessLevels.DescribedSchemaOverride("merge_access_level", "Role allowed to merge"),
		toolutil.UnprotectAccessLevels.DescribedSchemaOverride("unprotect_access_level", "Role allowed to unprotect, which GitLab stores and which restricts nobody on a group's rule"),
	)
	return toolutil.NewUpdateActionSpec(name, route, options)
}

func groupProtectedBranchUpdateSpec(name string, route toolutil.ActionRoute, individualTool, description, usage string, aliases, related []string) toolutil.ActionSpec {
	options := groupProtectedBranchOptions(individualTool, description, usage, aliases, related)
	// The field's own description says what the update does with the role and
	// lists the set, so the override publishes the levels alone.
	options.InputSchemaOverrides = append(toolutil.BranchPermissionLevelOverrides(),
		toolutil.UnprotectAccessLevels.SchemaOverride("unprotect_access_level"),
	)
	return toolutil.NewUpdateActionSpec(name, route, options)
}

func groupProtectedBranchDeleteSpec(name string, route toolutil.ActionRoute, individualTool, description, usage string, aliases, related []string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, groupProtectedBranchOptions(individualTool, description, usage, aliases, related))
}

func groupProtectedBranchOptions(individualTool, description, usage string, aliases, related []string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases:        append([]string{individualTool}, aliases...),
		Tags:           []string{"group", "protected-branch"},
		Usage:          usage,
		RelatedActions: related,
		Edition:        "premium",
		OpenWorld:      true,
		OwnerPackage:   "groupprotectedbranches",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool), Description: description},
	}
}
