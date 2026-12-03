// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package routes

import "net/http"

// The issues the tracked rows name, one per domain: thirty of the catalog's,
// and GitLab Duo, a domain the catalog does not hold yet, whose issue opens
// it. Each tracks every route of its domain the table declares tracked.
const (
	// issueGroupRoutes tracks the group routes no action reaches.
	issueGroupRoutes = 1605
	// issueProjectRoutes tracks the project routes no action reaches.
	issueProjectRoutes = 1606
	// issueIssueRoutes tracks the issue and work item routes no action reaches.
	issueIssueRoutes = 1607
	// issueAdminRoutes tracks the administration routes no action reaches.
	issueAdminRoutes = 1614
	// issuePackageRoutes tracks the package routes no action reaches.
	issuePackageRoutes = 1615
	// issueVulnerabilityRoutes tracks the vulnerability routes no action reaches.
	issueVulnerabilityRoutes = 1617
	// issueOrbitRoutes tracks the Orbit routes no action reaches.
	issueOrbitRoutes = 1209
	// issueDuoRoutes tracks the GitLab Duo routes no action reaches.
	issueDuoRoutes = 1619
)

// on lists the verbs a row answers, every verb when it lists none.
func on(methods ...string) []string { return methods }

// tracked builds a tracked row: GitLab serves its routes to a caller with a
// token and no action sends them, which the issue tracks.
func tracked(issue, routes int, methods []string, pattern, reason string) routeFamily {
	return routeFamily{Methods: methods, Pattern: pattern, Category: categoryTracked, Reason: reason, Issue: issue, Routes: routes}
}

// downloadTail is why a download a client protocol serves is tracked.
const downloadTail = "; a download is tracked rather than client-protocol, so the action it needs stays in view, one that reads the file bounded by toolutil.MaxDownloadBytes as package.download reads a generic package's"

// download builds a tracked row of the GET routes that serve what a package
// or a model version holds (one of its files, its archive, its source or a
// file inside it), which a client protocol's row never answers: an action
// that downloads it is still to implement. An index or a metadata document a
// client reads to find and resolve packages, and the URL or the location of
// the content, are the protocol's.
func download(issue, routes int, pattern, what string) routeFamily {
	return tracked(issue, routes, on(http.MethodGet), pattern, what+downloadTail)
}

// publicTail is why a route GitLab serves without a token is tracked.
const publicTail = "; GitLab serves it with or without a token (public_endpoint), so it is tracked as any route a token reaches"

// publicEndpoint builds a tracked row of routes that skip the fine-grained
// check as public_endpoint, a protocol's among them: a token reaches them as
// any other route.
func publicEndpoint(issue, routes int, methods []string, pattern, what string) routeFamily {
	return tracked(issue, routes, methods, pattern, what+publicTail)
}

// protocol builds a client-protocol row: the routes a package manager's, a
// model registry's or the GitLab Runner's own client sends, named by the
// protocol.
func protocol(client string, routes int, methods []string, pattern, what string) routeFamily {
	return routeFamily{Methods: methods, Pattern: pattern, Category: categoryClientProtocol, Reason: "the " + client + " protocol: " + what, Routes: routes}
}

// overGraphQL builds a covered-by-graphql row: the actions do the routes'
// operation over GraphQL.
func overGraphQL(actions []string, routes int, methods []string, pattern, reason string) routeFamily {
	return routeFamily{Methods: methods, Pattern: pattern, Category: categoryCoveredByGraphQL, Reason: reason, Actions: actions, Routes: routes}
}

// The GraphQL actions several covered-by-graphql rows stand for.
const (
	actionEpicDiscussionGet = "group.epic_discussion_get"
	actionEpicNoteGet       = "group.epic_note_get"
)

// workItemPattern is one work item of a group, a project or a namespace at
// the REST API GitLab serves behind the work_item_rest_api flag, which a
// covered-by-graphql row per verb answers.
const workItemPattern = "/*/*/-/work_items/*"

// The client protocols several client-protocol rows name.
const (
	debianRepository        = "Debian repository"
	terraformModuleRegistry = "Terraform module registry"
	gitLabRunner            = "GitLab Runner"
)

