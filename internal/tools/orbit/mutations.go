// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package orbit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The operations each Orbit mutation reports a failure under.
const (
	orbitUpdateOp             = "orbit_update"
	orbitStartTrialOp         = "orbit_start_trial"
	orbitInstanceStartTrialOp = "orbit_instance_start_trial"
	orbitExcludeGroupOp       = "orbit_exclude_group"
	orbitUnexcludeGroupOp     = "orbit_unexclude_group"
	orbitUpdateSettingsOp     = "orbit_update_settings"
)

// MutationGroup is the group a group-scoped Orbit mutation returns, GitLab's
// Group as the mutation payloads select it. It is what GitLab answered the
// write with, so a caller can confirm the mutation named the group it meant.
type MutationGroup struct {
	// FullPath is the group's full path, for example "gitlab-org".
	FullPath string `json:"full_path,omitempty"`
	// Name is the group's display name.
	Name string `json:"name,omitempty"`
	// WebURL is the group's page on GitLab.
	WebURL string `json:"web_url,omitempty"`
}

// gqlMutationGroup is a Group as the group-scoped mutation payloads select it,
// under the names [MutationGroup] publishes.
type gqlMutationGroup struct {
	FullPath string `json:"full_path"`
	Name     string `json:"name"`
	WebURL   string `json:"web_url"`
}

// convertMutationGroup projects a selected group into [MutationGroup], nil for
// a payload that answered the group null (a write GitLab ran but would not read
// the object back to the token).
func convertMutationGroup(group *gqlMutationGroup) *MutationGroup {
	if group == nil {
		return nil
	}
	return &MutationGroup{FullPath: group.FullPath, Name: group.Name, WebURL: group.WebURL}
}

// gqlGroupMutationPayload is the payload every group-scoped Orbit mutation
// returns: the user errors and the group, selected under [MutationGroup]'s
// names.
type gqlGroupMutationPayload struct {
	Errors []string          `json:"errors"`
	Group  *gqlMutationGroup `json:"group"`
}

// gqlGroupMutationResponse is an answer to a group-scoped Orbit mutation, the
// payload keyed by the mutation's root field so one shape decodes every one.
// Each handler sends its own request, so the 1:1 audit sees each mutation as
// its own GraphQL operation; [finishGroupMutation] is the shared result reading.
type gqlGroupMutationResponse struct {
	Data   map[string]*gqlGroupMutationPayload `json:"data"`
	Errors []toolutil.GraphQLError             `json:"errors"`
}

// finishGroupMutation reads the answer to a group-scoped Orbit mutation the
// caller has sent. sendErr is what the request returned, rootField the
// mutation's root field, and whatCommitted names what the write changed for the
// unavailable message. A group answered null is the committed-without-object
// case (issue 1103): a fine-grained token that ran the write and cannot read
// the group back (reading it needs read_group) is told the write probably
// committed, and a classic session keeps the group null.
func finishGroupMutation(client *gitlabclient.Client, op, rootField, whatCommitted string, sendErr error, resp gqlGroupMutationResponse) (*MutationGroup, error) {
	if sendErr != nil {
		return nil, wrapOrbitErr(op, sendErr)
	}
	if err := toolutil.GraphQLTopLevelError(op, resp.Errors); err != nil {
		return nil, err
	}
	payload := resp.Data[rootField]
	if payload == nil {
		return nil, errOrbitUnavailable(op, whatCommitted, orbitUnavailableHint)
	}
	if err := toolutil.GraphQLMutationError(op, payload.Errors); err != nil {
		return nil, err
	}
	if payload.Group == nil {
		if unconfirmed := client.Authority().UnconfirmedWrite(op, "group", nil); unconfirmed != nil {
			return nil, unconfirmed
		}
	}
	return convertMutationGroup(payload.Group), nil
}

