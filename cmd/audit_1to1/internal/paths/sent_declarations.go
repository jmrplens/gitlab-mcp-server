// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import (
	"slices"
	"sort"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/requestinventory"
)

// sentDeclaration answers a finding of the sent dimension: a field GitLab's
// document lists among an operation's response properties that the endpoint
// does not send, so that the field is a defect of the document rather than a
// gap in the surface.
//
// It is the same shape [shapeDeclaration] has, for the other direction of the
// same join, and it meets the same bar: GitLab's own source or documentation
// page saying what the endpoint sends. A declaration names the component the
// finding was read on rather than an operation, because a finding carries the
// operations of its type or package as a whole and the component per field.
// The fingerprint lookup of a key is described as answering with a user and
// answers with a key, and the user's fields are exactly the ones read on
// UserWithAdmin.
type sentDeclaration struct {
	// Package is repository relative, spelled the way [publishedType.Package]
	// spells it.
	Package string
	// Entity is the component the findings were read on.
	Entity string
	// Type narrows the declaration to one output type of the package. Empty
	// answers every type, which is what a declaration about the package's
	// route set wants. It is set where a package publishes one type per GitLab
	// entity and only one of them is being answered: the type grain holds each
	// of them against the union of endpoints their shared client-go struct
	// reaches, so without this a splat over the entity would silence the type
	// that really does model it.
	//
	// A declaration naming a type and one field answers the package grain's
	// finding on the same package, entity and field as well. The package grain
	// reports a field no type of the package publishes, so the reason the named
	// type leaves it out is the package's reason as far as that type goes, and
	// another type of the package leaving the same key out is still reported
	// at the type grain, where the declaration does not reach it. A splat
	// naming a type never does: it answers what one type does with a whole
	// entity, which says nothing about the rest of the package.
	Type string
	// Under names the response property a nested finding sits under, and is
	// empty for a declaration about a response's own keys. A declaration
	// answers a finding only when the two agree, so one about a merge
	// request's head_pipeline never answers the same key of its pipeline, and
	// one about the top level never answers a key of an object inside it.
	Under string
	// Field is the json name, or "*" for every field read on the component.
	Field string
	// Category says what kind of absence this is.
	Category string
	// Reason says why, in the words a reviewer needs to judge whether it still
	// holds.
	Reason string
}

// Sent declaration categories.
const (
	// categoryDocumentedNotSent is a response the document describes for an
	// operation and the endpoint does not send: the operation's description
	// names one entity and its handler presents another.
	categoryDocumentedNotSent = "documented-response-is-not-the-one-sent"
	// categoryOptionNeverPassed is a field the entity exposes under an
	// option of the presenter, which no endpoint of the package passes: the
	// record marks it sent-when, and on these routes the when never holds.
	categoryOptionNeverPassed = "entity-option-no-endpoint-passes"
	// categoryOptionTurnedOff is its mirror image, for a presenter option
	// whose default is to send: the endpoint does name the option, and names
	// it false. The two are kept apart because reading the condition alone
	// gives the wrong answer for each. `options.fetch(:x, false)` is silent
	// unless a route asks, so "no route passes it" settles it; a default of
	// true is sent unless a route refuses, so the same reasoning would
	// publish a key the endpoint suppresses on every response.
	categoryOptionTurnedOff = "entity-option-the-endpoint-turns-off"
	// categoryOptionNeverRequested is the third reading of a presenter option,
	// where the route does declare it as a request parameter and passes it
	// through, and this package's own requests never send it. The evidence is
	// therefore the request inventory rather than the route: the key can be on
	// that endpoint's response, and never on one this package asked for. Kept
	// apart from [categoryOptionNeverPassed] because it is the one of the
	// three that a change here, and not only a GitLab release, can retire: a
	// package that starts sending the parameter starts receiving the key. That
	// change leaves the finding exactly where it was, so [optionEvidence] holds
	// each declaration to the route's params and the package's recorded
	// requests rather than trusting its match.
	categoryOptionNeverRequested = "entity-option-this-package-never-requests"
	// categoryEntityPublishedElsewhere is an entity the package does surface,
	// on another type or under a shape of this server's own, so the field
	// names the comparison looks for are not the names the caller reads.
	categoryEntityPublishedElsewhere = "entity-published-by-another-type-or-shape"
	// categorySDKRouteNeverCalled is an entity that reached a type through
	// client-go rather than through anything this server does: a service
	// method answering with the struct the type pairs with sends to an
	// endpoint no handler here calls, so [readSDKRoutes] puts that endpoint,
	// and whatever entity it answers with, into the union in front of a type
	// that has never held one of its responses.
	categorySDKRouteNeverCalled = "sdk-route-no-handler-calls"
	// categorySDKRouteFillsAnotherType is its sibling for the case where this
	// repository does call the endpoint, into a different output type. Several
	// types here decode one client-go struct from different route sets, and
	// [readSDKRoutes] unions every endpoint that struct's methods reach in
	// front of all of them, so the entity behind an endpoint a given type is
	// never filled from is still held against it. The two are kept apart
	// because the evidence differs: the other is answered by showing that
	// nothing calls the method, and this one by showing which routes fill the
	// type.
	categorySDKRouteFillsAnotherType = "sdk-route-fills-another-type"
	// categorySubclassCannotSatisfy is a condition on the class of the object
	// being presented that the class this entity is ever given cannot satisfy.
	// It is not an option nobody passes and not a license nobody holds: no
	// request, no parameter and no license can make it true, because the two
	// classes are siblings rather than one being the other's ancestor. Kept
	// apart from the option categories because the evidence is the model
	// hierarchy rather than a route's parameters, and because no route
	// declaring something can ever retire it.
	categorySubclassCannotSatisfy = "entity-condition-the-presented-class-cannot-satisfy"
	// categoryAbilityNoRoleGrants is a condition asking the policy for an
	// ability that no role grants on the kind of source these routes present,
	// so no caller, request, parameter or license makes it true on them. Kept
	// apart from [categorySubclassCannotSatisfy] because the evidence is the
	// authorization model (config/authz/roles and the policy that enables a
	// role's permissions per scope) rather than the model hierarchy, and
	// because a GitLab release that grants the ability in the other scope
	// retires it.
	categoryAbilityNoRoleGrants = "entity-condition-an-ability-no-role-grants-on-the-source"
	// categoryConstantEmpty is a field the entity renders through a block that
	// returns the same empty value whatever the object: the key can arrive, and
	// never with anything in it, so publishing it would offer a key no answer
	// fills. It is GitLab's way of deprecating a key without removing it. Kept
	// apart from the condition categories because the condition is beside the
	// point: it can hold and the value is still empty, and only a GitLab
	// release that removes the block retires the declaration.
	categoryConstantEmpty = "entity-renders-a-constant-empty-value"
	// categoryCompactRow is a key the endpoint does send, which a compact row
	// leaves out on purpose. It is the one category here that answers a
	// finding true of GitLab: the row keeps what tells the objects of a list
	// apart and lets a caller pick one, and repeating the rest of the entity
	// on every row is a token cost the list does not pay, since one action
	// returns the whole object. The reason names that action, so a caller
	// told the key is missing knows where it is. A key the row's caller needs
	// is published instead, and a declaration of this category is a decision
	// about the surface that a later need can overturn rather than a fact
	// about GitLab's record. It is therefore made one key at a time and for
	// one type, by [compactRow], so that a key GitLab adds to the entity is a
	// finding and not a decision nobody made.
	categoryCompactRow = "compact-row-leaves-it-to-the-detail-action"
	// categoryAssociationNullOnScope is an association the entity exposes
	// that is always null on the routes a package calls, because every object
	// those routes present belongs to another scope: a board's project on the
	// group board routes. The key arrives and carries nothing, so publishing it
	// would advertise a value no answer of these routes holds. Kept apart from
	// [categoryConstantEmpty] because the evidence is the scope of the routes
	// rather than a block that ignores its object, and the same key is filled
	// on the routes of the other scope.
	categoryAssociationNullOnScope = "entity-association-null-on-these-routes"
	// categoryAssociationNeverPreloaded is a key the entity exposes only when
	// an association of its object was preloaded, which the routes a package
	// calls never do: the status of a commit's author, which the context
	// commits routes look up by email without loading it. No caller,
	// parameter or license makes the condition hold on these routes. Kept
	// apart from [categorySubclassCannotSatisfy] because the evidence is how
	// the route loads its objects rather than the model hierarchy, and a
	// GitLab release that preloads the association retires the declaration.
	categoryAssociationNeverPreloaded = "entity-condition-an-association-the-route-never-preloads"
	// categoryConfirmationOnly is a key of the response to a write that this
	// server answers with a confirmation instead, because the response echoes
	// objects the caller named to make the write and another action returns
	// in full. Like [categoryCompactRow] it answers a finding true of GitLab
	// and is a decision about the surface, and its reason names the actions
	// that return what the confirmation leaves out.
	categoryConfirmationOnly = "write-answers-with-a-confirmation"
	// categoryReadForItsOwnUse is a response a package reads to decide
	// something and returns nothing of: a pre-check that lists a merge
	// request's diffs to tell a caller a line is outside them before GitLab
	// refuses the write. None of its keys is a gap in the package's surface,
	// which never answers with the object, and the action that does answer
	// with it is named in the reason.
	categoryReadForItsOwnUse = "endpoint-the-package-reads-for-its-own-use"
	// categoryMintedForViewer is a key GitLab mints for the token's own user
	// rather than reads off the object, and that works as a credential: the
	// address a user emails to comment as themselves, which carries their
	// incoming email token. Like [categoryCompactRow] it answers a finding
	// true of GitLab and is a decision about the surface: an output is copied
	// into structured content other readers of a conversation may see, so the
	// value is withheld whatever the caller's fields ask for. The GraphQL
	// shape audit withholds the same value under its viewer category
	// (cmd/audit_graphql_shapes).
	categoryMintedForViewer = "value-minted-for-the-viewer-not-republished"
)

// reasonCreateNoteEmail answers create_note_email on the REST work item
// entities, which the work item children and relation packages leave out.
const reasonCreateNoteEmail = "lib/api/entities/work_items/conditional_exposure_helpers.rb exposes create_note_email " +
	"whenever the request's fields names it (entity.requested?), and the value is the address GitLab mints for the " +
	"token's own user to comment on the work item by email, carrying that user's incoming email token: whoever holds it " +
	"can post notes as that user. It identifies nothing about the work item, and an output is copied into structured " +
	"content other readers may see, so the package does not publish it, as the GraphQL work item documents leave " +
	"WorkItem.createNoteEmail out."

// The packages and entities the compact-row declarations name. The two
// milestone packages share one reason per entity, since a project milestone and
// a group milestone list the same two entities through routes of the same
// shape; the commits package lists the merge request entity again.
const (
	milestonesPkg      = toolsDir + "/milestones"
	groupMilestonesPkg = toolsDir + "/groupmilestones"
	commitsPkg         = toolsDir + "/commits"
	issueBasicEntity   = "API::Entities::IssueBasic"
	// mrContextCommitsPkg and commitWithLinkEntity name the context commit
	// row and the entity its list route presents, spelled once because the
	// keys the row does not publish are declared one by one.
	mrContextCommitsPkg  = toolsDir + "/mrcontextcommits"
	commitWithLinkEntity = "API::Entities::CommitWithLink"
	// repositorySubmodulesPkg is the submodule package, which three
	// declarations name: the commit stats it never asks for and the tree and
	// superproject it reads for its own use.
	repositorySubmodulesPkg = toolsDir + "/repositorysubmodules"
	mrBasicEntity           = "API::Entities::MergeRequestBasic"
	// mrEntity is the single merge request entity, which the related merge
	// requests of an issue and the merge request a note's position names
	// present.
	mrEntity = "API::Entities::MergeRequest"
)

// The context commit answers: why the commit types meet the list's entity at
// all, and why the row leaves out the six keys it does not publish. The list
// route presents `with: Entities::CommitWithLink, type: :full, request:
// merge_request` (lib/api/merge_requests.rb), and GitLab annotates it so from
// 19.5 (gitlab-org/gitlab!260487); the four keys the row does publish are
// read off the captured response, as mrcontextcommits.CommitItem records.
const (
	reasonContextCommitsFillAnotherType = "client-go's MergeRequestContextCommits.ListMergeRequestContextCommits answers " +
		"with gl.Commit, the struct this type decodes, so the union in front of it takes in " +
		"GET /projects/:id/merge_requests/:merge_request_iid/context_commits, which GitLab annotates with " +
		"Entities::CommitWithLink from 19.5, the entity its handler presents. This repository calls that route only from " +
		"internal/tools/mrcontextcommits, into CommitItem, which publishes what the list sends; no handler of the commits " +
		"package calls it, and every other route in the union presents Entities::Commit or Entities::CommitDetail, which " +
		"send none of the keys CommitWithLink adds."
	reasonContextCommitURL = "lib/api/entities/commit_with_link.rb renders commit_url as project_commit_url(request.project, " +
		"commit) and commit_path as the same address's path, and the route passes the merge request as the request, whose " +
		"project is the one the context commit was rebuilt in (MergeRequestContextCommit#to_commit). That is the address " +
		"the Commit entity already sends as web_url, which CommitItem publishes, so the key would say web_url again."
	reasonContextCommitOptions = "lib/api/entities/commit_with_link.rb exposes prev_commit_id and next_commit_id as " +
		"options[:prev_commit_id] and options[:next_commit_id], and pipeline_status_path only when options[:pipeline_ref] " +
		"is set. The list route presents with type, request and nothing else, so type: :full holds and the three blocks " +
		"return nil whatever the commit: the keys arrive null on every commit, and no request parameter of the route can " +
		"set the options."
	reasonContextCommitSignature = "lib/api/entities/commit_with_link.rb renders signature_html through " +
		"CommitPresenter#signature_html, which is nil for a commit without a signature, and every commit of this route is " +
		"one: MergeRequestContextCommit#to_commit rebuilds it with Commit.from_hash from the row GitLab stored, and " +
		"Commit#raw_signature_type reads the signature off a Gitaly commit the hash does not carry. On this route the " +
		"block returns nil whatever the commit."
)

// reasonVulnerabilityRelatedIssueRow answers what a vulnerability's related
// issue row leaves to issue.get.
const reasonVulnerabilityRelatedIssueRow = "GET /vulnerabilities/:id/issue_links presents Entities::VulnerabilityRelatedIssue " +
	"(ee/lib/api/vulnerability_issue_links.rb), an IssueBasic with the link's id and type. The row keeps the identifiers " +
	"and the project, title, description, state, type, confidentiality, labels, author, assignees, milestone, weight, due " +
	"date, web URL and the created, updated and closed instants, with the link, which is what says which issue tracks the " +
	"vulnerability and how, and leaves the rest to issue.get, which returns the whole issue: the deprecated single " +
	"assignee, who closed it, the discussion lock, the vote, merge request and blocking issue counts, the start date, time " +
	"tracking and task completion."

// The milestone rows' answers: what the row keeps, and why the rest is the
// detail action's.
const (
	reasonMilestoneIssueRow = "the milestone issue lists (GET /projects/:id/milestones/:milestone_id/issues and " +
		"GET /groups/:id/milestones/:milestone_id/issues) present Entities::IssueBasic through milestone_issuables_for in " +
		"lib/api/milestone_responses.rb. " +
		"The row keeps the identifiers and the project, title, state, labels, author, assignees, confidentiality, weight, " +
		"due date, web URL and the created, updated and closed instants, which is what tells the issues of a milestone " +
		"apart, and leaves the rest to issue.get, which returns the whole issue for the one a caller picks: the " +
		"description and start date, the type (sent twice, as type and issue_type), who closed it, the discussion lock, " +
		"the vote counts, the note, merge request and blocking issue counts, time tracking and task completion, the " +
		"deprecated single assignee, and the milestone, which is the one being listed."
	reasonMilestoneMergeRequestRow = "the milestone merge request lists (GET /projects/:id/milestones/:milestone_id/merge_requests " +
		"and GET /groups/:id/milestones/:milestone_id/merge_requests) present Entities::MergeRequestBasic through " +
		"milestone_issuables_for in lib/api/milestone_responses.rb. The row keeps the identifiers and the project, title, state, draft flag, detailed " +
		"merge status, both branches, labels, author, assignees, reviewers, web URL and the created, updated, merged and " +
		"closed instants, and leaves the rest to merge_request.get, which returns the whole merge request for the one a " +
		"caller picks: the description, the source and target projects, the three SHAs, the merge and squash options and " +
		"schedule, who merged or closed it and the merge user, the conflict and discussion state, the import origin, the " +
		"references, time tracking, task completion, the vote and note counts and the approvals required, the deprecated " +
		"merge_status, work_in_progress, reference and single assignee, and the milestone, which is the one being listed."
	reasonMilestoneRenderHTMLNeverPassed = "lib/api/entities/merge_request_basic.rb exposes title_html and description_html only " +
		"when the presenter is given render_html, and the milestone merge request lists declare no parameter but the " +
		"milestone, its parent and the page, so Grape passes the option on neither and the keys are never on their responses."
	reasonCommitMergeRequestRow = "GET /projects/:id/repository/commits/:sha/merge_requests presents Entities::MergeRequestBasic " +
		"(lib/api/commits.rb). The row keeps the identifiers and the project, title, state, draft flag, both branches, the " +
		"merge commit SHA, labels, author, web URL and the created, updated, merged and closed instants, which is what says " +
		"which merge request carried the commit and where it landed, and leaves the rest to merge_request.get, which returns " +
		"the whole merge request: the description, the source and target projects, the source and squash SHAs, the merge " +
		"and squash options and schedule, the detailed merge status, who merged or closed it and the merge user, the " +
		"assignees and reviewers, the milestone, the conflict and discussion state, the import origin, the references, time " +
		"tracking, task completion, the vote and note counts and the approvals required, and the deprecated merge_status, " +
		"work_in_progress, reference and single assignee."
	reasonCommitRenderHTMLNeverPassed = "lib/api/entities/merge_request_basic.rb exposes title_html and description_html only " +
		"when the presenter is given render_html, and GET /projects/:id/repository/commits/:sha/merge_requests declares " +
		"no such parameter (only sha, state and the page), so the keys are never on its response."
	reasonGroupProjectRow = "GET /groups/:id/projects and GET /groups/:id/projects/shared present Entities::Project, or " +
		"Entities::BasicProjectDetails when the caller passes simple, through present_projects in lib/api/groups.rb. The row " +
		"keeps the names and paths, the web and clone URLs, visibility, default branch, topics, the star and fork counts, " +
		"the archived flag and the created and last-activity instants, which is what tells the projects of a group apart and " +
		"lets a caller open or clone one, and leaves the rest to project.get, which returns the whole project: the " +
		"namespace, owner and creator, the fork parent, the avatar and readme links and the API links, the rendered " +
		"description, the deprecated tag_list, the last update, whether the repository is empty, the open issue count and " +
		"statistics, the import and mirror state, the pending deletion, the groups it is shared with, the custom " +
		"attributes and compliance frameworks, and every project setting: each feature's access level and enabled flag, " +
		"the CI/CD, merge, merge train, squash, template, container registry, Duo, security, service desk, runner and " +
		"email settings."
	reasonTransferLocationsPresented = "lib/api/groups.rb describes GET /groups/:id/transfer_locations with `success Entities::Group` " +
		"and presents `present_groups params, groups, serializer: Entities::PublicGroupDetails`: BasicGroupDetails (id, web_url, " +
		"name) plus avatar_url, full_name and full_path, the six keys this type publishes. The record holds the route under the " +
		"annotated entity, so every other key of a group is reported against a response that carries none of them."
	reasonUpcomingJobRow = "GET /projects/:id/resource_groups/:key/upcoming_jobs presents Entities::Ci::JobBasic " +
		"(lib/api/ci/resource_groups.rb). The row keeps the ID, name, status, stage, ref, the tag and allow-failure flags, " +
		"the pipeline, web URL and creation time, which is what tells the jobs waiting on the group apart and where each " +
		"comes from. The user, commit and project are job.get's, which returns the whole job, and the fields of a run " +
		"(started_at, finished_at, erased_at, duration, queued_duration, coverage and failure_reason) describe a job that " +
		"has run, which a job waiting on the resource group has not. GET /projects/:id/resource_groups/:key/current_job " +
		"presents the same entity for the one job holding the lock, in the same row: that job is running or about to, so " +
		"its card sends a model to job.get for when it started, who ran it and how long it has taken."
)

