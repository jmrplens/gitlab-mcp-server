// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// streaming_filters.go narrows what a streaming destination is sent: to the
// event types on its allowlist, to every type but those on its denylist, and
// to the events of the groups and projects its namespace filters name. As
// with the destinations, the two scopes are two sets of GraphQL fields, so
// each handler names its own document and shares the rest.

package auditevents

import (
	"context"
	"fmt"
	"slices"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The labels the filter handlers report their errors under.
const (
	opStreamEventAllowAddGroup            = "audit_event_stream_event_allow_add_group"
	opStreamEventAllowAddInstance         = "audit_event_stream_event_allow_add_instance"
	opStreamEventAllowRemoveGroup         = "audit_event_stream_event_allow_remove_group"
	opStreamEventAllowRemoveInstance      = "audit_event_stream_event_allow_remove_instance"
	opStreamEventDenyAddGroup             = "audit_event_stream_event_deny_add_group"
	opStreamEventDenyAddInstance          = "audit_event_stream_event_deny_add_instance"
	opStreamEventDenyRemoveGroup          = "audit_event_stream_event_deny_remove_group"
	opStreamEventDenyRemoveInstance       = "audit_event_stream_event_deny_remove_instance"
	opStreamNamespaceFilterCreateGroup    = "audit_event_stream_namespace_filter_create_group"
	opStreamNamespaceFilterCreateInstance = "audit_event_stream_namespace_filter_create_instance"
	opStreamNamespaceFilterDeleteGroup    = "audit_event_stream_namespace_filter_delete_group"
	opStreamNamespaceFilterDeleteInstance = "audit_event_stream_namespace_filter_delete_instance"
)

// The models of the namespace filters of each scope, as their global IDs name
// them.
const (
	streamGroupNamespaceFilterType    = "AuditEvents::Group::NamespaceFilter"
	streamInstanceNamespaceFilterType = "AuditEvents::Instance::NamespaceFilter"
)

// The two lists of event types a destination has.
const (
	streamListAllow = "allow"
	streamListDeny  = "deny"
)

// What GitLab accepts of a list of event types: MAX_ARRAY_SIZE of
// Types::BaseArgument in one call, and the length its two models validate
// (at v19.7.0-ee).
const (
	streamMaxEventTypes      = 1000
	streamMaxEventTypeLength = 255
)

const mutationStreamEventAllowAddGroup = `
mutation($destinationId: AuditEventsGroupExternalStreamingDestinationID!, $eventTypeFilters: [String!]!) {
  auditEventsGroupDestinationEventsAdd(input: {destinationId: $destinationId, eventTypeFilters: $eventTypeFilters}) {
    errors
    eventTypeFilters
  }
}
`

const mutationStreamEventAllowAddInstance = `
mutation($destinationId: AuditEventsInstanceExternalStreamingDestinationID!, $eventTypeFilters: [String!]!) {
  auditEventsInstanceDestinationEventsAdd(input: {destinationId: $destinationId, eventTypeFilters: $eventTypeFilters}) {
    errors
    eventTypeFilters
  }
}
`

const mutationStreamEventAllowRemoveGroup = `
mutation($destinationId: AuditEventsGroupExternalStreamingDestinationID!, $eventTypeFilters: [String!]!) {
  auditEventsGroupDestinationEventsDelete(input: {destinationId: $destinationId, eventTypeFilters: $eventTypeFilters}) {
    errors
  }
}
`

const mutationStreamEventAllowRemoveInstance = `
mutation($destinationId: AuditEventsInstanceExternalStreamingDestinationID!, $eventTypeFilters: [String!]!) {
  auditEventsInstanceDestinationEventsDelete(input: {destinationId: $destinationId, eventTypeFilters: $eventTypeFilters}) {
    errors
  }
}
`

const mutationStreamEventDenyAddGroup = `
mutation($destinationId: AuditEventsGroupExternalStreamingDestinationID!, $eventTypeFilters: [String!]!) {
  auditEventsGroupDestinationDenylistEventsAdd(input: {destinationId: $destinationId, eventTypeFilters: $eventTypeFilters}) {
    errors
    eventTypeFilters
  }
}
`

const mutationStreamEventDenyAddInstance = `
mutation($destinationId: AuditEventsInstanceExternalStreamingDestinationID!, $eventTypeFilters: [String!]!) {
  auditEventsInstanceDestinationDenylistEventsAdd(input: {destinationId: $destinationId, eventTypeFilters: $eventTypeFilters}) {
    errors
    eventTypeFilters
  }
}
`

const mutationStreamEventDenyRemoveGroup = `
mutation($destinationId: AuditEventsGroupExternalStreamingDestinationID!, $eventTypeFilters: [String!]!) {
  auditEventsGroupDestinationDenylistEventsDelete(input: {destinationId: $destinationId, eventTypeFilters: $eventTypeFilters}) {
    errors
  }
}
`

const mutationStreamEventDenyRemoveInstance = `
mutation($destinationId: AuditEventsInstanceExternalStreamingDestinationID!, $eventTypeFilters: [String!]!) {
  auditEventsInstanceDestinationDenylistEventsDelete(input: {destinationId: $destinationId, eventTypeFilters: $eventTypeFilters}) {
    errors
  }
}
`

const mutationStreamNamespaceFilterCreateGroup = `
mutation($destinationId: AuditEventsGroupExternalStreamingDestinationID!, $namespacePath: String) {
  auditEventsGroupDestinationNamespaceFilterCreate(input: {destinationId: $destinationId, namespacePath: $namespacePath}) {
    errors
    namespaceFilter {
      id
      namespace {
        id
        fullPath
      }
    }
  }
}
`

const mutationStreamNamespaceFilterCreateInstance = `
mutation($destinationId: AuditEventsInstanceExternalStreamingDestinationID!, $namespacePath: String) {
  auditEventsInstanceDestinationNamespaceFilterCreate(input: {destinationId: $destinationId, namespacePath: $namespacePath}) {
    errors
    namespaceFilter {
      id
      namespace {
        id
        fullPath
      }
    }
  }
}
`

const mutationStreamNamespaceFilterDeleteGroup = `
mutation($namespaceFilterId: AuditEventsGroupNamespaceFilterID!) {
  auditEventsGroupDestinationNamespaceFilterDelete(input: {namespaceFilterId: $namespaceFilterId}) {
    errors
  }
}
`

const mutationStreamNamespaceFilterDeleteInstance = `
mutation($namespaceFilterId: AuditEventsInstanceNamespaceFilterID!) {
  auditEventsInstanceDestinationNamespaceFilterDelete(input: {namespaceFilterId: $namespaceFilterId}) {
    errors
  }
}
`

// StreamEventFiltersInput names a destination and the event types to put on
// one of its two lists or to take off it.
type StreamEventFiltersInput struct {
	DestinationID    toolutil.StringOrInt `json:"destination_id"     jsonschema:"ID of the destination: the number or the global ID the list of the same scope answers,required"`
	EventTypeFilters []string             `json:"event_type_filters" jsonschema:"Names of audit event types, for example project_created, up to 1000. GitLab refuses a name it does not define and then changes none of them,required"`
}

// StreamEventFiltersOutput is one of the two lists of a destination, as the
// call that added to it left it.
type StreamEventFiltersOutput struct {
	toolutil.HintableOutput
	DestinationID  int64  `json:"destination_id"`
	DestinationGID string `json:"destination_gid"`
	// List is allow for the types that alone are sent and deny for the ones
	// that never are.
	List string `json:"list"`
	// EventTypeFilters is the whole list, the types it already had included.
	EventTypeFilters []string `json:"event_type_filters"`
}

// StreamNamespaceFilterCreateInput narrows a destination to a group or a
// project.
type StreamNamespaceFilterCreateInput struct {
	DestinationID toolutil.StringOrInt `json:"destination_id" jsonschema:"ID of the destination: the number or the global ID the list of the same scope answers,required"`
	NamespacePath string               `json:"namespace_path" jsonschema:"Full path of the group or project whose events the destination is sent, for example my-group/my-project. A group brings its subgroups and projects,required"`
}

// StreamNamespaceFilterOutput is a new namespace filter and its destination.
type StreamNamespaceFilterOutput struct {
	toolutil.HintableOutput
	DestinationID  int64                 `json:"destination_id"`
	DestinationGID string                `json:"destination_gid"`
	Filter         StreamNamespaceFilter `json:"filter"`
}

// StreamNamespaceFilterDeleteInput names the namespace filter to delete.
type StreamNamespaceFilterDeleteInput struct {
	NamespaceFilterID toolutil.StringOrInt `json:"namespace_filter_id" jsonschema:"ID of the namespace filter, which is not the ID of its destination nor of the namespace: the number or the global ID in namespace_filters of the list of the same scope,required"`
}

// checkEventTypes refuses, under op, a list GitLab would refuse whole. Which
// names it defines is its own to say, since they change with every release.
func checkEventTypes(op string, types []string) error {
	if len(types) == 0 {
		return fmt.Errorf("%s: event_type_filters needs at least one event type; read their names with %s", op, actionKindCatalogList)
	}
	if len(types) > streamMaxEventTypes {
		return fmt.Errorf("%s: event_type_filters has %d event types, and GitLab takes %d in one call", op, len(types), streamMaxEventTypes)
	}
	for i, name := range types {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("%s: event_type_filters has an empty name in position %d", op, i+1)
		}
		if len([]rune(name)) > streamMaxEventTypeLength {
			return fmt.Errorf("%s: event_type_filters has a name in position %d longer than the %d characters GitLab stores", op, i+1, streamMaxEventTypeLength)
		}
	}
	return nil
}

