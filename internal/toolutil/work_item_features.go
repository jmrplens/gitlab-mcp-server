// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// work_item_features.go holds what a work item's features carry that
// client-go does not read. Each type here is at once what a read selects, what
// the answer is decoded into and what an action publishes, so none of the
// three can drift from the others: graphQLSelection writes the selection out of
// the type. A tier tag on a field inside a feature says that Community
// Edition's schema lacks it as well, and keeps it out of the selection there.

package toolutil

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// WorkItemFeatures are the features of a work item client-go's query leaves
// out, each nil unless the call named it and the item has it.
//
// The other eleven of GitLab's thirty-seven (assignees, color, healthStatus,
// hierarchy, iteration, labels, linkedItems, milestone, startAndDueDate,
// status and weight) are read by client-go and published by the actions
// themselves.
//
// A read selects every field of a feature it names, so the feature needs the
// release its newest field arrived in, and the include input of the actions
// says which one when that is later than 18.9. A field added here can raise it.
type WorkItemFeatures struct {
	AgentPlan          *WorkItemAgentPlanFeature          `json:"agent_plan,omitempty" tier:"premium" jsonschema:"Plan written for an agent, its readiness score and its open questions"`
	AISession          *WorkItemAISessionFeature          `json:"ai_session,omitempty" tier:"premium" jsonschema:"GitLab Duo Agent Platform sessions of the item and the state of the build they made"`
	AwardEmoji         *WorkItemAwardEmojiFeature         `json:"award_emoji,omitempty" jsonschema:"Emoji reactions"`
	CRMContacts        *WorkItemCRMContactsFeature        `json:"crm_contacts,omitempty" jsonschema:"Customer relations contacts"`
	CurrentUserTodos   *WorkItemCurrentUserTodosFeature   `json:"current_user_todos,omitempty" jsonschema:"To-dos the token's user has on the item"`
	CustomFields       *WorkItemCustomFieldsFeature       `json:"custom_fields,omitempty" tier:"premium" jsonschema:"Custom fields and their values"`
	DecisionLog        *WorkItemDecisionLogFeature        `json:"decision_log,omitempty" tier:"premium" jsonschema:"Decisions recorded on the item"`
	Description        *WorkItemDescriptionFeature        `json:"description,omitempty" jsonschema:"Who edited the description last and how many of its tasks are done. The text itself is the item's own description"`
	Designs            *WorkItemDesignsFeature            `json:"designs,omitempty" jsonschema:"Design files"`
	Development        *WorkItemDevelopmentFeature        `json:"development,omitempty" jsonschema:"Merge requests, branches and feature flags tied to the item"`
	EmailParticipants  *WorkItemEmailParticipantsFeature  `json:"email_participants,omitempty" jsonschema:"People outside GitLab who follow the item by email"`
	ErrorTracking      *WorkItemErrorTrackingFeature      `json:"error_tracking,omitempty" jsonschema:"Sentry error the item was opened from"`
	EscalationPolicy   *WorkItemEscalationPolicyFeature   `json:"escalation_policy,omitempty" tier:"premium" jsonschema:"Escalation policy of an incident"`
	EscalationStatus   *WorkItemEscalationStatusFeature   `json:"escalation_status,omitempty" jsonschema:"Escalation status of an incident"`
	LinkedResources    *WorkItemLinkedResourcesFeature    `json:"linked_resources,omitempty" jsonschema:"Resources linked to the item, such as a Zoom meeting"`
	Notes              *WorkItemNotesFeature              `json:"notes,omitempty" jsonschema:"Whether the discussion is locked, and the first comments and system notes"`
	Notifications      *WorkItemNotificationsFeature      `json:"notifications,omitempty" jsonschema:"Whether the token's user gets notifications of the item"`
	Participants       *WorkItemParticipantsFeature       `json:"participants,omitempty" jsonschema:"Users who take part in the item"`
	Progress           *WorkItemProgressFeature           `json:"progress,omitempty" tier:"ultimate" jsonschema:"Progress of an objective or a key result"`
	Requester          *WorkItemRequesterFeature          `json:"requester,omitempty" jsonschema:"Who opened a Service Desk ticket"`
	RequirementLegacy  *WorkItemRequirementLegacyFeature  `json:"requirement_legacy,omitempty" tier:"ultimate" jsonschema:"IID a requirement had before it became a work item"`
	Severity           *WorkItemSeverityFeature           `json:"severity,omitempty" jsonschema:"Severity of an incident"`
	TestReports        *WorkItemTestReportsFeature        `json:"test_reports,omitempty" tier:"ultimate" jsonschema:"Test reports of a requirement"`
	TimeTracking       *WorkItemTimeTrackingFeature       `json:"time_tracking,omitempty" jsonschema:"Time estimate and time spent"`
	VerificationStatus *WorkItemVerificationStatusFeature `json:"verification_status,omitempty" tier:"ultimate" jsonschema:"Verification status of a requirement"`
	Vulnerabilities    *WorkItemVulnerabilitiesFeature    `json:"vulnerabilities,omitempty" tier:"ultimate" jsonschema:"Vulnerabilities tied to the item"`
}