// The member-family package paths, spelled once because several declarations
// share each and a repeated literal is what a reader has to compare by eye.
const (
	accessRequestsPkg = toolsDir + "/accessrequests"
	groupMembersPkg   = toolsDir + "/groupmembers"
	groupsPkg         = toolsDir + "/groups"
	issuesPkg         = toolsDir + "/issues"
	projectsPkg       = toolsDir + "/projects"
)

// userBasicEntity is the user object every other user entity inherits, and
// what GET /projects/:id/users presents directly.
const userBasicEntity = "API::Entities::UserBasic"

// reasonSystemHookSibling answers organization_id on the project and group
// hook entities.
const reasonSystemHookSibling = "lib/api/entities/hook.rb:17 exposes organization_id only when the presented hook is_a?(SystemHook). " +
	"ProjectHook (app/models/hooks/project_hook.rb:3), GroupHook (ee/app/models/hooks/group_hook.rb:3) and SystemHook " +
	"(app/models/hooks/system_hook.rb:3) are all siblings under WebHook, so a hook these two entities render is never a " +
	"SystemHook and no response of theirs can carry the key. Nothing a caller sends can change that."

// The two packages whose Output is one and the same type,
// toolutil.MergeRequestOutput, reported once under each package that aliases
// it and so answered once under each.
const (
	mergeRequestsPkg           = toolsDir + "/mergerequests"
	deploymentMergeRequestsPkg = toolsDir + "/deploymentmergerequests"
)

// The two merge request note packages, which read the merge request and its
// diffs to check a position before the write, and the draft note package,
// which also reads the instance's version to choose what an update sends.
const (
	mrDiscussionsPkg = toolsDir + "/mrdiscussions"
	mrDraftNotesPkg  = toolsDir + "/mrdraftnotes"
)

// The three group-scoped user packages, beside internal/tools/users. All four
// publish a user, all four pair with client-go's User, and only the last is
// filled from an instance-wide route.
const (
	enterpriseUsersPkg = toolsDir + "/enterpriseusers"
	groupSAMLPkg       = toolsDir + "/groupsaml"
	usersPkg           = toolsDir + "/users"
)

// The two packages that publish a user embedded under the user key of what
// they return, whole: a job's or a bridge's user, which lib/api/entities/ci
// renders with API::Entities::User, and the user behind an SSH or deploy key,
// which SSHKeyWithUser and DeployKeyWithUser render with UserPublic.
const (
	jobsPkg        = toolsDir + "/jobs"
	keysPkg        = toolsDir + "/keys"
	userEntity     = "API::Entities::User"
	embeddedUserAt = "user"
)

// searchPkg publishes a row per search scope, each held to the entity its
// scope selects (scope_entities.go). It is spelled whole rather than joined to
// toolsDir, for the reason reasonCodeSearchGroupID is one literal; a
// declaration naming a package path that does not exist is reported stale.
const searchPkg = "internal/tools/search"

// reasonCodeSearchGroupID answers the one key of the blob entity a code search
// can never carry. It is one literal rather than parts joined with +, because
// a package-level initializer carries no statement counter and every operator
// in one is a mutant the mutation run reports as not covered.
const reasonCodeSearchGroupID = "lib/api/entities/blob.rb exposes group_id only `if: ->(object) { object.is_a?(Gitlab::Search::FoundWikiPage) }`. The blobs scope presents Gitlab::Search::FoundBlob on every engine: basic search (Gitlab::FileFinder in lib/gitlab/file_finder.rb, for a path match and a content match alike), advanced search (parse_search_result in ee/lib/gitlab/elastic/search_results.rb) and exact code search (parse_zoekt_search_result in ee/lib/search/zoekt/search_results.rb), and FoundWikiPage is a SimpleDelegator over a FoundBlob that only the wiki_blobs scope builds. search.WikiBlobOutput, which that scope fills, publishes the key."

// The five user entities the eleven endpoints behind client-go's User present.
// UserPublic is what every group-scoped list answers with; the other four
// belong to routes only internal/tools/users calls.
const (
	userPublicEntity           = "API::Entities::UserPublic"
	userProfileEntity          = "API::Entities::UserProfile"
	userWithAdminEntity        = "API::Entities::UserWithAdmin"
	userDetailsWithAdminEntity = "API::Entities::UserDetailsWithAdmin"
	serviceAccountEntity       = "API::Entities::ServiceAccount"
)

// reasonGroupScopedUserRoutes answers the six keys held against the three
// group-scoped user types that only an instance-wide route can send.
//
// It is one reason for eighteen findings because it is one artifact. All four
// user output types pair with client-go's User, and readSDKRoutes unions the
// eleven endpoints its service methods reach in front of every one of them.
// Three of those endpoints fill these types: GET /groups/:id/enterprise_users
// (and its single-user sibling), /provisioned_users and /saml_users, each of
// which GitLab presents `with: ::API::Entities::UserPublic` and not merely
// annotates that way. The keys here are on entities the other eight endpoints
// present, and internal/tools/users is where they are published.
const reasonGroupScopedUserRoutes = "the three group-scoped user endpoints present ::API::Entities::UserPublic, which carries none of these keys: " +
	"bio_html comes from lib/api/entities/users/bio_html.rb, which only UserProfile includes and only GET /users/:id presents; " +
	"enterprise_group_id, enterprise_group_associated_at and provisioned_by_group_id come from " +
	"ee/lib/ee/api/entities/user_with_admin.rb and provisioned_by_project_id, since 19.4, from lib/api/entities/user_with_admin.rb, " +
	"the entity only instance routes present (POST /users and PUT /users/:id, and GET /users and GET /user to an administrator); and " +
	"unconfirmed_email is not a user key at all but one of the six on lib/api/entities/service_account.rb, which POST /service_accounts " +
	"answers with. All six reach this type only because it decodes the same gl.User those endpoints do, and internal/tools/users is " +
	"the package those routes fill."

// reasonGroupScopedUserDetails answers the keys of the second entity
// GET /users/:id presents ([besideEntities]) on the same three types.
const reasonGroupScopedUserDetails = "the three group-scoped user endpoints present ::API::Entities::UserPublic, and " +
	"API::Entities::UserDetailsWithAdmin (lib/api/entities/user_details_with_admin.rb, and its Enterprise Edition half for plan and trial) is what " +
	"GET /users/:id alone presents, to an administrator, an auditor or a holder of a custom admin role that reads users " +
	"(lib/api/users.rb, line 302 at v19.7.0-ee). The keys reach this " +
	"type only because it decodes the same gl.User, and internal/tools/users, which that route fills, publishes all six."

// The two entities internal/tools/groupmembers publishes: a membership, and a
// user who costs a seat, which the billable members route annotates as what it
// presents from 19.7 on.
const (
	memberEntity         = "API::Entities::Member"
	billableMemberEntity = "API::Entities::BillableMember"
)

// accessRequesterEntity is what the access-request routes present: UserBasic
// merged in, and requested_at.
const accessRequesterEntity = "API::Entities::AccessRequester"

// The two access-request types, split so that each publishes the entity its
// own routes present. Both decode client-go's AccessRequest, which is what
// every one of the six routes answers with in client-go, so the type grain
// holds each against the union and reports the other entity's keys.
const (
	reasonAccessRequesterNotAMember = "accessrequests.Output is filled by the two access-request lists and the two requests " +
		"to join (lib/api/access_requests.rb), which present Entities::AccessRequester: UserBasic merged in, and requested_at, " +
		"which this type publishes. Member is what the two approve routes present, and accessrequests.MemberOutput, which " +
		"they fill, publishes it. A pending request is a person asking, not a membership, so none of Member's keys has ever " +
		"been on a response this type is read from."
	reasonApprovedMemberNotARequester = "accessrequests.MemberOutput is filled by the two approve routes (lib/api/access_requests.rb), " +
		"which present Entities::Member and not Entities::AccessRequester. requested_at belongs to the pending request the " +
		"approval ended, and accessrequests.Output, which the lists and the requests to join fill, publishes it."
)

// The two-factor key Member exposes since 19.4, on the two member types whose
// routes can never send it. lib/api/entities/member.rb gates it on
// `Ability.allowed?(opts[:current_user], :read_two_factor_member, opts[:source]
// || member.source)`, and config/authz/roles/owner.yml lists that ability in
// its group section alone (line 166 at 19.4.1-ee), which the admin role
// inherits; ProjectPolicy enables each role's project permissions through
// app/policies/concerns/authz/role_permissions.rb and has no rule of its own
// for it. internal/tools/groupmembers publishes the key, since its routes ask
// the ability of a group.
const (
	reasonMemberTwoFactorOnProject = "every route internal/tools/members is filled from is a project member route in " +
		"lib/api/members.rb, which presents Entities::Member with the project as source, or with no source on the PUT, " +
		"where member.source is the same project. read_two_factor_member is granted by no role in a project scope, so " +
		"the ability is refused to every caller and the key is never on these responses."
	reasonApprovedMemberTwoFactor = "the two approve routes present `result[:member], with: Entities::Member` " +
		"(lib/api/access_requests.rb) and pass no current_user, so the ability is asked of no user and refused, and the " +
		"key is never sent. On the project route it would be refused to any caller as well, since no role grants " +
		"read_two_factor_member in a project scope."
)

// The three presenter options behind [categoryOptionNeverPassed] in the member
// and user families, each naming the routes checked against the record, first
// at v19.3.1-ee and again at 19.4.1-ee. only_path is declared by none of the
// 2152 routes in the record at 19.4.1-ee, which is why every type carrying a
// user answers avatar_path this way; the contrast that makes the check worth
// running is render_html, which looks the same in the entity and is a declared
// parameter on three of them.
//
// A presenter option is not a request parameter a caller can smuggle in: Grape
// passes it only where the endpoint declares it, so a route that does not
// declare one can never send the fields it gates. That is what separates these
// from a field gated on the caller's permissions or the member's own state,
// which the same endpoint does send to somebody.
const (
	reasonOnlyPathNeverPassed = "lib/api/entities/user_basic.rb exposes avatar_path only when the presenter is given only_path, which is not a " +
		"request parameter but an option the endpoint has to pass. None of the routes this type serves declares it, so the key has never been " +
		"on one of their responses. Publishing it would advertise a field the endpoint cannot return."
	reasonCustomAttributesNeverPassed = "lib/api/entities/user_basic.rb exposes custom_attributes under the with_custom_attributes option, which " +
		"lib/api/helpers/custom_attributes.rb only supplies on the endpoints that declare it, and there only to a caller who asks and may " +
		"read custom attributes. None of the routes this type serves declares it, so the key has never been on one of their responses."
	reasonShowSeatInfoNeverPassed = "ee/lib/ee/api/entities/member.rb exposes is_using_seat under the show_seat_info option. The group and project " +
		"member lists declare that parameter and the access-request routes do not, so a member can carry the key and an access request cannot. " +
		"The difference is per route set, not per entity: both render through the same Member."
)

// The two entities client-go drags in front of the merge request output type,
// each named by the one service method that puts it there.
//
// Both endpoints exist and both send what the record says; nothing here calls
// either. mrapprovals serves the approval endpoints through GetConfiguration,
// which is the GET, and publishes there the approval state an Enterprise
// instance answers it with, and mrchanges serves the diff through
// ListMergeRequestDiffs rather than the deprecated /changes. So the entity in
// front of this type is one no request for a merge request has ever produced,
// and publishing an approval count or a diff on a merge request list entry
// would invent a key GitLab does not send there.
const (
	reasonApprovalStateSDKRoute = "client-go declares MergeRequestApprovalsService.ChangeApprovalConfiguration as answering with *MergeRequest, and it " +
		"sends POST /projects/:id/merge_requests/:merge_request_iid/approvals, whose desc annotates Entities::ApprovalState. readSDKRoutes therefore " +
		"puts the approval state into the union of the eighteen endpoints it reads for the merge request structs, and the seventeen others answer with " +
		"a merge request that carries none of these keys. No handler in this repository calls that method: the only recorded request to that path is " +
		"the GET, from internal/tools/mrapprovals through GetConfiguration, which a Community Edition instance answers with Entities::MergeRequestApprovals and every Enterprise build, through the present_approval override in ee/lib/ee/api/merge_request_approvals.rb, with Entities::ApprovalState; mrapprovals.ConfigOutput publishes both."
	reasonChangesSDKRoute = "client-go declares MergeRequestsService.GetMergeRequestChanges as answering with *MergeRequest, and it sends " +
		"GET /projects/:id/merge_requests/:merge_request_iid/changes, whose desc annotates Entities::MergeRequestChanges. That entity's changes array " +
		"and overflow flag join the union the same way the approval state does. The method is deprecated in client-go and no handler here calls it: " +
		"internal/tools/mrchanges serves the diff through ListMergeRequestDiffs on /diffs, and the request inventory records no request to /changes at all."
)

// reasonApprovalGroupSDKRoute answers the group keys held against the group
// an approval rule or an Enterprise approval state names.
//
// The type grain judges a one-key object's payload as a response, so once
// approver_groups wrapped mrapprovals.GroupOutput as {group: ...} the type
// came to be judged on its own, through the converter that pairs it with
// gl.Group, against every route client-go answers with that struct.
const reasonApprovalGroupSDKRoute = "mrapprovals.GroupOutput pairs with gl.Group through groupOutput, so readSDKRoutes holds it against the group routes GroupsService answers with that struct (GET /groups, GET /groups/:id, POST /groups and the rest). No handler in internal/tools/mrapprovals calls any of them: the type is filled from the groups nested in an approval rule (ee/lib/api/entities/merge_request_approval_rule.rb, through gl.MergeRequestApprovalRule) and, under group, in the approver_groups of the approval state an Enterprise instance answers the approvals GET with (ee/lib/api/entities/approval_state.rb). It keeps the documented reference subset of those groups, and group.get returns a group whole."

// reasonGroupReleaseWarningsNeverPassed answers the warnings key on the group
// release list.
const reasonGroupReleaseWarningsNeverPassed = "lib/api/entities/release.rb exposes warnings only when the " +
	"presenter is handed a warnings option, which POST /projects/:id/releases alone passes (lib/api/releases.rb, " +
	"behind the release_evidence_size_limit feature flag); GET /groups/:id/releases presents its releases " +
	"without it (lib/api/group_releases.rb), so a group release list never carries the key. releases.Output " +
	"publishes it on the create."

// The entities the create_todo routes, the approve and the creation of a
// vulnerability are read on.
const (
	todoEntity                  = "API::Entities::Todo"
	mergeRequestApprovalsEntity = "API::Entities::MergeRequestApprovals"
	vulnerabilityEntity         = "API::Entities::Vulnerability"
)

// reasonTodoGroupOnProjectRoutes answers the group of the to-do the two
// create_todo routes present.
const reasonTodoGroupOnProjectRoutes = "lib/api/entities/todo.rb exposes group only `if: ->(todo, _) { todo.group_id }`, and " +
	"app/models/todo.rb validates a to-do's project absent whenever it has a group (lines 87 and 88), so a to-do belongs to a " +
	"project or to a group and never both. POST /projects/:id/issues/:issue_iid/todo and POST " +
	"/projects/:id/merge_requests/:merge_request_iid/todo (lib/api/todos.rb) mark a to-do on an issuable of the project the route " +
	"names, and TodoService#mark_todo gives it that project (app/services/todo_service.rb), so no to-do these routes present " +
	"carries the key. A group's to-dos are user.todo_list's."

// reasonEpicTodoProject answers the project of the to-do an epic's
// create_todo answers with.
const reasonEpicTodoProject = "lib/api/entities/todo.rb exposes project only `if: ->(todo, _) { todo.project_id }`, and " +
	"app/models/todo.rb validates a to-do's project absent whenever it has a group (line 102). POST " +
	"/groups/:id/epics/:epic_iid/todo (ee/lib/ee/api/todos.rb) marks a to-do on an epic, which TodoService#mark_todo " +
	"gives the epic's group, so no to-do this route presents carries the key."

// reasonEpicTodoConfirmation answers the target of the to-do an epic's
// create_todo answers with.
const reasonEpicTodoConfirmation = "POST /groups/:id/epics/:epic_iid/todo presents Entities::Todo (ee/lib/ee/api/todos.rb, " +
	"line 36), whose target is the whole epic the caller named in epic_iid, rendered through Entities::Epic. " +
	"group.epic_todo_create answers with the to-do's own keys, its author and the epic's title and URL as target_title " +
	"and target_url; group.epic_get returns the epic."

// reasonVulnerabilityRetiredKeys answers the keys of a vulnerability GitLab
// renders null through a block.
const reasonVulnerabilityRetiredKeys = "ee/lib/api/entities/vulnerability.rb renders last_edited_at, start_date, " +
	"updated_by_id, last_edited_by_id and due_date through blocks that return nil whatever the vulnerability holds " +
	"(lines 34 to 40, deprecated pending their removal), so POST /projects/:id/vulnerabilities and every other route " +
	"presenting the entity answers them null. vulnerability.create_from_finding leaves them out."

// reasonVulnerabilityStartDate answers start_date, which the package-grain
// finding reads on two entities: the package reaches it on the creation's
// vulnerability and on the issues GET /vulnerabilities/:id/issue_links lists,
// and the finding is spelled with the first.
const reasonVulnerabilityStartDate = reasonVulnerabilityRetiredKeys + " The same key reaches the package on the issues " +
	"GET /vulnerabilities/:id/issue_links presents as Entities::VulnerabilityRelatedIssue, where it is the issue's own start " +
	"date: vulnerabilities.RelatedIssueOutput is a compact row that leaves it to issue.get, which returns the whole issue, " +
	"as it leaves the issue's other counts and links (see reasonVulnerabilityRelatedIssueRow)."

// reasonVulnerabilityProjectFlattened answers the project the creation from a
// finding answers with, which the output publishes as two keys of its own.
const reasonVulnerabilityProjectFlattened = "ee/lib/api/entities/vulnerability.rb exposes project through " +
	"Entities::ProjectIdentity. vulnerabilities.CreateFromFindingOutput publishes it flattened, the project's id as " +
	"project_id and its path_with_namespace as project_path, and project.get returns the whole project."

