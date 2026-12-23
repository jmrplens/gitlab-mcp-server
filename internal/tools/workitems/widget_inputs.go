// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// widget_inputs.go holds the inputs of a work item's creation and update that
// client-go has no field for, and the request option that adds each one a
// call gives to the mutation client-go builds.

package workitems

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// CreateWidgetInputs are the inputs of a creation client-go has no field for.
type CreateWidgetInputs struct {
	toolutil.WorkItemContentInputs
	TriageInputs
	Development          *DevelopmentInput          `json:"development,omitempty" jsonschema:"Merge requests to link to the new work item. Needs GitLab 19.2 or later"`
	DiscussionsToResolve *DiscussionsToResolveInput `json:"discussions_to_resolve,omitempty" jsonschema:"Threads of a merge request to resolve in favor of the new work item, which records them. Needs GitLab 17.8 or later"`
	VulnerabilityID      int64                      `json:"vulnerability_id,omitempty" tier:"ultimate" jsonschema:"Numeric ID of the vulnerability the new work item is about, which links the two. GitLab creates the item first, so a link it refuses leaves the item created and the call answers an error that says so. Needs GitLab 17.9 or later"`
}

// UpdateWidgetInputs are the inputs of an update client-go has no field for.
type UpdateWidgetInputs struct {
	toolutil.WorkItemContentInputs
	toolutil.WorkItemActivityInputs
	TriageInputs
	Confidential             *bool          `json:"confidential,omitempty" jsonschema:"Whether the work item is confidential. Ignored without an error when the token's user may not edit the item's metadata"`
	CRMContactsOperationMode string         `json:"crm_contacts_operation_mode,omitempty" jsonschema:"What crm_contact_ids does to the current contacts: REPLACE (the default), APPEND to add the ones named or REMOVE to take them away. Refused without crm_contact_ids. Needs GitLab 17.3 or later"`
	Progress                 *ProgressInput `json:"progress,omitempty" tier:"ultimate" jsonschema:"Progress of an objective or a key result. Ignored without an error when the token's user may not edit the item's metadata"`
	VerificationStatus       string         `json:"verification_status,omitempty" tier:"ultimate" jsonschema:"Verification status of a requirement: PASSED or FAILED. Ignored without an error when the token's user may not record a test report. Needs GitLab 17.10 or later"`
}

// TriageInputs are the inputs of the plan and the urgency of a work item,
// which a creation and an update both take and an epic has no widget for.
type TriageInputs struct {
	AgentPlan        *AgentPlan `json:"agent_plan,omitempty" tier:"premium" jsonschema:"Plan an agent wrote for an issue or a task, and how ready it is to be carried out. Ignored without an error when the token's user may not edit it. Needs GitLab 19.0 or later"`
	Severity         string     `json:"severity,omitempty" jsonschema:"Severity of an incident: CRITICAL, HIGH, MEDIUM, LOW or UNKNOWN. Ignored without an error when the token's user may not edit the item's metadata. Needs GitLab 19.6 or later"`
	EscalationStatus string     `json:"escalation_status,omitempty" jsonschema:"Escalation status of an incident: TRIGGERED, ACKNOWLEDGED, RESOLVED or IGNORED. Ignored without an error when the token's user may not change it. Needs GitLab 19.7 or later"`
}

// AgentPlan is the plan of a work item. A key left out is not sent, and an
// empty one is: GitLab reads it as the removal of what it names.
type AgentPlan struct {
	Content                *string `json:"content,omitempty" jsonschema:"Plan in Markdown. An empty string removes it. A changed plan loses the score of the one before, unless a new one comes with it"`
	ReadinessScore         *int64  `json:"readiness_score,omitempty" jsonschema:"How ready the plan is, from 0 to 100. Sent without readiness_score_feedback it drops the feedback there was. Needs GitLab 19.3 or later with the workplan feature flag"`
	ReadinessScoreFeedback *string `json:"readiness_score_feedback,omitempty" jsonschema:"Why the plan has that score, in Markdown. Needs GitLab 19.4 or later with the workplan feature flag"`
}

// DevelopmentInput names merge requests to link to a new work item.
type DevelopmentInput struct {
	MergeRequestIDs []int64 `json:"merge_request_ids" jsonschema:"Global numeric IDs of the merge requests, not their IIDs. At most 100. GitLab ignores an ID it does not know and a link it cannot save, with no error,required"`
	LinkType        string  `json:"link_type,omitempty" jsonschema:"RELATED (the default), or CLOSES for merge requests that close the work item when they merge"`
}

// DiscussionsToResolveInput names the threads a new work item resolves.
type DiscussionsToResolveInput struct {
	MergeRequestID int64  `json:"merge_request_id" jsonschema:"Global numeric ID of the merge request the threads are in, not its IID,required"`
	DiscussionID   string `json:"discussion_id,omitempty" jsonschema:"ID of the one thread to resolve. Without it every unresolved thread of the merge request is resolved"`
}