// WorkItemFeaturePage is the first page of a collection a feature holds, which
// is all a read of the item asks for.
type WorkItemFeaturePage[T any] struct {
	Items    []T                     `json:"items" gql:"nodes"`
	PageInfo WorkItemFeaturePageInfo `json:"page_info"`
}

// UnmarshalJSON reads the page, leaving out each entry GitLab answered null,
// which it does for one the credential may not read: decoded in place, it
// would be published as an entry of empty values.
func (p *WorkItemFeaturePage[T]) UnmarshalJSON(data []byte) error {
	var page struct {
		Items    []*T                    `json:"items"`
		PageInfo WorkItemFeaturePageInfo `json:"page_info"`
	}
	if err := json.Unmarshal(data, &page); err != nil {
		return err
	}
	p.Items, _ = NodesAnswered(page.Items, func(item T) T { return item })
	p.PageInfo = page.PageInfo
	return nil
}

// WorkItemFeaturePageInfo says whether the page is the whole collection.
type WorkItemFeaturePageInfo struct {
	HasNextPage bool `json:"has_next_page" jsonschema:"Whether GitLab holds more than the entries shown, which are the first of them"`
}

// WorkItemFeatureNumber is an identifier GitLab sends as a string and an
// action publishes as the number the rest of the API takes: an IID, or the
// number a global ID ends in. A state change GitLab keeps as a note has a
// global ID with no number, so it reads as zero and its key is left out.
type WorkItemFeatureNumber int64

// UnmarshalJSON reads the number out of a global ID or a quoted number.
func (n *WorkItemFeatureNumber) UnmarshalJSON(data []byte) error {
	text := string(bytes.Trim(data, `"`))
	number, err := strconv.ParseInt(text[strings.LastIndex(text, "/")+1:], 10, 64)
	*n = 0
	if err == nil {
		*n = WorkItemFeatureNumber(number)
	}
	return nil
}

// WorkItemFeatureUser is a user a feature names.
type WorkItemFeatureUser struct {
	ID       WorkItemFeatureNumber `json:"id,omitempty"`
	Username string                `json:"username"`
	Name     string                `json:"name"`
	WebURL   string                `json:"web_url,omitempty"`
}

// WorkItemFeatureMergeRequest is a merge request a feature names.
type WorkItemFeatureMergeRequest struct {
	ID        WorkItemFeatureNumber `json:"id,omitempty"`
	IID       WorkItemFeatureNumber `json:"iid,omitempty"`
	Reference string                `json:"reference" gql:"reference(full: true)" jsonschema:"Reference with the project's full path"`
	Title     string                `json:"title"`
	State     string                `json:"state"`
	Draft     bool                  `json:"draft"`
	WebURL    string                `json:"web_url,omitempty"`
}