// reasonLicenseActiveUsersOnTheDetailItem answers the active user count held
// against the item the license listing fills.
const reasonLicenseActiveUsersOnTheDetailItem = "ee/lib/api/license.rb presents GET /licenses with " +
	"Entities::GitlabLicense, which carries no active_users; only GET /license, GET /license/:id and POST /license present " +
	"Entities::GitlabLicenseWithActiveUsers. license.ListItem is held against those three as well only because client-go " +
	"answers them with the same License struct the listing decodes; they fill license.Item, which publishes active_users, " +
	"and ListItem leaves it out so the listing never reports a count of 0 GitLab did not send."

// reasonGroupApplicationOptionsNeverPassed answers the granular scopes and
// warnings of a group's OAuth application.
const reasonGroupApplicationOptionsNeverPassed = "lib/api/entities/application.rb exposes granular_scopes only when the " +
	"presenter is handed with_granular_scopes, and warnings only when it is handed warnings, which POST /applications " +
	"(lib/api/applications.rb, lines 64 to 67) and the writes of lib/api/user_applications.rb pass. The four group " +
	"application routes present their applications without either (lib/api/group_applications.rb, lines 64, 88, 112 and " +
	"152), so no answer of theirs carries the keys. applications.ApplicationItem publishes both on the instance creation " +
	"and users.UserApplicationOutput on the writes of the caller's own."

// reasonIssueTodoConfirmation answers the target and project of the to-do an
// issue's create_todo answers with.
const reasonIssueTodoConfirmation = "POST /projects/:id/issues/:issue_iid/todo presents Entities::Todo (lib/api/todos.rb), whose " +
	"target is the whole issue the caller named in issue_iid, rendered through Entities::Issue, and whose project is the project " +
	"the caller named in project_id, rendered through Entities::ProjectIdentity. issue.create_todo answers with the to-do's own " +
	"keys, its author and the issue's title and URL as target_title and target_url; issue.get returns the issue and project.get " +
	"the project."

// reasonMergeRequestTodoConfirmation is the same answer for a merge request.
const reasonMergeRequestTodoConfirmation = "POST /projects/:id/merge_requests/:merge_request_iid/todo presents Entities::Todo " +
	"(lib/api/todos.rb), whose target is the whole merge request the caller named in merge_request_iid, rendered through " +
	"Entities::MergeRequest, and whose project is the project the caller named in project_id, rendered through " +
	"Entities::ProjectIdentity. merge_request.create_todo answers with the to-do's own keys, its author, the merge request's " +
	"title and URL as target_title and target_url and the project's name as project_name; merge_request.get returns the merge " +
	"request and project.get the project."

// reasonRenderHTMLNeverPassed answers the two rendered-markup keys on the types
// whose routes cannot ask for them.
//
// render_html is unlike the presenter options above in one way that does not
// change the answer: it is a real request parameter, so a caller can ask for it
// where an endpoint declares it. Of the 2152 routes in the record at 19.4.1-ee
// exactly three do, and the only merge request one is the single-merge-request
// GET, which is why toolutil.MergeRequestOutput publishes both keys and this
// type does not.
const reasonRenderHTMLNeverPassed = "lib/api/entities/merge_request_basic.rb exposes title_html and description_html only when the presenter is given " +
	"render_html. Neither GET /projects/:id/issues/:issue_iid/related_merge_requests nor GET /projects/:id/issues/:issue_iid/closed_by declares that " +
	"parameter, so Grape passes the option on neither and the keys have never been on either response. The single-merge-request GET does declare it, " +
	"which is where the same two keys are published rather than declared."

// reasonRelatedMROptions answers the three keys of a single merge request that
// the related merge requests of an issue never carry.
const reasonRelatedMROptions = "lib/api/entities/merge_request.rb exposes rebase_in_progress, diverged_commits_count and first_contribution only when " +
	"the presenter is given include_rebase_in_progress, include_diverged_commits_count and include_first_contribution. " +
	"GET /projects/:id/issues/:issue_iid/related_merge_requests passes none of the three (lib/api/issues.rb:653 at v19.7.0-ee) and declares no param for " +
	"one, so the keys have never been on its response. merge_request.get asks for all three and publishes them."

// reasonRelatedMRSubscribed answers the one key the single merge request
// entity defaults to sending that the related merge requests never carry.
const reasonRelatedMRSubscribed = "lib/api/entities/merge_request.rb exposes subscribed unless the presenter is told not to, and " +
	"GET /projects/:id/issues/:issue_iid/related_merge_requests passes include_subscribed: false (lib/api/issues.rb:657 at v19.7.0-ee), so the " +
	"key has never been on its response. merge_request.get publishes it."

// reasonClosingMREntity answers the single merge request entity on the row of
// the merge requests that close an issue, which shares client-go's
// BasicMergeRequest with the related ones.
const reasonClosingMREntity = "GET /projects/:id/issues/:issue_iid/closed_by is the one route that fills RelatedMROutput on its own, and it presents " +
	"MergeRequestBasic (lib/api/issues.rb:679 at v19.7.0-ee). The MergeRequest entity comes from the related merge requests of an issue, which " +
	"fill RelatedMRDetailOutput, and that type publishes what the entity adds."

// issueNoteWithSummaryEntity is the issue note a create answers with from
// GitLab 19.7 on: the Note with a message per quick action it ran.
const issueNoteWithSummaryEntity = "API::Entities::IssueNoteWithCommandSummary"

const reasonIssueNoteSummary = "POST /projects/:id/issues/:issue_iid/notes is the one route that presents IssueNoteWithCommandSummary " +
	"(lib/api/notes.rb:46 and :196 at v19.7.0-ee), and issuenotes.CreateOutput, which issue.note_create answers with, publishes its summary off " +
	"the captured response. Every other note route presents Note, which carries none; they share client-go's Note with it."

// reasonDatadogFilter answers the filter of a chat integration on the Datadog
// item of a group.
const reasonDatadogFilter = "lib/api/entities/integration.rb exposes filter only for an integration that is a " +
	"Integrations::Base::ChatNotification, and Integrations::Datadog is not one, so the two group Datadog " +
	"routes never send it. The integration actions that reach a chat integration publish it."

// reasonIncludeSubscribedTurnedOff answers `subscribed` on the related issue
// the issue links list renders.
//
// It is the one presenter option in this table whose default sends. The three
// above it read `options.fetch(:only_path, false)` and friends, where a route
// that says nothing sends nothing; this one reads
// `options.fetch(:include_subscribed, true)`, where a route that says nothing
// sends the key. Applying the earlier rule here, that no route declares the
// option so it is never sent, would have been right about the routes and
// wrong about the field. The route settles it in the other direction: it does
// name the option, and passes false, with the entity's own comment saying why
// (computing the flag renders Markdown, which cannot be done per row of a
// list).
const reasonIncludeSubscribedTurnedOff = "lib/api/entities/issue.rb exposes subscribed under `options.fetch(:include_subscribed, true)`, which sends the " +
	"key unless the endpoint refuses it. GET /projects/:id/issues/:issue_iid/links is the only route filling this type and its `present` call in " +
	"lib/api/issue_links.rb passes `include_subscribed: false`, so the key has never been on one of its responses. The entity says why above the " +
	"exposure: the value triggers Markdown processing, which GitLab will not do for every row of a list."

// The package items and the entity they are read against, spelled once for the
// declarations below that share them.
const (
	packagesPkg   = toolsDir + "/packages"
	packageEntity = "API::Entities::Package"
)

// reasonPackageGroupOptionNeverPassed answers the owning project held against
// the package items a project's listing and a request for one package fill.
const reasonPackageGroupOptionNeverPassed = "lib/api/entities/package.rb exposes project_id under `opts[:group]` and project_path " +
	"under the same option and the caller's read access. lib/api/project_packages.rb presents both GET /projects/:id/packages " +
	"and GET /projects/:id/packages/:package_id with `namespace:` and no `group:`, so neither route has ever sent either key; " +
	"lib/api/group_packages.rb passes `group: true`, and packages.GroupListItem, which that route fills, publishes both."

// reasonPackagePipelinesConstantEmpty answers the pipelines key held against
// every package item and the package grain alike.
const reasonPackagePipelinesConstantEmpty = "lib/api/entities/package.rb exposes pipelines with a block returning EMPTY_PIPELINES, " +
	"a frozen empty array, whatever the package, so when its condition holds the key arrives as [] and otherwise not at all. " +
	"doc/api/packages.md records it as deprecated in GitLab 16.1 on both the listings and the read of one package. The " +
	"pipeline that last built the package is sent under pipeline, which every package item publishes."

// reasonPackageVersionsOnTheDetailItem answers the other versions held against
// the item the project's listing fills.
const reasonPackageVersionsOnTheDetailItem = "lib/api/entities/package.rb exposes versions `unless: ->(_, opts) { opts[:collection] }`, " +
	"and grape-entity's represent sets collection on every object of an array it presents, so GET /projects/:id/packages " +
	"(lib/api/project_packages.rb:67, `present paginate(packages)`) never sends them. packages.ListItem is held against GET " +
	"/projects/:id/packages/:package_id as well only because client-go's GetProjectPackage answers with the same Package " +
	"struct; that route presents one package (line 89) and fills packages.DetailItem, which publishes the versions."

// reasonGroupPackageVersionsOnACollection answers the other versions held
// against the item the group listing fills.
const reasonGroupPackageVersionsOnACollection = "lib/api/entities/package.rb exposes versions " +
	"`unless: ->(_, opts) { opts[:collection] }`, and grape-entity's represent sets collection on every object of an array " +
	"it presents, so GET /groups/:id/packages (lib/api/group_packages.rb, `present paginate(packages)`) turns the key off on " +
	"every package it lists. packages.GroupListItem is filled from that route alone; package.get answers with a package's " +
	"other versions."

// ciVariableEntity is the variable entity the pipeline and schedule variable
// routes present, and the two packages that publish those variables, spelled
// once because each is named on every row below.
const (
	ciVariableEntity     = "API::Entities::Ci::Variable"
	pipelinesPkg         = toolsDir + "/pipelines"
	pipelineSchedulesPkg = toolsDir + "/pipelineschedules"
)

// The two variable models' answers: each key of lib/api/entities/ci/variable.rb
// that waits on respond_to?, which neither model does.
const (
	reasonPipelineVariableColumns = "lib/api/entities/ci/variable.rb exposes hidden, protected, masked, raw, " +
		"environment_scope and description each `if: ->(entity, _) { entity.respond_to?(...) }`, and " +
		"GET /projects/:id/pipelines/:pipeline_id/variables presents Ci::PipelineVariable (lib/api/ci/pipelines.rb), whose " +
		"table p_ci_pipeline_variables has key, the encrypted value, variable_type, raw, partition_id, pipeline_id and " +
		"project_id (db/structure.sql), and whose concerns (Ci::HasVariable, Ci::RawVariable) define none of the others. " +
		"It answers raw, which pipelines.VariableOutput publishes, and no request can make it answer the rest."
	reasonScheduleVariableColumns = "lib/api/entities/ci/variable.rb exposes hidden, protected, masked, raw, " +
		"environment_scope and description each `if: ->(entity, _) { entity.respond_to?(...) }`, and the three schedule " +
		"variable routes (lib/api/ci/pipeline_schedules.rb) present Ci::PipelineScheduleVariable, whose table " +
		"ci_pipeline_schedule_variables has key, the encrypted value, variable_type, raw, the schedule, the project and the " +
		"two timestamps (db/structure.sql), and whose concerns (Ci::HasVariable, Ci::RawVariable) define none of the others. " +
		"It answers raw, which pipelineschedules.VariableOutput publishes, and no request can make it answer the rest; the " +
		"description the package publishes is the schedule's own."
)

// The entities the fields below were read on that no constant above names, and
// the LDAP package, which three rows hold against the group detail entity.
const (
	projectWithAccessEntity = "API::Entities::Projects::WithAccessAndCatalogSetting"
	groupEntity             = "API::Entities::Group"
	groupDetailEntity       = "API::Entities::GroupDetail"
	projectEntity           = "API::Entities::Project"
	groupLDAPPkg            = toolsDir + "/groupldap"
)

// The packages whose project presenter-option rows below answer the same
// three keys each, spelled once because each is named on every one of them.
const (
	attestationsPkg     = toolsDir + "/attestations"
	eventsPkg           = toolsDir + "/events"
	projectDiscoveryPkg = toolsDir + "/projectdiscovery"
	securityFindingsPkg = toolsDir + "/securityfindings"
	vulnerabilitiesPkg  = toolsDir + "/vulnerabilities"
)

// epicsPkg is the package the epic rows below are filed under.
const epicsPkg = toolsDir + "/epics"

// The presenter options behind the 31 package-grain findings the live record
// used to report as sent on every response, because version 2 of it recorded
// every hash and symbol condition as its kind alone (issue 973). Each was read
// against GitLab's source at v19.3.1-ee, the version the record pinned then,
// every line they cite reads the same at 19.4.1-ee, which it pins now, and each
// holds on none of the requests the package makes: either the route presents
// the entity without the option, or it declares the option as a parameter the
// package never sends.
//
// The license pair and custom_attributes on a project answer six packages at
// once and are one reason, because it is one fact about one route and the
// request inventory's rows for it: each of those packages reads a project to
// probe that it exists or to resolve its web URL, and none reads it to present
// it.
const (
	reasonProjectOptionsNeverRequested = "lib/api/entities/basic_project_details.rb exposes license and license_url under the license " +
		"option (lines 23 and 31) and custom_attributes under with_custom_attributes (line 43). GET /projects/:id (lib/api/projects.rb) " +
		"declares both as parameters defaulting to false and passes them to the presenter, and this package calls it with no query at all, " +
		"which is what the request inventory's row for it records: it reads the project to probe that it exists or to resolve its web URL or its default branch, " +
		"never to present it. Neither option is ever set, so the keys have never been on a response this package reads. " +
		"internal/tools/projects sends license and with_custom_attributes on the same route and publishes all three keys."
	reasonGroupProjectsLicenseNeverPassed = "lib/api/entities/basic_project_details.rb exposes license and license_url under the license " +
		"option. GET /groups/:id/projects and GET /groups/:id/projects/shared both present through present_projects in " +
		"lib/api/groups.rb, which passes the entity, the current user and whatever with_custom_attributes adds, and never license, which " +
		"neither route declares. The keys have never been on either response; GET /projects/:id is the one route that sends them."
	reasonGroupStatisticsNeverPassed = "lib/api/entities/group.rb:42 exposes statistics under the statistics option, which only the group " +
		"list's present_groups in lib/api/groups.rb sets, and only for a caller who can read all resources. GET /groups/:id presents through " +
		"present_group_details and POST /groups/:id/share presents the group with the current user alone; neither passes the option and " +
		"neither declares the parameter, so the key has never been on either response."
	reasonGroupCustomAttributesNeverRequested = "lib/api/entities/group.rb:40 exposes custom_attributes under with_custom_attributes. " +
		"GET /groups/:id declares that parameter and present_group_details in lib/api/groups.rb passes it only when the caller sends it, " +
		"and this package calls the route with no query at all, as the probe that tells a group with no LDAP links from a group that is " +
		"not there. The key has never been on a response it reads; internal/tools/groups sends the parameter and publishes the key."
	reasonSubmoduleCommitStatsNeverPassed = "lib/api/entities/commit_detail.rb:8 exposes stats under the include_stats option, which " +
		"lib/api/commits.rb passes from its stats parameter on the two commit routes that declare it. PUT " +
		"/projects/:id/repository/submodules/:submodule (lib/api/submodules.rb:64) presents the commit with the current user alone and " +
		"declares no such parameter, so the key has never been on its response."
	reasonEpicReferenceNeverPassed = "ee/lib/api/entities/epic.rb:129 exposes reference `if: { with_reference: true }`, and no epic " +
		"route passes with_reference: the routes in ee/lib/api/epics.rb present through epic_options (ee/lib/api/helpers/epics_helpers.rb), " +
		"which never sets it, and neither do the options the list merges into it; the child-epic routes in ee/lib/api/epic_links.rb " +
		"present the entity with no options at all. The only caller that sets it is ee/lib/api/entities/epic_issue_link.rb, for the " +
		"epic nested in an epic-issue link. GET /groups/:id/epics has never sent the key, and GitLab deprecated it in favor of " +
		"references, which this package publishes."
)

