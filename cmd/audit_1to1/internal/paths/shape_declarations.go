// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import (
	"slices"
	"sort"
)

// shapeDeclaration records why an output field GitLab's own OpenAPI document
// does not list for the operations its type models is published anyway.
//
// It is the same shape [endpointDeclaration] and [silentOwnerDeclaration] have,
// and it exists for the same reason. The oracle behind the type-grain join is
// generated from GitLab's own code and is nonetheless incomplete: a Grape
// endpoint that renders a plain hash rather than an entity has no response
// schema worth the name, and the document then describes something other than
// what the endpoint sends. A finding produced that way is real about the record
// and false about this server, and the only honest thing to do with it is to
// write down which it is, with the evidence, where the next reader can disagree.
//
// Every entry cites what settles it: GitLab's own documentation page printing
// the response, the handler in GitLab's source that presents it, or the code
// in this repository that fills the field.
type shapeDeclaration struct {
	// Package owns the type, repository relative, spelled the way
	// [publishedType.Package] spells it.
	Package string
	// Type is the Go type publishing the field.
	Type string
	// Under names the response property a nested type sits under, for a
	// declaration answering a nested finding, and is empty for one about a
	// top-level type. It must agree with the finding's, so that a declaration
	// about the user under one property never answers the same user under
	// another, where GitLab may render a different entity.
	Under string
	// Field is the json tag. A "*" covers every field of the type, which is
	// right when the record describes a different response entirely rather than
	// an incomplete version of the same one.
	Field string
	// Category says what kind of absence this is.
	Category string
	// Reason says why, in the words a reviewer needs to judge whether it still
	// holds.
	Reason string
}

// Shape declaration categories.
const (
	// categoryRecordSilent is a response GitLab's generated document does not
	// model, because the endpoint renders a bare hash instead of a Grape entity
	// and the generator has no entity to read. The document then carries some
	// other response for the operation, or none of the right shape.
	categoryRecordSilent = "record-does-not-model-the-response"
	// categoryServerShape is a name this server publishes for values GitLab
	// sends under names of its own, so no entity carries the name and the field
	// is not a phantom: the values under it are what the endpoint sent.
	categoryServerShape = "this-server-shapes-what-gitlab-sends-flat"
	// categoryAnnotationNotPresented is a route whose desc annotates one
	// entity while its handler presents another. The record takes the entity
	// of a route from the annotation, because that is what a route says about
	// itself before a request is served, so the join holds the type against
	// the annotated entity and reports every key the presented one adds. The
	// presented entity is in the record too; only the route's pointer to it is
	// wrong, and the evidence is the handler's own `present` call.
	categoryAnnotationNotPresented = "route-annotation-names-another-entity-than-the-handler-presents"
	// categoryServerDerived is a field this server computes from what GitLab
	// sends rather than a key any route of the type sends, so no entity can
	// carry it. The evidence is the code here that fills it.
	categoryServerDerived = "this-server-derives-the-value-from-what-gitlab-sends"
	// categorySharedTypeFilledElsewhere is a field of a type this package
	// shares with another package whose routes fill it, while no route of this
	// package ever sends the key. The type is shared because both packages
	// decode one client-go struct, and the field is tagged omitempty, so it is
	// absent from every response this package serves rather than published
	// empty. The evidence is the alias that shares the type, the route that
	// never sends the key, and the input that no longer offers a way to ask
	// for it; a package whose input still offered one would be a finding.
	categorySharedTypeFilledElsewhere = "shared-type-field-only-another-package-fills"
	// categoryGraphQLFilled is a field of a type a package fills from GitLab's
	// GraphQL API on most of its actions and from one REST route on another, so
	// the REST route's entity carries no key of that name while the GraphQL
	// field the package reads does. The field is tagged omitempty and the REST
	// converter leaves it unset, so it is absent from every answer the REST
	// route produces rather than published empty. The evidence is the GraphQL
	// converter that fills it and the REST converter that does not.
	categoryGraphQLFilled = "type-shared-with-a-graphql-route-of-the-package-that-fills-it"
)