// WorkItemAgentPlanFeature is the agent plan. It leaves out the renderings of
// the plan and of the feedback in HTML.
type WorkItemAgentPlanFeature struct {
	AIPlanningEnabled      bool                                        `json:"ai_planning_enabled" jsonschema:"Whether planning by an agent is on for the item"`
	HasContent             bool                                        `json:"has_content"`
	Content                string                                      `json:"content,omitempty" jsonschema:"The plan in Markdown"`
	GenerationStatus       string                                      `json:"generation_status,omitempty" jsonschema:"NOT_STARTED, GENERATING, NEEDS_INPUT, COMPLETED, CANCELED or FAILED"`
	LatestWorkflowID       WorkItemFeatureNumber                       `json:"latest_workflow_id,omitempty" jsonschema:"Session that wrote the plan. Left out for a fine-grained token that may not read the user's sessions"`
	OpenQuestionsCount     *int64                                      `json:"open_questions_count,omitempty"`
	Questions              *WorkItemFeaturePage[WorkItemAgentQuestion] `json:"questions,omitempty" gql:"questions(first: 20)"`
	ReadinessScore         *int64                                      `json:"readiness_score,omitempty" jsonschema:"How ready the item is for an agent"`
	ReadinessScoreFeedback string                                      `json:"readiness_score_feedback,omitempty"`
	ReadinessScoreStatus   string                                      `json:"readiness_score_status,omitempty" jsonschema:"NOT_EVALUATED, EVALUATING, EVALUATED, CANCELED or FAILED"`
	SoftwareFactory        *WorkItemSoftwareFactory                    `json:"software_factory,omitempty"`
	UpdatedAt              string                                      `json:"updated_at,omitempty"`
}

// WorkItemAgentQuestion is one question the plan's agent asked.
type WorkItemAgentQuestion struct {
	Answered     bool                  `json:"answered"`
	DiscussionID string                `json:"discussion_id" jsonschema:"Global ID of the thread that asks it"`
	NoteID       WorkItemFeatureNumber `json:"note_id,omitempty"`
}

// WorkItemSoftwareFactory says whether the item is in the software factory.
type WorkItemSoftwareFactory struct {
	CanSend   bool `json:"can_send"`
	InFactory bool `json:"in_factory"`
}

// WorkItemAISessionFeature is what agents do on the item.
type WorkItemAISessionFeature struct {
	AgentPresence            *WorkItemAgentPresence                     `json:"agent_presence,omitempty" jsonschema:"Session an agent is working in now"`
	AgentPresenceStatus      string                                     `json:"agent_presence_status,omitempty"`
	AgentPresenceHumanStatus string                                     `json:"agent_presence_human_status,omitempty"`
	BuildState               string                                     `json:"build_state,omitempty" jsonschema:"DEVELOPING, AWAITING_INPUT, READY_FOR_REVIEW, IN_REVIEW, UPDATING, NEEDS_ATTENTION, MERGED, CANCELED or FAILED"`
	BuildSession             *WorkItemAgentSession                      `json:"build_session,omitempty"`
	BuildMergeRequests       []WorkItemFeatureMergeRequest              `json:"build_merge_requests,omitempty"`
	CanReadDuoWorkflows      bool                                       `json:"can_read_duo_workflows"`
	DuoWorkflows             *WorkItemFeaturePage[WorkItemAgentSession] `json:"duo_workflows,omitempty" gql:"duoWorkflows(first: 20)"`
}

// WorkItemAgentPresence is the session an agent is working in.
type WorkItemAgentPresence struct {
	AgentName      string                `json:"agent_name,omitempty"`
	SessionID      WorkItemFeatureNumber `json:"session_id,omitempty"`
	SessionWebPath string                `json:"session_web_path,omitempty"`
	SourceLink     string                `json:"source_link,omitempty"`
	TriggerSource  string                `json:"trigger_source,omitempty"`
	User           *WorkItemFeatureUser  `json:"user,omitempty"`
}

// WorkItemAgentSession is one session of an agent.
type WorkItemAgentSession struct {
	ID          WorkItemFeatureNumber `json:"id,omitempty"`
	Title       string                `json:"title,omitempty"`
	Goal        string                `json:"goal,omitempty"`
	AgentName   string                `json:"agent_name,omitempty"`
	Status      string                `json:"status,omitempty"`
	HumanStatus string                `json:"human_status"`
	CreatedAt   string                `json:"created_at"`
	UpdatedAt   string                `json:"updated_at"`
	WebURL      string                `json:"web_url,omitempty"`
}

// WorkItemAwardEmojiFeature is the reactions of the item.
type WorkItemAwardEmojiFeature struct {
	Upvotes    int64                                  `json:"upvotes"`
	Downvotes  int64                                  `json:"downvotes"`
	AwardEmoji *WorkItemFeaturePage[WorkItemReaction] `json:"award_emoji,omitempty" gql:"awardEmoji(first: 50)"`
}

// WorkItemReaction is one user's reaction.
type WorkItemReaction struct {
	Name  string               `json:"name"`
	Emoji string               `json:"emoji,omitempty"`
	User  *WorkItemFeatureUser `json:"user,omitempty"`
}

