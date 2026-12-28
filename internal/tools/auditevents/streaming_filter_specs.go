// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// streaming_filter_specs.go describes the actions over the filters of a
// streaming destination and the list of the event types they name.

package auditevents

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical action IDs of the filters and of the event types.
const (
	actionKindCatalogList                = "audit_event.kind_catalog_list"
	actionStreamEventAllowAddGroup       = "audit_event.stream_event_allow_add_group"
	actionStreamEventAllowRemoveGroup    = "audit_event.stream_event_allow_remove_group"
	actionStreamEventDenyAddGroup        = "audit_event.stream_event_deny_add_group"
	actionStreamEventDenyRemoveGroup     = "audit_event.stream_event_deny_remove_group"
	actionStreamNamespaceCreateGroup     = "audit_event.stream_namespace_filter_create_group"
	actionStreamNamespaceDeleteGroup     = "audit_event.stream_namespace_filter_delete_group"
	actionStreamEventAllowAddInstance    = "audit_event.stream_event_allow_add_instance"
	actionStreamEventAllowRemoveInstance = "audit_event.stream_event_allow_remove_instance"
	actionStreamEventDenyAddInstance     = "audit_event.stream_event_deny_add_instance"
	actionStreamEventDenyRemoveInstance  = "audit_event.stream_event_deny_remove_instance"
	actionStreamNamespaceCreateInstance  = "audit_event.stream_namespace_filter_create_instance"
	actionStreamNamespaceDeleteInstance  = "audit_event.stream_namespace_filter_delete_instance"
)

// toolKindCatalogList is the individual tool of the list of event types.
const toolKindCatalogList = "gitlab_audit_event_kind_catalog_list"

// definitionSpecs is the list of the audit event types, which GitLab
// documents as Premium
// (doc/user/compliance/audit_event_types.md at v19.7.0-ee). It is not named
// for the types or the definitions, and its aliases say kind: with the words
// "event type" in them, find would put it ahead of the audit events themselves
// for "list audit events by event type".
func definitionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{toolutil.NewReadActionSpec("kind_catalog_list", toolutil.RouteAction(client, DefinitionList), toolutil.ActionSpecOptions{
		Aliases:        []string{toolKindCatalogList, "show each kind of audit event", "audit event kind names", "audit event kind to filter a stream by"},
		Tags:           []string{"audit", "event", "audit_event_type"},
		Usage:          "List every audit event type this GitLab defines, with what it records, whether it is saved and streamed, and the release that added it. Use it to find the names the event filters of a streaming destination take, or to tell what GitLab audits. A type that is not saved never shows in the audit event lists: only a streaming destination receives it. There are several hundred, so page with first and after. Requires GitLab Premium or Ultimate.",
		RelatedActions: []string{actionStreamEventAllowAddGroup, actionStreamEventAllowAddInstance, actionListGroup, actionListInstance},
		OpenWorld:      true,
		Edition:        "premium",
		OwnerPackage:   "auditevents",
		IndividualTool: toolutil.IndividualToolSpec{
			Name: toolKindCatalogList, Title: toolutil.TitleFromName(toolKindCatalogList),
			Description: "List the audit event types GitLab defines. Returns: each type's name, description, feature category, release, and whether it is saved and streamed, with pagination cursors. See also: gitlab_list_group_audit_events, gitlab_audit_event_stream_event_allow_add_group.",
		},
	})}
}