// routeFamilies answers the routes no action reaches that no rule and no
// inherited decision answers, by the catalog domain whose issue tracks them.
// A row's count is pinned: a re-pin that adds a route under it, or an action
// that starts sending one, moves the count and the gate names the routes. A
// download a client protocol serves, what a package or a model version
// holds, is tracked rather than client-protocol, and so is a public_endpoint
// route, so every action still to implement stays a row whose issue names
// it.
var routeFamilies = []routeFamily{
	// The group domain (issueGroupRoutes).
	tracked(issueGroupRoutes, 3, on(), "/groups/*/approval_rules/**",
		"lists, creates and updates a group's merge request approval rules; project.approval_rule_* manage a project's"),
	tracked(issueGroupRoutes, 1, on(http.MethodGet), "/groups/*/billable_members/*/indirect",
		"lists the memberships a billable member holds through an invited group; group.group_billable_member_memberships_list lists the direct ones"),
	tracked(issueGroupRoutes, 1, on(http.MethodGet), "/groups/*/hooks/*/events",
		"lists the events a group webhook delivered; group.hook_* manage the hook"),
	tracked(issueGroupRoutes, 2, on(http.MethodPut, http.MethodDelete), "/groups/*/labels",
		"updates or deletes a group label named in the body; group.group_label_update and group.group_label_delete hand client-go the label as a string, so its nil check always sends the PUT and DELETE /groups/:id/labels/:name spelling, which names it in the path"),
	tracked(issueGroupRoutes, 1, on(http.MethodDelete), "/groups/*/ldap_group_links/*",
		"deletes an LDAP group link named by its cn alone, through Groups.DeleteGroupLDAPLink; group.ldap_link_delete deletes one by cn or filter in the body and group.ldap_link_delete_for_provider one by provider and cn, two other routes"),
	tracked(issueGroupRoutes, 4, on(), "/groups/*/manage/**",
		"a GitLab.com group's credentials inventory (assignable_when saas) lists, revokes and rotates the group and project access tokens under the group and rotates an enterprise user's personal access token; group.credential_* list and revoke the personal access tokens and SSH keys"),
	tracked(issueGroupRoutes, 1, on(http.MethodGet), "/groups/*/members",
		"lists a group's direct members, through Groups.ListGroupMembers; group.members lists every member, inherited ones included (GET /groups/:id/members/all), another route"),
	tracked(issueGroupRoutes, 4, on(), "/groups/*/members/*/*",
		"sets and removes a member's LDAP access level override, approves a member awaiting approval and sets a user's membership state across the group's hierarchy"),
	tracked(issueGroupRoutes, 1, on(http.MethodPost), "/groups/*/members/approve_all",
		"approves every member of a group awaiting approval"),
	tracked(issueGroupRoutes, 1, on(http.MethodGet), "/groups/*/pending_members",
		"lists the members of a group awaiting approval"),
	tracked(issueGroupRoutes, 4, on(), "/groups/*/saml/**",
		"lists a group's SAML identities, reads and deletes one and updates its extern_uid; group.saml_link_* manage the SAML group links"),
	tracked(issueGroupRoutes, 1, on(http.MethodPost), "/groups/*/secrets_manager/access_token",
		"creates an access token for a group's Secrets Manager"),
	tracked(issueGroupRoutes, 1, on(http.MethodGet), "/groups/*/subgroups",
		"lists a group's direct subgroups, through Groups.ListSubGroups; group.subgroups lists its descendant groups (GET /groups/:id/descendant_groups), another route"),
	tracked(issueGroupRoutes, 1, on(http.MethodPost), "/groups/*/transfer_to_organization",
		"moves a group to an organization; group.transfer moves it under another group"),
	tracked(issueGroupRoutes, 1, on(http.MethodPost), "/organizations",
		"creates an organization, the level above top-level groups, on GitLab.com (assignable_when saas)"),
	tracked(issueGroupRoutes, 1, on(http.MethodDelete), "/organizations/*",
		"soft-deletes an organization, the level above top-level groups"),
	tracked(issueGroupRoutes, 1, on(http.MethodPost), "/organizations/*/restore",
		"an administrator restores a soft-deleted organization, from 19.6"),
	tracked(issueGroupRoutes, 1, on(http.MethodPost), "/organizations/*/transfer_users",
		"an administrator transfers users to an organization, from 19.6"),
	tracked(issueGroupRoutes, 4, on(), "/organizations/*/users/**",
		"lists the users of an organization and adds, updates and removes one, from 19.6"),
	tracked(issueGroupRoutes, 2, on(http.MethodGet), "/groups/*/uploads/**",
		"downloads a group's Markdown upload by its ID or by its secret and name, through GroupMarkdownUploads; group.group_upload uploads one, group.group_upload_* list and delete them, and a download is an action to implement, bounded by toolutil.MaxDownloadBytes"),
	tracked(issueGroupRoutes, 1, on(http.MethodGet), "/groups/*/avatar",
		"downloads a group's avatar, which group.update uploads and removes, through Groups.DownloadAvatar: a download is an action to implement, bounded by toolutil.MaxDownloadBytes"),
	tracked(issueGroupRoutes, 1, on(http.MethodGet), "/groups/*/export_relations/download",
		"downloads a group's relations export, which group.group_relations_schedule schedules, through GroupRelationsExport.ExportDownload: a download is an action to implement, bounded by toolutil.MaxDownloadBytes"),
	tracked(issueGroupRoutes, 5, on(), "/groups/*/wiki_pages/*/notes/**",
		"lists, reads, creates, updates and deletes the comments on a group wiki page; group.wiki_* manage the pages"),
	tracked(issueGroupRoutes, 1, on(http.MethodPost), "/groups/*/wikis/attachments",
		"uploads an attachment to a group wiki; wiki.upload_attachment uploads one to a project's"),
	tracked(issueGroupRoutes, 2, on(http.MethodGet), "/groups/*/epic_boards/*/lists/**",
		"lists an epic board's lists and reads one; group.epic_board_get reads the board"),
	tracked(issueGroupRoutes, 1, on(http.MethodGet), "/groups/*/related_epic_links",
		"lists the related epic links of a group's epics"),
	tracked(issueGroupRoutes, 4, on(), "/groups/*/epics/*/award_emoji/**",
		"lists, reads, adds and deletes an epic's emoji reactions"),
	tracked(issueGroupRoutes, 4, on(), "/groups/*/epics/*/notes/*/award_emoji/**",
		"lists, reads, adds and deletes the emoji reactions on an epic's comment"),
	tracked(issueGroupRoutes, 3, on(), "/groups/*/epics/*/related_epics/**",
		"lists an epic's linked epics, links one and removes a link"),
	tracked(issueGroupRoutes, 2, on(http.MethodGet), "/groups/*/epics/*/resource_state_events/**",
		"lists an epic's state events and reads one; group.event_epic_label_* read its label events"),
	tracked(issueGroupRoutes, 1, on(http.MethodPost), "/groups/*/epics/*/todo",
		"creates a to-do item for an epic"),
	tracked(issueGroupRoutes, 1, on(http.MethodPut), "/groups/*/epics/*/discussions/*",
		"resolves or unresolves an epic discussion, which group.epic_discussion_* create, read and comment on over GraphQL"),
	overGraphQL([]string{"group.epic_list"}, 1, on(http.MethodGet), "/groups/*/-/epics",
		"lists a group's epics, the /-/ spelling of the list group.epic_list sends over GraphQL"),
	overGraphQL([]string{"group.epic_get"}, 1, on(http.MethodGet), "/groups/*/-/epics/*",
		"reads an epic, the /-/ spelling of the epic group.epic_get reads over GraphQL"),
	overGraphQL([]string{"group.epic_issue_list"}, 1, on(http.MethodGet), "/groups/*/-/epics/*/issues",
		"lists an epic's issues, the /-/ spelling of the children group.epic_issue_list lists over GraphQL"),
	overGraphQL([]string{"group.epic_create"}, 1, on(http.MethodPost), "/groups/*/epics/*/epics",
		"creates an epic under a parent epic, which group.epic_create does with parent_id"),
	overGraphQL([]string{"group.epic_update"}, 2, on(http.MethodPost, http.MethodDelete), "/groups/*/epics/*/epics/*",
		"makes an epic the child of another and removes it, which group.epic_update does by setting and clearing its parent_id"),
	overGraphQL([]string{"group.epic_issue_update"}, 1, on(http.MethodPut), "/groups/*/epics/*/epics/*",
		"reorders an epic's child epics, which group.epic_issue_update does for any child the epic's hierarchy holds"),
	overGraphQL([]string{actionEpicDiscussionGet}, 1, on(http.MethodGet), "/groups/*/epics/*/discussions/*/notes",
		"lists the comments of an epic discussion, which group.epic_discussion_get reads with the discussion"),
	overGraphQL([]string{actionEpicNoteGet}, 1, on(http.MethodGet), "/groups/*/epics/*/discussions/*/notes/*",
		"reads one comment of an epic discussion, which group.epic_note_get reads as any note of the epic"),
	tracked(issueGroupRoutes, 1, on(http.MethodGet), "/discover-cert-based-clusters",
		"lists the certificate-based clusters in a group's hierarchy, which GitLab deprecated for the agent for Kubernetes and whose routes the sdk scope declares SUPERSEDED_UPSTREAM"),
	tracked(issueGroupRoutes, 1, on(http.MethodGet), "/ldap/groups",
		"lists the LDAP groups of every provider, which a group's LDAP link names (group.ldap_link_add)"),
	tracked(issueGroupRoutes, 1, on(http.MethodGet), "/ldap/*/groups",
		"lists the LDAP groups of one provider, which a group's LDAP link names (group.ldap_link_add)"),
	// The project domain (issueProjectRoutes).
	tracked(issueProjectRoutes, 1, on(http.MethodGet), "/projects/*/attestations/signing_certificates",
		"lists the certificates a project's attestations are signed with, from 19.6; attestation.list lists the attestations themselves"),
	tracked(issueProjectRoutes, 4, on(), "/projects/*/approval_settings/**",
		"lists a project's approval rules through the approval settings API and creates, updates and deletes one; project.approval_rule_* manage them through the approval rules API"),
	tracked(issueProjectRoutes, 1, on(http.MethodGet), "/projects/*/dependency_firewall/enablement",
		"reads whether the Dependency Firewall is on for a project; project.dependency_firewall_evaluate evaluates a dependency against it"),
	tracked(issueProjectRoutes, 3, on(), "/projects/*/export_relations/**",
		"schedules a project's relations export, reads its status and downloads it; group.group_relations_schedule and group.group_relations_list_status do the first two for a group"),
	tracked(issueProjectRoutes, 2, on(http.MethodGet), "/projects/*/google_cloud/setup/*",
		"downloads GitLab.com's (assignable_when saas) setup scripts of the Google Cloud integration and of runner provisioning"),
	tracked(issueProjectRoutes, 2, on(), "/projects/*/hooks/*/events/**",
		"lists the events a project webhook delivered and resends one; project.hook_* manage the hook"),
	tracked(issueProjectRoutes, 1, on(http.MethodPost), "/projects/*/import/git",
		"imports a repository into an existing project from a Git URL"),
	tracked(issueProjectRoutes, 1, on(http.MethodPost), "/projects/import-relation",
		"imports one relation of an exported project, such as its issues or merge requests, into an existing project"),
	tracked(issueProjectRoutes, 1, on(http.MethodGet), "/projects/*/relation-imports",
		"reads the status of a project's relation import"),
	tracked(issueProjectRoutes, 1, on(http.MethodPost), "/projects/*/import_project_members/*",
		"imports the members of another project into a project"),
	tracked(issueProjectRoutes, 1, on(http.MethodPost), "/projects/remote-import",
		"imports a project from an export archive at a URL; project.import_from_file imports one from a local file"),
	tracked(issueProjectRoutes, 1, on(http.MethodPost), "/projects/remote-import-s3",
		"imports a project from an export archive in an AWS S3 bucket"),
	tracked(issueProjectRoutes, 1, on(http.MethodGet), "/projects/*/integrations",
		"lists a project's active integrations; project.integration_list sends the GET /projects/:id/services spelling GitLab deprecates, so the capability is offered and this route is not sent"),
	tracked(issueProjectRoutes, 1, on(http.MethodPost), "/integrations/jira_connect/subscriptions",
		"subscribes a namespace to a GitLab for Jira Cloud installation, with the JWT the Jira app issues"),
	tracked(issueProjectRoutes, 2, on(http.MethodPut, http.MethodDelete), "/projects/*/labels",
		"updates or deletes a project label named in the body, the spelling GitLab deprecated in 12.4; project.label_update and project.label_delete hand client-go the label as a string, so its nil check always sends the PUT and DELETE /projects/:id/labels/:name spelling, which names it in the path"),
	tracked(issueProjectRoutes, 1, on(http.MethodPut), "/projects/*/labels/promote",
		"promotes a project label named in the body to a group label; project.label_promote sends the PUT /projects/:id/labels/:name/promote spelling, which names it in the path"),
	tracked(issueProjectRoutes, 1, on(http.MethodGet), "/projects/*/members",
		"lists a project's direct members, through ProjectMembers.ListProjectMembers; project.members lists every member, inherited ones included (GET /projects/:id/members/all), another route"),
	tracked(issueProjectRoutes, 1, on(http.MethodPut), "/projects/*/pages/domains/*/verify",
		"verifies a Pages domain, which project.pages_domain_* create, read, update and delete"),
	tracked(issueProjectRoutes, 1, on(http.MethodGet), "/projects/*/pages_access",
		"checks whether the caller may read a project's Pages site"),
	tracked(issueProjectRoutes, 1, on(http.MethodPost), "/projects/*/repository_size",
		"starts a recalculation of a project's repository size"),
	tracked(issueProjectRoutes, 1, on(http.MethodPost), "/projects/*/secrets_manager/access_token",
		"creates an access token for a project's Secrets Manager"),
	tracked(issueProjectRoutes, 1, on(http.MethodGet), "/projects/*/share_locations",
		"lists the groups a project can be shared with, which project.share_with_group shares it with"),
	tracked(issueProjectRoutes, 1, on(http.MethodGet), "/projects/*/transfer_locations",
		"lists the namespaces a project can be transferred to; group.transfer_locations lists a group's and project.transfer transfers it"),
	tracked(issueProjectRoutes, 2, on(http.MethodGet), "/projects/*/uploads/**",
		"downloads a file uploaded to a project's Markdown by its ID or by its secret and name, through ProjectMarkdownUploads; project.upload_* upload, list and delete them, and a download is an action to implement, bounded by toolutil.MaxDownloadBytes"),
	// The issue and work item domain (issueIssueRoutes). The classic issue
	// REST routes issue 1940 tracked are reached: issue.metric_image_list,
	// metric_image_upload, metric_image_update and metric_image_delete,
	// issue.event_issue_weight_get, issue.user_agent_detail,
	// issue.discussion_note_list and discussion_note_get, issue.clone and
	// issue.discussion_resolve.
	overGraphQL([]string{"issue.work_item_list"}, 3, on(http.MethodGet), "/*/*/-/work_items",
		"lists the work items of a group, a project or a namespace through the REST API GitLab serves behind the work_item_rest_api flag, which issue.work_item_list does over GraphQL"),
	overGraphQL([]string{"issue.work_item_create"}, 3, on(http.MethodPost), "/*/*/-/work_items",
		"creates a work item through the REST API GitLab serves behind the work_item_rest_api flag, which issue.work_item_create does over GraphQL"),
	overGraphQL([]string{"issue.work_item_get"}, 3, on(http.MethodGet), workItemPattern,
		"reads a work item through the REST API GitLab serves behind the work_item_rest_api flag, which issue.work_item_get does over GraphQL"),
	overGraphQL([]string{"issue.work_item_update"}, 3, on(http.MethodPatch), workItemPattern,
		"updates a work item through the REST API GitLab serves behind the work_item_rest_api flag, which issue.work_item_update does over GraphQL"),
	overGraphQL([]string{"issue.work_item_delete"}, 3, on(http.MethodDelete), workItemPattern,
		"deletes a work item through the REST API GitLab serves behind the work_item_rest_api flag, which issue.work_item_delete does over GraphQL"),
	overGraphQL([]string{"issue.work_item_update"}, 6, on(http.MethodPost, http.MethodDelete), "/*/*/-/work_items/*/children/*",
		"attaches a child work item and detaches it through the REST API GitLab serves behind the work_item_rest_api flag, which issue.work_item_update does over GraphQL by setting and clearing the child's parent_id"),
	overGraphQL([]string{"group.epic_discussion_list", "group.epic_discussion_create"}, 2, on(http.MethodGet, http.MethodPost), "/groups/*/-/work_items/*/discussions",
		"lists and starts the discussions of a group's work item through the REST API GitLab serves behind the work_item_rest_api flag, which group.epic_discussion_list and group.epic_discussion_create do over GraphQL, reading the group's work item by its iid whatever its type"),
	overGraphQL([]string{actionEpicDiscussionGet}, 1, on(http.MethodGet), "/groups/*/-/work_items/*/discussions/*",
		"reads a discussion of a group's work item through the REST API GitLab serves behind the work_item_rest_api flag, which group.epic_discussion_get does over GraphQL"),
	overGraphQL([]string{actionEpicDiscussionGet, "group.epic_discussion_add_note"}, 2, on(http.MethodGet, http.MethodPost), "/groups/*/-/work_items/*/discussions/*/notes",
		"lists the notes of a discussion of a group's work item and replies to it through the REST API GitLab serves behind the work_item_rest_api flag, which group.epic_discussion_get, reading the discussion with its notes, and group.epic_discussion_add_note do over GraphQL"),
	overGraphQL([]string{actionEpicNoteGet, "group.epic_discussion_update_note", "group.epic_discussion_delete_note"}, 3, on(http.MethodGet, http.MethodPut, http.MethodDelete), "/groups/*/-/work_items/*/discussions/*/notes/*",
		"reads, updates and deletes a note of a discussion of a group's work item through the REST API GitLab serves behind the work_item_rest_api flag, which group.epic_note_get, group.epic_discussion_update_note and group.epic_discussion_delete_note do over GraphQL"),
	overGraphQL([]string{"group.epic_note_list", "group.epic_note_create"}, 2, on(http.MethodGet, http.MethodPost), "/groups/*/-/work_items/*/notes",
		"lists and creates the notes of a group's work item through the REST API GitLab serves behind the work_item_rest_api flag, which group.epic_note_list and group.epic_note_create do over GraphQL"),
	overGraphQL([]string{actionEpicNoteGet, "group.epic_discussion_update_note", "group.epic_discussion_delete_note"}, 3, on(http.MethodGet, http.MethodPut, http.MethodDelete), "/groups/*/-/work_items/*/notes/*",
		"reads, updates and deletes a note of a group's work item through the REST API GitLab serves behind the work_item_rest_api flag (the update and the delete from 19.6), which group.epic_note_get, group.epic_discussion_update_note and group.epic_discussion_delete_note do over GraphQL, a note being one whether or not it starts a thread"),
	overGraphQL([]string{"group.epic_issue_list"}, 1, on(http.MethodGet), "/groups/*/-/work_items/*/children",
		"lists the children of a group's work item through the REST API GitLab serves behind the work_item_rest_api flag, which group.epic_issue_list does over GraphQL"),
	overGraphQL([]string{"group.epic_issue_update"}, 1, on(http.MethodPut), "/groups/*/-/work_items/*/children/*",
		"reorders a child of a group's work item through the REST API GitLab serves behind the work_item_rest_api flag, which group.epic_issue_update does over GraphQL"),
	tracked(issueIssueRoutes, 1, on(http.MethodPut), "/groups/*/-/work_items/*/discussions/*",
		"resolves or unresolves a discussion of a group's work item through the REST API GitLab serves behind the work_item_rest_api flag; group.epic_discussion_* read, start and comment on it, and no action resolves one"),
	tracked(issueIssueRoutes, 9, on(), "/projects/*/-/work_items/*/discussions/**",
		"lists, starts, reads, resolves and replies to the discussions of a project's work item and reads, updates and deletes their notes, through the REST API GitLab serves behind the work_item_rest_api flag; issue.discussion_* do it for an issue through the issues API, and no action does it through this one"),
	tracked(issueIssueRoutes, 5, on(), "/projects/*/-/work_items/*/notes/**",
		"lists, creates, reads, updates and deletes the notes of a project's work item through the REST API GitLab serves behind the work_item_rest_api flag (the update and the delete from 19.6); issue.note_* do it for an issue through the issues API, and no action does it through this one"),
	tracked(issueIssueRoutes, 2, on(http.MethodGet, http.MethodPut), "/projects/*/-/work_items/*/children/**",
		"lists and reorders the children of a project's work item through the REST API GitLab serves behind the work_item_rest_api flag; issue.work_item_get publishes the first page of them, and no action lists or reorders them"),
	tracked(issueIssueRoutes, 9, on(), "/namespaces/*/-/work_items/*/discussions/**",
		"lists, starts, reads, resolves and replies to the discussions of a work item of a namespace named by its ID, a project's or a user's as well as a group's, and reads, updates and deletes their notes, through the REST API GitLab serves behind the work_item_rest_api flag; no action does it through this API"),
	tracked(issueIssueRoutes, 5, on(), "/namespaces/*/-/work_items/*/notes/**",
		"lists, creates, reads, updates and deletes the notes of a work item of a namespace named by its ID through the REST API GitLab serves behind the work_item_rest_api flag (the update and the delete from 19.6); no action does it through this API"),
	tracked(issueIssueRoutes, 2, on(http.MethodGet, http.MethodPut), "/namespaces/*/-/work_items/*/children/**",
		"lists and reorders the children of a work item of a namespace named by its ID through the REST API GitLab serves behind the work_item_rest_api flag; issue.work_item_get publishes the first page of them, and no action lists or reorders them through this API"),
	tracked(issueIssueRoutes, 3, on(http.MethodGet), "/*/*/-/work_items/*/award_emoji",
		"lists a work item's emoji reactions through the REST API GitLab serves behind the work_item_rest_api flag"),
	tracked(issueIssueRoutes, 3, on(http.MethodGet), "/*/*/-/work_items/*/closing_merge_requests",
		"lists the merge requests that close a work item through the REST API GitLab serves behind the work_item_rest_api flag"),
	tracked(issueIssueRoutes, 3, on(http.MethodGet), "/*/*/-/work_items/*/current_user_todos",
		"lists the caller's to-do items on a work item through the REST API GitLab serves behind the work_item_rest_api flag"),
	tracked(issueIssueRoutes, 3, on(http.MethodGet), "/*/*/-/work_items/*/email_participants",
		"lists a work item's email participants through the REST API GitLab serves behind the work_item_rest_api flag"),
	tracked(issueIssueRoutes, 3, on(http.MethodGet), "/*/*/-/work_items/*/feature_flags",
		"lists the feature flags linked to a work item through the REST API GitLab serves behind the work_item_rest_api flag"),
	tracked(issueIssueRoutes, 3, on(http.MethodGet), "/*/*/-/work_items/*/linked_items",
		"lists the items linked to a work item through the REST API GitLab serves behind the work_item_rest_api flag; issue.work_item_get publishes the first page of them, and no action lists them"),
	tracked(issueIssueRoutes, 3, on(http.MethodGet), "/*/*/-/work_items/*/linked_resources",
		"lists the resources linked to a work item through the REST API GitLab serves behind the work_item_rest_api flag"),
	tracked(issueIssueRoutes, 3, on(http.MethodGet), "/*/*/-/work_items/*/related_branches",
		"lists the branches related to a work item through the REST API GitLab serves behind the work_item_rest_api flag"),
	tracked(issueIssueRoutes, 3, on(http.MethodGet), "/*/*/-/work_items/*/related_merge_requests",
		"lists the merge requests related to a work item through the REST API GitLab serves behind the work_item_rest_api flag"),
	// The administration domain (issueAdminRoutes).
	tracked(issueAdminRoutes, 7, on(), "/admin/active_context/**",
		"an administrator manages ActiveContext, the index of code embeddings GitLab Duo searches: lists its connections and activates or deactivates one, updates a collection's options and the namespaces it indexes, and clears or replays its dead queue"),
	tracked(issueAdminRoutes, 1, on(http.MethodPost), "/admin/ai_catalog/seed_external_agents",
		"an administrator seeds the AI catalog with the external agents GitLab manages"),
	tracked(issueAdminRoutes, 4, on(), "/admin/batched_background_migrations/**",
		"an administrator lists and reads a database's batched background migrations and pauses or resumes one"),
	tracked(issueAdminRoutes, 4, on(), "/admin/batched_background_operations/**",
		"an administrator lists and reads the batched background operations and restarts or stops one"),
	tracked(issueAdminRoutes, 4, on(), "/admin/data_management/**",
		"an administrator reads a data model's records and recalculates the checksum of one record or of all of them"),
	tracked(issueAdminRoutes, 1, on(http.MethodGet), "/admin/databases/*/dictionary/tables/*",
		"an administrator reads one table of a database's dictionary"),
	tracked(issueAdminRoutes, 1, on(http.MethodGet), "/databases/*/dictionary/tables",
		"lists the tables of a database's dictionary"),
	tracked(issueAdminRoutes, 3, on(), "/admin/knowledge_graph/namespaces/**",
		"an administrator lists the namespaces the Knowledge Graph indexes and enables or disables one"),
	tracked(issueAdminRoutes, 1, on(http.MethodGet), "/admin/migrations/pending",
		"an administrator lists the database migrations not yet run"),
	tracked(issueAdminRoutes, 2, on(http.MethodGet), "/admin/search/migrations/**",
		"an administrator lists the advanced search migrations and reads one"),
	tracked(issueAdminRoutes, 1, on(http.MethodDelete), "/admin/sidekiq/queues/*",
		"an administrator deletes the jobs of a Sidekiq queue that match the metadata given; admin.sidekiq_* read the Sidekiq metrics"),
	tracked(issueAdminRoutes, 3, on(), "/admin/sidekiq/concurrency_limits/*",
		"an administrator reads a Sidekiq worker's concurrency limit and sets or removes the override of it, from 19.6; admin.sidekiq_* read the Sidekiq metrics"),
	tracked(issueAdminRoutes, 3, on(), "/admin/ssh_certificates/**",
		"an administrator lists, adds and deletes the instance's SSH certificates"),
	tracked(issueAdminRoutes, 2, on(), "/admin/token",
		"an administrator identifies any token GitLab issued and revokes it, the token in the body"),
	tracked(issueAdminRoutes, 6, on(), "/admin/zoekt/**",
		"an administrator manages Zoekt, the exact code search: lists its nodes and the namespaces each indexes, adds or removes a namespace on a node, overrides a namespace's replica count and indexes a project"),
	tracked(issueAdminRoutes, 2, on(http.MethodPut), "/elasticsearch_indexed_namespaces/*",
		"an administrator rolls the namespaces Elasticsearch indexes out to, or back to, a percentage of all namespaces"),
	tracked(issueAdminRoutes, 5, on(), "/experiments/**",
		"a GitLab team member (assignable_when gitlab_team_member) lists GitLab's experiments, reads, forces or clears the variant a context is assigned and drops an experiment's cached assignments"),
	tracked(issueAdminRoutes, 3, on(), "/license/**",
		"an administrator reads a license by its ID, downloads the license usage export and recalculates a license's billable users; admin.license_get reads the current license, admin.license_add adds one and admin.license_delete deletes one"),
	tracked(issueAdminRoutes, 1, on(http.MethodGet), "/licenses",
		"an administrator lists every license the instance holds"),
	tracked(issueAdminRoutes, 3, on(), "/namespaces/*/gitlab_subscription",
		"reads a namespace's GitLab.com subscription, which an administrator (assignable_when admin) creates and updates"),
	tracked(issueAdminRoutes, 2, on(), "/namespaces/*/minutes/**",
		"an administrator records a namespace's purchase of compute minutes and moves purchased packs to another namespace"),
	tracked(issueAdminRoutes, 2, on(), "/namespaces/*/storage/limit_exclusion",
		"an administrator excludes a namespace from the storage limit and removes the exclusion"),
	tracked(issueAdminRoutes, 1, on(http.MethodGet), "/namespaces/storage/limit_exclusions",
		"an administrator lists the namespaces excluded from the storage limit"),
	tracked(issueAdminRoutes, 3, on(), "/namespaces/*/subscription_add_on_purchase/*",
		"an administrator reads, creates and updates a namespace's add-on purchase, such as its GitLab Duo seats"),
	tracked(issueAdminRoutes, 1, on(http.MethodPut), "/namespaces/*",
		"an administrator (assignable_when admin) updates a namespace's plan settings; user.namespace_get and user.namespace_list read namespaces"),
	tracked(issueAdminRoutes, 2, on(), "/hooks/*/custom_headers/*",
		"an administrator sets and deletes a system hook's custom header, beside the URL variables admin.system_hook_set_url_variable and admin.system_hook_delete_url_variable set and delete"),
	tracked(issueAdminRoutes, 1, on(http.MethodPost), "/topics/merge",
		"an administrator merges one topic into another, which admin.topic_* create, read, update and delete"),
	tracked(issueAdminRoutes, 2, on(http.MethodPost), "/usage_data/*",
		"tracks a Service Ping event for the caller, as a counter or as a unique user of the event; admin.usage_data_* read the metrics"),
	tracked(issueAdminRoutes, 1, on(http.MethodPut), "/user/*/credit_card_validation",
		"an administrator (assignable_when admin) records a user's credit card validation"),
	tracked(issueAdminRoutes, 3, on(), "/offline_exports/**",
		"starts, lists and reads an offline transfer export, which moves groups and projects to an instance that cannot reach this one; admin.bulk_import_* drive the direct transfer"),
	tracked(issueAdminRoutes, 1, on(http.MethodPost), "/offline_imports",
		"starts an offline transfer import of an export another instance produced"),
	tracked(issueAdminRoutes, 4, on(), "/projects/*/cluster_agents/*/url_configurations/**",
		"lists, reads, creates and deletes the URL configurations of an agent for Kubernetes, beside the agents and tokens admin.cluster_agent_* manage"),
	tracked(issueAdminRoutes, 1, on(http.MethodGet), "/projects/*/secure_files/*/download",
		"downloads a secure file, which admin.secure_file_* list, read, create and delete, through SecureFiles.DownloadSecureFile: a download is an action to implement, bounded by toolutil.MaxDownloadBytes"),
	tracked(issueAdminRoutes, 4, on(), "/projects/*/terraform/state_protection_rules/**",
		"lists, creates, updates and deletes a project's Terraform state protection rules"),
	tracked(issueAdminRoutes, 2, on(), "/projects/*/terraform/state/*",
		"downloads a Terraform state and writes one, the two requests of terraform's HTTP backend besides the lock admin.terraform_state_lock takes; the download, through TerraformStates.DownloadLatest, is an action to implement, bounded by toolutil.MaxDownloadBytes"),
	tracked(issueAdminRoutes, 1, on(http.MethodGet), "/projects/*/terraform/state/*/versions/*",
		"downloads one version of a Terraform state, which admin.terraform_version_delete deletes, through TerraformStates.Download: a download is an action to implement, bounded by toolutil.MaxDownloadBytes"),
	tracked(issueAdminRoutes, 1, on(http.MethodPut), "/projects/*/error_tracking/settings",
		"creates a project's error tracking settings, through ErrorTracking.CreateErrorTrackingSettings; admin.error_tracking_update_settings sends the PATCH that updates them, another route"),
	// The package domain (issuePackageRoutes).
	protocol(debianRepository, 9, on(http.MethodGet), "/groups/*/-/packages/debian/dists/**",
		"the index files of a group's Debian distribution (Release, InRelease and its signature, the Packages and Sources indexes and their by-hash copies)"),
	download(issuePackageRoutes, 1, "/groups/*/-/packages/debian/pool/**",
		"downloads a Debian package file from a group's repository"),
	download(issuePackageRoutes, 1, "/groups/*/-/packages/maven/**",
		"downloads a Maven package file from a group's repository"),
	protocol("npm", 3, on(), "/groups/*/-/packages/npm/-/package/*/dist-tags/**",
		"the dist-tags of a package in a group's registry (npm dist-tag ls, add and rm)"),
	protocol("NuGet", 2, on(http.MethodGet), "/groups/*/-/packages/nuget/metadata/**",
		"the metadata of a package in a group's feed, by name and by version"),
	protocol("NuGet", 1, on(http.MethodGet), "/groups/*/-/packages/nuget/query",
		"the search of a group's feed"),
	publicEndpoint(issuePackageRoutes, 1, on(http.MethodGet), "/groups/*/-/packages/nuget/index",
		"reads the NuGet V3 service index of a group's feed"),
	publicEndpoint(issuePackageRoutes, 1, on(http.MethodGet), "/groups/*/-/packages/nuget/symbolfiles/**",
		"downloads a symbol file from a group's NuGet feed"),
	publicEndpoint(issuePackageRoutes, 2, on(http.MethodGet), "/groups/*/-/packages/nuget/v2/**",
		"reads the NuGet V2 service index of a group's feed and its $metadata document"),
	download(issuePackageRoutes, 1, "/groups/*/-/packages/pypi/files/**",
		"downloads a PyPI package file from a group's index"),
	protocol("PyPI", 2, on(http.MethodGet), "/groups/*/-/packages/pypi/simple/**",
		"the simple index of a group's packages and of one package"),
	protocol("Composer", 4, on(http.MethodGet), "/group/*/-/packages/composer/**",
		"the repository metadata of a group (packages.json, the p and p2 package metadata)"),
	protocol("Conan", 11, on(), "/packages/conan/v1/conans/**",
		"the v1 recipe and package references of the instance's remote: snapshots, manifests, download and upload URLs, search and the deletion of a recipe"),
	download(issuePackageRoutes, 2, "/packages/conan/v1/files/**",
		"downloads a recipe file or a package file from the instance's Conan remote"),
	protocol("Conan", 2, on(http.MethodPut), "/packages/conan/v1/files/**",
		"the upload of a recipe file or a package file to the instance's remote"),
	protocol("Conan", 2, on(http.MethodGet), "/packages/conan/v1/users/*",
		"the authentication of the instance's remote"),
	publicEndpoint(issuePackageRoutes, 1, on(http.MethodGet), "/packages/conan/v1/ping",
		"checks that the instance's Conan remote answers"),
	protocol("npm", 3, on(), "/packages/npm/-/package/*/dist-tags/**",
		"the dist-tags of a package in the instance's registry (npm dist-tag ls, add and rm)"),
	download(issuePackageRoutes, 1, "/packages/maven/**",
		"downloads a Maven package file from the instance's repository"),
	protocol(terraformModuleRegistry, 1, on(http.MethodGet), "/packages/terraform/modules/v1/*/*/*",
		"the latest version of a module in the instance's module registry"),
	protocol(terraformModuleRegistry, 3, on(http.MethodGet), "/packages/terraform/modules/v1/*/*/*/*",
		"a module version's details, the versions of a module and the download location of its latest version, in the instance's module registry"),
	protocol(terraformModuleRegistry, 1, on(http.MethodGet), "/packages/terraform/modules/v1/*/*/*/*/download",
		"the download location of a module version, which the registry answers with an X-Terraform-Get header"),
	download(issuePackageRoutes, 1, "/packages/terraform/modules/v1/*/*/*/*/file",
		"downloads a module version's archive from the instance's Terraform module registry"),
	protocol("Cargo", 2, on(http.MethodGet), "/projects/*/packages/cargo/*/*",
		"the sparse index of a crate whose name has one or two characters"),
	protocol("Cargo", 2, on(http.MethodGet), "/projects/*/packages/cargo/*/*/:package_name",
		"the sparse index of a crate whose name has three characters or more"),
	protocol("Cargo", 1, on(http.MethodGet), "/projects/*/packages/cargo/config.json",
		"the registry's config.json"),
	protocol("Cargo", 1, on(http.MethodPut), "/projects/*/packages/cargo/**",
		"the publication of a crate"),
	download(issuePackageRoutes, 1, "/projects/*/packages/cargo/*/*/download",
		"downloads a crate from a project's Cargo registry"),
	download(issuePackageRoutes, 1, "/projects/*/packages/composer/archives/**",
		"downloads a Composer package's archive from a project"),
	protocol("Composer", 1, on(http.MethodPost), "/projects/*/packages/composer",
		"the publication of a package from a tag or a branch"),
	protocol("Conan", 11, on(), "/projects/*/packages/conan/v1/conans/**",
		"the v1 recipe and package references of a project's remote: snapshots, manifests, download and upload URLs, search and the deletion of a recipe"),
	download(issuePackageRoutes, 2, "/projects/*/packages/conan/v1/files/**",
		"downloads a recipe file or a package file from a project's Conan v1 remote"),
	protocol("Conan", 2, on(http.MethodPut), "/projects/*/packages/conan/v1/files/**",
		"the upload of a recipe file or a package file to a project's v1 remote"),
	protocol("Conan", 2, on(http.MethodGet), "/projects/*/packages/conan/v1/users/*",
		"the authentication of a project's v1 remote"),
	publicEndpoint(issuePackageRoutes, 1, on(http.MethodGet), "/projects/*/packages/conan/v1/ping",
		"checks that a project's Conan remote answers"),
	protocol("Conan", 4, on(http.MethodDelete, http.MethodPut), "/projects/*/packages/conan/v2/**",
		"the upload of a v2 recipe file or package file and the deletion of a recipe or package revision"),
	protocol("Conan", 3, on(http.MethodGet), "/projects/*/packages/conan/v2/conans/*/*/*/*/*",
		"a v2 recipe's latest revision, its revisions and its package references"),
	protocol("Conan", 2, on(http.MethodGet), "/projects/*/packages/conan/v2/conans/*/*/*/*/revisions/*/*",
		"a v2 recipe revision's files and package references"),
	download(issuePackageRoutes, 1, "/projects/*/packages/conan/v2/conans/*/*/*/*/revisions/*/files/*",
		"downloads a recipe file from a project's Conan v2 remote"),
	protocol("Conan", 2, on(http.MethodGet), "/projects/*/packages/conan/v2/conans/*/*/*/*/revisions/*/packages/*/*",
		"a v2 package's latest revision and its revisions"),
	protocol("Conan", 1, on(http.MethodGet), "/projects/*/packages/conan/v2/conans/*/*/*/*/revisions/*/packages/*/revisions/*/files",
		"the files of a v2 package revision"),
	download(issuePackageRoutes, 1, "/projects/*/packages/conan/v2/conans/*/*/*/*/revisions/*/packages/*/revisions/*/files/*",
		"downloads a package file from a project's Conan v2 remote"),
	protocol("Conan", 1, on(http.MethodGet), "/projects/*/packages/conan/v2/conans/search",
		"the v2 search of a project's remote"),
	protocol("Conan", 2, on(http.MethodGet), "/projects/*/packages/conan/v2/users/*",
		"the authentication of a project's v2 remote"),
	protocol(debianRepository, 9, on(http.MethodGet), "/projects/*/packages/debian/dists/**",
		"the index files of a project's Debian distribution (Release, InRelease and its signature, the Packages and Sources indexes and their by-hash copies)"),
	download(issuePackageRoutes, 1, "/projects/*/packages/debian/pool/**",
		"downloads a Debian package file from a project's repository"),
	protocol(debianRepository, 1, on(http.MethodPut), "/projects/*/packages/debian/*",
		"the upload of a Debian package file"),
	protocol("Go module proxy", 1, on(http.MethodGet), "/projects/*/packages/go/*/@v/list",
		"the versions of a module in a project's proxy"),
	protocol("Go module proxy", 1, on(http.MethodGet), "/projects/*/packages/go/*/@v/:module_version.info",
		"a module version's metadata"),
	download(issuePackageRoutes, 1, "/projects/*/packages/go/*/@v/:module_version.mod",
		"downloads a Go module version's go.mod from a project's proxy"),
	download(issuePackageRoutes, 1, "/projects/*/packages/go/*/@v/:module_version.zip",
		"downloads a Go module version's source archive from a project's proxy"),
	download(issuePackageRoutes, 1, "/projects/*/packages/helm/*/charts/*",
		"downloads a Helm chart from a project's repository"),
	protocol("Helm", 1, on(http.MethodGet), "/projects/*/packages/helm/*/index.yaml",
		"a channel's chart index, which helm repo add and helm repo update read to find the charts"),
	protocol("Helm", 1, on(http.MethodPost), "/projects/*/packages/helm/api/*/charts",
		"the upload of a chart"),
	download(issuePackageRoutes, 1, "/projects/*/packages/maven/**",
		"downloads a Maven package file from a project's repository"),
	protocol("Maven", 1, on(http.MethodPut), "/projects/*/packages/maven/**",
		"the upload of a package file"),
	protocol("MLflow", 1, on(http.MethodPut), "/projects/*/packages/ml_models/**",
		"the upload of a model version's file to the model registry, whose files model_registry.download downloads"),
	protocol("npm", 2, on(http.MethodGet, http.MethodPut), "/projects/*/packages/npm/*",
		"a package's registry metadata and its publication or deprecation"),
	download(issuePackageRoutes, 1, "/projects/*/packages/npm/*/-/*",
		"downloads an npm package's tarball from a project's registry"),
	protocol("npm", 3, on(), "/projects/*/packages/npm/-/package/*/dist-tags/**",
		"the dist-tags of a package in a project's registry (npm dist-tag ls, add and rm)"),
	protocol("NuGet", 4, on(http.MethodDelete, http.MethodPut), "/projects/*/packages/nuget/**",
		"the push of a package, a symbol package or a V2 package to a project's feed and the deletion of a package"),
	download(issuePackageRoutes, 1, "/projects/*/packages/nuget/download/*/*/*",
		"downloads a NuGet package's content from a project's feed"),
	protocol("NuGet", 1, on(http.MethodGet), "/projects/*/packages/nuget/download/*/index",
		"the versions of a package in a project's feed"),
	protocol("NuGet", 2, on(http.MethodGet), "/projects/*/packages/nuget/metadata/**",
		"the metadata of a package in a project's feed, by name and by version"),
	protocol("NuGet", 1, on(http.MethodGet), "/projects/*/packages/nuget/query",
		"the search of a project's feed"),
	publicEndpoint(issuePackageRoutes, 1, on(http.MethodGet), "/projects/*/packages/nuget/index",
		"reads the NuGet V3 service index of a project's feed"),
	publicEndpoint(issuePackageRoutes, 1, on(http.MethodGet), "/projects/*/packages/nuget/symbolfiles/**",
		"downloads a symbol file from a project's NuGet feed"),
	publicEndpoint(issuePackageRoutes, 5, on(http.MethodGet), "/projects/*/packages/nuget/v2/**",
		"reads the NuGet V2 feed of a project: its service index, its $metadata document, the packages it holds and one package's metadata by ID and version"),
	// The download of a package file by its ID and the pipelines that built
	// a package are reached: package.file_download and package.pipeline_list.
	download(issuePackageRoutes, 1, "/projects/*/packages/pypi/files/**",
		"downloads a PyPI package file from a project's index"),
	protocol("PyPI", 2, on(http.MethodGet), "/projects/*/packages/pypi/simple/**",
		"the simple index of a project's packages and of one package"),
	protocol("PyPI", 1, on(http.MethodPost), "/projects/*/packages/pypi",
		"the upload of a package"),
	download(issuePackageRoutes, 1, "/projects/*/packages/rpm/*package_file_id/*",
		"downloads an RPM package file, named by its package file's ID, from a project's repository"),
	protocol("RPM repository", 1, on(http.MethodGet), "/projects/*/packages/rpm/repodata/*",
		"the repository's metadata files (repomd.xml and the primary, filelists and other indexes), which dnf and yum read to resolve packages"),
	protocol("RPM repository", 1, on(http.MethodPost), "/projects/*/packages/rpm",
		"the upload of a package"),
	protocol("RubyGems", 1, on(http.MethodGet), "/projects/*/packages/rubygems/*",
		"the spec indexes (specs, latest_specs and prerelease_specs), which gem reads to find the gems a repository holds"),
	download(issuePackageRoutes, 1, "/projects/*/packages/rubygems/gems/*",
		"downloads a gem from a project's repository"),
	protocol("RubyGems", 1, on(http.MethodGet), "/projects/*/packages/rubygems/quick/**",
		"a gem version's marshaled gemspec, which gem reads to resolve a gem before it downloads it"),
	protocol("RubyGems", 2, on(), "/projects/*/packages/rubygems/api/**",
		"the dependencies of the gems asked for, which Bundler reads, and the push of a gem"),
	download(issuePackageRoutes, 2, "/projects/*/packages/terraform/modules/**",
		"downloads a module's latest version or one version from a project's Terraform module registry"),
	protocol(terraformModuleRegistry, 1, on(http.MethodPut), "/projects/*/packages/terraform/modules/**",
		"the upload of a module version"),
	download(issuePackageRoutes, 2, "/projects/*/dependency_proxy/packages/**",
		"downloads a Maven package file or an npm tarball through a project's dependency proxy for packages, which fetches it from the upstream registry"),
	// The Debian distributions of a project and of a group are reached: the
	// package.debian_distribution_* and package.group_debian_distribution_*
	// actions list, read, create, update and delete them and read one's key.
	// The model registry domain: what the MLflow client speaks. The one
	// artifact file download, GET .../mlflow-artifacts/artifacts/:model_version/*file_path,
	// is reached by model_registry.mlflow_artifact_download.
	protocol("MLflow", 28, on(), "/projects/*/ml/mlflow/api/2.0/mlflow/**",
		"the tracking and model registry API: experiments, runs and their metrics, parameters and tags, registered models, their versions and aliases"),
	protocol("MLflow", 1, on(http.MethodGet), "/projects/*/ml/mlflow/api/2.0/mlflow-artifacts/artifacts",
		"the list of a model version's artifacts"),
	// The virtual registry domain: the virtual_registry.* actions send every
	// route a token reaches (issue 1616), and the cache fill stays Workhorse's.
	protocol("Maven", 1, on(http.MethodPost), "/virtual_registries/packages/maven/:id/*path/upload",
		"the cache fill of a download through a Maven virtual registry, the file Workhorse fetched from the upstream, which only Workhorse may post (require_gitlab_workhorse!)"),
	// The vulnerability domain (issueVulnerabilityRoutes).
	overGraphQL([]string{"vulnerability.confirm"}, 1, on(http.MethodPost), "/vulnerabilities/*/confirm",
		"confirms a vulnerability, which vulnerability.confirm does over GraphQL"),
	overGraphQL([]string{"vulnerability.dismiss"}, 1, on(http.MethodPost), "/vulnerabilities/*/dismiss",
		"dismisses a vulnerability, which vulnerability.dismiss does over GraphQL"),
	overGraphQL([]string{"vulnerability.resolve"}, 1, on(http.MethodPost), "/vulnerabilities/*/resolve",
		"resolves a vulnerability, which vulnerability.resolve does over GraphQL"),
	overGraphQL([]string{"vulnerability.revert"}, 1, on(http.MethodPost), "/vulnerabilities/*/revert",
		"reverts a vulnerability to detected, which vulnerability.revert does over GraphQL"),
	overGraphQL([]string{"vulnerability.get"}, 1, on(http.MethodGet), "/vulnerabilities/*",
		"reads a vulnerability, which vulnerability.get does over GraphQL"),
	overGraphQL([]string{"security_finding.list"}, 1, on(http.MethodGet), "/projects/*/vulnerability_findings",
		"lists the vulnerability findings of a project's pipeline, which security_finding.list does over GraphQL"),
	tracked(issueVulnerabilityRoutes, 3, on(), "/vulnerabilities/*/issue_links/**",
		"lists a vulnerability's related issues, links one and removes a link"),
	tracked(issueVulnerabilityRoutes, 1, on(http.MethodPost), "/vulnerabilities/*/flags/ai_detection",
		"records the result of AI false positive detection on a vulnerability"),
	tracked(issueVulnerabilityRoutes, 6, on(), "/projects/*/vulnerabilities/**",
		"creates a vulnerability from a finding and lists, reads, creates, updates and deletes a vulnerability's notes; ProjectVulnerabilities.CreateVulnerability is decided COVERED_GRAPHQL with its service, and no GraphQL action creates one"),
	tracked(issueVulnerabilityRoutes, 1, on(http.MethodGet), "/occurrences/vulnerabilities",
		"lists the vulnerabilities of a dependency occurrence; dependency.list lists the dependencies"),
	tracked(issueVulnerabilityRoutes, 1, on(http.MethodPost), "/projects/*/security_scans/sast/*",
		"scans a file's content with a SAST scanner service of GitLab.com (assignable_when saas)"),
	tracked(issueVulnerabilityRoutes, 3, on(), "/security/vulnerability_exports/**",
		"creates an export of the instance's vulnerabilities, reads an export and downloads it"),
	tracked(issueVulnerabilityRoutes, 2, on(), "/security/vulnerability_archive_exports/**",
		"reads an export of archived vulnerabilities and downloads it"),
	tracked(issueVulnerabilityRoutes, 2, on(http.MethodPost), "/security/*/*/vulnerability_exports",
		"creates an export of a group's or a project's vulnerabilities"),
	tracked(issueVulnerabilityRoutes, 1, on(http.MethodPost), "/security/*/*/vulnerability_archive_exports",
		"creates an export of a project's archived vulnerabilities"),
	// The Orbit domain (issueOrbitRoutes). The status, schema, tool, query
	// DSL and index routes the orbit.* actions sent until GitLab.com removed
	// them inherit SUPERSEDED_UPSTREAM; the actions read GraphQL and the POST
	// of the MCP endpoint instead.
	tracked(issueOrbitRoutes, 1, on(http.MethodGet), "/orbit/mcp",
		"the SSE listener of Orbit's MCP endpoint; orbit.tools, orbit.dsl, orbit.schema, orbit.command_list and orbit.response_format send its JSON-RPC POST through orbit.callMCP and read the one answer it gives"),
	// The GitLab Duo domain (issueDuoRoutes).
	tracked(issueDuoRoutes, 27, on(), "/ai/duo_workflows/**",
		"the GitLab Duo Agent Platform's flows: creates, reads, updates, restarts, resumes and executes a workflow, writes and reads its checkpoints and events, uploads its session files and reads them and their raw content, reads its catalog items and its trace, the tools and agent privileges it may use and the connection details of its service and WebSocket, reads the Duo Code Review custom instructions, ingests audit events and revokes the workflow's token. Fifteen skip the fine-grained check for ai_workflows_oauth_auth or ai_workflows_token_auth, which a user's token with the api scope calls"),
	tracked(issueDuoRoutes, 1, on(http.MethodPost), "/ai/billable_usage/**",
		"posts GitLab Duo billing events as a Snowplow tracker payload, a route the record leaves without a fine-grained permission"),
	tracked(issueDuoRoutes, 1, on(http.MethodPost), "/ai/llm/git_command",
		"generates Git commands from a description in natural language"),
	tracked(issueDuoRoutes, 1, on(http.MethodPost), "/ai/third_party_agents/direct_access",
		"returns the connection details a third-party agent reaches the Duo Agent Platform with"),
	tracked(issueDuoRoutes, 1, on(http.MethodPost), "/chat/completions",
		"asks GitLab Duo Chat for a response"),
	tracked(issueDuoRoutes, 4, on(http.MethodPost), "/code_suggestions/*",
		"GitLab Duo Code Suggestions: generates completions, returns the connection details and the direct access to the AI gateway, and checks that code suggestions are enabled"),
	tracked(issueDuoRoutes, 2, on(), "/mcp",
		"GitLab's own MCP server, a JSON-RPC handler and its SSE listener"),
	tracked(issueDuoRoutes, 5, on(), "/projects/*/ai_agent/**",
		"registers an external agent's identity on a project, creates, lists and completes its sessions and ingests its audit events"),
	// The runner domain: what the GitLab Runner process sends with its own
	// authentication token. Both skip the fine-grained check for
	// runner_token_auth, which excludes neither because runner actions
	// already send a runner's token, so the reason is this row's. The list of
	// a runner's projects is reached by runner.projects.
	protocol(gitLabRunner, 1, on(http.MethodDelete), "/runners/managers",
		"a runner process unregisters its manager (its system_id) with the runner's authentication token when it shuts down; runner_token_auth, and no token-driven action has a manager of its own to remove"),
	protocol(gitLabRunner, 1, on(http.MethodPost), "/jobs/request",
		"a runner process polls for the next job to run with the runner's authentication token, and a job handed out is one the runner is then expected to run and report; runner_token_auth, and no token-driven action runs jobs"),
}