// WorkItemCRMContactsFeature is the contacts of the item.
type WorkItemCRMContactsFeature struct {
	ContactsAvailable bool                                     `json:"contacts_available" jsonschema:"Whether the group has contacts to add"`
	Contacts          *WorkItemFeaturePage[WorkItemCRMContact] `json:"contacts,omitempty" gql:"contacts(first: 50)"`
}

// WorkItemCRMContact is one contact.
type WorkItemCRMContact struct {
	ID           WorkItemFeatureNumber    `json:"id,omitempty"`
	FirstName    string                   `json:"first_name"`
	LastName     string                   `json:"last_name"`
	Email        string                   `json:"email,omitempty"`
	Phone        string                   `json:"phone,omitempty"`
	Description  string                   `json:"description,omitempty"`
	Active       bool                     `json:"active"`
	Organization *WorkItemCRMOrganization `json:"organization,omitempty"`
}

// WorkItemCRMOrganization is the organization a contact belongs to.
type WorkItemCRMOrganization struct {
	ID   WorkItemFeatureNumber `json:"id,omitempty"`
	Name string                `json:"name"`
}

// WorkItemCurrentUserTodosFeature is the caller's to-dos on the item.
type WorkItemCurrentUserTodosFeature struct {
	CurrentUserTodos *WorkItemFeaturePage[WorkItemTodo] `json:"current_user_todos,omitempty" gql:"currentUserTodos(first: 20)"`
}

// WorkItemTodo is one to-do.
type WorkItemTodo struct {
	ID           WorkItemFeatureNumber `json:"id,omitempty"`
	Action       string                `json:"action"`
	State        string                `json:"state" jsonschema:"pending or done"`
	Body         string                `json:"body"`
	CreatedAt    string                `json:"created_at"`
	SnoozedUntil string                `json:"snoozed_until,omitempty"`
}

// WorkItemCustomFieldsFeature is the custom fields of the item.
type WorkItemCustomFieldsFeature struct {
	CustomFieldValues []WorkItemCustomFieldOutput `json:"custom_field_values,omitempty"`
}

// WorkItemCustomFieldOutput is one custom field and the value it has. The
// value is under the key of the field's own type, as the update takes it.
type WorkItemCustomFieldOutput struct {
	CustomField     WorkItemCustomFieldDefinition `json:"custom_field"`
	TextValue       string                        `json:"text_value,omitempty" gql:"... on WorkItemTextFieldValue { text_value: value }"`
	NumberValue     *float64                      `json:"number_value,omitempty" gql:"... on WorkItemNumberFieldValue { number_value: value }"`
	DateValue       string                        `json:"date_value,omitempty" gql:"... on WorkItemDateFieldValue { date_value: value }"`
	SelectedOptions []WorkItemCustomFieldOption   `json:"selected_options,omitempty" gql:"... on WorkItemSelectFieldValue { selected_options: selectedOptions { id value } }"`
}

// WorkItemCustomFieldDefinition is the field a value belongs to.
type WorkItemCustomFieldDefinition struct {
	ID        WorkItemFeatureNumber `json:"id,omitempty"`
	Name      string                `json:"name"`
	FieldType string                `json:"field_type" jsonschema:"TEXT, NUMBER, DATE, SINGLE_SELECT or MULTI_SELECT"`
}

// WorkItemCustomFieldOption is one option of a select field.
type WorkItemCustomFieldOption struct {
	ID    WorkItemFeatureNumber `json:"id,omitempty"`
	Value string                `json:"value"`
}

// WorkItemDecisionLogFeature is the decisions recorded on the item.
type WorkItemDecisionLogFeature struct {
	Decisions *WorkItemFeaturePage[WorkItemDecision] `json:"decisions,omitempty" gql:"decisions(first: 20)"`
}

// WorkItemDecision is one decision. It leaves out the title 19.7 answers,
// which GitLab.com has removed already.
type WorkItemDecision struct {
	ID                  WorkItemFeatureNumber                        `json:"id,omitempty"`
	State               string                                       `json:"state" jsonschema:"ACTIVE, RESOLVED or ARCHIVED"`
	Question            string                                       `json:"question,omitempty"`
	Description         string                                       `json:"description,omitempty"`
	Options             *WorkItemFeaturePage[WorkItemDecisionOption] `json:"options,omitempty" gql:"options(first: 20)"`
	ResolutionRationale string                                       `json:"resolution_rationale,omitempty"`
	Author              *WorkItemFeatureUser                         `json:"author,omitempty"`
	ResolvedBy          *WorkItemFeatureUser                         `json:"resolved_by,omitempty"`
	ResolvedAt          string                                       `json:"resolved_at,omitempty"`
	ArchivedAt          string                                       `json:"archived_at,omitempty"`
	NoteURL             string                                       `json:"note_url,omitempty"`
	SourceLink          string                                       `json:"source_link,omitempty"`
}