// declaredUnsurfaced holds every field GitLab's document lists that the
// endpoint does not send, each with the source that says so.
//
// A variable rather than a constant table so the type-grain stub can empty
// it: the entries are about the real tree, and against a synthetic one every
// last one of them is unused.
var declaredUnsurfaced = slices.Concat([]sentDeclaration{ //nolint:gochecknoglobals // the adjudication table, emptied by the test stub
	{
		Package:  toolsDir + "/invites",
		Entity:   "API::Entities::Invitation",
		Field:    declaredSegment,
		Category: categoryDocumentedNotSent,
		Reason: "lib/api/invitations.rb describes the add-a-member POST as answering with Entities::Invitation and " +
			"returns what Members::InviteService answers, the `status` and `message` pair invitations.md prints; the " +
			"pending-invitation object is what the GET at the same path lists. The shape declaration for the other " +
			"direction of this join records the same thing.",
	},
	// The two user keys UserBasic gates behind a presenter option, across the
	// three member-family packages whose routes never pass one. Each entry is
	// keyed by the entity the finding was read on, so groupmembers has one pair
	// for its member output and one for its billable member output: neither
	// route set declares either option.
	// The release warnings only POST /projects/:id/releases passes
	// (lib/api/releases.rb), which the group release list never sends.
	{Package: toolsDir + "/groupreleases", Entity: "API::Entities::Release", Field: "warnings", Category: categoryOptionNeverPassed, Reason: reasonGroupReleaseWarningsNeverPassed},

	{Package: toolsDir + "/integrations", Type: "GroupDatadogItem", Entity: "API::Entities::Integration", Field: "filter", Category: categorySubclassCannotSatisfy, Reason: reasonDatadogFilter},

	{Package: accessRequestsPkg, Entity: accessRequesterEntity, Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},
	{Package: accessRequestsPkg, Entity: accessRequesterEntity, Field: "custom_attributes", Category: categoryOptionNeverPassed, Reason: reasonCustomAttributesNeverPassed},
	{Package: groupMembersPkg, Entity: memberEntity, Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},
	{Package: groupMembersPkg, Entity: memberEntity, Field: "custom_attributes", Category: categoryOptionNeverPassed, Reason: reasonCustomAttributesNeverPassed},
	{Package: groupMembersPkg, Entity: billableMemberEntity, Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},
	{Package: groupMembersPkg, Entity: billableMemberEntity, Field: "custom_attributes", Category: categoryOptionNeverPassed, Reason: reasonCustomAttributesNeverPassed},
	{Package: groupsPkg, Entity: memberEntity, Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},
	{Package: groupsPkg, Entity: memberEntity, Field: "custom_attributes", Category: categoryOptionNeverPassed, Reason: reasonCustomAttributesNeverPassed},

	// is_using_seat is declared for the access requests alone. The group and
	// project member lists do declare show_seat_info, so the same key on those
	// types is published from the SDK rather than answered here.
	{Package: accessRequestsPkg, Entity: memberEntity, Field: "is_using_seat", Category: categoryOptionNeverPassed, Reason: reasonShowSeatInfoNeverPassed},

	// The group the approval rules and the Enterprise approval state carry,
	// which the type grain holds against the group routes since
	// approver_groups wraps it in a one-key object. Answered with a splat per
	// entity because every key of both is there for the one reason.
	{Package: mrApprovalsPkg, Type: "GroupOutput", Entity: groupEntity, Field: declaredSegment, Category: categorySDKRouteNeverCalled, Reason: reasonApprovalGroupSDKRoute},
	{Package: mrApprovalsPkg, Type: "GroupOutput", Entity: groupDetailEntity, Field: declaredSegment, Category: categorySDKRouteNeverCalled, Reason: reasonApprovalGroupSDKRoute},

	// The Enterprise approval state the approve answers with, which
	// mergerequests.ApproveOutput publishes through the embed of
	// mrapprovals.EnterpriseApprovalState, another package's type the type
	// grain does not flatten. Named key by key, the twenty the embed carries,
	// so a key 19.7 adds to the state reads as left out rather than answered
	// by a splat, and the keys ApproveOutput declares itself are compared as
	// always.
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "id", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "iid", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "project_id", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "title", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "description", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "state", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "created_at", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "updated_at", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "merge_status", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "approvals_required", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "approvals_left", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "require_password_to_approve", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "suggested_approvers", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "approvers", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "approver_groups", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "approval_rules_left", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "has_approval_rules", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "merge_request_approvers_available", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "multiple_approval_rules_available", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},
	{Package: mergeRequestsPkg, Type: "ApproveOutput", Entity: mergeRequestApprovalsEntity, Field: "invalid_approvers_rules", Category: categoryEntityPublishedElsewhere, Reason: reasonApprovalStateEmbedded},

	// The two entities client-go's own return types put in front of the merge
	// request output, answered with a splat because every key the entity has is
	// there for the same reason and neither entity is one these two packages
	// ever receive. internal/tools/mrapprovals publishes the approval state it
	// really does serve, under a package this pair of declarations cannot
	// reach.
	{Package: mergeRequestsPkg, Entity: "API::Entities::ApprovalState", Field: declaredSegment, Category: categorySDKRouteNeverCalled, Reason: reasonApprovalStateSDKRoute},
	{Package: mergeRequestsPkg, Entity: "API::Entities::MergeRequestChanges", Field: declaredSegment, Category: categorySDKRouteNeverCalled, Reason: reasonChangesSDKRoute},
	{Package: deploymentMergeRequestsPkg, Entity: "API::Entities::ApprovalState", Field: declaredSegment, Category: categorySDKRouteNeverCalled, Reason: reasonApprovalStateSDKRoute},
	{Package: deploymentMergeRequestsPkg, Entity: "API::Entities::MergeRequestChanges", Field: declaredSegment, Category: categorySDKRouteNeverCalled, Reason: reasonChangesSDKRoute},

	// The two rendered-markup keys on the issue package's merge request row,
	// named one by one rather than with a splat: every other key of the same
	// entity on that type is published, and a splat would swallow the next one
	// GitLab adds.
	{Package: issuesPkg, Entity: mrBasicEntity, Field: "title_html", Category: categoryOptionNeverPassed, Reason: reasonRenderHTMLNeverPassed},
	{Package: issuesPkg, Entity: mrBasicEntity, Field: "description_html", Category: categoryOptionNeverPassed, Reason: reasonRenderHTMLNeverPassed},

	// The related merge requests of an issue are rendered with the entity of a
	// single merge request, whose three keys below each wait on an option that
	// route passes to no presenter.
	{Package: issuesPkg, Entity: mrEntity, Field: "diverged_commits_count", Category: categoryOptionNeverPassed, Reason: reasonRelatedMROptions},
	{Package: issuesPkg, Entity: mrEntity, Field: "first_contribution", Category: categoryOptionNeverPassed, Reason: reasonRelatedMROptions},
	{Package: issuesPkg, Entity: mrEntity, Field: "rebase_in_progress", Category: categoryOptionNeverPassed, Reason: reasonRelatedMROptions},
	{Package: issuesPkg, Type: "RelatedMRDetailOutput", Entity: mrEntity, Field: "subscribed", Category: categoryOptionTurnedOff, Reason: reasonRelatedMRSubscribed},
	{Package: issuesPkg, Type: "RelatedMROutput", Entity: mrEntity, Field: declaredSegment, Category: categorySDKRouteFillsAnotherType, Reason: reasonClosingMREntity},

	// summary on the notes. GitLab 19.7 presents the issue note a caller
	// creates with an entity of its own, which client-go decodes into the Note
	// every note and discussion type here is filled from.
	{Package: toolsDir + "/issuenotes", Entity: issueNoteWithSummaryEntity, Field: "summary", Category: categoryEntityPublishedElsewhere, Reason: reasonIssueNoteSummary},
	{Package: toolsDir + "/commitdiscussions", Entity: issueNoteWithSummaryEntity, Field: "summary", Category: categorySDKRouteFillsAnotherType, Reason: reasonIssueNoteSummary},
	{Package: toolsDir + "/groupwikis", Entity: issueNoteWithSummaryEntity, Field: "summary", Category: categorySDKRouteFillsAnotherType, Reason: reasonIssueNoteSummary},
	{Package: toolsDir + "/issuediscussions", Entity: issueNoteWithSummaryEntity, Field: "summary", Category: categorySDKRouteFillsAnotherType, Reason: reasonIssueNoteSummary},
	{Package: toolsDir + "/mrdiscussions", Entity: issueNoteWithSummaryEntity, Field: "summary", Category: categorySDKRouteFillsAnotherType, Reason: reasonIssueNoteSummary},
	{Package: toolsDir + "/mrnotes", Entity: issueNoteWithSummaryEntity, Field: "summary", Category: categorySDKRouteFillsAnotherType, Reason: reasonIssueNoteSummary},
	{Package: toolsDir + "/snippetdiscussions", Entity: issueNoteWithSummaryEntity, Field: "summary", Category: categorySDKRouteFillsAnotherType, Reason: reasonIssueNoteSummary},
	{Package: toolsDir + "/snippetnotes", Entity: issueNoteWithSummaryEntity, Field: "summary", Category: categorySDKRouteFillsAnotherType, Reason: reasonIssueNoteSummary},
	{Package: toolsDir + "/wikis", Entity: issueNoteWithSummaryEntity, Field: "summary", Category: categorySDKRouteFillsAnotherType, Reason: reasonIssueNoteSummary},

	// avatar_path on the four types that publish a user. The user entities
	// inherit it from UserBasic, so it is the same option and the same answer
	// as in the member family: no route declares only_path, so no response of
	// theirs has ever carried the key.
	{Package: usersPkg, Entity: userPublicEntity, Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},
	{Package: enterpriseUsersPkg, Entity: userPublicEntity, Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},
	{Package: groupsPkg, Entity: userPublicEntity, Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},
	{Package: groupSAMLPkg, Entity: userPublicEntity, Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},

	// The same two options on the user a job, a bridge or a key embeds: no
	// job, bridge or key route declares only_path or with_custom_attributes.
	{Package: jobsPkg, Entity: userEntity, Under: embeddedUserAt, Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},
	{Package: jobsPkg, Entity: userEntity, Under: embeddedUserAt, Field: "custom_attributes", Category: categoryOptionNeverPassed, Reason: reasonCustomAttributesNeverPassed},
	{Package: keysPkg, Entity: userPublicEntity, Under: embeddedUserAt, Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},
	{Package: keysPkg, Entity: userPublicEntity, Under: embeddedUserAt, Field: "custom_attributes", Category: categoryOptionNeverPassed, Reason: reasonCustomAttributesNeverPassed},

	// The six keys the three group-scoped user types are held to and only an
	// instance-wide route can send. Named one by one rather than with a splat
	// over each entity: every other key of UserPublic on these types is
	// published, and UserProfile and UserWithAdmin both inherit the whole of
	// it, so a splat would swallow the next key GitLab adds there.
	{Package: enterpriseUsersPkg, Entity: userProfileEntity, Field: "bio_html", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: enterpriseUsersPkg, Entity: userWithAdminEntity, Field: "enterprise_group_id", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: enterpriseUsersPkg, Entity: userWithAdminEntity, Field: "enterprise_group_associated_at", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: enterpriseUsersPkg, Entity: userWithAdminEntity, Field: "provisioned_by_group_id", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: enterpriseUsersPkg, Entity: serviceAccountEntity, Field: "unconfirmed_email", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: groupsPkg, Entity: userProfileEntity, Field: "bio_html", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: groupsPkg, Entity: userWithAdminEntity, Field: "enterprise_group_id", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: groupsPkg, Entity: userWithAdminEntity, Field: "enterprise_group_associated_at", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: groupsPkg, Entity: userWithAdminEntity, Field: "provisioned_by_group_id", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: groupsPkg, Entity: serviceAccountEntity, Field: "unconfirmed_email", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: groupSAMLPkg, Entity: userProfileEntity, Field: "bio_html", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: groupSAMLPkg, Entity: userWithAdminEntity, Field: "enterprise_group_id", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: groupSAMLPkg, Entity: userWithAdminEntity, Field: "enterprise_group_associated_at", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: groupSAMLPkg, Entity: userWithAdminEntity, Field: "provisioned_by_group_id", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: groupSAMLPkg, Entity: serviceAccountEntity, Field: "unconfirmed_email", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: enterpriseUsersPkg, Entity: userWithAdminEntity, Field: "provisioned_by_project_id", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: groupsPkg, Entity: userWithAdminEntity, Field: "provisioned_by_project_id", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},
	{Package: groupSAMLPkg, Entity: userWithAdminEntity, Field: "provisioned_by_project_id", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserRoutes},

	// The six keys UserDetailsWithAdmin adds, which the second entity of
	// GET /users/:id brings in front of the same three types.
	{Package: enterpriseUsersPkg, Entity: userDetailsWithAdminEntity, Field: "current_sign_in_ip", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: enterpriseUsersPkg, Entity: userDetailsWithAdminEntity, Field: "highest_role", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: enterpriseUsersPkg, Entity: userDetailsWithAdminEntity, Field: "last_sign_in_ip", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: enterpriseUsersPkg, Entity: userDetailsWithAdminEntity, Field: "plan", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: enterpriseUsersPkg, Entity: userDetailsWithAdminEntity, Field: "sign_in_count", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: enterpriseUsersPkg, Entity: userDetailsWithAdminEntity, Field: "trial", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: groupsPkg, Entity: userDetailsWithAdminEntity, Field: "current_sign_in_ip", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: groupsPkg, Entity: userDetailsWithAdminEntity, Field: "highest_role", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: groupsPkg, Entity: userDetailsWithAdminEntity, Field: "last_sign_in_ip", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: groupsPkg, Entity: userDetailsWithAdminEntity, Field: "plan", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: groupsPkg, Entity: userDetailsWithAdminEntity, Field: "sign_in_count", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: groupsPkg, Entity: userDetailsWithAdminEntity, Field: "trial", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: groupSAMLPkg, Entity: userDetailsWithAdminEntity, Field: "current_sign_in_ip", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: groupSAMLPkg, Entity: userDetailsWithAdminEntity, Field: "highest_role", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: groupSAMLPkg, Entity: userDetailsWithAdminEntity, Field: "last_sign_in_ip", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: groupSAMLPkg, Entity: userDetailsWithAdminEntity, Field: "plan", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: groupSAMLPkg, Entity: userDetailsWithAdminEntity, Field: "sign_in_count", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},
	{Package: groupSAMLPkg, Entity: userDetailsWithAdminEntity, Field: "trial", Category: categorySDKRouteFillsAnotherType, Reason: reasonGroupScopedUserDetails},

	// The same two user keys on the project's user list. GET /projects/:id/users
	// declares search, skip_users and pagination and neither option, so it is
	// the member family's answer for the same entity.
	{Package: projectsPkg, Entity: userBasicEntity, Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},
	{Package: projectsPkg, Entity: userBasicEntity, Field: "custom_attributes", Category: categoryOptionNeverPassed, Reason: reasonCustomAttributesNeverPassed},

	// The two packages that publish one output type per GitLab entity, each
	// answered on the narrower type alone. Both pair with one client-go struct,
	// so readSDKRoutes unions every endpoint that struct's methods reach in
	// front of both types, and the wider entity's keys are then held against
	// the narrower type as well. Named with the type set, so the type that
	// really does model the wider entity keeps being judged against it.
	{
		Package: projectsPkg, Type: "BasicOutput", Entity: projectEntity, Field: declaredSegment,
		Category: categoryEntityPublishedElsewhere,
		Reason: "projects.BasicOutput models API::Entities::BasicProjectDetails, which is what the project search scope " +
			"(lib/api/search.rb SCOPE_ENTITY) and the job token allowlist answer with, and what any route narrows to under " +
			"simple=true. projects.Output embeds it and publishes the whole of API::Entities::Project. Both pair with " +
			"client-go's Project, so every endpoint that struct reaches is unioned in front of both.",
	},
	{
		Package: groupsPkg, Type: "Output", Entity: groupDetailEntity, Field: declaredSegment,
		Category: categoryEntityPublishedElsewhere,
		Reason: "groups.Output models API::Entities::Group, which is what every route answering with a page of groups " +
			"renders. groups.DetailOutput embeds it and publishes what GroupDetail adds, on the seven routes that answer " +
			"with one group. Both pair with client-go's Group, so every endpoint that struct reaches is unioned in front " +
			"of both.",
	},

	{
		Package: projectsPkg, Type: "BasicOutput", Entity: projectWithAccessEntity, Field: declaredSegment,
		Category: categoryEntityPublishedElsewhere,
		Reason: "GET /projects/:id answers with Project plus permissions and cicd_catalog_enabled, and projects.Output " +
			"publishes both. BasicProjectDetails carries neither, which is what BasicOutput models.",
	},
	{
		Package: projectsPkg, Type: "BasicOutput", Entity: "API::Entities::ProjectWithAccess", Field: declaredSegment,
		Category: categoryEntityPublishedElsewhere,
		Reason: "From 19.6 the record reads API::Entities::ProjectWithAccess, the Project plus the caller's permissions " +
			"that Projects::WithAccessAndCatalogSetting extends, on the routes client-go's Project reaches, so its " +
			"permissions key is held against BasicOutput as well. projects.Output publishes it; BasicProjectDetails, " +
			"which is what BasicOutput models, carries no permissions.",
	},

	// EpicIssue on the issue types. The union carries it because client-go's
	// Issue methods reach the epic's issue list, which is a route of another
	// package.
	{
		Package: issuesPkg, Entity: "API::Entities::EpicIssue", Field: declaredSegment,
		Category: categorySDKRouteFillsAnotherType,
		Reason: "GET /groups/:id/epics/:epic_iid/issues is what renders EpicIssue, and internal/tools/epicissues is the " +
			"package that calls it and publishes it. None of the fifteen issue routes sends the epic-link keys.",
	},

	// lock_version on the issue rows. 19.7 renders it on the issue a caller
	// creates, reads or updates, through an entity of its own, and on no list.
	{
		Package: issuesPkg, Type: "BasicOutput", Entity: "API::Entities::IssueDetails", Field: "lock_version",
		Category: categoryEntityPublishedElsewhere,
		Reason: "From 19.7 the create, the read and the update of an issue present IssueDetails, the Issue plus the " +
			"lock_version an update is checked against, and issues.Output publishes it. BasicOutput models IssueBasic, " +
			"which carries none.",
	},

	// avatar_path on the participants of an issue and of a merge request, the
	// member family's answer for the same entity: neither route passes
	// only_path (lib/api/issues.rb presents them with current_user and project,
	// lib/api/merge_requests.rb with nothing).
	{Package: issuesPkg, Entity: userBasicEntity, Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},
	{Package: mergeRequestsPkg, Entity: userBasicEntity, Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},

	// The to-do an issue or a merge request answers a create_todo with. Its
	// group is never sent on these routes, and its target and project are the
	// objects the caller named.
	{Package: issuesPkg, Entity: todoEntity, Field: "group", Category: categoryAssociationNullOnScope, Reason: reasonTodoGroupOnProjectRoutes},
	{Package: mergeRequestsPkg, Entity: todoEntity, Field: "group", Category: categoryAssociationNullOnScope, Reason: reasonTodoGroupOnProjectRoutes},
	{Package: issuesPkg, Entity: todoEntity, Field: "target", Category: categoryConfirmationOnly, Reason: reasonIssueTodoConfirmation},
	{Package: issuesPkg, Entity: todoEntity, Field: "project", Category: categoryConfirmationOnly, Reason: reasonIssueTodoConfirmation},
	{Package: mergeRequestsPkg, Entity: todoEntity, Field: "target", Category: categoryConfirmationOnly, Reason: reasonMergeRequestTodoConfirmation},
	{Package: mergeRequestsPkg, Entity: todoEntity, Field: "project", Category: categoryConfirmationOnly, Reason: reasonMergeRequestTodoConfirmation},

	// The to-do an epic answers a create_todo with: a group's, so its project
	// is never sent, and its target is the epic the caller named.
	{Package: epicsPkg, Entity: todoEntity, Field: "project", Category: categoryAssociationNullOnScope, Reason: reasonEpicTodoProject},
	{Package: epicsPkg, Entity: todoEntity, Field: "target", Category: categoryConfirmationOnly, Reason: reasonEpicTodoConfirmation},

	// The keys of a vulnerability GitLab retired and renders null on every
	// one, which the creation from a finding answers with.
	{Package: vulnerabilitiesPkg, Entity: vulnerabilityEntity, Field: "last_edited_at", Category: categoryConstantEmpty, Reason: reasonVulnerabilityRetiredKeys},
	{Package: vulnerabilitiesPkg, Entity: vulnerabilityEntity, Field: "last_edited_by_id", Category: categoryConstantEmpty, Reason: reasonVulnerabilityRetiredKeys},
	{Package: vulnerabilitiesPkg, Entity: vulnerabilityEntity, Field: "start_date", Category: categoryConstantEmpty, Reason: reasonVulnerabilityStartDate},
	{Package: vulnerabilitiesPkg, Entity: vulnerabilityEntity, Field: "updated_by_id", Category: categoryConstantEmpty, Reason: reasonVulnerabilityRetiredKeys},
	{Package: vulnerabilitiesPkg, Entity: vulnerabilityEntity, Field: "due_date", Category: categoryConstantEmpty, Reason: reasonVulnerabilityRetiredKeys},
	// The project the same creation answers with, published flattened.
	{
		Package: vulnerabilitiesPkg, Type: "CreateFromFindingOutput", Entity: vulnerabilityEntity, Field: "project",
		Category: categoryEntityPublishedElsewhere, Reason: reasonVulnerabilityProjectFlattened,
	},

	// The two keys of a group's OAuth application that only the instance
	// route's presenter is handed the options for.
	{Package: toolsDir + "/groupapplications", Entity: "API::Entities::Application", Field: "granular_scopes", Category: categoryOptionNeverPassed, Reason: reasonGroupApplicationOptionsNeverPassed},
	{Package: toolsDir + "/groupapplications", Entity: "API::Entities::Application", Field: "warnings", Category: categoryOptionNeverPassed, Reason: reasonGroupApplicationOptionsNeverPassed},

	// A merge request's reviewer, whose user this server publishes one level
	// up beside the review.
	{
		Package: mergeRequestsPkg, Type: "ReviewerOutput", Entity: "API::Entities::MergeRequestReviewer", Field: "user",
		Category: categoryEntityPublishedElsewhere,
		Reason: "lib/api/entities/merge_request_reviewer.rb exposes the reviewer as user, a UserBasic, beside the review's state and " +
			"created_at. mergerequests.ReviewerOutput publishes every key of that user GitLab sends on the route one level up (id, " +
			"username, name, state, locked, public_email, avatar_url and web_url; avatar_path and custom_attributes are gated by " +
			"options GET /projects/:id/merge_requests/:merge_request_iid/reviewers never passes), and the review's state as " +
			"review_state, since the user's state takes the key.",
	},

	// organization_id on the two hook types, which is the one condition here
	// that no response can ever satisfy.
	{Package: projectsPkg, Entity: "API::Entities::ProjectHook", Field: "organization_id", Category: categorySubclassCannotSatisfy, Reason: reasonSystemHookSibling},
	{Package: groupsPkg, Entity: "API::Entities::GroupHook", Field: "organization_id", Category: categorySubclassCannotSatisfy, Reason: reasonSystemHookSibling},

	// The owning project on the package items the two project-scoped routes
	// fill, the listing's and the read of one package's. Named with the type,
	// since the group listing's item publishes both keys and is judged on its
	// own.
	{Package: packagesPkg, Type: "ListItem", Entity: packageEntity, Field: "project_id", Category: categoryOptionNeverPassed, Reason: reasonPackageGroupOptionNeverPassed},
	{Package: packagesPkg, Type: "ListItem", Entity: packageEntity, Field: "project_path", Category: categoryOptionNeverPassed, Reason: reasonPackageGroupOptionNeverPassed},
	{Package: packagesPkg, Type: "DetailItem", Entity: packageEntity, Field: "project_id", Category: categoryOptionNeverPassed, Reason: reasonPackageGroupOptionNeverPassed},
	{Package: packagesPkg, Type: "DetailItem", Entity: packageEntity, Field: "project_path", Category: categoryOptionNeverPassed, Reason: reasonPackageGroupOptionNeverPassed},

	// The package's other versions, on the item only the listing fills, and on
	// the group listing's item, which no request for one package fills.
	{Package: packagesPkg, Type: "ListItem", Entity: packageEntity, Field: "versions", Category: categorySDKRouteFillsAnotherType, Reason: reasonPackageVersionsOnTheDetailItem},
	{Package: packagesPkg, Type: "GroupListItem", Entity: packageEntity, Field: "versions", Category: categoryOptionTurnedOff, Reason: reasonGroupPackageVersionsOnACollection},

	// The active user count on the item only the license listing fills.
	{
		Package: toolsDir + "/license", Type: "ListItem", Entity: "API::Entities::GitlabLicenseWithActiveUsers", Field: "active_users",
		Category: categorySDKRouteFillsAnotherType, Reason: reasonLicenseActiveUsersOnTheDetailItem,
	},

	// The variable keys a pipeline variable and a schedule variable cannot
	// answer to.
	{Package: pipelinesPkg, Entity: ciVariableEntity, Field: "hidden", Category: categorySubclassCannotSatisfy, Reason: reasonPipelineVariableColumns},
	{Package: pipelinesPkg, Entity: ciVariableEntity, Field: "protected", Category: categorySubclassCannotSatisfy, Reason: reasonPipelineVariableColumns},
	{Package: pipelinesPkg, Entity: ciVariableEntity, Field: "masked", Category: categorySubclassCannotSatisfy, Reason: reasonPipelineVariableColumns},
	{Package: pipelinesPkg, Entity: ciVariableEntity, Field: "environment_scope", Category: categorySubclassCannotSatisfy, Reason: reasonPipelineVariableColumns},
	{Package: pipelinesPkg, Entity: ciVariableEntity, Field: "description", Category: categorySubclassCannotSatisfy, Reason: reasonPipelineVariableColumns},
	{Package: pipelineSchedulesPkg, Entity: ciVariableEntity, Field: "hidden", Category: categorySubclassCannotSatisfy, Reason: reasonScheduleVariableColumns},
	{Package: pipelineSchedulesPkg, Entity: ciVariableEntity, Field: "protected", Category: categorySubclassCannotSatisfy, Reason: reasonScheduleVariableColumns},
	{Package: pipelineSchedulesPkg, Entity: ciVariableEntity, Field: "masked", Category: categorySubclassCannotSatisfy, Reason: reasonScheduleVariableColumns},
	{Package: pipelineSchedulesPkg, Entity: ciVariableEntity, Field: "environment_scope", Category: categorySubclassCannotSatisfy, Reason: reasonScheduleVariableColumns},
	{Package: pipelineSchedulesPkg, Type: "VariableOutput", Entity: ciVariableEntity, Field: "description", Category: categorySubclassCannotSatisfy, Reason: reasonScheduleVariableColumns},

	// pipelines, on every package item and at the package grain alike, since
	// no route renders it with anything in it.
	{Package: packagesPkg, Entity: packageEntity, Field: "pipelines", Category: categoryConstantEmpty, Reason: reasonPackagePipelinesConstantEmpty},

	// subscribed on the related issue, named alone rather than with a splat:
	// every other key of that entity is published on the same type, and a
	// splat would swallow the next one GitLab adds.
	{
		Package:  toolsDir + "/issuelinks",
		Entity:   "API::Entities::RelatedIssue",
		Field:    "subscribed",
		Category: categoryOptionTurnedOff,
		Reason:   reasonIncludeSubscribedTurnedOff,
	},

	// The 31 package-grain findings issue 973 moved from sent-always to
	// sent-when, answered under the conditions the record now carries. Each
	// is named field by field: every other key of these entities is either
	// published or a finding of its own, and a splat would swallow the next
	// key GitLab adds.
	//
	// custom_attributes on a user, from routes that declare no option: the
	// current user's own GET /user, and the participants of an issue and of a
	// merge request.
	{Package: toolsDir + "/awardemoji", Entity: userPublicEntity, Field: "custom_attributes", Category: categoryOptionNeverPassed, Reason: reasonCustomAttributesNeverPassed},
	{Package: healthPkg, Entity: userPublicEntity, Field: "custom_attributes", Category: categoryOptionNeverPassed, Reason: reasonCustomAttributesNeverPassed},
	{Package: issuesPkg, Entity: userBasicEntity, Field: "custom_attributes", Category: categoryOptionNeverPassed, Reason: reasonCustomAttributesNeverPassed},
	{Package: mergeRequestsPkg, Entity: userBasicEntity, Field: "custom_attributes", Category: categoryOptionNeverPassed, Reason: reasonCustomAttributesNeverPassed},

	// The license pair and custom_attributes on the project the seven packages
	// that read one without presenting it get back from GET /projects/:id.
	// users publishes a user's custom_attributes, so the package grain finds
	// that name published there and reports only the license pair.
	{Package: attestationsPkg, Entity: projectWithAccessEntity, Field: "custom_attributes", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: attestationsPkg, Entity: projectWithAccessEntity, Field: "license", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: attestationsPkg, Entity: projectWithAccessEntity, Field: "license_url", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: eventsPkg, Entity: projectWithAccessEntity, Field: "custom_attributes", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: eventsPkg, Entity: projectWithAccessEntity, Field: "license", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: eventsPkg, Entity: projectWithAccessEntity, Field: "license_url", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: pipelinesPkg, Entity: projectWithAccessEntity, Field: "custom_attributes", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: pipelinesPkg, Entity: projectWithAccessEntity, Field: "license", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: pipelinesPkg, Entity: projectWithAccessEntity, Field: "license_url", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: projectDiscoveryPkg, Entity: projectWithAccessEntity, Field: "custom_attributes", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: projectDiscoveryPkg, Entity: projectWithAccessEntity, Field: "license", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: projectDiscoveryPkg, Entity: projectWithAccessEntity, Field: "license_url", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: securityFindingsPkg, Entity: projectWithAccessEntity, Field: "custom_attributes", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: securityFindingsPkg, Entity: projectWithAccessEntity, Field: "license", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: securityFindingsPkg, Entity: projectWithAccessEntity, Field: "license_url", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: usersPkg, Entity: projectWithAccessEntity, Field: "license", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: usersPkg, Entity: projectWithAccessEntity, Field: "license_url", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: vulnerabilitiesPkg, Entity: projectWithAccessEntity, Field: "custom_attributes", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: vulnerabilitiesPkg, Entity: projectWithAccessEntity, Field: "license", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},
	{Package: vulnerabilitiesPkg, Entity: projectWithAccessEntity, Field: "license_url", Category: categoryOptionNeverRequested, Reason: reasonProjectOptionsNeverRequested},

	// The license pair on a group's projects, which the group routes never
	// ask the presenter for.
	{Package: groupsPkg, Entity: projectEntity, Field: "license", Category: categoryOptionNeverPassed, Reason: reasonGroupProjectsLicenseNeverPassed},
	{Package: groupsPkg, Entity: projectEntity, Field: "license_url", Category: categoryOptionNeverPassed, Reason: reasonGroupProjectsLicenseNeverPassed},

	// A group's statistics, which no route presenting one group sets, and its
	// custom attributes, which the one route that can is never asked for.
	{Package: groupLDAPPkg, Entity: groupDetailEntity, Field: "statistics", Category: categoryOptionNeverPassed, Reason: reasonGroupStatisticsNeverPassed},
	{Package: groupLDAPPkg, Entity: groupDetailEntity, Field: "custom_attributes", Category: categoryOptionNeverRequested, Reason: reasonGroupCustomAttributesNeverRequested},
	{Package: groupMembersPkg, Entity: groupDetailEntity, Field: "statistics", Category: categoryOptionNeverPassed, Reason: reasonGroupStatisticsNeverPassed},

	// The commit a submodule update answers with, and an epic's deprecated
	// short reference.
	{Package: repositorySubmodulesPkg, Entity: commitDetailEntity, Field: "stats", Category: categoryOptionNeverPassed, Reason: reasonSubmoduleCommitStatsNeverPassed},
	{Package: epicsPkg, Entity: "API::Entities::Epic", Field: "reference", Category: categoryOptionNeverPassed, Reason: reasonEpicReferenceNeverPassed},

	// The two access-request types, each answered for the entity of the
	// other's routes alone. Both pair with client-go's AccessRequest, so
	// readSDKRoutes puts all six routes in front of each. Both entities merge
	// UserBasic, and describedRoutes credits a key the two share to the entity
	// of the first route it absorbs; the routes are sorted by operation, so
	// that is always a GET or POST presenting AccessRequester and never a PUT
	// approve presenting Member. The splat over Member on Output therefore
	// reaches Member's own keys and nothing Output could be sent. The reverse
	// is not true: a splat over AccessRequester on MemberOutput would also
	// answer every UserBasic key, which the approve routes do send, so that
	// entry names requested_at, the one key AccessRequester adds.
	{Package: accessRequestsPkg, Type: "Output", Entity: memberEntity, Field: declaredSegment, Category: categorySDKRouteFillsAnotherType, Reason: reasonAccessRequesterNotAMember},
	{Package: accessRequestsPkg, Type: "MemberOutput", Entity: accessRequesterEntity, Field: "requested_at", Category: categorySDKRouteFillsAnotherType, Reason: reasonApprovedMemberNotARequester},

	// two_factor_enabled on the approved member and on a project member,
	// neither of which any caller can be sent. The access-request entry names
	// the package rather than MemberOutput, because the package grain holds the
	// same key against the same approve routes.
	{Package: accessRequestsPkg, Entity: memberEntity, Field: "two_factor_enabled", Category: categoryOptionNeverPassed, Reason: reasonApprovedMemberTwoFactor},
	{Package: toolsDir + "/members", Entity: memberEntity, Field: "two_factor_enabled", Category: categoryAbilityNoRoleGrants, Reason: reasonMemberTwoFactorOnProject},

	{
		Package:  toolsDir + "/geo",
		Entity:   "API::Entities::GeoSiteStatus",
		Field:    declaredSegment,
		Category: categoryEntityPublishedElsewhere,
		Reason: "ee/lib/api/entities/geo_site_status.rb builds most of this entity by looping over " +
			"GeoNodeStatus::RESOURCE_STATUS_FIELDS, which is thirteen metrics for each of the 44 replicator " +
			"classes flattened into key names, so 573 of its 605 distinct keys are one matrix. `geo.StatusOutput` " +
			"publishes that matrix as `replicables`, keyed by replicable, where `lfs_objects_synced_count` is " +
			"`replicables.lfs_objects.synced_count`: the values are read off the captured response and reach the " +
			"caller, under names the record cannot match. The entity is compared against `geo.Output` as well, " +
			"which models a site rather than a status, because client-go declares RepairGeoSite as returning " +
			"*GeoSite while POST /geo_sites/:id/repair is annotated `success Entities::GeoSiteStatus` and presents " +
			"a status; that puts the status entity into the union of the five endpoints readSDKRoutes reads for " +
			"gl.GeoSite, and the four that do answer with a site send none of these keys, so publishing them on " +
			"the site type would invent them.",
	},

	// The rendered markup on the milestone and commit merge request rows,
	// which those routes never send. The keys the rows do leave out are
	// declared by [declaredCompactRows], one at a time.
	{Package: milestonesPkg, Entity: mrBasicEntity, Field: "title_html", Category: categoryOptionNeverPassed, Reason: reasonMilestoneRenderHTMLNeverPassed},
	{Package: milestonesPkg, Entity: mrBasicEntity, Field: "description_html", Category: categoryOptionNeverPassed, Reason: reasonMilestoneRenderHTMLNeverPassed},
	{Package: groupMilestonesPkg, Entity: mrBasicEntity, Field: "title_html", Category: categoryOptionNeverPassed, Reason: reasonMilestoneRenderHTMLNeverPassed},
	{Package: groupMilestonesPkg, Entity: mrBasicEntity, Field: "description_html", Category: categoryOptionNeverPassed, Reason: reasonMilestoneRenderHTMLNeverPassed},
	{Package: commitsPkg, Entity: mrBasicEntity, Field: "title_html", Category: categoryOptionNeverPassed, Reason: reasonCommitRenderHTMLNeverPassed},
	{Package: commitsPkg, Entity: mrBasicEntity, Field: "description_html", Category: categoryOptionNeverPassed, Reason: reasonCommitRenderHTMLNeverPassed},

	// The merge request context commits, the one route GitLab annotates
	// CommitWithLink (since 19.5, gitlab-org/gitlab!260487). The commit types
	// meet it only through client-go; the context commit row publishes what
	// the route sends and answers the rest key by key.
	{Package: commitsPkg, Type: "Output", Entity: commitWithLinkEntity, Field: declaredSegment, Category: categorySDKRouteFillsAnotherType, Reason: reasonContextCommitsFillAnotherType},
	{Package: commitsPkg, Type: "DetailOutput", Entity: commitWithLinkEntity, Field: declaredSegment, Category: categorySDKRouteFillsAnotherType, Reason: reasonContextCommitsFillAnotherType},
	{Package: mrContextCommitsPkg, Type: "CommitItem", Entity: commitWithLinkEntity, Field: "commit_url", Category: categoryEntityPublishedElsewhere, Reason: reasonContextCommitURL},
	{Package: mrContextCommitsPkg, Type: "CommitItem", Entity: commitWithLinkEntity, Field: "commit_path", Category: categoryEntityPublishedElsewhere, Reason: reasonContextCommitURL},
	{Package: mrContextCommitsPkg, Type: "CommitItem", Entity: commitWithLinkEntity, Field: "prev_commit_id", Category: categoryConstantEmpty, Reason: reasonContextCommitOptions},
	{Package: mrContextCommitsPkg, Type: "CommitItem", Entity: commitWithLinkEntity, Field: "next_commit_id", Category: categoryConstantEmpty, Reason: reasonContextCommitOptions},
	{Package: mrContextCommitsPkg, Type: "CommitItem", Entity: commitWithLinkEntity, Field: "pipeline_status_path", Category: categoryConstantEmpty, Reason: reasonContextCommitOptions},
	{Package: mrContextCommitsPkg, Type: "CommitItem", Entity: commitWithLinkEntity, Field: "signature_html", Category: categoryConstantEmpty, Reason: reasonContextCommitSignature},

	// The groups a group can be transferred to, whose route annotates a whole
	// group and presents six keys of one.
	{Package: groupsPkg, Type: "TransferLocationOutput", Entity: groupEntity, Field: declaredSegment, Category: categoryDocumentedNotSent, Reason: reasonTransferLocationsPresented},

	// An epic's subscription on the list, which only the read of one epic
	// passes the option for.
	{
		Package: epicsPkg, Entity: "API::Entities::Epic", Field: "subscribed", Category: categoryOptionNeverPassed,
		Reason: "lib/api/entities/epic.rb exposes subscribed under `options.fetch(:include_subscribed, false)`. ee/lib/api/epics.rb " +
			"passes `include_subscribed: true` on the read of one epic (GET /groups/:id/epics/:epic_iid, line 167) and nowhere else, " +
			"and GET /groups/:id/epics presents through epic_options (ee/lib/api/helpers/epics_helpers.rb), which never sets it, so " +
			"the list has never sent the key.",
	},

	// A board's project on the group board routes.
	{
		Package: toolsDir + "/groupboards", Entity: "API::Entities::Board", Field: "project", Category: categoryAssociationNullOnScope,
		Reason: "lib/api/entities/board.rb exposes project with no condition, and app/models/board.rb validates a board's group " +
			"absent whenever it has a project (lines 16 to 19), so a board belongs to a project or to a group and never both. " +
			"Every route of this package presents the boards of a group (lib/api/group_boards.rb), so project is null on every " +
			"response it reads; the project boards, where it is filled, are internal/tools/boards'.",
	},

	// The response to setting a status check's status.
	{Package: toolsDir + "/externalstatuschecks", Entity: "API::Entities::MergeRequests::StatusCheckResponse", Field: "merge_request", Category: categoryConfirmationOnly, Reason: reasonStatusCheckResponse},
	{Package: toolsDir + "/externalstatuschecks", Entity: "API::Entities::MergeRequests::StatusCheckResponse", Field: "external_status_check", Category: categoryConfirmationOnly, Reason: reasonStatusCheckResponse},

	// Objects this server publishes under keys of its own.
	{
		Package: toolsDir + "/wikis", Entity: "API::Entities::WikiAttachment", Field: "link", Category: categoryEntityPublishedElsewhere,
		Reason: "lib/api/entities/wiki_attachment.rb exposes link as an object of two keys, url (the file path) and markdown, and " +
			"wikis.AttachmentOutput publishes both one level up, as url and markdown beside file_name, file_path and branch.",
	},
	{
		Package: toolsDir + "/groupwikis", Entity: "API::Entities::WikiAttachment", Field: "link", Category: categoryEntityPublishedElsewhere,
		Reason: "POST /groups/:id/wikis/attachments presents the same entity (lib/api/wikis.rb), whose link is an object of two keys, " +
			"url (the file path) and markdown, and groupwikis.AttachmentOutput publishes both one level up, as url and markdown beside " +
			"file_name, file_path and branch.",
	},
	{
		Package: toolsDir + "/secretsmanager", Entity: "API::Entities::SecretsManagement::AccessToken", Field: "provider", Category: categoryEntityPublishedElsewhere,
		Reason: "ee/lib/api/entities/secrets_management/access_token.rb nests everything but expires_at under provider.vault, shaped " +
			"as an external-secrets.io Vault provider, with the JWT under auth.jwt, and secretsmanager.AccessTokenOutput publishes " +
			"each leaf one level up: server, namespace, path, version and secrets_path, and the JWT's path, role and token as " +
			"auth_path, auth_role and token.",
	},
	{
		Package: toolsDir + "/projectstatistics", Entity: "API::Entities::ProjectDailyStatistics", Field: "fetches", Category: categoryEntityPublishedElsewhere,
		Reason: "lib/api/entities/project_daily_statistics.rb exposes fetches as an object of total and days, and " +
			"projectstatistics.GetOutput publishes both one level up, as total_fetches and days.",
	},
	{
		Package: toolsDir + "/projectimportexport", Entity: "API::Entities::ProjectExportStatus", Field: "_links", Category: categoryEntityPublishedElsewhere,
		Reason: "lib/api/entities/project_export_status.rb exposes _links, once the export has finished, as an object of api_url " +
			"and web_url, and projectimportexport.ExportStatusOutput publishes both one level up under the same names.",
	},

	// The merge request the two note packages read to compare its diff_refs
	// with the position, and the diffs they list for the position pre-check.
	{Package: mrDiscussionsPkg, Entity: mrEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonPositionSnapshot},
	{Package: mrDraftNotesPkg, Entity: mrEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonPositionSnapshot},
	{Package: mrDiscussionsPkg, Entity: "API::Entities::Diff", Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonPositionPreCheck},
	{Package: mrDraftNotesPkg, Entity: "API::Entities::Diff", Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonPositionPreCheck},

	// The tree the submodule package lists to find the commit a submodule is
	// pinned at, and the project the two contribution listings read to link
	// each event. The license and custom attribute keys of that project stay
	// answered by the option declarations above, which come first.
	{Package: repositorySubmodulesPkg, Entity: "API::Entities::TreeObject", Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonSubmoduleTreeLookup},
	{Package: repositorySubmodulesPkg, Entity: projectWithAccessEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonSubmoduleSuperproject},
	{Package: toolsDir + "/terraformstates", Entity: projectWithAccessEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonTerraformStateProjectPath},
	{Package: mergeRequestsPkg, Entity: projectWithAccessEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonReRequestReviewProjectPath},
	{Package: eventsPkg, Entity: projectWithAccessEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonEventProjectLookup},
	{Package: usersPkg, Entity: projectWithAccessEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonEventProjectLookup},

	// The project and the head commit the latest pipeline reads when GitLab
	// has no latest pipeline for the ref: the default branch to list, and the
	// commit to name beside the pipeline the list returned.
	{Package: pipelinesPkg, Entity: projectWithAccessEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonLatestPipelineDefaultBranch},
	{Package: pipelinesPkg, Entity: commitDetailEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonLatestPipelineHead},

	// The failed jobs a pipeline wait lists to name them in its error, and
	// the to-do items a transfer reads to learn whether the transfer failed.
	{Package: pipelinesPkg, Entity: "API::Entities::Ci::Job", Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonPipelineWaitFailedJobs},
	{Package: groupsPkg, Entity: todoEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonTransferFailureTodos},
	{Package: toolsDir + "/projects", Entity: todoEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonTransferFailureTodos},

	// The instance version each of these packages reads to choose what to
	// send: the route a release added, whether to ask GraphQL for a transfer's
	// reason, whether to send a draft note's position back with its new body,
	// or whether to send at all a write whose parameter an older instance
	// ignores. The client asks GET /version for them (gitlabclient.AtLeast and
	// RunsRelease), and a splat is the right answer for the reason the other
	// reads for a package's own use are one: nothing of the answer is
	// published, so a key GitLab adds to the entity is not one the package
	// leaves out.
	{Package: groupsPkg, Entity: metadataEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonTransferReasonVersion},
	{Package: projectsPkg, Entity: metadataEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonTransferReasonVersion},
	{Package: toolsDir + "/jobs", Entity: metadataEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonBridgesRouteVersion},
	{Package: mergeRequestsPkg, Entity: metadataEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonCancelAutoMergeVersion},
	{Package: mrDraftNotesPkg, Entity: metadataEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonDraftNotePositionVersion},
	{Package: usersPkg, Entity: metadataEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonRunnerTokenTimesVersion},
	{Package: toolsDir + "/pipelinetriggers", Entity: metadataEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonTriggerExpiryVersion},
	{Package: toolsDir + "/projectimportexport", Entity: metadataEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonImportNamespaceVersion},
	{Package: toolsDir + "/features", Entity: metadataEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonFeatureScopeVersion},
	{Package: toolsDir + "/branches", Entity: metadataEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonProtectionEntriesVersion},
	{Package: toolsDir + "/tags", Entity: metadataEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonProtectionEntriesVersion},
	{Package: toolsDir + "/settings", Entity: metadataEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonSettingsBuild},
	{Package: toolsDir + "/workitems", Entity: metadataEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonWorkItemFieldsBuild},

	// The release link the dynamic surface's own test creates through
	// gitlab_execute_action, which answers with the release link package's
	// output.
	{
		Package: toolsDir + "/dynamic", Entity: "API::Entities::Releases::Link", Field: declaredSegment, Category: categoryEntityPublishedElsewhere,
		Reason: "the dynamic package records POST /projects/:id/releases/:tag_name/assets/links only because " +
			"TestExecute_NormalizesActionScopedParameterAliases runs release.link_create through the registry, which calls " +
			"internal/tools/releaselinks and answers with its output, the type that publishes the link; the dynamic package " +
			"has no type of its own for a link and never answers with one.",
	},

	// The existence probes: three list actions read the project, and the LDAP
	// link listing the group, only to tell a missing object from one with
	// nothing to list. The option declarations above still answer the license
	// and custom attribute keys, since they come first. The group approval at
	// Minimal access reads the group for its parent_id alone, which is a
	// probe of the same kind.
	{Package: attestationsPkg, Entity: projectWithAccessEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonAttestationProjectProbe},
	{Package: securityFindingsPkg, Entity: projectWithAccessEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonGraphQLProjectProbe},
	{Package: vulnerabilitiesPkg, Entity: projectWithAccessEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonGraphQLProjectProbe},
	{Package: groupLDAPPkg, Entity: groupDetailEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonLDAPGroupProbe},
	{Package: accessRequestsPkg, Entity: groupDetailEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonMinimalAccessGroupProbe},

	// The reads a name goes through on the three packages client-go narrows:
	// each keeps the ID of the answer and nothing else.
	{Package: customAttributesPkg, Entity: projectWithAccessEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonNameLookup},
	{Package: customAttributesPkg, Entity: groupDetailEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonNameLookup},
	{Package: customAttributesPkg, Entity: userBasicEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonNameLookup},
	{Package: projectStorageMovesPkg, Entity: projectWithAccessEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonNameLookup},
	{Package: groupStorageMovesPkg, Entity: groupDetailEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonNameLookup},

	// The current user, which one package reads for the caller's id and the
	// other to prove the credential.
	{Package: toolsDir + "/awardemoji", Entity: userPublicEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonAwardEmojiCurrentUser},
	{Package: healthPkg, Entity: userPublicEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonHealthCurrentUser},
	{Package: toolsDir + "/packageformats", Entity: userPublicEntity, Field: declaredSegment, Category: categoryReadForItsOwnUse, Reason: reasonPackageFormatsCurrentUser},

	// The NuGet service index, which the package returns as the document
	// GitLab wrote rather than as fields of its own.
	{Package: toolsDir + "/packageformats", Entity: "API::Entities::Nuget::ServiceIndex", Field: declaredSegment, Category: categoryEntityPublishedElsewhere, Reason: reasonNugetServiceIndexDocument},

	// The instance metadata the health check reports under names of its own,
	// one key at a time so a key GitLab adds to the entity is a finding. The
	// version needs none, and for a reason that is not about the version: the
	// package grain joins on key names, and the agent server's own version key,
	// published one level down as gitlab_kas.version, carries the same name.
	// A declaration for it here would match nothing and fail as stale. Should
	// KASOutput stop publishing that key, the entity's version becomes a
	// finding, and it is answered with the reason the revision is.
	{Package: healthPkg, Entity: metadataEntity, Field: "revision", Category: categoryEntityPublishedElsewhere, Reason: reasonHealthMetadata},
	{Package: healthPkg, Entity: metadataEntity, Field: "enterprise", Category: categoryEntityPublishedElsewhere, Reason: reasonHealthMetadata},
	{Package: healthPkg, Entity: metadataEntity, Field: "kas", Category: categoryEntityPublishedElsewhere, Reason: reasonHealthMetadata},
	{Package: healthPkg, Entity: metadataEntity, Field: "plan", Category: categoryEntityPublishedElsewhere, Reason: reasonHealthMetadata},

	// The application settings, which the package publishes whole as a map.
	{Package: toolsDir + "/settings", Entity: "API::Entities::ApplicationSetting", Field: declaredSegment, Category: categoryEntityPublishedElsewhere, Reason: reasonSettingsPublishedAsAMap},

	// The date a user was last active, which the entity sends twice.
	{
		Package: usersPkg, Type: "UserActivityOutput", Entity: "API::Entities::UserActivity", Field: "last_activity_at",
		Category: categoryEntityPublishedElsewhere,
		Reason: "lib/api/entities/user_activity.rb exposes last_activity_on and then exposes it again as last_activity_at, " +
			"commented Back-compat, so the two keys carry the same date on every response. users.UserActivityOutput " +
			"publishes that date once, as last_activity_on.",
	},

	// The search scopes, held to the entity each selects since the scope
	// declarations gave their routes one. GET /search and the group and
	// project search routes declare neither only_path nor
	// with_custom_attributes, and present with the current user alone
	// (lib/api/search.rb).
	{Package: searchPkg, Type: "BlobOutput", Entity: blobEntity, Field: "group_id", Category: categorySubclassCannotSatisfy, Reason: reasonCodeSearchGroupID},
	{Package: searchPkg, Entity: userBasicEntity, Field: "avatar_path", Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed},
	{Package: searchPkg, Entity: userBasicEntity, Field: "custom_attributes", Category: categoryOptionNeverPassed, Reason: reasonCustomAttributesNeverPassed},

	// The address a work item's REST entities mint for the token's own user,
	// which the child and linked item rows leave out as a credential.
	{Package: toolsDir + "/workitemchildren", Entity: "API::Entities::WorkItemBasic", Field: "create_note_email", Category: categoryMintedForViewer, Reason: reasonCreateNoteEmail},
	{Package: toolsDir + "/workitemrelations", Entity: "API::Entities::WorkItems::LinkedWorkItem", Field: "create_note_email", Category: categoryMintedForViewer, Reason: reasonCreateNoteEmail},
}, declaredCompactRows(), declaredEmbeddedCompactRows(), declaredConfirmations(), declaredEmbeddedUserOptions(), declaredUnloadedUserStatus,
	declaredNestedUnsurfaced())

