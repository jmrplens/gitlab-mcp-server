// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// The answers to what the schema offers at an object a client-go decoder
// reads and no document of its service selects: the one-time triage of
// issue 1022, against client-go v3.15.0 and the 19.5.0-pre pin, and the four
// work item widgets the 19.6.0-pre pin added to it.

package main

import "slices"

// jointMergeRequest names the merge request the client-go commits these
// tables cite were prepared for, and where those commits stand since it was
// closed: each goes out again in a small merge request on its topic.
const jointMergeRequest = "gitlab-org/api/client-go!3063 (closed unmerged on 2026-10-21; its commits go out again " +
	"as small merge requests)"

// The client-go services whose findings these tables answer.
var (
	achievementsService       = sdkService("Achievements")
	artifactCentralService    = sdkService("ArtifactCentral")
	mergeRequestsService      = sdkService("MergeRequests")
	pipelinesService          = sdkService("Pipelines")
	scanProfilesService       = sdkService("SecurityScanProfiles")
	securityAttributesService = sdkService("SecurityAttributes")
	securityCategoriesService = sdkService("SecurityCategories")
	terraformService          = sdkService("TerraformStates")
	savedViewsService         = sdkService("WorkItemSavedViews")
	workItemsService          = sdkService("WorkItems")
)

// sdkReference is why an object a client-go document names by a field or
// two is not answered with the rest of what GitLab offers on it.
func sdkReference(object, how, surface string) string {
	return "The object is a reference: client-go selects " + how + " to say which " + object + " the answer is " +
		"about, and its own fields are " + surface + ". Answering them under this service would be that surface a " +
		"second time, through a document nobody maintains against it."
}

// referenceObject declares the whole of an object a client-go document names
// only to say which one the answer is about, for the reason sdkReference gives.
func referenceObject(service, schemaType, object, how, surface string) sentDeclaration {
	return sentDeclaration{
		Package: service, SchemaType: schemaType, Field: declaredSegment, Category: categoryNotThisResponse,
		Reason: sdkReference(object, how, surface),
	}
}

// byItsID is how a client-go document that selects only an object's id names
// the object.
const byItsID = "its id"

// usersSurface is the surface a user object a client-go document names by
// the shared basic fragment is answered with.
const usersSurface = "the users surface, which gitlab_user publishes"

// recorded is a field this server would publish if client-go selected it, a
// gap in client-go that the declaration tracks until a bump closes it.
func recorded(what string) string {
	return "A client-go gap: " + what
}

// recordedField declares one field recorded upstream.
func recordedField(service, schemaType, field, what string) sentDeclaration {
	return sentDeclaration{Package: service, SchemaType: schemaType, Field: field, Category: categoryRecordedUpstream, Reason: recorded(what)}
}

// experimentField declares one field GitLab marks Status: Experiment.
func experimentField(service, schemaType, field, milestone, source string) sentDeclaration {
	return sentDeclaration{
		Package: service, SchemaType: schemaType, Field: field, Category: categoryExperiment,
		Reason: "GitLab marks the field an experiment (experiment: { milestone: '" + milestone + "' } in " + source + "), " +
			"which it may change or remove without notice, and GitLab refuses a whole document that names a field it " +
			"no longer has, so selecting it would stake every call of the service on the experiment.",
	}
}

// deprecatedField declares one field GitLab has deprecated.
func deprecatedField(service, schemaType, field, source, replacement string) sentDeclaration {
	return sentDeclaration{
		Package: service, SchemaType: schemaType, Field: field, Category: categoryDeprecated,
		Reason: "GitLab deprecates the field (deprecated: in " + source + ")" + replacement + ", so selecting it now " +
			"would select something GitLab is removing.",
	}
}

// workItemIncludedFeature declares a work item feature client-go's documents
// leave out and a read answers when its caller names it.
func workItemIncludedFeature(feature, what string) sentDeclaration {
	return sentDeclaration{
		Package: workItemsService, SchemaType: "WorkItemFeatures", Field: feature, Category: categorySeparateAction,
		Reason: "The widget is " + what + ", which client-go's documents leave out and most callers have no use for. " +
			"The work item read answers with it when its include names it, in a selection toolutil adds to " +
			"client-go's document.",
	}
}

// declaredSDKSent answers the fields the schema offers at an object a client-go
// decoder reads that no document of its service selects.
//
// Where a field is answered by name and its object also by the star, the named
// answer comes first: classification takes the first declaration that covers a
// finding, and the named one is the one that goes stale when client-go starts
// selecting the field.
func declaredSDKSent() []sentDeclaration {
	return slices.Concat(
		achievementsSDKSent(),
		artifactCentralSDKSent(),
		mergeRequestsSDKSent(),
		pipelinesSDKSent(),
		scanProfilesSDKSent(),
		securitySDKSent(),
		terraformSDKSent(),
		savedViewsSDKSent(),
		workItemsSDKSent(),
		workItemWidgetsSDKSent(),
	)
}