// reasonLabelDetailsRekeyed answers label_details on the two types whose list
// routes take with_labels_details and pass it to the presenter.
const reasonLabelDetailsRekeyed = "GitLab sends no key of this name. With with_labels_details the list routes pass the option " +
	"to the presenter (lib/api/issues.rb for the three issue lists, serializer_options_for in lib/api/merge_requests.rb for " +
	"the three merge request lists), and IssueBasic and MergeRequestBasic then render `labels` as label objects rather " +
	"than titles. client-go's Issue.UnmarshalJSON and MergeRequest.UnmarshalJSON move those objects into label_details and " +
	"put the titles back in labels, and this type publishes what client-go decoded under client-go's name. Every list " +
	"input of the type offers with_labels_details, and without it the key is absent."

// reasonEventTargetURL answers target_url on the two event types. The
// contribution event type is the one internal/tools/users publishes too, as an
// alias, so this one declaration answers both listings.
const reasonEventTargetURL = "no events route sends it: lib/api/entities/event.rb exposes target_type and target_iid and no " +
	"URL for the target. EnrichContributionEventURLs and enrichProjectEventURLs in internal/tools/events build it through " +
	"toolutil.BuildTargetURL from those two keys and the web_url GET /projects/:id answers with for the event's project, " +
	"so it is a link this server adds to what the event names, and it is empty for a target type the builder has no " +
	"path segment for. A user's contribution events (internal/tools/users) are linked by EnrichContributionEventURLs as well."

// reasonDeploymentLabelDetails answers label_details on the deployment merge
// request type.
const reasonDeploymentLabelDetails = "deploymentmergerequests.Output is toolutil.MergeRequestOutput, the type the merge " +
	"request lists fill too. lib/api/deployments.rb presents GET /projects/:id/deployments/:deployment_id/merge_requests " +
	"`with: Entities::MergeRequestBasic, current_user: current_user` and never passes with_labels_details, so " +
	"lib/api/entities/merge_request_basic.rb renders labels as titles, client-go's MergeRequest.UnmarshalJSON has no " +
	"label objects to move into label_details, and the omitempty field is absent from every row. The input no longer " +
	"offers with_labels_details, which the route declares and never reads."