// reasonStatusCheckResponse answers the two objects the response to setting a
// status check's status echoes.
const reasonStatusCheckResponse = "POST /projects/:id/merge_requests/:merge_request_iid/status_check_responses presents " +
	"Entities::MergeRequests::StatusCheckResponse (ee/lib/api/status_checks.rb): the response's id, the whole merge request " +
	"and the check, both of which the caller named to make the call. " +
	"external_status_check.set_project_mr_status answers with a confirmation; merge_request.get returns the merge request " +
	"and external_status_check.list_project_mr_checks the checks with the status each now has."

// reasonPositionSnapshot answers the merge request read for an inline position.
const reasonPositionSnapshot = "the package reads a merge request only to compare its diff_refs with the position " +
	"before and after the diff lookup, and publishes nothing of that response. merge_request.get is the action " +
	"that answers with the merge request."

// reasonPositionPreCheck answers the file diffs the two note packages list
// before they write a note on a line.
const reasonPositionPreCheck = "the package lists a merge request's diffs through " +
	"toolutil.MergeRequestDiffForPositionCheck only to tell a caller that a line is outside them before GitLab refuses the " +
	"note with a bare 400 or 500, and returns nothing of the answer. mr_review.changes_get is the action that answers with a " +
	"merge request's file diffs."