// achievementsSDKSent answers the achievements service, whose namespace and
// users client-go names by id alone until a client-go change adds what
// identifies them: commit 5 of gitlab-org/api/client-go!3063, closed
// unmerged, which goes out again in a small merge request.
func achievementsSDKSent() []sentDeclaration {
	declarations := []sentDeclaration{
		recordedField(achievementsService, "UserAchievement", "awardMessageHtml",
			"the rendered award message, which commit 5 of "+jointMergeRequest+" selects; the declaration goes "+
				"stale on the client-go bump that brings it, and achievements then publishes it."),
	}
	for _, field := range []string{"avatarUrl", "fullName", "fullPath", "name", "path", "webUrl"} {
		declarations = append(declarations, recordedField(achievementsService, "Namespace", field,
			"commit 5 of "+jointMergeRequest+" selects the achievement's namespace by its name, paths, "+
				"avatar and page beside its id; the declaration goes stale on the client-go bump that brings it, and "+
				"achievements then publishes the namespace beside namespace_id."))
	}
	return append(declarations,
		referenceObject(achievementsService, "Namespace", "namespace",
			"its id (and, from that client-go change, the identity fields named above)",
			"the group and project surface, which gitlab_group and gitlab_project publish"),
		referenceObject(achievementsService, "UserCore", "user",
			"the shared basic user fragment (id, username, name, state, avatar, page and "+
				"creation time; the award and revoke documents select the id until that client-go change)",
			usersSurface),
	)
}

// artifactCentralSDKSent answers the Artifact Central service, whose one
// document reads an organization's Artifact Central by its id, slug, status
// and creation time.
func artifactCentralSDKSent() []sentDeclaration {
	const leftOut = "GitLab serves it from the same release as the fields the document selects (19.7), so it could " +
		"join that document, and no client-go change is open for it."
	var declarations []sentDeclaration
	for _, field := range []string{"debianSigningKeys", "rpmSigningKeys", "statistics", "suspensionDate", "userPermissions"} {
		declarations = append(declarations, recordedField(artifactCentralService, "ArtifactCentral", field, leftOut))
	}
	return append(declarations,
		referenceObject(artifactCentralService, "Organization", "organization", byItsID,
			"the organizations surface, which the group.organization_ actions publish from REST"),
	)
}

// mergeRequestsSDKSent answers the merge request service, whose one document,
// the reviewer re-request mutation client-go v3.62.0 added, selects only the
// payload's errors.
func mergeRequestsSDKSent() []sentDeclaration {
	return []sentDeclaration{
		{
			Package: mergeRequestsService, SchemaType: "MergeRequestReviewerRereviewPayload", Field: "mergeRequest",
			Category: categoryRestated,
			Reason: "The whole MergeRequest the caller named by project_id and merge_request_iid, handed back by " +
				"Mutations::MergeRequests::ReviewerRereview beside the errors client-go reads. What the call answers " +
				"is whether the re-request ran, which the confirmation names; the merge request's own fields are the " +
				"merge request domain's surface, published by merge_request.get, and the reviewer's reset state by " +
				"merge_request.reviewers.",
		},
	}
}

// securitySDKSent answers the security attribute and category services, whose
// documents the eight mutations send since issue 1784, the category delete
// since client-go v3.61.0. They carried these four answers when the handlers
// sent documents of their own selecting the same fields.
func securitySDKSent() []sentDeclaration {
	return []sentDeclaration{
		{
			Package: securityAttributesService, SchemaType: "SecurityAttributeDestroyPayload", Field: "deletedAttributeGid",
			Category: categoryRestated,
			Reason: "The global id of the deleted attribute, which is the id the caller sent: " +
				"Mutations::Security::Attributes::Destroy finds the attribute by that argument and hands its id back " +
				"on success, and nil only beside the errors client-go reads. The confirmation already names the " +
				"attribute by that id.",
		},
		{
			Package: securityAttributesService, SchemaType: "SecurityAttributeProjectUpdatePayload", Field: "project",
			Category: categoryRestated,
			Reason: "The whole Project the caller named by project_id, handed back by " +
				"Mutations::Security::Attributes::ProjectUpdate on success. What the call answers is how many " +
				"attributes it added and removed, which is published; the project's own fields are the project " +
				"domain's surface, published by gitlab_project.",
		},
		{
			Package: securityAttributesService, SchemaType: "SecurityCategory", Field: "securityAttributes",
			Category: categoryNotThisResponse,
			Reason: "The category is selected so the caller knows which category the created or updated attribute " +
				"belongs to, and its attribute list is the category's own content: securitycategories publishes it " +
				"as security_attributes when a category is created or updated. Every attribute this call created " +
				"or updated is already in the response, and selecting the list would walk back from the category " +
				"to the attributes the response carries.",
		},
		{
			Package: securityCategoriesService, SchemaType: "SecurityAttribute", Field: "securityCategory",
			Category: categoryRestated,
			Reason: "Each attribute in a category's security_attributes belongs to that category, which is the " +
				"object the response is: SecurityAttribute.securityCategory walks from the child back to the parent " +
				"the same payload carries, so selecting it would publish the category a second time under each of " +
				"its attributes.",
		},
	}
}

