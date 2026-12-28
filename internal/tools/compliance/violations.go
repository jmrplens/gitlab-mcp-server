// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"context"
	"fmt"
	"strconv"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// queryListViolations reads a page of the violations of the projects of a
// group. The audit event of each is named and not read whole: its details can
// hold a whole diff of settings.
const queryListViolations = `
query($fullPath: ID!, $filters: ProjectComplianceViolationFilterInput, $first: Int, $after: String, $last: Int, $before: String) {
  owner: group(fullPath: $fullPath) {
    list: projectComplianceViolations(filters: $filters, first: $first, after: $after, last: $last, before: $before) {
      nodes {
        id status createdAt webUrl
        project { id name fullPath webUrl }
        complianceControl { id name controlType externalControlName complianceRequirement { id name framework { id name } } }
        auditEvent { id eventName createdAt targetType targetDetails author { username } }
      }
      pageInfo { hasNextPage hasPreviousPage endCursor startCursor }
    }
  }
}`

// queryGetViolation reads one violation with the audit event it was raised
// from, the issues linked to it and a page of its notes.
const queryGetViolation = `
query($id: ComplianceManagementProjectsComplianceViolationID!, $filter: NotesFilterType, $first: Int, $after: String, $last: Int, $before: String) {
  projectComplianceViolation(id: $id) {
    id status createdAt webUrl
    project { id name fullPath webUrl }
    complianceControl { id name controlType externalControlName complianceRequirement { id name framework { id name } } }
    auditEvent { id eventName createdAt targetType targetDetails author { username } details targetId entityType entityId entityPath ipAddress }
    issues { nodes { id iid title state webUrl reference(full: true) } pageInfo { hasNextPage } }
    notes(filter: $filter, first: $first, after: $after, last: $last, before: $before) {
      nodes {
        id body system internal createdAt updatedAt lastEditedAt url
        author { username }
        lastEditedBy { username }
        resolvable resolved resolvedAt
        resolvedBy { username }
        discussion { id }
      }
      pageInfo { hasNextPage hasPreviousPage endCursor startCursor }
    }
  }
}`

// The mutations of a violation.
const (
	mutationUpdateViolation = `
mutation($input: UpdateProjectComplianceViolationInput!) {
  payload: updateProjectComplianceViolation(input: $input) {
    object: complianceViolation {
      id status createdAt webUrl
      project { id name fullPath webUrl }
      complianceControl { id name controlType externalControlName complianceRequirement { id name framework { id name } } }
      auditEvent { id eventName createdAt targetType targetDetails author { username } }
      issues { nodes { id iid title state webUrl reference(full: true) } pageInfo { hasNextPage } }
    }
    errors
  }
}`
	mutationLinkViolationIssue = `
mutation($input: LinkProjectComplianceViolationIssueInput!) {
  payload: linkProjectComplianceViolationIssue(input: $input) {
    object: violation {
      id status createdAt webUrl
      project { id name fullPath webUrl }
      complianceControl { id name controlType externalControlName complianceRequirement { id name framework { id name } } }
      auditEvent { id eventName createdAt targetType targetDetails author { username } }
      issues { nodes { id iid title state webUrl reference(full: true) } pageInfo { hasNextPage } }
    }
    errors
  }
}`
	mutationUnlinkViolationIssue = `
mutation($input: UnlinkProjectComplianceViolationIssueInput!) {
  payload: unlinkProjectComplianceViolationIssue(input: $input) {
    object: violation {
      id status createdAt webUrl
      project { id name fullPath webUrl }
      complianceControl { id name controlType externalControlName complianceRequirement { id name framework { id name } } }
      auditEvent { id eventName createdAt targetType targetDetails author { username } }
      issues { nodes { id iid title state webUrl reference(full: true) } pageInfo { hasNextPage } }
    }
    errors
  }
}`
)

// The labels the violation actions report their errors under.
const (
	opViolationList   = "list_compliance_violations"
	opViolationGet    = "get_compliance_violation"
	opViolationUpdate = "update_compliance_violation"
	opIssueLink       = "link_compliance_violation_issue"
	opIssueUnlink     = "unlink_compliance_violation_issue"
)

// gidViolation is the model name of the global ID of a violation.
const gidViolation = "ComplianceManagement::Projects::ComplianceViolation"

// objectViolation is what the violation writes return, in a reader's words.
const objectViolation = "compliance violation"