// UpdateInput turns Orbit on or off for a top-level group.
type UpdateInput struct {
	// GroupPath is the full path of the top-level group, for example
	// "gitlab-org".
	GroupPath string `json:"group_path" jsonschema:"Full path of the top-level group to turn Orbit on or off for, for example gitlab-org,required"`
	// Enabled is whether Orbit is turned on (true) or off (false) for the
	// group. It is a pointer so a missing value is refused rather than read as
	// false.
	Enabled *bool `json:"enabled" jsonschema:"Whether to turn Orbit on (true) or off (false) for the group,required"`
}

// UpdateOutput is the group orbitUpdate returned, with the state it was set to.
type UpdateOutput struct {
	toolutil.HintableOutput
	// Group is the group GitLab answered the mutation with.
	Group *MutationGroup `json:"group,omitempty"`
	// Enabled is the state Orbit was set to for the group, echoed from the
	// request since the mutation committed it.
	Enabled bool `json:"enabled"`
}

// mutationOrbitUpdate turns Orbit on or off for a top-level group, GitLab's
// Mutation.orbitUpdate. The group is selected under the names [MutationGroup]
// publishes.
const mutationOrbitUpdate = `
mutation OrbitUpdate($groupPath: ID!, $enabled: Boolean!) {
  orbitUpdate(input: {groupPath: $groupPath, enabled: $enabled}) {
    errors
    group {
      full_path: fullPath
      name
      web_url: webUrl
    }
  }
}
`

// Update turns Orbit on or off for a top-level group on GitLab.com.
//
// Source: GitLab's GraphQL API, Mutation.orbitUpdate, which a fine-grained
// token reaches with update_knowledge_graph_setting on the group. Turning
// Orbit on begins indexing the whole top-level group and draws on its Orbit
// credits, so the action is destructive and confirmed before it runs.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (UpdateOutput, error) {
	if err := ctx.Err(); err != nil {
		return UpdateOutput{}, err
	}
	groupPath := strings.TrimSpace(input.GroupPath)
	if groupPath == "" {
		return UpdateOutput{}, toolutil.ErrFieldRequired("group_path")
	}
	if input.Enabled == nil {
		return UpdateOutput{}, toolutil.ErrFieldRequired("enabled")
	}
	variables := map[string]any{"groupPath": groupPath, "enabled": *input.Enabled}
	var resp gqlGroupMutationResponse
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationOrbitUpdate, Variables: variables}, &resp, gl.WithContext(ctx))
	group, err := finishGroupMutation(client, orbitUpdateOp, "orbitUpdate", "the Orbit setting of "+groupPath, sendErr, resp)
	if err != nil {
		return UpdateOutput{}, err
	}
	return UpdateOutput{Group: group, Enabled: *input.Enabled}, nil
}

// StartTrialInput starts the Orbit trial of a top-level group.
type StartTrialInput struct {
	// GroupPath is the full path of the top-level group, for example
	// "gitlab-org".
	GroupPath string `json:"group_path" jsonschema:"Full path of the top-level group to start the Orbit trial for, for example gitlab-org,required"`
}

// StartTrialOutput is the group orbitStartTrial returned.
type StartTrialOutput struct {
	toolutil.HintableOutput
	// Group is the group GitLab answered the mutation with.
	Group *MutationGroup `json:"group,omitempty"`
}

// mutationOrbitStartTrial starts a top-level group's Orbit trial, GitLab's
// Mutation.orbitStartTrial.
const mutationOrbitStartTrial = `
mutation OrbitStartTrial($groupPath: ID!) {
  orbitStartTrial(input: {groupPath: $groupPath}) {
    errors
    group {
      full_path: fullPath
      name
      web_url: webUrl
    }
  }
}
`

