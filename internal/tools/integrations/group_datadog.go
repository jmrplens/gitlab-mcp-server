// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package integrations

import (
	"context"
	"errors"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// GroupDatadogItem is a JSON-serializable view of [gl.GroupDatadogIntegration]
// returned by the group-level Datadog integration tools.
//
// The Datadog configuration has one home here, the nested Properties object,
// which is what GitLab's own record says the endpoint sends
// (APIEntitiesIntegration carries `properties` and no flat Datadog field).
// The flat copies this type published beside it during v2 are gone in v3;
// client-go still declares its own deprecated flat fields, and they are read
// only as the fallback below.
//
// The embedded [gl.Integration] base fields (identity, lifecycle, and the
// full set of event trigger flags) stay flattened; event flags are plain bool
// in client-go and are surfaced unconditionally (no omitempty) so a false
// value is explicit in the output.
type GroupDatadogItem struct {
	ID                       int64  `json:"id"`
	Title                    string `json:"title"`
	Slug                     string `json:"slug"`
	Active                   bool   `json:"active"`
	CreatedAt                string `json:"created_at,omitempty"`
	UpdatedAt                string `json:"updated_at,omitempty"`
	AlertEvents              bool   `json:"alert_events"`
	CommitEvents             bool   `json:"commit_events"`
	ConfidentialIssuesEvents bool   `json:"confidential_issues_events"`
	ConfidentialNoteEvents   bool   `json:"confidential_note_events"`
	DeploymentEvents         bool   `json:"deployment_events"`
	IncidentEvents           bool   `json:"incident_events"`
	IssuesEvents             bool   `json:"issues_events"`
	JobEvents                bool   `json:"job_events"`
	MergeRequestsEvents      bool   `json:"merge_requests_events"`
	NoteEvents               bool   `json:"note_events"`
	PipelineEvents           bool   `json:"pipeline_events"`
	PushEvents               bool   `json:"push_events"`
	TagPushEvents            bool   `json:"tag_push_events"`
	VulnerabilityEvents      bool   `json:"vulnerability_events" build:"ee"`
	WikiPageEvents           bool   `json:"wiki_page_events"`
	CommentOnEventEnabled    bool   `json:"comment_on_event_enabled"`
	Inherited                bool   `json:"inherited"`

	Properties *GroupDatadogProperties `json:"properties,omitempty" jsonschema:"The Datadog configuration GitLab returns for the integration"`
}

// GroupDatadogProperties mirrors [gl.GroupDatadogIntegrationProperties]
// field for field (same plain types): the nested "properties" object GitLab
// returns with the group Datadog integration. It is the canonical home of the
// Datadog configuration, and the only one [GroupDatadogItem] publishes.
type GroupDatadogProperties struct {
	APIURL              string `json:"api_url"`
	DatadogEnv          string `json:"datadog_env"`
	DatadogService      string `json:"datadog_service"`
	DatadogSite         string `json:"datadog_site"`
	DatadogTags         string `json:"datadog_tags"`
	DatadogCIVisibility bool   `json:"datadog_ci_visibility"`
	ArchiveTraceEvents  bool   `json:"archive_trace_events"`
}

func groupDatadogToItem(g *gl.GroupDatadogIntegration) GroupDatadogItem {
	if g == nil {
		return GroupDatadogItem{}
	}
	item := GroupDatadogItem{
		ID:                       g.ID,
		Title:                    g.Title,
		Slug:                     g.Slug,
		Active:                   g.Active,
		AlertEvents:              g.AlertEvents,
		CommitEvents:             g.CommitEvents,
		ConfidentialIssuesEvents: g.ConfidentialIssuesEvents,
		ConfidentialNoteEvents:   g.ConfidentialNoteEvents,
		DeploymentEvents:         g.DeploymentEvents,
		IncidentEvents:           g.IncidentEvents,
		IssuesEvents:             g.IssuesEvents,
		JobEvents:                g.JobEvents,
		MergeRequestsEvents:      g.MergeRequestsEvents,
		NoteEvents:               g.NoteEvents,
		PipelineEvents:           g.PipelineEvents,
		PushEvents:               g.PushEvents,
		TagPushEvents:            g.TagPushEvents,
		VulnerabilityEvents:      g.VulnerabilityEvents,
		WikiPageEvents:           g.WikiPageEvents,
		CommentOnEventEnabled:    g.CommentOnEventEnabled,
		Inherited:                g.Inherited,
	}
	if g.CreatedAt != nil {
		item.CreatedAt = g.CreatedAt.UTC().Format(time.RFC3339)
	}
	if g.UpdatedAt != nil {
		item.UpdatedAt = g.UpdatedAt.UTC().Format(time.RFC3339)
	}
	if p := g.Properties; p != nil {
		item.Properties = &GroupDatadogProperties{
			APIURL:              p.APIURL,
			DatadogEnv:          p.DatadogEnv,
			DatadogService:      p.DatadogService,
			DatadogSite:         p.DatadogSite,
			DatadogTags:         p.DatadogTags,
			DatadogCIVisibility: p.DatadogCIVisibility,
			ArchiveTraceEvents:  p.ArchiveTraceEvents,
		}
		return item
	}
	// An older GitLab omits the nested object and sends the configuration
	// flat, which is what client-go's own deprecated fields decode. Reading
	// them here is what lets this type publish one shape without losing an
	// old server's answer. Such a payload never carried datadog_ci_visibility,
	// so that field reads false because the server said nothing about it.
	item.Properties = &GroupDatadogProperties{
		APIURL:         g.APIURL,         //nolint:staticcheck // SA1019: the flat fields are what an older server sends.
		DatadogEnv:     g.DatadogEnv,     //nolint:staticcheck // SA1019: the flat fields are what an older server sends.
		DatadogService: g.DatadogService, //nolint:staticcheck // SA1019: the flat fields are what an older server sends.
		DatadogSite:    g.DatadogSite,    //nolint:staticcheck // SA1019: the flat fields are what an older server sends.
		DatadogTags:    g.DatadogTags,    //nolint:staticcheck // SA1019: the flat fields are what an older server sends.
	}
	if g.ArchiveTraceEvents != nil { //nolint:staticcheck // SA1019: the flat fields are what an older server sends.
		item.Properties.ArchiveTraceEvents = *g.ArchiveTraceEvents //nolint:staticcheck // SA1019: the flat fields are what an older server sends.
	}
	return item
}

// GetGroupDatadog (read).

// GetGroupDatadogInput is the input for fetching the Datadog integration of a group.
type GetGroupDatadogInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
}

