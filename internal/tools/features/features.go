// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package features

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Types.

// GateItem represents a gate on a feature flag.
type GateItem struct {
	Key   string `json:"key"`
	Value any    `json:"value"`
}

// DefinitionItem represents a feature definition.
type DefinitionItem struct {
	Name            string `json:"name"`
	IntroducedByURL string `json:"introduced_by_url,omitempty"`
	RolloutIssueURL string `json:"rollout_issue_url,omitempty"`
	Milestone       string `json:"milestone,omitempty"`
	LogStateChanges bool   `json:"log_state_changes"`
	Type            string `json:"type,omitempty"`
	Group           string `json:"group,omitempty"`
	DefaultEnabled  bool   `json:"default_enabled"`
	// FeatureIssueURL and IntendedToRolloutBy are the issue tracking the flag
	// and the milestone it is meant to be gone by.
	FeatureIssueURL     string `json:"feature_issue_url,omitempty"`
	IntendedToRolloutBy string `json:"intended_to_rollout_by,omitempty"`
}

// FeatureItem represents a feature flag.
type FeatureItem struct {
	Name       string          `json:"name"`
	State      string          `json:"state"`
	Gates      []GateItem      `json:"gates,omitempty"`
	Definition *DefinitionItem `json:"definition,omitempty"`
}

// ListInput is the input for listing features.
type ListInput struct{}

// ListOutput is the output for listing features.
type ListOutput struct {
	toolutil.HintableOutput
	Features []FeatureItem `json:"features"`
}

// ListDefinitionsInput is the input for listing feature definitions.
type ListDefinitionsInput struct{}

// ListDefinitionsOutput is the output for listing feature definitions.
type ListDefinitionsOutput struct {
	toolutil.HintableOutput
	Definitions []DefinitionItem `json:"definitions"`
}

// SetInput is the input for setting a feature flag.
type SetInput struct {
	Name         string `json:"name"          jsonschema:"Feature flag name,required"`
	Value        any    `json:"value"         jsonschema:"Value to set (true, false, integer percentage, or string),required"`
	Key          string `json:"key,omitempty"            jsonschema:"Gate key (percentage_of_actors or percentage_of_time)"`
	FeatureGroup string `json:"feature_group,omitempty"  jsonschema:"Feature group name"`
	User         string `json:"user,omitempty"           jsonschema:"GitLab username"`
	Group        string `json:"group,omitempty"          jsonschema:"GitLab group path"`
	Namespace    string `json:"namespace,omitempty"      jsonschema:"GitLab namespace path"`
	Project      string `json:"project,omitempty"        jsonschema:"Project path, namespace and project joined by a slash, such as gitlab-org/gitlab-foss. Separate several paths with commas"`
	Repository   string `json:"repository,omitempty"     jsonschema:"GitLab repository path"`
	Force        bool   `json:"force,omitempty"          jsonschema:"Force the change even if the flag is read-only"`

	Organization toolutil.StringOrInt `json:"organization,omitempty" jsonschema:"Organization ID or path, such as 1 or default. Separate several with commas. Not with key. Needs GitLab 19.2 or later: an older one ignores it and can set the flag for everyone, so the call is refused there, and where the version cannot be read"`
	Runner       toolutil.StringOrInt `json:"runner,omitempty"      jsonschema:"Runner ID. Separate several with commas. Not with key. Needs GitLab 18.9 or later: an older one ignores it and can set the flag for everyone, so the call is refused there, and where the version cannot be read"`
	Endpoint     string               `json:"endpoint,omitempty"     jsonschema:"Caller ID of the code path to set the flag for, such as GET /api/v4/projects/:id or ProjectsController#show. GitLab takes any text here, so a misspelled one is accepted and matches nothing. Separate several with commas. Not with key. Needs GitLab 19.0 or later: an older one ignores it and can set the flag for everyone, so the call is refused there, and where the version cannot be read"`
}

