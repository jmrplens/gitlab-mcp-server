// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package elicitationtools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/elicitation"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/progress"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issues"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projects"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/releases"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// labelCollectingDesc identifies the description-collection step in wrapped
// errors, which the model reads, so it stays English and outside the catalog.
const labelCollectingDesc = "collecting description"

// Input types.

// ProjectInput is empty because interactive project creation elicits every field.
type ProjectInput struct{}

// IssueInput is the minimal input for interactive issue creation.
type IssueInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path where the issue will be created,required"`
}

// MRInput is the minimal input for interactive MR creation.
type MRInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path where the MR will be created,required"`
}

// ReleaseInput is the minimal input for interactive release creation.
type ReleaseInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path where the release will be created,required"`
}

// Confirmation helpers for destructive / create tools.

// ConfirmAction delegates to [elicitation.ConfirmAction].
func ConfirmAction(ctx context.Context, req *mcp.CallToolRequest, message i18n.Text) *mcp.CallToolResult {
	return elicitation.ConfirmAction(ctx, req, message)
}

// CancelledResult delegates to [elicitation.CancelledResult].
func CancelledResult(message string) *mcp.CallToolResult {
	return elicitation.CancelledResult(message)
}

// UnsupportedResult returns the refusal a wizard answers with when the MCP
// client does not support elicitation, naming the flow that was refused and
// the one action that does the same work without it.
//
// It is prose in the one refusal envelope [toolutil.ErrorResult] writes, which
// is what gives it the normalization and the annotation every other refusal
// carries. The alternative used to be introduced by a bolded label, which is
// the shape of a card row and is not one: this result is about no GitLab
// object, so it has no rows.
//
// Both actions are named by catalog ID because the tool that runs one differs
// by surface: the dynamic surface runs issue.create and the flow itself
// through gitlab_execute_action and registers no tool of its own for either,
// meta runs issue.create as an action of the issue domain's tool, and
// individual as a tool of its own. A sentence naming a per-surface tool is
// right for one surface of three. The alternative used to name the meta tools,
// and the issue and merge request ones whichever flow was refused, while each
// flow's description promised its own; each flow now hands in the one its
// description names. The refused flow used to be named by its tool alone,
// which the default surface does not register, so it now leads with the ID and
// gives the tool only as the name the other two surfaces call it by.
// cmd/audit_action_ids reads toolutil.ErrorResult's message, but this one is
// a format whose three values are this function's parameters, which that rule
// passes over as values the sentence reports: the tool name is one of them on
// purpose. So no source gate holds the IDs to the catalog here either: a test
// of the catalog in internal/tools holds every flow's two IDs to actions it
// serves, and the e2e scenario that quotes both holds the served text.
func UnsupportedResult(actionID, toolName, alternative string) *mcp.CallToolResult {
	return toolutil.ErrorResult(fmt.Sprintf(
		"The %s action (the %s tool on the meta and individual surfaces) requires the MCP elicitation capability. "+
			"Your MCP client does not support elicitation. "+
			"Check your client's MCP documentation for elicitation support.\n\n"+
			"Alternative: use the standard %s action, which takes every field in the call instead of prompting for it.",
		actionID, toolName, alternative,
	))
}

// summaryExcerptRunes is how much of a description a consent dialog shows.
const summaryExcerptRunes = 100

// summaryExcerpt shortens a description for the confirmation dialog.
//
// It runs before escaping, not after. Escaping fences the value, so trimming
// the escaped form would cut the closing delimiter off and let the fence
// swallow every field printed after it — a length limit turning into a
// rendering bug in the dialog someone reads to decide.
//
// Counting runes rather than bytes keeps a multi-byte character from being
// split in half, which would put an invalid sequence in front of the user.
//
// Every summary's description row is the excerpt, escaped, then put into the
// row's catalog text, in that order.
func summaryExcerpt(s string) string {
	// Walked rather than converted: []rune(s) copies the whole string, and
	// the input is client-supplied, so the copy scales with whatever a client
	// sends to produce a hundred runes.
	count := 0
	for i := range s {
		if count == summaryExcerptRunes {
			return s[:i] + "..."
		}
		count++
	}
	return s
}