// What a caller can check when a violation action is refused or answers
// nothing.
const (
	needsViolations    = "reading compliance violations needs " + reportReaders + " in the group, and an Ultimate license"
	hintViolation      = "verify violation_id is the numeric ID of a violation (from compliance.violation_list). GitLab answers none for an ID that does not exist and for one the token may not read, which needs " + reportReaders + " in the project or its group"
	hintViolationWrite = "changing a compliance violation needs the Owner or Security Manager role in the project or its group. Verify violation_id with compliance.violation_list"
	hintViolationIssue = hintViolationWrite + ", and that issue_iid is an issue of project_path the token can read. compliance.violation_get lists the issues a violation has: GitLab refuses to link one that is there and to unlink one that is not"
)

// ListViolationsInput selects a page of the violations of a group.
type ListViolationsInput struct {
	GroupPath     string   `json:"group_path"               jsonschema:"Full path of a group. The violations of its projects and of its subgroups' projects are listed,required"`
	ProjectID     *int64   `json:"project_id,omitempty"     jsonschema:"Only the violations of the project with this numeric ID"`
	ControlID     *int64   `json:"control_id,omitempty"     jsonschema:"Only the violations of the control with this numeric ID (from compliance.framework_get)"`
	Status        []string `json:"status,omitempty"         jsonschema:"Only violations in one of these states: DETECTED (as GitLab records it), IN_REVIEW, RESOLVED or DISMISSED"`
	CreatedAfter  string   `json:"created_after,omitempty"  jsonschema:"Only violations detected on this date or later, as YYYY-MM-DD"`
	CreatedBefore string   `json:"created_before,omitempty" jsonschema:"Only violations detected on this date or earlier, as YYYY-MM-DD"`
	toolutil.GraphQLCursorPaginationInput
}

// GetViolationInput names one violation and a page of its notes.
type GetViolationInput struct {
	ViolationID int64  `json:"violation_id"           jsonschema:"Numeric ID of the violation (from compliance.violation_list),required"`
	NotesFilter string `json:"notes_filter,omitempty" jsonschema:"Which notes to list: ALL_NOTES (GitLab's default), ONLY_COMMENTS for what people wrote, or ONLY_ACTIVITY for the system notes that record changes"`
	toolutil.GraphQLCursorPaginationInput
}

// UpdateViolationInput holds the new state of a violation.
type UpdateViolationInput struct {
	ViolationID int64  `json:"violation_id" jsonschema:"Numeric ID of the violation (from compliance.violation_list),required"`
	Status      string `json:"status"       jsonschema:"State to give the violation: DETECTED (as GitLab records it), IN_REVIEW, RESOLVED or DISMISSED,required"`
}

// ViolationIssueInput names a violation and an issue to link to it or to
// unlink from it.
type ViolationIssueInput struct {
	ViolationID int64  `json:"violation_id" jsonschema:"Numeric ID of the violation (from compliance.violation_list),required"`
	ProjectPath string `json:"project_path" jsonschema:"Full path of the project the issue belongs to (namespace/project), which may be another one than the violation's,required"`
	IssueIID    int64  `json:"issue_iid"    jsonschema:"Project-scoped number of the issue (the # number),required"`
}

// ControlRef names a control, with the requirement and the framework it is
// part of.
type ControlRef struct {
	ID                  int64           `json:"id"`
	Name                string          `json:"name"                            jsonschema:"Name of the predefined control, or external_control"`
	ControlType         string          `json:"control_type"`
	ExternalControlName string          `json:"external_control_name,omitempty"`
	Requirement         *RequirementRef `json:"requirement,omitempty"           jsonschema:"Requirement the control checks"`
	Framework           *FrameworkRef   `json:"framework,omitempty"             jsonschema:"Framework the requirement is part of"`
}

// ViolationEvent is the audit event a violation was raised from.
type ViolationEvent struct {
	GID            string `json:"gid"                       jsonschema:"GraphQL global ID of the audit event"`
	Name           string `json:"name,omitempty"            jsonschema:"Type of the event, such as project_setting_updated. Absent for the action of an AI agent, of which GitLab says no more than the session"`
	CreatedAt      string `json:"created_at"`
	AuthorUsername string `json:"author_username,omitempty"`
	TargetType     string `json:"target_type,omitempty"     jsonschema:"What the event changed"`
	TargetID       string `json:"target_id,omitempty"`
	TargetDetails  string `json:"target_details,omitempty"  jsonschema:"Name of what the event changed"`
	EntityType     string `json:"entity_type,omitempty"     jsonschema:"Whether the event was recorded in a project or a group"`
	EntityID       string `json:"entity_id,omitempty"`
	EntityPath     string `json:"entity_path,omitempty"`
	IPAddress      string `json:"ip_address,omitempty"`
	Details        string `json:"details,omitempty"         jsonschema:"What the event recorded, as the JSON text GitLab stores"`
}