// variables checks the input under op and returns what the mutation is sent.
func (i StreamEventFiltersInput) variables(op, model string) (map[string]any, error) {
	gid, err := streamID(op, "destination_id", model, i.DestinationID)
	if err != nil {
		return nil, err
	}
	err = checkEventTypes(op, i.EventTypeFilters)
	if err != nil {
		return nil, err
	}
	return map[string]any{"destinationId": gid, "eventTypeFilters": i.EventTypeFilters}, nil
}

// newVariables is variables for a call that adds to a list. A type named
// twice is refused here, since GitLab writes the first, refuses the second as
// already taken and then writes none.
func (i StreamEventFiltersInput) newVariables(op, model string) (map[string]any, error) {
	vars, err := i.variables(op, model)
	if err != nil {
		return nil, err
	}
	for n, name := range i.EventTypeFilters {
		if slices.Contains(i.EventTypeFilters[:n], name) {
			return nil, fmt.Errorf("%s: event_type_filters names %q twice", op, name)
		}
	}
	return vars, nil
}

// gqlStreamEventFilters is an answer to a mutation that adds to a list, its
// payload keyed by the mutation's root field.
type gqlStreamEventFilters struct {
	Data map[string]*struct {
		Errors           []string `json:"errors"`
		EventTypeFilters []string `json:"eventTypeFilters"`
	} `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// added publishes the list an answer holds, once nothing in it is a refusal.
// A null GitLab explained is none, as [writeRefusal] says.
func (a gqlStreamEventFilters) added(client *gitlabclient.Client, op, field, hint, list string, vars map[string]any, sendErr error) (StreamEventFiltersOutput, error) {
	if sendErr != nil {
		return StreamEventFiltersOutput{}, toolutil.WrapErrWithMessage(op, sendErr)
	}
	if err := writeRefusal(op, hint, a.Errors); err != nil {
		return StreamEventFiltersOutput{}, err
	}
	payload := a.Data[field]
	if payload == nil && len(a.Errors) == 0 {
		return StreamEventFiltersOutput{}, fmt.Errorf("%s: GitLab answered neither the list nor why. Suggestion: %s", op, hint)
	}
	if payload == nil {
		return StreamEventFiltersOutput{}, unreadWrite(client, op, "list of event types", a.Errors)
	}
	if err := toolutil.GraphQLMutationError(op, payload.Errors); err != nil {
		return StreamEventFiltersOutput{}, err
	}
	if payload.EventTypeFilters == nil {
		return StreamEventFiltersOutput{}, unreadWrite(client, op, "list of event types", a.Errors)
	}
	gid, _ := vars["destinationId"].(string)
	return StreamEventFiltersOutput{
		DestinationID: gidNumber(gid), DestinationGID: gid, List: list, EventTypeFilters: payload.EventTypeFilters,
	}, nil
}

// gqlStreamNamespaceFilterCreated is an answer to a mutation that adds a
// namespace filter, its payload keyed by the mutation's root field.
type gqlStreamNamespaceFilterCreated struct {
	Data map[string]*struct {
		Errors          []string                  `json:"errors"`
		NamespaceFilter *gqlStreamNamespaceFilter `json:"namespaceFilter"`
	} `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// created publishes the filter an answer holds, once nothing in it is a
// refusal. The namespace of a filter cannot be null, so GitLab answers a
// caller who may not read it with no filter and the error of that null, after
// it made the filter.
func (a gqlStreamNamespaceFilterCreated) created(client *gitlabclient.Client, op, field, hint string, vars map[string]any, sendErr error) (StreamNamespaceFilterOutput, error) {
	if sendErr != nil {
		return StreamNamespaceFilterOutput{}, toolutil.WrapErrWithMessage(op, sendErr)
	}
	if err := writeRefusal(op, hint, a.Errors); err != nil {
		return StreamNamespaceFilterOutput{}, err
	}
	payload := a.Data[field]
	if payload == nil && len(a.Errors) == 0 {
		return StreamNamespaceFilterOutput{}, fmt.Errorf("%s: GitLab answered neither the filter nor why. Suggestion: %s", op, hint)
	}
	if payload == nil {
		return StreamNamespaceFilterOutput{}, unreadWrite(client, op, "namespace filter", a.Errors)
	}
	if err := toolutil.GraphQLMutationError(op, payload.Errors); err != nil {
		return StreamNamespaceFilterOutput{}, err
	}
	if payload.NamespaceFilter == nil {
		return StreamNamespaceFilterOutput{}, unreadWrite(client, op, "namespace filter", a.Errors)
	}
	gid, _ := vars["destinationId"].(string)
	return StreamNamespaceFilterOutput{DestinationID: gidNumber(gid), DestinationGID: gid, Filter: payload.NamespaceFilter.publish()}, nil
}

// variables checks the input under op and returns what the mutation is sent.
// GitLab's schema lets the path out and its code then refuses the call, so it
// is required here.
func (i StreamNamespaceFilterCreateInput) variables(op, model string) (map[string]any, error) {
	gid, err := streamID(op, "destination_id", model, i.DestinationID)
	if err != nil {
		return nil, err
	}
	path := strings.TrimSpace(i.NamespacePath)
	if path == "" {
		return nil, toolutil.ErrRequiredString(op, "namespace_path")
	}
	return map[string]any{"destinationId": gid, "namespacePath": path}, nil
}

// StreamEventAllowAddGroup adds event types to the allowlist of a group's
// destination.
//
// Source: GitLab's GraphQL API,
// Mutation.auditEventsGroupDestinationEventsAdd.
func StreamEventAllowAddGroup(ctx context.Context, client *gitlabclient.Client, input StreamEventFiltersInput) (StreamEventFiltersOutput, error) {
	vars, err := input.newVariables(opStreamEventAllowAddGroup, streamGroupDestinationType)
	if err != nil {
		return StreamEventFiltersOutput{}, err
	}
	var answer gqlStreamEventFilters
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamEventAllowAddGroup, Variables: vars}, &answer, gl.WithContext(ctx))
	return answer.added(client, opStreamEventAllowAddGroup, "auditEventsGroupDestinationEventsAdd", streamGroupHint, streamListAllow, vars, sendErr)
}

