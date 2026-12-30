// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitemrelations

import (
	"strings"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ownerPackage is this package, the owner every spec names.
const ownerPackage = "workitemrelations"

// issueDomain is the catalog domain the twenty-seven actions join, the
// prefix of their canonical IDs.
const issueDomain = "issue."

// editionPremium is the tier of the group lists, whose work items are epics,
// and of the feature flag lists, which only GitLab's EE codebase mounts.
const editionPremium = "premium"

// The three scopes a list is served at, each the prefix of its actions'
// names. The individual tool of an action is gitlab_issue_ followed by its
// name.
const (
	scopeProject   = "work_item_"
	scopeNamespace = "namespace_work_item_"
	scopeGroup     = "group_work_item_"
)

// toolPrefix is what an action's individual tool name puts before its name,
// as every new action of the issue domain is named.
const toolPrefix = "gitlab_issue_"

// The nine lists, each the stem every scope appends to its prefix.
const (
	stemAwardEmoji        = "award_emoji_list"
	stemClosingMRs        = "closing_mr_list"
	stemTodos             = "todo_list"
	stemEmailParticipants = "email_participant_list"
	stemFeatureFlags      = "feature_flag_list"
	stemLinkedItems       = "linked_item_list"
	stemLinkedResources   = "linked_resource_list"
	stemRelatedBranches   = "related_branch_list"
	stemRelatedMRs        = "related_mr_list"
)

// workItemGetTool is the individual tool of issue.work_item_get, which every
// description names beside the list's twins.
const workItemGetTool = "gitlab_get_work_item"

// flagNote is the sentence every usage ends with: the API sits behind a
// feature flag that is off by default.
const flagNote = " GitLab serves it only while the work_item_rest_api feature flag is on for the caller, which it is not by default, and answers 404 otherwise. Pages by cursor: pass next_page_token back as page_token."

// scope describes one of the three scopes in the words a usage and a
// description use.
type scope struct {
	prefix string
	// of is how the work item is named in a sentence, "a project's work
	// item" and its twins.
	of string
	// aliasWord narrows an alias to this scope.
	aliasWord string
	// edition is the tier the scope needs, empty for Free.
	edition string
}

// The three scopes, and the slice that lists them in the order the specs do.
var (
	projectScope   = scope{prefix: scopeProject, of: "a project's work item, named by the project and the work item's IID", aliasWord: "project"}
	namespaceScope = scope{prefix: scopeNamespace, of: "a work item of a namespace named by its ID or full path, a project's full path included", aliasWord: "namespace"}
	groupScope     = scope{prefix: scopeGroup, of: "a group's work item, such as an epic, named by the group and its IID", aliasWord: "group epic", edition: editionPremium}
	scopes         = []scope{projectScope, namespaceScope, groupScope}
)

// list describes one of the nine lists in the words its metadata uses.
type list struct {
	stem string
	// usage is the sentence the usage starts with, with %s standing for the
	// scope's "of" phrase.
	usage string
	// returns is what the description says each row carries.
	returns string
	// aliases are the phrases a caller asks for the list with, each narrowed
	// by the scope's word.
	aliases []string
	// registration is true for a list only GitLab's EE codebase mounts, of
	// links made with a feature registration features open as well
	// (feature_flags_related_issues in
	// ee/app/models/gitlab_subscriptions/features.rb at v19.7.0-ee).
	registration bool
	// overrides are the enums of the list's own filters.
	overrides []toolutil.InputSchemaOverride
	// needs says which values of those enums a license pays for
	// ([toolutil.ActionRoute.WithMemberNeeds]).
	needs map[string]string
}

// The nine lists, and the slice that lists them in the order the specs do.
var (
	awardEmojiList = list{
		stem:    stemAwardEmoji,
		usage:   "List the emoji reactions on %s, with who awarded each and when.",
		returns: "each reaction's id, emoji name, awarding user, timestamps and awardable id and type, with pagination",
		aliases: []string{"work item emoji reactions", "who reacted to work item", "work item award emoji"},
	}
	closingMRsList = list{
		stem:    stemClosingMRs,
		usage:   "List the merge requests that will close %s when they merge, and whether each says so in its description.",
		returns: "each closing link's id, whether it came from the merge request's description, and the merge request with its iid, project, title, state, branches, author and web URL, with pagination",
		aliases: []string{"merge requests that close work item", "work item closing merge requests", "what closes this work item"},
	}
	todosList = list{
		stem:    stemTodos,
		usage:   "List the caller's own to-do items on %s, filtered by state (pending or done).",
		returns: "each to-do item's id, action, state, author, target type and URL, body and timestamps, with pagination",
		aliases: []string{"my todos on work item", "work item to-do items", "pending todos for work item"},
		overrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("state", "pending", "done"),
		},
	}
	emailParticipantsList = list{
		stem:    stemEmailParticipants,
		usage:   "List the email participants of %s, the addresses Service Desk copies on its notes, choosing which fields to return. Only issues, incidents, tasks and tickets have email participants: GitLab refuses any other work item type, an epic included, with 404.",
		returns: "each participant's id and email, and its timestamps when fields names them, with pagination",
		aliases: []string{"work item email participants", "service desk participants of work item", "emails copied on work item"},
		overrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaItemsOverride("fields", map[string]any{"enum": []any{"id", "email", "created_at", "updated_at"}}),
		},
	}
	featureFlagsList = list{
		stem:    stemFeatureFlags,
		usage:   "List the feature flags linked to %s.",
		returns: "each flag's id, name, whether it is active, its path and its reference, with pagination",
		aliases: []string{"feature flags linked to work item", "work item feature flags", "flags tied to work item"},

		registration: true,
	}
	linkedItemsList = list{
		stem:    stemLinkedItems,
		usage:   "List the items linked to %s, filtered by state and link type, choosing the base fields and feature payloads of each.",
		returns: "each linked item's id, iid, global id and title, the fields and features asked for, and the link's id, type and timestamps, with pagination",
		aliases: []string{"work item linked items", "items blocking work item", "related work items of work item"},
		overrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("state", "opened", "closed"),
			toolutil.SchemaEnumOverride("link_type", "relates_to", "blocks", "is_blocked_by"),
		},
		// No blocking link exists without the license, so filtering by one
		// is Premium too (EE's WorkItems::RelatedWorkItemLink at v19.7.0-ee).
		needs: toolutil.ValueNeeds("link_type", map[string]string{"blocks": editionPremium, "is_blocked_by": editionPremium}),
	}
	linkedResourcesList = list{
		stem:    stemLinkedResources,
		usage:   "List the resources linked to %s, such as the Zoom meetings a /zoom quick action added.",
		returns: "each resource's URL, with pagination",
		aliases: []string{"work item linked resources", "zoom links of work item", "meeting links on work item"},
	}
	relatedBranchesList = list{
		stem:    stemRelatedBranches,
		usage:   "List the branches named after %s (a name starting with its IID and a hyphen), with their latest pipeline's status.",
		returns: "each branch's name, compare path and latest pipeline status, with pagination",
		aliases: []string{"work item related branches", "branches for work item", "branches named after work item"},
	}
	relatedMRsList = list{
		stem:    stemRelatedMRs,
		usage:   "List the merge requests that mention %s, whether or not they close it.",
		returns: "each merge request's id, iid, project, title, state, draft flag, branches, author, web URL and timestamps, with pagination",
		aliases: []string{"merge requests mentioning work item", "work item related merge requests", "merge requests referencing work item"},
	}
	lists = []list{
		awardEmojiList, closingMRsList, todosList, emailParticipantsList, featureFlagsList,
		linkedItemsList, linkedResourcesList, relatedBranchesList, relatedMRsList,
	}
)