// parseCSVLabels splits a comma-separated string into trimmed, non-empty labels.
func parseCSVLabels(s string) []string {
	if s == "" {
		return nil
	}
	var labels []string
	for l := range strings.SplitSeq(s, ",") {
		if trimmed := strings.TrimSpace(l); trimmed != "" {
			labels = append(labels, trimmed)
		}
	}
	return labels
}

// flowError converts an elicitation prompt error into the error a wizard
// should return: pending input becomes the flow's input-required error
// (surfaced to the client as a multi round-trip request), anything else is
// wrapped with the step label.
func flowError(fl *elicitation.Flow, err error, label string) error {
	if errors.Is(err, elicitation.ErrInputPending) {
		return fl.PendingError()
	}
	return fmt.Errorf("%s: %w", label, err)
}

// newWizardFlow builds the elicitation flow shared by the interactive
// creation wizards, translating flow construction failures and missing
// client support into wizard-level errors. ctx is the handler's, which names
// the principal the wizard's state is bound to.
func newWizardFlow(ctx context.Context, req *mcp.CallToolRequest) (*elicitation.Flow, error) {
	fl, err := elicitation.FlowFromRequest(ctx, req)
	if err != nil {
		return nil, err
	}
	if !fl.IsSupported() {
		return nil, elicitation.ErrElicitationNotSupported
	}
	return fl, nil
}

// Interactive issue creation.

// IssueCreate guides the user through creating a GitLab issue via
// step-by-step elicitation prompts for title, description, labels, and
// confidentiality, then confirms before calling [issues.Create]. On multi
// round-trip sessions each prompt travels as an input request and the
// handler is re-invoked with the accumulated answers.
//
// The summary is written row by row rather than through [toolutil.Card], and
// the reason is [toolutil.EscapeConsentValue]: it defangs a URL scheme on top
// of the code span a card writes, which is what a line asking for approval
// needs and what a result card does not. See [cardDirective] in
// cmd/audit_md_escaping. Each row is a catalog text of its own, built here so
// the directive below answers for it, and the rows are joined with
// [i18n.Concat], since a row the answers do not call for is left out.
//
//gitlab:allow-card IssueCreate: a consent prompt, escaped by EscapeConsentValue, which defangs a URL scheme as Card does not
func IssueCreate(ctx context.Context, req *mcp.CallToolRequest, client *gitlabclient.Client, input IssueInput) (issues.Output, error) {
	if input.ProjectID == "" {
		return issues.Output{}, toolutil.ErrFieldRequired("project_id")
	}

	tracker := progress.FromRequest(req)
	fl, err := newWizardFlow(ctx, req)
	if err != nil {
		return issues.Output{}, err
	}

	tracker.Step(ctx, 1, 4, i18n.T(ctx, i18n.InteractiveIssueCreateProgressDetails))

	title, err := fl.PromptText(ctx, "title", i18n.T(ctx, i18n.InteractiveIssueCreatePromptTitle),
		elicitation.Field{Name: "title", Title: i18n.T(ctx, i18n.InteractiveFieldTitle)})
	if err != nil {
		return issues.Output{}, flowError(fl, err, "collecting title")
	}

	description, err := fl.PromptText(ctx, "description", i18n.T(ctx, i18n.InteractiveIssueCreatePromptDescription),
		elicitation.Field{Name: "description", Title: i18n.T(ctx, i18n.InteractiveFieldDescription)})
	if err != nil && !errors.Is(err, elicitation.ErrDeclined) {
		return issues.Output{}, flowError(fl, err, labelCollectingDesc)
	}

	tracker.Step(ctx, 2, 4, i18n.T(ctx, i18n.InteractiveProgressOptionalFields))

	labelsStr, err := fl.PromptText(ctx, "labels", i18n.T(ctx, i18n.InteractivePromptLabels),
		elicitation.Field{Name: "labels", Title: i18n.T(ctx, i18n.InteractiveFieldLabels)})
	if err != nil && !errors.Is(err, elicitation.ErrDeclined) {
		return issues.Output{}, flowError(fl, err, "collecting labels")
	}
	labels := parseCSVLabels(labelsStr)

	confidentialChoice, err := confirmOptionalBool(ctx, fl, "confidential",
		i18n.T(ctx, i18n.InteractiveIssueCreatePromptConfidential), "confidentiality")
	if err != nil {
		return issues.Output{}, err
	}
	confidential := confidentialChoice.Value

	tracker.Step(ctx, 3, 4, i18n.T(ctx, i18n.InteractiveIssueCreateProgressConfirming))

	rows := []i18n.Message{i18n.New(i18n.InteractiveIssueCreateSummary,
		i18n.S("project", toolutil.EscapeConsentValue(string(input.ProjectID))),
		i18n.S("title", toolutil.EscapeConsentValue(title)))}
	if description != "" {
		rows = append(rows, i18n.New(i18n.InteractiveSummaryDescription,
			i18n.S("description", toolutil.EscapeConsentValue(summaryExcerpt(description)))))
	}
	if len(labels) > 0 {
		rows = append(rows, i18n.New(i18n.InteractiveSummaryLabels,
			i18n.S("labels", toolutil.EscapeConsentValue(strings.Join(labels, ", ")))))
	}
	if confidential != nil && *confidential {
		rows = append(rows, i18n.New(i18n.InteractiveIssueCreateSummaryConfidential))
	}

	if confirmErr := confirmCreation(ctx, fl, i18n.Concat(rows...), "issue creation"); confirmErr != nil {
		return issues.Output{}, confirmErr
	}

	tracker.Step(ctx, 4, 4, i18n.T(ctx, i18n.InteractiveIssueCreateProgressCreating))

	created, err := issues.Create(ctx, client, issues.CreateInput{
		ProjectID:    input.ProjectID,
		Title:        title,
		Description:  description,
		Labels:       labels,
		Confidential: confidential,
	})
	if err != nil {
		return created, err
	}
	// Step is 1-based and Update is 0-based, so the last Step above reports 3
	// of 4. Without this the bar stops one short and stays there, which reads
	// as a wizard that hung on its final call.
	tracker.Done(ctx, 4, i18n.T(ctx, i18n.InteractiveIssueCreateProgressDone))
	return created, nil
}