// StreamEventAllowAddInstance adds event types to the allowlist of a
// destination of the instance.
//
// Source: GitLab's GraphQL API,
// Mutation.auditEventsInstanceDestinationEventsAdd.
func StreamEventAllowAddInstance(ctx context.Context, client *gitlabclient.Client, input StreamEventFiltersInput) (StreamEventFiltersOutput, error) {
	vars, err := input.newVariables(opStreamEventAllowAddInstance, streamInstanceDestinationType)
	if err != nil {
		return StreamEventFiltersOutput{}, err
	}
	var answer gqlStreamEventFilters
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamEventAllowAddInstance, Variables: vars}, &answer, gl.WithContext(ctx))
	return answer.added(client, opStreamEventAllowAddInstance, "auditEventsInstanceDestinationEventsAdd", streamInstanceHint, streamListAllow, vars, sendErr)
}

// StreamEventDenyAddGroup adds event types to the denylist of a group's
// destination. What GitLab answers is the one read of that list there is.
//
// Source: GitLab's GraphQL API,
// Mutation.auditEventsGroupDestinationDenylistEventsAdd.
func StreamEventDenyAddGroup(ctx context.Context, client *gitlabclient.Client, input StreamEventFiltersInput) (StreamEventFiltersOutput, error) {
	vars, err := input.newVariables(opStreamEventDenyAddGroup, streamGroupDestinationType)
	if err != nil {
		return StreamEventFiltersOutput{}, err
	}
	var answer gqlStreamEventFilters
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamEventDenyAddGroup, Variables: vars}, &answer, gl.WithContext(ctx))
	return answer.added(client, opStreamEventDenyAddGroup, "auditEventsGroupDestinationDenylistEventsAdd", streamGroupHint, streamListDeny, vars, sendErr)
}