// Violation is one change that broke a control of a framework.
type Violation struct {
	ID         int64          `json:"id"                jsonschema:"Numeric ID of the violation"`
	GID        string         `json:"gid"               jsonschema:"GraphQL global ID of the violation"`
	Status     string         `json:"status"            jsonschema:"DETECTED, IN_REVIEW, RESOLVED or DISMISSED"`
	CreatedAt  string         `json:"created_at"        jsonschema:"When GitLab detected the violation"`
	WebURL     string         `json:"web_url,omitempty"`
	Project    ProjectRef     `json:"project"`
	Control    ControlRef     `json:"control"`
	AuditEvent ViolationEvent `json:"audit_event"       jsonschema:"Change that broke the control. compliance.violation_get returns its details, target ID, address and where it was recorded"`
}

// ViolationIssue is an issue linked to a violation.
type ViolationIssue struct {
	ID        int64  `json:"id"`
	IID       int64  `json:"iid"`
	Title     string `json:"title"`
	State     string `json:"state"`
	Reference string `json:"reference" jsonschema:"Full reference of the issue, with the path of its project"`
	WebURL    string `json:"web_url"`
}

// ViolationNote is a comment on a violation, or GitLab's record of a change
// made to it.
type ViolationNote struct {
	ID             int64  `json:"id"`
	Body           string `json:"body"`
	System         bool   `json:"system"                    jsonschema:"Whether GitLab wrote the note to record a change"`
	Internal       bool   `json:"internal"`
	AuthorUsername string `json:"author_username,omitempty"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at,omitempty"`
	LastEditedAt   string `json:"last_edited_at,omitempty"`
	LastEditedBy   string `json:"last_edited_by,omitempty" jsonschema:"Username of who last edited the note"`
	DiscussionID   string `json:"discussion_id,omitempty" jsonschema:"GraphQL global ID of the thread the note is in, the same for every note of one thread"`
	Resolvable     bool   `json:"resolvable,omitempty"`
	Resolved       bool   `json:"resolved,omitempty"`
	ResolvedAt     string `json:"resolved_at,omitempty"`
	ResolvedBy     string `json:"resolved_by,omitempty" jsonschema:"Username of who resolved the thread"`
	URL            string `json:"url,omitempty"`
}

// ListViolationsOutput is a page of violations.
type ListViolationsOutput struct {
	toolutil.HintableOutput
	Violations []Violation                      `json:"violations"`
	Pagination toolutil.GraphQLPaginationOutput `json:"pagination"`

	// partial is GitLab's account of a page it answered in part, empty for a
	// page answered whole, and the formatter's to name.
	partial string
}

// LinkedIssues is the issues of a violation, as its read and its writes
// publish them.
type LinkedIssues struct {
	Issues     []ViolationIssue `json:"issues,omitempty"      jsonschema:"Issues linked to the violation"`
	MoreIssues bool             `json:"more_issues,omitempty" jsonschema:"Whether the violation has more issues than the 100 GitLab answers"`
}

// GetViolationOutput is one violation with its issues and a page of its notes.
type GetViolationOutput struct {
	toolutil.HintableOutput
	Violation
	LinkedIssues
	Notes           []ViolationNote                  `json:"notes"            jsonschema:"Comments and records of the changes made to the violation, a page of them"`
	NotesPagination toolutil.GraphQLPaginationOutput `json:"notes_pagination"`

	// partial is GitLab's account of what it answered null in the violation.
	partial string
}

// ViolationWriteOutput is a violation after a write, with its issues.
type ViolationWriteOutput struct {
	toolutil.HintableOutput
	Violation
	LinkedIssues
	Warnings []string `json:"warnings,omitempty" jsonschema:"What GitLab said beside the write, or does not show of the violation"`
}

// gqlAuthor is a user read for its username, null for one GitLab does not
// know or show.
type gqlAuthor struct {
	Username string `json:"username"`
}

// username is the username of a user, or nothing for none.
func (a *gqlAuthor) username() string {
	if a == nil {
		return ""
	}
	return a.Username
}

