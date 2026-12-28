// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package auditevents

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical action IDs of the streaming destinations.
const (
	actionStreamListGroup      = "audit_event.stream_list_group"
	actionStreamCreateGroup    = "audit_event.stream_create_group"
	actionStreamUpdateGroup    = "audit_event.stream_update_group"
	actionStreamDeleteGroup    = "audit_event.stream_delete_group"
	actionStreamListInstance   = "audit_event.stream_list_instance"
	actionStreamCreateInstance = "audit_event.stream_create_instance"
	actionStreamUpdateInstance = "audit_event.stream_update_instance"
	actionStreamDeleteInstance = "audit_event.stream_delete_instance"
)

// streamSpecs are the actions over the streaming destinations of a group and
// of the instance. GitLab documents streaming as Ultimate, a tier above the
// audit events the rest of the group reads
// (doc/administration/compliance/audit_event_streaming.md at v19.7.0-ee).
func streamSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		toolutil.NewReadActionSpec("stream_list_group", toolutil.RouteAction(client, StreamListGroup), streamOptions("stream_list_group")),
		streamCreateSpec("stream_create_group", toolutil.RouteAction(client, StreamCreateGroup)),
		toolutil.NewUpdateActionSpec("stream_update_group", toolutil.RouteAction(client, StreamUpdateGroup), streamOptions("stream_update_group")),
		toolutil.NewDeleteActionSpec("stream_delete_group", toolutil.DestructiveAction(client, StreamDeleteGroup), streamOptions("stream_delete_group")),
		toolutil.NewReadActionSpec("stream_list_instance", toolutil.RouteAction(client, StreamListInstance), streamOptions("stream_list_instance")),
		streamCreateSpec("stream_create_instance", toolutil.RouteAction(client, StreamCreateInstance)),
		toolutil.NewUpdateActionSpec("stream_update_instance", toolutil.RouteAction(client, StreamUpdateInstance), streamOptions("stream_update_instance")),
		toolutil.NewDeleteActionSpec("stream_delete_instance", toolutil.DestructiveAction(client, StreamDeleteInstance), streamOptions("stream_delete_instance")),
	}
}

// streamCreateSpec is the spec of an action that adds a destination. It
// removes nothing and is destructive all the same, as adding a webhook is:
// from then on the audit trail leaves for the address the call names, and no
// call brings back what was sent.
func streamCreateSpec(name string, route toolutil.ActionRoute) toolutil.ActionSpec {
	options := streamOptions(name)
	options.Destructive = true
	return toolutil.NewCreateActionSpec(name, route, options)
}

// streamOptions fills the metadata of one action over the destinations from
// streamMeta.
func streamOptions(name string) toolutil.ActionSpecOptions {
	return streamSpecOptions(name, streamMeta[name])
}

// streamSpecOptions fills the metadata every streaming action shares, and
// that of one.
func streamSpecOptions(name string, meta streamActionMeta) toolutil.ActionSpecOptions {
	tool := "gitlab_audit_event_" + name
	return toolutil.ActionSpecOptions{
		Aliases:              append([]string{tool}, meta.aliases...),
		Tags:                 []string{"audit", "event", "streaming"},
		Usage:                meta.usage,
		RelatedActions:       meta.related,
		ParameterGuidance:    meta.guidance,
		InputSchemaOverrides: meta.overrides,
		OpenWorld:            true,
		Edition:              "ultimate",
		OwnerPackage:         "auditevents",
		IndividualTool:       toolutil.IndividualToolSpec{Name: tool, Title: toolutil.TitleFromName(tool), Description: meta.description},
	}
}

// streamActionMeta is the discovery metadata of one streaming action.
type streamActionMeta struct {
	usage       string
	aliases     []string
	related     []string
	guidance    map[string]toolutil.ParameterGuidance
	overrides   []toolutil.InputSchemaOverride
	description string
}