// StreamEventDenyAddInstance adds event types to the denylist of a
// destination of the instance. What GitLab answers is the one read of that
// list there is.
//
// Source: GitLab's GraphQL API,
// Mutation.auditEventsInstanceDestinationDenylistEventsAdd.
func StreamEventDenyAddInstance(ctx context.Context, client *gitlabclient.Client, input StreamEventFiltersInput) (StreamEventFiltersOutput, error) {
	vars, err := input.newVariables(opStreamEventDenyAddInstance, streamInstanceDestinationType)
	if err != nil {
		return StreamEventFiltersOutput{}, err
	}
	var answer gqlStreamEventFilters
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamEventDenyAddInstance, Variables: vars}, &answer, gl.WithContext(ctx))
	return answer.added(client, opStreamEventDenyAddInstance, "auditEventsInstanceDestinationDenylistEventsAdd", streamInstanceHint, streamListDeny, vars, sendErr)
}

// gone is the answer of a removal: what refused it, or message once it was
// made.
func gone(refusal error, message string) (toolutil.DeleteOutput, error) {
	if refusal != nil {
		return toolutil.DeleteOutput{}, refusal
	}
	return toolutil.DeleteOutput{Status: "success", Message: message}, nil
}

// eventTypesRemoved says which types a call took off a list of the
// destination vars names, and after it what the destination is sent now.
func eventTypesRemoved(vars map[string]any, scope, list, after string) string {
	gid, _ := vars["destinationId"].(string)
	types, _ := vars["eventTypeFilters"].([]string)
	return fmt.Sprintf("Took %s off the %slist of audit event streaming destination %d of the %s. %s", strings.Join(types, ", "), list, gidNumber(gid), scope, after)
}