// reasonSubmoduleTreeLookup answers the tree the submodule package lists.
const reasonSubmoduleTreeLookup = "internal/tools/repositorysubmodules lists the directory each submodule sits in " +
	"(GET /projects/:id/repository/tree, every page of it) only to find the tree node of type commit at the submodule's " +
	"path, whose id is the commit the parent repository pins, and publishes that id as commit_sha and nothing else of " +
	"the answer. repository.tree is the action that answers with a tree."

// reasonSubmoduleSuperproject answers the superproject the submodule package
// reads to resolve each submodule's URL.
const reasonSubmoduleSuperproject = "internal/tools/repositorysubmodules reads the superproject (GET /projects/:id, in " +
	"newSubmoduleResolver) only for its path_with_namespace, which a relative submodule URL resolves against, and its SSH " +
	"clone URL, whose prefix tells a URL on this instance from one on another, and publishes the projects it resolves to " +
	"rather than the superproject. project.get is the action that answers with a project."

// reasonPipelineWaitFailedJobs answers the failed jobs a pipeline wait lists.
const reasonPipelineWaitFailedJobs = "internal/tools/pipelines lists a failed pipeline's failed jobs (GET " +
	"/projects/:id/pipelines/:pipeline_id/jobs with scope failed, in pipelineFailure) only to name each one, with its ID, " +
	"stage and failure_reason, in the error the wait answers with, and publishes no job. job.list is the action that " +
	"answers with a pipeline's jobs."

// reasonTransferFailureTodos answers the to-do items a transfer reads.
const reasonTransferFailureTodos = "a project or group transfer reads the caller's pending to-do items (GET /todos, filtered " +
	"to the transfer_failed action and the object moved, in waitpoll.TransferFailed) only to learn whether GitLab's " +
	"background worker failed the transfer, which since 19.4 only such an item reports, and publishes the destination it " +
	"names rather than the item. user.todo_list is the action that answers with to-do items."

// reasonTransferReasonVersion answers the instance version a failed transfer
// reads before it asks GraphQL for GitLab's reason.
const reasonTransferReasonVersion = "a project or group transfer that GitLab's worker failed asks for the reason " +
	"(waitpoll.TransferFailureReason) only from an instance that may run 19.5 or later, the release whose GraphQL to-do " +
	"item carries transferFailureReason, so the client reads GET /version first (gitlabclient.AtLeast, once per client) " +
	"and keeps only whether the release is that one or later. Nothing of the answer is published; admin.metadata_get is " +
	"the action that answers with the instance metadata."

// reasonBridgesRouteVersion answers the instance version the jobs package
// reads: the bridge listing to choose its route, the trace read to tell an
// instance that ignores byte_offset.
const reasonBridgesRouteVersion = "job.list_bridges sends GET /projects/:id/pipelines/:pipeline_id/trigger_jobs to an " +
	"instance known to run 19.2 or later and the deprecated bridges route otherwise, and job.trace sends a byte_offset " +
	"above 0 only to one known to run 19.0 or later, since an older one answers the whole log from its start and nothing " +
	"in the answer shows it. The client reads GET /version first (gitlabclient.AtLeast and RunsRelease, once per client) " +
	"and keeps only whether the release is that one or later. Nothing of the answer is published; admin.metadata_get is " +
	"the action that answers with the instance metadata."

// reasonCancelAutoMergeVersion answers the instance version the auto-merge
// cancel reads to choose its route.
const reasonCancelAutoMergeVersion = "merge_request.cancel_auto_merge sends POST " +
	"/projects/:id/merge_requests/:merge_request_iid/cancel_auto_merge to an instance known to run 19.5 or later and the " +
	"deprecated cancel_merge_when_pipeline_succeeds route otherwise, so the client reads GET /version first " +
	"(gitlabclient.AtLeast, once per client) and keeps only whether the release is 19.5 or later. Nothing of the answer " +
	"is published; admin.metadata_get is the action that answers with the instance metadata."

// reasonDraftNotePositionVersion answers the instance version a draft note
// update reads to learn whether a body sent alone keeps the draft's position.
const reasonDraftNotePositionVersion = "mr_review.draft_note_update sends a body given alone with the draft's " +
	"current position to an instance not known to run 19.5 or later, the release whose update route keeps a position " +
	"the request leaves out, so the client reads GET /version first (gitlabclient.AtLeast, once per client) and keeps " +
	"only whether the release is 19.5 or later. Nothing of the answer is published; admin.metadata_get is the action " +
	"that answers with the instance metadata."

// reasonRunnerTokenTimesVersion answers the instance version a runner creation
// reads before it sends the times of the token an older instance ignores.
const reasonRunnerTokenTimesVersion = "user.create_runner sends token_expires_at and token_rotation_deadline only to an " +
	"instance known to run 18.10 or later, since an older one ignores both and creates a token that can never expire, so " +
	"the client reads GET /version first (gitlabclient.RunsRelease, once per client) and keeps only whether the release " +
	"is that one or later. Nothing of the answer is published; admin.metadata_get is the action that answers with the " +
	"instance metadata."

// reasonTriggerExpiryVersion answers the instance version a trigger token
// creation reads before it sends an expiry an older instance ignores.
const reasonTriggerExpiryVersion = "pipeline.trigger_create sends expires_at only to an instance known to run 18.6 or " +
	"later, since an older one can ignore it and create a token that never expires, so the client reads GET /version " +
	"first (gitlabclient.RunsRelease, once per client) and keeps only whether the release is that one or later. Nothing " +
	"of the answer is published; admin.metadata_get is the action that answers with the instance metadata."

// reasonImportNamespaceVersion answers the instance version an import reads
// before it is aimed by a parameter an older instance ignores.
const reasonImportNamespaceVersion = "project.import_from_file sends namespace_id and namespace_path only to an instance " +
	"known to run 18.7 or later, since an older one ignores both and imports into the caller's own namespace, so the " +
	"client reads GET /version first (gitlabclient.RunsRelease, once per client) and keeps only whether the release is " +
	"that one or later. Nothing of the answer is published; admin.metadata_get is the action that answers with the " +
	"instance metadata."

// reasonFeatureScopeVersion answers the instance version a feature flag set
// reads before it sends a scope an older instance ignores.
const reasonFeatureScopeVersion = "admin.feature_set sends an organization, an endpoint or a runner only to an instance " +
	"known to run the release that reads it (19.2, 19.0 and 18.9), since an older one sets the flag for everyone instead, " +
	"so the client reads GET /version first (gitlabclient.RunsRelease, once per client) and keeps only whether the " +
	"release is that one or later. Nothing of the answer is published; admin.metadata_get is the action that answers " +
	"with the instance metadata."

// reasonProtectionEntriesVersion answers the instance version the protection
// of a branch and of a tag is judged by before an entry is sent.
const reasonProtectionEntriesVersion = "branch.protect, branch.update_protected and tag.protect send a deploy key entry " +
	"to Community Edition only where the instance is not known to run a release older than 18.11, which drops the entry " +
	"and leaves the ref to every Maintainer (toolutil.CheckCommunityReadsEntries), and the id and _destroy of one only " +
	"where it is not known to be older than 19.7 (toolutil.CheckCommunityReadsEntryIDs). They judge the version the session " +
	"already knows (gitlabclient.Version and AtLeast), and their tests read it first through GET /version. Nothing of the " +
	"answer is published; admin.metadata_get is the action that answers with the instance metadata."

// reasonSettingsBuild answers the instance version the settings package's
// tests read to know the build of the instance.
const reasonSettingsBuild = "admin.settings_get says what each setting the instance does not take needs, which depends " +
	"on whether it runs Community or Enterprise Edition. The package asks the instance nothing for it: it judges the " +
	"build the session already knows (gitlabclient.Build), and its tests read it first through GET /version " +
	"(gitlabclient.ResolveBuild). Nothing of the answer is published; admin.metadata_get is the action that answers with " +
	"the instance metadata."