// scanProfilesSDKSent answers the scan profile service, whose status
// document selects the profile's id, name and type and nothing else.
func scanProfilesSDKSent() []sentDeclaration {
	const inDefault = "the status document selects the status and the profile's id, name and type. GitLab has served " +
		"the field wherever it serves scanProfileStatuses (19.0), so it could join that document, and whether a " +
		"client-go merge request adds it is not yet decided."
	const optIn = "projectCount is new in GitLab 19.5 and triggerSettings names union members 19.4 added, and an " +
		"earlier GitLab refuses a document naming either, so a commit prepared for " + jointMergeRequest + " makes " +
		"both selectable through ListProjectScanProfileStatusesWithOptions and leaves the default document without " +
		"them; the declaration is reviewed on the client-go bump that brings the commit."
	declarations := make([]sentDeclaration, 0, 12)
	for _, field := range []string{"buildId", "consecutiveFailureCount", "consecutiveSuccessCount", "lastScanAt"} {
		declarations = append(declarations, recordedField(scanProfilesService, "ScanProfileProjectStatus", field, inDefault))
	}
	for _, field := range []string{"createdAt", "description", "gitlabRecommended", "updatedAt"} {
		declarations = append(declarations, recordedField(scanProfilesService, "ScanProfileType", field, inDefault))
	}
	for _, field := range []string{"projectCount", "triggerSettings"} {
		declarations = append(declarations, recordedField(scanProfilesService, "ScanProfileType", field, optIn))
	}
	return append(declarations,
		experimentField(scanProfilesService, "ScanProfileType", "projectCountInNamespace", "19.7",
			"ee/app/graphql/types/security/scan_profile_type.rb"),
		sentDeclaration{
			Package: scanProfilesService, SchemaType: "ScanProfileType", Field: "configuration", Category: categoryRestated,
			Reason: "A JSON object GitLab marks an experiment whose schema 'has not been decided yet' " +
				"(ee/app/graphql/types/security/scan_profile_type.rb): it is the effective configuration of the " +
				"sbom_ingested trigger alone, which triggerSettings carries typed, per trigger, as the configuration of " +
				"that trigger's setting.",
		},
		sentDeclaration{
			Package: scanProfilesService, SchemaType: "ScanProfileType", Field: "triggers", Category: categoryRestated,
			Reason: "The trigger types of the profile, which ScanProfileType resolves from the same scan_profile_triggers " +
				"triggerSettings reads (ee/app/graphql/types/security/scan_profile_type.rb), so each is the triggerType " +
				"of a trigger setting.",
		},
	)
}

// terraformSDKSent answers the Terraform state service, whose Get the delete
// sends to read the lock it refuses under. The two state reads send documents
// of their own, which select what these rows record.
func terraformSDKSent() []sentDeclaration {
	const inDefault = "GitLab has served it on every release that serves Terraform states over GraphQL, so it could " +
		"join the List and Get documents, and whether a client-go merge request adds it is not yet decided."
	return []sentDeclaration{
		recordedField(terraformService, "TerraformState", "versions",
			"a state's versions are new in GitLab 19.5, and a commit prepared for "+jointMergeRequest+" adds "+
				"ListVersions to page through them rather than selecting them in List and Get, which an earlier GitLab "+
				"would refuse."),
		recordedField(terraformService, "TerraformState", "permanentDeletionAt",
			"the field is new in GitLab 19.5 and marked an experiment, so a commit prepared for "+
				jointMergeRequest+" makes it selectable through ListWithOptions and GetWithOptions and leaves "+
				"List and Get without it, which an earlier GitLab would refuse."),
		recordedField(terraformService, "TerraformState", "lockedByUser", "who holds the state's lock: "+inDefault),
		experimentField(terraformService, "TerraformState", "protectionRuleExists", "19.0", "app/graphql/types/terraform/state_type.rb"),
		{
			Package: terraformService, SchemaType: "TerraformState", Field: "id", Category: categoryUnusedIdentifier,
			Reason: "The state's GraphQL ID. Every client-go Terraform state method and every action of this server " +
				"names a state by its project path and name, and nothing takes the ID.",
		},
		recordedField(terraformService, "TerraformStateVersion", "createdByUser", "who wrote the latest version: "+inDefault),
		recordedField(terraformService, "TerraformStateVersion", "job", "the CI job that wrote the latest version, by its id, name and page: "+inDefault),
		{
			Package: terraformService, SchemaType: "TerraformStateVersion", Field: "id", Category: categoryUnusedIdentifier,
			Reason: "The version's GraphQL ID. A version is fetched by its serial (the download path ends in it), and " +
				"no client-go method and no action of this server takes the ID.",
		},
	}
}

// savedViewsSDKSent answers the saved view service, whose documents the
// writes send. The list and the get send documents of their own.
func savedViewsSDKSent() []sentDeclaration {
	const source = "app/graphql/types/work_items/saved_views/saved_view_type.rb"
	what := "the saved view documents leave it out, and no client-go change is open for it."
	return []sentDeclaration{
		recordedField(savedViewsService, "WorkItemSavedViewType", "author", "who created the view: "+what),
		recordedField(savedViewsService, "WorkItemSavedViewType", "updatedAt", "when the view last changed: "+what),
		recordedField(savedViewsService, "WorkItemSavedViewType", "shareUrl", "the URL that subscribes a user to the view: "+what),
		recordedField(savedViewsService, "WorkItemSavedViewType", "filterWarnings",
			"the warnings about filter values GitLab could not apply, resolved once per request like the filters "+
				"GetWorkItemSavedView selects: "+what),
		experimentField(savedViewsService, "WorkItemSavedViewType", "lastUpdatedBy", "18.10", source),
		deprecatedField(savedViewsService, "WorkItemSavedViewType", "private", source+" in 18.10",
			", replaced by isPrivate, which every saved view document selects"),
		{
			Package: savedViewsService, SchemaType: "WorkItemSavedViewType", Field: "namespaceId", Category: categoryRestated,
			Reason: "The namespace the view belongs to, which every saved view method takes as the namespace path the " +
				"caller names, so the answer restates it.",
		},
		{
			Package: savedViewsService, SchemaType: "WorkItemSavedViewType", Field: "userPermissions", Category: categoryViewer,
			Reason: "What the token's own user may do with the view, which says nothing about the view, and which this " +
				"server answers by attempting the action and reporting GitLab's refusal.",
		},
		{
			Package: savedViewsService, SchemaType: "WorkItemSavedViewType", Field: "workItems", Category: categorySeparateAction,
			Reason: "The work items the view matches: a connection a caller pages through, resolved once per request and " +
				"marked an experiment in " + source + ", which listing work items with the view's filters answers.",
		},
		{
			Package: savedViewsService, SchemaType: "WorkItemSavedViewDeletePayload", Field: "savedView", Category: categoryRestated,
			Reason: "The view the mutation deleted, which the caller named by its ID to delete it; the payload hands back " +
				"a value the caller already holds.",
		},
	}
}