// declaredShapeFields holds every published field the type-grain join reports
// that GitLab does send, each with the reason the record does not say so.
//
// The bar for adding an entry is the bar the entries below met: GitLab's own
// documentation page printing the response body that carries the field, or
// GitLab's own handler presenting the entity that exposes it, or, for a field
// this server fills itself, the code that fills it. A finding that only looks
// wrong is not one of these.
var declaredShapeFields = slices.Concat([]shapeDeclaration{
	{
		Package:  toolsDir + "/invites",
		Type:     "InviteResultOutput",
		Field:    declaredSegment,
		Category: categoryRecordSilent,
		Reason: "invitations.md prints the whole response of the add-a-member POST: `{\"status\": \"success\"}` " +
			"when every invitation was sent, a `status`/`message` pair naming each address that failed, and a " +
			"`queued_users` map on an instance with member promotion management enabled. GitLab's generated " +
			"document carries the pending-invitation member object under that POST instead, which is what the " +
			"GET at the same path answers with, so every field of the real response reads as unpublished.",
	},
	{
		Package:  toolsDir + "/geo",
		Type:     "StatusOutput",
		Field:    "replicables",
		Category: categoryServerShape,
		Reason: "API::Entities::GeoSiteStatus renders the same thirteen metrics for every replicator class and " +
			"flattens them into key names, so `lfs_objects_synced_count` and 570 siblings are one matrix. They are " +
			"published here as a map keyed by replicable, `replicables.lfs_objects.synced_count`, which absorbs the " +
			"replicables GitLab enables each release instead of needing 600 named fields regenerated. The values are " +
			"GitLab's own, read off the captured response.",
	},
	{
		Package:  toolsDir + "/geo",
		Type:     "StatusOutput",
		Field:    "additional_fields",
		Category: categoryServerShape,
		Reason: "the residue of the same decomposition: a key of the status answer that is neither a matrix cell " +
			"nor a field this type publishes under GitLab's own name is kept here rather than dropped, so a field " +
			"GitLab adds to the entity reaches the caller before this code knows its name. Empty against every " +
			"key the record carries today.",
	},

	// label_details on the two types whose lists pass with_labels_details to
	// the presenter, and on the deployment merge request list, which shares
	// the merge request type and never sends the key.
	{Package: issuesPkg, Type: "Output", Field: "label_details", Category: categoryServerShape, Reason: reasonLabelDetailsRekeyed},
	{Package: mergeRequestsPkg, Type: "Output", Field: "label_details", Category: categoryServerShape, Reason: reasonLabelDetailsRekeyed},
	{Package: toolsDir + "/deploymentmergerequests", Type: "Output", Field: "label_details", Category: categorySharedTypeFilledElsewhere, Reason: reasonDeploymentLabelDetails},

	// The link this server builds to what an event names.
	{Package: toolsDir + "/events", Type: "ContributionEventOutput", Field: "target_url", Category: categoryServerDerived, Reason: reasonEventTargetURL},
	{Package: toolsDir + "/events", Type: "ProjectEventOutput", Field: "target_url", Category: categoryServerDerived, Reason: reasonEventTargetURL},
	{Package: toolsDir + "/users", Type: "ContributionEventOutput", Field: "target_url", Category: categoryServerDerived, Reason: reasonEventTargetURL},

	// Values this server echoes or derives rather than reads off a key.
	{Package: groupAnalyticsPkg, Type: "IssuesCountOutput", Field: "group_path", Category: categoryServerDerived, Reason: reasonAnalyticsGroupPath},
	{Package: groupAnalyticsPkg, Type: "MRCountOutput", Field: "group_path", Category: categoryServerDerived, Reason: reasonAnalyticsGroupPath},
	{Package: groupAnalyticsPkg, Type: "MembersCountOutput", Field: "group_path", Category: categoryServerDerived, Reason: reasonAnalyticsGroupPath},
	{
		Package: projectDiscoveryPkg, Type: "ResolveOutput", Field: "extracted_path", Category: categoryServerDerived,
		Reason: "the path this server reads off the git remote the caller passed, which is what it asks GET /projects/:id for; " +
			"no route sends it, and it is published so a caller can see which part of the remote was taken as the project.",
	},
	{
		Package: mergeRequestsPkg, Type: "ApproveOutput", Field: "approved_by_count", Category: categoryServerDerived,
		Reason: "the length of the approved_by list lib/api/entities/merge_request_approvals.rb sends, which this server counts; " +
			"no route sends a count.",
	},

	// Objects GitLab nests that this server publishes one level up.
	{Package: toolsDir + "/wikis", Type: "AttachmentOutput", Field: "url", Category: categoryServerShape, Reason: reasonWikiAttachmentLink},
	{Package: toolsDir + "/wikis", Type: "AttachmentOutput", Field: "markdown", Category: categoryServerShape, Reason: reasonWikiAttachmentLink},
	{Package: toolsDir + "/projectimportexport", Type: "ExportStatusOutput", Field: "api_url", Category: categoryServerShape, Reason: reasonExportStatusLinks},
	{Package: toolsDir + "/projectimportexport", Type: "ExportStatusOutput", Field: "web_url", Category: categoryServerShape, Reason: reasonExportStatusLinks},
	{Package: mergeRequestsPkg, Type: "CreateTodoOutput", Field: "project_name", Category: categoryServerShape, Reason: reasonTodoFlattened},
	{Package: mergeRequestsPkg, Type: "CreateTodoOutput", Field: "target_title", Category: categoryServerShape, Reason: reasonTodoFlattened},
	{Package: issuesPkg, Type: "TodoOutput", Field: "target_title", Category: categoryServerShape, Reason: reasonTodoFlattened},
	{Package: mergeRequestsPkg, Type: "ReviewerOutput", Field: "id", Category: categoryServerShape, Reason: reasonReviewerFlattened},
	{Package: mergeRequestsPkg, Type: "ReviewerOutput", Field: "username", Category: categoryServerShape, Reason: reasonReviewerFlattened},
	{Package: mergeRequestsPkg, Type: "ReviewerOutput", Field: "name", Category: categoryServerShape, Reason: reasonReviewerFlattened},
	{Package: mergeRequestsPkg, Type: "ReviewerOutput", Field: "avatar_url", Category: categoryServerShape, Reason: reasonReviewerFlattened},
	{Package: mergeRequestsPkg, Type: "ReviewerOutput", Field: "web_url", Category: categoryServerShape, Reason: reasonReviewerFlattened},
	{Package: mergeRequestsPkg, Type: "ReviewerOutput", Field: "locked", Category: categoryServerShape, Reason: reasonReviewerFlattened},
	{Package: mergeRequestsPkg, Type: "ReviewerOutput", Field: "public_email", Category: categoryServerShape, Reason: reasonReviewerFlattened},
	{Package: mergeRequestsPkg, Type: "ReviewerOutput", Field: "review_state", Category: categoryServerShape, Reason: reasonReviewerFlattened},

	// The keys a tag's signature merges in from the signature's own entity.
	{Package: toolsDir + "/tags", Type: "SignatureOutput", Field: "verification_status", Category: categoryRecordSilent, Reason: reasonTagSignatureMerged},
	{Package: toolsDir + "/tags", Type: "SignatureOutput", Field: "x509_certificate", Category: categoryRecordSilent, Reason: reasonTagSignatureMerged},

	// The two project-only keys of the label type the group labels share.
	{Package: toolsDir + "/grouplabels", Type: "Output", Field: "priority", Category: categorySharedTypeFilledElsewhere, Reason: reasonGroupLabelProjectKeys},
	{Package: toolsDir + "/grouplabels", Type: "Output", Field: "is_project_label", Category: categorySharedTypeFilledElsewhere, Reason: reasonGroupLabelProjectKeys},

	// A job's project, which GitLab renders with a block rather than an entity.
	{Package: toolsDir + "/jobs", Type: "ProjectObject", Under: "project", Field: "ci_job_token_scope_enabled", Category: categoryRecordSilent, Reason: reasonJobProjectBlock},

	// The two keys of a member write GitLab answers without the member.
	{Package: toolsDir + "/members", Type: "WriteOutput", Field: "status", Category: categoryRecordSilent, Reason: reasonMemberWriteWithoutMember},
	{Package: toolsDir + "/members", Type: "WriteOutput", Field: "queued_users", Category: categoryRecordSilent, Reason: reasonMemberWriteWithoutMember},

	// The two keys a thread note carries on the answer to a commands-only write.
	{Package: toolsDir + "/commitdiscussions", Type: threadNoteType, Under: "notes", Field: "quick_actions_status", Category: categoryServerDerived, Reason: reasonNoteCommandsStatus},
	{Package: toolsDir + "/commitdiscussions", Type: threadNoteType, Under: "notes", Field: "deleted_note_id", Category: categoryServerDerived, Reason: reasonNoteCommandsDeleted},
	{Package: toolsDir + "/issuediscussions", Type: threadNoteType, Under: "notes", Field: "quick_actions_status", Category: categoryServerDerived, Reason: reasonNoteCommandsStatus},
	{Package: toolsDir + "/issuediscussions", Type: threadNoteType, Under: "notes", Field: "deleted_note_id", Category: categoryServerDerived, Reason: reasonNoteCommandsDeleted},
	{Package: toolsDir + "/mrdiscussions", Type: threadNoteType, Under: "notes", Field: "quick_actions_status", Category: categoryServerDerived, Reason: reasonNoteCommandsStatus},
	{Package: toolsDir + "/mrdiscussions", Type: threadNoteType, Under: "notes", Field: "deleted_note_id", Category: categoryServerDerived, Reason: reasonNoteCommandsDeleted},
	{Package: toolsDir + "/snippetdiscussions", Type: threadNoteType, Under: "notes", Field: "quick_actions_status", Category: categorySharedTypeFilledElsewhere, Reason: reasonNoQuickActionsOnNoteable},
	{Package: toolsDir + "/snippetdiscussions", Type: threadNoteType, Under: "notes", Field: "deleted_note_id", Category: categorySharedTypeFilledElsewhere, Reason: reasonNoQuickActionsOnNoteable},

	// The keys of an epic note that only the work item GraphQL API fills.
	{Package: epicDiscussionsPkg, Type: "NoteOutput", Under: "notes", Field: "gid", Category: categoryGraphQLFilled, Reason: reasonEpicNoteGraphQL},
	{Package: epicDiscussionsPkg, Type: "NoteOutput", Under: "notes", Field: "resource_event", Category: categoryGraphQLFilled, Reason: reasonEpicNoteGraphQL},
	{Package: epicDiscussionsPkg, Type: "NoteOutput", Under: "notes", Field: "external_author", Category: categoryGraphQLFilled, Reason: reasonEpicNoteGraphQL},
	{Package: epicDiscussionsPkg, Type: "NoteOutput", Under: "notes", Field: "last_edited_at", Category: categoryGraphQLFilled, Reason: reasonEpicNoteGraphQL},
	{Package: epicDiscussionsPkg, Type: "NoteOutput", Under: "notes", Field: "last_edited_by", Category: categoryGraphQLFilled, Reason: reasonEpicNoteGraphQL},
	{Package: epicDiscussionsPkg, Type: "NoteOutput", Under: "notes", Field: "url", Category: categoryGraphQLFilled, Reason: reasonEpicNoteGraphQL},
	{Package: epicDiscussionsPkg, Type: "NoteOutput", Under: "notes", Field: "quick_actions_status", Category: categoryGraphQLFilled, Reason: reasonEpicNoteGraphQL},
}, declaredNoteCommandKeys(), declaredOwnShapeKeys())