// SetOutput is the output for setting a feature flag.
type SetOutput struct {
	toolutil.HintableOutput
	Feature FeatureItem `json:"feature"`
}

// DeleteInput is the input for deleting a feature flag.
type DeleteInput struct {
	Name string `json:"name" jsonschema:"Feature flag name to delete,required"`
}

// Helpers.

// toGateItem converts the GitLab API response to the tool output format.
func toGateItem(g gl.Gate) GateItem {
	return GateItem{Key: g.Key, Value: g.Value}
}

// toDefinitionItem converts the GitLab API response to the tool output format,
// filling from the decoded definition and from what the capture read beside
// it.
func toDefinitionItem(d *gl.FeatureDefinition, extra toolutil.FeatureDefinitionExtra) *DefinitionItem {
	if d == nil {
		return nil
	}
	item := definitionItem(*d, extra)
	return &item
}

// definitionItem is the same conversion by value, for the list of definitions,
// which has no pointer to guard.
func definitionItem(d gl.FeatureDefinition, extra toolutil.FeatureDefinitionExtra) DefinitionItem {
	return DefinitionItem{
		Name:                d.Name,
		IntroducedByURL:     d.IntroducedByURL,
		RolloutIssueURL:     d.RolloutIssueURL,
		Milestone:           d.Milestone,
		LogStateChanges:     d.LogStateChanges,
		Type:                d.Type,
		Group:               d.Group,
		DefaultEnabled:      d.DefaultEnabled,
		FeatureIssueURL:     extra.FeatureIssueURL,
		IntendedToRolloutBy: extra.IntendedToRolloutBy,
	}
}

// toFeatureItem converts the GitLab API response to the tool output format.
func toFeatureItem(f *gl.Feature, extra toolutil.FeatureExtra) FeatureItem {
	gates := make([]GateItem, 0, len(f.Gates))
	for _, g := range f.Gates {
		gates = append(gates, toGateItem(g))
	}
	return FeatureItem{
		Name:       f.Name,
		State:      f.State,
		Gates:      gates,
		Definition: toDefinitionItem(f.Definition, extra.Definition),
	}
}

// Handlers.

// List retrieves all feature flags.
func List(ctx context.Context, client *gitlabclient.Client, _ ListInput) (ListOutput, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	features, _, err := client.GL().Features.ListFeatures(gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("feature_list", err, http.StatusForbidden,
			"requires administrator access; feature flags are instance-wide on self-managed; only set features (not all definitions) are returned. Use feature_list_definitions for the catalog")
	}
	extras, err := toolutil.CapturedFeatures(captured, len(features))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("feature_list", err)
	}

	items := make([]FeatureItem, 0, len(features))
	for i, f := range features {
		items = append(items, toFeatureItem(f, extras[i]))
	}
	return ListOutput{Features: items}, nil
}

// ListDefinitions retrieves all feature definitions.
func ListDefinitions(ctx context.Context, client *gitlabclient.Client, _ ListDefinitionsInput) (ListDefinitionsOutput, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	defs, _, err := client.GL().Features.ListFeatureDefinitions(gl.WithContext(ctx))
	if err != nil {
		return ListDefinitionsOutput{}, toolutil.WrapErrWithStatusHint("feature_list_definitions", err, http.StatusForbidden,
			"requires administrator access; returns the full catalog of available feature flags including not-yet-set ones")
	}
	extras, err := toolutil.CapturedFeatureDefinitions(captured, len(defs))
	if err != nil {
		return ListDefinitionsOutput{}, toolutil.WrapErr("feature_list_definitions", err)
	}

	items := make([]DefinitionItem, 0, len(defs))
	for i, d := range defs {
		items = append(items, definitionItem(*d, extras[i]))
	}
	return ListDefinitionsOutput{Definitions: items}, nil
}

