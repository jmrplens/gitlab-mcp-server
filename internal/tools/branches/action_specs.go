// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package branches

import (
	"fmt"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	actionBranchList            = "branch.list"
	actionBranchUnprotect       = "branch.unprotect"
	actionBranchProtect         = "branch.protect"
	actionBranchGetProtected    = "branch.get_protected"
	actionBranchUpdateProtected = "branch.update_protected"
	actionBranchListProtected   = "branch.list_protected"
	actionBranchLegacyProtect   = "branch.legacy_protect"
	actionBranchLegacyUnprotect = "branch.legacy_unprotect"
	paramBranchName             = "branch_name"
)

// ActionSpecs returns canonical specs for branch and protected branch actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		// gitlab_branch_create — create a new branch from a ref.
		branchSpec("create", toolutil.RouteAction(client, Create), "gitlab_branch_create", false, false),
		// gitlab_branch_get — fetch a single branch by name (returns a structured not-found result on 404).
		branchSpec("get", branchGetRoute(client), "gitlab_branch_get", true, true).
			WithEmbeddedResource("gitlab://project/{project_id}/branch/{branch_name}"),
		// gitlab_branch_list — list branches for a project with optional search and pagination.
		branchSpec("list", toolutil.RouteAction(client, List), "gitlab_branch_list", true, true),
		// gitlab_branch_delete — delete a single branch by name (destructive).
		branchSpec("delete", toolutil.DestructiveVoidAction(client, Delete), "gitlab_branch_delete", false, true),
		// gitlab_branch_delete_merged — delete all merged branches in a project (destructive).
		branchSpec("delete_merged", toolutil.DestructiveVoidAction(client, DeleteMerged), "gitlab_branch_delete_merged", false, true),
		// gitlab_branch_protect — protect a branch with push/merge access levels.
		branchSpec("protect", toolutil.RouteAction(client, Protect).WithInsteadOfPruned(protectInstead), "gitlab_branch_protect", false, true),
		// gitlab_branch_unprotect — remove protection from a branch (destructive, idempotent).
		branchSpec("unprotect", toolutil.DestructiveAction(client, Unprotect), "gitlab_branch_unprotect", false, true),
		// gitlab_protected_branches_list — list protected branches for a project.
		branchSpec("list_protected", toolutil.RouteAction(client, ProtectedList), "gitlab_protected_branches_list", true, true),
		// gitlab_protected_branch_get — fetch a single protected branch.
		branchSpec("get_protected", toolutil.RouteAction(client, ProtectedGet), "gitlab_protected_branch_get", true, true),
		// gitlab_protected_branch_update — update an existing protected branch.
		branchSpec("update_protected", toolutil.RouteAction(client, ProtectedUpdate).WithInsteadOfPruned(updateInstead), "gitlab_protected_branch_update", false, true),
		// gitlab_branch_exists: check whether a branch exists without reading it (HEAD).
		branchSpec("exists", toolutil.RouteAction(client, Exists), "gitlab_branch_exists", true, true),
		// gitlab_branch_legacy_protect: protect an existing branch through the branches API.
		branchSpec("legacy_protect", toolutil.RouteAction(client, LegacyProtect), "gitlab_branch_legacy_protect", false, true),
		// gitlab_branch_legacy_unprotect: unprotect an existing branch through the branches API (destructive, idempotent).
		branchSpec("legacy_unprotect", toolutil.DestructiveAction(client, LegacyUnprotect), "gitlab_branch_legacy_unprotect", false, true),
	}
}

func branchGetRoute(client *gitlabclient.Client) toolutil.ActionRoute {
	return toolutil.RouteAction(client, Get).WrapNotFound(func(params map[string]any) any {
		// The project is named as the caller wrote it. Reading it as a string
		// named a project given as a JSON number as no project at all.
		branchName, _ := params[paramBranchName].(string)
		return branchNotFoundOutput{Identifier: fmt.Sprintf("%q in project %s", branchName, toolutil.ParamText(params["project_id"]))}
	})
}