// ActionSpecs returns the canonical specs of the twenty-seven lists, the
// nine at each of the three scopes, projected into every surface by the
// action catalog (ADR-0004). A project's and a namespace's lists are Free
// but the feature flag ones, which are Premium, and a group's are all
// Premium.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		spec(nameAwardEmoji, toolutil.RouteAction(client, ProjectAwardEmoji), awardEmojiList, projectScope),
		spec(nameNamespaceAwardEmoji, toolutil.RouteAction(client, NamespaceAwardEmoji), awardEmojiList, namespaceScope),
		spec(nameGroupAwardEmoji, toolutil.RouteAction(client, GroupAwardEmoji), awardEmojiList, groupScope),
		spec(nameClosingMRs, toolutil.RouteAction(client, ProjectClosingMRs), closingMRsList, projectScope),
		spec(nameNamespaceClosingMRs, toolutil.RouteAction(client, NamespaceClosingMRs), closingMRsList, namespaceScope),
		spec(nameGroupClosingMRs, toolutil.RouteAction(client, GroupClosingMRs), closingMRsList, groupScope),
		spec(nameTodos, toolutil.RouteAction(client, ProjectTodos), todosList, projectScope),
		spec(nameNamespaceTodos, toolutil.RouteAction(client, NamespaceTodos), todosList, namespaceScope),
		spec(nameGroupTodos, toolutil.RouteAction(client, GroupTodos), todosList, groupScope),
		spec(nameEmailParticipants, toolutil.RouteAction(client, ProjectEmailParticipants), emailParticipantsList, projectScope),
		spec(nameNamespaceEmailParticipants, toolutil.RouteAction(client, NamespaceEmailParticipants), emailParticipantsList, namespaceScope),
		spec(nameGroupEmailParticipants, toolutil.RouteAction(client, GroupEmailParticipants), emailParticipantsList, groupScope),
		spec(nameFeatureFlags, toolutil.RouteAction(client, ProjectFeatureFlags), featureFlagsList, projectScope),
		spec(nameNamespaceFeatureFlags, toolutil.RouteAction(client, NamespaceFeatureFlags), featureFlagsList, namespaceScope),
		spec(nameGroupFeatureFlags, toolutil.RouteAction(client, GroupFeatureFlags), featureFlagsList, groupScope),
		spec(nameLinkedItems, toolutil.RouteAction(client, ProjectLinkedItems), linkedItemsList, projectScope),
		spec(nameNamespaceLinkedItems, toolutil.RouteAction(client, NamespaceLinkedItems), linkedItemsList, namespaceScope),
		spec(nameGroupLinkedItems, toolutil.RouteAction(client, GroupLinkedItems), linkedItemsList, groupScope),
		spec(nameLinkedResources, toolutil.RouteAction(client, ProjectLinkedResources), linkedResourcesList, projectScope),
		spec(nameNamespaceLinkedResources, toolutil.RouteAction(client, NamespaceLinkedResources), linkedResourcesList, namespaceScope),
		spec(nameGroupLinkedResources, toolutil.RouteAction(client, GroupLinkedResources), linkedResourcesList, groupScope),
		spec(nameRelatedBranches, toolutil.RouteAction(client, ProjectRelatedBranches), relatedBranchesList, projectScope),
		spec(nameNamespaceRelatedBranches, toolutil.RouteAction(client, NamespaceRelatedBranches), relatedBranchesList, namespaceScope),
		spec(nameGroupRelatedBranches, toolutil.RouteAction(client, GroupRelatedBranches), relatedBranchesList, groupScope),
		spec(nameRelatedMRs, toolutil.RouteAction(client, ProjectRelatedMRs), relatedMRsList, projectScope),
		spec(nameNamespaceRelatedMRs, toolutil.RouteAction(client, NamespaceRelatedMRs), relatedMRsList, namespaceScope),
		spec(nameGroupRelatedMRs, toolutil.RouteAction(client, GroupRelatedMRs), relatedMRsList, groupScope),
	}
}