// GetGroupDatadogOutput is the output of [GetGroupDatadog].
type GetGroupDatadogOutput struct {
	toolutil.HintableOutput
	Integration GroupDatadogItem `json:"integration"`
}

// GetGroupDatadog retrieves the Datadog integration configured for a group.
// Requires Owner role and GitLab Premium/Ultimate (self-managed EE or GitLab.com).
func GetGroupDatadog(ctx context.Context, client *gitlabclient.Client, input GetGroupDatadogInput) (GetGroupDatadogOutput, error) {
	integration, _, err := client.GL().Integrations.GetGroupDatadogIntegration(string(input.GroupID), gl.WithContext(ctx))
	if err != nil {
		return GetGroupDatadogOutput{}, toolutil.WrapErrWithStatusHint("get_group_datadog_integration", err, http.StatusNotFound,
			"verify group_id with group.get; the Datadog integration must be active on the group; requires Owner role on the group and GitLab Premium/Ultimate")
	}
	if integration == nil {
		return GetGroupDatadogOutput{}, toolutil.WrapErrWithMessage("get_group_datadog_integration",
			errors.New("get_group_datadog_integration: response integration was nil"))
	}
	return GetGroupDatadogOutput{Integration: groupDatadogToItem(integration)}, nil
}

// SetGroupDatadog (mutate).

// SetGroupDatadogInput is the input for creating or updating the Datadog
// integration of a group. APIKey is required on every call, inheriting an
// ancestor's settings with UseInheritedSettings=true included; every other
// setting is optional.
type SetGroupDatadogInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	APIKey  string               `json:"api_key,omitempty" jsonschema:"Datadog API key (write-only. Never returned by the get endpoint). GitLab requires it on every update,required" secret:"true"`
	// The URL, the site and the three tags are pointers so the empty string
	// that removes one reaches GitLab. Integrations::Datadog validates the
	// tags not at all and the URL and the site allow_blank, requiring one of
	// the two, which it answers itself (app/models/integrations/datadog.rb,
	// issue 1306).
	APIURL               *string `json:"api_url,omitempty" jsonschema:"Datadog API URL (e.g. https://api.datadoghq.com). Pass an empty string to remove it, which GitLab accepts while datadog_site is set. Omit the field to leave it untouched" secret:"url"`
	DatadogEnv           *string `json:"datadog_env,omitempty" jsonschema:"Datadog env tag forwarded with every log/metric. Pass an empty string to remove it. Omit the field to leave it untouched"`
	DatadogService       *string `json:"datadog_service,omitempty" jsonschema:"Datadog service tag forwarded with every log/metric. Pass an empty string to remove it. Omit the field to leave it untouched"`
	DatadogSite          *string `json:"datadog_site,omitempty" jsonschema:"Datadog site (e.g. datadoghq.com, datadoghq.eu, us3.datadoghq.com, us5.datadoghq.com, ap1.datadoghq.com). Pass an empty string to remove it, which GitLab accepts while api_url is set. Omit the field to leave it untouched"`
	DatadogTags          *string `json:"datadog_tags,omitempty" jsonschema:"Comma-separated Datadog tags forwarded with every log/metric. Pass an empty string to remove them. Omit the field to leave them untouched"`
	DatadogCIVisibility  *bool   `json:"datadog_ci_visibility,omitempty" jsonschema:"Enable Datadog CI Visibility: forward pipeline/job data to Datadog CI Visibility"`
	ArchiveTraceEvents   *bool   `json:"archive_trace_events,omitempty" jsonschema:"Forward CI job trace events to Datadog"`
	UseInheritedSettings *bool   `json:"use_inherited_settings,omitempty" jsonschema:"Pass true to inherit the Datadog settings of the closest parent group that has them, or of the instance. GitLab then ignores every other value of the call. An integration that already inherits keeps doing so when this is omitted, so pass false to give the group its own settings"`
}