// Interactive MR creation.

// MRCreate guides the user through creating a GitLab merge request
// via step-by-step elicitation prompts for branches, title, description,
// labels, and merge options, then confirms before calling [mergerequests.Create].
// On multi round-trip sessions each prompt travels as an input request and
// the handler is re-invoked with the accumulated answers.
func MRCreate(ctx context.Context, req *mcp.CallToolRequest, client *gitlabclient.Client, input MRInput) (mergerequests.Output, error) {
	if input.ProjectID == "" {
		return mergerequests.Output{}, toolutil.ErrFieldRequired("project_id")
	}

	tracker := progress.FromRequest(req)
	fl, err := newWizardFlow(ctx, req)
	if err != nil {
		return mergerequests.Output{}, err
	}

	tracker.Step(ctx, 1, 5, i18n.T(ctx, i18n.InteractiveMrCreateProgressBranches))

	sourceBranch, err := fl.PromptText(ctx, "source_branch", i18n.T(ctx, i18n.InteractiveMrCreatePromptSourceBranch),
		elicitation.Field{Name: "source_branch", Title: i18n.T(ctx, i18n.InteractiveFieldSourceBranch)})
	if err != nil {
		return mergerequests.Output{}, flowError(fl, err, "collecting source branch")
	}

	targetBranch, err := fl.PromptText(ctx, "target_branch", i18n.T(ctx, i18n.InteractiveMrCreatePromptTargetBranch),
		elicitation.Field{Name: "target_branch", Title: i18n.T(ctx, i18n.InteractiveFieldTargetBranch)})
	if err != nil {
		return mergerequests.Output{}, flowError(fl, err, "collecting target branch")
	}

	tracker.Step(ctx, 2, 5, i18n.T(ctx, i18n.InteractiveMrCreateProgressDetails))

	title, err := fl.PromptText(ctx, "title", i18n.T(ctx, i18n.InteractiveMrCreatePromptTitle),
		elicitation.Field{Name: "title", Title: i18n.T(ctx, i18n.InteractiveFieldTitle)})
	if err != nil {
		return mergerequests.Output{}, flowError(fl, err, "collecting title")
	}

	description, err := fl.PromptText(ctx, "description", i18n.T(ctx, i18n.InteractiveMrCreatePromptDescription),
		elicitation.Field{Name: "description", Title: i18n.T(ctx, i18n.InteractiveFieldDescription)})
	if err != nil && !errors.Is(err, elicitation.ErrDeclined) {
		return mergerequests.Output{}, flowError(fl, err, labelCollectingDesc)
	}

	tracker.Step(ctx, 3, 5, i18n.T(ctx, i18n.InteractiveProgressOptionalFields))

	labels, removeSource, squash, err := collectMROptions(ctx, fl)
	if err != nil {
		return mergerequests.Output{}, err
	}

	tracker.Step(ctx, 4, 5, i18n.T(ctx, i18n.InteractiveMrCreateProgressConfirming))

	summary := buildMRSummary(mrSummaryParams{
		ProjectID:    input.ProjectID,
		Title:        title,
		SourceBranch: sourceBranch,
		TargetBranch: targetBranch,
		Description:  description,
		Labels:       labels,
		RemoveSource: removeSource,
		Squash:       squash,
	})

	if confirmErr := confirmCreation(ctx, fl, summary, "merge request creation"); confirmErr != nil {
		return mergerequests.Output{}, confirmErr
	}

	tracker.Step(ctx, 5, 5, i18n.T(ctx, i18n.InteractiveMrCreateProgressCreating))

	created, err := mergerequests.Create(ctx, client, mergerequests.CreateInput{
		ProjectID:          input.ProjectID,
		SourceBranch:       sourceBranch,
		TargetBranch:       targetBranch,
		Title:              title,
		Description:        description,
		Labels:             labels,
		RemoveSourceBranch: removeSource,
		Squash:             squash,
	})
	if err != nil {
		return created, err
	}
	tracker.Done(ctx, 5, i18n.T(ctx, i18n.InteractiveMrCreateProgressDone))
	return created, nil
}