func branchSpec(name string, route toolutil.ActionRoute, individualTool string, readOnly, idempotent bool) toolutil.ActionSpec {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute branches domain action.", Tags: []string{"branch"},
		RelatedActions: []string{actionBranchList, "branch.get", "repository.tree", "merge_request.create"},
		OpenWorld:      true,
		OwnerPackage:   "branches",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}

	switch name {
	case "list":
		options.Usage = "List repository branches for one project with optional search and pagination. Use this before branch-level operations and when selecting refs for compare/MR flows."
		options.Aliases = []string{"list branches", "show project branches", "find branches"}
		options.RelatedActions = []string{"branch.get", "branch.create", "repository.compare"}
		options.IndividualTool.Description = "List repository branches in one project with optional search/regex filtering, ordering, and offset or keyset pagination. Returns: matching branches with protection, default, merged flags, the head commit object, and pagination metadata. See also: gitlab_branch_get, gitlab_branch_create, gitlab_repository_compare."
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": {
				SemanticRole:   "scope_project",
				ValueSource:    "Project numeric ID or full path containing branches.",
				ExampleBinding: `params.project_id:"group/project"`,
			},
		}
		// GET /projects/:id/repository/branches declares these three values
		// for sort, a field and a direction in one (lib/api/branches.rb:34
		// at v19.6.1-ee), so the central asc and desc would be refused
		// (issue 1670).
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("sort", "name_asc", "updated_asc", "updated_desc"),
		}
	case "get":
		options.Usage = "Get one branch by project_id and branch_name. Use when a specific branch is referenced and exact branch protection/default metadata is needed."
		options.Aliases = []string{"get branch", "show branch details", "lookup branch"}
		options.RelatedActions = []string{actionBranchList, actionBranchProtect, actionBranchUnprotect}
		options.IndividualTool.Description = "Get a single branch by name. Returns: the branch with protection, default, and merged flags, push/merge permissions, the head commit object, and web URL. See also: gitlab_branch_list, gitlab_branch_protect, gitlab_branch_unprotect."
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramBranchName: {
				SemanticRole:   "git_branch",
				ValueSource:    "Branch name from task context or branch list output.",
				ExampleBinding: `params.branch_name:"main"`,
			},
		}
	case "create":
		options.Usage = "Create a branch from a source ref (branch/tag/commit). Use when preparing feature branches or release branches."
		options.Aliases = []string{"create branch", "new branch", "branch from ref"}
		options.RelatedActions = []string{actionBranchList, "merge_request.create", "repository.compare"}
		options.IndividualTool.Description = "Create a branch from a source ref (branch, tag, or commit SHA). Returns: the created branch with its head commit object, protection and default flags, and web URL. See also: gitlab_branch_list, gitlab_mr_create, gitlab_repository_compare."
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramBranchName: {
				SemanticRole:   "git_branch",
				ValueSource:    "Name for the new branch to create.",
				ExampleBinding: `params.branch_name:"feature/new-api"`,
			},
			"ref": {
				SemanticRole:   "git_ref",
				ValueSource:    "Existing branch/tag/commit used as creation source.",
				ExampleBinding: `params.ref:"main"`,
			},
		}
	case "delete":
		options.Usage = "Delete one branch by name. Use only for confirmed cleanup tasks when the branch is no longer needed."
		options.Aliases = []string{"delete branch", "remove branch", "drop branch"}
		options.RelatedActions = []string{actionBranchList, actionBranchUnprotect}
		options.IndividualTool.Description = "Delete a single branch by name. Returns: a success confirmation. Fails for protected or default branches. See also: gitlab_branch_list, gitlab_branch_unprotect."
	case "delete_merged":
		options.Usage = "Delete merged branches in a project. Use with caution for branch hygiene after confirming merge status requirements."
		options.Aliases = []string{"delete merged branches", "cleanup merged branches", "prune merged branches"}
		options.RelatedActions = []string{actionBranchList, "merge_request.list"}
		options.IndividualTool.Description = "Delete all branches merged into the default branch. Returns: a success confirmation. Protected and default branches are skipped. See also: gitlab_branch_list, gitlab_mr_list."
	case "unprotect":
		options.Usage = "Remove protection from a branch by project_id and branch_name. Use before deleting a protected branch or when relaxing branch protection rules. Idempotent: succeeds when the branch is already unprotected."
		options.Aliases = []string{"unprotect branch", "remove branch protection", "unlock branch"}
		options.RelatedActions = []string{actionBranchProtect, actionBranchGetProtected, actionBranchList}
		options.IndividualTool.Description = "Remove protection from a branch (idempotent). Returns: a status and message confirming protection removed or already absent. See also: gitlab_branch_protect, gitlab_protected_branch_get, gitlab_branch_delete."
	case "get_protected":
		options.Usage = "Get one protected branch (or wildcard rule) by project_id and branch_name. Use to inspect current push/merge/unprotect access levels before updating or unprotecting."
		options.Aliases = []string{"get protected branch", "show branch protection", "protected branch details"}
		options.RelatedActions = []string{actionBranchListProtected, actionBranchUpdateProtected, actionBranchUnprotect}
		options.IndividualTool.Description = "Get a single protected branch or wildcard rule by name. Returns: the rule with push, merge, and unprotect access-level arrays, allow-force-push, and CODEOWNERS-approval flags. See also: gitlab_protected_branches_list, gitlab_protected_branch_update, gitlab_branch_unprotect."
	case "list_protected":
		options.Usage = "List protected branches (and wildcard rules) for one project with optional search and pagination. Use to audit branch protection coverage before changing rules."
		options.Aliases = []string{"list protected branches", "show branch protections", "audit protected branches"}
		options.RelatedActions = []string{actionBranchGetProtected, actionBranchProtect, actionBranchUpdateProtected}
		options.IndividualTool.Description = "List protected branches and wildcard rules for a project with optional search and offset pagination. Returns: protected rules with push/merge/unprotect access-level arrays and pagination metadata. See also: gitlab_protected_branch_get, gitlab_branch_protect, gitlab_protected_branch_update."
	case "update_protected":
		options.Usage = "Update an existing protected branch rule by project_id and branch_name. Use to change allow-force-push, add access entries, or remove one by its id with _destroy. An update adds to the rule and never narrows it by itself: to replace a role or a grantee, add the new entry and remove the old one in the same call, with the id branch.get_protected answers. It never renames the rule: another name takes a new rule. On GitLab Community Edition the entries are deploy keys, added from 18.11 and removed from 19.7, and branch.legacy_protect sets Developer or Maintainer as the role that may push to or merge into an existing branch. When GitLab leaves a part of the update out, the answer says which part and is marked as an error, with the rule as it is."
		options.Aliases = []string{"update protected branch", "change branch protection", "edit branch protection"}
		options.RelatedActions = []string{actionBranchGetProtected, actionBranchListProtected, actionBranchProtect}
		// The field's own description says what the update does with the role
		// and lists the set, so the override publishes the levels alone.
		options.InputSchemaOverrides = append(toolutil.BranchPermissionLevelOverrides(),
			toolutil.UnprotectAccessLevels.SchemaOverride("unprotect_access_level"),
		)
		options.IndividualTool.Description = "Update an existing protected branch rule: allow-force-push, or access entries added, or removed by id with _destroy. An update adds to the rule, so replacing a role takes both in one call. Returns: the updated rule with its access-level arrays, marked as an error that names the part when GitLab left one out. See also: gitlab_protected_branch_get, gitlab_protected_branches_list, gitlab_branch_protect."
	case "exists":
		options.Usage = "Check whether one branch exists by project_id and branch_name without reading it. Use before creating, deleting or opening a merge request from a branch whose presence is uncertain. A project the token cannot see also answers exists=false. Use branch.get for the branch itself."
		options.Aliases = []string{"branch exists", "check branch exists", "does branch exist", "head branch"}
		options.RelatedActions = []string{actionBranchGet, actionBranchCreate, actionBranchList}
		options.IndividualTool.Description = "Check whether a branch exists without reading it (HEAD request). Returns: the project, the branch name and an exists flag. GitLab answers a project the token cannot see as not found too. See also: gitlab_branch_get, gitlab_branch_create, gitlab_branch_list."
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramBranchName: {
				SemanticRole:   "git_branch",
				ValueSource:    "Branch name from task context. Names are case-sensitive.",
				ExampleBinding: `params.branch_name:"feature/new-api"`,
			},
		}
	case "legacy_protect":
		options.Tags = append(options.Tags, "protected_branch")
		options.Usage = "Protect one existing branch through the branches API with the two developers_can_push and developers_can_merge flags, and get the branch back. It creates the rule of that exact name or updates the one there with the protection kept, which is how the role that may push or merge is set to Developer or Maintainer on GitLab Community Edition. A given flag removes every push or merge access entry of the rule there, deploy keys included. On Enterprise Edition true removes the entries at level 30, and false the ones at 30 and 40, where GitLab also stores deploy keys, users, groups and custom roles, so read the rule with branch.get_protected first and use branch.update_protected to keep them. Prefer branch.protect for a new rule with other access levels or a wildcard."
		options.Aliases = []string{"legacy protect branch", "protect branch developers can push", "allow developers to push", "allow developers to merge"}
		options.RelatedActions = []string{actionBranchProtect, actionBranchLegacyUnprotect, actionBranchGetProtected}
		options.IndividualTool.Description = "Protect an existing branch through the branches API, letting Developers push or merge with developers_can_push and developers_can_merge (Maintainers only otherwise). Creates the rule of that exact name or updates it in place. A given flag removes the rule's push or merge access entries on Community Edition, and on Enterprise Edition the ones at level 30, with the ones at 40 as well when it is false, deploy keys, users, groups and custom roles among them. Returns: the branch with its protected and developers_can_push/merge flags. See also: gitlab_branch_protect, gitlab_branch_legacy_unprotect, gitlab_protected_branch_get."
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramBranchName: {
				SemanticRole:     "git_branch",
				ValueSource:      "Name of a branch the repository holds. Verify it with branch.exists.",
				ExampleBinding:   `params.branch_name:"main"`,
				CommonConfusions: []string{"A wildcard such as release/* is refused as a missing branch. branch.protect takes one."},
			},
		}
	case "legacy_unprotect":
		options.Tags = append(options.Tags, "protected_branch")
		options.Usage = "Remove the protection rule named exactly as one existing branch through the branches API, and get the branch back. Idempotent: succeeds when no such rule exists. A wildcard rule matching the branch stays, and the answer then still reads protected. Prefer branch.unprotect, which also removes a wildcard rule by its name."
		options.Aliases = []string{"legacy unprotect branch", "unprotect branch via branches api"}
		options.RelatedActions = []string{actionBranchUnprotect, actionBranchLegacyProtect, actionBranchListProtected}
		options.IndividualTool.Description = "Remove the protection rule named exactly as an existing branch through the branches API (idempotent). A wildcard rule matching the branch is left in place. Returns: the branch with its protected and developers_can_push/merge flags. See also: gitlab_branch_unprotect, gitlab_branch_legacy_protect, gitlab_protected_branches_list."
	}

	if name == "protect" {
		options = branchProtectOptions(options)
	}
	if readOnly {
		return toolutil.NewReadActionSpec(name, route, options)
	}
	if route.Destructive && idempotent {
		return toolutil.NewDeleteActionSpec(name, route, options)
	}
	if idempotent {
		return toolutil.NewUpdateActionSpec(name, route, options)
	}
	return toolutil.NewCreateActionSpec(name, route, options)
}