// workItemsSDKSent answers the work item service's own objects and the
// objects its documents name.
func workItemsSDKSent() []sentDeclaration {
	const leftOut = "the work item documents leave it out, and no client-go change is open for it."
	const linkedCounts = "how many items block the work item and how many it blocks, Enterprise only, which GitLab 19.7 " +
		"adds to the work item itself beside the same counts of its linked items widget. The pin of 2026-12-19 is the " +
		"first to carry it, so an earlier GitLab and Community Edition refuse a document naming it and client-go could " +
		"select it only as a field ReturnedFields selects, never by default; no client-go change is open for it."
	const source = "app/graphql/types/work_item_type.rb"
	declarations := []sentDeclaration{
		recordedField(workItemsService, "WorkItemFeatures", "decisionLog",
			"the decision log widget, added in GitLab 19.4 and Enterprise only; a commit prepared for "+
				jointMergeRequest+" adds it as a field ReturnedFields selects, never by default, since an "+
				"earlier GitLab and Community Edition refuse it, and GitLab resolves its decisions for one work item per request."),
		recordedField(workItemsService, "WorkItemFeatures", "development",
			"the development widget, whose closingMergeRequestsCount GitLab added in 19.4; a commit prepared for "+
				jointMergeRequest+" adds it as a field ReturnedFields selects, never by default, since an "+
				"earlier GitLab refuses it."),
	}
	for _, field := range []string{"duplicatedToWorkItemUrl", "movedToWorkItemUrl", "promotedToEpicUrl", "hidden", "imported", "reference", "userDiscussionsCount"} {
		declarations = append(declarations, recordedField(workItemsService, "WorkItem", field, leftOut))
	}
	for _, feature := range []string{"customFields", "description", "progress", "timeTracking"} {
		declarations = append(declarations, recordedField(workItemsService, "WorkItemFeatures", feature, leftOut))
	}
	// addedIn is what the two recent widgets the issue tools already publish
	// from REST have in common, given the release that added each.
	addedIn := func(release string) string {
		return " GitLab added the widget in " + release + " and an earlier GitLab refuses a document naming it, so " +
			"client-go could select it only as a field ReturnedFields selects and never by default, as decisionLog " +
			"and development are; no client-go change is open for it."
	}
	declarations = append(declarations,
		recordedField(workItemsService, "WorkItemFeatures", "severity",
			"an incident's severity, which the issue tools publish from REST as severity."+addedIn("19.5")),
		recordedField(workItemsService, "WorkItemFeatures", "requester",
			"the email of the non-GitLab user who opened a Service Desk ticket, obfuscated for a caller who may not "+
				"read external emails, which the issue tools publish from REST as service_desk_reply_to (the widget "+
				"reads external_author, an alias of that column in app/models/issue.rb)."+addedIn("19.6")),
		recordedField(workItemsService, "WorkItem", "closedBy",
			"the user who closed the work item, which the issue tools publish from REST as closed_by. The pin of "+
				"2026-10-29 is the first to carry it, so an earlier GitLab refuses a document naming it and client-go "+
				"could select it only as a field ReturnedFields selects, never by default; no client-go change is open for it."),
		recordedField(workItemsService, "WorkItem", "movedToId",
			"the global ID of the work item this one was moved to, which GitLab 19.6 adds and the issue tools publish "+
				"from REST as moved_to_id. The pin of 2026-11-21 is the first to carry it, so an earlier GitLab refuses a "+
				"document naming it and client-go could select it only as a field ReturnedFields selects, never by "+
				"default; no client-go change is open for it."),
		recordedField(workItemsService, "WorkItem", "blockedByCount", linkedCounts),
		recordedField(workItemsService, "WorkItem", "blockingCount", linkedCounts),
		recordedField(workItemsService, "WorkItemConnection", "timeLimitedCount",
			"the number of work items in the connection, counted only within a time limit and null past it, which "+
				"GitLab 19.6 adds beside count. The service's documents select neither, since a template lookup "+
				"reads the hierarchy's children to name them rather than to count them, and an earlier GitLab "+
				"refuses a document naming it; no client-go change is open for it."),
		sentDeclaration{
			Package: workItemsService, SchemaType: "WorkItem", Field: "agentPresence", Category: categoryAffordance,
			Reason: "Whether a GitLab Duo agent session is attached to the work item and what it is doing, which GitLab " +
				"19.6 adds for the web UI's agent indicator (DuoWorkflowAgentPresence); it describes a Duo session " +
				"rather than the work item, and the template lookup has no use for it.",
		},
		experimentField(workItemsService, "WorkItem", "archived", "16.5", source),
		experimentField(workItemsService, "WorkItem", "externalAuthor", "18.8", source),
		experimentField(workItemsService, "WorkItem", "project", "15.3", source),
		sentDeclaration{
			Package: workItemsService, SchemaType: "WorkItem", Field: "showPlanUpgradePromotion", Category: categoryAffordance,
			Reason: "Whether the web UI shows a plan upgrade promotion on the work item, an experiment " +
				"(" + source + ") that says nothing about the work item.",
		},
		sentDeclaration{
			Package: workItemsService, SchemaType: "WorkItem", Field: "availableQuickActions", Category: categoryViewer,
			Reason: "The quick actions available to the current user on the work item (" + source + "), " +
				"which is what the token's user may type in a comment box rather than anything about the work item.",
		},
		sentDeclaration{
			Package: workItemsService, SchemaType: "WorkItem", Field: "createNoteEmail", Category: categoryViewer,
			Reason: "A user specific email address for replying to the work item by email (" + source + "), " +
				"minted for the token's user alone.",
		},
		sentDeclaration{
			Package: workItemsService, SchemaType: "WorkItem", Field: "userPermissions", Category: categoryViewer,
			Reason: "What the token's own user may do with the work item, which this server answers by attempting the " +
				"action and reporting GitLab's refusal.",
		},
		sentDeclaration{
			Package: workItemsService, SchemaType: "WorkItem", Field: "commentTemplatesPaths", Category: categoryWebRendering,
			Reason: "The paths of the comment templates the web UI's comment box offers, a value GitLab computes for its " +
				"own interface.",
		},
		sentDeclaration{
			Package: workItemsService, SchemaType: "WorkItem", Field: "descriptionHtml", Category: categoryWebRendering,
			Reason: "GitLab's HTML rendering of the description, which the documents select as Markdown.",
		},
		sentDeclaration{
			Package: workItemsService, SchemaType: "WorkItem", Field: "titleHtml", Category: categoryWebRendering,
			Reason: "GitLab's HTML rendering of the title (a markdown_field in " + source + "), " +
				"which the documents select as text.",
		},
		sentDeclaration{
			Package: workItemsService, SchemaType: "WorkItem", Field: "duoWorkflowLinks", Category: categoryOutsideSurface,
			Reason: "The Duo agent workflows linked to the work item, a part of GitLab this server serves no tool for.",
		},
		sentDeclaration{
			Package: workItemsService, SchemaType: "WorkItem", Field: "name", Category: categoryRestated,
			Reason: "The name or title the to-do interface declares for every todoable object " +
				"(app/graphql/types/todoable_interface.rb), which for a work item is its title, selected as title.",
		},
		sentDeclaration{
			Package: workItemsService, SchemaType: "WorkItem", Field: "webPath", Category: categoryRestated,
			Reason: "The path part of the work item's page, whose whole URL the documents select as webUrl.",
		},
		sentDeclaration{
			Package: workItemsService, SchemaType: "WorkItem", Field: "widgets", Category: categoryRestated,
			Reason: "The list form of the widgets, which the documents read by name under features, one field per widget.",
		},
		sentDeclaration{
			Package: workItemsService, SchemaType: "WorkItemDeletePayload", Field: declaredSegment, Category: categoryRestated,
			Reason: "The namespace or project the deleted work item belonged to, which the caller named to delete it.",
		},
		sentDeclaration{
			Package: workItemsService, SchemaType: "LinkedWorkItemType", Field: "linkId", Category: categoryUnusedIdentifier,
			Reason: "The ID of the link between two work items. client-go has no method that removes a link by its ID, " +
				"and no action of this server takes one.",
		},
		sentDeclaration{
			Package: workItemsService, SchemaType: "WorkItemType", Field: declaredSegment, Category: categoryAffordance,
			Reason: "How the web UI configures a work item type: which views it appears in, its icon, whether a project " +
				"selector or the issue view is shown, which conversions and moves it supports and which widgets its " +
				"forms draw (app/graphql/types/work_items/type_type.rb). A work item answers with its type's name, " +
				"which is what a caller reads and sets.",
		},
		referenceObject(workItemsService, "Iteration", "iteration", byItsID,
			"the iterations surface, which gitlab_issue's iteration actions publish"),
		referenceObject(workItemsService, "Milestone", "milestone", byItsID,
			"the milestones surface, which gitlab_project and gitlab_group publish"),
		referenceObject(workItemsService, "Label", "label", "its id, title, colors and description",
			"the labels surface, which gitlab_project and gitlab_group publish"),
		referenceObject(workItemsService, "WorkItemStatus", "status", "its name",
			"the work item status and lifecycle configuration of the namespace"),
		referenceObject(workItemsService, "Namespace", "namespace", "its full path, which is how every work item method names one",
			"the group and project surface, which gitlab_group and gitlab_project publish"),
		referenceObject(workItemsService, "UserCore", "user", "the shared basic user fragment (id, username, name, state, avatar, page and creation time)",
			usersSurface),
	)
	for _, field := range []string{"linkCreatedAt", "linkUpdatedAt", "workItemState"} {
		declarations = append(declarations, recordedField(workItemsService, "LinkedWorkItemType", field, leftOut))
	}
	return declarations
}