// reasonJobProjectBlock answers the one key of a job's project.
const reasonJobProjectBlock = "lib/api/entities/ci/job_basic.rb renders the project with a block, " +
	"`expose :project do expose :ci_job_token_scope_enabled ... end`, which sends that one key from " +
	"job.project.ci_outbound_job_token_scope_enabled?. A block names no entity, so the record describes the " +
	"project key with no properties and the key the block sends reads as one no response carries."

// threadNoteType is the thread note type the four discussion packages share.
const threadNoteType = "toolutil.DiscussionThreadNoteOutput"

// reasonNoteCommandsStatus answers the quick action status on a thread note.
const reasonNoteCommandsStatus = "lib/api/helpers/notes_helpers.rb process_note_creation_result answers a reply " +
	"or an edit whose body held only quick actions with 202 and API::Entities::NoteCommands, which sends " +
	"commands_changes and summary and no note. toolutil.CapturedNoteWrite and CapturedNoteEdit " +
	"(internal/toolutil/note_capture.go) read that answer and build quick_actions_status from summary, so " +
	"the key is this server's name for what GitLab sent; it is omitted on every answer that is a note."

// reasonNoteCommandsDeleted answers the deleted note id on a thread note.
const reasonNoteCommandsDeleted = "GitLab deletes the note an edit was given when the new body holds only " +
	"quick actions, and answers with API::Entities::NoteCommands, which carries no id. " +
	"toolutil.CapturedNoteEdit (internal/toolutil/note_capture.go) publishes the id of the note the caller " +
	"edited as deleted_note_id beside quick_actions_status, so the value is the caller's own, and the key " +
	"is omitted on every other answer."