// What each removal leaves, which the count alone does not say.
const (
	streamAllowRemovedAfter = "While the allowlist is empty the destination is sent every type that is not on its denylist."
	streamDenyRemovedAfter  = "The destination is sent them again, unless its allowlist has other types."
)

// StreamEventAllowRemoveGroup takes event types off the allowlist of a
// group's destination.
//
// Source: GitLab's GraphQL API,
// Mutation.auditEventsGroupDestinationEventsDelete.
func StreamEventAllowRemoveGroup(ctx context.Context, client *gitlabclient.Client, input StreamEventFiltersInput) (toolutil.DeleteOutput, error) {
	vars, err := input.variables(opStreamEventAllowRemoveGroup, streamGroupDestinationType)
	if err != nil {
		return toolutil.DeleteOutput{}, err
	}
	var answer gqlStreamErrors
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamEventAllowRemoveGroup, Variables: vars}, &answer, gl.WithContext(ctx))
	err = answer.done(opStreamEventAllowRemoveGroup, "auditEventsGroupDestinationEventsDelete", streamGroupHint, sendErr)
	return gone(err, eventTypesRemoved(vars, "group", streamListAllow, streamAllowRemovedAfter))
}

// StreamEventAllowRemoveInstance takes event types off the allowlist of a
// destination of the instance.
//
// Source: GitLab's GraphQL API,
// Mutation.auditEventsInstanceDestinationEventsDelete.
func StreamEventAllowRemoveInstance(ctx context.Context, client *gitlabclient.Client, input StreamEventFiltersInput) (toolutil.DeleteOutput, error) {
	vars, err := input.variables(opStreamEventAllowRemoveInstance, streamInstanceDestinationType)
	if err != nil {
		return toolutil.DeleteOutput{}, err
	}
	var answer gqlStreamErrors
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamEventAllowRemoveInstance, Variables: vars}, &answer, gl.WithContext(ctx))
	err = answer.done(opStreamEventAllowRemoveInstance, "auditEventsInstanceDestinationEventsDelete", streamInstanceHint, sendErr)
	return gone(err, eventTypesRemoved(vars, "instance", streamListAllow, streamAllowRemovedAfter))
}