// gqlControlRef is a control as the reports name it, with the requirement and
// the framework it is part of.
type gqlControlRef struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	ControlType         string `json:"controlType"`
	ExternalControlName string `json:"externalControlName"`
	Requirement         *struct {
		gqlNamed
		Framework *gqlNamed `json:"framework"`
	} `json:"complianceRequirement"`
}

// output converts a control with whatever of its place GitLab answered.
func (c gqlControlRef) output() ControlRef {
	out := ControlRef{ID: gidNumber(c.ID), Name: c.Name, ControlType: c.ControlType, ExternalControlName: c.ExternalControlName}
	if c.Requirement == nil {
		return out
	}
	out.Requirement = new(c.Requirement.requirement())
	if c.Requirement.Framework != nil {
		out.Framework = new(c.Requirement.Framework.framework())
	}
	return out
}

// gqlEvent is the audit event of a violation as every document of the package
// selects it.
type gqlEvent struct {
	ID            string     `json:"id"`
	EventName     string     `json:"eventName"`
	CreatedAt     string     `json:"createdAt"`
	TargetType    string     `json:"targetType"`
	TargetDetails string     `json:"targetDetails"`
	Author        *gqlAuthor `json:"author"`
}

// gqlEventDetail is an audit event as the read of one violation selects it.
type gqlEventDetail struct {
	gqlEvent
	Details    string `json:"details"`
	TargetID   string `json:"targetId"`
	EntityType string `json:"entityType"`
	EntityID   string `json:"entityId"`
	EntityPath string `json:"entityPath"`
	IPAddress  string `json:"ipAddress"`
}

// output converts an audit event.
func (e gqlEvent) output() ViolationEvent {
	return ViolationEvent{
		GID:            e.ID,
		Name:           e.EventName,
		CreatedAt:      e.CreatedAt,
		AuthorUsername: e.Author.username(),
		TargetType:     e.TargetType,
		TargetDetails:  e.TargetDetails,
	}
}

// output converts an audit event read whole.
func (e gqlEventDetail) output() ViolationEvent {
	out := e.gqlEvent.output()
	out.Details, out.TargetID = e.Details, e.TargetID
	out.EntityType, out.EntityID, out.EntityPath = e.EntityType, e.EntityID, e.EntityPath
	out.IPAddress = e.IPAddress
	return out
}

// gqlViolation is a violation as every document of the package selects it,
// but for its audit event.
type gqlViolation struct {
	ID        string        `json:"id"`
	Status    string        `json:"status"`
	CreatedAt string        `json:"createdAt"`
	WebURL    string        `json:"webUrl"`
	Project   gqlProjectRef `json:"project"`
	Control   gqlControlRef `json:"complianceControl"`
}

// gqlViolationRow is a violation as the list selects it.
type gqlViolationRow struct {
	gqlViolation
	AuditEvent gqlEvent `json:"auditEvent"`
}

// gqlIssue is an issue linked to a violation.
type gqlIssue struct {
	ID        string `json:"id"`
	IID       string `json:"iid"`
	Title     string `json:"title"`
	State     string `json:"state"`
	WebURL    string `json:"webUrl"`
	Reference string `json:"reference"`
}

// gqlIssues is the first page of the issues of a violation, null when GitLab
// does not show them.
type gqlIssues struct {
	Nodes    []*gqlIssue `json:"nodes"`
	PageInfo struct {
		HasNextPage bool `json:"hasNextPage"`
	} `json:"pageInfo"`
}

// gqlNote is a note of a violation.
type gqlNote struct {
	ID           string     `json:"id"`
	Body         string     `json:"body"`
	System       bool       `json:"system"`
	Internal     bool       `json:"internal"`
	CreatedAt    string     `json:"createdAt"`
	UpdatedAt    string     `json:"updatedAt"`
	LastEditedAt string     `json:"lastEditedAt"`
	URL          string     `json:"url"`
	Author       *gqlAuthor `json:"author"`
	LastEditedBy *gqlAuthor `json:"lastEditedBy"`
	Resolvable   bool       `json:"resolvable"`
	Resolved     bool       `json:"resolved"`
	ResolvedAt   string     `json:"resolvedAt"`
	ResolvedBy   *gqlAuthor `json:"resolvedBy"`
	Discussion   struct {
		ID string `json:"id"`
	} `json:"discussion"`
}

// gqlViolationWritten is a violation as the mutations return it.
type gqlViolationWritten struct {
	gqlViolationRow
	Issues *gqlIssues `json:"issues"`
}