func branchProtectOptions(options toolutil.ActionSpecOptions) toolutil.ActionSpecOptions {
	options.Tags = append(options.Tags, "protected_branch", "access_level")
	options.Usage = "Protect a branch or a wildcard and set who may push and merge. Use numeric integers for access levels: 0 means No access, 30 means Developer, 40 means Maintainer, and 60 means Admin (GitLab Self-Managed only). A rule that is already there, as the default branch of a new project has one, is not changed: the answer shows it, and says what of the call it does not hold. When GitLab leaves a part of the call out, the answer names the part and is marked as an error although the rule was created, so read it rather than repeat the call or remove the protection."
	options.Aliases = []string{"protect branch", "add branch protection", "lock branch"}
	options.RelatedActions = []string{actionBranchUnprotect, actionBranchGetProtected, actionBranchUpdateProtected}
	options.IndividualTool.Description = "Protect a branch or wildcard with push and merge access levels and the access entries the instance takes. Returns: the protected rule with its access-level arrays, marked as an error that names the part when GitLab left one out. Idempotent: a branch already protected is not changed, and the answer says what of the call its rule does not hold. See also: gitlab_branch_unprotect, gitlab_protected_branch_get, gitlab_protected_branch_update."
	options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		"push_access_level":  branchProtectionAccessLevelGuidance("push"),
		"merge_access_level": branchProtectionAccessLevelGuidance("merge"),
	}
	// doc/api/protected_branches.md "Valid access levels": 0 (push and merge
	// only, not valid for unprotect), 30, 40 and 60 (GitLab Self-Managed only).
	options.InputSchemaOverrides = append(toolutil.BranchPermissionLevelOverrides(),
		branchProtectionAccessLevelSchema("push_access_level", "Access level for push: 0=No access, 30=Developer, 40=Maintainer, 60=Admin (GitLab Self-Managed only). Use an integer. Left out: Maintainer, or only the allowed_to_push entries when any is given. Beside an entry the most permissive of the two wins.", 0, 30, 40, 60),
		branchProtectionAccessLevelSchema("merge_access_level", "Access level for merge: 0=No access, 30=Developer, 40=Maintainer, 60=Admin (GitLab Self-Managed only). Use an integer. Left out: Maintainer, or only the merge entries of an Enterprise Edition call that gives any. Beside an entry the most permissive of the two wins.", 0, 30, 40, 60),
		branchProtectionAccessLevelSchema("unprotect_access_level", "Access level allowed to unprotect: 30=Developer, 40=Maintainer, 60=Admin (GitLab Self-Managed only). 0 (No access) is not valid here. Use an integer. It restricts nothing in a project whose plan is Free, although GitLab stores and answers it.", 30, 40, 60),
	)
	return options
}

func branchProtectionAccessLevelGuidance(operation string) toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole: "branch_protection_" + operation + "_access_level",
		ValueSource:  "Use integer access levels only: 0 for No access, 30 for Developer, 40 for Maintainer, 60 for Admin on GitLab Self-Managed.",
		CommonConfusions: []string{
			"Do not send labels such as maintainer or developers when an integer is possible.",
			"0 admits nobody. It is not the value for a level the user did not name: leave the parameter out instead.",
		},
	}
}

// branchProtectionAccessLevelSchema declares one protection level parameter
// as a closed integer enum of the given levels, with its description.
func branchProtectionAccessLevelSchema(name, description string, levels ...int) toolutil.InputSchemaOverride {
	enum := make([]any, 0, len(levels))
	for _, level := range levels {
		enum = append(enum, level)
	}
	return toolutil.SchemaPropertyOverride(name, map[string]any{
		"description": description,
		"enum":        enum,
	})
}