// ProgressInput is where an objective or a key result stands between two
// values.
type ProgressInput struct {
	CurrentValue *int64 `json:"current_value" jsonschema:"Value reached, 0 included,required"`
	StartValue   *int64 `json:"start_value,omitempty" jsonschema:"Value that counts as 0 percent. Keeps the current one when left out"`
	EndValue     *int64 `json:"end_value,omitempty" jsonschema:"Value that counts as 100 percent, other than start_value. Keeps the current one when left out"`
}

const (
	// contactsReplace is the mode in which crm_contact_ids is the whole list,
	// which is GitLab's default and the one an empty list has a meaning in.
	contactsReplace = "REPLACE"
	// contactsRemove is the mode that takes away the contacts named.
	contactsRemove = "REMOVE"
)

// contactsToSend is the contact list as GitLab has to receive it for the mode
// to do what it says. GitLab compares the list with the contacts of the item
// before it reads the mode, and changes nothing when the two are equal
// (set_contacts in app/services/work_items/callbacks/crm_contacts.rb, 17.3 to
// 19.7), so a REMOVE naming every contact the item has would answer a success
// and remove none. One of them is sent twice: an item holds a contact once, so
// the lists are never equal, and GitLab drops the repetition before it removes
// anything.
func contactsToSend(mode string, contacts []int64) []int64 {
	if mode != contactsRemove || len(contacts) == 0 {
		return contacts
	}
	return slices.Concat(contacts, contacts[:1])
}

// unlinkedCreation describes a failed creation that named a vulnerability,
// and is nil for one GitLab refused before it saved the item. GitLab saves
// the item, then links it: a link it refuses is answered with the item beside
// the error, and a user who may not link one with a server error that leaves
// the item out (VulnerabilityIssueLinks::CreateService raises), so a caller
// told only of the failure would create the item twice.
//
// The errors of the mutation are the link's once there is an item, since the
// ones of the creation come without it. An error beside the data is about a
// field of the answer instead, so it says nothing of the link, and client-go
// reports it in place of the mutation's when GitLab answers both.
func unlinkedCreation(capture *gitlabclient.ResponseCapture, err error) error {
	var answer struct {
		Data struct {
			WorkItemCreate struct {
				WorkItem *struct {
					IID    string `json:"iid"`
					WebURL string `json:"webUrl"`
				} `json:"workItem"`
				Errors []string `json:"errors"`
			} `json:"workItemCreate"`
		} `json:"data"`
	}
	// A body that is not JSON names no work item, and the error the caller
	// gets is the one client-go made of it.
	if decodeErr := capture.Decode(&answer); decodeErr == nil && answer.Data.WorkItemCreate.WorkItem != nil {
		created := answer.Data.WorkItemCreate.WorkItem
		hint := fmt.Sprintf("the work item was created with IID %s (%s), and GitLab answered an error beside it. Do not create it again: read it with "+
			actionWorkItemGet, created.IID, created.WebURL)
		if refusals := answer.Data.WorkItemCreate.Errors; len(refusals) > 0 {
			hint = fmt.Sprintf("the work item was created with IID %s (%s), and its link to the vulnerability failed: %s. Do not create it again: solve that and link it with vulnerability.issue_link_create",
				created.IID, created.WebURL, strings.Join(refusals, "; "))
		}
		return toolutil.WrapErrWithHint("create_work_item", err, hint)
	}
	if toolutil.IsHTTPStatus(err, http.StatusInternalServerError) {
		return toolutil.WrapErrWithHint("create_work_item", err,
			"the work item may exist without its link to the vulnerability, since GitLab saves it first and answers this way when the user may not link the two. Look for it with "+
				actionWorkItemList+" before creating it again, and link it with vulnerability.issue_link_create")
	}
	return nil
}

// createWidgetOption is the request option that adds the inputs client-go has
// no field for to a creation, nil when the call gives none.
func createWidgetOption(input CreateInput) (gl.RequestOptionFunc, error) {
	params := toolutil.UnmodeledParams{}
	if err := input.AddContentTo(params, input.StartDate != "" || input.DueDate != ""); err != nil {
		return nil, err
	}
	if err := input.addTriageTo(params); err != nil {
		return nil, err
	}
	if development := input.Development; development != nil {
		if len(development.MergeRequestIDs) == 0 {
			return nil, errors.New("development.merge_request_ids needs the numeric ID of at least one merge request to link")
		}
		if err := toolutil.CheckWorkItemIDList("development.merge_request_ids", development.MergeRequestIDs); err != nil {
			return nil, err
		}
		params["developmentWidget[mergeRequestIds]"] = toolutil.FormatGIDs("MergeRequest", development.MergeRequestIDs)
		params["developmentWidget[linkType]"] = development.LinkType
	}
	if threads := input.DiscussionsToResolve; threads != nil {
		if threads.MergeRequestID <= 0 {
			return nil, fmt.Errorf("discussions_to_resolve.merge_request_id must be the numeric ID of the merge request the threads are in, got %d", threads.MergeRequestID)
		}
		params["discussionsToResolve[noteableId]"] = toolutil.FormatGID("MergeRequest", threads.MergeRequestID)
		params["discussionsToResolve[discussionId]"] = threads.DiscussionID
	}
	if input.VulnerabilityID < 0 {
		return nil, fmt.Errorf("vulnerability_id must be the numeric ID of a vulnerability, got %d", input.VulnerabilityID)
	}
	if input.VulnerabilityID > 0 {
		params["vulnerabilityId"] = toolutil.FormatGID("Vulnerability", input.VulnerabilityID)
	}
	return toolutil.SendWorkItemInput(params), nil
}