// What the usages of several actions say in the same words.
const (
	// streamExperiment says how settled the fields and mutations are: GitLab
	// marks every one of them an experiment
	// (ee/app/graphql/ee/types/mutation_type.rb at v19.7.0-ee).
	streamExperiment = " GitLab marks this API an experiment, so it can change between releases."
	// streamGroupNeeds and streamInstanceNeeds end the usage of every action
	// of their scope: who may use it, and how settled it is.
	streamGroupNeeds    = " Requires GitLab Ultimate and the Owner or Security Manager role of a top-level group." + streamExperiment
	streamInstanceNeeds = " Requires GitLab Ultimate and an administrator, so it works on GitLab Self-Managed and GitLab Dedicated and never on GitLab.com." + streamExperiment
	// streamSettingsSince is the oldest release of the actions that read a
	// destination or write its settings: active, which their documents
	// select, is from 18.2. A delete selects nothing of it.
	streamSettingsSince = " Needs GitLab 18.2 or later."
	// streamListUsage says what a list holds and what it leaves out.
	streamListUsage = " Each one comes with its settings, the event types it is limited to and its namespace filters. This list does not show the secret or the header values, only which headers there are, nor the event types on the denylist, which GitLab does not answer." + streamSettingsSince
	// streamInstanceEmptyUsage says what an empty list of the instance means.
	streamInstanceEmptyUsage = " An empty list does not show that there are none: GitLab gives the same one, with no error, to a caller who is not an administrator and on an instance without GitLab Ultimate."
	// streamCreateUsage says what each category needs.
	streamCreateUsage = " category http needs url, aws needs access_key_id, bucket_name, aws_region and secret_token, and gcp needs google_project_id, client_email and secret_token. An http destination created without secret_token gets one from GitLab, answered by this call alone: give it to whoever runs the receiver. Destructive: from then on GitLab sends the audit trail there, with user names, IP addresses and what each one changed, and deleting the destination does not recall what was sent, so confirm with the user first." + streamSettingsSince
	// streamUpdateUsage says what an update keeps and when it asks.
	streamUpdateUsage = " Whatever is left out stays as it is, the headers not named in headers included. An update that sends the events to another address, bucket, log or account, changes the category, replaces the secret or a header value, or removes a header needs confirm=true (or an approved elicitation prompt): pass it only after the user approves. A new name, active or a new header asks nothing. When an update changes the settings or the headers, GitLab writes the old and the new ones to its own audit events, with the whole address and every header value, so whoever can read those events, or receives them, can read those values. Events that occur while active is false are never sent. GitLab replaces the settings and headers whole and does not check whether they changed since they were read. This server makes its own updates of the settings or headers of a destination one at a time and reads it again right before the write, but a change of them made elsewhere between that read and the write is lost, so nobody else should be editing the destination meanwhile." + streamSettingsSince
	// streamDeleteUsage says what a delete takes with it.
	streamDeleteUsage = " Its event and namespace filters go with it and its secret cannot be recovered, so confirm with the user first. To stop the events for a while, update it with active=false instead."
)

// The guidance of the parameters several actions take.
var (
	streamGroupPathGuidance = toolutil.ParameterGuidance{
		SemanticRole:     "group_path",
		ValueSource:      "Full path of a top-level group.",
		ExampleBinding:   `params.group_path:"my-group"`,
		CommonConfusions: []string{"Only a top-level group has destinations, and they receive the events of its subgroups and projects too. Limit one to a subgroup or a project with a namespace filter."},
	}
	streamGroupDestinationGuidance    = streamDestinationGuidance(actionStreamListGroup, actionStreamListInstance)
	streamInstanceDestinationGuidance = streamDestinationGuidance(actionStreamListInstance, actionStreamListGroup)
	streamTokenGuidance               = toolutil.ParameterGuidance{
		SemanticRole:   "destination_secret",
		ValueSource:    "Provided by the user. Leave it out on a new http destination for GitLab to generate it.",
		ExampleBinding: `params.secret_token:"<16 to 24 characters>"`,
		CommonConfusions: []string{
			"On http it is the token GitLab sends to the receiver, and its length is 16 to 24 characters. On aws and gcp it is the secret access key or the private key GitLab signs in with.",
		},
	}
	streamHeadersGuidance = toolutil.ParameterGuidance{
		SemanticRole:   "http_headers",
		ValueSource:    "Provided by the user.",
		ExampleBinding: `params.headers:[{"name":"Authorization","value":"<value>"}]`,
		CommonConfusions: []string{
			"A destination takes 20 headers at most. The verification token is secret_token, not a header.",
		},
	}
)

// streamDestinationGuidance says where a destination_id comes from, the list
// of its scope, and which list numbers other records.
func streamDestinationGuidance(list, other string) toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "streaming_destination_id",
		ValueSource:      "The id or gid of a destination from " + list + ".",
		ExampleBinding:   "params.destination_id:5",
		CommonConfusions: []string{"The destinations of a group and the instance's are numbered apart, so an ID from " + other + " names another record here."},
	}
}

