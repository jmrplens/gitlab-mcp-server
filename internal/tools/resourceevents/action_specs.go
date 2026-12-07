// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package resourceevents

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	actionIssueGet           = "issue.get"
	actionMRGet              = "merge_request.get"
	actionIssueLabelList     = "issue.event_issue_label_list"
	actionIssueStatList      = "issue.event_issue_state_list"
	actionIssueLabelGet      = "issue.event_issue_label_get"
	actionIssueStateGet      = "issue.event_issue_state_get"
	actionIssueMilestoneList = "issue.event_issue_milestone_list"
	actionIssueMilestoneGet  = "issue.event_issue_milestone_get"
	actionIssueWeightList    = "issue.event_issue_weight_list"
	actionIssueWeightGet     = "issue.event_issue_weight_get"
	actionMRStatList         = "merge_request.event_mr_state_list"
	actionMRStatGet          = "merge_request.event_mr_state_get"
	actionMRMilestoneList    = "merge_request.event_mr_milestone_list"
	actionMRMilestoneGet     = "merge_request.event_mr_milestone_get"
	actionMRLabelList        = "merge_request.event_mr_label_list"
	actionMRLabelGet         = "merge_request.event_mr_label_get"

	// Epic events are routes on the group catalog group, not on a domain of
	// their own: buildGroupActionSpecs in internal/tools/action_specs.go
	// aggregates EpicActionSpecs below, so a spec registered as
	// event_epic_label_list is published as group.event_epic_label_list. The
	// two entries here used to be written under an "epic" domain the catalog
	// does not have, along with epic.get and epic.list, and all four resolved
	// to nothing. The IDs are concatenated from the same constants the specs
	// are built from, so renaming an action moves both at once.
	domainGroup = "group."

	specEpicLabelList = "event_epic_label_list"
	specEpicLabelGet  = "event_epic_label_get"
	specEpicStateList = "event_epic_state_list"
	specEpicStateGet  = "event_epic_state_get"

	actionEpicLabelList = domainGroup + specEpicLabelList
	actionEpicLabelGet  = domainGroup + specEpicLabelGet
	actionEpicStateList = domainGroup + specEpicStateList
	actionEpicStateGet  = domainGroup + specEpicStateGet
	actionEpicGet       = domainGroup + "epic_get"
	actionEpicList      = domainGroup + "epic_list"
	actionGroupGet      = domainGroup + "get"

	domainResourceEvents = "resourceevents"
	tagResourceEvent     = "resource_event"
	usageDefault         = "Use to execute resourceevents domain action."
	editionPremium       = "premium"
)

// IssueActionSpecs returns canonical specs for issue resource event actions.
func IssueActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		issueEventReadSpec("event_issue_label_list", toolutil.RouteAction(client, ListIssueLabelEvents), "gitlab_issue_label_event_list"),
		issueEventReadSpec("event_issue_label_get", toolutil.RouteAction(client, GetIssueLabelEvent), "gitlab_issue_label_event_get"),
		issueEventReadSpec("event_issue_milestone_list", toolutil.RouteAction(client, ListIssueMilestoneEvents), "gitlab_issue_milestone_event_list"),
		issueEventReadSpec("event_issue_milestone_get", toolutil.RouteAction(client, GetIssueMilestoneEvent), "gitlab_issue_milestone_event_get"),
		issueEventReadSpec("event_issue_state_list", toolutil.RouteAction(client, ListIssueStateEvents), "gitlab_issue_state_event_list"),
		issueEventReadSpec("event_issue_state_get", toolutil.RouteAction(client, GetIssueStateEvent), "gitlab_issue_state_event_get"),
		issueEventPremiumSpec(issueEventReadSpec("event_issue_iteration_list", toolutil.RouteAction(client, ListIssueIterationEvents), "gitlab_issue_iteration_event_list")),
		issueEventPremiumSpec(issueEventReadSpec("event_issue_iteration_get", toolutil.RouteAction(client, GetIssueIterationEvent), "gitlab_issue_iteration_event_get")),
		issueEventPremiumSpec(issueEventReadSpec("event_issue_weight_list", toolutil.RouteAction(client, ListIssueWeightEvents), "gitlab_issue_weight_event_list")),
		issueEventPremiumSpec(issueEventReadSpec("event_issue_weight_get", toolutil.RouteAction(client, GetIssueWeightEvent), "gitlab_issue_weight_event_get")),
	}
}