// StartTrial starts the Orbit trial of a top-level group on GitLab.com.
//
// Source: GitLab's GraphQL API, Mutation.orbitStartTrial, which a fine-grained
// token reaches with start_orbit_trial on the group. A trial GitLab meters in
// credits begins, so the action is destructive and confirmed before it runs.
func StartTrial(ctx context.Context, client *gitlabclient.Client, input StartTrialInput) (StartTrialOutput, error) {
	if err := ctx.Err(); err != nil {
		return StartTrialOutput{}, err
	}
	groupPath := strings.TrimSpace(input.GroupPath)
	if groupPath == "" {
		return StartTrialOutput{}, toolutil.ErrFieldRequired("group_path")
	}
	variables := map[string]any{"groupPath": groupPath}
	var resp gqlGroupMutationResponse
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationOrbitStartTrial, Variables: variables}, &resp, gl.WithContext(ctx))
	group, err := finishGroupMutation(client, orbitStartTrialOp, "orbitStartTrial", "the Orbit trial of "+groupPath, sendErr, resp)
	if err != nil {
		return StartTrialOutput{}, err
	}
	return StartTrialOutput{Group: group}, nil
}

// InstanceStartTrialInput starts the instance's Orbit trial. It takes no
// parameters.
type InstanceStartTrialInput struct{}

// InstanceStartTrialOutput is the Orbit access orbitInstanceStartTrial
// returned.
type InstanceStartTrialOutput struct {
	toolutil.HintableOutput
	// Access is the instance's Orbit access state after the trial started,
	// GitLab's OrbitAccess.
	Access *GraphStatusAccess `json:"access,omitempty"`
}