// workItemWidgetsSDKSent answers the work item features and the fields of
// each widget client-go reads.
func workItemWidgetsSDKSent() []sentDeclaration {
	const leftOut = "the work item documents leave it out, and no client-go change is open for it."
	// The widget sources the table cites more than once.
	const (
		assigneesSource = "app/graphql/types/work_items/widgets/assignees_type.rb"
		hierarchySource = "app/graphql/types/work_items/widgets/hierarchy_type.rb"
		weightSource    = "ee/app/graphql/types/work_items/widgets/weight_type.rb"
	)
	declarations := []sentDeclaration{
		workItemIncludedFeature("agentPlan", "a Duo agent's plan"),
		workItemIncludedFeature("aiSession", "a Duo agent session"),
		workItemIncludedFeature("crmContacts", "the customer relations contacts of the work item"),
		workItemIncludedFeature("designs", "design management"),
		workItemIncludedFeature("emailParticipants", "the Service Desk email participants"),
		workItemIncludedFeature("escalationPolicy",
			"the escalation policy an incident pages its on-call schedules through (GitLab 19.5, Enterprise only)"),
		workItemIncludedFeature("escalationStatus",
			"an incident's escalation status, whether its paging is triggered, acknowledged, resolved or ignored (GitLab 19.5)"),
		workItemIncludedFeature("linkedResources", "the incident linked resources (Zoom and similar links)"),
		workItemIncludedFeature("requirementLegacy", "the legacy requirements identifier"),
		workItemIncludedFeature("testReports", "the requirement test reports"),
		workItemIncludedFeature("verificationStatus", "the requirement verification status"),
		{
			Package: workItemsService, SchemaType: "WorkItemFeatures", Field: "awardEmoji", Category: categorySeparateAction,
			Reason: "The emoji reactions, a list a caller pages through and changes with mutations of its own, which the " +
				"award emoji tools answer.",
		},
		{
			Package: workItemsService, SchemaType: "WorkItemFeatures", Field: "notes", Category: categorySeparateAction,
			Reason: "The discussions and notes, a connection a caller pages through and writes with mutations of its own, " +
				"which the notes and discussion tools answer.",
		},
		{
			Package: workItemsService, SchemaType: "WorkItemFeatures", Field: "participants", Category: categorySeparateAction,
			Reason: "The participants, a connection of users a caller pages through, which the participants actions answer.",
		},
		{
			Package: workItemsService, SchemaType: "WorkItemFeatures", Field: "vulnerabilities", Category: categorySeparateAction,
			Reason: "The vulnerabilities related to the work item, a connection the vulnerability tools answer.",
		},
		{
			Package: workItemsService, SchemaType: "WorkItemFeatures", Field: "errorTracking", Category: categorySeparateAction,
			Reason: "The Sentry error the work item tracks, an identifier into error tracking, whose errors the error " +
				"tracking tools read by that identifier.",
		},
		{
			Package: workItemsService, SchemaType: "WorkItemFeatures", Field: "currentUserTodos", Category: categoryViewer,
			Reason: "The token's own user's to-do items for the work item, which the to-do tools answer.",
		},
		{
			Package: workItemsService, SchemaType: "WorkItemFeatures", Field: "notifications", Category: categoryViewer,
			Reason: "Whether the token's own user is subscribed to the work item's notifications, a property of the " +
				"caller rather than of the work item.",
		},
		deprecatedField(workItemsService, "WorkItemWidgetAssignees", "allowsMultipleAssignees", assigneesSource, ""),
		deprecatedField(workItemsService, "WorkItemWidgetAssignees", "canInviteMembers", assigneesSource, ""),
		deprecatedField(workItemsService, "WorkItemWidgetLabels", "allowsScopedLabels", "app/graphql/types/work_items/widgets/labels_type.rb", ""),
		deprecatedField(workItemsService, "WorkItemWidgetWeight", "widgetDefinition", weightSource, ""),
		experimentField(workItemsService, "WorkItemWidgetHealthStatus", "rolledUpHealthStatus", "17.3", "ee/app/graphql/types/work_items/widgets/health_status_type.rb"),
		experimentField(workItemsService, "WorkItemWidgetHierarchy", "rolledUpCountsByType", "17.3", hierarchySource),
		experimentField(workItemsService, "WorkItemWidgetHierarchy", "depthLimitReachedByType", "17.4", hierarchySource),
		experimentField(workItemsService, "WorkItemWidgetWeight", "rolledUpWeight", "17.2", weightSource),
		experimentField(workItemsService, "WorkItemWidgetWeight", "rolledUpCompletedWeight", "17.3", weightSource),
		{
			Package: workItemsService, SchemaType: "WorkItemWidgetHierarchy", Field: "ancestors", Category: categorySeparateAction,
			Reason: "Every ancestor of the work item, a connection a caller pages through; the documents select the parent.",
		},
		{
			Package: workItemsService, SchemaType: "WorkItemWidgetStartAndDueDate", Field: "rollUp", Category: categoryAffordance,
			Reason: "Whether the work item can use rolled up dates (can_rollup? in app/graphql/types/work_items/widgets/" +
				"start_and_due_date_type.rb), which decides what the date picker offers.",
		},
	}
	// widgetTypeReason is why a widget's own type is not selected.
	const widgetTypeReason = "The widget's type is the WorkItemWidgetType value naming which widget it is, and " +
		"client-go reads every widget under the WorkItemFeatures field that already names it (features.assignees, " +
		"features.labels and so on), so the value restates the key the widget was read under."
	for _, widget := range []string{
		"WorkItemWidgetAssignees", "WorkItemWidgetColor", "WorkItemWidgetHealthStatus", "WorkItemWidgetHierarchy",
		"WorkItemWidgetIteration", "WorkItemWidgetLabels", "WorkItemWidgetLinkedItems", "WorkItemWidgetMilestone",
		"WorkItemWidgetStartAndDueDate", "WorkItemWidgetStatus", "WorkItemWidgetWeight",
	} {
		declarations = append(declarations, sentDeclaration{Package: workItemsService, SchemaType: widget, Field: "type", Category: categoryRestated, Reason: widgetTypeReason})
	}
	for _, field := range []string{"blocked", "blockedByCount", "blockingCount"} {
		declarations = append(declarations, recordedField(workItemsService, "WorkItemWidgetLinkedItems", field, leftOut))
	}
	for _, field := range []string{"isFixed", "dueDateSourcingMilestone", "dueDateSourcingWorkItem", "startDateSourcingMilestone", "startDateSourcingWorkItem"} {
		declarations = append(declarations, recordedField(workItemsService, "WorkItemWidgetStartAndDueDate", field, leftOut))
	}
	return declarations
}

