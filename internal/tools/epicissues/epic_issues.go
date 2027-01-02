// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package epicissues

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/epicworkitems"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The hints of a read or a write whose epic, or whose child, GitLab does not
// find for the caller.
const (
	hintEpicGIDResolution  = "could not resolve epic GID; verify full_path with group.get and iid with group.epic_list"
	hintChildGIDResolution = "could not resolve child issue GID; verify child_project_path with project.get and child_iid with issue.list"
	hintItemInEpic         = "verify the item with group.epic_issue_list"
)

// GraphQL queries and mutations for work item hierarchy operations.

const queryListChildren = `
query($fullPath: ID!, $iid: String!, $state: WorkItemState, $first: Int, $after: String, $last: Int, $before: String) {
  namespace(fullPath: $fullPath) {
    workItem(iid: $iid) {
      id
      widgets {
        ... on WorkItemWidgetHierarchy {
          children(state: $state, first: $first, after: $after, last: $last, before: $before) {
            pageInfo {
              hasNextPage
              hasPreviousPage
              endCursor
              startCursor
            }
            nodes {
              id
              iid
              reference(full: true)
              workItemType { name }
              title
              description
              state
              confidential
              hidden
              archived
              imported
              externalAuthor
              userDiscussionsCount
              lockVersion
              webUrl
              createdAt
              updatedAt
              closedAt
              movedToWorkItemUrl
              duplicatedToWorkItemUrl
              promotedToEpicUrl
              author { username }
              widgets {
                ... on WorkItemWidgetLabels {
                  labels { nodes { id title color description descriptionHtml textColor } }
                }
              }
            }
          }
        }
      }
    }
  }
}
`

const mutationAddChild = `
mutation($id: WorkItemID!, $childrenIds: [WorkItemID!]!) {
  workItemUpdate(input: {
    id: $id
    hierarchyWidget: {
      childrenIds: $childrenIds
    }
  }) {
    workItem { id }
    errors
  }
}
`

const mutationRemoveParent = `
mutation($id: WorkItemID!) {
  workItemUpdate(input: {
    id: $id
    hierarchyWidget: {
      parentId: null
    }
  }) {
    workItem { id }
    errors
  }
}
`

// mutationReorderChild moves one child among its siblings. The item updated
// is the child, with the epic as parentId: GitLab refuses relativePosition
// combined with childrenIds ("Relative position cannot be combined with
// childrenIds"), so the parent cannot be told which child moves. The mutation
// answers with the child alone; the epic's children are listed afterwards.
const mutationReorderChild = `
mutation($id: WorkItemID!, $parentId: WorkItemID!, $adjacentWorkItemId: WorkItemID!, $relativePosition: RelativePositionType!) {
  workItemUpdate(input: {
    id: $id
    hierarchyWidget: {
      parentId: $parentId
      adjacentWorkItemId: $adjacentWorkItemId
      relativePosition: $relativePosition
    }
  }) {
    workItem {
      id
    }
    errors
  }
}
`

// queryItemParent reads the work item a child sits under, with the full
// references both are named by in a refusal. The child's parent is one read
// away as a WorkItem global ID, comparable with the epic's (measured on GitLab
// 19.4.2 EE), which is what removal and reordering check before they write.
const queryItemParent = `
query($id: WorkItemID!) {
  workItem(id: $id) {
    id
    reference(full: true)
    widgets {
      ... on WorkItemWidgetHierarchy {
        parent {
          id
          reference(full: true)
        }
      }
    }
  }
}
`

// gqlItemRef is a work item as [queryItemParent] names it.
type gqlItemRef struct {
	ID        string `json:"id"`
	Reference string `json:"reference"`
}

// gqlItemParent is a work item with the hierarchy widget [queryItemParent]
// selects; every other widget decodes to an empty value.
type gqlItemParent struct {
	gqlItemRef
	Widgets []struct {
		Parent *gqlItemRef `json:"parent"`
	} `json:"widgets"`
}

// parent is the item's parent, or nil when it has none.
func (w gqlItemParent) parent() *gqlItemRef {
	for _, widget := range w.Widgets {
		if widget.Parent != nil {
			return widget.Parent
		}
	}
	return nil
}