// StreamEventDenyRemoveGroup takes event types off the denylist of a group's
// destination.
//
// Source: GitLab's GraphQL API,
// Mutation.auditEventsGroupDestinationDenylistEventsDelete.
func StreamEventDenyRemoveGroup(ctx context.Context, client *gitlabclient.Client, input StreamEventFiltersInput) (toolutil.DeleteOutput, error) {
	vars, err := input.variables(opStreamEventDenyRemoveGroup, streamGroupDestinationType)
	if err != nil {
		return toolutil.DeleteOutput{}, err
	}
	var answer gqlStreamErrors
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamEventDenyRemoveGroup, Variables: vars}, &answer, gl.WithContext(ctx))
	err = answer.done(opStreamEventDenyRemoveGroup, "auditEventsGroupDestinationDenylistEventsDelete", streamGroupHint, sendErr)
	return gone(err, eventTypesRemoved(vars, "group", streamListDeny, streamDenyRemovedAfter))
}

// StreamEventDenyRemoveInstance takes event types off the denylist of a
// destination of the instance.
//
// Source: GitLab's GraphQL API,
// Mutation.auditEventsInstanceDestinationDenylistEventsDelete.
func StreamEventDenyRemoveInstance(ctx context.Context, client *gitlabclient.Client, input StreamEventFiltersInput) (toolutil.DeleteOutput, error) {
	vars, err := input.variables(opStreamEventDenyRemoveInstance, streamInstanceDestinationType)
	if err != nil {
		return toolutil.DeleteOutput{}, err
	}
	var answer gqlStreamErrors
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamEventDenyRemoveInstance, Variables: vars}, &answer, gl.WithContext(ctx))
	err = answer.done(opStreamEventDenyRemoveInstance, "auditEventsInstanceDestinationDenylistEventsDelete", streamInstanceHint, sendErr)
	return gone(err, eventTypesRemoved(vars, "instance", streamListDeny, streamDenyRemovedAfter))
}

// StreamNamespaceFilterCreateGroup narrows a group's destination to the
// events of one of its subgroups or projects, beside those it already has.
//
// Source: GitLab's GraphQL API,
// Mutation.auditEventsGroupDestinationNamespaceFilterCreate.
func StreamNamespaceFilterCreateGroup(ctx context.Context, client *gitlabclient.Client, input StreamNamespaceFilterCreateInput) (StreamNamespaceFilterOutput, error) {
	vars, err := input.variables(opStreamNamespaceFilterCreateGroup, streamGroupDestinationType)
	if err != nil {
		return StreamNamespaceFilterOutput{}, err
	}
	var answer gqlStreamNamespaceFilterCreated
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamNamespaceFilterCreateGroup, Variables: vars}, &answer, gl.WithContext(ctx))
	return answer.created(client, opStreamNamespaceFilterCreateGroup, "auditEventsGroupDestinationNamespaceFilterCreate", streamGroupHint, vars, sendErr)
}