// pipelinesSDKSent answers the pipelines service, whose one document, the list
// client-go v3.69.0 added, selects a pipeline's identity, status, source, ref,
// commit, name and times, and the shared basic fragment of its user. The
// evidence its reasons cite is the source of GitLab 19.6.1-ee, beside the
// 16.5.0-ee source for the release client-go documents the method from.
func pipelinesSDKSent() []sentDeclaration {
	return slices.Concat(
		pipelinesPublishedSDKSent(),
		pipelinesActionSDKSent(),
		pipelinesViewSDKSent(),
		pipelinesWithheldSDKSent(),
		pipelinesRecordedSDKSent(),
	)
}

// pipelineField answers one field of a pipeline the list does not select.
func pipelineField(field, category, reason string) sentDeclaration {
	return sentDeclaration{Package: pipelinesService, SchemaType: "Pipeline", Field: field, Category: category, Reason: reason}
}

// pipelinesPublishedSDKSent answers the fields pipeline.get publishes, and
// the ones that say again what the list's own row or its arguments say.
func pipelinesPublishedSDKSent() []sentDeclaration {
	declarations := make([]sentDeclaration, 0, 14)
	for _, published := range []struct{ field, as string }{
		{"beforeSha", "before_sha"},
		{"committedAt", "committed_at"},
		{"coverage", "coverage"},
		{"detailedStatus", "detailed_status"},
		{"duration", "duration"},
		{"path", "web_url, the absolute address of the page this is the relative path of"},
		{"queuedDuration", "queued_duration"},
		{"yamlErrorMessages", "yaml_errors"},
	} {
		declarations = append(declarations, pipelineField(published.field, categoryPublishedElsewhere,
			"pipeline.get publishes it for one pipeline as "+published.as+", from the REST entity "+
				"(lib/api/entities/ci/pipeline.rb), and the list's next steps name that action."))
	}
	return append(declarations,
		pipelineField("yamlErrors", categoryPublishedElsewhere,
			"Whether yamlErrorMessages holds anything (yaml_errors? on the pipeline), which the presence of "+
				"pipeline.get's yaml_errors says."),
		pipelineField("active", categoryRestated,
			"Whether the status is one of the running or waiting ones (Ci::HasStatus#active?), computed from the status "+
				"each row carries."),
		pipelineField("complete", categoryRestated,
			"Whether the status is a final one (Ci::HasStatus#complete?), computed from the status each row carries."),
		pipelineField("child", categoryRestated,
			"Ci::Pipeline#child? is true only of a pipeline whose source is parent_pipeline, and each row carries its "+
				"source."),
		pipelineField("project", categoryRestated,
			"The project the caller named by project_path: the list is that project's, and its fields are the project "+
				"domain's surface, published by project.get."),
		referenceObject(pipelinesService, "UserCore", "user",
			"the shared basic user fragment (id, username, name, state, avatar, page and creation time)",
			usersSurface),
	)
}