// collectMROptions asks for optional merge request labels and merge behavior.
func collectMROptions(ctx context.Context, fl *elicitation.Flow) (_ []string, _, _ *bool, _ error) {
	labelsStr, err := fl.PromptText(ctx, "labels", i18n.T(ctx, i18n.InteractivePromptLabels),
		elicitation.Field{Name: "labels", Title: i18n.T(ctx, i18n.InteractiveFieldLabels)})
	if err != nil && !errors.Is(err, elicitation.ErrDeclined) {
		return nil, nil, nil, flowError(fl, err, "collecting labels")
	}
	labels := parseCSVLabels(labelsStr)

	removeSourceChoice, err := confirmOptionalBool(ctx, fl, "remove_source_branch",
		i18n.T(ctx, i18n.InteractiveMrCreatePromptRemoveSourceBranch), "source branch removal")
	if err != nil {
		return nil, nil, nil, err
	}
	removeSource := removeSourceChoice.Value

	squashChoice, err := confirmOptionalBool(ctx, fl, "squash", i18n.T(ctx, i18n.InteractiveMrCreatePromptSquash), "squash option")
	if err != nil {
		return nil, nil, nil, err
	}
	squash := squashChoice.Value

	return labels, removeSource, squash, nil
}

// optionalBoolChoice holds optional bool choice data for the elicitationtools package.
type optionalBoolChoice struct {
	Value *bool
}

// confirmOptionalBool returns an optional boolean prompt result and reports an
// error when the user cancels the flow or the answer is still pending. The
// prompt is what the person is asked; field names the step in an error, which
// the model reads.
func confirmOptionalBool(ctx context.Context, fl *elicitation.Flow, id string, prompt i18n.Text, field string) (optionalBoolChoice, error) {
	confirmed, err := fl.Confirm(ctx, id, prompt)
	if err == nil {
		return optionalBoolChoice{Value: &confirmed}, nil
	}
	if errors.Is(err, elicitation.ErrDeclined) {
		return optionalBoolChoice{}, nil
	}
	return optionalBoolChoice{}, flowError(fl, err, "collecting "+field)
}