// streamFilterSpecs are the actions over the event and namespace filters of
// the streaming destinations of a group and of the instance.
func streamFilterSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		streamFilterAddSpec("stream_event_allow_add_group", toolutil.RouteAction(client, StreamEventAllowAddGroup)),
		toolutil.NewDeleteActionSpec("stream_event_allow_remove_group", toolutil.DestructiveAction(client, StreamEventAllowRemoveGroup), streamFilterOptions("stream_event_allow_remove_group")),
		streamFilterAddSpec("stream_event_deny_add_group", toolutil.RouteAction(client, StreamEventDenyAddGroup)),
		toolutil.NewDeleteActionSpec("stream_event_deny_remove_group", toolutil.DestructiveAction(client, StreamEventDenyRemoveGroup), streamFilterOptions("stream_event_deny_remove_group")),
		streamFilterAddSpec("stream_namespace_filter_create_group", toolutil.RouteAction(client, StreamNamespaceFilterCreateGroup)),
		toolutil.NewDeleteActionSpec("stream_namespace_filter_delete_group", toolutil.DestructiveAction(client, StreamNamespaceFilterDeleteGroup), streamFilterOptions("stream_namespace_filter_delete_group")),
		streamFilterAddSpec("stream_event_allow_add_instance", toolutil.RouteAction(client, StreamEventAllowAddInstance)),
		toolutil.NewDeleteActionSpec("stream_event_allow_remove_instance", toolutil.DestructiveAction(client, StreamEventAllowRemoveInstance), streamFilterOptions("stream_event_allow_remove_instance")),
		streamFilterAddSpec("stream_event_deny_add_instance", toolutil.RouteAction(client, StreamEventDenyAddInstance)),
		toolutil.NewDeleteActionSpec("stream_event_deny_remove_instance", toolutil.DestructiveAction(client, StreamEventDenyRemoveInstance), streamFilterOptions("stream_event_deny_remove_instance")),
		streamFilterAddSpec("stream_namespace_filter_create_instance", toolutil.RouteAction(client, StreamNamespaceFilterCreateInstance)),
		toolutil.NewDeleteActionSpec("stream_namespace_filter_delete_instance", toolutil.DestructiveAction(client, StreamNamespaceFilterDeleteInstance), streamFilterOptions("stream_namespace_filter_delete_instance")),
	}
}

// streamFilterOptions fills the metadata of one filter action from
// streamFilterMeta.
func streamFilterOptions(name string) toolutil.ActionSpecOptions {
	return streamSpecOptions(name, streamFilterMeta[name])
}

// streamFilterAddSpec is the spec of an action that adds a filter. It adds a
// record and is destructive all the same: a type denied stops being sent, the
// first type allowed and the first namespace stop everything else, and no
// call sends later the events held back meanwhile.
func streamFilterAddSpec(name string, route toolutil.ActionRoute) toolutil.ActionSpec {
	options := streamFilterOptions(name)
	options.Destructive = true
	return toolutil.NewCreateActionSpec(name, route, options)
}

// What the usages of both scopes say in the same words.
const (
	streamAllowAddUsage        = " GitLab adds none of them when one is not a type it defines, is already on this list or is on the denylist. Returns the whole allowlist. Destructive: an empty allowlist lets every type through, so the first type added stops all the others, and the events held back are never sent later, so confirm with the user first." + streamFiltersSince
	streamAllowRemoveUsage     = " GitLab removes none of them when one is not on the list. Destructive: the events of those types stop, unless the allowlist is left empty, and then the destination is sent every type again, so confirm with the user first." + streamFiltersSince
	streamDenyAddUsage         = " GitLab adds none of them when one is not a type it defines or is already on either list. Returns the whole denylist, which no other action shows. Destructive: the events of those types stop at once and are never sent later, which leaves a gap in the trail the receiver keeps, so confirm with the user first."
	streamDenyRemoveUsage      = " GitLab removes none of them when one is not on the list, and no action reads the list alone: the answer that added a type to it is what shows it. Destructive: the destination is sent the events of those types again, unless its allowlist has other types, so confirm with the user first."
	streamNamespaceCreateUsage = " A group brings its subgroups and projects, a project itself alone, and an event that belongs to neither is always sent. A destination takes up to 5. Destructive: the first filter stops the events of every other group and project, which are never sent later, so confirm with the user first." + streamFiltersSince
	streamNamespaceDeleteUsage = " Destructive: the events of that group or project stop, unless it was the last filter, and then the destination is sent those of every group and project of its scope again, so confirm with the user first." + streamFiltersSince
	// streamFiltersSince is the release that applies the allowlist and the
	// namespace filters. An older one stores them and sends every event.
	streamFiltersSince = " GitLab applies this filter from 18.6. On an older one the call succeeds and no event is held back, unless 18.4 or 18.5 has the audit_events_fix_streaming_filters feature flag on."
	// streamGroupDenylistSince says the same of the denylist of a group: 19.1
	// has the mutations, and its flag is off by default until 19.2.
	streamGroupDenylistSince    = " Needs GitLab 19.1 or later. On 19.1 the call succeeds and no event is held back unless the audit_event_type_denylist feature flag is on, as it is by default from 19.2."
	streamInstanceDenylistSince = " Needs GitLab 19.6 or later."
)

