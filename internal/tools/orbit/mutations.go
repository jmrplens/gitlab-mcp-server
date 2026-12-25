// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package orbit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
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
		return nil, wrapWriteErr(op, sendErr)
	}
	if err := writeTopLevelError(op, resp.Errors); err != nil {
		return nil, err
	}
	payload := resp.Data[rootField]
	if payload == nil {
		return nil, errOrbitUnavailable(op, whatCommitted, writeUnavailableHint(op))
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

// The hints the administrator writes are answered with when GitLab refuses
// them: the instance class, the role and the instance conditions GitLab offers
// each under (ee/app/policies/ee/global_policy.rb at v19.6.1-ee, issue 2083).
// The two excluded-group writes answer a group_path that names no group with
// the same sentence as a refusal (they raise_resource_not_available_error!
// after Group.find_by_full_path), so their hint names that cause first.
// Every other Orbit write is GitLab.com's and keeps [orbitUnavailableHint].
const (
	orbitExclusionHint = "GitLab answers the same way when group_path names no group on the instance as when it refuses the write: " +
		"it offers the Orbit excluded-group writes only on a self-managed or Dedicated instance, to an administrator, " +
		"when the instance's Orbit service is configured and a Premium or Ultimate license or the orbit_promo add-on makes it eligible for Orbit; " +
		"check that group_path is the full path of an existing top-level group, that the token's user is an administrator, and the license with admin.license_get"
	orbitInstanceTrialHint = "GitLab offers the instance Orbit trial only on a self-managed or Dedicated instance, to an administrator, " +
		"when the instance's Orbit service is configured and its online cloud license is for Premium or Ultimate without the orbit_promo add-on; " +
		"check that the token's user is an administrator, and the license with admin.license_get"
)

// adminWriteHints maps the operation of each administrator write to the hint
// a refusal of it is answered with.
var adminWriteHints = map[string]string{
	orbitInstanceStartTrialOp: orbitInstanceTrialHint,
	orbitExcludeGroupOp:       orbitExclusionHint,
	orbitUnexcludeGroupOp:     orbitExclusionHint,
}

// writeUnavailableHint is the hint an Orbit write GitLab answered null is
// answered with: the administrator write's conditions, or for any other write
// where Orbit is served.
func writeUnavailableHint(op string) string {
	if hint, admin := adminWriteHints[op]; admin {
		return hint
	}
	return orbitUnavailableHint
}

// wrapWriteErr is [wrapOrbitErr] for an Orbit write, whose 404 an
// administrator write answers with its own conditions rather than with the
// availability hint, which names GitLab.com. A permission refusal is not
// looked for here: every Orbit write goes to the GraphQL endpoint, whose 401
// and 403 [toolutil.IsPermissionRefusal] never reads as one, and GitLab
// refuses the writes themselves inside a 200 ([writeTopLevelError]).
func wrapWriteErr(op string, err error) error {
	hint, admin := adminWriteHints[op]
	if admin && toolutil.IsHTTPStatus(err, http.StatusNotFound) {
		return toolutil.WrapErrWithHint(op, err, hint)
	}
	return wrapOrbitErr(op, err)
}

// resourceUnavailableMessage is the sentence GitLab's GraphQL API answers a
// field with when the caller lacks the permission it authorizes
// (Gitlab::Graphql::Authorize::AuthorizeResource::RESOURCE_ACCESS_ERROR). It
// is the same for every missing permission, so only the handler, which knows
// what its mutation authorizes, can say what was missing.
const resourceUnavailableMessage = "The resource that you are attempting to access does not exist or you don't have permission to perform this action"

// writeTopLevelError is [toolutil.GraphQLTopLevelError] for an Orbit write. An
// administrator write GitLab refused with [resourceUnavailableMessage] is
// answered with the conditions GitLab offers it under as well; a fine-grained
// token's refusal, which GitLab words differently and which names what the
// grant lacks, is passed on as it is.
func writeTopLevelError(op string, responseErrors []toolutil.GraphQLError) error {
	err := toolutil.GraphQLTopLevelError(op, responseErrors)
	hint, admin := adminWriteHints[op]
	if err == nil || !admin {
		return err
	}
	for _, responseError := range responseErrors {
		if strings.TrimSpace(responseError.Message) == resourceUnavailableMessage {
			return fmt.Errorf("%w. Suggestion: %s", err, hint)
		}
	}
	return err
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
	// Trial is the trial that started, with its last day and its credits,
	// beside the access as graph_status publishes a group's. GitLab answers it
	// to a caller who may read the trial, and the credits only where it shows
	// them.
	Trial *GraphStatusTrial `json:"trial,omitempty"`
}

// gqlInstanceAccess is the instance's access as GitLab nests it, with the
// trial inside.
type gqlInstanceAccess struct {
	GraphStatusAccess
	Trial *GraphStatusTrial `json:"trial"`
}

// gqlOrbitInstanceStartTrial decodes an answer to
// [mutationOrbitInstanceStartTrial].
type gqlOrbitInstanceStartTrial struct {
	Data struct {
		OrbitInstanceStartTrial *struct {
			Errors []string           `json:"errors"`
			Access *gqlInstanceAccess `json:"access"`
		} `json:"orbitInstanceStartTrial"`
	} `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// mutationOrbitInstanceStartTrial starts the instance's Orbit trial on
// self-managed and Dedicated, GitLab's Mutation.orbitInstanceStartTrial. The
// access and the trial are selected under the names [GraphStatusAccess] and
// [GraphStatusTrial] publish. GitLab has had the mutation since 19.6 and the
// trial of an access since 19.5, so the trial refuses no instance that has the
// mutation.
const mutationOrbitInstanceStartTrial = `
mutation OrbitInstanceStartTrial {
  orbitInstanceStartTrial(input: {}) {
    errors
    access {
      state
      reason
      turn_on_denial_reason: turnOnDenialReason
      trial {
        state
        expires_on: expiresOn
        credits {
          remaining
          total
        }
        offer {
          duration_days: durationDays
          initial_credits: initialCredits
        }
      }
    }
  }
}
`

// InstanceStartTrial starts the instance's Orbit trial.
//
// Source: GitLab's GraphQL API, Mutation.orbitInstanceStartTrial, which an
// administrator of a self-managed or Dedicated instance reaches with
// start_orbit_trial on the instance. GitLab enables that permission only off
// GitLab.com, for an instance whose Orbit service is configured and whose
// online cloud license is eligible for the trial (orbit_instance_trial_offered
// in ee/app/policies/ee/global_policy.rb), so the action is offered on a
// self-managed connection alone. A trial GitLab bills to the instance and
// meters in credits begins, so the action is destructive and confirmed before
// it runs.
func InstanceStartTrial(ctx context.Context, client *gitlabclient.Client, _ InstanceStartTrialInput) (InstanceStartTrialOutput, error) {
	if err := ctx.Err(); err != nil {
		return InstanceStartTrialOutput{}, err
	}
	var resp gqlOrbitInstanceStartTrial
	if _, err := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationOrbitInstanceStartTrial}, &resp, gl.WithContext(ctx)); err != nil {
		return InstanceStartTrialOutput{}, wrapWriteErr(orbitInstanceStartTrialOp, err)
	}
	if err := writeTopLevelError(orbitInstanceStartTrialOp, resp.Errors); err != nil {
		return InstanceStartTrialOutput{}, err
	}
	payload := resp.Data.OrbitInstanceStartTrial
	if payload == nil {
		return InstanceStartTrialOutput{}, errOrbitUnavailable(orbitInstanceStartTrialOp, "the instance Orbit trial", writeUnavailableHint(orbitInstanceStartTrialOp))
	}
	if err := toolutil.GraphQLMutationError(orbitInstanceStartTrialOp, payload.Errors); err != nil {
		return InstanceStartTrialOutput{}, err
	}
	if payload.Access == nil {
		return InstanceStartTrialOutput{}, nil
	}
	return InstanceStartTrialOutput{Access: &payload.Access.GraphStatusAccess, Trial: payload.Access.Trial}, nil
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
// GitLab prevents that permission on GitLab.com and on an instance whose Orbit
// service is not configured or whose license makes it ineligible
// (ee/app/policies/ee/global_policy.rb), so the action is offered on a
// self-managed connection alone. GitLab's hourly indexing run
// (Analytics::KnowledgeGraph::AutoIndexWorker) then turns Orbit off for the
// whole top-level group, so the action is destructive and confirmed before it
// runs.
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
// administrator reaches with update_knowledge_graph_setting on the instance,
// under the conditions [ExcludeGroup] names, on a self-managed connection
// alone. It deletes the exclusion and indexes nothing itself: on an instance
// that indexes every top-level group automatically, the next hourly run turns
// Orbit on for the group, which a self-managed instance indexes without
// spending credits. Nothing is lost, so it is not destructive.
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
	// GoverningNamespaceID chooses the group the user's Orbit queries are
	// billed to.
	GoverningNamespaceID *int64 `json:"governing_namespace_id,omitempty" jsonschema:"Numeric ID of the top-level group the user's Orbit queries are billed to. It must be a group the user is a member of with Orbit on; a query refused with billing_namespace_required lists the ones to choose from."`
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
	// GoverningNamespace is the group the user's Orbit queries are billed to:
	// the one the user chose, or the only one they can choose. It is absent when
	// GitLab has none to bill.
	GoverningNamespace *GoverningNamespace `json:"governing_namespace,omitempty"`
}

// GoverningNamespace is the group a user's Orbit queries are billed to.
type GoverningNamespace struct {
	// ID is the group's ID, the one governing_namespace_id takes.
	ID int64 `json:"id"`
	// FullPath is the group's full path.
	FullPath string `json:"full_path"`
	// Name is the group's display name.
	Name string `json:"name"`
}

// gqlGoverningNamespace is a Namespace as [mutationUserPreferencesUpdate]
// selects it, its ID a global ID.
type gqlGoverningNamespace struct {
	ID       string `json:"id"`
	FullPath string `json:"fullPath"`
	Name     string `json:"name"`
}

// convertGoverningNamespace publishes the billing group GitLab answered, nil
// when it answered none.
func convertGoverningNamespace(namespace *gqlGoverningNamespace) (*GoverningNamespace, error) {
	if namespace == nil {
		return nil, nil //nolint:nilnil // no billing group is GitLab's answer, not a failure
	}
	_, id, err := toolutil.ParseGID(namespace.ID)
	if err != nil {
		return nil, fmt.Errorf("%s: read the billing group GitLab answered: %w", orbitUpdateSettingsOp, err)
	}
	return &GoverningNamespace{ID: id, FullPath: namespace.FullPath, Name: namespace.Name}, nil
}

// gqlUserPreferencesUpdate decodes an answer to
// [mutationUserPreferencesUpdate]. The orbitSettings field is a JSON scalar,
// read whole and parsed into [AgentSettings].
type gqlUserPreferencesUpdate struct {
	Data struct {
		UserPreferencesUpdate *struct {
			Errors          []string `json:"errors"`
			UserPreferences *struct {
				OrbitSettings      json.RawMessage        `json:"orbitSettings"`
				GoverningNamespace *gqlGoverningNamespace `json:"knowledgeGraphGoverningNamespace"`
			} `json:"userPreferences"`
		} `json:"userPreferencesUpdate"`
	} `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// mutationUserPreferencesUpdate sets the user's Orbit agent settings and the
// group their queries are billed to, GitLab's Mutation.userPreferencesUpdate.
// The orbitSettings answered is a JSON scalar. A variable the request leaves
// out leaves its input field out, and GitLab changes only the fields it is
// given.
const mutationUserPreferencesUpdate = `
mutation OrbitUpdateSettings($orbitSettings: JSON, $governingNamespaceId: Int) {
  userPreferencesUpdate(input: {orbitSettings: $orbitSettings, knowledgeGraphGoverningNamespaceId: $governingNamespaceId}) {
    errors
    userPreferences {
      orbitSettings
      knowledgeGraphGoverningNamespace {
        id
        fullPath
        name
      }
    }
  }
}
`

// UpdateSettings sets the user's Orbit agent settings, and the group their
// Orbit queries are billed to, on GitLab.com. GitLab refuses a group it does
// not list among the ones to choose from, with the field's name.
//
// Source: GitLab's GraphQL API, Mutation.userPreferencesUpdate, which a
// fine-grained token reaches with update_user_preference. It changes the
// token user's own preference and is not destructive.
func UpdateSettings(ctx context.Context, client *gitlabclient.Client, input UpdateSettingsInput) (UpdateSettingsOutput, error) {
	if err := ctx.Err(); err != nil {
		return UpdateSettingsOutput{}, err
	}
	variables := map[string]any{}
	if settings := input.toMap(); len(settings) > 0 {
		variables["orbitSettings"] = settings
	}
	if input.GoverningNamespaceID != nil {
		if *input.GoverningNamespaceID <= 0 {
			return UpdateSettingsOutput{}, toolutil.ErrRequiredInt64(orbitUpdateSettingsOp, "governing_namespace_id")
		}
		variables["governingNamespaceId"] = *input.GoverningNamespaceID
	}
	if len(variables) == 0 {
		return UpdateSettingsOutput{}, errors.New("set at least one Orbit setting to change")
	}
	var resp gqlUserPreferencesUpdate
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
	if payload.UserPreferences == nil {
		return out, nil
	}
	if len(payload.UserPreferences.OrbitSettings) > 0 {
		var parsed AgentSettings
		if err := json.Unmarshal(payload.UserPreferences.OrbitSettings, &parsed); err != nil {
			return UpdateSettingsOutput{}, fmt.Errorf("%s: decode the orbitSettings GitLab answered: %w", orbitUpdateSettingsOp, err)
		}
		out.Settings = &parsed
	}
	namespace, err := convertGoverningNamespace(payload.UserPreferences.GoverningNamespace)
	if err != nil {
		return UpdateSettingsOutput{}, err
	}
	out.GoverningNamespace = namespace
	return out, nil
}