// gqlOrbitInstanceStartTrial decodes an answer to
// [mutationOrbitInstanceStartTrial].
type gqlOrbitInstanceStartTrial struct {
	Data struct {
		OrbitInstanceStartTrial *struct {
			Errors []string           `json:"errors"`
			Access *GraphStatusAccess `json:"access"`
		} `json:"orbitInstanceStartTrial"`
	} `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// mutationOrbitInstanceStartTrial starts the instance's Orbit trial on
// self-managed and Dedicated, GitLab's Mutation.orbitInstanceStartTrial. The
// access is selected under the names [GraphStatusAccess] publishes.
const mutationOrbitInstanceStartTrial = `
mutation OrbitInstanceStartTrial {
  orbitInstanceStartTrial(input: {}) {
    errors
    access {
      state
      reason
      turn_on_denial_reason: turnOnDenialReason
    }
  }
}
`

// InstanceStartTrial starts the instance's Orbit trial.
//
// Source: GitLab's GraphQL API, Mutation.orbitInstanceStartTrial, which an
// administrator of a self-managed or Dedicated instance reaches with
// start_orbit_trial on the instance. A trial GitLab meters in credits begins,
// so the action is destructive and confirmed before it runs.
func InstanceStartTrial(ctx context.Context, client *gitlabclient.Client, _ InstanceStartTrialInput) (InstanceStartTrialOutput, error) {
	if err := ctx.Err(); err != nil {
		return InstanceStartTrialOutput{}, err
	}
	var resp gqlOrbitInstanceStartTrial
	if _, err := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationOrbitInstanceStartTrial}, &resp, gl.WithContext(ctx)); err != nil {
		return InstanceStartTrialOutput{}, wrapOrbitErr(orbitInstanceStartTrialOp, err)
	}
	if err := toolutil.GraphQLTopLevelError(orbitInstanceStartTrialOp, resp.Errors); err != nil {
		return InstanceStartTrialOutput{}, err
	}
	payload := resp.Data.OrbitInstanceStartTrial
	if payload == nil {
		return InstanceStartTrialOutput{}, errOrbitUnavailable(orbitInstanceStartTrialOp, "the instance Orbit trial", orbitUnavailableHint)
	}
	if err := toolutil.GraphQLMutationError(orbitInstanceStartTrialOp, payload.Errors); err != nil {
		return InstanceStartTrialOutput{}, err
	}
	return InstanceStartTrialOutput{Access: payload.Access}, nil
}

// ExcludeGroupInput excludes a top-level group from Orbit's automatic
// indexing.
type ExcludeGroupInput struct {
	// GroupPath is the full path of the top-level group, for example
	// "gitlab-org".
	GroupPath string `json:"group_path" jsonschema:"Full path of the top-level group to exclude from Orbit automatic indexing, for example gitlab-org,required"`
}

// ExcludeGroupOutput is the group orbitExcludedGroupCreate returned.
type ExcludeGroupOutput struct {
	toolutil.HintableOutput
	// Group is the group GitLab answered the mutation with.
	Group *MutationGroup `json:"group,omitempty"`
}

// mutationOrbitExcludedGroupCreate excludes a top-level group from automatic
// indexing, GitLab's Mutation.orbitExcludedGroupCreate.
const mutationOrbitExcludedGroupCreate = `
mutation OrbitExcludedGroupCreate($groupPath: ID!) {
  orbitExcludedGroupCreate(input: {groupPath: $groupPath}) {
    errors
    group {
      full_path: fullPath
      name
      web_url: webUrl
    }
  }
}
`

// ExcludeGroup excludes a top-level group from Orbit's automatic indexing.
//
// Source: GitLab's GraphQL API, Mutation.orbitExcludedGroupCreate, which an
// administrator reaches with update_knowledge_graph_setting on the instance.
// It stops Orbit indexing a whole top-level group, so the action is
// destructive and confirmed before it runs.
func ExcludeGroup(ctx context.Context, client *gitlabclient.Client, input ExcludeGroupInput) (ExcludeGroupOutput, error) {
	if err := ctx.Err(); err != nil {
		return ExcludeGroupOutput{}, err
	}
	groupPath := strings.TrimSpace(input.GroupPath)
	if groupPath == "" {
		return ExcludeGroupOutput{}, toolutil.ErrFieldRequired("group_path")
	}
	variables := map[string]any{"groupPath": groupPath}
	var resp gqlGroupMutationResponse
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationOrbitExcludedGroupCreate, Variables: variables}, &resp, gl.WithContext(ctx))
	group, err := finishGroupMutation(client, orbitExcludeGroupOp, "orbitExcludedGroupCreate", "the Orbit exclusion of "+groupPath, sendErr, resp)
	if err != nil {
		return ExcludeGroupOutput{}, err
	}
	return ExcludeGroupOutput{Group: group}, nil
}

// UnexcludeGroupInput lifts a top-level group's exclusion from Orbit's
// automatic indexing.
type UnexcludeGroupInput struct {
	// GroupPath is the full path of the top-level group, for example
	// "gitlab-org".
	GroupPath string `json:"group_path" jsonschema:"Full path of the top-level group to lift the Orbit exclusion from, for example gitlab-org,required"`
}

// UnexcludeGroupOutput is the group orbitExcludedGroupDestroy returned.
type UnexcludeGroupOutput struct {
	toolutil.HintableOutput
	// Group is the group GitLab answered the mutation with.
	Group *MutationGroup `json:"group,omitempty"`
}

// mutationOrbitExcludedGroupDestroy lifts a top-level group's exclusion from
// automatic indexing, GitLab's Mutation.orbitExcludedGroupDestroy.
const mutationOrbitExcludedGroupDestroy = `
mutation OrbitExcludedGroupDestroy($groupPath: ID!) {
  orbitExcludedGroupDestroy(input: {groupPath: $groupPath}) {
    errors
    group {
      full_path: fullPath
      name
      web_url: webUrl
    }
  }
}
`

// UnexcludeGroup lifts a top-level group's exclusion from Orbit's automatic
// indexing.
//
// Source: GitLab's GraphQL API, Mutation.orbitExcludedGroupDestroy, which an
// administrator reaches with update_knowledge_graph_setting on the instance.
// It restores automatic indexing, so it is not destructive.
func UnexcludeGroup(ctx context.Context, client *gitlabclient.Client, input UnexcludeGroupInput) (UnexcludeGroupOutput, error) {
	if err := ctx.Err(); err != nil {
		return UnexcludeGroupOutput{}, err
	}
	groupPath := strings.TrimSpace(input.GroupPath)
	if groupPath == "" {
		return UnexcludeGroupOutput{}, toolutil.ErrFieldRequired("group_path")
	}
	variables := map[string]any{"groupPath": groupPath}
	var resp gqlGroupMutationResponse
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationOrbitExcludedGroupDestroy, Variables: variables}, &resp, gl.WithContext(ctx))
	group, err := finishGroupMutation(client, orbitUnexcludeGroupOp, "orbitExcludedGroupDestroy", "the Orbit exclusion of "+groupPath, sendErr, resp)
	if err != nil {
		return UnexcludeGroupOutput{}, err
	}
	return UnexcludeGroupOutput{Group: group}, nil
}

// AgentSettings are the user's Orbit agent settings, GitLab's
// UserPreferences.orbitSettings. Each is a pointer so a key GitLab did not
// send is absent rather than read as false.
type AgentSettings struct {
	// Enabled is whether Orbit is enabled for the user.
	Enabled *bool `json:"enabled,omitempty"`
	// OrbitAgentEnabled is whether the Orbit agent is enabled.
	OrbitAgentEnabled *bool `json:"orbit_agent_enabled,omitempty"`
	// OrbitAgenticChatEnabled is whether Orbit agentic chat is enabled.
	OrbitAgenticChatEnabled *bool `json:"orbit_agentic_chat_enabled,omitempty"`
	// OrbitOtherFoundationalAgentsEnabled is whether Orbit's other foundational
	// agents are enabled.
	OrbitOtherFoundationalAgentsEnabled *bool `json:"orbit_other_foundational_agents_enabled,omitempty"`
	// OrbitCustomAgentsEnabled is whether Orbit custom agents are enabled.
	OrbitCustomAgentsEnabled *bool `json:"orbit_custom_agents_enabled,omitempty"`
}

// UpdateSettingsInput sets the user's Orbit agent settings. Each field is
// optional; the ones a request gives are the ones it changes.
type UpdateSettingsInput struct {
	// Enabled turns Orbit on or off for the user.
	Enabled *bool `json:"enabled,omitempty" jsonschema:"Whether Orbit is enabled for the user."`
	// OrbitAgentEnabled turns the Orbit agent on or off.
	OrbitAgentEnabled *bool `json:"orbit_agent_enabled,omitempty" jsonschema:"Whether the Orbit agent is enabled."`
	// OrbitAgenticChatEnabled turns Orbit agentic chat on or off.
	OrbitAgenticChatEnabled *bool `json:"orbit_agentic_chat_enabled,omitempty" jsonschema:"Whether Orbit agentic chat is enabled."`
	// OrbitOtherFoundationalAgentsEnabled turns Orbit's other foundational
	// agents on or off.
	OrbitOtherFoundationalAgentsEnabled *bool `json:"orbit_other_foundational_agents_enabled,omitempty" jsonschema:"Whether Orbit's other foundational agents are enabled."`
	// OrbitCustomAgentsEnabled turns Orbit custom agents on or off.
	OrbitCustomAgentsEnabled *bool `json:"orbit_custom_agents_enabled,omitempty" jsonschema:"Whether Orbit custom agents are enabled."`
}

// toMap renders the settings a request set as the orbitSettings JSON object
// the mutation sends, with only the keys the caller gave.
func (s UpdateSettingsInput) toMap() map[string]any {
	settings := map[string]any{}
	if s.Enabled != nil {
		settings["enabled"] = *s.Enabled
	}
	if s.OrbitAgentEnabled != nil {
		settings["orbit_agent_enabled"] = *s.OrbitAgentEnabled
	}
	if s.OrbitAgenticChatEnabled != nil {
		settings["orbit_agentic_chat_enabled"] = *s.OrbitAgenticChatEnabled
	}
	if s.OrbitOtherFoundationalAgentsEnabled != nil {
		settings["orbit_other_foundational_agents_enabled"] = *s.OrbitOtherFoundationalAgentsEnabled
	}
	if s.OrbitCustomAgentsEnabled != nil {
		settings["orbit_custom_agents_enabled"] = *s.OrbitCustomAgentsEnabled
	}
	return settings
}

// UpdateSettingsOutput is the user's Orbit settings after the update.
type UpdateSettingsOutput struct {
	toolutil.HintableOutput
	// Settings are the user's Orbit agent settings GitLab answered the mutation
	// with.
	Settings *AgentSettings `json:"settings,omitempty"`
}

// gqlUserPreferencesUpdate decodes an answer to
// [mutationUserPreferencesUpdate]. The orbitSettings field is a JSON scalar,
// read whole and parsed into [AgentSettings].
type gqlUserPreferencesUpdate struct {
	Data struct {
		UserPreferencesUpdate *struct {
			Errors          []string `json:"errors"`
			UserPreferences *struct {
				OrbitSettings json.RawMessage `json:"orbitSettings"`
			} `json:"userPreferences"`
		} `json:"userPreferencesUpdate"`
	} `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// mutationUserPreferencesUpdate sets the user's Orbit agent settings, GitLab's
// Mutation.userPreferencesUpdate. The orbitSettings answered is a JSON scalar.
const mutationUserPreferencesUpdate = `
mutation OrbitUpdateSettings($orbitSettings: JSON) {
  userPreferencesUpdate(input: {orbitSettings: $orbitSettings}) {
    errors
    userPreferences {
      orbitSettings
    }
  }
}
`

// UpdateSettings sets the user's Orbit agent settings on GitLab.com.
//
// Source: GitLab's GraphQL API, Mutation.userPreferencesUpdate, which a
// fine-grained token reaches with update_user_preference. It changes the
// token user's own preference and is not destructive.
func UpdateSettings(ctx context.Context, client *gitlabclient.Client, input UpdateSettingsInput) (UpdateSettingsOutput, error) {
	if err := ctx.Err(); err != nil {
		return UpdateSettingsOutput{}, err
	}
	settings := input.toMap()
	if len(settings) == 0 {
		return UpdateSettingsOutput{}, errors.New("set at least one Orbit setting to change")
	}
	var resp gqlUserPreferencesUpdate
	variables := map[string]any{"orbitSettings": settings}
	if _, err := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationUserPreferencesUpdate, Variables: variables}, &resp, gl.WithContext(ctx)); err != nil {
		return UpdateSettingsOutput{}, wrapOrbitErr(orbitUpdateSettingsOp, err)
	}
	if err := toolutil.GraphQLTopLevelError(orbitUpdateSettingsOp, resp.Errors); err != nil {
		return UpdateSettingsOutput{}, err
	}
	payload := resp.Data.UserPreferencesUpdate
	if payload == nil {
		return UpdateSettingsOutput{}, errOrbitUnavailable(orbitUpdateSettingsOp, "the Orbit settings", orbitUnavailableHint)
	}
	if err := toolutil.GraphQLMutationError(orbitUpdateSettingsOp, payload.Errors); err != nil {
		return UpdateSettingsOutput{}, err
	}
	// Reading the returned preferences needs read_user_preference, which GitLab
	// checks only after the write runs, so a fine-grained token that updated the
	// settings and cannot read them back is told so rather than handed an empty
	// answer (issue 1103); a classic session keeps the empty answer.
	if payload.UserPreferences == nil {
		if unconfirmed := client.Authority().UnconfirmedWrite(orbitUpdateSettingsOp, "user preferences", nil); unconfirmed != nil {
			return UpdateSettingsOutput{}, unconfirmed
		}
	}
	out := UpdateSettingsOutput{}
	if payload.UserPreferences != nil && len(payload.UserPreferences.OrbitSettings) > 0 {
		var parsed AgentSettings
		if err := json.Unmarshal(payload.UserPreferences.OrbitSettings, &parsed); err != nil {
			return UpdateSettingsOutput{}, fmt.Errorf("%s: decode the orbitSettings GitLab answered: %w", orbitUpdateSettingsOp, err)
		}
		out.Settings = &parsed
	}
	return out, nil
}