// issueEventPremiumSpec marks an issue resource-event action as
// Premium/Ultimate so the individual catalog hides it from CE clients.
// Issue iteration and weight events depend on iterations/weights, which are
// GitLab Premium features.
func issueEventPremiumSpec(spec toolutil.ActionSpec) toolutil.ActionSpec {
	spec.Edition = editionPremium
	return spec
}

func issueEventReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := issueEventOptions(individualTool)
	decorateEventMeta(&options, individualTool)
	return toolutil.NewReadActionSpec(name, route, options)
}

func issueEventOptions(individualTool string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: usageDefault, Tags: []string{"issue", tagResourceEvent},
		OpenWorld:      true,
		OwnerPackage:   domainResourceEvents,
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
}

// MergeRequestActionSpecs returns canonical specs for merge request resource event actions.
func MergeRequestActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		mergeRequestEventReadSpec("event_mr_label_list", toolutil.RouteAction(client, ListMRLabelEvents), "gitlab_mr_label_event_list"),
		mergeRequestEventReadSpec("event_mr_label_get", toolutil.RouteAction(client, GetMRLabelEvent), "gitlab_mr_label_event_get"),
		mergeRequestEventReadSpec("event_mr_milestone_list", toolutil.RouteAction(client, ListMRMilestoneEvents), "gitlab_mr_milestone_event_list"),
		mergeRequestEventReadSpec("event_mr_milestone_get", toolutil.RouteAction(client, GetMRMilestoneEvent), "gitlab_mr_milestone_event_get"),
		mergeRequestEventReadSpec("event_mr_state_list", toolutil.RouteAction(client, ListMRStateEvents), "gitlab_mr_state_event_list"),
		mergeRequestEventReadSpec("event_mr_state_get", toolutil.RouteAction(client, GetMRStateEvent), "gitlab_mr_state_event_get"),
	}
}

func mergeRequestEventReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := mergeRequestEventOptions(individualTool)
	decorateEventMeta(&options, individualTool)
	return toolutil.NewReadActionSpec(name, route, options)
}

func mergeRequestEventOptions(individualTool string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: usageDefault, Tags: []string{"merge_request", tagResourceEvent},
		OpenWorld:      true,
		OwnerPackage:   domainResourceEvents,
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
}

// EpicActionSpecs returns canonical specs for group epic resource event actions.
// Epic label events are a GitLab Premium/Ultimate (Edition: editionPremium) feature.
func EpicActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		epicEventReadSpec(specEpicLabelList, toolutil.RouteAction(client, ListGroupEpicLabelEvents), "gitlab_list_group_epic_label_events"),
		epicEventReadSpec(specEpicLabelGet, toolutil.RouteAction(client, GetGroupEpicLabelEvent), "gitlab_get_group_epic_label_event"),
		epicEventReadSpec(specEpicStateList, toolutil.RouteAction(client, ListGroupEpicStateEvents), "gitlab_epic_state_event_list"),
		epicEventReadSpec(specEpicStateGet, toolutil.RouteAction(client, GetGroupEpicStateEvent), "gitlab_epic_state_event_get"),
	}
}

func epicEventReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := epicEventOptions(individualTool)
	decorateEventMeta(&options, individualTool)
	return toolutil.NewReadActionSpec(name, route, options)
}

func epicEventOptions(individualTool string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: usageDefault, Tags: []string{"group", "epic", tagResourceEvent},
		Edition:        editionPremium,
		OpenWorld:      true,
		OwnerPackage:   domainResourceEvents,
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
}

// eventActionMetaEntry is the discovery metadata for one resource-event action.
type eventActionMetaEntry struct {
	usage       string
	aliases     []string
	description string
	related     []string
}

// decorateEventMeta fills non-generic Usage, natural-language Aliases, and the
// "Returns: … See also: …" individual-tool description for a resource-event
// action from the shared eventActionMeta table. It is shared (DRY) across the
// parallel issue and merge-request event variants. It is a no-op for tools with
// no table entry.
func decorateEventMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	meta, ok := eventActionMeta[individualTool]
	if !ok {
		return
	}
	if meta.usage != "" {
		options.Usage = meta.usage
	}
	if len(meta.aliases) > 0 {
		options.Aliases = append([]string(nil), meta.aliases...)
	}
	if meta.description != "" {
		options.IndividualTool.Description = meta.description
	}
	if len(meta.related) > 0 {
		options.RelatedActions = append([]string(nil), meta.related...)
	}
}