// spec builds the read spec of the action name, the list l at the scope s. The
// license the scope needs comes first: no registration feature opens an epic.
func spec(name string, route toolutil.ActionRoute, l list, s scope) toolutil.ActionSpec {
	built := toolutil.NewReadActionSpec(name, route.WithMemberNeeds(l.needs), options(name, l, s))
	if l.registration && s.edition == "" {
		return built.AsRegistrationFeature("")
	}
	return built
}

// options builds the spec options of the action name, the list l at the
// scope s.
func options(name string, l list, s scope) toolutil.ActionSpecOptions {
	tool := toolPrefix + name
	aliases := []string{tool}
	for _, phrase := range l.aliases {
		aliases = append(aliases, phrase+" in "+s.aliasWord)
	}
	return toolutil.ActionSpecOptions{
		Aliases:              aliases,
		Tags:                 []string{"issue", "work_item"},
		Usage:                usage(l, s),
		RelatedActions:       relatedActions[name].related,
		OpenWorld:            true,
		Edition:              s.edition,
		OwnerPackage:         ownerPackage,
		InputSchemaOverrides: l.overrides,
		IndividualTool: toolutil.IndividualToolSpec{
			Name:        tool,
			Title:       toolutil.TitleFromName(tool),
			Description: description(l, s),
		},
	}
}

// usage is the Usage of the list l at the scope s: what it lists and for
// which work item, then the flag and paging note.
func usage(l list, s scope) string {
	return sprintfScope(l.usage, s.of) + flagNote
}

// sprintfScope puts the scope's phrase where the list's sentence has %s.
func sprintfScope(sentence, of string) string {
	return strings.Replace(sentence, "%s", of, 1)
}