// epicDiscussionsPkg is the package of the epic thread outputs.
const epicDiscussionsPkg = toolsDir + "/epicdiscussions"

// reasonEpicNoteGraphQL answers the epic note keys the REST route never fills.
const reasonEpicNoteGraphQL = "epicdiscussions.NoteOutput is the note every action of the package answers " +
	"with. All of them read the work item GraphQL API (nodeToNoteOutput and mutationToNoteOutput in " +
	"epic_discussions.go fill these keys from the Note type's id, as gid and as the resource_event " +
	"toolutil.NoteIDFromGID reads off it, from externalAuthor, lastEditedAt, lastEditedBy and url, and from a " +
	"mutation's quick actions status) except the thread " +
	"resolution, which only PUT /groups/:id/epics/:epic_id/discussions/:discussion_id offers. Its notes are " +
	"rendered with API::Entities::Note, which has no such keys, and noteOutputFromREST in resolve.go leaves " +
	"them unset, so they are omitted from that answer rather than published empty."

// mrApprovalsPkg is the package of the approvals outputs, spelled once
// because the sent table declares two of its types.
const mrApprovalsPkg = toolsDir + "/mrapprovals"

// reasonApprovalStateEmbedded answers the Enterprise approval state keys held
// against the approve output, which publishes them through an embed the type
// grain cannot read.
//
// It is one literal rather than a concatenation, as is
// [reasonApprovalGroupSDKRoute], because gremlins mutates the operator of a
// constant expression and no test can execute a constant to catch it.
const reasonApprovalStateEmbedded = "From 19.6 the record describes POST /projects/:id/merge_requests/:merge_request_iid/approve with an Entities::MergeRequestApprovals that carries the Enterprise approval state (ee/lib/api/entities/approval_state.rb), so the keys the approve answers on an Enterprise instance are read as keys the response carries. mergerequests.ApproveOutput publishes every one of them by embedding mrapprovals.EnterpriseApprovalState, the type mrapprovals.ConfigOutput embeds for the approvals GET, read off the captured answer and absent from a Community Edition one; the type grain reads no embed of another package's type, so the embedded keys read as left out."