// WorkItemDecisionOption is one option a decision chose among.
type WorkItemDecisionOption struct {
	ID          WorkItemFeatureNumber `json:"id,omitempty"`
	Content     string                `json:"content"`
	Description string                `json:"description,omitempty"`
	Recommended bool                  `json:"recommended"`
	Selected    bool                  `json:"selected"`
}

// WorkItemDescriptionFeature is what the description carries beside its text,
// which the item publishes already.
type WorkItemDescriptionFeature struct {
	Edited               bool                          `json:"edited"`
	LastEditedAt         string                        `json:"last_edited_at,omitempty"`
	LastEditedBy         *WorkItemFeatureUser          `json:"last_edited_by,omitempty"`
	TaskCompletionStatus *WorkItemTaskCompletionStatus `json:"task_completion_status,omitempty"`
}

// WorkItemTaskCompletionStatus counts the tasks of the description.
type WorkItemTaskCompletionStatus struct {
	Count          int64 `json:"count"`
	CompletedCount int64 `json:"completed_count"`
}

// WorkItemDesignsFeature is the designs of the item.
type WorkItemDesignsFeature struct {
	DesignCollection *WorkItemDesignCollection `json:"design_collection,omitempty"`
}

// WorkItemDesignCollection is the latest version of each design.
type WorkItemDesignCollection struct {
	CopyState string                               `json:"copy_state,omitempty" jsonschema:"READY, IN_PROGRESS or ERROR, for designs copied from another item"`
	Designs   *WorkItemFeaturePage[WorkItemDesign] `json:"designs,omitempty" gql:"designs(first: 20)"`
}

// WorkItemDesign is one design file.
type WorkItemDesign struct {
	ID          WorkItemFeatureNumber `json:"id,omitempty"`
	Filename    string                `json:"filename"`
	FullPath    string                `json:"full_path"`
	Description string                `json:"description,omitempty"`
	Event       string                `json:"event" jsonschema:"What the latest version did to the file: CREATION, MODIFICATION, DELETION or NONE"`
	Image       string                `json:"image" jsonschema:"URL of the full-size image"`
	NotesCount  int64                 `json:"notes_count"`
	WebURL      string                `json:"web_url"`
}

// WorkItemDevelopmentFeature is the development tied to the item.
type WorkItemDevelopmentFeature struct {
	WillAutoCloseByMergeRequest bool                                              `json:"will_auto_close_by_merge_request" jsonschema:"Whether merging a closing merge request closes the item"`
	ClosingMergeRequestsCount   int64                                             `json:"closing_merge_requests_count"`
	ClosingMergeRequests        *WorkItemFeaturePage[WorkItemClosingMergeRequest] `json:"closing_merge_requests,omitempty" gql:"closingMergeRequests(first: 20)"`
	RelatedMergeRequests        *WorkItemFeaturePage[WorkItemFeatureMergeRequest] `json:"related_merge_requests,omitempty" gql:"relatedMergeRequests(first: 20)"`
	RelatedBranches             *WorkItemFeaturePage[WorkItemRelatedBranch]       `json:"related_branches,omitempty" gql:"relatedBranches(first: 20)" jsonschema:"Branches that name the item and have no merge request. Left out for a fine-grained token that may not read branches"`
	FeatureFlags                *WorkItemFeaturePage[WorkItemFeatureFlag]         `json:"feature_flags,omitempty" gql:"featureFlags(first: 20)" build:"registration"`
}

// WorkItemClosingMergeRequest is a merge request that closes the item.
type WorkItemClosingMergeRequest struct {
	FromMRDescription bool                         `json:"from_mr_description" jsonschema:"Whether a closing pattern in the merge request's description made the link"`
	MergeRequest      *WorkItemFeatureMergeRequest `json:"merge_request,omitempty"`
}