// pipelinesActionSDKSent answers the collections and reports under a
// pipeline that an action of this server lists or reads by its ID.
func pipelinesActionSDKSent() []sentDeclaration {
	// The actions that answer more than one of the fields below.
	const (
		commitGet = "repository.commit_get"
		jobList   = "job.list"
	)
	declarations := make([]sentDeclaration, 0, 13)
	for _, reached := range []struct{ field, what, action string }{
		{"commit", "The commit the row's sha names", commitGet},
		{"commitAuthorName", "The author of the commit the row's sha names", commitGet},
		{"commitPath", "The address of the commit the row's sha names", commitGet},
		{"commitTitle", "The title of the commit the row's sha names", commitGet},
		{"downstream", "The pipelines this one triggered, each under the trigger job that did", "job.list_bridges"},
		{"job", "One job of the pipeline", "job.get"},
		{"jobArtifacts", "The artifacts of the pipeline's jobs, each listed under its job", jobList},
		{"jobs", "The pipeline's jobs", jobList},
		{"manualVariables", "The variables the pipeline was run with", "pipeline.variables"},
		{"securityReportFindings", "The findings of the pipeline's security reports", "security_finding.list"},
		{"securityReportSummary", "The counts of the pipeline's security reports", "vulnerability.pipeline_security_summary"},
		{"stages", "The pipeline's stages, each job naming its own", jobList},
		{"testReportSummary", "The summary of the pipeline's test report", "pipeline.test_report_summary"},
	} {
		declarations = append(declarations, pipelineField(reached.field, categorySeparateAction,
			reached.what+", which "+reached.action+" answers; a list of pipelines carrying it would page a second "+
				"collection, or read a second object, inside every row."))
	}
	return declarations
}