// confirmCreation runs the final confirmation prompt of a creation wizard
// and converts declines, cancellations, and pending input into the
// appropriate wizard error. The summary is asked in the request's language;
// the operation names the wizard in an error, which the model reads.
func confirmCreation(ctx context.Context, fl *elicitation.Flow, summary i18n.Message, operation string) error {
	confirmed, err := fl.Confirm(ctx, elicitation.ConfirmExchangeID, summary.Text(ctx))
	if err != nil {
		if errors.Is(err, elicitation.ErrInputPending) {
			return fl.PendingError()
		}
		if errors.Is(err, elicitation.ErrCancelled) || errors.Is(err, elicitation.ErrDeclined) {
			return fmt.Errorf("%s canceled by user: %w", operation, err)
		}
		return fmt.Errorf("%s confirmation failed: %w", operation, err)
	}
	if !confirmed {
		return fmt.Errorf("%s canceled by user: %w", operation, elicitation.ErrCancelled)
	}
	return nil
}

// mrSummaryParams groups the parameters for building an MR confirmation summary.
type mrSummaryParams struct {
	ProjectID    toolutil.StringOrInt
	Title        string
	SourceBranch string
	TargetBranch string
	Description  string
	Labels       []string
	RemoveSource *bool
	Squash       *bool
}

// buildMRSummary returns the Markdown confirmation summary of an interactive
// merge request creation flow, unrendered, so the caller asks it in the
// request's language. It includes the project, title, source and target
// branches, and omits optional sections for empty description, labels, remove
// source branch, and squash values. Each row is a catalog text of its own,
// built here so the directive below answers for it.
//
//gitlab:allow-card buildMRSummary: a consent prompt, escaped by EscapeConsentValue, which defangs a URL scheme as Card does not
func buildMRSummary(p mrSummaryParams) i18n.Message {
	rows := []i18n.Message{i18n.New(i18n.InteractiveMrCreateSummary,
		i18n.S("project", toolutil.EscapeConsentValue(string(p.ProjectID))),
		i18n.S("title", toolutil.EscapeConsentValue(p.Title)),
		i18n.S("source", toolutil.EscapeConsentValue(p.SourceBranch)),
		i18n.S("target", toolutil.EscapeConsentValue(p.TargetBranch)))}
	if p.Description != "" {
		rows = append(rows, i18n.New(i18n.InteractiveSummaryDescription,
			i18n.S("description", toolutil.EscapeConsentValue(summaryExcerpt(p.Description)))))
	}
	if len(p.Labels) > 0 {
		rows = append(rows, i18n.New(i18n.InteractiveSummaryLabels,
			i18n.S("labels", toolutil.EscapeConsentValue(strings.Join(p.Labels, ", ")))))
	}
	if p.RemoveSource != nil && *p.RemoveSource {
		rows = append(rows, i18n.New(i18n.InteractiveMrCreateSummaryRemoveSourceBranch))
	}
	if p.Squash != nil && *p.Squash {
		rows = append(rows, i18n.New(i18n.InteractiveMrCreateSummarySquash))
	}
	return i18n.Concat(rows...)
}

// Interactive release creation.