// reasonWorkItemFieldsBuild answers the instance version the work item
// package's tests read to know the build of the instance.
const reasonWorkItemFieldsBuild = "issue.work_item_get, issue.work_item_create and issue.work_item_update leave the five " +
	"fields only Enterprise Edition's schema defines out of the document for an instance known to run Community Edition " +
	"(toolutil.WorkItemDocumentForBuild), which refuses the whole document over one. They judge the build the session " +
	"already knows (gitlabclient.Build), and their tests read it first through GET /version (gitlabclient.Initialize). " +
	"Nothing of the answer is published; admin.metadata_get is the action that answers with the instance metadata."

// reasonTerraformStateProjectPath answers the project the Terraform state
// package reads to name it to GraphQL.
const reasonTerraformStateProjectPath = "internal/tools/terraformstates reads the project (GET /projects/:id, in " +
	"stateProjectPath) only when project_id is numeric, for the path_with_namespace GitLab's GraphQL project field needs, " +
	"since that field takes no ID, and publishes nothing else of the answer. project.get is the action that answers with a " +
	"project."

// reasonReRequestReviewProjectPath answers the project the merge request
// package reads to name it to client-go's re-request of a review.
const reasonReRequestReviewProjectPath = "internal/tools/mergerequests reads the project (GET /projects/:id, in " +
	"reviewProjectPath) only when merge_request.rerequest_review is given a numeric project_id, for the " +
	"path_with_namespace client-go's ReRequestMergeRequestReview and GitLab's mergeRequestReviewerRereview mutation take, " +
	"since neither takes an ID, and publishes nothing else of the answer. project.get is the action " +
	"that answers with a project."

// reasonEventProjectLookup answers the project the two contribution listings
// read for each event.
const reasonEventProjectLookup = "the package reads each event's project (GET /projects/:id, once per distinct project, " +
	"through events.EnrichContributionEventURLs and toolutil.ResolveProjectWebURLs) only to build the event's target_url " +
	"from the project's web_url, and returns nothing else of the answer. project.get is the action that answers with a " +
	"project."

// commitDetailEntity is what GET /projects/:id/repository/commits/:sha
// presents.
const commitDetailEntity = "API::Entities::CommitDetail"

// reasonLatestPipelineDefaultBranch answers the project pipeline.latest reads
// when the latest route refused and the caller named no ref.
const reasonLatestPipelineDefaultBranch = "pipeline.latest reads GET /projects/:id (pipelines.defaultBranch) only after GET /projects/:id/pipelines/latest answered 403 for a call that named no ref, to list the pipelines of the default branch the route was asked about rather than of the whole project, and keeps default_branch and nothing else of the answer. project.get is the action that answers with a project."

// reasonLatestPipelineHead answers the commit pipeline.latest reads to name
// the head of the ref beside the pipeline it fell back to.
const reasonLatestPipelineHead = "pipeline.latest reads GET /projects/:id/repository/commits/:sha with the ref (pipelines.headCommit) only after GET /projects/:id/pipelines/latest answered 403 and the list of the ref returned a pipeline, to publish the id of the commit at the head of the ref as head_sha beside the earlier commit the pipeline ran for, and keeps nothing else of the answer. repository.commit_get is the action that answers with a commit."

// The health package and the metadata entity its connectivity check reads.
const (
	healthPkg      = toolsDir + "/health"
	metadataEntity = "API::Entities::Metadata"
)

// reasonAttestationProjectProbe answers the project the attestation listing
// reads when GitLab answers its own route with a 404.
const reasonAttestationProjectProbe = "attestation.list reads GET /projects/:id only after " +
	"GET /projects/:id/attestations/:subject_digest answered 404, to tell a project with no attestation for the digest (an " +
	"empty list) from a project that does not exist or is not visible (the error), and returns nothing of the answer. " +
	"project.get is the action that answers with a project."

// reasonGraphQLProjectProbe answers the project the two GraphQL security
// listings read when their document found no project.
const reasonGraphQLProjectProbe = "the package reads GET /projects/:id only when its GraphQL document answered with no " +
	"project and no top-level error, to tell a project whose security data is empty or not licensed (an empty page) from " +
	"a path that names no project (the error), and returns nothing of the answer. project.get is the action that answers " +
	"with a project."

// customAttributesPkg, projectStorageMovesPkg and groupStorageMovesPkg name the
// three packages that read a name into the integer client-go's methods take,
// each one literal for the reason [paginationGrain] gives.
const (
	customAttributesPkg    = "internal/tools/customattributes"
	projectStorageMovesPkg = "internal/tools/projectstoragemoves"
	groupStorageMovesPkg   = "internal/tools/groupstoragemoves"
)

// reasonNameLookup answers the read of a project, a group or a user a caller
// named by its path or username, on the routes that take a name and whose
// client-go method takes an integer, as one literal for the same reason.
const reasonNameLookup = "client-go types the parameter of the custom attribute and repository storage move methods as an int64 where GitLab takes a name as well, so a handler given a path or a username reads it through GET /projects/:id, GET /groups/:id or GET /users first. It keeps the ID of the answer and returns nothing else: project.get, group.get and user.list are the actions that answer with those objects."

// reasonLDAPGroupProbe answers the group the LDAP link listing reads when its
// own route answered 404.
const reasonLDAPGroupProbe = "internal/tools/groupldap reads GET /groups/:id only after GET /groups/:id/ldap_group_links " +
	"answered 404, to tell a group with no LDAP link (an empty list) from a group that does not exist (the error), and " +
	"returns nothing of the answer. group.get is the action that answers with a group."

// reasonMinimalAccessGroupProbe answers the group a Minimal access approval
// reads before it is sent.
const reasonMinimalAccessGroupProbe = "internal/tools/accessrequests reads GET /groups/:id only when access.approve_group is " +
	"asked for access_level 5, to refuse the approval on a subgroup, where GitLab answers it with 201 and leaves the request " +
	"pending, before it is sent; it reads parent_id and returns nothing of the answer. group.get is the action that answers " +
	"with a group."

// reasonAwardEmojiCurrentUser answers the user the merge request emoji award
// reads to find the caller's own existing award.
const reasonAwardEmojiCurrentUser = "internal/tools/awardemoji reads GET /user only after awarding an emoji to a merge " +
	"request was refused as already awarded or answered 404, to learn the caller's id and return the award that caller " +
	"may already hold, and returns nothing else of the answer. user.me is the action that answers with the current user."

// reasonPackageFormatsCurrentUser answers the user the Basic downloads read
// for the username their routes hold the token to.
const reasonPackageFormatsCurrentUser = "internal/tools/packageformats reads GET /user before the Debian, NuGet, RPM and " +
	"Terraform module downloads, whose routes hold the HTTP Basic username to the token's owner, and uses the answer's " +
	"username for that header and nothing else of it. user.me is the action that answers with the current user."

// reasonNugetServiceIndexDocument answers the keys of the NuGet V3 service
// index, which the index actions publish whole as the document's text.
const reasonNugetServiceIndexDocument = "package.nuget_index and package.group_nuget_index answer with the V3 service " +
	"index GitLab presents through Entities::Nuget::ServiceIndex, published whole as DocumentOutput's content, the JSON " +
	"GitLab wrote, so version and resources reach the caller inside that document rather than as fields of the output."

// reasonHealthCurrentUser answers the user the health check reads to prove the
// credential.
const reasonHealthCurrentUser = "the health check reads GET /user to prove the credential authenticates, and reports the " +
	"answer's username and id as username and user_id and nothing else of it. user.me is the action that answers with " +
	"the current user."

// reasonHealthMetadata answers the four metadata keys the health check
// publishes under names of its own.
const reasonHealthMetadata = "lib/api/metadata.rb presents Entities::Metadata on GET /metadata, which the health check " +
	"asks, and on the deprecated GET /version beside it: version, revision, kas, enterprise and, from 19.6, plan. " +
	"health.Output publishes all five as gitlab_version, gitlab_revision, gitlab_kas (its four keys in snake case, as " +
	"admin.metadata_get spells them), gitlab_enterprise and gitlab_plan, the prefix setting what GitLab answered apart " +
	"from what the server says about itself."

// reasonSettingsPublishedAsAMap answers every key of the application settings.
const reasonSettingsPublishedAsAMap = "settings.GetOutput and settings.UpdateOutput publish the whole answer as the settings " +
	"map, decoded from the captured response (ADR-0021) rather than from client-go's Settings struct, so every key " +
	"lib/api/entities/application_setting.rb sends reaches the caller as settings.<key>, a key GitLab adds included. The " +
	"comparison reads a map as publishing no named field, which is why each key is reported, and a splat is the right " +
	"answer here because the map has no list of keys to fall behind."

// compactRow declares the keys one compact row leaves to the action returning
// the whole object, one declaration per key.
//
// Every declaration names the type, so it answers that row and no other type
// of the package presenting the same entity, and one key, so a key GitLab
// adds to the entity later is a finding somebody decides on rather than one a
// splat over the entity already answered. The reason is the row's own followed
// by every key the row leaves out, so any one finding shows the whole of the
// decision it belongs to, and a key missing from that list is one nobody
// decided.
func compactRow(pkg, typ, entity, reason string, fields ...string) []sentDeclaration {
	return keyByKey(categoryCompactRow, pkg, typ, entity, reason, fields)
}

// confirmation declares the keys of a write's answer that its confirmation
// leaves to the action returning the whole object, on the terms [compactRow]
// sets out and for the same reason: each key is a decision about the surface,
// so each is made alone.
func confirmation(pkg, typ, entity, reason string, fields ...string) []sentDeclaration {
	return keyByKey(categoryConfirmationOnly, pkg, typ, entity, reason, fields)
}

// keyByKey writes one declaration per key, each naming the type, with a reason
// that is the decision's own followed by every key it leaves out.
func keyByKey(category, pkg, typ, entity, reason string, fields []string) []sentDeclaration {
	full := reason + " The keys it leaves out: " + strings.Join(fields, ", ") + "."
	declarations := make([]sentDeclaration, 0, len(fields))
	for _, field := range fields {
		declarations = append(declarations, sentDeclaration{
			Package: pkg, Type: typ, Entity: entity, Field: field,
			Category: category, Reason: full,
		})
	}
	return declarations
}

// declaredConfirmations is what every write's confirmation leaves out, key by
// key, where a type-named declaration answers it: the group a share answers
// with, and the presenter options that share never passes.
func declaredConfirmations() []sentDeclaration {
	shareOptions := []string{
		"custom_attributes", "enabled_git_access_protocol", "projects", "root_storage_statistics", "runners_token",
		"shared_projects", "step_up_auth_required_oauth_provider",
	}
	options := make([]sentDeclaration, 0, len(shareOptions))
	for _, field := range shareOptions {
		options = append(options, sentDeclaration{
			Package: groupMembersPkg, Type: "ShareOutput", Entity: groupDetailEntity, Field: field,
			Category: categoryOptionNeverPassed, Reason: reasonGroupShareOptionsNeverPassed,
		})
	}
	return slices.Concat(options,
		confirmation(groupMembersPkg, "ShareOutput", groupDetailEntity, reasonGroupShareConfirmation,
			"ai_settings", "allow_merge_on_skipped_pipeline", "allow_personal_snippets", "allowed_email_domains_list",
			"archived", "auto_ban_user_on_excessive_projects_download", "auto_devops_enabled",
			"auto_duo_code_review_enabled", "avatar_url", "built_in_project_templates_enabled", "created_at",
			"crm_enabled", "default_branch", "default_branch_protection", "default_branch_protection_defaults",
			"duo_code_review_decisions_enabled", "duo_code_review_default_level", "duo_code_review_level_allowed",
			"duo_code_suggestions_enabled", "duo_core_features_enabled", "duo_features_enabled",
			"duo_namespace_access_rules", "duo_remote_flows_enabled", "emails_disabled",
			"emails_enabled", "experiment_features_enabled", "extra_shared_runners_minutes_limit",
			"file_template_project_id", "ip_restriction_ranges", "ldap_access", "ldap_cn", "ldap_group_links",
			"lfs_enabled", "lock_built_in_project_templates_enabled", "lock_duo_code_suggestions_enabled",
			"lock_duo_features_enabled", "lock_duo_remote_flows_enabled", "lock_math_rendering_limits_enabled",
			"lock_require_sha_for_merge", "lock_resource_access_token_notify_inherited", "marked_for_deletion",
			"marked_for_deletion_on",
			"math_rendering_limits_enabled", "max_artifacts_size", "membership_lock", "mentions_disabled",
			"only_allow_merge_if_all_discussions_are_resolved", "only_allow_merge_if_pipeline_succeeds",
			"organization_id", "parent_id", "prevent_forking_outside_group", "prevent_sharing_groups_outside_hierarchy",
			"project_creation_level", "repository_storage", "request_access_enabled", "require_sha_for_merge",
			"require_two_factor_authentication", "require_two_factor_authentication_from_ancestor",
			"resource_access_token_notify_inherited", "saml_group_links", "service_access_tokens_expiration_enforced",
			"share_with_group_lock", "shared_runners_minutes_limit", "shared_runners_setting",
			"show_diff_preview_in_email", "subgroup_creation_level", "two_factor_grace_period",
			"unique_project_download_limit", "unique_project_download_limit_alertlist",
			"unique_project_download_limit_allowlist", "unique_project_download_limit_interval_in_seconds",
			"web_based_commit_signing_enabled", "wiki_access_level"),
	)
}

// reasonGroupShareOptionsNeverPassed answers the group keys a share's answer
// can never carry.
const reasonGroupShareOptionsNeverPassed = "lib/api/groups.rb answers POST /groups/:id/share with " +
	"`present user_group, with: Entities::GroupDetail, current_user: current_user` and no other option, so " +
	"with_projects (projects, shared_projects), user_can_admin_group (runners_token, enabled_git_access_protocol, " +
	"step_up_auth_required_oauth_provider), with_custom_attributes (custom_attributes) and statistics " +
	"(root_storage_statistics) are never set, and the route declares none of them as a parameter, so no answer to a " +
	"share has carried these keys. group.get passes the first two for a caller who may administer the group."

// reasonGroupShareConfirmation answers the rest of the group a share answers
// with.
const reasonGroupShareConfirmation = "POST /groups/:id/share answers with the whole shared group, Entities::GroupDetail " +
	"(lib/api/groups.rb). group.group_member_share keeps what names the group (its ID, names, paths, description, " +
	"visibility and web URL) and every group it is now shared with, the new share among them with the access level and " +
	"expiry GitLab recorded, which is what the write changed, and leaves the rest of the group to group.get, which " +
	"returns it whole: its settings, limits, dates, LDAP and SAML links and Duo configuration."