// gqlViolationDetail is a violation as [queryGetViolation] selects it.
type gqlViolationDetail struct {
	gqlViolation
	AuditEvent gqlEventDetail `json:"auditEvent"`
	Issues     *gqlIssues     `json:"issues"`
	Notes      *page[gqlNote] `json:"notes"`
}

// violationData is the data of the read of one violation.
type violationData struct {
	Violation *gqlViolationDetail `json:"projectComplianceViolation"`
}

// violation converts a violation with its audit event.
func (v gqlViolation) violation(event ViolationEvent) Violation {
	return Violation{
		ID:         gidNumber(v.ID),
		GID:        v.ID,
		Status:     v.Status,
		CreatedAt:  v.CreatedAt,
		WebURL:     v.WebURL,
		Project:    v.Project.output(),
		Control:    v.Control.output(),
		AuditEvent: event,
	}
}

// output converts a violation as the list and the writes read it.
func (v gqlViolationRow) output() Violation {
	return v.violation(v.AuditEvent.output())
}

// output converts an issue.
func (i gqlIssue) output() ViolationIssue {
	iid, _ := strconv.ParseInt(i.IID, 10, 64) // GitLab writes the number as text
	return ViolationIssue{ID: gidNumber(i.ID), IID: iid, Title: i.Title, State: i.State, Reference: i.Reference, WebURL: i.WebURL}
}

// output converts a note.
func (n gqlNote) output() ViolationNote {
	return ViolationNote{
		ID:             gidNumber(n.ID),
		Body:           n.Body,
		System:         n.System,
		Internal:       n.Internal,
		AuthorUsername: n.Author.username(),
		CreatedAt:      n.CreatedAt,
		UpdatedAt:      n.UpdatedAt,
		LastEditedAt:   n.LastEditedAt,
		LastEditedBy:   n.LastEditedBy.username(),
		DiscussionID:   n.Discussion.ID,
		Resolvable:     n.Resolvable,
		Resolved:       n.Resolved,
		ResolvedAt:     n.ResolvedAt,
		ResolvedBy:     n.ResolvedBy.username(),
		URL:            n.URL,
	}
}

// output converts the issues of a violation, with how many GitLab answered
// null, the whole list counting as one.
func (i *gqlIssues) output() (issues LinkedIssues, nulled int) {
	if i == nil {
		return LinkedIssues{}, 1
	}
	return LinkedIssues{Issues: toolutil.NestedNodes(i.Nodes, gqlIssue.output), MoreIssues: i.PageInfo.HasNextPage}, toolutil.HiddenNodes(i.Nodes)
}

// ListViolations returns a page of the violations of the projects of a group,
// the last detected first.
func ListViolations(ctx context.Context, client *gitlabclient.Client, input ListViolationsInput) (ListViolationsOutput, error) {
	path, err := requirePath("group_path", input.GroupPath)
	if err != nil {
		return ListViolationsOutput{}, err
	}
	filters := map[string]any{}
	if invalid := setIDs(filters,
		idFilter{"project_id", "projectId", gidProject, input.ProjectID},
		idFilter{"control_id", "controlId", gidControl, input.ControlID}); invalid != nil {
		return ListViolationsOutput{}, invalid
	}
	if input.Status != nil {
		filters["status"] = input.Status
	}
	for _, date := range []struct{ param, name, value string }{
		{"created_after", "createdAfter", input.CreatedAfter}, {"created_before", "createdBefore", input.CreatedBefore},
	} {
		day, invalid := toolutil.ParseDateFieldString(date.param, date.value)
		if invalid != nil {
			return ListViolationsOutput{}, invalid
		}
		if day != nil {
			filters[date.name] = *day
		}
	}
	got, err := readReport(ctx, client, report{
		op: opViolationList, document: queryListViolations, vars: reportVars(path, filters),
		what: "the compliance violations", hint: hintGroup, needs: needsViolations,
	}, input.GraphQLCursorPaginationInput, gqlViolationRow.output)
	if err != nil {
		return ListViolationsOutput{}, err
	}
	return ListViolationsOutput{Violations: got.items, Pagination: got.pagination, partial: got.partial}, nil
}