// checkChildOfEpic returns nil when the work item itemGID sits under the epic
// whose work item is epicGID, and otherwise an error naming where it sits,
// which the caller returns before writing anything.
//
// Removal clears a child's parent and reordering sends the child with the
// epic as its parent, which GitLab reads as a move into it, so before this a
// caller naming the wrong or a stale epic unlinked an issue from another epic
// or moved it into the one named, and was told it had removed or reordered
// (issue 1301). role says which of the caller's items this is.
func checkChildOfEpic(ctx context.Context, client *gitlabclient.Client, op, role, itemGID, epicGID string, input epicRef) error {
	var resp struct {
		Data struct {
			WorkItem *gqlItemParent `json:"workItem"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	//gitlab:request mandatory: removal and reordering read where each item they move sits before they write, on every call
	_, err := client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     queryItemParent,
		Variables: map[string]any{"id": itemGID},
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithMessage(op, err)
	}
	item := resp.Data.WorkItem
	if item == nil {
		if graphQLErr := toolutil.GraphQLRefusalWithHint(op, resp.Errors, hintItemInEpic); graphQLErr != nil {
			return graphQLErr
		}
		return fmt.Errorf("%s: %s %s not found, or not one this token can read. Suggestion: %s", op, role, itemGID, hintItemInEpic)
	}
	parent := item.parent()
	if parent == nil {
		return fmt.Errorf("%s: %s %s (%s) has no parent, so it is not in epic &%d of group %q and nothing was changed; the epic's children are listed by group.epic_issue_list",
			op, role, item.Reference, item.ID, input.iid, input.fullPath)
	}
	if parent.ID != epicGID {
		return fmt.Errorf("%s: %s %s (%s) is a child of %s (%s), not of epic &%d in group %q, so nothing was changed; the epic's children are listed by group.epic_issue_list",
			op, role, item.Reference, item.ID, parent.Reference, parent.ID, input.iid, input.fullPath)
	}
	return nil
}

// epicRef is the epic a caller named, for the refusals that name it back.
type epicRef struct {
	fullPath string
	iid      int64
}

// gqlChildNode represents a child work item from the GraphQL hierarchy widget.
type gqlChildNode struct {
	ID                      string          `json:"id"`
	IID                     string          `json:"iid"`
	Reference               string          `json:"reference"`
	WorkItemType            gqlWorkItemType `json:"workItemType"`
	Title                   string          `json:"title"`
	Description             string          `json:"description"`
	State                   string          `json:"state"`
	Confidential            bool            `json:"confidential"`
	Hidden                  bool            `json:"hidden"`
	Archived                bool            `json:"archived"`
	Imported                bool            `json:"imported"`
	ExternalAuthor          string          `json:"externalAuthor"`
	UserDiscussionsCount    int64           `json:"userDiscussionsCount"`
	LockVersion             *int64          `json:"lockVersion"`
	WebURL                  string          `json:"webUrl"`
	CreatedAt               string          `json:"createdAt"`
	UpdatedAt               string          `json:"updatedAt"`
	ClosedAt                string          `json:"closedAt"`
	MovedToWorkItemURL      string          `json:"movedToWorkItemUrl"`
	DuplicatedToWorkItemURL string          `json:"duplicatedToWorkItemUrl"`
	PromotedToEpicURL       string          `json:"promotedToEpicUrl"`
	Author                  gqlAuthor       `json:"author"`

	Widgets epicworkitems.Widgets[gqlLabelsConnection] `json:"widgets"`
}

// labels are the labels the child's labels widget answered with, and none when
// it has no such widget. A nil list is one GitLab did not read.
func (n gqlChildNode) labels() []*gqlLabel {
	return n.Widgets.Connection("labels", gqlLabelsConnection{Nodes: []*gqlLabel{}}).Nodes
}

// gqlWorkItemType names the type of a child: an issue, a task, or a child
// epic, all of which the hierarchy widget lists.
type gqlWorkItemType struct {
	Name string `json:"name"`
}

// gqlAuthor represents a user author in GraphQL responses.
type gqlAuthor struct {
	Username string `json:"username"`
}

// gqlLabel represents a label on a child, with the fields the shared label
// details object publishes.
type gqlLabel struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	Color           string `json:"color"`
	Description     string `json:"description"`
	DescriptionHTML string `json:"descriptionHtml"`
	TextColor       string `json:"textColor"`
}

// gqlLabelsConnection holds the labels of a child, null for one GitLab could
// not resolve.
type gqlLabelsConnection struct {
	Nodes []*gqlLabel `json:"nodes"`
}

// gqlChildrenConnection holds a paginated list of child nodes, null for one
// GitLab could not resolve.
type gqlChildrenConnection struct {
	PageInfo toolutil.GraphQLRawPageInfo `json:"pageInfo"`
	Nodes    []*gqlChildNode             `json:"nodes"`
}

// gqlListWorkItem represents a work item with children widgets for listing.
type gqlListWorkItem struct {
	ID      string                                       `json:"id"`
	Widgets epicworkitems.Widgets[gqlChildrenConnection] `json:"widgets"`
}

// children is the page of children the hierarchy widget answered with, and an
// empty last page when the work item has no such widget. A page that is null,
// or whose list is, is one GitLab did not read, not an empty one: its nodes
// are nil.
func (w *gqlListWorkItem) children() gqlChildrenConnection {
	return w.Widgets.Connection("children", gqlChildrenConnection{Nodes: []*gqlChildNode{}})
}

// gqlNamespaceWorkItem wraps a work item inside a namespace.
type gqlNamespaceWorkItem struct {
	WorkItem *gqlListWorkItem `json:"workItem"`
}

// gqlChildrenResponse is the response for the list children query.
type gqlChildrenResponse struct {
	Data struct {
		Namespace *gqlNamespaceWorkItem `json:"namespace"`
	} `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// gqlMutationWorkItem represents a work item in mutation responses, which
// select its id alone: the three mutations here answer with the item they
// updated and nothing about its children, which are listed afterwards.
type gqlMutationWorkItem struct {
	ID string `json:"id"`
}

// gqlWorkItemUpdatePayload is the response payload for workItemUpdate mutations.
type gqlWorkItemUpdatePayload struct {
	WorkItem *gqlMutationWorkItem `json:"workItem"`
	Errors   []string             `json:"errors"`
}

// gqlMutationResponse is the response for workItemUpdate mutations. The
// payload is a pointer and the top-level errors are decoded beside it, so that
// a mutation GitLab refused is told apart from one that ran
// ([workItemUpdateError]).
type gqlMutationResponse struct {
	Data struct {
		WorkItemUpdate *gqlWorkItemUpdatePayload `json:"workItemUpdate"`
	} `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// workItemUpdateError is the error a workItemUpdate mutation answered with,
// nil when it ran: GitLab's reason when it answered with no payload, an
// error naming the missing payload when it gave no reason either, and the
// first payload error otherwise.
//
// GitLab answers a mutation it refuses with HTTP 200, the field null and the
// reason as one top-level errors[] entry, which client-go does not turn into
// an error: a token without the role through authorized_find!, and a
// fine-grained token whose grant lacks Work Item: Update through
// authorize_granular_token (app/graphql/mutations/work_items/update.rb at
// v19.4.1-ee), whose sentence names the permission. The payload used to be
// read as a value, which decodes null as its zero, so a refused link, unlink
// or reorder was reported as done. hint follows the refusals that name no
// cause: the one of an item the caller cannot read
// ([toolutil.GraphQLRefusalWithHint]), and the two hierarchyRefusals of a
// caller who reads the item without the role. The role it states is what
// update_work_item_hierarchy takes (app/policies/work_item_policy.rb at
// v19.7.0-ee): the Guest role in the project or group that holds the item,
// which GitLab asks for on the issue alone to add a link, and on the issue and
// the epic to end or move one.
func workItemUpdateError(operation string, resp gqlMutationResponse, hint string) error {
	payload := resp.Data.WorkItemUpdate
	if payload == nil {
		if graphQLErr := toolutil.GraphQLRefusalWithHint(operation, resp.Errors, hint); graphQLErr != nil {
			return graphQLErr
		}
		return errors.New(operation + ": GitLab answered with no workItemUpdate payload")
	}
	if len(payload.Errors) > 0 {
		said := payload.Errors[0]
		if slices.Contains(hierarchyRefusals, said) {
			return fmt.Errorf("%s: %s. Suggestion: %s", operation, strings.TrimSuffix(said, "."), hint)
		}
		return fmt.Errorf("%s: %s", operation, said)
	}
	return nil
}

// hierarchyRefusals are the sentences GitLab refuses a change of an item's
// parent with when the caller lacks the role: the first to set or move one,
// the second to end one (app/services/work_items/parent_links/base_service.rb
// and destroy_service.rb at v19.7.0-ee). It answers them among the payload's
// errors, and neither says the role is what is missing. GitLab writes them in
// the language its user chose, so in another one they go without the hint.
var hierarchyRefusals = []string{
	"No matching work item found. Make sure that you are adding a valid work item ID.",
	"No Work Item Link found",
}

// normalizeState maps GraphQL work item states (OPEN, CLOSED) to
// REST-compatible lowercase forms (opened, closed).
func normalizeState(state string) string {
	switch strings.ToUpper(state) {
	case "OPEN":
		return "opened"
	case "CLOSED":
		return "closed"
	default:
		return strings.ToLower(state)
	}
}

// nodeToChildOutput converts a GraphQL child node to the MCP output format.
func nodeToChildOutput(n gqlChildNode) ChildOutput {
	out := ChildOutput{
		ID:                      n.ID,
		Reference:               n.Reference,
		Type:                    n.WorkItemType.Name,
		Title:                   n.Title,
		Description:             n.Description,
		State:                   normalizeState(n.State),
		Confidential:            n.Confidential,
		Hidden:                  n.Hidden,
		Archived:                n.Archived,
		Imported:                n.Imported,
		ExternalAuthor:          n.ExternalAuthor,
		UserDiscussionsCount:    n.UserDiscussionsCount,
		LockVersion:             n.LockVersion,
		WebURL:                  n.WebURL,
		Author:                  n.Author.Username,
		CreatedAt:               n.CreatedAt,
		UpdatedAt:               n.UpdatedAt,
		ClosedAt:                n.ClosedAt,
		MovedToWorkItemURL:      n.MovedToWorkItemURL,
		DuplicatedToWorkItemURL: n.DuplicatedToWorkItemURL,
		PromotedToEpicURL:       n.PromotedToEpicURL,
	}
	if iid, err := strconv.ParseInt(n.IID, 10, 64); err == nil {
		out.IID = iid
	}
	out.LabelDetails = toolutil.NestedNodes(n.labels(), labelDetails)
	for _, label := range out.LabelDetails {
		out.Labels = append(out.Labels, label.Name)
	}
	return out
}

// nulledLabels counts the child's labels GitLab answered null, which its
// output leaves out, and one for a list of them it did not read.
func (n gqlChildNode) nulledLabels() int {
	return toolutil.HiddenNodes(n.labels())
}

// labelDetails converts a label into the shared label details object, the
// numeric id read from the label's global ID.
func labelDetails(l gqlLabel) *toolutil.LabelDetailsOutput {
	details := &toolutil.LabelDetailsOutput{
		Name:            l.Title,
		Color:           l.Color,
		Description:     l.Description,
		DescriptionHTML: l.DescriptionHTML,
		TextColor:       l.TextColor,
	}
	if _, id, err := toolutil.ParseGID(l.ID); err == nil {
		details.ID = id
	}
	return details
}

// ListInput defines parameters for listing child issues of an epic.
type ListInput struct {
	FullPath string `json:"full_path" jsonschema:"Full path of the group (e.g. my-group or my-group/sub-group),required"`
	IID      int64  `json:"epic_iid"       jsonschema:"Epic IID within the group,required"`
	State    string `json:"state,omitempty" jsonschema:"List only the children in this state: OPEN or CLOSED. Leave it out for both"`
	toolutil.GraphQLCursorPaginationInput
}

// AssignInput defines parameters for assigning an issue to an epic.
type AssignInput struct {
	FullPath         string `json:"full_path"          jsonschema:"Full path of the group that contains the epic,required"`
	IID              int64  `json:"epic_iid"                jsonschema:"Epic IID within the group,required"`
	ChildProjectPath string `json:"child_project_path" jsonschema:"Full project path of the issue to assign (e.g. my-group/my-project),required"`
	ChildIID         int64  `json:"child_iid"          jsonschema:"IID of the issue to assign to the epic,required"`
}

// RemoveInput defines parameters for removing an issue from an epic.
type RemoveInput struct {
	FullPath         string `json:"full_path"          jsonschema:"Full path of the group that contains the epic,required"`
	IID              int64  `json:"epic_iid"                jsonschema:"Epic IID within the group,required"`
	ChildProjectPath string `json:"child_project_path" jsonschema:"Full project path of the issue to remove,required"`
	ChildIID         int64  `json:"child_iid"          jsonschema:"IID of the issue to remove from the epic,required"`
}

// UpdateInput defines parameters for reordering an issue within an epic.
type UpdateInput struct {
	FullPath         string `json:"full_path"                   jsonschema:"Full path of the group that contains the epic,required"`
	IID              int64  `json:"epic_iid"                         jsonschema:"Epic IID within the group,required"`
	ChildID          string `json:"child_id"                    jsonschema:"Work item GID of the issue to reorder (from list output id field),required"`
	AdjacentID       string `json:"adjacent_id,omitempty"       jsonschema:"Work item GID of the reference issue to position relative to"`
	RelativePosition string `json:"relative_position,omitempty" jsonschema:"Position relative to adjacent item: BEFORE or AFTER"`
}

// ChildOutput represents a child work item (issue) within an epic.
//
// reference is the child's full reference (group/project#iid for an issue),
// which names the project child_project_path takes without the caller parsing
// web_url.
// type is the work item type's name, since the hierarchy lists tasks and
// child epics beside issues. labels keeps the names every issue output
// carries and label_details the rest of each label, as the epic output does.
// The three URL keys say where the item went when it was moved, closed as a
// duplicate or promoted to an epic, and are absent otherwise.
type ChildOutput struct {
	ID                      string                         `json:"id"`
	IID                     int64                          `json:"iid"`
	Reference               string                         `json:"reference,omitempty"`
	Type                    string                         `json:"type,omitempty"`
	Title                   string                         `json:"title"`
	Description             string                         `json:"description,omitempty"`
	State                   string                         `json:"state"`
	Confidential            bool                           `json:"confidential,omitempty"`
	Hidden                  bool                           `json:"hidden,omitempty"`
	Archived                bool                           `json:"archived,omitempty"`
	Imported                bool                           `json:"imported,omitempty"`
	ExternalAuthor          string                         `json:"external_author,omitempty"`
	UserDiscussionsCount    int64                          `json:"user_discussions_count"`
	LockVersion             *int64                         `json:"lock_version,omitempty" jsonschema:"Version GitLab raises each time the child is updated, 0 included as a valid version. From GitLab 19.7, issue.work_item_update takes it to refuse a title or description somebody else changed since"`
	WebURL                  string                         `json:"web_url,omitempty"`
	Author                  string                         `json:"author,omitempty"`
	Labels                  []string                       `json:"labels,omitempty"`
	LabelDetails            []*toolutil.LabelDetailsOutput `json:"label_details,omitempty"`
	CreatedAt               string                         `json:"created_at,omitempty"`
	UpdatedAt               string                         `json:"updated_at,omitempty"`
	ClosedAt                string                         `json:"closed_at,omitempty"`
	MovedToWorkItemURL      string                         `json:"moved_to_work_item_url,omitempty"`
	DuplicatedToWorkItemURL string                         `json:"duplicated_to_work_item_url,omitempty"`
	PromotedToEpicURL       string                         `json:"promoted_to_epic_url,omitempty"`
}

// ListOutput holds a paginated list of child issues in an epic.
type ListOutput struct {
	toolutil.HintableOutput
	Issues     []ChildOutput                    `json:"issues"`
	Pagination toolutil.GraphQLPaginationOutput `json:"pagination"`

	// partial is GitLab's account of a page it answered in part, which the
	// card names, and empty for a page answered whole.
	partial string
}

// AssignOutput represents the result of assigning an issue to an epic.
type AssignOutput struct {
	toolutil.HintableOutput
	EpicGID  string `json:"epic_gid"`
	ChildGID string `json:"child_gid"`
}

// RemoveOutput represents the result of removing an issue from an epic: the
// epic it was checked to be a child of, and the issue now in none. It is a
// type of its own so its card says the link was removed; the removal used to
// answer with the assignment's type, and every removal read "Epic Issue
// assigned".
type RemoveOutput struct {
	toolutil.HintableOutput
	EpicGID  string `json:"epic_gid"`
	ChildGID string `json:"child_gid"`
}

// List retrieves child issues of an epic via the Work Items GraphQL hierarchy widget.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.FullPath == "" {
		return ListOutput{}, errors.New("epicIssueList: full_path is required. Use group.list to find the group path first")
	}
	if input.IID <= 0 {
		return ListOutput{}, toolutil.ErrRequiredInt64("epicIssueList", "epic_iid")
	}

	vars, err := input.Variables(queryListChildren)
	if err != nil {
		return ListOutput{}, fmt.Errorf("epicIssueList: %w", err)
	}
	vars["fullPath"] = input.FullPath
	vars["iid"] = strconv.FormatInt(input.IID, 10)
	if input.State != "" {
		vars["state"] = input.State
	}

	var resp gqlChildrenResponse
	_, err = client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     queryListChildren,
		Variables: vars,
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage("epicIssueList", err)
	}

	if resp.Data.Namespace == nil || resp.Data.Namespace.WorkItem == nil {
		return ListOutput{}, epicworkitems.EpicNotAnswered("epicIssueList", resp.Errors, input.FullPath, input.IID,
			"verify full_path (group path) with group.get and iid with group.epic_list; epics require GitLab Premium or Ultimate")
	}

	page := resp.Data.Namespace.WorkItem.children()
	if page.Nodes == nil {
		return ListOutput{}, toolutil.GraphQLNullList("epicIssueList", "the epic's children", resp.Errors)
	}
	children, nulled := toolutil.NodesAnswered(page.Nodes, nodeToChildOutput)
	partial, err := toolutil.GraphQLPartialPage("epicIssueList", resp.Errors, len(children), nulled)
	if err != nil {
		return ListOutput{}, err
	}
	return ListOutput{
		Issues:     children,
		Pagination: toolutil.PageInfoToOutput(page.PageInfo),
		partial: toolutil.GraphQLNestedNulls("epicIssueList", resp.Errors, partial, "the children's labels",
			toolutil.SumNodes(page.Nodes, gqlChildNode.nulledLabels)),
	}, nil
}

// Assign links an existing issue to an epic via the Work Items GraphQL hierarchy widget.
func Assign(ctx context.Context, client *gitlabclient.Client, input AssignInput) (AssignOutput, error) {
	if err := ctx.Err(); err != nil {
		return AssignOutput{}, err
	}
	if input.FullPath == "" {
		return AssignOutput{}, errors.New("epicIssueAssign: full_path is required")
	}
	if input.IID <= 0 {
		return AssignOutput{}, toolutil.ErrRequiredInt64("epicIssueAssign", "epic_iid")
	}
	if input.ChildProjectPath == "" {
		return AssignOutput{}, errors.New("epicIssueAssign: child_project_path is required")
	}
	if input.ChildIID <= 0 {
		return AssignOutput{}, toolutil.ErrRequiredInt64("epicIssueAssign", "child_iid")
	}

	epicGID, err := epicworkitems.ResolveWorkItemGID(ctx, client, "epicIssueAssign", input.FullPath, input.IID, hintEpicGIDResolution)
	if err != nil {
		return AssignOutput{}, err
	}

	childGID, err := epicworkitems.ResolveWorkItemGID(ctx, client, "epicIssueAssign", input.ChildProjectPath, input.ChildIID, hintChildGIDResolution)
	if err != nil {
		return AssignOutput{}, err
	}

	var resp gqlMutationResponse
	_, err = client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query: mutationAddChild,
		Variables: map[string]any{
			"id":          epicGID,
			"childrenIds": []string{childGID},
		},
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return AssignOutput{}, toolutil.WrapErrWithMessage("epicIssueAssign", err)
	}

	if refused := workItemUpdateError("epicIssueAssign", resp, "linking takes at least the Guest role in the issue's project, and an epic you can read; epics require GitLab Premium or Ultimate"); refused != nil {
		return AssignOutput{}, refused
	}

	return AssignOutput{EpicGID: epicGID, ChildGID: childGID}, nil
}

// Remove unlinks an issue from an epic by clearing the child's parent
// reference, once the child is known to sit under the epic named.
func Remove(ctx context.Context, client *gitlabclient.Client, input RemoveInput) (RemoveOutput, error) {
	if err := ctx.Err(); err != nil {
		return RemoveOutput{}, err
	}
	if input.FullPath == "" {
		return RemoveOutput{}, errors.New("epicIssueRemove: full_path is required")
	}
	if input.IID <= 0 {
		return RemoveOutput{}, toolutil.ErrRequiredInt64("epicIssueRemove", "epic_iid")
	}
	if input.ChildProjectPath == "" {
		return RemoveOutput{}, errors.New("epicIssueRemove: child_project_path is required")
	}
	if input.ChildIID <= 0 {
		return RemoveOutput{}, toolutil.ErrRequiredInt64("epicIssueRemove", "child_iid")
	}

	epicGID, err := epicworkitems.ResolveWorkItemGID(ctx, client, "epicIssueRemove", input.FullPath, input.IID, hintEpicGIDResolution)
	if err != nil {
		return RemoveOutput{}, err
	}

	childGID, err := epicworkitems.ResolveWorkItemGID(ctx, client, "epicIssueRemove", input.ChildProjectPath, input.ChildIID, hintChildGIDResolution)
	if err != nil {
		return RemoveOutput{}, err
	}
	if notChild := checkChildOfEpic(ctx, client, "epicIssueRemove", "the issue", childGID, epicGID, epicRef{input.FullPath, input.IID}); notChild != nil {
		return RemoveOutput{}, notChild
	}

	var resp gqlMutationResponse
	_, err = client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query: mutationRemoveParent,
		Variables: map[string]any{
			"id": childGID,
		},
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return RemoveOutput{}, toolutil.WrapErrWithMessage("epicIssueRemove", err)
	}

	if refused := workItemUpdateError("epicIssueRemove", resp, "removing takes at least the Guest role in both the issue's project and the epic's group; verify the link with group.epic_issue_list"); refused != nil {
		return RemoveOutput{}, refused
	}

	return RemoveOutput{EpicGID: epicGID, ChildGID: childGID}, nil
}

// UpdateOrder reorders an issue within an epic by moving it relative to another issue.
func UpdateOrder(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.FullPath == "" {
		return ListOutput{}, errors.New("epicIssueUpdate: full_path is required")
	}
	if input.IID <= 0 {
		return ListOutput{}, toolutil.ErrRequiredInt64("epicIssueUpdate", "epic_iid")
	}
	if input.ChildID == "" {
		return ListOutput{}, errors.New("epicIssueUpdate: child_id is required")
	}
	if input.AdjacentID == "" {
		return ListOutput{}, errors.New("epicIssueUpdate: adjacent_id is required for reordering")
	}
	if input.RelativePosition == "" {
		return ListOutput{}, errors.New("epicIssueUpdate: relative_position is required (BEFORE or AFTER)")
	}

	pos := strings.ToUpper(input.RelativePosition)
	if pos != "BEFORE" && pos != "AFTER" {
		return ListOutput{}, fmt.Errorf("epicIssueUpdate: relative_position must be BEFORE or AFTER, got %q", input.RelativePosition)
	}

	epicGID, err := epicworkitems.ResolveWorkItemGID(ctx, client, "epicIssueUpdate", input.FullPath, input.IID, hintEpicGIDResolution)
	if err != nil {
		return ListOutput{}, err
	}
	// Both items must already be the epic's: GitLab reads the mutation below
	// as "put child_id under parentId", so a child of another epic would be
	// moved into this one and reported as reordered.
	named := epicRef{input.FullPath, input.IID}
	if notChild := checkChildOfEpic(ctx, client, "epicIssueUpdate", "child_id", input.ChildID, epicGID, named); notChild != nil {
		return ListOutput{}, notChild
	}
	if notChild := checkChildOfEpic(ctx, client, "epicIssueUpdate", "adjacent_id", input.AdjacentID, epicGID, named); notChild != nil {
		return ListOutput{}, notChild
	}

	// The child is the item updated and the epic is its parentId; see the
	// comment on mutationReorderChild for why the parent cannot be the target.
	var resp gqlMutationResponse
	_, err = client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query: mutationReorderChild,
		Variables: map[string]any{
			"id":                 input.ChildID,
			"parentId":           epicGID,
			"adjacentWorkItemId": input.AdjacentID,
			"relativePosition":   pos,
		},
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage("epicIssueUpdate", err)
	}

	if refused := workItemUpdateError("epicIssueUpdate", resp, "reordering takes at least the Guest role in both the issue's project and the epic's group"); refused != nil {
		return ListOutput{}, refused
	}

	// The mutation answers with the child that moved, not with the epic's
	// children, so the order the caller asked about is read back from the epic.
	//gitlab:request mandatory: the reorder answers with the moved child only, so the epic's children are read back after it on every call
	return List(ctx, client, ListInput{FullPath: input.FullPath, IID: input.IID})
}