// reasonAnalyticsGroupPath answers group_path on the three group counts.
const reasonAnalyticsGroupPath = "the group_path the caller passed, echoed so the count says which group it counts: the " +
	"analytics routes (ee/lib/api/analytics/group_activity_analytics.rb) answer with the count alone."

// groupAnalyticsPkg is the package of those three counts, spelled once because
// each of them is declared on its own.
const groupAnalyticsPkg = toolsDir + "/groupanalytics"

// reasonWikiAttachmentLink answers the two keys of an uploaded wiki attachment's link.
const reasonWikiAttachmentLink = "lib/api/entities/wiki_attachment.rb sends url and markdown inside link " +
	"(`expose :link do expose :file_path, as: :url; expose :markdown end`), and wikis.AttachmentOutput publishes them one " +
	"level up beside file_name, file_path and branch. The values are GitLab's own."

// reasonExportStatusLinks answers the two download links of a finished export.
const reasonExportStatusLinks = "lib/api/entities/project_export_status.rb sends api_url and web_url inside _links once the " +
	"export has finished, and projectimportexport.ExportStatusOutput publishes them one level up. The values are GitLab's own."

// reasonTodoFlattened answers the target and project names a to-do publishes.
const reasonTodoFlattened = "lib/api/entities/todo.rb sends the target and the project as objects, and the to-do published " +
	"here carries the target's title and the project's name one level up, beside the target's URL. The values are GitLab's own."

// reasonReviewerFlattened answers the reviewer's keys.
const reasonReviewerFlattened = "GET /projects/:id/merge_requests/:merge_request_iid/reviewers presents " +
	"Entities::MergeRequestReviewer, the reviewer under user beside state and created_at. mergerequests.ReviewerOutput " +
	"publishes the user's keys one level up and the reviewer's state as review_state, since the user has a state of its own. " +
	"The values are GitLab's own."

// reasonTagSignatureMerged answers the keys a tag's signature merges in.
const reasonTagSignatureMerged = "lib/api/entities/tag_signature.rb exposes signature_type and then the signature through a " +
	"`merge: true` block that presents X509Signature (verification_status and x509_certificate) into the same object. The " +
	"record reads a merged block as no key of its own, so the keys the block contributes are missing from it; " +
	"doc/api/tags.md lists both among the response attributes of the X.509 signature endpoint."