// GetViolation returns one violation with the audit event it was raised from,
// its issues and a page of its notes.
func GetViolation(ctx context.Context, client *gitlabclient.Client, input GetViolationInput) (GetViolationOutput, error) {
	if input.ViolationID <= 0 {
		return GetViolationOutput{}, toolutil.ErrRequiredInt64(opViolationGet, "violation_id")
	}
	vars, err := input.Variables(queryGetViolation)
	if err != nil {
		return GetViolationOutput{}, fmt.Errorf("%s: %w", opViolationGet, err)
	}
	vars["id"] = toolutil.FormatGID(gidViolation, input.ViolationID)
	setText(vars, "filter", input.NotesFilter)
	data, said, err := read[violationData](ctx, client, opViolationGet, queryGetViolation, vars)
	if err != nil {
		return GetViolationOutput{}, err
	}
	if data.Violation == nil {
		return GetViolationOutput{}, missing(opViolationGet, hintViolation, said)
	}
	issues, nulled := data.Violation.Issues.output()
	out := GetViolationOutput{Violation: data.Violation.violation(data.Violation.AuditEvent.output()), LinkedIssues: issues, Notes: []ViolationNote{}}
	if data.Violation.Notes == nil {
		nulled++
	} else {
		out.Notes, _ = toolutil.NodesAnswered(data.Violation.Notes.Nodes, gqlNote.output)
		out.NotesPagination = toolutil.PageInfoToOutput(data.Violation.Notes.PageInfo)
		nulled += toolutil.HiddenNodes(data.Violation.Notes.Nodes)
	}
	// The violation itself was answered, so the page is never empty and
	// GraphQLPartialPage has no error to return.
	out.partial, _ = toolutil.GraphQLPartialPage(opViolationGet, said, 1, nulled)
	return out, nil
}

// UpdateViolation changes the state of a violation. Any state can follow any
// other, so nothing is lost.
func UpdateViolation(ctx context.Context, client *gitlabclient.Client, input UpdateViolationInput) (ViolationWriteOutput, error) {
	if input.ViolationID <= 0 {
		return ViolationWriteOutput{}, toolutil.ErrRequiredInt64(opViolationUpdate, "violation_id")
	}
	status, err := requirePath("status", input.Status)
	if err != nil {
		return ViolationWriteOutput{}, err
	}
	return writeViolation(ctx, client, opViolationUpdate, hintViolationWrite, mutationUpdateViolation,
		map[string]any{"id": toolutil.FormatGID(gidViolation, input.ViolationID), "status": status})
}

// LinkViolationIssue links an issue to a violation.
func LinkViolationIssue(ctx context.Context, client *gitlabclient.Client, input ViolationIssueInput) (ViolationWriteOutput, error) {
	fields, err := violationIssue(opIssueLink, input)
	if err != nil {
		return ViolationWriteOutput{}, err
	}
	return writeViolation(ctx, client, opIssueLink, hintViolationIssue, mutationLinkViolationIssue, fields)
}

// UnlinkViolationIssue takes an issue off a violation. The issue itself is not
// touched.
func UnlinkViolationIssue(ctx context.Context, client *gitlabclient.Client, input ViolationIssueInput) (ViolationWriteOutput, error) {
	fields, err := violationIssue(opIssueUnlink, input)
	if err != nil {
		return ViolationWriteOutput{}, err
	}
	return writeViolation(ctx, client, opIssueUnlink, hintViolationIssue, mutationUnlinkViolationIssue, fields)
}

// violationIssue is the input of either write of a violation's issues.
func violationIssue(op string, input ViolationIssueInput) (map[string]any, error) {
	if input.ViolationID <= 0 {
		return nil, toolutil.ErrRequiredInt64(op, "violation_id")
	}
	path, err := requirePath("project_path", input.ProjectPath)
	if err != nil {
		return nil, err
	}
	if input.IssueIID <= 0 {
		return nil, toolutil.ErrRequiredInt64(op, "issue_iid")
	}
	return map[string]any{
		"violationId": toolutil.FormatGID(gidViolation, input.ViolationID),
		"projectPath": path,
		"issueIid":    strconv.FormatInt(input.IssueIID, 10),
	}, nil
}

// writeViolation sends a write of a violation and converts the violation it
// returns.
func writeViolation(ctx context.Context, client *gitlabclient.Client, op, hint, document string, input map[string]any) (ViolationWriteOutput, error) {
	written, said, err := write[gqlViolationWritten](ctx, client, op, objectViolation, hint, document, input)
	if err != nil {
		return ViolationWriteOutput{}, err
	}
	issues, nulled := written.Issues.output()
	out := ViolationWriteOutput{Violation: written.output(), LinkedIssues: issues, Warnings: saidBeside(op, "violation", said)}
	if nulled > 0 {
		out.Warnings = append(out.Warnings, "GitLab does not show this credential every issue linked to the violation, so the ones listed may not be all it has")
	}
	return out, nil
}