// ReleaseCreate guides the user through creating a GitLab release
// via step-by-step elicitation prompts for tag name, release name, and
// description, then confirms before calling [releases.Create]. On multi
// round-trip sessions each prompt travels as an input request and the
// handler is re-invoked with the accumulated answers.
//
//gitlab:allow-card ReleaseCreate: a consent prompt, escaped by EscapeConsentValue, which defangs a URL scheme as Card does not
func ReleaseCreate(ctx context.Context, req *mcp.CallToolRequest, client *gitlabclient.Client, input ReleaseInput) (releases.Output, error) {
	if input.ProjectID == "" {
		return releases.Output{}, toolutil.ErrFieldRequired("project_id")
	}

	tracker := progress.FromRequest(req)
	fl, err := newWizardFlow(ctx, req)
	if err != nil {
		return releases.Output{}, err
	}

	tracker.Step(ctx, 1, 4, i18n.T(ctx, i18n.InteractiveReleaseCreateProgressDetails))

	tagName, err := fl.PromptText(ctx, "tag_name", i18n.T(ctx, i18n.InteractiveReleaseCreatePromptTagName),
		elicitation.Field{Name: "tag_name", Title: i18n.T(ctx, i18n.InteractiveFieldTagName)})
	if err != nil {
		return releases.Output{}, flowError(fl, err, "collecting tag name")
	}

	name, err := fl.PromptText(ctx, "name", i18n.T(ctx, i18n.InteractiveReleaseCreatePromptName),
		elicitation.Field{Name: "name", Title: i18n.T(ctx, i18n.InteractiveFieldName)})
	if err != nil {
		return releases.Output{}, flowError(fl, err, "collecting release name")
	}

	tracker.Step(ctx, 2, 4, i18n.T(ctx, i18n.InteractiveReleaseCreateProgressDescription))

	description, err := fl.PromptText(ctx, "description", i18n.T(ctx, i18n.InteractiveReleaseCreatePromptDescription),
		elicitation.Field{Name: "description", Title: i18n.T(ctx, i18n.InteractiveFieldDescription)})
	if err != nil && !errors.Is(err, elicitation.ErrDeclined) {
		return releases.Output{}, flowError(fl, err, labelCollectingDesc)
	}

	tracker.Step(ctx, 3, 4, i18n.T(ctx, i18n.InteractiveReleaseCreateProgressConfirming))

	rows := []i18n.Message{i18n.New(i18n.InteractiveReleaseCreateSummary,
		i18n.S("project", toolutil.EscapeConsentValue(string(input.ProjectID))),
		i18n.S("tag", toolutil.EscapeConsentValue(tagName)),
		i18n.S("name", toolutil.EscapeConsentValue(name)))}
	if description != "" {
		rows = append(rows, i18n.New(i18n.InteractiveSummaryDescription,
			i18n.S("description", toolutil.EscapeConsentValue(summaryExcerpt(description)))))
	}

	if confirmErr := confirmCreation(ctx, fl, i18n.Concat(rows...), "release creation"); confirmErr != nil {
		return releases.Output{}, confirmErr
	}

	tracker.Step(ctx, 4, 4, i18n.T(ctx, i18n.InteractiveReleaseCreateProgressCreating))

	// A form field left blank is a name nobody gave, and sending it would leave
	// the release with no title where GitLab names it after its tag.
	var title *string
	if name != "" {
		title = &name
	}
	created, err := releases.Create(ctx, client, releases.CreateInput{
		ProjectID:   input.ProjectID,
		TagName:     tagName,
		Name:        title,
		Description: description,
	})
	if err != nil {
		return created, err
	}
	tracker.Done(ctx, 4, i18n.T(ctx, i18n.InteractiveReleaseCreateProgressDone))
	return created, nil
}

// Interactive project creation.