// The guidance of the parameters the filters take.
var (
	streamEventTypesGuidance = toolutil.ParameterGuidance{
		SemanticRole:     "audit_event_type_names",
		ValueSource:      "The name of each type from " + actionKindCatalogList + ".",
		ExampleBinding:   `params.event_type_filters:["project_created","member_created"]`,
		CommonConfusions: []string{"A type is named as GitLab defines it, in lower case with underscores, and not by its description or its feature category."},
	}
	streamNamespacePathGuidance = toolutil.ParameterGuidance{
		SemanticRole:     "namespace_path",
		ValueSource:      "Full path of a group or a project.",
		ExampleBinding:   `params.namespace_path:"my-group/my-project"`,
		CommonConfusions: []string{"A numeric ID is not a path, and a user's personal namespace is refused. For a group's destination it has to be in the same top-level group."},
	}
	streamGroupFilterGuidance    = streamNamespaceFilterGuidance(actionStreamListGroup)
	streamInstanceFilterGuidance = streamNamespaceFilterGuidance(actionStreamListInstance)
)

// streamNamespaceFilterGuidance says where a namespace_filter_id comes from,
// the list of its scope.
func streamNamespaceFilterGuidance(list string) toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "namespace_filter_id",
		ValueSource:      "The id or gid of an entry of namespace_filters from " + list + ".",
		ExampleBinding:   "params.namespace_filter_id:9",
		CommonConfusions: []string{"It is the ID of the filter. The IDs of the destination and of the group or project it names are others."},
	}
}

