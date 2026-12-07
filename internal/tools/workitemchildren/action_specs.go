// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitemchildren

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ownerPackage is this package, the owner every spec names.
const ownerPackage = "workitemchildren"

// The action names the specs declare and the individual tools they project
// to, named domain first as every new action is.
const (
	nameList             = "work_item_child_list"
	nameReorder          = "work_item_child_reorder"
	nameNamespaceList    = "namespace_work_item_child_list"
	nameNamespaceReorder = "namespace_work_item_child_reorder"

	toolList             = "gitlab_issue_work_item_child_list"
	toolReorder          = "gitlab_issue_work_item_child_reorder"
	toolNamespaceList    = "gitlab_issue_namespace_work_item_child_list"
	toolNamespaceReorder = "gitlab_issue_namespace_work_item_child_reorder"
)

// issueDomain is the catalog domain the four actions join.
const issueDomain = "issue."

// The canonical IDs the related actions name.
const (
	actionList             = issueDomain + nameList
	actionReorder          = issueDomain + nameReorder
	actionNamespaceList    = issueDomain + nameNamespaceList
	actionNamespaceReorder = issueDomain + nameNamespaceReorder
	actionWorkItemUpdate   = "issue.work_item_update"
	actionEpicIssueList    = "group.epic_issue_list"
)

// flagNote is the sentence every usage ends with: the API sits behind a
// feature flag that is off by default.
const flagNote = " GitLab serves it only while the work_item_rest_api feature flag is on for the caller, which it is not by default, and answers 404 otherwise."

// stateOverride publishes the two states the list filters by.
var stateOverride = toolutil.SchemaEnumOverride("state", "opened", "closed")

// ActionSpecs returns the canonical specs of the child list and reorder of
// a project's and a namespace's work item, projected into every surface by
// the action catalog (ADR-0004). All four are Free.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		toolutil.NewReadActionSpec(nameList, toolutil.RouteAction(client, ListProject), options(nameList, toolList)),
		toolutil.NewUpdateActionSpec(nameReorder, toolutil.RouteAction(client, ReorderProject), options(nameReorder, toolReorder)),
		toolutil.NewReadActionSpec(nameNamespaceList, toolutil.RouteAction(client, ListNamespace), options(nameNamespaceList, toolNamespaceList)),
		toolutil.NewUpdateActionSpec(nameNamespaceReorder, toolutil.RouteAction(client, ReorderNamespace), options(nameNamespaceReorder, toolNamespaceReorder)),
	}
}

// specMeta is the discovery metadata of one action: what it is for, the
// phrases a caller asks for it with, the actions beside it, the individual
// tool's description and the enums of its filters.
type specMeta struct {
	usage       string
	aliases     []string
	related     []string
	description string
	overrides   []toolutil.InputSchemaOverride
}

// options builds the spec options of one action from its metadata.
func options(name, tool string) toolutil.ActionSpecOptions {
	m := metadata[name]
	return toolutil.ActionSpecOptions{
		Aliases:              append([]string{tool}, m.aliases...),
		Tags:                 []string{"issue", "work_item"},
		Usage:                m.usage,
		RelatedActions:       m.related,
		OpenWorld:            true,
		OwnerPackage:         ownerPackage,
		InputSchemaOverrides: m.overrides,
		IndividualTool:       toolutil.IndividualToolSpec{Name: tool, Title: toolutil.TitleFromName(tool), Description: m.description},
	}
}

// metadata is the discovery metadata of each action.
var metadata = map[string]specMeta{
	nameList: {
		usage:       "List the children of a project's work item, named by the project and the parent's IID, a page at a time: opened ones first, each in the order set on the parent, filtered by state and with the base fields and feature payloads asked for. Pages by cursor: pass next_page_token back as page_token. issue.work_item_get shows only the first page of them." + flagNote,
		aliases:     []string{"list child work items in project", "project work item children", "subtasks of project work item", "tasks under project issue"},
		related:     []string{actionReorder, actionNamespaceList, actionWorkItemUpdate},
		description: "List the child work items of a project's work item through the work item REST API. Experimental, behind the work_item_rest_api feature flag. Returns: each child's id, iid, global id and title, the fields and features asked for, with pagination. See also: gitlab_issue_work_item_child_reorder, gitlab_issue_namespace_work_item_child_list, gitlab_get_work_item.",
		overrides:   []toolutil.InputSchemaOverride{stateOverride},
	},
	nameReorder: {
		usage:       "Move a child of a project's work item before or after one of its siblings, named by the child's ID and the sibling's ID (IDs, not IIDs, as the child list shows them). move_before_id names the sibling the child goes after and move_after_id the one it goes before, and move_before_id wins when both are given. Attaching or detaching a child is issue.work_item_update with parent_id." + flagNote,
		aliases:     []string{"reorder child work item in project", "move project subtask before sibling", "change order of project work item children"},
		related:     []string{actionList, actionNamespaceReorder, actionWorkItemUpdate},
		description: "Reorder a child of a project's work item before or after a sibling through the work item REST API. Experimental, behind the work_item_rest_api feature flag. Returns: the moved child with its id, iid, global id and title. See also: gitlab_issue_work_item_child_list, gitlab_issue_namespace_work_item_child_reorder, gitlab_update_work_item.",
	},
	nameNamespaceList: {
		usage:       "List the children of a work item of a namespace named by its ID or full path, a project's full path included, a page at a time: opened ones first, each in the order set on the parent, filtered by state and with the base fields and feature payloads asked for. Pages by cursor: pass next_page_token back as page_token. A group's epic children are also listed by " + actionEpicIssueList + "." + flagNote,
		aliases:     []string{"list child work items in namespace", "namespace work item children", "subtasks of work item by namespace path", "children of group work item"},
		related:     []string{actionNamespaceReorder, actionList, actionEpicIssueList},
		description: "List the child work items of a namespace's work item through the work item REST API. Experimental, behind the work_item_rest_api feature flag. Returns: each child's id, iid, global id and title, the fields and features asked for, with pagination. See also: gitlab_issue_namespace_work_item_child_reorder, gitlab_issue_work_item_child_list, gitlab_get_work_item.",
		overrides:   []toolutil.InputSchemaOverride{stateOverride},
	},
	nameNamespaceReorder: {
		usage:       "Move a child of a work item of a namespace named by its ID or full path before or after one of its siblings, named by the child's ID and the sibling's ID (IDs, not IIDs, as the child list shows them). move_before_id names the sibling the child goes after and move_after_id the one it goes before, and move_before_id wins when both are given." + flagNote,
		aliases:     []string{"reorder child work item in namespace", "move namespace subtask before sibling", "change order of namespace work item children"},
		related:     []string{actionNamespaceList, actionReorder, actionWorkItemUpdate},
		description: "Reorder a child of a namespace's work item before or after a sibling through the work item REST API. Experimental, behind the work_item_rest_api feature flag. Returns: the moved child with its id, iid, global id and title. See also: gitlab_issue_namespace_work_item_child_list, gitlab_issue_work_item_child_reorder, gitlab_update_work_item.",
	},
}