// updateWidgetOption is [createWidgetOption] for an update.
func updateWidgetOption(input UpdateInput) (gl.RequestOptionFunc, error) {
	params := toolutil.UnmodeledParams{
		"confidential":                                 input.Confidential,
		"crmContactsWidget[operationMode]":             input.CRMContactsOperationMode,
		"verificationStatusWidget[verificationStatus]": input.VerificationStatus,
	}
	if err := input.AddContentTo(params, input.StartDate != nil || input.DueDate != nil); err != nil {
		return nil, err
	}
	if err := input.AddActivityTo(params); err != nil {
		return nil, err
	}
	if err := input.addTriageTo(params); err != nil {
		return nil, err
	}
	if err := checkContactsMode(input.CRMContactsOperationMode, input.CRMContactIDs); err != nil {
		return nil, err
	}
	if progress := input.Progress; progress != nil {
		if progress.CurrentValue == nil {
			return nil, errors.New("progress.current_value is required: send the value reached, 0 included")
		}
		params["progressWidget[currentValue]"] = progress.CurrentValue
		params["progressWidget[startValue]"] = progress.StartValue
		params["progressWidget[endValue]"] = progress.EndValue
	}
	return toolutil.SendWorkItemInput(params), nil
}

// checkContactsMode refuses a mode with no contacts to apply it to. An empty
// list says to remove every contact, which only replacing the list does: with
// the other two GitLab changes nothing and answers a success.
func checkContactsMode(mode string, contacts []int64) error {
	if mode == "" {
		return nil
	}
	if contacts == nil {
		return errors.New("crm_contacts_operation_mode needs the contacts in crm_contact_ids: send both, or neither")
	}
	if clearsList(contacts) && mode != contactsReplace {
		return fmt.Errorf("an empty crm_contact_ids removes every contact only with REPLACE: name the contacts to %s", mode)
	}
	return nil
}

// addTriageTo puts the inputs among the params of the mutation, refusing a
// plan with nothing in it.
func (in TriageInputs) addTriageTo(params toolutil.UnmodeledParams) error {
	if plan := in.AgentPlan; plan != nil {
		if *plan == (AgentPlan{}) {
			return errors.New("agent_plan needs content, readiness_score or readiness_score_feedback: send an empty content to remove the plan")
		}
		params["agentPlanWidget[content]"] = plan.Content
		params["agentPlanWidget[readinessScore]"] = plan.ReadinessScore
		params["agentPlanWidget[readinessScoreFeedback]"] = plan.ReadinessScoreFeedback
	}
	params["severityWidget[severity]"] = in.Severity
	params["escalationStatusWidget[escalationStatus]"] = in.EscalationStatus
	return nil
}

// triageOverrides are the closed lists and the bounds [TriageInputs] is
// published with.
func triageOverrides() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{
		toolutil.SchemaEnumOverride("severity", "CRITICAL", "HIGH", "LOW", "MEDIUM", "UNKNOWN"),
		toolutil.SchemaEnumOverride("escalation_status", "ACKNOWLEDGED", "IGNORED", "RESOLVED", "TRIGGERED"),
		toolutil.SchemaPropertyOverride("agent_plan.readiness_score", map[string]any{"minimum": 0, "maximum": 100}),
	}
}

// createWidgetOverrides are the closed lists and the bounds
// [CreateWidgetInputs] is published with.
func createWidgetOverrides() []toolutil.InputSchemaOverride {
	return append(triageOverrides(), toolutil.SchemaEnumOverride("development.link_type", "CLOSES", "RELATED"))
}

// updateWidgetOverrides are the closed lists and the bounds
// [UpdateWidgetInputs] is published with.
func updateWidgetOverrides() []toolutil.InputSchemaOverride {
	return append(append(triageOverrides(), toolutil.WorkItemActivityOverrides()...),
		toolutil.SchemaEnumOverride("crm_contacts_operation_mode", "APPEND", "REMOVE", contactsReplace),
		toolutil.SchemaEnumOverride("verification_status", "FAILED", "PASSED"),
	)
}