// WorkItemRelatedBranch is a branch that names the item.
type WorkItemRelatedBranch struct {
	Name        string `json:"name"`
	ComparePath string `json:"compare_path,omitempty"`
}

// WorkItemFeatureFlag is a feature flag tied to the item.
type WorkItemFeatureFlag struct {
	ID     WorkItemFeatureNumber `json:"id,omitempty"`
	Name   string                `json:"name"`
	Active bool                  `json:"active"`
	Path   string                `json:"path"`
}

// WorkItemEmailParticipantsFeature is who follows the item by email.
type WorkItemEmailParticipantsFeature struct {
	EmailParticipants *WorkItemFeaturePage[WorkItemEmailParticipant] `json:"email_participants,omitempty" gql:"emailParticipants(first: 50)"`
}

// WorkItemEmailParticipant is one address, obfuscated for a caller who may not
// read external addresses.
type WorkItemEmailParticipant struct {
	Email string `json:"email"`
}

// WorkItemErrorTrackingFeature is the error the item was opened from.
type WorkItemErrorTrackingFeature struct {
	Identifier string                                   `json:"identifier,omitempty" jsonschema:"Sentry issue ID"`
	Status     string                                   `json:"status,omitempty" jsonschema:"What came of asking for the stack trace: SUCCESS, RETRY, NOT_FOUND or ERROR"`
	StackTrace *WorkItemFeaturePage[WorkItemStackFrame] `json:"stack_trace,omitempty" gql:"stackTrace(first: 50)"`
}

// WorkItemStackFrame is one frame of the error's stack trace.
type WorkItemStackFrame struct {
	Filename     string                   `json:"filename,omitempty"`
	AbsolutePath string                   `json:"absolute_path,omitempty"`
	Function     string                   `json:"function,omitempty"`
	LineNumber   *int64                   `json:"line_number,omitempty"`
	ColumnNumber *int64                   `json:"column_number,omitempty"`
	Context      []WorkItemStackFrameLine `json:"context,omitempty"`
}

// WorkItemStackFrameLine is one line of source around a frame.
type WorkItemStackFrameLine struct {
	LineNumber *int64 `json:"line_number,omitempty"`
	Line       string `json:"line,omitempty"`
}

// WorkItemEscalationPolicyFeature is the escalation policy of an incident.
type WorkItemEscalationPolicyFeature struct {
	EscalationPolicy *WorkItemEscalationPolicy `json:"escalation_policy,omitempty"`
}

// WorkItemEscalationPolicy is one escalation policy.
type WorkItemEscalationPolicy struct {
	ID          WorkItemFeatureNumber `json:"id,omitempty"`
	Name        string                `json:"name,omitempty"`
	Description string                `json:"description,omitempty"`
}

// WorkItemEscalationStatusFeature is the escalation status of an incident.
type WorkItemEscalationStatusFeature struct {
	EscalationStatus string `json:"escalation_status,omitempty" jsonschema:"TRIGGERED, ACKNOWLEDGED, RESOLVED or IGNORED"`
}

// WorkItemLinkedResourcesFeature is the resources linked to the item.
type WorkItemLinkedResourcesFeature struct {
	LinkedResources *WorkItemFeaturePage[WorkItemLinkedResource] `json:"linked_resources,omitempty" gql:"linkedResources(first: 50)"`
}

// WorkItemLinkedResource is one resource.
type WorkItemLinkedResource struct {
	URL string `json:"url"`
}

// WorkItemNotesFeature is the discussion of the item.
type WorkItemNotesFeature struct {
	DiscussionLocked bool                               `json:"discussion_locked"`
	Notes            *WorkItemFeaturePage[WorkItemNote] `json:"notes,omitempty" gql:"notes(first: 20)"`
}

// WorkItemNote is one comment or system note.
type WorkItemNote struct {
	ID        WorkItemFeatureNumber `json:"id,omitempty" jsonschema:"Left out for a system note GitLab keeps no number for, such as a label change"`
	Body      string                `json:"body"`
	Author    *WorkItemFeatureUser  `json:"author,omitempty"`
	System    bool                  `json:"system"`
	Internal  bool                  `json:"internal"`
	CreatedAt string                `json:"created_at"`
	UpdatedAt string                `json:"updated_at"`
	URL       string                `json:"url,omitempty"`
}