// The names of the twenty-seven actions, each its scope's prefix and its
// list's stem, which every spec is built under.
const (
	nameAwardEmoji                 = scopeProject + stemAwardEmoji
	nameNamespaceAwardEmoji        = scopeNamespace + stemAwardEmoji
	nameGroupAwardEmoji            = scopeGroup + stemAwardEmoji
	nameClosingMRs                 = scopeProject + stemClosingMRs
	nameNamespaceClosingMRs        = scopeNamespace + stemClosingMRs
	nameGroupClosingMRs            = scopeGroup + stemClosingMRs
	nameTodos                      = scopeProject + stemTodos
	nameNamespaceTodos             = scopeNamespace + stemTodos
	nameGroupTodos                 = scopeGroup + stemTodos
	nameEmailParticipants          = scopeProject + stemEmailParticipants
	nameNamespaceEmailParticipants = scopeNamespace + stemEmailParticipants
	nameGroupEmailParticipants     = scopeGroup + stemEmailParticipants
	nameFeatureFlags               = scopeProject + stemFeatureFlags
	nameNamespaceFeatureFlags      = scopeNamespace + stemFeatureFlags
	nameGroupFeatureFlags          = scopeGroup + stemFeatureFlags
	nameLinkedItems                = scopeProject + stemLinkedItems
	nameNamespaceLinkedItems       = scopeNamespace + stemLinkedItems
	nameGroupLinkedItems           = scopeGroup + stemLinkedItems
	nameLinkedResources            = scopeProject + stemLinkedResources
	nameNamespaceLinkedResources   = scopeNamespace + stemLinkedResources
	nameGroupLinkedResources       = scopeGroup + stemLinkedResources
	nameRelatedBranches            = scopeProject + stemRelatedBranches
	nameNamespaceRelatedBranches   = scopeNamespace + stemRelatedBranches
	nameGroupRelatedBranches       = scopeGroup + stemRelatedBranches
	nameRelatedMRs                 = scopeProject + stemRelatedMRs
	nameNamespaceRelatedMRs        = scopeNamespace + stemRelatedMRs
	nameGroupRelatedMRs            = scopeGroup + stemRelatedMRs
)

// The canonical IDs of the twenty-seven lists, which the related actions
// name.
const (
	idAwardEmoji                 = issueDomain + scopeProject + stemAwardEmoji
	idNamespaceAwardEmoji        = issueDomain + scopeNamespace + stemAwardEmoji
	idGroupAwardEmoji            = issueDomain + scopeGroup + stemAwardEmoji
	idClosingMRs                 = issueDomain + scopeProject + stemClosingMRs
	idNamespaceClosingMRs        = issueDomain + scopeNamespace + stemClosingMRs
	idGroupClosingMRs            = issueDomain + scopeGroup + stemClosingMRs
	idTodos                      = issueDomain + scopeProject + stemTodos
	idNamespaceTodos             = issueDomain + scopeNamespace + stemTodos
	idGroupTodos                 = issueDomain + scopeGroup + stemTodos
	idEmailParticipants          = issueDomain + scopeProject + stemEmailParticipants
	idNamespaceEmailParticipants = issueDomain + scopeNamespace + stemEmailParticipants
	idGroupEmailParticipants     = issueDomain + scopeGroup + stemEmailParticipants
	idFeatureFlags               = issueDomain + scopeProject + stemFeatureFlags
	idNamespaceFeatureFlags      = issueDomain + scopeNamespace + stemFeatureFlags
	idGroupFeatureFlags          = issueDomain + scopeGroup + stemFeatureFlags
	idLinkedItems                = issueDomain + scopeProject + stemLinkedItems
	idNamespaceLinkedItems       = issueDomain + scopeNamespace + stemLinkedItems
	idGroupLinkedItems           = issueDomain + scopeGroup + stemLinkedItems
	idLinkedResources            = issueDomain + scopeProject + stemLinkedResources
	idNamespaceLinkedResources   = issueDomain + scopeNamespace + stemLinkedResources
	idGroupLinkedResources       = issueDomain + scopeGroup + stemLinkedResources
	idRelatedBranches            = issueDomain + scopeProject + stemRelatedBranches
	idNamespaceRelatedBranches   = issueDomain + scopeNamespace + stemRelatedBranches
	idGroupRelatedBranches       = issueDomain + scopeGroup + stemRelatedBranches
	idRelatedMRs                 = issueDomain + scopeProject + stemRelatedMRs
	idNamespaceRelatedMRs        = issueDomain + scopeNamespace + stemRelatedMRs
	idGroupRelatedMRs            = issueDomain + scopeGroup + stemRelatedMRs
)

