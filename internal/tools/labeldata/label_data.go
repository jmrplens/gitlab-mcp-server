// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package labeldata

import (
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Output represents a GitLab label shared by project and group label tools:
// what the SDK's label structs decode, plus the description rendered as
// HTML, which lib/api/entities/label.rb sends on every label and neither
// struct carries, read from the captured response (ADR-0021).
//
// Priority and IsProjectLabel are the two keys lib/api/entities/project_label.rb
// adds to Entities::Label, so only the project label routes send them;
// Entities::GroupLabel adds nothing. Both are pointers so a group label
// publishes neither, and so a project label without a priority publishes no
// priority rather than a zero, which is a priority GitLab accepts.
//
// The three usage counts are pointers for the same reason. Entities::Label
// exposes them only under options[:with_counts], which GitLab sets from the
// with_counts parameter of the two label listings and on no other route, so
// a label read, created, updated or subscribed to carries none, and neither
// does a listing that did not ask. The SDK decodes an absent count as 0, and
// publishing that 0 read as a label nothing uses (issue 1174), so a label
// publishes its counts only when they come from a listing that asked, set by
// [ProjectListOutput] and [GroupListOutput].
type Output struct {
	toolutil.HintableOutput
	ID                     int64  `json:"id"`
	Name                   string `json:"name"`
	Color                  string `json:"color"`
	TextColor              string `json:"text_color"`
	Description            string `json:"description"`
	DescriptionHTML        string `json:"description_html,omitempty"`
	OpenIssuesCount        *int64 `json:"open_issues_count,omitempty"`
	ClosedIssuesCount      *int64 `json:"closed_issues_count,omitempty"`
	OpenMergeRequestsCount *int64 `json:"open_merge_requests_count,omitempty"`
	Priority               *int64 `json:"priority,omitempty"`
	IsProjectLabel         *bool  `json:"is_project_label,omitempty"`
	Subscribed             bool   `json:"subscribed"`
	Archived               bool   `json:"archived"`
}

// ProjectOutput converts a GitLab project label to shared output fields, and
// takes the field the capture read beside the SDK. It publishes no usage
// count, which no answer but a listing that asked for them carries; a label
// of such a listing is converted by [ProjectListOutput].
func ProjectOutput(label *gl.Label, extra toolutil.LabelExtra) Output {
	if label == nil {
		return Output{}
	}
	out := outputFromFields(labelFields{
		ID:              label.ID,
		Name:            label.Name,
		Color:           label.Color,
		TextColor:       label.TextColor,
		Description:     label.Description,
		DescriptionHTML: extra.DescriptionHTML,
		Subscribed:      label.Subscribed,
		Archived:        label.Archived,
	})
	out.Priority = priorityFromNullable(label.Priority)
	out.IsProjectLabel = new(label.IsProjectLabel)
	return out
}

// ProjectListOutput converts one label of a project label listing, with its
// usage counts when the listing asked GitLab for them with with_counts, the
// one answer GitLab sends them on.
func ProjectListOutput(label *gl.Label, extra toolutil.LabelExtra, withCounts bool) Output {
	out := ProjectOutput(label, extra)
	if withCounts && label != nil {
		out = withUsageCounts(out, label.OpenIssuesCount, label.ClosedIssuesCount, label.OpenMergeRequestsCount)
	}
	return out
}

// GroupOutput converts a GitLab group label to shared output fields, and
// takes the field the capture read beside the SDK. It sets neither Priority
// nor IsProjectLabel: the group label routes present Entities::GroupLabel,
// which sends neither, so the SDK struct's copies of them are always empty
// there and publishing them would state a priority and a scope GitLab never
// gave. It publishes no usage count either, for the reason [ProjectOutput]
// gives; a label of a listing that asked is converted by [GroupListOutput].
func GroupOutput(label *gl.GroupLabel, extra toolutil.LabelExtra) Output {
	if label == nil {
		return Output{}
	}
	return outputFromFields(labelFields{
		ID:              label.ID,
		Name:            label.Name,
		Color:           label.Color,
		TextColor:       label.TextColor,
		Description:     label.Description,
		DescriptionHTML: extra.DescriptionHTML,
		Subscribed:      label.Subscribed,
		Archived:        label.Archived,
	})
}

// GroupListOutput converts one label of a group label listing, with its usage
// counts when the listing asked GitLab for them with with_counts.
func GroupListOutput(label *gl.GroupLabel, extra toolutil.LabelExtra, withCounts bool) Output {
	out := GroupOutput(label, extra)
	if withCounts && label != nil {
		out = withUsageCounts(out, label.OpenIssuesCount, label.ClosedIssuesCount, label.OpenMergeRequestsCount)
	}
	return out
}

// withUsageCounts sets the three usage counts a listing asked for, together,
// since GitLab sends them together or not at all.
func withUsageCounts(out Output, openIssues, closedIssues, openMergeRequests int64) Output {
	out.OpenIssuesCount = new(openIssues)
	out.ClosedIssuesCount = new(closedIssues)
	out.OpenMergeRequestsCount = new(openMergeRequests)
	return out
}

// NewProjectListOptions builds GitLab options for listing project labels. The
// ancestor filter is a pointer because GitLab defaults it to true: nil leaves
// it to GitLab, and false is what a caller sends to turn it off.
func NewProjectListOptions(page, perPage int, search string, withCounts bool, includeAncestorGroups *bool) *gl.ListLabelsOptions {
	opts := &gl.ListLabelsOptions{IncludeAncestorGroups: includeAncestorGroups}
	applyCommonListOptions(&opts.ListOptions, page, perPage)
	applyCommonLabelFilters(&opts.Search, &opts.WithCounts, search, withCounts)
	return opts
}

// NewGroupListOptions builds GitLab options for listing group labels. The two
// filters GitLab defaults to true are pointers, as in [NewProjectListOptions],
// and the descendant filter, which it defaults to false, is not.
func NewGroupListOptions(page, perPage int, search string, withCounts bool, includeAncestorGroups *bool, includeDescendantGroups bool, onlyGroupLabels *bool) *gl.ListGroupLabelsOptions {
	opts := &gl.ListGroupLabelsOptions{IncludeAncestorGroups: includeAncestorGroups, OnlyGroupLabels: onlyGroupLabels}
	applyCommonListOptions(&opts.ListOptions, page, perPage)
	applyCommonLabelFilters(&opts.Search, &opts.WithCounts, search, withCounts)
	if includeDescendantGroups {
		opts.IncludeDescendantGroups = new(true)
	}
	return opts
}

// ToMarkdown converts shared label output to the toolutil markdown model. The
// counts are marked sent only when the label carries all three, which is how
// [withUsageCounts] sets them: a view holding some of them would render a
// zero for a count GitLab never sent.
func ToMarkdown(label Output) toolutil.LabelMarkdown {
	md := toolutil.LabelMarkdown{ID: label.ID, Name: label.Name, Color: label.Color, Description: label.Description, IsProjectLabel: isProjectLabel(label), Subscribed: label.Subscribed, Archived: label.Archived}
	if label.Priority != nil {
		md.Priority, md.PrioritySpecified = *label.Priority, true
	}
	if label.OpenIssuesCount != nil && label.ClosedIssuesCount != nil && label.OpenMergeRequestsCount != nil {
		md.CountsSent = true
		md.OpenIssuesCount = *label.OpenIssuesCount
		md.ClosedIssuesCount = *label.ClosedIssuesCount
		md.OpenMergeRequestsCount = *label.OpenMergeRequestsCount
	}
	return md
}

// isProjectLabel reads the scope a label states, false for a group label,
// which states none.
func isProjectLabel(label Output) bool {
	return label.IsProjectLabel != nil && *label.IsProjectLabel
}

// The copy each scope's label surfaces are rendered with. It lives here, with
// the type, because both label packages answer with this one output type and
// the one card registered for it, [FormatMarkdown], answers for both scopes,
// which it cannot do from copy held in one of them.
var (
	// ProjectMarkdownOptions is the copy of a project label.
	ProjectMarkdownOptions = toolutil.LabelMarkdownOptions{
		DetailTitle:   "Label",
		ListTitle:     "Labels",
		EmptyListText: toolutil.EmptyMessage("labels"),
		DetailHints: []string{
			toolutil.HintAction("project.label_update", "change the label's name, color, or description"),
			toolutil.HintAction("project.label_delete", "remove this label"),
		},
		ListHints: []string{
			toolutil.HintPreserveLinks,
			toolutil.HintAction("project.label_get", "see a label's details, given its label_id"),
			toolutil.HintAction("project.label_create", "create a new label"),
		},
	}

	// GroupMarkdownOptions is the copy of a group label.
	GroupMarkdownOptions = toolutil.LabelMarkdownOptions{
		DetailTitle:   "Group Label",
		ListTitle:     "Group Labels",
		EmptyListText: toolutil.EmptyMessage("group labels"),
		DetailHints: []string{
			toolutil.HintAction("group.group_label_get", "read this label again with the same group_id and this label_id, when a workflow asks to fetch it before an update or a delete"),
			toolutil.HintAction("group.group_label_update", "modify this label, with the same group_id and this label_id"),
			toolutil.HintAction("group.group_label_delete", "remove this label, with the same group_id, this label_id, and explicit confirm=true"),
			toolutil.HintAction("group.group_label_subscribe", "follow this label, with the same group_id and this label_id"),
			toolutil.HintAction("group.group_label_unsubscribe", "stop following it"),
		},
		ListHints: []string{
			toolutil.HintPreserveLinks,
			toolutil.HintAction("group.group_label_get", "see a label's full details before an update or a delete, with the same group_id and its label_id"),
			toolutil.HintAction("group.group_label_create", "add a new group label to group_id"),
		},
	}
)

// MarkdownOptionsFor picks the copy of the scope a label belongs to, which is
// the label's own answer rather than the calling package's: a project label
// list carries the group labels the project inherits, and a card that titles
// one of those "Label" and points at the project actions names actions that
// cannot touch it.
func MarkdownOptionsFor(label Output) toolutil.LabelMarkdownOptions {
	if isProjectLabel(label) {
		return ProjectMarkdownOptions
	}
	return GroupMarkdownOptions
}

// FormatMarkdown renders one label as the card of one object, with the copy of
// the scope it belongs to. It is registered here and only here: the project
// and group label packages answer with this package's [Output] itself, and
// the registry, keyed by type, keeps the first of two registrations of one
// type, which is what each of them used to make (issue 1291).
func FormatMarkdown(label Output) string {
	return toolutil.FormatLabelMarkdown(ToMarkdown(label), MarkdownOptionsFor(label))
}

func init() {
	toolutil.RegisterMarkdown(FormatMarkdown)
}

type labelFields struct {
	ID              int64
	Name            string
	Color           string
	TextColor       string
	Description     string
	DescriptionHTML string
	Subscribed      bool
	Archived        bool
}

func outputFromFields(fields labelFields) Output {
	return Output{
		ID:              fields.ID,
		Name:            fields.Name,
		Color:           fields.Color,
		TextColor:       fields.TextColor,
		Description:     fields.Description,
		DescriptionHTML: fields.DescriptionHTML,
		Subscribed:      fields.Subscribed,
		Archived:        fields.Archived,
	}
}

// priorityFromNullable reads the priority a project label route sent, nil
// when it sent null or nothing: GitLab accepts zero as a priority, so a
// missing one cannot be published as zero.
func priorityFromNullable(value gl.Nullable[int64]) *int64 {
	if !value.IsSpecified() || value.IsNull() {
		return nil
	}
	return new(value.MustGet())
}

// applyCommonListOptions sets the page and page size a caller asked for. A
// value at or below zero is sent as nothing, which client-go's omitempty does
// with a zero, so GitLab applies its own default instead of refusing a
// negative. It is written with max rather than a guarded assignment because
// the two readings of the guard's boundary agreed at zero, where both left a
// zero: a mutant flipping it could never be killed.
func applyCommonListOptions(opts *gl.ListOptions, page, perPage int) {
	opts.Page = int64(max(page, 0))
	opts.PerPage = int64(max(perPage, 0))
}

func applyCommonLabelFilters(search **string, withCounts **bool, searchValue string, includeCounts bool) {
	if searchValue != "" {
		*search = new(searchValue)
	}
	if includeCounts {
		*withCounts = new(true)
	}
}