// WorkItemNotificationsFeature is the caller's subscription.
type WorkItemNotificationsFeature struct {
	Subscribed bool `json:"subscribed"`
}

// WorkItemParticipantsFeature is who takes part in the item.
type WorkItemParticipantsFeature struct {
	Participants *WorkItemFeaturePage[WorkItemFeatureUser] `json:"participants,omitempty" gql:"participants(first: 50)"`
}

// WorkItemProgressFeature is the progress of an objective or a key result.
type WorkItemProgressFeature struct {
	Progress     *int64 `json:"progress,omitempty" jsonschema:"Percentage done"`
	StartValue   *int64 `json:"start_value,omitempty"`
	CurrentValue *int64 `json:"current_value,omitempty"`
	EndValue     *int64 `json:"end_value,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
}

// WorkItemRequesterFeature is who opened a Service Desk ticket.
type WorkItemRequesterFeature struct {
	Email string `json:"email,omitempty" jsonschema:"Address, obfuscated for a user who may not read external addresses"`
}

// WorkItemRequirementLegacyFeature is the old identity of a requirement.
type WorkItemRequirementLegacyFeature struct {
	LegacyIID *int64 `json:"legacy_iid,omitempty"`
}

// WorkItemSeverityFeature is the severity of an incident.
type WorkItemSeverityFeature struct {
	Severity string `json:"severity,omitempty" jsonschema:"UNKNOWN, LOW, MEDIUM, HIGH or CRITICAL"`
}

// WorkItemTestReportsFeature is the test reports of a requirement.
type WorkItemTestReportsFeature struct {
	TestReports *WorkItemFeaturePage[WorkItemTestReport] `json:"test_reports,omitempty" gql:"testReports(first: 20)"`
}

// WorkItemTestReport is one test report.
type WorkItemTestReport struct {
	ID        WorkItemFeatureNumber `json:"id,omitempty"`
	State     string                `json:"state" jsonschema:"PASSED or FAILED"`
	Author    *WorkItemFeatureUser  `json:"author,omitempty"`
	CreatedAt string                `json:"created_at"`
}

// WorkItemTimeTrackingFeature is the time tracking of the item.
type WorkItemTimeTrackingFeature struct {
	TimeEstimate            int64                                      `json:"time_estimate" jsonschema:"Seconds"`
	TotalTimeSpent          int64                                      `json:"total_time_spent" jsonschema:"Seconds"`
	HumanReadableAttributes *WorkItemHumanTime                         `json:"human_readable_attributes,omitempty"`
	Timelogs                *WorkItemFeaturePage[WorkItemTimelogEntry] `json:"timelogs,omitempty" gql:"timelogs(first: 20)" jsonschema:"Entries of time spent. Empty for a fine-grained token that may not read timelogs"`
}

// WorkItemHumanTime is the estimate and the time spent as GitLab writes them.
type WorkItemHumanTime struct {
	TimeEstimate   string `json:"time_estimate,omitempty"`
	TotalTimeSpent string `json:"total_time_spent,omitempty"`
}

// WorkItemTimelogEntry is one entry of time spent.
type WorkItemTimelogEntry struct {
	ID        WorkItemFeatureNumber `json:"id,omitempty"`
	TimeSpent int64                 `json:"time_spent" jsonschema:"Seconds"`
	SpentAt   string                `json:"spent_at,omitempty"`
	Summary   string                `json:"summary,omitempty"`
	User      *WorkItemFeatureUser  `json:"user,omitempty"`
}

// WorkItemVerificationStatusFeature is the verification of a requirement.
type WorkItemVerificationStatusFeature struct {
	VerificationStatus string `json:"verification_status,omitempty" jsonschema:"unverified, satisfied or failed"`
}

// WorkItemVulnerabilitiesFeature is the vulnerabilities tied to the item.
type WorkItemVulnerabilitiesFeature struct {
	RelatedVulnerabilities *WorkItemFeaturePage[WorkItemVulnerability] `json:"related_vulnerabilities,omitempty" gql:"relatedVulnerabilities(first: 20)"`
}

// WorkItemVulnerability is one vulnerability.
type WorkItemVulnerability struct {
	ID       WorkItemFeatureNumber `json:"id,omitempty"`
	Title    string                `json:"title,omitempty"`
	Severity string                `json:"severity,omitempty"`
	State    string                `json:"state,omitempty"`
	WebURL   string                `json:"web_url,omitempty"`
}