// StreamNamespaceFilterCreateInstance narrows a destination of the instance
// to the events of one group or project, beside those it already has.
//
// Source: GitLab's GraphQL API,
// Mutation.auditEventsInstanceDestinationNamespaceFilterCreate.
func StreamNamespaceFilterCreateInstance(ctx context.Context, client *gitlabclient.Client, input StreamNamespaceFilterCreateInput) (StreamNamespaceFilterOutput, error) {
	vars, err := input.variables(opStreamNamespaceFilterCreateInstance, streamInstanceDestinationType)
	if err != nil {
		return StreamNamespaceFilterOutput{}, err
	}
	var answer gqlStreamNamespaceFilterCreated
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamNamespaceFilterCreateInstance, Variables: vars}, &answer, gl.WithContext(ctx))
	return answer.created(client, opStreamNamespaceFilterCreateInstance, "auditEventsInstanceDestinationNamespaceFilterCreate", streamInstanceHint, vars, sendErr)
}

// StreamNamespaceFilterDeleteGroup deletes a namespace filter of a group's
// destination.
//
// Source: GitLab's GraphQL API,
// Mutation.auditEventsGroupDestinationNamespaceFilterDelete.
func StreamNamespaceFilterDeleteGroup(ctx context.Context, client *gitlabclient.Client, input StreamNamespaceFilterDeleteInput) (toolutil.DeleteOutput, error) {
	gid, err := streamID(opStreamNamespaceFilterDeleteGroup, "namespace_filter_id", streamGroupNamespaceFilterType, input.NamespaceFilterID)
	if err != nil {
		return toolutil.DeleteOutput{}, err
	}
	var answer gqlStreamErrors
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamNamespaceFilterDeleteGroup, Variables: map[string]any{"namespaceFilterId": gid}}, &answer, gl.WithContext(ctx))
	err = answer.done(opStreamNamespaceFilterDeleteGroup, "auditEventsGroupDestinationNamespaceFilterDelete", streamGroupHint, sendErr)
	return gone(err, namespaceFilterDeleted(gid, "group"))
}

// StreamNamespaceFilterDeleteInstance deletes a namespace filter of a
// destination of the instance.
//
// Source: GitLab's GraphQL API,
// Mutation.auditEventsInstanceDestinationNamespaceFilterDelete.
func StreamNamespaceFilterDeleteInstance(ctx context.Context, client *gitlabclient.Client, input StreamNamespaceFilterDeleteInput) (toolutil.DeleteOutput, error) {
	gid, err := streamID(opStreamNamespaceFilterDeleteInstance, "namespace_filter_id", streamInstanceNamespaceFilterType, input.NamespaceFilterID)
	if err != nil {
		return toolutil.DeleteOutput{}, err
	}
	var answer gqlStreamErrors
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: mutationStreamNamespaceFilterDeleteInstance, Variables: map[string]any{"namespaceFilterId": gid}}, &answer, gl.WithContext(ctx))
	err = answer.done(opStreamNamespaceFilterDeleteInstance, "auditEventsInstanceDestinationNamespaceFilterDelete", streamInstanceHint, sendErr)
	return gone(err, namespaceFilterDeleted(gid, "instance"))
}

// namespaceFilterDeleted says which filter went and what its destination is
// sent when it was the last.
func namespaceFilterDeleted(gid, scope string) string {
	return fmt.Sprintf("Deleted namespace filter %d of an audit event streaming destination of the %s. "+
		"A destination with no namespace filter left is sent the events of every group and project of its scope.", gidNumber(gid), scope)
}