// reasonMemberWriteWithoutMember answers the two keys a member write has
// beside the member.
const reasonMemberWriteWithoutMember = "POST /projects/:id/members declares Entities::Member and answers a call that names " +
	"several users with the hash Members::CreateService returns (lib/api/members.rb): a `status`, with a `queued_users` map " +
	"beside it when an administrator has to approve the role (ee/app/services/ee/members/create_service.rb), which is the " +
	"answer doc/api/project_members.md prints. One queued user is a 202 whose `message` holds that same map " +
	"on the POST and on the PUT (ee/lib/ee/api/helpers/members_helpers.rb), which ReadWriteAnswer in " +
	"internal/tools/members publishes under `queued_users` too, with the status GitLab leaves out. The record keeps the " +
	"declared entity alone, so neither key is in it."

// reasonGroupLabelProjectKeys answers the two project-only keys on the group
// label type.
const reasonGroupLabelProjectKeys = "grouplabels.Output is labeldata.Output, the type the project labels fill too. " +
	"lib/api/entities/project_label.rb adds priority and is_project_label to Entities::Label, and Entities::GroupLabel " +
	"(lib/api/entities/group_label.rb) is Entities::Label with nothing added, so no group label route sends either key. " +
	"labeldata.GroupOutput leaves both unset and both are omitted when unset, so they are absent from every group label."

// declaredShapeField finds the declaration covering one finding.
func declaredShapeField(finding UnpublishedField) (shapeDeclaration, bool) {
	for _, declaration := range declaredShapeFields {
		if declaration.covers(finding) {
			return declaration, true
		}
	}
	return shapeDeclaration{}, false
}

// covers reports whether this declaration accounts for one finding.
func (d shapeDeclaration) covers(finding UnpublishedField) bool {
	return d.Package == finding.Package &&
		d.Type == finding.Type &&
		d.Under == finding.Under &&
		(d.Field == declaredSegment || d.Field == finding.Field)
}

// key names one declaration in a report, which is how a stale one is reported,
// with the property a nested declaration is about written after the field.
func (d shapeDeclaration) key() string {
	key := d.Package + "." + d.Type + "." + d.Field
	if d.Under != "" {
		key += underSuffix + d.Under
	}
	return key
}

// classifyShapeFindings attaches the declaration that accounts for each finding
// at either level, and names the declarations that accounted for none.
//
// The two levels are classified together because one declaration can only be
// stale once: a table walked twice would report a declaration that matched a
// nested finding as unused by the top-level pass.
//
// A declaration that stops matching is a finding of its own, on the same terms
// as every other declaration table here: the field was removed, renamed, or the
// record grew the response it was missing, and in each case the excuse now
// outlives the thing it excused.
func classifyShapeFindings(topLevel, nested []UnpublishedField) (classifiedTop, classifiedNested []UnpublishedField, unused []string) {
	used := map[string]bool{}
	classifiedTop = classifyAgainstDeclarations(topLevel, used)
	classifiedNested = classifyAgainstDeclarations(nested, used)

	// Left nil rather than empty when nothing is stale: a check that reports no
	// stale declaration and one that has none to report are the same statement,
	// and the nil is what a comparison against a zero value reads as.
	for _, declaration := range declaredShapeFields {
		if !used[declaration.key()] {
			unused = append(unused, declaration.key())
		}
	}
	sort.Strings(unused)
	return classifiedTop, classifiedNested, unused
}

// classifyAgainstDeclarations annotates one list of findings, recording in used
// the declarations that accounted for something.
//
// An empty list comes back nil rather than empty, so annotating findings that
// are not there does not turn "no finding" into "a list of none".
func classifyAgainstDeclarations(found []UnpublishedField, used map[string]bool) []UnpublishedField {
	var classified []UnpublishedField
	for _, finding := range found {
		if declaration, ok := declaredShapeField(finding); ok {
			finding.Category = declaration.Category
			finding.Reason = declaration.Reason
			used[declaration.key()] = true
		}
		classified = append(classified, finding)
	}
	return classified
}