// streamUpdatable are the parameters an update has to send one of.
var streamUpdatable = []string{
	"name", "active", "category", "secret_token", "headers", "remove_headers",
	"url", "access_key_id", "bucket_name", "aws_region", "google_project_id", "client_email", "log_id",
}

// streamUpdateOverrides are the schema rules of both updates.
func streamUpdateOverrides() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{
		toolutil.SchemaEnumOverride("category", streamCategories...),
		toolutil.SchemaAnyOfRequired(streamUpdatable...),
	}
}

// streamMeta is the metadata of every streaming action, by action name. The
// lists have an alias that spells filter: without the word itself, find reads
// filter as a synonym of list and puts them ahead of the lists of audit events
// for "filter audit events". They have one that spells view and read as well,
// or a query that views a destination leads to the actions that change one,
// which spell destination in a required parameter.
var streamMeta = map[string]streamActionMeta{
	"stream_list_group": {
		usage:       "List the destinations a top-level group streams its audit events to: http receivers, S3 buckets and Google Cloud logs. Use it to see where the audit trail goes and to find the destination_id the other streaming actions take." + streamListUsage + streamGroupNeeds,
		aliases:     []string{"list group audit event streaming destinations", "where does the group stream audit events", "show audit log streaming of a group", "view or read audit event streaming of a group", "event type filter of a group audit stream"},
		related:     []string{actionStreamCreateGroup, actionStreamUpdateGroup, actionStreamDeleteGroup, actionStreamEventAllowAddGroup, actionStreamNamespaceCreateGroup, actionStreamListInstance, actionListGroup},
		guidance:    map[string]toolutil.ParameterGuidance{"group_path": streamGroupPathGuidance},
		description: "List the audit event streaming destinations of a top-level group. Returns: each destination's ID, name, category, active state, settings, header names, event type filters and namespace filters, with pagination cursors. See also: gitlab_audit_event_stream_create_group, gitlab_audit_event_stream_update_group, gitlab_audit_event_stream_delete_group.",
	},
	"stream_create_group": {
		usage:   "Add a destination a top-level group streams its audit events to, with those of its subgroups and projects." + streamCreateUsage + " A group holds 50 destinations, 5 of them active, and GitLab takes 10 creates and updates a minute from one user." + streamGroupNeeds,
		aliases: []string{"create group audit event streaming destination", "stream group audit events to a url", "send group audit log to s3", "send group audit log to google cloud logging"},
		related: []string{actionStreamListGroup, actionStreamUpdateGroup, actionStreamDeleteGroup, actionStreamCreateInstance},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_path": streamGroupPathGuidance, "secret_token": streamTokenGuidance, "headers": streamHeadersGuidance,
		},
		overrides:   []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("category", streamCategories...)},
		description: "Add an audit event streaming destination to a top-level group. Requires confirmation. Returns: the new destination and, once, the token GitLab generated for an http one. See also: gitlab_audit_event_stream_list_group, gitlab_audit_event_stream_update_group, gitlab_audit_event_stream_delete_group.",
	},
	"stream_update_group": {
		usage:   "Change a destination a top-level group streams its audit events to: its name, whether it is active, its settings, secret or custom headers." + streamUpdateUsage + " GitLab takes 10 creates and updates a minute from one user." + streamGroupNeeds,
		aliases: []string{"update group audit event streaming destination", "pause group audit event streaming", "rotate group audit streaming token", "change group audit streaming headers"},
		related: []string{actionStreamListGroup, actionStreamCreateGroup, actionStreamDeleteGroup, actionStreamUpdateInstance},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_path": streamGroupPathGuidance, "destination_id": streamGroupDestinationGuidance,
			"secret_token": streamTokenGuidance, "headers": streamHeadersGuidance,
		},
		overrides:   streamUpdateOverrides(),
		description: "Update an audit event streaming destination of a top-level group. Returns: the destination as it is now, without its secret or header values. See also: gitlab_audit_event_stream_list_group, gitlab_audit_event_stream_create_group, gitlab_audit_event_stream_delete_group.",
	},
	"stream_delete_group": {
		usage:       "Delete a destination a top-level group streams its audit events to." + streamDeleteUsage + streamGroupNeeds,
		aliases:     []string{"delete group audit event streaming destination", "remove group audit streaming", "stop streaming group audit events"},
		related:     []string{actionStreamListGroup, actionStreamUpdateGroup, actionStreamDeleteInstance},
		guidance:    map[string]toolutil.ParameterGuidance{"destination_id": streamGroupDestinationGuidance},
		description: "Delete an audit event streaming destination of a top-level group. Returns: a confirmation. See also: gitlab_audit_event_stream_list_group, gitlab_audit_event_stream_update_group.",
	},
	"stream_list_instance": {
		usage:       "List the destinations the whole GitLab instance streams its audit events to: http receivers, S3 buckets and Google Cloud logs. Use it to see where the instance's audit trail goes and to find the destination_id the other instance streaming actions take." + streamListUsage + streamInstanceEmptyUsage + streamInstanceNeeds,
		aliases:     []string{"list instance audit event streaming destinations", "where does the instance stream audit events", "show audit log streaming of the instance", "view or read audit event streaming of the instance", "event type filter of an instance audit stream"},
		related:     []string{actionStreamCreateInstance, actionStreamUpdateInstance, actionStreamDeleteInstance, actionStreamEventAllowAddInstance, actionStreamNamespaceCreateInstance, actionStreamListGroup, actionListInstance},
		description: "List the audit event streaming destinations of the instance. Returns: each destination's ID, name, category, active state, settings, header names, event type filters and namespace filters, with pagination cursors. See also: gitlab_audit_event_stream_create_instance, gitlab_audit_event_stream_update_instance, gitlab_audit_event_stream_delete_instance.",
	},
	"stream_create_instance": {
		usage:   "Add a destination the whole GitLab instance streams its audit events to, those of every group and project." + streamCreateUsage + streamInstanceNeeds,
		aliases: []string{"create instance audit event streaming destination", "stream instance audit events to a url", "send instance audit log to s3", "send instance audit log to google cloud logging"},
		related: []string{actionStreamListInstance, actionStreamUpdateInstance, actionStreamDeleteInstance, actionStreamCreateGroup},
		guidance: map[string]toolutil.ParameterGuidance{
			"secret_token": streamTokenGuidance, "headers": streamHeadersGuidance,
		},
		overrides:   []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("category", streamCategories...)},
		description: "Add an audit event streaming destination to the instance. Requires confirmation. Returns: the new destination and, once, the token GitLab generated for an http one. See also: gitlab_audit_event_stream_list_instance, gitlab_audit_event_stream_update_instance, gitlab_audit_event_stream_delete_instance.",
	},
	"stream_update_instance": {
		usage:   "Change a destination the whole GitLab instance streams its audit events to: its name, whether it is active, its settings, secret or custom headers." + streamUpdateUsage + streamInstanceNeeds,
		aliases: []string{"update instance audit event streaming destination", "pause instance audit event streaming", "rotate instance audit streaming token", "change instance audit streaming headers"},
		related: []string{actionStreamListInstance, actionStreamCreateInstance, actionStreamDeleteInstance, actionStreamUpdateGroup},
		guidance: map[string]toolutil.ParameterGuidance{
			"destination_id": streamInstanceDestinationGuidance, "secret_token": streamTokenGuidance, "headers": streamHeadersGuidance,
		},
		overrides:   streamUpdateOverrides(),
		description: "Update an audit event streaming destination of the instance. Returns: the destination as it is now, without its secret or header values. See also: gitlab_audit_event_stream_list_instance, gitlab_audit_event_stream_create_instance, gitlab_audit_event_stream_delete_instance.",
	},
	"stream_delete_instance": {
		usage:       "Delete a destination the whole GitLab instance streams its audit events to." + streamDeleteUsage + streamInstanceNeeds,
		aliases:     []string{"delete instance audit event streaming destination", "remove instance audit streaming", "stop streaming instance audit events"},
		related:     []string{actionStreamListInstance, actionStreamUpdateInstance, actionStreamDeleteGroup},
		guidance:    map[string]toolutil.ParameterGuidance{"destination_id": streamInstanceDestinationGuidance},
		description: "Delete an audit event streaming destination of the instance. Returns: a confirmation. See also: gitlab_audit_event_stream_list_instance, gitlab_audit_event_stream_update_instance.",
	},
}