// SetGroupDatadogOutput is the output of [SetGroupDatadog].
type SetGroupDatadogOutput struct {
	toolutil.HintableOutput
	Integration GroupDatadogItem `json:"integration"`
}

// buildGroupDatadogOptions maps the tool input onto the SDK options struct.
// The API key, which SetGroupDatadog has already required, is always sent;
// every other field only when the caller set it, a nil pointer left out so an
// unset field is never overwritten server-side, and an empty text sent as the
// value that removes it (issue 1306).
func buildGroupDatadogOptions(input SetGroupDatadogInput) *gl.GroupDatadogIntegrationOptions {
	opts := &gl.GroupDatadogIntegrationOptions{
		APIKey:         new(input.APIKey),
		APIURL:         input.APIURL,
		DatadogEnv:     input.DatadogEnv,
		DatadogService: input.DatadogService,
		DatadogSite:    input.DatadogSite,
		DatadogTags:    input.DatadogTags,
	}
	if input.DatadogCIVisibility != nil {
		opts.DatadogCIVisibility = input.DatadogCIVisibility
	}
	if input.ArchiveTraceEvents != nil {
		opts.ArchiveTraceEvents = input.ArchiveTraceEvents
	}
	if input.UseInheritedSettings != nil {
		opts.UseInheritedSettings = input.UseInheritedSettings
	}
	return opts
}

// SetGroupDatadog creates or updates the Datadog integration for a group.
// Requires Owner role and GitLab Premium/Ultimate (self-managed EE or GitLab.com).
func SetGroupDatadog(ctx context.Context, client *gitlabclient.Client, input SetGroupDatadogInput) (SetGroupDatadogOutput, error) {
	// PUT /groups/:id/integrations/datadog requires api_key on every call,
	// inheriting an ancestor's settings included (requires in
	// lib/api/integrations/integratable_operations.rb), so a call without
	// one is refused here rather than by GitLab's 400.
	if input.APIKey == "" {
		return SetGroupDatadogOutput{}, toolutil.WrapErrWithMessage("set_group_datadog_integration",
			toolutil.ErrFieldRequired("api_key"))
	}

	integration, _, err := client.GL().Integrations.SetGroupDatadogIntegration(string(input.GroupID), buildGroupDatadogOptions(input), gl.WithContext(ctx))
	if err != nil {
		return SetGroupDatadogOutput{}, toolutil.WrapErrWithStatusHint("set_group_datadog_integration", err, http.StatusForbidden,
			"requires Owner role on the group and GitLab Premium/Ultimate (self-managed EE or GitLab.com); verify group_id with group.get")
	}
	if integration == nil {
		return SetGroupDatadogOutput{}, toolutil.WrapErrWithMessage("set_group_datadog_integration",
			errors.New("set_group_datadog_integration: response integration was nil"))
	}
	return SetGroupDatadogOutput{Integration: groupDatadogToItem(integration)}, nil
}

// DeleteGroupDatadog (destructive).

// DeleteGroupDatadogInput is the input for removing the Datadog integration from a group.
type DeleteGroupDatadogInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
}

// DeleteGroupDatadog removes the Datadog integration configuration from a group.
// Requires Owner role on the group; deletion is irreversible and clears the
// stored API key.
func DeleteGroupDatadog(ctx context.Context, client *gitlabclient.Client, input DeleteGroupDatadogInput) error {
	if _, err := client.GL().Integrations.DeleteGroupDatadogIntegration(string(input.GroupID), gl.WithContext(ctx)); err != nil {
		return toolutil.WrapErrWithStatusHint("delete_group_datadog_integration", err, http.StatusForbidden,
			"requires Owner role on the group and GitLab Premium/Ultimate (self-managed EE or GitLab.com); verify group_id with group.get; deletion is irreversible (the stored API key is cleared)")
	}
	return nil
}