// pipelinesViewSDKSent answers what GitLab computes for its pipeline pages:
// the controls they draw, the HTML they print, and what the viewer may do.
func pipelinesViewSDKSent() []sentDeclaration {
	const control = "The pipeline page reads it to decide which button to draw"
	return []sentDeclaration{
		pipelineField("cancelable", categoryAffordance, control+": cancel. pipeline.cancel answers whether it can be."),
		pipelineField("retryable", categoryAffordance, control+": retry. pipeline.retry answers whether it can be."),
		pipelineField("hasManualActions", categoryAffordance,
			control+": the menu of manual jobs, which job.list answers as the jobs whose status is manual."),
		pipelineField("hasScheduledActions", categoryAffordance,
			control+": the menu of delayed jobs, which job.list answers as the jobs whose status is scheduled."),
		pipelineField("commitAuthorGravatar", categoryWebRendering,
			"The forty-pixel Gravatar address of the commit's author, the picture the pipeline table draws."),
		pipelineField("refText", categoryWebRendering,
			"A sentence of HTML links Ci::PipelinePresenter#ref_text writes for the page header, naming the ref the row "+
				"carries or the merge requests related to it."),
		pipelineField("triggeredByPath", categoryWebRendering,
			"The relative address of the parent pipeline's page, empty for any pipeline that is not a child "+
				"(Ci::PipelinePresenter#triggered_by_path)."),
		pipelineField("userPermissions", categoryViewer,
			"What the token's own user may do with the pipeline, which says nothing about the pipeline itself."),
		pipelineField("troubleshootJobWithAi", categoryViewer,
			"Whether the token's own user may ask GitLab Duo about the pipeline's jobs, resolved from the current user's "+
				"abilities."),
	}
}

// pipelinesWithheldSDKSent answers the fields the one document cannot name
// for every instance or every row it is sent for: one GitLab defines in ee/
// alone, marks an experiment, no longer fills or resolves once per request.
func pipelinesWithheldSDKSent() []sentDeclaration {
	const source = "ee/app/graphql/ee/types/ci/pipeline_type.rb"
	declarations := make([]sentDeclaration, 0, 9)
	for _, paid := range []struct{ field, what string }{
		{"codeQualityReportSummary", "The counts of the pipeline's Code Quality report"},
		{"codeQualityReports", "The degradations of the pipeline's Code Quality report"},
		{"computeMinutes", "The compute minutes the pipeline consumed"},
		{"dastProfile", "The DAST profile the pipeline ran with"},
	} {
		declarations = append(declarations, pipelineField(paid.field, categoryTierAboveDomain,
			paid.what+". GitLab defines the field in "+source+", so a Community instance refuses a document naming it, "+
				"and the one document client-go sends is sent to every edition."))
	}
	return append(declarations,
		experimentField(pipelinesService, "Pipeline", "enabledSecurityScans", "18.3", source),
		experimentField(pipelinesService, "Pipeline", "enabledPartialSecurityScans", "18.3", source),
		experimentField(pipelinesService, "Pipeline", "duoWorkflows", "19.3", source),
		pipelineField("duoWorkflowLinks", categoryResolvedOncePerRequest,
			"GitLab resolves the Duo sessions linked to a pipeline for one pipeline per request (FieldCallCount, limit 1, "+
				"in "+source+"), and refuses the second row of a list naming them."),
		pipelineField("warningMessages", categoryNeverSentHere,
			"GitLab keeps no warning message of a pipeline created in 19.5 or later, and the field's own description "+
				"says the list is then always empty (app/graphql/types/ci/pipeline_type.rb)."),
	)
}

// pipelinesRecordedSDKSent answers the fields no action of this server
// publishes and this list would, if client-go selected them: the ones every
// release client-go documents the method for serves, and the ones GitLab added
// after the oldest of them.
func pipelinesRecordedSDKSent() []sentDeclaration {
	const inDefault = ". GitLab has served the field since before 16.5, the release client-go documents the method " +
		"from, so it could join the document, and whether a client-go merge request adds it is not yet decided."
	const newer = ". The 16.5 schema, the oldest client-go documents the method for, does not define the field, and " +
		"GitLab refuses a whole document that names a field it does not have, so selecting it would stop the list on " +
		"that release."
	declarations := make([]sentDeclaration, 0, 17)
	for _, gap := range []struct{ field, what string }{
		{"configSource", "where the pipeline's configuration was read from"},
		{"failureReason", "why a pipeline that failed before its jobs ran did"},
		{"latest", "whether the pipeline's commit is still the head of its ref"},
		{"mergeRequest", "the merge request the pipeline is attached to"},
		{"mergeRequestEventType", "whether a merge request pipeline ran on the branch or on the merged result"},
		{"refPath", "the full ref, refs/heads/ or refs/tags/ and the name, which tells a tag from a branch"},
		{"sourceJob", "the trigger job of another pipeline that started this one"},
		{"stuck", "whether a job of the pipeline waits for a runner that none can be"},
		{"totalJobs", "how many jobs the pipeline has"},
		{"upstream", "the pipeline that triggered this one"},
		{"usesNeeds", "whether a job of the pipeline declares needs"},
		{"warnings", "whether a job that was allowed to fail did"},
	} {
		declarations = append(declarations, recordedField(pipelinesService, "Pipeline", gap.field, gap.what+inDefault))
	}
	for _, later := range []struct{ field, what string }{
		{"errorMessages", "The errors GitLab kept of the pipeline's creation"},
		{"failedJobsCount", "How many of the pipeline's jobs failed"},
		{"pipelineSchedule", "The schedule that started the pipeline"},
		{"trigger", "Whether a trigger token started the pipeline"},
		{"type", "Whether the pipeline is one of a branch, a tag, a merge request, a merged result or a merge train"},
	} {
		declarations = append(declarations, pipelineField(later.field, categoryNewerThanFloor, later.what+newer))
	}
	return declarations
}
