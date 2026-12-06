// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupapprovalrules

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ownerPackage is this package, the owner every spec names.
const ownerPackage = "groupapprovalrules"

// The action names the specs declare, the individual tools they project to,
// and the canonical IDs the hints and related actions name.
const (
	nameList   = "approval_rule_list"
	nameCreate = "approval_rule_create"
	nameUpdate = "approval_rule_update"

	toolList   = "gitlab_group_approval_rule_list"
	toolCreate = "gitlab_group_approval_rule_create"
	toolUpdate = "gitlab_group_approval_rule_update"

	// groupDomain prefixes the action IDs, which the catalog aggregates into
	// the group group.
	groupDomain = "group."

	actionList   = groupDomain + nameList
	actionCreate = groupDomain + nameCreate
	actionUpdate = groupDomain + nameUpdate
)

// ActionSpecs returns the canonical specs of a group's approval rule
// actions, which join the gitlab_group catalog group. All three are Premium.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		toolutil.NewReadActionSpec(nameList, toolutil.RouteAction(client, List), options(nameList, toolList)),
		toolutil.NewCreateActionSpec(nameCreate, toolutil.RouteAction(client, Create), options(nameCreate, toolCreate)),
		toolutil.NewUpdateActionSpec(nameUpdate, toolutil.RouteAction(client, Update), options(nameUpdate, toolUpdate)),
	}
}

// specMeta is the discovery metadata of one action.
type specMeta struct {
	usage       string
	aliases     []string
	related     []string
	description string
}

// options builds the spec options of one action from its metadata.
func options(name, tool string) toolutil.ActionSpecOptions {
	m := metadata[name]
	opts := toolutil.ActionSpecOptions{
		Aliases:        append([]string{tool}, m.aliases...),
		Tags:           []string{"group", "approval"},
		Usage:          m.usage,
		RelatedActions: m.related,
		Edition:        "premium",
		OpenWorld:      true,
		OwnerPackage:   ownerPackage,
		IndividualTool: toolutil.IndividualToolSpec{Name: tool, Title: toolutil.TitleFromName(tool), Description: m.description},
	}
	if name != nameList {
		opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("rule_type", ruleTypes...)}
	}
	return opts
}

// flagNote is the sentence every usage ends with.
const flagNote = " GitLab serves group approval rules only while the approval_group_rules feature flag is on, which it is not by default, and answers 404 otherwise (Premium/Ultimate)."

// metadata is the discovery metadata of each action.
var metadata = map[string]specMeta{
	nameList: {
		usage:       "List a group's merge request approval rules, which apply to every project of the group: each rule's name, type, required approvals, approvers and protected branches, a page at a time." + flagNote,
		aliases:     []string{"list group approval rules", "group merge request approval rules", "group mr approvers", "show group approval rules"},
		related:     []string{actionCreate, actionUpdate, "project.approval_rule_list"},
		description: "List a GitLab group's merge request approval rules (Premium/Ultimate). Returns: each rule's id, name, type, approvals required, eligible approvers, users, groups and protected branches, with pagination. See also: gitlab_group_approval_rule_create, gitlab_group_approval_rule_update.",
	},
	nameCreate: {
		usage:       "Create a merge request approval rule on a group, with a name, the approvals it requires, and optionally its type and the users and groups who may approve. Requires the Owner role. GitLab has no route to delete a group rule." + flagNote,
		aliases:     []string{"create group approval rule", "add group merge request approvers", "require approvals across group", "new group approval rule"},
		related:     []string{actionList, actionUpdate},
		description: "Create a merge request approval rule on a GitLab group (Premium/Ultimate). Returns: the created rule with its id, name, type, approvals required and approvers. See also: gitlab_group_approval_rule_list, gitlab_group_approval_rule_update.",
	},
	nameUpdate: {
		usage:       "Change a group's merge request approval rule named by approval_rule_id: its name, type, required approvals, or the users and groups who may approve, which replace the rule's. A field left out stays as it is. Requires the Owner role." + flagNote,
		aliases:     []string{"update group approval rule", "change group approvals required", "edit group approvers", "rename group approval rule"},
		related:     []string{actionList, actionCreate},
		description: "Update a GitLab group's merge request approval rule (Premium/Ultimate). Returns: the updated rule with its id, name, type, approvals required and approvers. See also: gitlab_group_approval_rule_list, gitlab_group_approval_rule_create.",
	},
}