// ProjectCreate guides the user through creating a GitLab project
// via step-by-step elicitation prompts for name, description, visibility,
// README initialization and, only when a README is requested, the default
// branch, which GitLab ignores on a project created empty. It then confirms
// before calling
// [projects.Create]. On multi round-trip sessions each prompt travels as an
// input request and the handler is re-invoked with the accumulated answers.
//
//gitlab:allow-card ProjectCreate: a consent prompt, escaped by EscapeConsentValue, which defangs a URL scheme as Card does not
func ProjectCreate(ctx context.Context, req *mcp.CallToolRequest, client *gitlabclient.Client, _ ProjectInput) (projects.Output, error) {
	tracker := progress.FromRequest(req)
	fl, err := newWizardFlow(ctx, req)
	if err != nil {
		return projects.Output{}, err
	}

	tracker.Step(ctx, 1, 4, i18n.T(ctx, i18n.InteractiveProjectCreateProgressDetails))

	name, err := fl.PromptText(ctx, "name", i18n.T(ctx, i18n.InteractiveProjectCreatePromptName),
		elicitation.Field{Name: "name", Title: i18n.T(ctx, i18n.InteractiveFieldName)})
	if err != nil {
		return projects.Output{}, flowError(fl, err, "collecting project name")
	}

	description, err := fl.PromptText(ctx, "description", i18n.T(ctx, i18n.InteractiveProjectCreatePromptDescription),
		elicitation.Field{Name: "description", Title: i18n.T(ctx, i18n.InteractiveFieldDescription)})
	if err != nil && !errors.Is(err, elicitation.ErrDeclined) {
		return projects.Output{}, flowError(fl, err, labelCollectingDesc)
	}

	tracker.Step(ctx, 2, 4, i18n.T(ctx, i18n.InteractiveProjectCreateProgressSettings))

	// The options are the values GitLab takes and the answer carries back, so
	// they are never translated.
	visibility, err := fl.SelectOne(ctx, "visibility", i18n.T(ctx, i18n.InteractiveProjectCreatePromptVisibility),
		[]string{"private", "internal", "public"})
	if err != nil {
		return projects.Output{}, flowError(fl, err, "collecting visibility")
	}

	initReadmeChoice, err := confirmOptionalBool(ctx, fl, "initialize_with_readme",
		i18n.T(ctx, i18n.InteractiveProjectCreatePromptInitializeWithReadme), "README initialization")
	if err != nil {
		return projects.Output{}, err
	}
	initReadme := initReadmeChoice.Value != nil && *initReadmeChoice.Value

	// GitLab applies a default branch on creation only together with a
	// README: without one the repository is empty and the project takes the
	// instance's default branch name whatever was sent, so the branch is
	// neither asked for, shown for consent nor sent unless a README is.
	var defaultBranch string
	if initReadme {
		defaultBranch, err = fl.PromptText(ctx, "default_branch", i18n.T(ctx, i18n.InteractiveProjectCreatePromptDefaultBranch),
			elicitation.Field{Name: "default_branch", Title: i18n.T(ctx, i18n.InteractiveFieldDefaultBranch)})
		if err != nil && !errors.Is(err, elicitation.ErrDeclined) {
			return projects.Output{}, flowError(fl, err, "collecting default branch")
		}
	}

	tracker.Step(ctx, 3, 4, i18n.T(ctx, i18n.InteractiveProjectCreateProgressConfirming))

	rows := []i18n.Message{i18n.New(i18n.InteractiveProjectCreateSummary,
		i18n.S("name", toolutil.EscapeConsentValue(name)),
		i18n.S("visibility", toolutil.EscapeConsentValue(visibility)))}
	if description != "" {
		rows = append(rows, i18n.New(i18n.InteractiveSummaryDescription,
			i18n.S("description", toolutil.EscapeConsentValue(summaryExcerpt(description)))))
	}
	if initReadme {
		rows = append(rows, i18n.New(i18n.InteractiveProjectCreateSummaryReadme))
	}
	if defaultBranch != "" {
		rows = append(rows, i18n.New(i18n.InteractiveProjectCreateSummaryDefaultBranch,
			i18n.S("branch", toolutil.EscapeConsentValue(defaultBranch))))
	}

	if confirmErr := confirmCreation(ctx, fl, i18n.Concat(rows...), "project creation"); confirmErr != nil {
		return projects.Output{}, confirmErr
	}

	tracker.Step(ctx, 4, 4, i18n.T(ctx, i18n.InteractiveProjectCreateProgressCreating))

	created, err := projects.Create(ctx, client, projects.CreateInput{
		Name:                 name,
		Description:          description,
		Visibility:           visibility,
		InitializeWithReadme: initReadme,
		DefaultBranch:        defaultBranch,
	})
	if err != nil {
		return created, err
	}
	tracker.Done(ctx, 4, i18n.T(ctx, i18n.InteractiveProjectCreateProgressDone))
	return created, nil
}