// relatedActions names, for each list, the same list at the two other
// scopes and the read of the work item itself. It is written out rather
// than derived so make check-action-ids can read every entry.
var relatedActions = map[string]twins{
	nameAwardEmoji:                 {related: []string{idNamespaceAwardEmoji, idGroupAwardEmoji, actionWorkItemGet}},
	nameNamespaceAwardEmoji:        {related: []string{idAwardEmoji, idGroupAwardEmoji, actionWorkItemGet}},
	nameGroupAwardEmoji:            {related: []string{idAwardEmoji, idNamespaceAwardEmoji, actionWorkItemGet}},
	nameClosingMRs:                 {related: []string{idNamespaceClosingMRs, idGroupClosingMRs, actionWorkItemGet}},
	nameNamespaceClosingMRs:        {related: []string{idClosingMRs, idGroupClosingMRs, actionWorkItemGet}},
	nameGroupClosingMRs:            {related: []string{idClosingMRs, idNamespaceClosingMRs, actionWorkItemGet}},
	nameTodos:                      {related: []string{idNamespaceTodos, idGroupTodos, actionWorkItemGet}},
	nameNamespaceTodos:             {related: []string{idTodos, idGroupTodos, actionWorkItemGet}},
	nameGroupTodos:                 {related: []string{idTodos, idNamespaceTodos, actionWorkItemGet}},
	nameEmailParticipants:          {related: []string{idNamespaceEmailParticipants, idGroupEmailParticipants, actionWorkItemGet}},
	nameNamespaceEmailParticipants: {related: []string{idEmailParticipants, idGroupEmailParticipants, actionWorkItemGet}},
	nameGroupEmailParticipants:     {related: []string{idEmailParticipants, idNamespaceEmailParticipants, actionWorkItemGet}},
	nameFeatureFlags:               {related: []string{idNamespaceFeatureFlags, idGroupFeatureFlags, actionWorkItemGet}},
	nameNamespaceFeatureFlags:      {related: []string{idFeatureFlags, idGroupFeatureFlags, actionWorkItemGet}},
	nameGroupFeatureFlags:          {related: []string{idFeatureFlags, idNamespaceFeatureFlags, actionWorkItemGet}},
	nameLinkedItems:                {related: []string{idNamespaceLinkedItems, idGroupLinkedItems, actionWorkItemGet}},
	nameNamespaceLinkedItems:       {related: []string{idLinkedItems, idGroupLinkedItems, actionWorkItemGet}},
	nameGroupLinkedItems:           {related: []string{idLinkedItems, idNamespaceLinkedItems, actionWorkItemGet}},
	nameLinkedResources:            {related: []string{idNamespaceLinkedResources, idGroupLinkedResources, actionWorkItemGet}},
	nameNamespaceLinkedResources:   {related: []string{idLinkedResources, idGroupLinkedResources, actionWorkItemGet}},
	nameGroupLinkedResources:       {related: []string{idLinkedResources, idNamespaceLinkedResources, actionWorkItemGet}},
	nameRelatedBranches:            {related: []string{idNamespaceRelatedBranches, idGroupRelatedBranches, actionWorkItemGet}},
	nameNamespaceRelatedBranches:   {related: []string{idRelatedBranches, idGroupRelatedBranches, actionWorkItemGet}},
	nameGroupRelatedBranches:       {related: []string{idRelatedBranches, idNamespaceRelatedBranches, actionWorkItemGet}},
	nameRelatedMRs:                 {related: []string{idNamespaceRelatedMRs, idGroupRelatedMRs, actionWorkItemGet}},
	nameNamespaceRelatedMRs:        {related: []string{idRelatedMRs, idGroupRelatedMRs, actionWorkItemGet}},
	nameGroupRelatedMRs:            {related: []string{idRelatedMRs, idNamespaceRelatedMRs, actionWorkItemGet}},
}

// twins is the related actions of one list: its twins at the two other
// scopes and the read of the work item itself.
type twins struct {
	related []string
}

// description is the individual tool's description of the list l at the
// scope s, whose See also names the same list at the other two scopes.
func description(l list, s scope) string {
	seeAlso := make([]string, 0, len(scopes))
	for _, other := range scopes {
		if other.prefix != s.prefix {
			seeAlso = append(seeAlso, toolPrefix+other.prefix+l.stem)
		}
	}
	seeAlso = append(seeAlso, workItemGetTool)
	return sprintfScope(l.usage, s.of) + " Experimental, behind the work_item_rest_api feature flag. Returns: " + l.returns +
		". See also: " + strings.Join(seeAlso, ", ") + "."
}