// streamFilterMeta is the metadata of every filter action, by action name.
var streamFilterMeta = map[string]streamActionMeta{
	"stream_event_allow_add_group": {
		usage:       "Limit a destination a top-level group streams its audit events to, to the event types you name, by adding them to its allowlist." + streamAllowAddUsage + streamGroupNeeds,
		aliases:     []string{"add event type filters to a group audit stream", "stream only some group audit events", "allow audit event types for a group destination"},
		related:     []string{actionKindCatalogList, actionStreamListGroup, actionStreamEventAllowRemoveGroup, actionStreamEventDenyAddGroup, actionStreamNamespaceCreateGroup},
		guidance:    map[string]toolutil.ParameterGuidance{"destination_id": streamGroupDestinationGuidance, "event_type_filters": streamEventTypesGuidance},
		description: "Add event types to the allowlist of a group's audit event streaming destination. Requires confirmation. Returns: the whole allowlist. See also: gitlab_audit_event_kind_catalog_list, gitlab_audit_event_stream_event_allow_remove_group, gitlab_audit_event_stream_event_deny_add_group.",
	},
	"stream_event_allow_remove_group": {
		usage:       "Take event types off the allowlist of a destination a top-level group streams its audit events to." + streamAllowRemoveUsage + streamGroupNeeds,
		aliases:     []string{"remove event type filters from a group audit stream", "stream every group audit event again"},
		related:     []string{actionStreamListGroup, actionStreamEventAllowAddGroup, actionStreamEventDenyAddGroup},
		guidance:    map[string]toolutil.ParameterGuidance{"destination_id": streamGroupDestinationGuidance, "event_type_filters": streamEventTypesGuidance},
		description: "Remove event types from the allowlist of a group's audit event streaming destination. Returns: a confirmation. See also: gitlab_audit_event_stream_list_group, gitlab_audit_event_stream_event_allow_add_group.",
	},
	"stream_event_deny_add_group": {
		usage:       "Stop a destination a top-level group streams its audit events to from being sent the event types you name, by adding them to its denylist." + streamDenyAddUsage + streamGroupDenylistSince + streamGroupNeeds,
		aliases:     []string{"deny audit event types for a group destination", "exclude event types from a group audit stream", "add event types to a group audit denylist"},
		related:     []string{actionKindCatalogList, actionStreamListGroup, actionStreamEventDenyRemoveGroup, actionStreamEventAllowAddGroup},
		guidance:    map[string]toolutil.ParameterGuidance{"destination_id": streamGroupDestinationGuidance, "event_type_filters": streamEventTypesGuidance},
		description: "Add event types to the denylist of a group's audit event streaming destination. Requires confirmation. Returns: the whole denylist. See also: gitlab_audit_event_kind_catalog_list, gitlab_audit_event_stream_event_deny_remove_group, gitlab_audit_event_stream_event_allow_add_group.",
	},
	"stream_event_deny_remove_group": {
		usage:       "Take event types off the denylist of a destination a top-level group streams its audit events to." + streamDenyRemoveUsage + streamGroupDenylistSince + streamGroupNeeds,
		aliases:     []string{"stop denying audit event types for a group destination", "remove event types from a group audit denylist"},
		related:     []string{actionStreamEventDenyAddGroup, actionStreamListGroup, actionStreamEventAllowAddGroup},
		guidance:    map[string]toolutil.ParameterGuidance{"destination_id": streamGroupDestinationGuidance, "event_type_filters": streamEventTypesGuidance},
		description: "Remove event types from the denylist of a group's audit event streaming destination. Returns: a confirmation. See also: gitlab_audit_event_stream_event_deny_add_group, gitlab_audit_event_stream_list_group.",
	},
	"stream_namespace_filter_create_group": {
		usage:       "Limit a destination a top-level group streams its audit events to, to those of one of its subgroups or projects." + streamNamespaceCreateUsage + streamGroupNeeds,
		aliases:     []string{"add a namespace filter to a group audit stream", "limit a group audit stream by namespace"},
		related:     []string{actionStreamListGroup, actionStreamNamespaceDeleteGroup, actionStreamEventAllowAddGroup},
		guidance:    map[string]toolutil.ParameterGuidance{"destination_id": streamGroupDestinationGuidance, "namespace_path": streamNamespacePathGuidance},
		description: "Add a namespace filter to a group's audit event streaming destination. Requires confirmation. Returns: the filter's ID and the group or project it names. See also: gitlab_audit_event_stream_list_group, gitlab_audit_event_stream_namespace_filter_delete_group.",
	},
	"stream_namespace_filter_delete_group": {
		usage:       "Delete a namespace filter of a destination a top-level group streams its audit events to." + streamNamespaceDeleteUsage + streamGroupNeeds,
		aliases:     []string{"delete a namespace filter of a group audit stream", "remove the subgroup limit of a group audit stream"},
		related:     []string{actionStreamListGroup, actionStreamNamespaceCreateGroup},
		guidance:    map[string]toolutil.ParameterGuidance{"namespace_filter_id": streamGroupFilterGuidance},
		description: "Delete a namespace filter of a group's audit event streaming destination. Returns: a confirmation. See also: gitlab_audit_event_stream_list_group, gitlab_audit_event_stream_namespace_filter_create_group.",
	},
	"stream_event_allow_add_instance": {
		usage:       "Limit a destination the whole GitLab instance streams its audit events to, to the event types you name, by adding them to its allowlist." + streamAllowAddUsage + streamInstanceNeeds,
		aliases:     []string{"add event type filters to an instance audit stream", "stream only some instance audit events", "allow audit event types for an instance destination"},
		related:     []string{actionKindCatalogList, actionStreamListInstance, actionStreamEventAllowRemoveInstance, actionStreamEventDenyAddInstance, actionStreamNamespaceCreateInstance},
		guidance:    map[string]toolutil.ParameterGuidance{"destination_id": streamInstanceDestinationGuidance, "event_type_filters": streamEventTypesGuidance},
		description: "Add event types to the allowlist of an audit event streaming destination of the instance. Requires confirmation. Returns: the whole allowlist. See also: gitlab_audit_event_kind_catalog_list, gitlab_audit_event_stream_event_allow_remove_instance, gitlab_audit_event_stream_event_deny_add_instance.",
	},
	"stream_event_allow_remove_instance": {
		usage:       "Take event types off the allowlist of a destination the whole GitLab instance streams its audit events to." + streamAllowRemoveUsage + streamInstanceNeeds,
		aliases:     []string{"remove event type filters from an instance audit stream", "stream every instance audit event again"},
		related:     []string{actionStreamListInstance, actionStreamEventAllowAddInstance, actionStreamEventDenyAddInstance},
		guidance:    map[string]toolutil.ParameterGuidance{"destination_id": streamInstanceDestinationGuidance, "event_type_filters": streamEventTypesGuidance},
		description: "Remove event types from the allowlist of an audit event streaming destination of the instance. Returns: a confirmation. See also: gitlab_audit_event_stream_list_instance, gitlab_audit_event_stream_event_allow_add_instance.",
	},
	"stream_event_deny_add_instance": {
		usage:       "Stop a destination the whole GitLab instance streams its audit events to from being sent the event types you name, by adding them to its denylist." + streamDenyAddUsage + streamInstanceDenylistSince + streamInstanceNeeds,
		aliases:     []string{"deny audit event types for an instance destination", "exclude event types from an instance audit stream", "add event types to an instance audit denylist"},
		related:     []string{actionKindCatalogList, actionStreamListInstance, actionStreamEventDenyRemoveInstance, actionStreamEventAllowAddInstance},
		guidance:    map[string]toolutil.ParameterGuidance{"destination_id": streamInstanceDestinationGuidance, "event_type_filters": streamEventTypesGuidance},
		description: "Add event types to the denylist of an audit event streaming destination of the instance. Requires confirmation. Returns: the whole denylist. See also: gitlab_audit_event_kind_catalog_list, gitlab_audit_event_stream_event_deny_remove_instance, gitlab_audit_event_stream_event_allow_add_instance.",
	},
	"stream_event_deny_remove_instance": {
		usage:       "Take event types off the denylist of a destination the whole GitLab instance streams its audit events to." + streamDenyRemoveUsage + streamInstanceDenylistSince + streamInstanceNeeds,
		aliases:     []string{"stop denying audit event types for an instance destination", "remove event types from an instance audit denylist"},
		related:     []string{actionStreamEventDenyAddInstance, actionStreamListInstance, actionStreamEventAllowAddInstance},
		guidance:    map[string]toolutil.ParameterGuidance{"destination_id": streamInstanceDestinationGuidance, "event_type_filters": streamEventTypesGuidance},
		description: "Remove event types from the denylist of an audit event streaming destination of the instance. Returns: a confirmation. See also: gitlab_audit_event_stream_event_deny_add_instance, gitlab_audit_event_stream_list_instance.",
	},
	"stream_namespace_filter_create_instance": {
		usage:       "Limit a destination the whole GitLab instance streams its audit events to, to those of one group or project." + streamNamespaceCreateUsage + streamInstanceNeeds,
		aliases:     []string{"add a namespace filter to an instance audit stream", "limit an instance audit stream by namespace"},
		related:     []string{actionStreamListInstance, actionStreamNamespaceDeleteInstance, actionStreamEventAllowAddInstance},
		guidance:    map[string]toolutil.ParameterGuidance{"destination_id": streamInstanceDestinationGuidance, "namespace_path": streamNamespacePathGuidance},
		description: "Add a namespace filter to an audit event streaming destination of the instance. Requires confirmation. Returns: the filter's ID and the group or project it names. See also: gitlab_audit_event_stream_list_instance, gitlab_audit_event_stream_namespace_filter_delete_instance.",
	},
	"stream_namespace_filter_delete_instance": {
		usage:       "Delete a namespace filter of a destination the whole GitLab instance streams its audit events to." + streamNamespaceDeleteUsage + streamInstanceNeeds,
		aliases:     []string{"delete a namespace filter of an instance audit stream", "remove the group limit of an instance audit stream"},
		related:     []string{actionStreamListInstance, actionStreamNamespaceCreateInstance},
		guidance:    map[string]toolutil.ParameterGuidance{"namespace_filter_id": streamInstanceFilterGuidance},
		description: "Delete a namespace filter of an audit event streaming destination of the instance. Returns: a confirmation. See also: gitlab_audit_event_stream_list_instance, gitlab_audit_event_stream_namespace_filter_create_instance.",
	},
}