// checkScopesAreRead refuses an organization, an endpoint or a runner on an
// instance not known to read it, before anything is sent. lib/feature.rb
// counts a runner as a scope from 18.9.0, an endpoint from 19.0.0 and an
// organization from 19.2.0, and lib/api/features.rb drops a parameter it does
// not declare, so an older instance that is given no other scope sets the
// flag for everyone and answers with success. One that is given another scope
// as well would drop the newer one without a word, so that call is refused
// too. The newest release asked for decides, with one read of the version,
// and a call naming none of the three reads none.
func checkScopesAreRead(ctx context.Context, client *gitlabclient.Client, input SetInput) error {
	var given []string
	var major, minor int
	for _, scope := range []struct {
		name, value  string
		major, minor int
	}{ // the newest release first
		{"organization", string(input.Organization), 19, 2},
		{"endpoint", input.Endpoint, 19, 0},
		{"runner", string(input.Runner), 18, 9},
	} {
		if scope.value == "" {
			continue
		}
		if len(given) == 0 {
			major, minor = scope.major, scope.minor
		}
		given = append(given, fmt.Sprintf("%s from %d.%d", scope.name, scope.major, scope.minor))
	}
	if len(given) == 0 {
		return nil
	}
	reads, instance := client.RunsRelease(ctx, major, minor)
	if reads {
		return nil
	}
	return fmt.Errorf("feature_set: nothing was set: GitLab reads %s, an older one ignores the scope and can set the flag for everyone, and %s. Send only scopes this instance reads: an older one reads user, group, project, namespace, repository and feature_group",
		strings.Join(given, " and "), instance)
}

// Set creates or updates a feature flag. A scope the caller left empty is
// left out of the request, which client-go's SetFeatureFlagOptions does from
// v3.34.0: GitLab counts a scope that is present as given,
// and refuses two of them together as mutually exclusive. A scope the
// instance is not known to read is refused before the request
// ([checkScopesAreRead]).
func Set(ctx context.Context, client *gitlabclient.Client, input SetInput) (SetOutput, error) {
	if err := checkScopesAreRead(ctx, client, input); err != nil {
		return SetOutput{}, err
	}
	opts := &gl.SetFeatureFlagOptions{
		Value:        input.Value,
		Key:          input.Key,
		FeatureGroup: input.FeatureGroup,
		User:         input.User,
		Group:        input.Group,
		Namespace:    input.Namespace,
		Project:      input.Project,
		Repository:   input.Repository,
		Force:        input.Force,
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	feature, _, err := client.GL().Features.SetFeatureFlag(input.Name, opts, gl.WithContext(ctx), toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{
		"organization": string(input.Organization),
		"runner":       string(input.Runner),
		"endpoint":     input.Endpoint,
	}))
	if err != nil {
		return SetOutput{}, toolutil.WrapErrWithStatusHint("feature_set", err, http.StatusBadRequest,
			"requires administrator access; value can be 0/1, true/false, or 0-100 percentage; key goes with none of feature_group, user, group, namespace, project, repository, organization, runner and endpoint; each of those but feature_group and endpoint must name something that exists")
	}
	extra, err := toolutil.CapturedFeature(captured)
	if err != nil {
		return SetOutput{}, toolutil.WrapErr("feature_set", err)
	}
	return SetOutput{Feature: toFeatureItem(feature, extra)}, nil
}

// Delete removes a feature flag.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	_, err := client.GL().Features.DeleteFeatureFlag(input.Name, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("feature_delete", err, http.StatusForbidden,
			"requires administrator access; verify name with admin.feature_list; deletion resets the feature flag to its default state")
	}
	return nil
}

// Markdown formatters.

// formatGates renders the result as a formatted string.
func formatGates(gates []GateItem) string {
	if len(gates) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(gates))
	for _, g := range gates {
		parts = append(parts, fmt.Sprintf("%s=%v", g.Key, g.Value))
	}
	return strings.Join(parts, ", ")
}