// declaredCompactRows is what every compact row leaves out, key by key: the
// milestone issue and merge request rows, the merge requests a commit belongs
// to, the jobs waiting on a resource group, a group's projects and the project
// a git remote resolves to.
func declaredCompactRows() []sentDeclaration {
	milestoneIssueKeys := []string{
		"assignee", "blocking_issues_count", "closed_by", "description", "discussion_locked", "downvotes", "issue_type",
		"merge_requests_count", "milestone", "start_date", "task_completion_status", "time_stats", "type", "upvotes",
		"user_notes_count",
	}
	milestoneMergeRequestKeys := []string{
		"allow_collaboration", "allow_maintainer_to_push", "approvals_before_merge", "assignee",
		"blocking_discussions_resolved", "closed_by", "description", "discussion_locked", "downvotes",
		"force_remove_source_branch", "has_conflicts", "imported", "imported_from", "merge_after", "merge_commit_sha",
		"merge_status", "merge_user", "merge_when_pipeline_succeeds", "merged_by", "milestone", "prepared_at", "reference",
		"references", "sha", "should_remove_source_branch", "source_project_id", "squash", "squash_commit_sha",
		"squash_on_merge", "target_project_id", "task_completion_status", "time_stats", "upvotes", "user_notes_count",
		"work_in_progress",
	}
	return slices.Concat(
		compactRow(vulnerabilitiesPkg, "RelatedIssueOutput", "API::Entities::VulnerabilityRelatedIssue", reasonVulnerabilityRelatedIssueRow,
			"assignee", "blocking_issues_count", "closed_by", "discussion_locked", "downvotes", "merge_requests_count",
			"task_completion_status", "time_stats", "upvotes"),
		compactRow(milestonesPkg, "IssueItem", issueBasicEntity, reasonMilestoneIssueRow, milestoneIssueKeys...),
		compactRow(groupMilestonesPkg, "IssueItem", issueBasicEntity, reasonMilestoneIssueRow, milestoneIssueKeys...),
		compactRow(milestonesPkg, "MergeRequestItem", mrBasicEntity, reasonMilestoneMergeRequestRow, milestoneMergeRequestKeys...),
		compactRow(groupMilestonesPkg, "MergeRequestItem", mrBasicEntity, reasonMilestoneMergeRequestRow, milestoneMergeRequestKeys...),
		compactRow(commitsPkg, "BasicMROutput", mrBasicEntity, reasonCommitMergeRequestRow,
			"allow_collaboration", "allow_maintainer_to_push", "approvals_before_merge", "assignee", "assignees",
			"blocking_discussions_resolved", "closed_by", "description", "detailed_merge_status", "discussion_locked",
			"downvotes", "force_remove_source_branch", "has_conflicts", "imported", "imported_from", "merge_after",
			"merge_status", "merge_user", "merge_when_pipeline_succeeds", "merged_by", "milestone", "prepared_at",
			"reference", "references", "reviewers", "sha", "should_remove_source_branch", "source_project_id", "squash",
			"squash_commit_sha", "squash_on_merge", "target_project_id", "task_completion_status", "time_stats", "upvotes",
			"user_notes_count", "work_in_progress"),
		compactRow(toolsDir+"/resourcegroups", "JobItem", "API::Entities::Ci::JobBasic", reasonUpcomingJobRow,
			"commit", "coverage", "duration", "erased_at", "failure_reason", "finished_at", "project", "queued_duration",
			"started_at", "user"),
		compactRow(groupsPkg, "ProjectItem", projectEntity, reasonGroupProjectRow,
			"_links", "allow_merge_on_skipped_pipeline", "allow_pipeline_trigger_approve_deployment",
			"analytics_access_level", "approvals_before_merge", "auto_cancel_pending_pipelines",
			"auto_devops_deploy_strategy", "auto_devops_enabled", "auto_duo_code_review_enabled",
			"autoclose_referenced_issues", "automatic_rebase_enabled", "avatar_url", "build_git_strategy", "build_timeout",
			"builds_access_level", "can_create_merge_request_in", "ci_allow_fork_pipelines_to_run_in_parent_project",
			"ci_config_path", "ci_default_git_depth", "ci_delete_pipelines_in_seconds", "ci_display_pipeline_variables",
			"ci_forward_deployment_enabled", "ci_forward_deployment_rollback_allowed", "ci_id_token_sub_claim_components",
			"ci_job_token_scope_enabled", "ci_pipeline_variables_minimum_override_role",
			"ci_push_repository_for_job_token_allowed", "ci_restrict_pipeline_cancellation_role", "ci_separated_caches",
			"ci_skip_branch_pipelines_for_mrs", "compliance_frameworks", "container_expiration_policy",
			"container_registry_access_level", "container_registry_enabled", "container_registry_image_prefix",
			"creator_id", "custom_attributes", "description_html", "duo_code_review_decisions_enabled",
			"duo_code_review_default_level", "duo_code_review_level_allowed",
			"duo_dependency_bump_breaking_changes_enabled", "duo_foundational_flows_enabled", "duo_remote_flows_enabled",
			"duo_sast_fp_detection_enabled", "duo_scheduled_automations_enabled",
			"duo_sast_vr_workflow_enabled", "duo_secret_detection_fp_enabled", "emails_disabled", "emails_enabled",
			"empty_repo", "enforce_auth_checks_on_uploads", "environments_access_level",
			"external_authorization_classification_label", "feature_flags_access_level", "forked_from_project",
			"forking_access_level", "group_runners_enabled", "import_error", "import_status", "import_type", "import_url",
			"infrastructure_access_level", "issue_branch_template", "issues_access_level", "issues_enabled",
			"issues_template", "jobs_enabled", "keep_latest_artifact", "lfs_enabled", "marked_for_deletion_at",
			"marked_for_deletion_on", "max_artifacts_size", "max_pipelines_per_merge_train", "merge_commit_template",
			"merge_method", "merge_pipelines_enabled", "merge_request_title_regex", "merge_request_title_regex_description",
			"merge_requests_access_level", "merge_requests_enabled", "merge_requests_template", "merge_train_enforcement",
			"merge_trains_enabled", "merge_trains_skip_train_allowed", "mirror", "mirror_overwrites_diverged_branches",
			"mirror_trigger_builds", "mirror_user_id", "model_experiments_access_level", "model_registry_access_level",
			"monitor_access_level", "mr_default_target_self", "mr_default_title_template", "namespace",
			"only_allow_merge_if_all_discussions_are_resolved", "only_allow_merge_if_all_status_checks_passed",
			"only_allow_merge_if_pipeline_succeeds", "only_mirror_protected_branches", "open_issues_count", "owner",
			"package_registry_access_level", "packages_enabled", "pages_access_level",
			"pre_receive_secret_detection_enabled", "prevent_merge_without_jira_issue",
			"printing_merge_request_link_enabled", "protect_merge_request_pipelines", "public_jobs", "readme_url",
			"releases_access_level", "remove_source_branch_after_merge", "repository_access_level",
			"repository_object_format", "repository_storage", "request_access_enabled", "requirements_access_level",
			"requirements_enabled", "resolve_outdated_diff_discussions", "resource_group_default_process_mode",
			"restrict_user_defined_variables", "reviewer_assignment_strategy", "runner_token_expiration_interval",
			"runners_token", "secret_push_protection_enabled", "security_and_compliance_access_level",
			"security_and_compliance_enabled", "security_policy_pipeline_must_succeed", "service_desk_address",
			"service_desk_enabled", "shared_runners_enabled", "shared_with_groups", "show_diff_preview_in_email",
			"snippets_access_level", "snippets_enabled", "spp_repository_pipeline_access", "squash_commit_template",
			"squash_option", "statistics", "suggestion_commit_message", "tag_list", "updated_at",
			"warn_about_potentially_unwanted_characters", "web_based_commit_signing_enabled", "wiki_access_level",
			"wiki_enabled"),
		compactRow(projectDiscoveryPkg, "ResolveOutput", projectWithAccessEntity, reasonResolvedProject,
			"_links", "ai_governance_enabled", "allow_merge_on_skipped_pipeline", "allow_pipeline_trigger_approve_deployment", "analytics_access_level",
			"approvals_before_merge", "archived", "auto_cancel_pending_pipelines", "auto_devops_deploy_strategy",
			"auto_devops_enabled", "auto_duo_code_review_enabled", "autoclose_referenced_issues", "automatic_rebase_enabled",
			"avatar_url", "build_git_strategy", "build_timeout", "builds_access_level", "can_create_merge_request_in",
			"ci_allow_fork_pipelines_to_run_in_parent_project", "ci_config_path", "ci_default_git_depth",
			"ci_delete_pipelines_in_seconds", "ci_display_pipeline_variables", "ci_forward_deployment_enabled",
			"ci_forward_deployment_rollback_allowed", "ci_id_token_sub_claim_components", "ci_job_token_scope_enabled",
			"ci_pipeline_variables_minimum_override_role", "ci_push_repository_for_job_token_allowed",
			"ci_restrict_pipeline_cancellation_role", "ci_separated_caches", "ci_skip_branch_pipelines_for_mrs",
			"cicd_catalog_enabled", "compliance_frameworks", "container_expiration_policy", "container_registry_access_level",
			"container_registry_enabled", "container_registry_image_prefix", "created_at", "creator_id", "description_html",
			"duo_code_review_decisions_enabled", "duo_code_review_default_level", "duo_code_review_level_allowed",
			"duo_dependency_bump_breaking_changes_enabled",
			"duo_foundational_flows_enabled", "duo_remote_flows_enabled",
			"duo_sast_fp_detection_enabled", "duo_sast_vr_workflow_enabled", "duo_scheduled_automations_enabled",
			"duo_secret_detection_fp_enabled",
			"emails_disabled", "emails_enabled", "empty_repo", "enforce_auth_checks_on_uploads", "environments_access_level",
			"external_authorization_classification_label", "feature_flags_access_level", "forked_from_project",
			"forking_access_level", "forks_count", "group_runners_enabled", "import_error", "import_status", "import_type",
			"import_url", "infrastructure_access_level", "issue_branch_template", "issues_access_level", "issues_enabled",
			"issues_template", "jobs_enabled", "keep_latest_artifact", "last_activity_at", "lfs_enabled",
			"marked_for_deletion_at", "marked_for_deletion_on", "max_artifacts_size", "max_pipelines_per_merge_train",
			"merge_commit_template", "merge_method", "merge_pipelines_enabled", "merge_request_title_regex",
			"merge_request_title_regex_description", "merge_requests_access_level", "merge_requests_enabled",
			"merge_requests_template", "merge_train_enforcement", "merge_trains_enabled", "merge_trains_skip_train_allowed",
			"mirror", "mirror_overwrites_diverged_branches", "mirror_trigger_builds", "mirror_user_id",
			"model_experiments_access_level", "model_registry_access_level", "monitor_access_level", "mr_default_target_self",
			"mr_default_title_template", "name_with_namespace", "namespace", "only_allow_merge_if_all_discussions_are_resolved",
			"only_allow_merge_if_all_status_checks_passed", "only_allow_merge_if_pipeline_succeeds",
			"only_mirror_protected_branches", "open_issues_count", "owner", "package_registry_access_level", "packages_enabled",
			"pages_access_level", "permissions", "pre_receive_secret_detection_enabled", "prevent_merge_without_jira_issue",
			"printing_merge_request_link_enabled", "protect_merge_request_pipelines", "public_jobs", "readme_url",
			"releases_access_level", "remove_source_branch_after_merge", "repository_access_level", "repository_object_format",
			"repository_storage", "request_access_enabled", "requirements_access_level", "requirements_enabled",
			"resolve_outdated_diff_discussions", "resource_group_default_process_mode", "restrict_user_defined_variables",
			"reviewer_assignment_strategy", "runner_token_expiration_interval", "runners_token",
			"secret_push_protection_enabled", "security_and_compliance_access_level", "security_and_compliance_enabled",
			"security_policy_pipeline_must_succeed", "service_desk_address", "service_desk_enabled", "shared_runners_enabled",
			"shared_with_groups", "show_diff_preview_in_email", "snippets_access_level", "snippets_enabled",
			"spp_repository_pipeline_access", "squash_commit_template", "squash_option", "star_count", "statistics",
			"suggestion_commit_message", "tag_list", "topics", "updated_at", "warn_about_potentially_unwanted_characters",
			"web_based_commit_signing_enabled", "wiki_access_level", "wiki_enabled"),
		compactRow(searchPkg, "NoteOutput", noteEntity, reasonSearchNoteRow,
			"commands_changes", "commit_id", "confidential", "imported", "imported_from", "position", "project_id",
			"resolvable", "resolved", "resolved_at", "resolved_by", "suggestions", "type"),
		compactRow(searchPkg, "SnippetOutput", snippetEntity, reasonSearchSnippetRow,
			"files", "http_url_to_repo", "imported", "imported_from", "repository_storage", "ssh_url_to_repo"),
		compactRow(searchPkg, "UserOutput", userBasicEntity, reasonSearchUserRow, "locked", "public_email"),
	)
}

// The search rows: one row per hit, each leaving the rest of the object to
// the action that reads it. Each reason is one literal, as
// reasonCodeSearchGroupID is, so the mutation run finds no operator in them.
const (
	reasonSearchNoteRow    = "GET /projects/:id/(-/)search with scope notes presents API::Entities::Note (SCOPE_ENTITY in lib/api/search.rb). The row keeps what finds a note and says what it is on: the ID, the body it matched on, the author, the created and updated instants, the class, ID and IID of the object the note is on, whether it is a system note, and whether it is internal, which the Markdown also marks beside the type so a reader of the table alone does not repeat an internal note as public. confidential is that same value under its earlier name (lib/api/entities/note.rb exposes confidential? as both). The rest is the note's own read, issue.note_get, mr_review.note_get or snippet.note_get by the object it is on, or repository.commit_discussion_list for a note on a commit, which return the whole note: its type and position on a diff, its resolution, its suggestions, the quick actions it ran and its import provenance."
	reasonSearchSnippetRow = "GET /search with scope snippet_titles presents API::Entities::Snippet (SCOPE_ENTITY in lib/api/search.rb). The row keeps what finds a snippet and opens it: the ID, title, file name, description, visibility, author, web and raw URLs, project ID and the created and updated instants. The rest is snippet.get's, which returns the whole snippet: its files, its clone URLs, its import provenance and, for an administrator, its repository storage."
	reasonSearchUserRow    = "the users scope of GET /search and of the group and project search routes presents API::Entities::UserBasic (SCOPE_ENTITY in lib/api/search.rb). The row keeps what finds a user and names them in every other action: the ID, username, name, state, avatar and web URL. Whether the account is locked and its public email are user.get's, which returns the whole user."
)

// reasonResolvedProject answers what the project a git remote resolves to
// leaves to project.get.
const reasonResolvedProject = "discovering the project behind a git remote reads GET /projects/:id, which presents " +
	"Entities::Projects::WithAccessAndCatalogSetting, the whole project with the caller's permissions (lib/api/projects.rb). " +
	"The result keeps what a caller needs to name the project in every other action and to fetch or push to it: the ID, " +
	"name and paths, the web and clone URLs, the default branch, description and visibility, beside the path it read off the " +
	"remote. It is a resolution rather than a read of the project, which is the class the package-grain report sets apart " +
	"as calls that only resolve an object, and the rest is project.get's, which returns the whole project with its settings, " +
	"counts, links and permissions."

// covers reports whether this declaration accounts for one finding: a
// declaration naming no type answers the package's findings at both grains,
// and one naming a type answers that type's, and, when it names one field,
// the package grain's finding on that field (see [sentDeclaration.Type]).
// Either answers a nested finding only when it names the property the finding
// sits under, and a package-grain finding only when it names none (see
// [sentDeclaration.Under]): one naming no property answers the top level
// alone, and one naming a property and no type answers every nested type
// found under that property.
func (d sentDeclaration) covers(finding UnsurfacedField) bool {
	if d.Package != finding.Package || d.Entity != finding.Entity || d.Under != finding.Under {
		return false
	}
	if d.Field != declaredSegment && d.Field != finding.Field {
		return false
	}
	// A chain of ifs rather than a tagless switch: Go's coverage records no
	// block for a case expression, so mutation testing reads every mutant of
	// one as never reached.
	if d.Type == "" {
		return true
	}
	if finding.Grain == grainType {
		return d.Type == finding.Type
	}
	return d.Field != declaredSegment
}

// key names one declaration in a report, which is how a stale one is reported.
// The type is part of the name so that two declarations differing only in it
// are two names, and a stale one says which type it stopped describing; the
// property a nested declaration is about is written after the field, as the
// object the field is read in.
func (d sentDeclaration) key() string {
	key := d.Package + "." + d.Entity + "." + d.Field
	if d.Type != "" {
		key = d.Package + "." + d.Type + "." + d.Entity + "." + d.Field
	}
	if d.Under != "" {
		key += underSuffix + d.Under
	}
	return key
}

// underSuffix joins a nested declaration's key to the property it is about.
const underSuffix = " under "

// classifySentFindings attaches the declaration that accounts for each
// finding at either grain and at either level of the type grain, and names the
// declarations that accounted for none. They are classified together because
// one declaration can only be stale once, for the reason
// [classifyShapeFindings] records.
func classifySentFindings(declarations []sentDeclaration, byPackage, byType, nested []UnsurfacedField) (classifiedPackage, classifiedType, classifiedNested []UnsurfacedField, unused []string) {
	used := map[string]bool{}
	classifiedPackage = classifySent(declarations, byPackage, used)
	classifiedType = classifySent(declarations, byType, used)
	classifiedNested = classifySent(declarations, nested, used)

	// Left nil rather than empty when nothing is stale, for the reason
	// [classifyShapeFindings] records.
	for _, declaration := range declarations {
		if !used[declaration.key()] {
			unused = append(unused, declaration.key())
		}
	}
	sort.Strings(unused)
	return classifiedPackage, classifiedType, classifiedNested, unused
}

// classifySent annotates one list of findings, recording in used the
// declarations that accounted for something. An empty list comes back nil
// rather than empty, so that "no finding" stays "no finding".
func classifySent(declarations []sentDeclaration, found []UnsurfacedField, used map[string]bool) []UnsurfacedField {
	var classified []UnsurfacedField
	for _, finding := range found {
		if declaration, ok := coveringDeclaration(declarations, finding); ok {
			finding.Category, finding.Reason = declaration.Category, declaration.Reason
			used[declaration.key()] = true
		}
		classified = append(classified, finding)
	}
	return classified
}

// coveringDeclaration is the declaration that answers a finding: the first in
// the table that covers it, which is the one rule both the classification and
// the evidence check below read, so the two can never disagree about which
// entry a finding was answered by.
func coveringDeclaration(declarations []sentDeclaration, finding UnsurfacedField) (sentDeclaration, bool) {
	for _, declaration := range declarations {
		if declaration.covers(finding) {
			return declaration, true
		}
	}
	return sentDeclaration{}, false
}

// requestKey names what one package was recorded sending to one operation, in
// the spelling a package-grain finding carries its operations in.
type requestKey struct {
	pkg       string
	operation string
}

// optionEvidence is what the two presenter-option categories that turn on a
// request parameter rest on, read from the same record and inventory the
// findings they answer came from: the parameters each route declares, and
// the names each package was recorded sending it.
//
// Staleness alone cannot hold these categories. A declaration is stale when
// it matches no finding, and both of these keep matching theirs after their
// evidence is gone: a package that starts sending the option and still does
// not publish the key leaves the finding exactly where it was, now answered by
// a reason that is false. So each is judged against its own evidence as well
// as against the findings.
type optionEvidence struct {
	conditions *conditionIndex
	index      *operationIndex
	sent       map[requestKey]map[string]bool
}

// newOptionEvidence indexes the inventory's query and body names by package
// and operation.
func newOptionEvidence(conditions *conditionIndex, index *operationIndex, requests []requestinventory.Row) optionEvidence {
	sent := map[requestKey]map[string]bool{}
	for _, request := range requests {
		key := requestKey{pkg: request.Package, operation: request.Method + " " + request.Path}
		names := sent[key]
		if names == nil {
			names = map[string]bool{}
			sent[key] = names
		}
		for _, name := range request.Query {
			names[name] = true
		}
		for _, name := range request.Body {
			names[name] = true
		}
	}
	return optionEvidence{conditions: conditions, index: index, sent: sent}
}

// contradictions names every option declaration whose evidence the record or
// the inventory refutes, each with what refutes it.
//
// Only a package-grain finding is judged, because only its operations are the
// inventory's own rows: a type-grain finding carries the collapsed spellings
// of the routes a client-go struct reaches, and no package was recorded
// sending those. That leaves one way for a declaration of
// [categoryOptionNeverRequested] to escape its evidence, answering type-grain
// findings alone, and that is refused too, since the request inventory is the
// whole of what the category claims.
//
// [categoryOptionNeverPassed] is held to the half of its evidence the record
// can read: none of the routes a finding names may declare the option as a
// parameter, since a route that does can be asked for the key. A field gated
// by a block or a hash condition names its option in a form this does not
// parse, and is passed over rather than guessed at.
func (e optionEvidence) contradictions(declarations []sentDeclaration, byPackage, byType []UnsurfacedField) []string {
	var found []string
	judged := map[string]bool{}
	for _, finding := range byPackage {
		declaration, ok := coveringDeclaration(declarations, finding)
		if !ok {
			continue
		}
		var problem string
		switch declaration.Category {
		case categoryOptionNeverRequested:
			judged[declaration.key()] = true
			problem = e.neverRequested(finding)
		case categoryOptionNeverPassed:
			problem = e.neverPassed(finding)
		}
		if problem != "" {
			found = append(found, declaration.key()+" is declared as "+declaration.Category+", and "+problem)
		}
	}
	for _, finding := range byType {
		declaration, ok := coveringDeclaration(declarations, finding)
		if !ok || declaration.Category != categoryOptionNeverRequested || judged[declaration.key()] {
			continue
		}
		judged[declaration.key()] = true
		found = append(found, declaration.key()+" is declared as "+declaration.Category+", and it answers type-grain findings alone: "+
			"their operations are not rows of the request inventory, which is the evidence the category rests on, so nothing can hold it to it")
	}
	sort.Strings(found)
	return slices.Compact(found)
}

// neverRequested judges one finding answered as an option this package never
// requests: the field is gated by a symbol condition, a route the finding
// names declares that option as a parameter, and the package was never
// recorded sending it to any of them. It returns what refutes the claim, or
// nothing when the evidence holds.
func (e optionEvidence) neverRequested(finding UnsurfacedField) string {
	option := e.conditions.presenterOption(finding.Entity, finding.Field)
	if option == "" {
		return "the record gates " + finding.Entity + "." + finding.Field + " by no symbol condition naming an option a request could send"
	}
	declared := false
	for _, operation := range finding.Operations {
		if e.sent[requestKey{pkg: finding.Package, operation: operation}][option] {
			return "the package sends " + option + " on " + operation + ", so the key is on a response it reads: publish the field and drop the declaration"
		}
		if e.declares(operation, option) {
			declared = true
		}
	}
	if !declared {
		return "no route the finding names declares " + option + " as a parameter, so no request can ask for the key: the category is " + categoryOptionNeverPassed
	}
	return ""
}

// neverPassed judges one finding answered as an option no endpoint passes, on
// the half of the claim the record can read: no route the finding names may
// declare the option as a parameter.
func (e optionEvidence) neverPassed(finding UnsurfacedField) string {
	option := e.conditions.presenterOption(finding.Entity, finding.Field)
	if option == "" {
		return ""
	}
	for _, operation := range finding.Operations {
		if e.declares(operation, option) {
			return operation + " declares " + option + " as a parameter, so a request can ask for the key: if this package never sends it the category is " +
				categoryOptionNeverRequested + ", and if it does the field belongs on the surface"
		}
	}
	return ""
}

// declares reports whether the route an operation reaches declares the named
// parameter. An operation the record holds no route for declares nothing.
func (e optionEvidence) declares(operation, param string) bool {
	method, path, _ := strings.Cut(operation, " ")
	route, _, _ := e.index.lookup(method, path)
	_, declared := route.Params[param]
	return declared
}