// eventActionMeta maps each individual resource-event tool to its discovery
// metadata (1:1 audit R-META). Resource-event endpoints are read-only audit
// trails of label, milestone, state, iteration, and weight changes on issues
// and merge requests.
var eventActionMeta = map[string]eventActionMetaEntry{
	"gitlab_issue_label_event_list": {
		usage:       "List the label-change audit events for one issue (when each label was added or removed and by whom).",
		aliases:     []string{"list issue label events", "issue label history", "label changes on issue"},
		description: "List label events for an issue. Returns: label events with action, the label object, the acting user, and pagination metadata. See also: gitlab_issue_label_event_get, gitlab_issue_get.",
		related:     []string{actionIssueLabelGet, actionIssueMilestoneList, actionIssueStatList, actionIssueGet},
	},
	"gitlab_issue_label_event_get": {
		usage:       "Fetch one issue label-change event by id (a single add/remove of a label).",
		aliases:     []string{"get issue label event", "show issue label change", "fetch issue label event", "view issue label change"},
		description: "Get a single label event for an issue. Returns: the event with action, the label object, and the acting user. See also: gitlab_issue_label_event_list.",
		related:     []string{actionIssueLabelList, actionIssueMilestoneGet, actionIssueStateGet, actionIssueGet},
	},
	"gitlab_mr_label_event_list": {
		usage:       "List the label-change audit events for one merge request (when each label was added or removed and by whom).",
		aliases:     []string{"list mr label events", "merge request label history", "label changes on mr", "show mr label events"},
		description: "List label events for a merge request. Returns: label events with action, the label object, the acting user, and pagination metadata. See also: gitlab_mr_label_event_get, gitlab_mr_get.",
		related:     []string{actionMRLabelGet, actionMRMilestoneList, actionMRStatList, actionMRGet},
	},
	"gitlab_mr_label_event_get": {
		usage:       "Fetch one merge request label-change event by id (a single add/remove of a label).",
		aliases:     []string{"get mr label event", "show merge request label change", "fetch mr label event", "view merge request label change"},
		description: "Get a single label event for a merge request. Returns: the event with action, the label object, and the acting user. See also: gitlab_mr_label_event_list.",
		related:     []string{actionMRLabelList, actionMRMilestoneGet, actionMRStatGet, actionMRGet},
	},
	"gitlab_list_group_epic_label_events": {
		usage:       "List the label-change audit events for one group epic (when each label was added or removed and by whom). Takes the epic's numeric ID, not its iid: the id of a group.epic_list result whose id differs from its work_item_id, which a list sent without Work Items filters (author_username, confidential, a cursor) answers. Uses the Epics REST API, which GitLab deprecated in 17.0 and plans to remove in API v5. Requires GitLab Premium/Ultimate.",
		aliases:     []string{"list epic label events", "epic label history", "label changes on epic", "group epic label events"},
		description: "List label events for a group epic (Premium/Ultimate). Returns: label events with action, the label object, the acting user, and pagination metadata. See also: gitlab_get_group_epic_label_event, gitlab_epic_get.",
		related:     []string{actionEpicLabelGet, actionEpicGet, actionEpicList, actionGroupGet},
	},
	"gitlab_get_group_epic_label_event": {
		usage:       "Fetch one group epic label-change event by id (a single add/remove of a label). Takes the epic's numeric ID, not its iid: the id of a group.epic_list result whose id differs from its work_item_id, which a list sent without Work Items filters (author_username, confidential, a cursor) answers. Uses the Epics REST API, which GitLab deprecated in 17.0 and plans to remove in API v5. Requires GitLab Premium/Ultimate.",
		aliases:     []string{"get epic label event", "show epic label change", "group epic label event"},
		description: "Get a single label event for a group epic (Premium/Ultimate). Returns: the event with action, the label object, and the acting user. See also: gitlab_list_group_epic_label_events, gitlab_epic_get.",
		related:     []string{actionEpicLabelList, actionEpicGet, actionEpicList, actionGroupGet},
	},
	"gitlab_epic_state_event_list": {
		usage:       "List the state-change audit events for one group epic (when it was closed or reopened and by whom). Takes the epic's numeric ID, not its iid: the id of a group.epic_list result whose id differs from its work_item_id, which a list sent without Work Items filters (author_username, confidential, a cursor) answers. Uses the Epics REST API, which GitLab deprecated in 17.0 and plans to remove in API v5. Requires GitLab Premium/Ultimate.",
		aliases:     []string{"list epic state events", "epic state history", "when was epic closed", "epic reopen history"},
		description: "List state events for a group epic (Premium/Ultimate). Returns: state events with the state, the acting user, timestamps, and pagination metadata. See also: gitlab_epic_state_event_get, gitlab_epic_list.",
		related:     []string{actionEpicStateGet, actionEpicLabelList, actionEpicList, actionGroupGet},
	},
	"gitlab_epic_state_event_get": {
		usage:       "Fetch one group epic state-change event by id (a single close or reopen). Takes the epic's numeric ID, not its iid: the id of a group.epic_list result whose id differs from its work_item_id, which a list sent without Work Items filters (author_username, confidential, a cursor) answers. Uses the Epics REST API, which GitLab deprecated in 17.0 and plans to remove in API v5. Requires GitLab Premium/Ultimate.",
		aliases:     []string{"get epic state event", "show epic state change", "fetch epic close event"},
		description: "Get a single state event for a group epic (Premium/Ultimate). Returns: the event with the state, the acting user, and its timestamp. See also: gitlab_epic_state_event_list, gitlab_epic_list.",
		related:     []string{actionEpicStateList, actionEpicLabelGet, actionEpicList, actionGroupGet},
	},
	"gitlab_issue_milestone_event_list": {
		usage:       "List the milestone-change audit events for one issue (when the milestone was assigned or removed and by whom).",
		aliases:     []string{"list issue milestone events", "issue milestone history", "milestone changes on issue"},
		description: "List milestone events for an issue. Returns: milestone events with action, the milestone object, the acting user, and pagination metadata. See also: gitlab_issue_milestone_event_get, gitlab_issue_get.",
		related:     []string{actionIssueMilestoneGet, actionIssueLabelList, actionIssueStatList, actionIssueGet},
	},
	"gitlab_issue_milestone_event_get": {
		usage:       "Fetch one issue milestone-change event by id (a single milestone assignment or removal).",
		aliases:     []string{"get issue milestone event", "show issue milestone change", "fetch issue milestone event", "view issue milestone change"},
		description: "Get a single milestone event for an issue. Returns: the event with action, the milestone object, and the acting user. See also: gitlab_issue_milestone_event_list.",
		related:     []string{actionIssueMilestoneList, actionIssueLabelGet, actionIssueStateGet, actionIssueGet},
	},
	"gitlab_mr_milestone_event_list": {
		usage:       "List the milestone-change audit events for one merge request (when the milestone was assigned or removed and by whom).",
		aliases:     []string{"list mr milestone events", "merge request milestone history", "milestone changes on mr", "show mr milestone events"},
		description: "List milestone events for a merge request. Returns: milestone events with action, the milestone object, the acting user, and pagination metadata. See also: gitlab_mr_milestone_event_get, gitlab_mr_get.",
		related:     []string{actionMRMilestoneGet, actionMRLabelList, actionMRStatList, actionMRGet},
	},
	"gitlab_mr_milestone_event_get": {
		usage:       "Fetch one merge request milestone-change event by id (a single milestone assignment or removal).",
		aliases:     []string{"get mr milestone event", "show merge request milestone change", "fetch mr milestone event", "view merge request milestone change"},
		description: "Get a single milestone event for a merge request. Returns: the event with action, the milestone object, and the acting user. See also: gitlab_mr_milestone_event_list.",
		related:     []string{actionMRMilestoneList, actionMRLabelGet, actionMRStatGet, actionMRGet},
	},
	"gitlab_issue_state_event_list": {
		usage:       "List the state-change audit events for one issue (close and reopen transitions and who made them).",
		aliases:     []string{"list issue state events", "issue state history", "issue close reopen history", "show issue state events"},
		description: "List state events for an issue. Returns: state events with the state value, the acting user, and pagination metadata. See also: gitlab_issue_state_event_get, gitlab_issue_get.",
		related:     []string{actionIssueStateGet, actionIssueLabelList, actionIssueMilestoneList, actionIssueGet},
	},
	"gitlab_issue_state_event_get": {
		usage:       "Fetch one issue state-change event by id (a single close or reopen transition).",
		aliases:     []string{"get issue state event", "show issue state change", "fetch issue state event", "view issue state change"},
		description: "Get a single state event for an issue. Returns: the event with the state value and the acting user. See also: gitlab_issue_state_event_list.",
		related:     []string{actionIssueStatList, actionIssueLabelGet, actionIssueMilestoneGet, actionIssueGet},
	},
	"gitlab_mr_state_event_list": {
		usage:       "List the state-change audit events for one merge request (close, reopen, and merge transitions and who made them).",
		aliases:     []string{"list mr state events", "merge request state history", "mr close reopen merge history", "show mr state events"},
		description: "List state events for a merge request. Returns: state events with the state value, the acting user, and pagination metadata. See also: gitlab_mr_state_event_get, gitlab_mr_get.",
		related:     []string{actionMRStatGet, actionMRLabelList, actionMRMilestoneList, actionMRGet},
	},
	"gitlab_mr_state_event_get": {
		usage:       "Fetch one merge request state-change event by id (a single close, reopen, or merge transition).",
		aliases:     []string{"get mr state event", "show merge request state change", "fetch mr state event", "view merge request state change"},
		description: "Get a single state event for a merge request. Returns: the event with the state value and the acting user. See also: gitlab_mr_state_event_list.",
		related:     []string{actionMRStatList, actionMRLabelGet, actionMRMilestoneGet, actionMRGet},
	},
	"gitlab_issue_iteration_event_list": {
		usage:       "List the iteration-change audit events for one issue (when the iteration was assigned or removed and by whom). Requires GitLab Premium/Ultimate.",
		aliases:     []string{"list issue iteration events", "issue iteration history", "iteration changes on issue"},
		description: "List iteration events for an issue (Premium/Ultimate). Returns: iteration events with action, the iteration object, the acting user, and pagination metadata. See also: gitlab_issue_iteration_event_get, gitlab_issue_get.",
		related:     []string{"issue.event_issue_iteration_get", actionIssueWeightList, actionIssueLabelList, actionIssueGet},
	},
	"gitlab_issue_iteration_event_get": {
		usage:       "Fetch one issue iteration-change event by id (a single iteration assignment or removal). Requires GitLab Premium/Ultimate.",
		aliases:     []string{"get issue iteration event", "show issue iteration change", "fetch issue iteration event", "view issue iteration change"},
		description: "Get a single iteration event for an issue (Premium/Ultimate). Returns: the event with action, the iteration object, and the acting user. See also: gitlab_issue_iteration_event_list.",
		related:     []string{"issue.event_issue_iteration_list", actionIssueWeightList, actionIssueLabelGet, actionIssueGet},
	},
	"gitlab_issue_weight_event_list": {
		usage:       "List the weight-change audit events for one issue (each weight value set and by whom). Requires GitLab Premium/Ultimate.",
		aliases:     []string{"list issue weight events", "issue weight history", "weight changes on issue"},
		description: "List weight events for an issue (Premium/Ultimate). Returns: weight events with the weight value, the acting user, and pagination metadata. See also: gitlab_issue_weight_event_get, gitlab_issue_get.",
		related:     []string{actionIssueWeightGet, "issue.event_issue_iteration_list", actionIssueLabelList, actionIssueStatList, actionIssueGet},
	},
	"gitlab_issue_weight_event_get": {
		usage:       "Fetch one issue weight-change event by id (a single weight set or removed, and by whom). Requires GitLab Premium/Ultimate.",
		aliases:     []string{"get issue weight event", "show issue weight change", "fetch issue weight event", "view issue weight change"},
		description: "Get a single weight event for an issue (Premium/Ultimate). Returns: the event with the weight it set (null when it removed the weight), the acting user, the issue ID and the time. See also: gitlab_issue_weight_event_list.",
		related:     []string{actionIssueWeightList, "issue.event_issue_iteration_get", actionIssueStateGet, actionIssueGet},
	},
}
