// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package waits

import (
	"fmt"
	"go/types"
	"slices"
	"strings"
)

// appStatisticsCounts are the eleven fields client-go's ApplicationStatistics
// declares as int64, every one of which GitLab renders as a delimited string.
var appStatisticsCounts = []string{
	"Forks", "Issues", "MergeRequests", "Notes", "Snippets", "SSHKeys",
	"Milestones", "Users", "Groups", "Projects", "ActiveUsers",
}

// epicKeysUnmodeled are the keys GET /groups/:id/epics sends that client-go's
// Epic does not model, which epics.epicAPI decodes beside it.
var epicKeysUnmodeled = []string{
	"_links", "color", "due_date_from_inherited_source", "end_date", "imported",
	"imported_from", "parent_iid", "references", "start_date_from_inherited_source",
	"text_color", "web_edit_url", "work_item_id",
}

// jobKeysUnmodeled are the keys a job answers with that client-go's Job, and
// the JobPipeline, JobRunner and User it holds, do not model, which
// jobs.jobAPI decodes beside it.
var jobKeysUnmodeled = []string{
	"archived", "runner_manager",
	"pipeline.iid", "pipeline.source", "pipeline.created_at", "pipeline.updated_at", "pipeline.web_url",
	"runner.ip_address", "runner.paused", "runner.runner_type", "runner.online", "runner.status",
	"runner.created_at", "runner.created_by", "runner.job_execution_status",
	"user.followers", "user.following", "user.is_followed",
}

// jobMeasures are the three float64 measures of client-go's Job, which read
// a null as 0 and jobs.jobAPI decodes as pointers in their place.
var jobMeasures = []string{"Duration", "QueuedDuration", "Coverage"}

// epicBoardKeysUnmodeled are the keys an epic board answers with that
// client-go's GroupEpicBoard, its LabelDetails and its BoardList do not
// model, which groupepicboards.groupEpicBoardAPI decodes beside it.
var epicBoardKeysUnmodeled = []string{
	"hide_backlog_list", "hide_closed_list",
	"labels.title", "labels.group_id", "labels.project_id", "labels.template", "labels.created_at", "labels.updated_at",
	"lists.list_type", "lists.collapsed",
}

// pagedWithoutOptions are the client-go methods of a paginated list that take
// no options struct, which toolutil.PaginationRequestOption pages.
var pagedWithoutOptions = []string{
	"Attestations.ListAttestations",
	"Commits.ListMergeRequestsByCommit",
	"Issues.GetParticipants",
	"MergeRequestContextCommits.ListMergeRequestContextCommits",
	"MergeRequests.GetMergeRequestDependencies",
	"MergeRequests.GetMergeRequestParticipants",
	"MergeRequests.GetMergeRequestReviewers",
	"MergeRequests.ListMergeRequestPipelines",
	"PagesDomains.ListAllPagesDomains",
	"Pipelines.GetPipelineVariables",
	"ProjectAliases.ListProjectAliases",
	"ResourceGroup.GetAllResourceGroupsForAProject",
	"ResourceGroup.ListUpcomingJobsForASpecificResourceGroup",
	"SystemHooks.ListHooks",
	"Users.ListEmails",
	"Users.ListGPGKeys",
	"Users.ListGPGKeysForUser",
}

// workItemRelationRoutes are the nine relation lists of a work item at each
// of the three scopes the work item REST API serves them at, a predicate per
// route, which workitemrelations.get sends.
func workItemRelationRoutes() []Predicate {
	lists := []string{
		"award_emoji", "closing_merge_requests", "current_user_todos", "email_participants", "feature_flags",
		"linked_items", "linked_resources", "related_branches", "related_merge_requests",
	}
	predicates := make([]Predicate, 0, 3*len(lists))
	for _, scope := range []string{"projects", "namespaces", "groups"} {
		for _, list := range lists {
			predicates = append(predicates, NoMethodFor{Route: "GET /" + scope + "/:/-/work_items/:/" + list})
		}
	}
	return predicates
}

// The pointer types several FieldKind predicates hold an option field to,
// spelled as FieldKind spells them.
const (
	kindInt64Pointer   = "*int64"
	kindISOTimePointer = "*ISOTime"
)

// upstreamWaits are the workarounds that wait on client-go, each with the
// predicates that say it is still needed.
var upstreamWaits = []Entry{
	{
		Category:   CategoryUpstream,
		Sites:      []string{"appstatistics.fetchStatistics"},
		Replaces:   []string{"ApplicationStatistics"},
		Predicates: fieldKinds("ApplicationStatistics", "int64", appStatisticsCounts...),
		Reason:     "appstatistics.Get issues a raw GET application/statistics: client-go's ApplicationStatistics declares int64 fields and GitLab renders every count through number_with_delimiter, a string grouped in the caller's language (\"1,234\", \"1.234\", \"1 234\"), so the wrapper cannot decode a successful response",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"projects.doProjectRequest"},
		Replaces:   []string{"Projects.CreateProjectForkRelation"},
		Predicates: []Predicate{DecodesInto{Method: "Projects.CreateProjectForkRelation", Type: "*ProjectForkRelation"}},
		Reason:     "the fork relation create issues the same POST itself because the wrapper declares ProjectForkRelation, a five-field pair GitLab's response (a Project) fills none of",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"invites.postInvitation"},
		Replaces: []string{"Invites.GroupInvites", "Invites.ProjectInvites"},
		Predicates: []Predicate{
			LacksKey{Type: "InvitesOptions", Key: "invite_source"},
			LacksKey{Type: "InvitesOptions", Key: "member_role_id"},
			LacksKey{Type: "InvitesResult", Key: "queued_users"},
			LacksKey{Type: "InvitesResult", Key: "reason"},
			FieldKind{Type: "InvitesResult", Field: "Message", Kind: "map[string]string"},
		},
		Reason: "InvitesOptions models neither invite_source nor member_role_id, and InvitesResult models no queued_users, no reason and no message that is one text, so both invitations post their own body and decode their own answer",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"epics.rawListEpics"},
		Replaces: []string{"Epics"},
		Predicates: slices.Concat(
			lacksKeys("Epic", epicKeysUnmodeled...),
			lacksKeys("Epic", "author.locked", "author.public_email"),
			[]Predicate{FieldKind{Type: "Epic", Field: "Labels", Kind: "[]string"}},
			lacksKeys("ListGroupEpicsOptions", "author_username", "confidential", "not[author_id]", "not[author_username]", "not[labels]"),
		),
		Reason: "epics.rawListEpics issues raw GETs for groups/:id/epics and .../:epic_iid/epics: the wrapper's Epic type omits twelve documented response fields, its EpicAuthor the locked and public_email the author carries, and it types labels []string, so the documented with_labels_details parameter makes the response undecodable; its ListGroupEpicsOptions models none of the author_username, confidential and not filters the route declares, which the listing sends beside it. The other four epic actions take the Work Items GraphQL API, which the interface's own upstream doc comment directs to",
	},
	{
		Category: CategoryUpstream,
		Unseen:   []string{"toolutil.FillEmbeddedUsers"},
		Predicates: slices.Concat(
			lacksKeys("BasicUser", "public_email", "locked", "bot", "custom_attributes"),
			lacksKeys("ProjectUser", "public_email", "locked"),
			lacksKeys("MemberCreatedBy", "public_email", "locked"),
			lacksKeys("IssueAuthor", "public_email", "locked"),
			lacksKeys("IssueAssignee", "public_email", "locked"),
			lacksKeys("IssueCloser", "public_email", "locked"),
			lacksKeys("SnippetAuthor", "public_email", "locked", "avatar_url", "web_url"),
			lacksKeys("Author", "public_email", "locked", "avatar_url", "web_url"),
			lacksKeys("BoardListAssignee", "public_email"),
		),
		Reason: "a user GitLab embeds in another object is UserBasic (UserSafe in a board list), whose public_email and locked, and the bot a merge request's author adds and the custom_attributes an administrator is answered with, client-go's user structs do not model, nor the avatar_url and web_url the author of a snippet, a commit comment or a commit status is decoded without (SnippetAuthor, Author): toolutil.FillEmbeddedUsers reads them off the captured answer into every embedded user the output publishes, matched by its id, so each key a struct comes to model is one a converter reads instead",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"projects.doProjectRequest"},
		Replaces:   []string{"Projects.GetProjectHook", "Projects.ListProjectHooks"},
		Predicates: lacksKeys("ProjectHook", "duo_flow_callback_enabled", "log_successful_deliveries", "log_failed_deliveries"),
		Reason:     "ProjectHook has no duo_flow_callback_enabled, which GitLab 19.4 added to the hook entity, nor the log_successful_deliveries and log_failed_deliveries GitLab 19.7 added, so the two project hook reads decode the hook into projects.projectHookAPI",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"grouprelationsexport.getRelationStatus"},
		Predicates: []Predicate{
			LacksKey{Type: "GroupRelationStatus", Key: "total_objects_count"},
			DecodesInto{Method: "GroupRelationsExport.ListExportStatus", Type: "[]*GroupRelationStatus"},
		},
		Reason: "with relation set, the export status route answers one object, and ListExportStatus decodes every answer into a slice, which refuses it; the relation's status is read through a GET of its own, which also reads the total_objects_count GroupRelationStatus does not model",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"modelregistry.downloadFromPackageRoot"},
		Predicates: []Predicate{NoMethodFor{Route: "GET /projects/:/packages/ml_models/:/files/:"}},
		Reason:     "DownloadMachineLearningModelPackage always sends the file's path segment, so a file at the package root is fetched through a GET of the handler's own",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"modelregistry.getMLflowArtifact"},
		Predicates: []Predicate{NoMethodFor{Route: "GET /projects/:/ml/mlflow/api/2.0/mlflow-artifacts/artifacts/:/:"}},
		Reason:     "client-go has no method for the MLflow artifacts API, so model_registry.mlflow_artifact_download sends GET /projects/:id/ml/mlflow/api/2.0/mlflow-artifacts/artifacts/:model_version/*file_path through NewRequest",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"dorametrics.rawDeploymentFrequency"},
		Predicates: []Predicate{NoMethodFor{Route: "GET /projects/:/analytics/deployment_frequency"}},
		Reason:     "client-go has no method for GET /projects/:id/analytics/deployment_frequency, the deployment frequency of one named environment, so dora_metrics.deployment_frequency sends it through a GET of the handler's own",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"toolutil.SendWorkItemFilters"},
		Predicates: lacksKeys("ListWorkItemsOptions",
			"CustomField", "ExcludeGroupWorkItems", "ExcludeProjects", "IncludeArchived", "IncludeDescendantWorkItems", "Not", "Or",
			"ParentWildcardID", "ProgressWidget", "RelativeDateFilters", "Status", "Timeframe", "VerificationStatusWidget", "WorkItemTypeIDs"),
		Reason: "ListWorkItemsOptions has no field for fourteen arguments of Namespace.workItems, so issue.work_item_list and group.epic_list declare each one a call gives as a variable of the document client-go built, through a request option",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"toolutil.SendWorkItemInput"},
		Predicates: slices.Concat(
			lacksKeys("CreateWorkItemOptions",
				"AgentPlan", "CustomFields", "DatesFixed", "Development", "DiscussionsToResolve", "EscalationStatus", "IsFixed", "Severity", "VulnerabilityID"),
			lacksKeys("UpdateWorkItemOptions",
				"AgentPlan", "AwardEmoji", "Confidential", "CRMContactsOperationMode", "CurrentUserTodos", "CustomFields", "DatesFixed", "DiscussionLocked",
				"EscalationStatus", "IsFixed", "Notes", "Notifications", "OperationMode", "Progress", "Severity", "Subscribed", "TimeEstimate", "TimeTracking",
				"Timelog", "VerificationStatus"),
		),
		Reason: "CreateWorkItemOptions and UpdateWorkItemOptions have no field for eight inputs of workItemCreate and fourteen of workItemUpdate, so the work item and the epic writes add each one a call gives to the input of the mutation client-go built, through a request option",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"toolutil.SendWorkItemInclude"},
		Predicates: lacksKeys("WorkItem",
			"agent_plan", "ai_session", "award_emoji", "crm_contacts", "current_user_todos", "custom_fields", "decision_log", "designs", "development",
			"email_participants", "error_tracking", "escalation_policy", "escalation_status", "linked_resources", "notes", "notifications", "participants",
			"progress", "requester", "requirement_legacy", "severity", "test_reports", "time_tracking", "verification_status", "vulnerabilities"),
		Reason: "WorkItem models none of these widgets and GetWorkItem always asks for the same fields, so issue.work_item_get and group.epic_get add the ones a call names to the query client-go built, through a request option, and decode them from the captured response. description is among them for who edited it and its tasks, since WorkItem carries its text alone",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"toolutil.WorkItemDocumentForBuild"},
		Predicates: []Predicate{
			LacksKey{Type: "CreateWorkItemOptions", Key: "ReturnedFields"},
			LacksKey{Type: "UpdateWorkItemOptions", Key: "ReturnedFields"},
		},
		Reason: "GetWorkItem, CreateWorkItem and UpdateWorkItem always select color, healthStatus, iteration, status and weight, which only Enterprise Edition's schema defines, and none of the three takes the ReturnedFields a list does, so on Community Edition a request option takes the five out of the document client-go built",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"toolutil.ApplyWorkItemWidgets"},
		Predicates: []Predicate{
			FieldKind{Type: "UpdateWorkItemOptions", Field: "MilestoneID", Kind: kindInt64Pointer},
			FieldKind{Type: "UpdateWorkItemOptions", Field: "ParentID", Kind: kindInt64Pointer},
			FieldKind{Type: "UpdateWorkItemOptions", Field: "IterationID", Kind: kindInt64Pointer},
			FieldKind{Type: "UpdateWorkItemOptions", Field: "StartDate", Kind: kindISOTimePointer},
			FieldKind{Type: "UpdateWorkItemOptions", Field: "DueDate", Kind: kindISOTimePointer},
			FieldKind{Type: "UpdateWorkItemOptions", Field: "HealthStatus", Kind: "*string"},
		},
		Reason: "UpdateWorkItemOptions wraps any reference, 0 included, into a global ID and omits an unset date or health status, so it cannot ask for a removal; the request option writes null into the mutation input for each one asked for",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"toolutil.WorkItemStatusNameOption"},
		Predicates: []Predicate{
			FieldKind{Type: "CreateWorkItemOptions", Field: "Status", Kind: "*WorkItemStatusID"},
			FieldKind{Type: "UpdateWorkItemOptions", Field: "Status", Kind: "*WorkItemStatusID"},
			LacksKey{Type: "CreateWorkItemOptions", Key: "StatusName"},
			LacksKey{Type: "UpdateWorkItemOptions", Key: "StatusName"},
		},
		Reason: "the work item options carry a status by its ID alone, where GitLab's status widget also takes the name a status has in the namespace; issue.work_item_create, issue.work_item_update, group.epic_create and group.epic_update write statusWidget.name into the mutation input through a request option",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"auditevents.entityFilter"},
		Predicates: lacksKeys("ListAuditEventsOptions", "entity_type", "entity_id"),
		Reason:     "ListAuditEventsOptions models neither entity filter the instance list takes, so audit_event.list_instance adds entity_type and entity_id to the query through a request option",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"releases.Update"},
		Predicates: writesAlwaysJSON("UpdateReleaseOptions", "Name", "Description"),
		Reason:     "UpdateReleaseOptions tags the title and the notes without omitempty, so a partial update sends both as null; release.update takes the two keys out of the body whenever the caller did not set them",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"commitdiscussions.Create"},
		Predicates: slices.Concat(
			fieldKinds("CreateCommitDiscussionOptions", "*NotePosition", "Position"),
			fieldKinds("NotePosition", "*LineRange", "LineRange"),
			writesAlwaysJSON("LineRange", "StartRange", "EndRange"),
			writesAlwaysJSON("LinePosition", "LineCode", "Type", "OldLine", "NewLine"),
		),
		Reason: "the position of a commit discussion carries a LineRange, which tags neither its endpoints nor their members omitempty, so an endpoint left out goes as null and a line left out as 0; repository.commit_discussion_create writes the position with the LineRangeOptions of a merge request discussion in its place, which leaves both out",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"members.Edit"},
		Predicates: []Predicate{
			NotNullable{Type: "EditProjectMemberOptions", Field: "MemberRoleID"},
			NotNullable{Type: "EditProjectMemberOptions", Field: "ExpiresAt"},
		},
		Reason: "EditProjectMemberOptions tags member_role_id and expires_at omitempty, so the project member edit writes the null that removes the custom role or the expiry into the body",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"groupmembers.EditMember"},
		Predicates: []Predicate{
			NotNullable{Type: "EditGroupMemberOptions", Field: "MemberRoleID"},
			NotNullable{Type: "EditGroupMemberOptions", Field: "ExpiresAt"},
		},
		Reason: "EditGroupMemberOptions tags member_role_id and expires_at omitempty, so the group member edit writes the null that removes the custom role or the expiry into the body",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"compliancepolicy.Update"},
		Predicates: []Predicate{NotNullable{Type: "UpdateAdminCompliancePolicySettingsOptions", Field: "CSPNamespaceID"}},
		Reason:     "UpdateAdminCompliancePolicySettingsOptions tags csp_namespace_id omitempty, so the settings update writes the null that clears the namespace into the body",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"projects.Update"},
		Predicates: []Predicate{
			NotNullable{Type: "EditProjectOptions", Field: "MaxArtifactsSize"},
			NotNullable{Type: "EditProjectOptions", Field: "CIDeletePipelinesInSeconds"},
			NotNullable{Type: "EditProjectOptions", Field: "MaxPipelinesPerMergeTrain"},
		},
		Reason: "EditProjectOptions tags max_artifacts_size, ci_delete_pipelines_in_seconds and max_pipelines_per_merge_train omitempty, so the project update writes the null that returns each to its default into the body",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"pages.UpdatePages"},
		Predicates: []Predicate{NotNullable{Type: "UpdatePagesOptions", Field: "PagesPrimaryDomain"}},
		Reason:     "UpdatePagesOptions tags pages_primary_domain omitempty, so the Pages update writes the null that clears the primary domain into the body",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"broadcastmessages.Update"},
		Predicates: []Predicate{NoEmptyList{Type: "UpdateBroadcastMessageOptions", Field: "TargetAccessLevels"}},
		Reason:     "UpdateBroadcastMessageOptions tags target_access_levels omitempty on a slice, so the broadcast message update writes the empty list that targets every role into the body",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"ffuserlists.UpdateUserList"},
		Predicates: []Predicate{NoEmptyText{Type: "UpdateFeatureFlagUserListOptions", Field: "UserXIDs"}},
		Reason:     "UpdateFeatureFlagUserListOptions tags user_xids omitempty on a string, so the feature flag user list update writes the empty string that takes every user off the list into the body",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"mergerequests.Update"},
		Predicates: []Predicate{NotNullable{Type: "UpdateMergeRequestOptions", Field: "MergeAfter"}},
		Reason:     "UpdateMergeRequestOptions tags merge_after omitempty, so the merge request update writes the null that clears it into the body",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"releaselinks.Update"},
		Predicates: []Predicate{
			NotNullable{Type: "UpdateReleaseLinkOptions", Field: "FilePath"},
			NotNullable{Type: "UpdateReleaseLinkOptions", Field: "DirectAssetPath"},
		},
		Reason: "UpdateReleaseLinkOptions tags filepath and direct_asset_path omitempty, so the release link update writes the null that clears each into the body",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"settings.clearSettings"},
		Predicates: notNullables("UpdateSettingsOptions",
			"AbuseNotificationEmail", "AdminNotificationEmail", "AfterSignOutPath", "AfterSignUpText", "AkismetAPIKey",
			"ArchiveBuildsInHumanReadable", "AssetProxySecretKey", "AssetProxyURL", "AutoDevOpsDomain", "CustomHTTPCloneURLRoot",
			"DefaultBranchName", "DefaultCiConfigPath", "EKSAccessKeyID", "EKSAccountID", "EKSSecretAccessKey",
			"ElasticsearchAWSAccessKey", "ElasticsearchAWSSecretAccessKey", "ElasticsearchPassword", "ElasticsearchUsername",
			"EmailAdditionalText", "EmailRestrictions", "ExternalAuthClientCert", "ExternalAuthClientKey", "ExternalAuthClientKeyPass",
			"ExternalAuthorizationServiceURL", "ExternalPipelineValidationServiceTimeout", "ExternalPipelineValidationServiceToken",
			"ExternalPipelineValidationServiceURL", "FailedLoginAttemptsUnlockPeriodInMinutes", "FileTemplateProjectID",
			"GroupRunnerTokenExpirationInterval", "HelpPageSupportURL", "HelpPageText", "HomePageURL", "JiraConnectApplicationKey",
			"JiraConnectProxyURL", "KrokiURL", "MailgunSigningKey", "MaintenanceModeMessage", "MaxLoginAttempts",
			"MaxPersonalAccessTokenLifetime", "MaxSSHKeyLifetime", "O11yProvisionerAPIKey", "PerformanceBarAllowedGroupID",
			"PerformanceBarAllowedGroupPath", "PlantumlURL", "ProjectRunnerTokenExpirationInterval", "RateLimitingResponseText",
			"RecaptchaPrivateKey", "RecaptchaSiteKey", "ReceiveMaxInputSize", "RunnerTokenExpirationInterval",
			"SecretDetectionRevocationTokenTypesURL", "SecretDetectionTokenRevocationToken", "SecretDetectionTokenRevocationURL",
			"SecurityMRReportCacheLifetimeMinutes", "SecurityScanStaleAfterDays",
			"SecurityTXTContent", "SentryClientsideDSN", "SentryDSN", "SentryEnvironment", "SharedRunnersText", "SlackAppID",
			"SlackAppSecret", "SlackAppSigningSecret", "SlackAppVerificationToken", "SnowplowAppID", "SnowplowCollectorHostname",
			"SnowplowCookieDomain", "SnowplowDatabaseCollectorHostname", "SourcegraphURL", "SpamCheckAPIKey", "SpamCheckEndpointURL",
			"StaticObjectsExternalStorageAuthToken", "StaticObjectsExternalStorageURL", "UserDefaultInternalRegex",
		),
		Reason: "UpdateSettingsOptions tags every setting omitempty on a pointer, so the settings update writes the null that clears a limit, an address or a credential into the body",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"toolutil.Int64UserIDFilter"},
		Predicates: []Predicate{
			FieldKind{Type: "GetIssuesStatisticsOptions", Field: "AssigneeID", Kind: kindInt64Pointer},
			FieldKind{Type: "GetGroupIssuesStatisticsOptions", Field: "AssigneeID", Kind: kindInt64Pointer},
			FieldKind{Type: "GetProjectIssuesStatisticsOptions", Field: "AssigneeID", Kind: kindInt64Pointer},
		},
		Reason: "the issue statistics options type assignee_id *int64, which cannot carry None or Any, so the three statistics actions write either literal into the query through a request option",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"issues.iterationFilter"},
		Predicates: []Predicate{
			FieldKind{Type: "ListIssuesOptions", Field: "IterationID", Kind: kindInt64Pointer},
			FieldKind{Type: "ListGroupIssuesOptions", Field: "IterationID", Kind: kindInt64Pointer},
			FieldKind{Type: "ListProjectIssuesOptions", Field: "IterationID", Kind: kindInt64Pointer},
		},
		Reason: "the issue list options type iteration_id *int64, which cannot carry None, Any or Current, while their not[iteration_id] takes an IterationIDValue, so the three issue lists write the word into the query through a request option",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"toolutil.TimestampParam"},
		Predicates: []Predicate{
			FieldKind{Type: "AddSSHKeyOptions", Field: "ExpiresAt", Kind: kindISOTimePointer},
			FieldKind{Type: "ListAllSnippetsOptions", Field: "CreatedAfter", Kind: kindISOTimePointer},
			FieldKind{Type: "ListAllSnippetsOptions", Field: "CreatedBefore", Kind: kindISOTimePointer},
			FieldKind{Type: "AddChangelogOptions", Field: "Date", Kind: kindISOTimePointer},
			FieldKind{Type: "GenerateChangelogDataOptions", Field: "Date", Kind: kindISOTimePointer},
			FieldKind{Type: "ListGroupAccessTokensOptions", Field: "CreatedAfter", Kind: kindISOTimePointer},
			FieldKind{Type: "ListGroupAccessTokensOptions", Field: "CreatedBefore", Kind: kindISOTimePointer},
			FieldKind{Type: "ListGroupAccessTokensOptions", Field: "LastUsedAfter", Kind: kindISOTimePointer},
			FieldKind{Type: "ListGroupAccessTokensOptions", Field: "LastUsedBefore", Kind: kindISOTimePointer},
			FieldKind{Type: "ListPersonalAccessTokensOptions", Field: "CreatedAfter", Kind: kindISOTimePointer},
			FieldKind{Type: "ListPersonalAccessTokensOptions", Field: "CreatedBefore", Kind: kindISOTimePointer},
			FieldKind{Type: "ListPersonalAccessTokensOptions", Field: "LastUsedAfter", Kind: kindISOTimePointer},
			FieldKind{Type: "ListPersonalAccessTokensOptions", Field: "LastUsedBefore", Kind: kindISOTimePointer},
			FieldKind{Type: "ListGroupPersonalAccessTokensOptions", Field: "CreatedAfter", Kind: kindISOTimePointer},
			FieldKind{Type: "ListGroupPersonalAccessTokensOptions", Field: "CreatedBefore", Kind: kindISOTimePointer},
			FieldKind{Type: "ListGroupPersonalAccessTokensOptions", Field: "LastUsedAfter", Kind: kindISOTimePointer},
			FieldKind{Type: "ListGroupPersonalAccessTokensOptions", Field: "LastUsedBefore", Kind: kindISOTimePointer},
			FieldKind{Type: "ListGroupSSHKeysOptions", Field: "CreatedAfter", Kind: kindISOTimePointer},
			FieldKind{Type: "ListGroupSSHKeysOptions", Field: "CreatedBefore", Kind: kindISOTimePointer},
			FieldKind{Type: "ListGroupSSHKeysOptions", Field: "ExpiresAfter", Kind: kindISOTimePointer},
			FieldKind{Type: "ListGroupSSHKeysOptions", Field: "ExpiresBefore", Kind: kindISOTimePointer},
			FieldKind{Type: "ListGroupMilestonesOptions", Field: "UpdatedBefore", Kind: kindISOTimePointer},
			FieldKind{Type: "ListGroupMilestonesOptions", Field: "UpdatedAfter", Kind: kindISOTimePointer},
		},
		Reason: "twenty-three option fields carry a parameter GitLab declares DateTime as a date, which GitLab reads as midnight UTC, so the SSH key adds, the snippet list, the two changelog actions, the group and personal access token lists, the two enterprise credential lists and the group milestone list leave the field unset and write the instant through a request option",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"jobs.includeRetried"},
		Predicates: []Predicate{LacksKey{Type: "ListPipelineTriggerJobsOptions", Key: "include_retried"}},
		Reason:     "ListPipelineTriggerJobsOptions models no include_retried, which the trigger job routes read, so job.list_bridges adds it to the trigger_jobs query through a request option, only when the caller asked",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"deployments.rawGetDeployment", "deployments.rawListDeployments"},
		Replaces:   []string{"Deployments.GetProjectDeployment", "Deployments.ListProjectDeployments"},
		Predicates: lacksKeys("Deployment", "approvals", "approval_summary", "deployable.project"),
		Reason:     "Deployment models neither approvals nor approval_summary, and DeploymentDeployable no project, so the deployment get and list decode into deployments.deploymentAPI",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"jobs.rawListJobs", "jobs.rawGetJob"},
		Replaces:   []string{"Jobs.ListProjectJobs"},
		Predicates: slices.Concat(lacksKeys("Job", jobKeysUnmodeled...), fieldKinds("Job", "float64", jobMeasures...), lacksKeys("ListJobsOptions", "ref")),
		Reason:     "ListJobsOptions lacks the ref of the project's job list, and Job models neither archived nor runner_manager, its JobPipeline none of iid, source, created_at, updated_at and web_url, its JobRunner none of ip_address, paused, runner_type, online, status, created_at, created_by and job_execution_status, its User none of the user's followers, following and is_followed, and it types the three measures float64, which read a null as 0, so the job lists and reads decode into jobs.jobAPI",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"mrapprovals.rawListApprovalRules", "mrapprovals.rawApprovalState", "mrapprovals.rawMutateApprovalRule"},
		Replaces: []string{
			"MergeRequestApprovals.GetApprovalRules", "MergeRequestApprovals.GetApprovalState",
			"MergeRequestApprovals.CreateApprovalRule", "MergeRequestApprovals.UpdateApprovalRule",
		},
		Predicates: slices.Concat(
			lacksKeys("MergeRequestApprovalRule", "overridden"),
			lacksKeys("MergeRequestApprovalState", "rules.overridden"),
			lacksKeys("CreateMergeRequestApprovalRuleOptions", "usernames"),
			lacksKeys("UpdateMergeRequestApprovalRuleOptions", "usernames", "remove_hidden_groups"),
		),
		Reason: "MergeRequestApprovalRule has no overridden, so the approval rule list, create and update and the approval state decode into mrapprovals' own rule, and the create and update options lack usernames, and the update's remove_hidden_groups, which mrapprovals' own options add",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"commits.rawGetGPGSignature"},
		Replaces:   []string{"Commits.GetGPGSignature"},
		Predicates: lacksKeys("GPGSignature", "signature_type", "commit_source", "key", "x509_certificate"),
		Reason:     "GPGSignature models the PGP signature alone, so the commit signature decodes the SSH and X.509 variants and the signature's type and source into commits.gpgSignatureAPI",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"groupepicboards.rawListBoards", "groupepicboards.rawGetBoard"},
		Replaces:   []string{"GroupEpicBoards"},
		Predicates: lacksKeys("GroupEpicBoard", epicBoardKeysUnmodeled...),
		Reason:     "GroupEpicBoard models neither hide_backlog_list nor hide_closed_list, the LabelDetails of its labels none of title, group_id, project_id, template, created_at and updated_at, and the BoardList of its lists neither list_type nor collapsed, so groupepicboards issues raw GETs for groups/:id/epic_boards and .../:board_id and decodes the documented shape",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"orbit.callMCP"},
		Predicates: []Predicate{NoMethodFor{Route: "POST /orbit/mcp"}},
		Reason:     "client-go has no method for POST /orbit/mcp, the Orbit MCP endpoint orbit.tools, orbit.dsl and the llm schema read since GitLab.com removed the routes Orbit.GetTools, Orbit.GetDsl and Orbit.GetSchema send, and the only place GitLab serves what orbit.command_list and orbit.response_format read, so the actions send the JSON-RPC request themselves",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"orbit.restResponse"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /orbit/skills"},
			NoMethodFor{Route: "GET /orbit/skills/:"},
			NoMethodFor{Route: "POST /orbit/query/:"},
			NoMethodFor{Route: "POST /orbit/context"},
			NoMethodFor{Route: "GET /orbit/grep"},
		},
		Reason: "client-go has no method for the Orbit skill routes, GET /orbit/skills, /orbit/skills/:name and /orbit/skills/:name/*path, nor for POST /orbit/query/:name, POST /orbit/context and GET /orbit/grep, so orbit.skill_list, orbit.skill_get, orbit.skill_file, orbit.named_query, orbit.context and orbit.grep send their request through restResponse",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"featureflags.GetFeatureFlagSettings", "featureflags.UpdateFeatureFlagSettings"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/feature_flags_settings"},
			NoMethodFor{Route: "PUT /projects/:/feature_flags_settings"},
		},
		Reason: "client-go has no method for GET and PUT /projects/:id/feature_flags_settings, which GitLab 19.4 added, so feature_flags.feature_flag_settings_get and feature_flags.feature_flag_settings_update send their request through NewRequest",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"environments.DeleteReviewApps"},
		Predicates: []Predicate{NoMethodFor{Route: "DELETE /projects/:/environments/review_apps"}},
		Reason:     "client-go has no method for DELETE /projects/:id/environments/review_apps, which schedules a project's stopped review apps for deletion, so environment.delete_review_apps sends it through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"snippetdiscussions.ListNotes", "snippetdiscussions.GetNote"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/snippets/:/discussions/:/notes"},
			NoMethodFor{Route: "GET /projects/:/snippets/:/discussions/:/notes/:"},
		},
		Reason: "client-go models the writes of a snippet discussion's notes and neither read, GET /projects/:id/snippets/:noteable_id/discussions/:discussion_id/notes and its /:note_id, so snippet.discussion_note_list and snippet.discussion_note_get send their request through NewRequest",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"snippets.ProjectFileContent"},
		Predicates: []Predicate{NoMethodFor{Route: "GET /projects/:/snippets/:/files/:/:/raw"}},
		Reason:     "client-go models the raw file read of a personal snippet and not GET /projects/:id/snippets/:snippet_id/files/:ref/:file_path/raw, so snippet.project_file_content sends it through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"snippets.UserAgentDetail", "snippets.ProjectUserAgentDetail"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /snippets/:/user_agent_detail"},
			NoMethodFor{Route: "GET /projects/:/snippets/:/user_agent_detail"},
		},
		Reason: "client-go has no method for GET /snippets/:id/user_agent_detail nor for GET /projects/:id/snippets/:snippet_id/user_agent_detail, so snippet.user_agent_detail and snippet.project_user_agent_detail send their request through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"wikis.ListNotes", "wikis.GetNote", "wikis.CreateNote", "wikis.UpdateNote", "wikis.DeleteNote"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/wiki_pages/:/notes"},
			NoMethodFor{Route: "GET /projects/:/wiki_pages/:/notes/:"},
			NoMethodFor{Route: "POST /projects/:/wiki_pages/:/notes"},
			NoMethodFor{Route: "PUT /projects/:/wiki_pages/:/notes/:"},
			NoMethodFor{Route: "DELETE /projects/:/wiki_pages/:/notes/:"},
			LacksKey{Type: "ListOptions", Key: "activity_filter"},
		},
		Reason: "client-go's NotesService has no method for the notes of a project wiki page, GET, POST, PUT and DELETE /projects/:id/wiki_pages/:noteable_id/notes(/:note_id), so wiki.note_list, wiki.note_get, wiki.note_create, wiki.note_update and wiki.note_delete send their request through NewRequest and decode it into client-go's Note",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"organizations.createRequest", "organizations.Restore", "organizations.ListUsers", "organizations.sendUser", "organizations.sendVoid"},
		Predicates: []Predicate{
			NoMethodFor{Route: "POST /organizations"},
			NoMethodFor{Route: "DELETE /organizations/:"},
			NoMethodFor{Route: "POST /organizations/:/restore"},
			NoMethodFor{Route: "POST /organizations/:/transfer_users"},
			NoMethodFor{Route: "GET /organizations/:/users"},
			NoMethodFor{Route: "POST /organizations/:/users"},
			NoMethodFor{Route: "GET /organizations/:/users/:"},
			NoMethodFor{Route: "PUT /organizations/:/users/:"},
			NoMethodFor{Route: "DELETE /organizations/:/users/:"},
		},
		Reason: "client-go models no organization route (lib/api/organizations.rb): the create, the soft delete, the 19.6 restore and user transfer, and the list, read, add, update and remove of an organization's users. The group.organization_* and admin.organization_* actions send each route through NewRequest, the create with an avatar as a multipart form through UploadRequest, and decode the Organization and OrganizationUser entities into types of their own",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"groupldap.listLDAPGroups"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /ldap/groups"},
			NoMethodFor{Route: "GET /ldap/:/groups"},
		},
		Reason: "client-go has no method for the LDAP directory's groups, GET /ldap/groups and GET /ldap/:provider/groups (ee/lib/api/ldap.rb), so group.ldap_group_list and group.ldap_group_list_for_provider send their request through NewRequest with the search query and decode the LdapGroup entity into a type of their own",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"groupsaml.ListIdentities", "groupsaml.sendIdentity", "groupsaml.DeleteIdentity"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /groups/:/saml/identities"},
			NoMethodFor{Route: "GET /groups/:/saml/:"},
			NoMethodFor{Route: "PATCH /groups/:/saml/:"},
			NoMethodFor{Route: "DELETE /groups/:/saml/:"},
		},
		Reason: "client-go models none of a group's SAML identity routes (ee/lib/api/provider_identity.rb): the listing, and the read, extern_uid update and delete of one identity by its external UID, so the group.saml_identity_* actions send each through NewRequest and decode the IdentityDetail entity into a type of their own",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"groupcredentials.ListResourceTokens", "groupcredentials.RevokeResourceToken", "groupcredentials.rotate"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /groups/:/manage/resource_access_tokens"},
			NoMethodFor{Route: "DELETE /groups/:/manage/resource_access_tokens/:"},
			NoMethodFor{Route: "POST /groups/:/manage/resource_access_tokens/:/rotate"},
			NoMethodFor{Route: "POST /groups/:/manage/personal_access_tokens/:/rotate"},
			LacksKey{Type: "ListOptions", Key: "search"},
			LacksKey{Type: "ListOptions", Key: "state"},
			LacksKey{Type: "ListOptions", Key: "revoked"},
			LacksKey{Type: "ListOptions", Key: "created_after"},
			LacksKey{Type: "ListOptions", Key: "created_before"},
			LacksKey{Type: "ListOptions", Key: "last_used_after"},
			LacksKey{Type: "ListOptions", Key: "last_used_before"},
			LacksKey{Type: "ListOptions", Key: "expires_after"},
			LacksKey{Type: "ListOptions", Key: "expires_before"},
		},
		Reason: "client-go's GroupCredentialsService lists and revokes a group's personal access tokens and SSH keys but models none of the inventory's resource access token routes nor the rotation of a personal access token (ee/lib/api/manage/groups.rb), so the group.credential_*_resource_token actions and group.credential_rotate_pat send each through NewRequest, the listing with its filters beside client-go's ListOptions, and decode the ResourceAccessToken entity into a type of their own",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"secretsmanager.CreateGroupToken"},
		Predicates: []Predicate{NoMethodFor{Route: "POST /groups/:/secrets_manager/access_token"}},
		Reason:     "client-go has no method for a group's Secrets Manager access token, POST /groups/:id/secrets_manager/access_token (ee/lib/api/secrets_management/access_tokens.rb), so group.secrets_manager_token_create sends it through NewRequest and decodes the AccessToken entity, the Vault provider configuration, into the flat output the project action publishes",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"groupapprovalrules.List", "groupapprovalrules.send"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /groups/:/approval_rules"},
			NoMethodFor{Route: "POST /groups/:/approval_rules"},
			NoMethodFor{Route: "PUT /groups/:/approval_rules/:"},
		},
		Reason: "client-go models none of a group's merge request approval rule routes (ee/lib/api/group_approval_rules.rb), so the group.approval_rule_* actions send each through NewRequest and decode the GroupApprovalRule entity into a type of their own",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"groupwikis.ListNotes", "groupwikis.sendNote", "groupwikis.DeleteNote", "groupwikis.UploadAttachment"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /groups/:/wiki_pages/:/notes"},
			NoMethodFor{Route: "GET /groups/:/wiki_pages/:/notes/:"},
			NoMethodFor{Route: "POST /groups/:/wiki_pages/:/notes"},
			NoMethodFor{Route: "PUT /groups/:/wiki_pages/:/notes/:"},
			NoMethodFor{Route: "DELETE /groups/:/wiki_pages/:/notes/:"},
			NoMethodFor{Route: "POST /groups/:/wikis/attachments"},
			LacksKey{Type: "ListOptions", Key: "activity_filter"},
		},
		Reason: "client-go has no method for the notes of a group wiki page, GET, POST, PUT and DELETE /groups/:id/wiki_pages/:noteable_id/notes(/:note_id), nor for a group wiki's attachment upload, POST /groups/:id/wikis/attachments (it uploads a project wiki's), so group.wiki_note_* send their request through NewRequest and decode it into client-go's Note, and group.wiki_upload_attachment sends its multipart form through UploadRequest and decodes client-go's WikiAttachment",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"grouplabels.UpdateByBody"},
		Predicates: []Predicate{LacksKey{Type: "UpdateGroupLabelOptions", Key: "label_id"}},
		Reason:     "client-go's UpdateGroupLabel sends PUT /groups/:id/labels for a nil label but names the label by its name alone, while GitLab also accepts label_id there (exactly_one_of :label_id, :name in lib/api/group_labels.rb), so group.group_label_update_by_body sends the route through NewRequest with client-go's options and the label_id beside them. GitLab's master deprecates this body spelling and its DELETE twin since 2026-12-01, in favor of PUT and DELETE /groups/:id/labels/:name",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"releases.rawAssetDownload", "releases.rawEvidenceCreate"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/releases/:/downloads/:"},
			NoMethodFor{Route: "POST /projects/:/releases/:/evidence"},
		},
		Reason: "client-go has no method for GET /projects/:id/releases/:tag_name/downloads/*direct_asset_path nor for POST /projects/:id/releases/:tag_name/evidence, so release.asset_download and release.evidence_create send their request through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"search.rawPost", "search.rawGet"},
		Predicates: []Predicate{
			NoMethodFor{Route: "POST /glql"},
			NoMethodFor{Route: "GET /glql/schema"},
			NoMethodFor{Route: "GET /projects/:/search/semantic"},
		},
		Reason: "client-go has no method for POST /glql, GET /glql/schema or GET /projects/:id/search/semantic, so search.glql posts its query through rawPost, and search.glql_schema and search.semantic_code send their GET through rawGet, each a NewRequest of the handler's own",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"geo.ProxyGraphQL"},
		Predicates: []Predicate{NoMethodFor{Route: "POST /geo/node_proxy/:/graphql"}},
		Reason:     "client-go has no method for POST /geo/node_proxy/:id/graphql, the GraphQL proxy GitLab's Geo admin pages query a secondary through, so geo.proxy_graphql sends it through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"memberroles.ListAdmin", "memberroles.CreateAdmin", "memberroles.DeleteAdmin"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /admin_member_roles"},
			NoMethodFor{Route: "POST /admin_member_roles"},
			NoMethodFor{Route: "DELETE /admin_member_roles/:"},
		},
		Reason: "client-go has no method for GET and POST /admin_member_roles nor for DELETE /admin_member_roles/:member_role_id, the instance's admin roles, so member_role.list_admin, member_role.create_admin and member_role.delete_admin send their request through NewRequest and decode the answer into client-go's MemberRole",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"cicatalog.Publish"},
		Predicates: []Predicate{NoMethodFor{Route: "POST /projects/:/catalog/publish"}},
		Reason:     "client-go has no method for POST /projects/:id/catalog/publish, which GitLab mounts for the CLI tools that publish a component project's release and leaves out of doc/api, so ci_catalog.publish sends it through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"cicatalog.getBundled"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /ci/catalog/bundled_components"},
			NoMethodFor{Route: "GET /ci/catalog/bundled_components/component"},
			NoMethodFor{Route: "GET /ci/catalog/bundled_components/version"},
		},
		Reason: "client-go models none of the bundled components of the GitLab-maintained catalog resources, which GitLab 19.7 added (lib/api/ci/catalog.rb), so the ci_catalog.bundled_* actions send each read through NewRequest",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"enterpriseusers.Update"},
		Predicates: []Predicate{NoMethodFor{Route: "PATCH /groups/:/enterprise_users/:"}},
		Reason:     "client-go's EnterpriseUsersService lists, reads, deletes and disables two-factor authentication for an enterprise user but has no method for PATCH /groups/:id/enterprise_users/:user_id, so enterprise_user.update sends its request through NewRequest and decodes the UserPublic entity into client-go's User",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"jobs.ArtifactsTree"},
		Predicates: []Predicate{NoMethodFor{Route: "GET /projects/:/jobs/:/artifacts/tree"}},
		Reason:     "client-go's JobsService downloads a job's artifacts archive and one file of it but has no method for GET /projects/:id/jobs/:job_id/artifacts/tree, which GitLab 18.8 added, so job.artifacts_tree sends it through NewRequest and decodes the JobArtifactEntry entity into jobs.ArtifactEntryOutput",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"branches.Exists", "branches.sendLegacyProtection"},
		Predicates: []Predicate{
			NoMethodFor{Route: "HEAD /projects/:/repository/branches/:"},
			NoMethodFor{Route: "PUT /projects/:/repository/branches/:/protect"},
			NoMethodFor{Route: "PUT /projects/:/repository/branches/:/unprotect"},
		},
		Reason: "client-go's BranchesService has no method for HEAD /projects/:id/repository/branches/:branch nor for PUT /projects/:id/repository/branches/:branch/protect and /unprotect, so branch.exists sends its HEAD, and branch.legacy_protect and branch.legacy_unprotect their PUT, through NewRequest, the two PUTs decoding the Branch entity into client-go's Branch",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"invites.updateInvitation", "invites.deleteInvitation"},
		Predicates: []Predicate{
			NoMethodFor{Route: "PUT /projects/:/invitations/:"},
			NoMethodFor{Route: "PUT /groups/:/invitations/:"},
			NoMethodFor{Route: "DELETE /projects/:/invitations/:"},
			NoMethodFor{Route: "DELETE /groups/:/invitations/:"},
			LacksKey{Type: "PendingInvite", Key: "invite_token"},
			FieldKind{Type: "PendingInvite", Field: "ExpiresAt", Kind: "*time.Time"},
		},
		Reason: "client-go's InvitesService lists and sends invitations but has no method for PUT and DELETE /projects/:id/invitations/:email and /groups/:id/invitations/:email, so access.invite_update_project, invite_update_group, invite_delete_project and invite_delete_group send their request through NewRequest and decode the Invitation entity into client-go's PendingInvite, the invite_token it does not model beside it, and expires_at over it, which PendingInvite decodes into a time.Time that refuses the date GitLab sends",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"accesstokens.PersonalSelfAssociations"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /personal_access_tokens/self/associations"},
			LacksKey{Type: "ListOptions", Key: "min_access_level"},
		},
		Reason: "client-go's PersonalAccessTokensService reads, rotates and revokes the calling token but has no method for GET /personal_access_tokens/self/associations, so access.token_personal_self_associations sends it through NewRequest, with client-go's ListOptions for the page and the min_access_level filter beside it",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"accesstokens.TokenExchange"},
		Predicates: []Predicate{NoMethodFor{Route: "POST /token_exchange"}},
		Reason:     "client-go has no method for POST /token_exchange, the experimental route GitLab's EE codebase mounts to mint a short-lived JWT for a modular service, so access.token_exchange sends it through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"usergpgkeys.Revoke", "usergpgkeys.RevokeForUser"},
		Predicates: []Predicate{
			NoMethodFor{Route: "POST /user/gpg_keys/:/revoke"},
			NoMethodFor{Route: "POST /users/:/gpg_keys/:/revoke"},
		},
		Reason: "client-go's UsersService adds, reads and deletes GPG keys but has no method for POST /user/gpg_keys/:key_id/revoke nor for POST /users/:id/gpg_keys/:key_id/revoke, so user.revoke_gpg_key and user.revoke_gpg_key_for_user send their request through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"users.accountGet", "users.accountPost", "users.accountPostAs", "users.accountPut", "users.accountPatch", "users.accountDelete"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /user/preferences"},
			NoMethodFor{Route: "PUT /user/preferences"},
			NoMethodFor{Route: "PATCH /user/status"},
			NoMethodFor{Route: "GET /user_counts"},
			NoMethodFor{Route: "GET /user/support_pin"},
			NoMethodFor{Route: "POST /user/support_pin"},
			NoMethodFor{Route: "GET /users/:/support_pin"},
			NoMethodFor{Route: "POST /users/:/support_pin/revoke"},
			NoMethodFor{Route: "DELETE /users/:/phone_number"},
			NoMethodFor{Route: "POST /users/:/follow"},
			NoMethodFor{Route: "POST /users/:/unfollow"},
			NoMethodFor{Route: "GET /users/:/followers"},
			NoMethodFor{Route: "GET /users/:/following"},
			NoMethodFor{Route: "GET /user/applications"},
			NoMethodFor{Route: "GET /user/applications/:"},
			NoMethodFor{Route: "POST /user/applications"},
			NoMethodFor{Route: "PUT /user/applications/:"},
			NoMethodFor{Route: "DELETE /user/applications/:"},
			NoMethodFor{Route: "POST /user/push_subscriptions"},
			NoMethodFor{Route: "DELETE /user/push_subscriptions"},
			NoMethodFor{Route: "GET /vscode/settings_sync/v1/manifest"},
			NoMethodFor{Route: "GET /vscode/settings_sync/v1/resource/:"},
			NoMethodFor{Route: "GET /vscode/settings_sync/v1/resource/:/:"},
			NoMethodFor{Route: "POST /vscode/settings_sync/v1/resource/:"},
			NoMethodFor{Route: "DELETE /vscode/settings_sync/v1/collection"},
		},
		Reason: "client-go has no method for the account routes of the user domain: the caller's preferences, the PATCH of its status (UsersService.SetUserStatus sends the PUT that replaces it), its counts, the Support PIN routes, following and the follow lists, the caller's own OAuth applications (ApplicationsService manages the instance's), the mobile push subscriptions and VS Code Settings Sync. Each of the 24 actions sends its verb through the matching account helper, a NewRequest of the package's own, and the push unregister gives its DELETE a JSON body NewRequest would turn into a query",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"milestones.listFiltersUnmodeled"},
		Predicates: lacksKeys("ListMilestonesOptions", "search_title", "updated_before", "updated_after", "containing_date", "start_date", "end_date"),
		Reason:     "ListMilestonesOptions models none of the search_title, updated_before, updated_after, containing_date, start_date and end_date filters the project milestone listing declares, so milestone.list adds them to the query through a request option, each only when set",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"repository.archiveQueryOption"},
		Predicates: lacksKeys("ArchiveOptions", "exclude_paths", "include_lfs_blobs", "ref_type"),
		Reason:     "ArchiveOptions models sha and path only, so repository.archive_download adds ref_type, exclude_paths (comma-separated, as GitLab coerces it) and include_lfs_blobs to the StreamArchive query through a request option, each only when set",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"repository.DownloadSnapshot"},
		Predicates: []Predicate{NoMethodFor{Route: "GET /projects/:/snapshot"}},
		Reason:     "client-go has no method for GET /projects/:id/snapshot, the administrator's tar of a project's Git repository, so repository.snapshot_download sends it through NewRequest under the shared download ceiling",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"repository.ChangedPaths", "repository.DiffStats", "repository.DivergingCommits"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/repository/changed_paths"},
			NoMethodFor{Route: "GET /projects/:/repository/diff_stats"},
			NoMethodFor{Route: "GET /projects/:/repository/diverging_commits"},
			LacksKey{Type: "ListOptions", Key: "from"},
			LacksKey{Type: "ListOptions", Key: "to"},
			LacksKey{Type: "ListOptions", Key: "find_renames"},
		},
		Reason: "client-go has no method for GET /projects/:id/repository/changed_paths, diff_stats or diverging_commits, the comparisons GitLab 19.3 and 19.4 added behind feature flags, so repository.changed_paths, repository.diff_stats and repository.diverging_commits send their request through NewRequest, the two paged ones with from, to and find_renames beside client-go's ListOptions",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"repository.Health"},
		Predicates: []Predicate{NoMethodFor{Route: "GET /projects/:/repository/health"}},
		Reason:     "client-go has no method for GET /projects/:id/repository/health, so repository.health sends it through NewRequest and decodes the RepositoryHealth entity into a type of its own",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"repository.BlobBatch"},
		Predicates: []Predicate{NoMethodFor{Route: "POST /projects/:/repository/blobs/batch"}},
		Reason:     "client-go has no method for POST /projects/:id/repository/blobs/batch, which reads up to 20 files in one request behind the repository_blobs_batch_api feature flag, so repository.blob_batch sends it through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"commitdiscussions.ListNotes", "commitdiscussions.GetNote"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/repository/commits/:/discussions/:/notes"},
			NoMethodFor{Route: "GET /projects/:/repository/commits/:/discussions/:/notes/:"},
		},
		Reason: "client-go models the writes of a commit discussion's notes and neither read, GET /projects/:id/repository/commits/:noteable_id/discussions/:discussion_id/notes and its /:note_id, so repository.commit_discussion_note_list and repository.commit_discussion_note_get send their request through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"mrdiscussions.ListNotes", "mrdiscussions.GetNote"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/merge_requests/:/discussions/:/notes"},
			NoMethodFor{Route: "GET /projects/:/merge_requests/:/discussions/:/notes/:"},
		},
		Reason: "client-go models the writes of a merge request discussion's notes and neither read, GET /projects/:id/merge_requests/:noteable_id/discussions/:discussion_id/notes and its /:note_id, so mr_review.discussion_note_list and mr_review.discussion_note_get send their request through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"mrdiscussions.ApplySuggestion", "mrdiscussions.BatchApplySuggestions"},
		Predicates: []Predicate{
			NoMethodFor{Route: "PUT /suggestions/:/apply"},
			NoMethodFor{Route: "PUT /suggestions/batch_apply"},
		},
		Reason: "client-go has no service for suggestions, so mr_review.suggestion_apply and mr_review.suggestion_batch_apply send PUT /suggestions/:id/apply and PUT /suggestions/batch_apply through NewRequest and decode the Suggestion entity into toolutil.SuggestionOutput",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"commits.GetSequence", "commits.GetWebCommitPublicKey"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/repository/commits/:/sequence"},
			NoMethodFor{Route: "GET /web_commits/public_key"},
		},
		Reason: "client-go has no method for GET /projects/:id/repository/commits/:sha/sequence nor for GET /web_commits/public_key, so repository.commit_sequence and repository.web_commit_public_key send their request through NewRequest",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"files.GetBlameMetaData"},
		Predicates: []Predicate{NoMethodFor{Route: "HEAD /projects/:/repository/files/:/blame"}},
		Reason:     "client-go's RepositoryFilesService reads a file's blame with GET and has no method for the HEAD of the same route, so repository.file_blame_metadata sends it through NewRequest and reads the X-Gitlab-* headers as GetFileMetaData reads a file's",
	},
	{
		Category: CategoryUpstream,
		Sites: []string{
			"compliancepolicy.listCatalog", "compliancepolicy.listPolicies", "compliancepolicy.getPolicy",
			"compliancepolicy.createPolicy", "compliancepolicy.updatePolicy", "compliancepolicy.deletePolicy",
			"compliancepolicy.GetToolCallSnapshot",
		},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/security/policy_store/ai_tool_call_snapshot"},
			NoMethodFor{Route: "GET /security/policy_store/triggers"},
			NoMethodFor{Route: "GET /security/policy_store/actions"},
			NoMethodFor{Route: "GET /security/policy_store/rules"},
			NoMethodFor{Route: "GET /groups/:/security/policy_store"},
			NoMethodFor{Route: "POST /groups/:/security/policy_store"},
			NoMethodFor{Route: "GET /groups/:/security/policy_store/:"},
			NoMethodFor{Route: "PATCH /groups/:/security/policy_store/:"},
			NoMethodFor{Route: "DELETE /groups/:/security/policy_store/:"},
			NoMethodFor{Route: "GET /organizations/:/security/policy_store"},
			NoMethodFor{Route: "POST /organizations/:/security/policy_store"},
			NoMethodFor{Route: "GET /organizations/:/security/policy_store/:"},
			NoMethodFor{Route: "PATCH /organizations/:/security/policy_store/:"},
			NoMethodFor{Route: "DELETE /organizations/:/security/policy_store/:"},
			LacksKey{Type: "ListOptions", Key: "trigger_type"},
			LacksKey{Type: "ListOptions", Key: "lifecycle_state"},
			LacksKey{Type: "ListOptions", Key: "namespace_ids"},
		},
		Reason: "client-go models none of the policy store, the Ultimate experiment GitLab 19.3 added (ee/lib/api/govern/policies.rb): the three catalogs of triggers, actions and rule kinds, the list, read, create, update and delete of a group's and an organization's policies, and the snapshot of a project's AI agent tool call policies 19.7 added. The compliance_policy.store_* actions send each route through NewRequest, the listings with trigger_type, lifecycle_state and the organization's namespace_ids beside client-go's ListOptions, and decode the Govern entities into types of their own",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"duo.send", "duo.uploadSessionFile"},
		Predicates: []Predicate{
			NoMethodFor{Route: "POST /ai/duo_workflows/workflows"},
			NoMethodFor{Route: "POST /ai/duo_workflows/workflows/:/restart"},
			NoMethodFor{Route: "POST /ai/duo_workflows/workflows/:/resume"},
			NoMethodFor{Route: "GET /ai/duo_workflows/workflows/:/trace.jsonl"},
			NoMethodFor{Route: "GET /ai/duo_workflows/list_tools"},
			NoMethodFor{Route: "GET /ai/duo_workflows/workflows/agent_privileges"},
			NoMethodFor{Route: "POST /ai/duo_workflows/workflows/:/session_files"},
			NoMethodFor{Route: "GET /ai/duo_workflows/workflows/:/session_files/:"},
			NoMethodFor{Route: "GET /ai/duo_workflows/workflows/:/session_files/:/raw"},
			NoMethodFor{Route: "POST /chat/completions"},
			NoMethodFor{Route: "POST /ai/llm/git_command"},
			NoMethodFor{Route: "POST /code_suggestions/completions"},
			NoMethodFor{Route: "POST /code_suggestions/enabled"},
			NoMethodFor{Route: "POST /projects/:/ai_agent/identities"},
			NoMethodFor{Route: "POST /projects/:/ai_agent/sessions"},
			NoMethodFor{Route: "GET /projects/:/ai_agent/sessions"},
			NoMethodFor{Route: "PATCH /projects/:/ai_agent/sessions/:"},
			NoMethodFor{Route: "POST /projects/:/ai_agent/audit_events"},
			LacksKey{Type: "ListOptions", Key: "agent_type"},
			LacksKey{Type: "ListOptions", Key: "status"},
			LacksKey{Type: "ListOptions", Key: "created_after"},
			LacksKey{Type: "ListOptions", Key: "created_before"},
		},
		Reason: "client-go models no GitLab Duo route: the Duo Agent Platform's flows (ee/lib/api/ai/duo_workflows/workflows.rb), Duo Chat, the Git command helper, Code Suggestions and an external agent's sessions on a project (ee/lib/api/ai/external_agents/). The duo.* actions send each route through NewRequest in duo.send, the session listing with agent_type, status and its two creation bounds beside client-go's ListOptions, the session file upload its multipart form through UploadRequest in duo.uploadSessionFile, and decode the Workflow, Session and Identity entities into types of their own",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"virtualregistry.send"},
		Predicates: virtualRegistryPredicates(),
		Reason:     "client-go models none of the virtual registries (ee/lib/api/virtual_registries): a top-level group's container, Maven and npm registries, their upstreams and the links that order them, their caches and cache entries, the connection tests, the cleanup policy and the download through a Maven registry. The virtual_registry.* actions send each route through NewRequest, the upstream and cache entry listings with upstream_name and search beside client-go's ListOptions, and decode the VirtualRegistries entities into types of their own",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"runners.ListProjects"},
		Predicates: []Predicate{NoMethodFor{Route: "GET /runners/:/projects"}},
		Reason:     "client-go's RunnersService lists a runner's jobs and managers but has no method for GET /runners/:id/projects, the projects a runner is assigned to, so runner.projects sends it through NewRequest and decodes the BasicProjectDetails entity into client-go's Project",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"pipelineschedules.GetVariable"},
		Predicates: []Predicate{NoMethodFor{Route: "GET /projects/:/pipeline_schedules/:/variables/:"}},
		Reason:     "client-go's PipelineSchedulesService creates, edits and deletes a schedule variable but has no method for GET /projects/:id/pipeline_schedules/:pipeline_schedule_id/variables/:key, so pipeline.schedule_get_variable sends it through NewRequest and decodes the Ci::Variable entity into client-go's PipelineVariable",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"mergerequests.CreateCIConfig"},
		Predicates: []Predicate{NoMethodFor{Route: "POST /projects/:/create_ci_config"}},
		Reason:     "client-go has no method for POST /projects/:id/create_ci_config, the route GitLab's EE codebase mounts to open a merge request adding a CI/CD configuration, so merge_request.create_ci_config sends it through NewRequest and decodes the MergeRequest entity into client-go's MergeRequest, the keys it does not model read from the captured response",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"mergerequests.ListBlockees", "mergerequests.GetDependency"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/merge_requests/:/blockees"},
			NoMethodFor{Route: "GET /projects/:/merge_requests/:/blocks/:"},
		},
		Reason: "client-go's MergeRequestsService lists, creates and deletes a merge request's dependencies but has no method for GET /projects/:id/merge_requests/:merge_request_iid/blockees nor for the GET of one dependency at .../blocks/:block_id, so merge_request.blockees_list and merge_request.dependency_get send them through NewRequest and decode the MergeRequestDependency entity into client-go's, with the blocked merge request it does not model read off the capture",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"mergerequests.MergeRef"},
		Predicates: []Predicate{NoMethodFor{Route: "GET /projects/:/merge_requests/:/merge_ref"}},
		Reason:     "client-go has no method for GET /projects/:id/merge_requests/:merge_request_iid/merge_ref, which merges the source branch into refs/merge-requests/:iid/merge and answers its HEAD, so merge_request.merge_ref sends it through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"mergerequests.CodeReviewAnalytics"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /analytics/code_review"},
			LacksKey{Type: "ListOptions", Key: "project_id"},
			LacksKey{Type: "ListOptions", Key: "label_name"},
			LacksKey{Type: "ListOptions", Key: "milestone_title"},
			LacksKey{Type: "ListOptions", Key: "not"},
		},
		Reason: "client-go has no method for GET /analytics/code_review, the Code Review Analytics list GitLab's EE codebase mounts, so merge_request.code_review_analytics sends it through NewRequest with the project, the label and milestone filters and their not[] negations beside client-go's ListOptions",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"mrapprovals.rawGetApprovalRule", "mrapprovals.GetMRSettings"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/merge_requests/:/approval_rules/:"},
			NoMethodFor{Route: "GET /projects/:/merge_requests/:/approval_settings"},
		},
		Reason: "client-go's MergeRequestApprovalsService lists, creates, updates and deletes a merge request's approval rules but has no method for the GET of one rule nor for GET /projects/:id/merge_requests/:merge_request_iid/approval_settings, so merge_request.approval_rule_get and merge_request.approval_settings_mr_get send them through NewRequest, the rule decoding into mrapprovals' own rule as the list does",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"issues.Clone", "issues.UserAgentDetail"},
		Predicates: []Predicate{
			NoMethodFor{Route: "POST /projects/:/issues/:/clone"},
			NoMethodFor{Route: "GET /projects/:/issues/:/user_agent_detail"},
		},
		Reason: "client-go's IssuesService moves an issue but has no method for POST /projects/:id/issues/:issue_iid/clone, nor for GET /projects/:id/issues/:issue_iid/user_agent_detail, so issue.clone and issue.user_agent_detail send their request through NewRequest, the clone decoding the Issue entity into client-go's Issue",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"issues.ListMetricImages", "issues.UploadMetricImage", "issues.UpdateMetricImage", "issues.DeleteMetricImage"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/issues/:/metric_images"},
			NoMethodFor{Route: "POST /projects/:/issues/:/metric_images"},
			NoMethodFor{Route: "PUT /projects/:/issues/:/metric_images/:"},
			NoMethodFor{Route: "DELETE /projects/:/issues/:/metric_images/:"},
		},
		Reason: "client-go's AlertManagementService manages an alert's metric images and nothing models an incident's, the four routes of /projects/:id/issues/:issue_iid/metric_images GitLab's Enterprise Edition mounts, so issue.metric_image_list, metric_image_update and metric_image_delete send their request through NewRequest and issue.metric_image_upload its multipart form through UploadRequest, decoding the IssuableMetricImage entity into client-go's MetricImage",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"issuediscussions.ListNotes", "issuediscussions.GetNote", "issuediscussions.Resolve"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/issues/:/discussions/:/notes"},
			NoMethodFor{Route: "GET /projects/:/issues/:/discussions/:/notes/:"},
			NoMethodFor{Route: "PUT /projects/:/issues/:/discussions/:"},
		},
		Reason: "client-go models the writes of an issue discussion's notes and neither read, GET /projects/:id/issues/:noteable_id/discussions/:discussion_id/notes and its /:note_id, and resolves a merge request's discussion and not an issue's, PUT /projects/:id/issues/:noteable_id/discussions/:discussion_id, so issue.discussion_note_list, issue.discussion_note_get and issue.discussion_resolve send their request through NewRequest",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"resourceevents.GetIssueWeightEvent"},
		Predicates: []Predicate{NoMethodFor{Route: "GET /projects/:/issues/:/resource_weight_events/:"}},
		Reason:     "client-go's ResourceWeightEventsService lists an issue's weight events and reads none of them, so issue.event_issue_weight_get sends GET /projects/:id/issues/:eventable_id/resource_weight_events/:event_id through NewRequest and reads the weight off the captured answer as the list does",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"packages.PipelineList", "packages.FileDownload"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/packages/:/pipelines"},
			NoMethodFor{Route: "GET /projects/:/packages/:/package_files/:/download"},
		},
		Reason: "client-go's PackagesService lists a package's files and deletes them but has no method for GET /projects/:id/packages/:package_id/pipelines, nor for the download of a package file by its ID, GET /projects/:id/packages/:package_id/package_files/:package_file_id/download, so package.pipeline_list and package.file_download send their request through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"debiandistributions.list", "debiandistributions.send", "debiandistributions.readKey", "debiandistributions.remove"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/debian_distributions"},
			NoMethodFor{Route: "POST /projects/:/debian_distributions"},
			NoMethodFor{Route: "GET /projects/:/debian_distributions/:"},
			NoMethodFor{Route: "PUT /projects/:/debian_distributions/:"},
			NoMethodFor{Route: "DELETE /projects/:/debian_distributions/:"},
			NoMethodFor{Route: "GET /projects/:/debian_distributions/:/key.asc"},
			NoMethodFor{Route: "GET /groups/:/-/debian_distributions"},
			NoMethodFor{Route: "POST /groups/:/-/debian_distributions"},
			NoMethodFor{Route: "GET /groups/:/-/debian_distributions/:"},
			NoMethodFor{Route: "PUT /groups/:/-/debian_distributions/:"},
			NoMethodFor{Route: "DELETE /groups/:/-/debian_distributions/:"},
			NoMethodFor{Route: "GET /groups/:/-/debian_distributions/:/key.asc"},
		},
		Reason: "client-go models none of the twelve Debian distribution routes of a project and a group, so the package.debian_distribution_* and package.group_debian_distribution_* actions send each request through NewRequest, the distribution decoding into the package's own type and the key read as the plain text GitLab answers",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"workitemrelations.get"},
		Predicates: workItemRelationRoutes(),
		Reason:     "client-go's work item REST service is unexported and models only the read of one work item, so the twenty-seven relation lists of a project's, a namespace's and a group's work item (issue.work_item_*_list, issue.namespace_work_item_*_list and issue.group_work_item_*_list) send each GET through NewRequest, the rows decoding into the package's own types",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"workitemchildren.list", "workitemchildren.reorder"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/-/work_items/:/children"},
			NoMethodFor{Route: "PUT /projects/:/-/work_items/:/children/:"},
			NoMethodFor{Route: "GET /namespaces/:/-/work_items/:/children"},
			NoMethodFor{Route: "PUT /namespaces/:/-/work_items/:/children/:"},
		},
		Reason: "client-go's work item REST service is unexported and models only the read of one work item, so issue.work_item_child_list and child_reorder and their namespace twins send the list and the reorder of a work item's children through NewRequest, the children decoding into the package's own type",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"packageformats.fetch", "packageformats.ping", "packageformats.symbolCoordinates"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/packages/maven/:/:"},
			NoMethodFor{Route: "GET /groups/:/-/packages/maven/:/:"},
			NoMethodFor{Route: "GET /packages/maven/:/:"},
			NoMethodFor{Route: "GET /projects/:/packages/pypi/files/:/:"},
			NoMethodFor{Route: "GET /groups/:/-/packages/pypi/files/:/:"},
			NoMethodFor{Route: "GET /projects/:/packages/npm/:/-/:"},
			NoMethodFor{Route: "GET /projects/:/packages/composer/archives/:"},
			NoMethodFor{Route: "GET /projects/:/packages/cargo/:/:/download"},
			NoMethodFor{Route: "GET /projects/:/packages/helm/:/charts/:"},
			NoMethodFor{Route: "GET /projects/:/packages/nuget/download/:/:/:"},
			NoMethodFor{Route: "GET /projects/:/packages/rpm/:/:"},
			NoMethodFor{Route: "GET /projects/:/packages/rubygems/gems/:"},
			NoMethodFor{Route: "GET /projects/:/packages/debian/pool/:/:/:/:/:"},
			NoMethodFor{Route: "GET /groups/:/-/packages/debian/pool/:/:/:/:/:/:"},
			NoMethodFor{Route: "GET /projects/:/packages/terraform/modules/:/:"},
			NoMethodFor{Route: "GET /projects/:/packages/terraform/modules/:/:/:"},
			NoMethodFor{Route: "GET /packages/terraform/modules/v1/:/:/:/:/download"},
			NoMethodFor{Route: "GET /packages/terraform/modules/v1/:/:/:/:/file"},
			NoMethodFor{Route: "GET /projects/:/dependency_proxy/packages/maven/:/:"},
			NoMethodFor{Route: "GET /projects/:/dependency_proxy/packages/npm/:/-/:"},
			NoMethodFor{Route: "GET /projects/:/packages/conan/v1/files/:/:/:/:/:/export/:"},
			NoMethodFor{Route: "GET /projects/:/packages/conan/v1/files/:/:/:/:/:/package/:/:/:"},
			NoMethodFor{Route: "GET /packages/conan/v1/files/:/:/:/:/:/export/:"},
			NoMethodFor{Route: "GET /packages/conan/v1/files/:/:/:/:/:/package/:/:/:"},
			NoMethodFor{Route: "GET /projects/:/packages/conan/v2/conans/:/:/:/:/revisions/:/files/:"},
			NoMethodFor{Route: "GET /projects/:/packages/conan/v2/conans/:/:/:/:/revisions/:/packages/:/revisions/:/files/:"},
			NoMethodFor{Route: "GET /projects/:/packages/conan/v1/ping"},
			NoMethodFor{Route: "GET /packages/conan/v1/ping"},
			NoMethodFor{Route: "GET /projects/:/packages/nuget/index"},
			NoMethodFor{Route: "GET /groups/:/-/packages/nuget/index"},
			NoMethodFor{Route: "GET /projects/:/packages/nuget/v2"},
			NoMethodFor{Route: "GET /groups/:/-/packages/nuget/v2"},
			NoMethodFor{Route: "GET /projects/:/packages/nuget/v2/$metadata"},
			NoMethodFor{Route: "GET /groups/:/-/packages/nuget/v2/$metadata"},
			NoMethodFor{Route: "GET /projects/:/packages/nuget/v2/FindPackagesById()"},
			NoMethodFor{Route: "GET /projects/:/packages/nuget/v2/Packages()"},
			NoMethodFor{Route: "GET /projects/:/packages/nuget/symbolfiles/:/:/:"},
			NoMethodFor{Route: "GET /groups/:/-/packages/nuget/symbolfiles/:/:/:"},
		},
		Reason: "client-go's PackagesService and GenericPackagesService model the packages API and the generic registry, and no format's own download route, the NuGet feed's service indexes, OData documents and symbol files, nor the Conan ping, so the package format actions send each GET through NewRequest, authenticated the way the route reads (the client's header, the token as a Bearer, or the token through HTTP Basic), the symbol download with the Symbolchecksum header GitLab requires, which no client-go option carries",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"projectimportexport.sendJSON", "projectimportexport.RelationImport"},
		Predicates: slices.Concat(
			[]Predicate{
				NoMethodFor{Route: "POST /projects/:/export_relations"},
				NoMethodFor{Route: "GET /projects/:/export_relations/status"},
				NoMethodFor{Route: "GET /projects/:/export_relations/download"},
				NoMethodFor{Route: "POST /projects/import-relation"},
				NoMethodFor{Route: "GET /projects/:/relation-imports"},
				NoMethodFor{Route: "POST /projects/remote-import"},
				NoMethodFor{Route: "POST /projects/remote-import-s3"},
				NoMethodFor{Route: "POST /projects/:/import/git"},
			},
			lacksKeys("ImportFileOptions",
				"namespace_id", "namespace_path", "url", "region", "bucket_name", "file_key", "access_key_id", "secret_access_key"),
		),
		Reason: "client-go models a project's export and its import from a file and none of its relations export, its relation import, its import from a URL or an S3 bucket nor the import of a Git repository into it, so the project.relations_export_*, relation_import*, import_from_url, import_from_s3 and import_git actions send each request through NewRequest, the relation import's archive through UploadRequest. " +
			"The two remote imports take the params the import from a file does (lib/api/project_import.rb), so their bodies embed ImportFileOptions and carry beside it the namespace_id and namespace_path it does not model and their own source: url, or the bucket's region, bucket_name, file_key, access_key_id and secret_access_key",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"groupimportexport.ImportFile"},
		Replaces:   []string{"GroupImportExport.ImportFile"},
		Predicates: []Predicate{FieldKind{Type: "GroupImportFileOptions", Field: "File", Kind: "*string"}},
		Reason:     "client-go's GroupImportExport.ImportFile takes the archive as a path, opens it again itself and copies all of it into memory, so the upload ceiling could hold only against the size the path's check read, never a file that grows after it (issue 2001); group.group_import_file opens the checked archive and sends it through UploadRequest behind a reader that fails one byte past the ceiling",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"projects.sendProjectRequest"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/approval_settings"},
			NoMethodFor{Route: "POST /projects/:/approval_settings/rules"},
			NoMethodFor{Route: "PUT /projects/:/approval_settings/rules/:"},
			NoMethodFor{Route: "DELETE /projects/:/approval_settings/rules/:"},
			NoMethodFor{Route: "GET /projects/:/hooks/:/events"},
			NoMethodFor{Route: "POST /projects/:/hooks/:/events/:/resend"},
			NoMethodFor{Route: "GET /projects/:/share_locations"},
			NoMethodFor{Route: "GET /projects/:/transfer_locations"},
			NoMethodFor{Route: "POST /projects/:/import_project_members/:"},
			NoMethodFor{Route: "POST /projects/:/repository_size"},
		},
		Reason: "client-go models a project's approval rules and hooks and none of its approval settings API, a hook's delivered events and their resend, the groups and namespaces it can be shared with and transferred to, the import of another project's members nor the recalculation of its repository size, so the project.approval_setting_*, hook_event_*, share_location_list, transfer_location_list, member_import and repository_size_recalculate actions send each request through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"integrations.List"},
		Replaces: []string{"Services.ListServices"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/integrations"},
			LacksKey{Type: "Integration", Key: "filter"},
		},
		Reason: "client-go lists a project's integrations only through Services.ListServices, which sends GET /projects/:id/services, the spelling GitLab keeps as a deprecated alias, and models the /integrations spelling for a group alone, so project.integration_list sends GET /projects/:id/integrations through NewRequest, and reads the filter GitLab 19.7 added to a chat integration, which Integration does not model",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"integrations.SetIntegration", "integrations.SetGroupIntegration", "integrations.GetGroupIntegration"},
		Predicates: []Predicate{LacksKey{Type: "Integration", Key: "filter"}},
		Reason:     "the three dispatch on the slug with one request each rather than one client-go method per integration, and read the filter GitLab 19.7 added to a chat integration into their own answer type, since Integration does not model it",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"integrations.SubscribeJiraConnect", "integrations.downloadGoogleCloudScript"},
		Predicates: []Predicate{
			NoMethodFor{Route: "POST /integrations/jira_connect/subscriptions"},
			NoMethodFor{Route: "GET /projects/:/google_cloud/setup/integrations.sh"},
			NoMethodFor{Route: "GET /projects/:/google_cloud/setup/runner_deployment_project.sh"},
		},
		Reason: "client-go models neither the GitLab for Jira Cloud subscription nor the two Google Cloud setup scripts, so project.jira_connect_subscribe, google_cloud_integration_script and google_cloud_runner_script send each request through NewRequest, the scripts under the download ceiling",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"pages.VerifyDomain", "pages.CheckAccess"},
		Predicates: []Predicate{
			NoMethodFor{Route: "PUT /projects/:/pages/domains/:/verify"},
			NoMethodFor{Route: "GET /projects/:/pages_access"},
		},
		Reason: "client-go models a project's Pages domains and settings and neither the verification of a domain nor the Pages access check, so project.pages_domain_verify and pages_access send their request through NewRequest",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"dependencyfirewall.GetEnablement"},
		Predicates: []Predicate{NoMethodFor{Route: "GET /projects/:/dependency_firewall/enablement"}},
		Reason:     "client-go models the Dependency Firewall evaluation and not its enablement read, so project.dependency_firewall_enablement sends it through NewRequest",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"dependencyfirewall.EvaluateCache"},
		Predicates: []Predicate{NoMethodFor{Route: "POST /projects/:/dependency_firewall/evaluate_cache"}},
		Reason:     "client-go models the Dependency Firewall evaluation of one package and not the evaluation of a job's cached packages GitLab 19.7 added, so project.dependency_firewall_evaluate_cache sends it through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"importservice.ImportFromGitHub", "importservice.RestoreGitHubUpdates"},
		Predicates: []Predicate{
			NoMethodFor{Route: "POST /projects/:/import/github/sync/restore"},
			LacksKey{Type: "ImportRepositoryFromGitHubOptionalStagesOptions", Key: "continuous_sync"},
			FieldKind{Type: "ImportRepositoryFromGitHubOptions", Field: "OptionalStages", Kind: "ImportRepositoryFromGitHubOptionalStagesOptions"},
		},
		Reason: "client-go's ImportService models neither the continuous_sync stage of a GitHub import nor the restore of the updates it keeps, both added in GitLab 19.7 (lib/api/import_github.rb, ee/lib/ee/api/import_github.rb), so admin.import_github sets the stage in the body client-go built and admin.import_restore_github_updates sends its request through NewRequest",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"secretsmanager.CreateProjectAccessToken"},
		Predicates: []Predicate{NoMethodFor{Route: "POST /projects/:/secrets_manager/access_token"}},
		Reason:     "client-go does not model the Secrets Manager API, so project.secrets_manager_token_create sends POST /projects/:id/secrets_manager/access_token through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"vulnerabilities.ListIssueLinks", "vulnerabilities.CreateIssueLink", "vulnerabilities.DeleteIssueLink"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /vulnerabilities/:/issue_links"},
			NoMethodFor{Route: "POST /vulnerabilities/:/issue_links"},
			NoMethodFor{Route: "DELETE /vulnerabilities/:/issue_links/:"},
		},
		Reason: "client-go models an issue's links and none of a vulnerability's, the three routes of /vulnerabilities/:id/issue_links GitLab's Enterprise Edition mounts, so vulnerability.issue_link_list, issue_link_create and issue_link_delete send their request through NewRequest, decoding the VulnerabilityRelatedIssue and VulnerabilityIssueLink entities into types of the package's own",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"vulnerabilities.UpdateAIDetection"},
		Predicates: []Predicate{NoMethodFor{Route: "POST /vulnerabilities/:/flags/ai_detection"}},
		Reason:     "client-go has no method for POST /vulnerabilities/:vulnerability_id/flags/ai_detection, the experiment that records an AI false positive detection result, so vulnerability.ai_detection_update sends it through NewRequest and reads the status GitLab answers to tell a new flag from an updated one",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"vulnerabilities.ListNotes", "vulnerabilities.doNote", "vulnerabilities.DeleteNote"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/vulnerabilities/:/notes"},
			NoMethodFor{Route: "GET /projects/:/vulnerabilities/:/notes/:"},
			NoMethodFor{Route: "POST /projects/:/vulnerabilities/:/notes"},
			NoMethodFor{Route: "PUT /projects/:/vulnerabilities/:/notes/:"},
			NoMethodFor{Route: "DELETE /projects/:/vulnerabilities/:/notes/:"},
			LacksKey{Type: "ListOptions", Key: "activity_filter"},
		},
		Reason: "client-go's NotesService models the notes of an issue, a merge request, a snippet and an epic and not those of a vulnerability, which lib/api/notes.rb mounts for it in GitLab's Enterprise Edition, so vulnerability.note_list, note_get, note_create, note_update and note_delete send their request through NewRequest, decoding the Note entity into client-go's Note; the listing's query carries the activity filter beside client-go's ListOptions, which holds the page, the order and the sort",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"workitemnotes.listNotes", "workitemnotes.doNote", "workitemnotes.removeNote"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/-/work_items/:/notes"},
			NoMethodFor{Route: "POST /projects/:/-/work_items/:/notes"},
			NoMethodFor{Route: "GET /projects/:/-/work_items/:/notes/:"},
			NoMethodFor{Route: "PUT /projects/:/-/work_items/:/notes/:"},
			NoMethodFor{Route: "DELETE /projects/:/-/work_items/:/notes/:"},
			NoMethodFor{Route: "GET /namespaces/:/-/work_items/:/notes"},
			NoMethodFor{Route: "POST /namespaces/:/-/work_items/:/notes"},
			NoMethodFor{Route: "GET /namespaces/:/-/work_items/:/notes/:"},
			NoMethodFor{Route: "PUT /namespaces/:/-/work_items/:/notes/:"},
			NoMethodFor{Route: "DELETE /namespaces/:/-/work_items/:/notes/:"},
		},
		Reason: "client-go keeps its work item REST service unexported (WorkItemsREST is commented out of the client) and models none of the notes routes of a project's or a namespace's work item, which lib/api/work_items/notes.rb mounts behind the work_item_rest_api flag, so issue.work_item_note_* and issue.namespace_work_item_note_* send each request through NewRequest, decoding the Note entity into client-go's Note and the listing's cursor from the Link header GitLab writes",
	},
	{
		Category: CategoryUpstream,
		Sites: []string{
			"workitemdiscussions.listThreads", "workitemdiscussions.doThread",
			"workitemdiscussions.listThreadNotes", "workitemdiscussions.doThreadNote", "workitemdiscussions.removeThreadNote",
		},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/-/work_items/:/discussions"},
			NoMethodFor{Route: "POST /projects/:/-/work_items/:/discussions"},
			NoMethodFor{Route: "GET /projects/:/-/work_items/:/discussions/:"},
			NoMethodFor{Route: "PUT /projects/:/-/work_items/:/discussions/:"},
			NoMethodFor{Route: "GET /projects/:/-/work_items/:/discussions/:/notes"},
			NoMethodFor{Route: "POST /projects/:/-/work_items/:/discussions/:/notes"},
			NoMethodFor{Route: "GET /projects/:/-/work_items/:/discussions/:/notes/:"},
			NoMethodFor{Route: "PUT /projects/:/-/work_items/:/discussions/:/notes/:"},
			NoMethodFor{Route: "DELETE /projects/:/-/work_items/:/discussions/:/notes/:"},
			NoMethodFor{Route: "GET /namespaces/:/-/work_items/:/discussions"},
			NoMethodFor{Route: "POST /namespaces/:/-/work_items/:/discussions"},
			NoMethodFor{Route: "GET /namespaces/:/-/work_items/:/discussions/:"},
			NoMethodFor{Route: "PUT /namespaces/:/-/work_items/:/discussions/:"},
			NoMethodFor{Route: "GET /namespaces/:/-/work_items/:/discussions/:/notes"},
			NoMethodFor{Route: "POST /namespaces/:/-/work_items/:/discussions/:/notes"},
			NoMethodFor{Route: "GET /namespaces/:/-/work_items/:/discussions/:/notes/:"},
			NoMethodFor{Route: "PUT /namespaces/:/-/work_items/:/discussions/:/notes/:"},
			NoMethodFor{Route: "DELETE /namespaces/:/-/work_items/:/discussions/:/notes/:"},
			NoMethodFor{Route: "PUT /groups/:/-/work_items/:/discussions/:"},
		},
		Reason: "client-go keeps its work item REST service unexported and models none of the discussion routes of a work item, which lib/api/work_items/discussions.rb and discussion_notes.rb mount behind the work_item_rest_api flag, so issue.work_item_discussion_*, issue.namespace_work_item_discussion_* and issue.group_work_item_discussion_resolve send each request through NewRequest, decoding the Discussion and Note entities into client-go's types with what the captured answer adds",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"vulnerabilities.doExport", "vulnerabilities.doArchiveExport", "vulnerabilities.downloadExportFile"},
		Predicates: []Predicate{
			NoMethodFor{Route: "POST /security/projects/:/vulnerability_exports"},
			NoMethodFor{Route: "POST /security/groups/:/vulnerability_exports"},
			NoMethodFor{Route: "POST /security/vulnerability_exports"},
			NoMethodFor{Route: "GET /security/vulnerability_exports/:"},
			NoMethodFor{Route: "GET /security/vulnerability_exports/:/download"},
			NoMethodFor{Route: "POST /security/projects/:/vulnerability_archive_exports"},
			NoMethodFor{Route: "GET /security/vulnerability_archive_exports/:"},
			NoMethodFor{Route: "GET /security/vulnerability_archive_exports/:/download"},
		},
		Reason: "client-go models no vulnerability export nor archive export, the eight routes under /security GitLab's Enterprise Edition mounts, so vulnerability.export_project_create, export_group_create, export_instance_create, export_get and export_download and vulnerability.archive_export_create, archive_export_get and archive_export_download send their request through NewRequest, the downloads read whole under the download ceiling",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"vulnerabilities.ListOccurrenceVulnerabilities"},
		Predicates: []Predicate{NoMethodFor{Route: "GET /occurrences/vulnerabilities"}},
		Reason:     "client-go has no method for GET /occurrences/vulnerabilities, which lists the vulnerabilities of a dependency occurrence, so vulnerability.occurrence_list sends it through NewRequest, decoding the DependenciesVulnerabilities entity into a type of the package's own",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"vulnerabilities.ScanSAST"},
		Predicates: []Predicate{NoMethodFor{Route: "POST /projects/:/security_scans/sast/:"}},
		Reason:     "client-go has no method for POST /projects/:id/security_scans/sast/:sast_endpoint, the GitLab.com experiment that relays a file's content to the SAST scanner service, so vulnerability.sast_scan sends it through NewRequest and passes the scanner's answer through",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"awardemoji.listEpicAwards", "awardemoji.doEpicAward", "awardemoji.DeleteEpicAwardEmoji", "awardemoji.DeleteEpicNoteAwardEmoji"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /groups/:/epics/:/award_emoji"},
			NoMethodFor{Route: "GET /groups/:/epics/:/award_emoji/:"},
			NoMethodFor{Route: "POST /groups/:/epics/:/award_emoji"},
			NoMethodFor{Route: "DELETE /groups/:/epics/:/award_emoji/:"},
			NoMethodFor{Route: "GET /groups/:/epics/:/notes/:/award_emoji"},
			NoMethodFor{Route: "GET /groups/:/epics/:/notes/:/award_emoji/:"},
			NoMethodFor{Route: "POST /groups/:/epics/:/notes/:/award_emoji"},
			NoMethodFor{Route: "DELETE /groups/:/epics/:/notes/:/award_emoji/:"},
		},
		Reason: "client-go's AwardEmojiService models the award emoji of an issue, a merge request and a snippet and their notes, all under /projects, and none of a group epic's, which lib/api/award_emoji.rb mounts for the Epic awardable in GitLab's Enterprise Edition, so group.emoji_epic_* and group.emoji_epic_note_* send their request through NewRequest and decode client-go's AwardEmoji, the image URL read from the captured answer as for the other awardables",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"epics.ListRelated", "epics.doRelatedEpicLink", "epics.ListRelatedLinks"},
		Predicates: slices.Concat(
			[]Predicate{
				NoMethodFor{Route: "GET /groups/:/epics/:/related_epics"},
				NoMethodFor{Route: "POST /groups/:/epics/:/related_epics"},
				NoMethodFor{Route: "DELETE /groups/:/epics/:/related_epics/:"},
				NoMethodFor{Route: "GET /groups/:/related_epic_links"},
			},
			lacksKeys("Epic", epicKeysUnmodeled...),
			lacksKeys("Epic", "author.locked", "author.public_email"),
			lacksKeys("Epic", "related_epic_link_id", "link_type", "link_created_at", "link_updated_at"),
			lacksKeys("ListOptions", "CreatedAfter", "CreatedBefore", "UpdatedAfter", "UpdatedBefore"),
			[]Predicate{FieldKind{Type: "Epic", Field: "Labels", Kind: "[]string"}},
		),
		Reason: "client-go models no related epic link, the four routes ee/lib/api/related_epic_links.rb mounts, so group.epic_related_list, create and delete and group.epic_related_link_list send their request through NewRequest, decoding the RelatedEpic and RelatedEpicLink entities into types of the package's own built on epics.epicAPI, the full REST epic with the keys client-go's Epic omits, the related epic's four link keys beside it; the group listing's query carries the four time bounds beside client-go's ListOptions, which holds the page",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"epics.CreateTodo"},
		Predicates: []Predicate{NoMethodFor{Route: "POST /groups/:/epics/:/todo"}},
		Reason:     "client-go's IssuesService and MergeRequestsService model the to-do of an issue and of a merge request, and nothing models the one lib/api/todos.rb mounts for a group epic, so group.epic_todo_create sends it through NewRequest and decodes client-go's Todo, answering GitLab's 304 for a to-do the caller already has as already_pending",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"resourceevents.ListGroupEpicStateEvents", "resourceevents.GetGroupEpicStateEvent"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /groups/:/epics/:/resource_state_events"},
			NoMethodFor{Route: "GET /groups/:/epics/:/resource_state_events/:"},
		},
		Reason: "client-go's ResourceStateEventsService models the state events of an issue and of a merge request and not those lib/api/resource_state_events.rb mounts for a group epic, so group.event_epic_state_list and get send their request through NewRequest and decode client-go's StateEvent",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"epicdiscussions.Resolve"},
		Predicates: []Predicate{
			NoMethodFor{Route: "PUT /groups/:/epics/:/discussions/:"},
			LacksKey{Type: "Note", Key: "imported"},
		},
		Reason: "client-go's DiscussionsService resolves a merge request thread and models no epic discussion route, so group.epic_discussion_resolve sends the PUT lib/api/discussions.rb mounts for the Epic noteable through NewRequest and decodes client-go's Discussion, reading from the same answer the imported flag of each note, which GitLab's Note entity exposes and client-go's Note lacks; the other epic discussion actions take the work item GraphQL API, which resolves no epic thread",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"groupepicboards.ListLists", "groupepicboards.GetList"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /groups/:/epic_boards/:/lists"},
			NoMethodFor{Route: "GET /groups/:/epic_boards/:/lists/:"},
			LacksKey{Type: "BoardList", Key: "list_type"},
			LacksKey{Type: "BoardList", Key: "collapsed"},
		},
		Reason: "client-go's GroupEpicBoardsService models the boards and not their lists, which ee/lib/api/epic_boards.rb mounts, so group.epic_board_list_list and get send their request through NewRequest and decode the package's boardListAPI, which adds the list_type and collapsed keys BoardList lacks",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"groups.TransferToOrganization"},
		Predicates: []Predicate{NoMethodFor{Route: "POST /groups/:/transfer_to_organization"}},
		Reason:     "client-go models no organization route, the experiment lib/api/groups.rb mounts to move a group into an organization among them, so group.transfer_to_organization sends it through NewRequest and decodes client-go's Group with the detail keys read from the captured answer",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"groups.groupProjectsIDBounds"},
		Predicates: lacksKeys("ListGroupProjectsOptions", "id_after", "id_before"),
		Reason:     "ListGroupProjectsOptions models neither id_after nor id_before, the filters GitLab 19.7 added to GET /groups/:id/projects (lib/api/groups.rb), so group.projects adds them to the query through a request option, each only when set",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"groups.CertClusterDiscover"},
		Predicates: []Predicate{NoMethodFor{Route: "GET /discover-cert-based-clusters"}},
		Reason:     "client-go has no method for GET /discover-cert-based-clusters, the temporary route lib/api/cluster_discovery.rb mounts to find the certificate-based clusters left in a group's hierarchy, so group.cert_cluster_discover sends it through NewRequest and decodes the two maps of the DiscoveredClusters entity into a type of the package's own",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"groups.HookEventList"},
		Predicates: []Predicate{NoMethodFor{Route: "GET /groups/:/hooks/:/events"}, LacksKey{Type: "ListOptions", Key: "Status"}},
		Reason:     "client-go's GroupHooks resend one delivered event and list none, so group.hook_event_list sends GET /groups/:id/hooks/:hook_id/events, which lib/api/hooks/events.rb mounts, through NewRequest, the status filter beside client-go's ListOptions, decoding the WebHookLog entity into a type of the package's own",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"groupmembers.doOverride", "groupmembers.sendNoContent", "groupmembers.ListPending", "groupmembers.ListBillableIndirect"},
		Predicates: []Predicate{
			NoMethodFor{Route: "POST /groups/:/members/:/override"},
			NoMethodFor{Route: "DELETE /groups/:/members/:/override"},
			NoMethodFor{Route: "PUT /groups/:/members/:/approve"},
			NoMethodFor{Route: "POST /groups/:/members/approve_all"},
			NoMethodFor{Route: "GET /groups/:/pending_members"},
			NoMethodFor{Route: "PUT /groups/:/members/:/state"},
			NoMethodFor{Route: "GET /groups/:/billable_members/:/indirect"},
		},
		Reason: "client-go's GroupMembersService and Groups model the members, the billable members and their direct memberships, and none of the seven member routes ee/lib/ee/api/members.rb mounts for the LDAP override, the approval of members awaiting it, the pending members, a user's membership state and a billable member's indirect memberships, so the group.group_member_override_*, approve, approve_all, state_update, pending_member_list and billable_member_indirect_list actions send their request through NewRequest, decoding client-go's GroupMember and BillableUserMembership and the PendingMember entity into a type of the package's own",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"dependencies.postNamespaceExport"},
		Predicates: []Predicate{
			NoMethodFor{Route: "POST /projects/:/dependency_list_exports"},
			NoMethodFor{Route: "POST /groups/:/dependency_list_exports"},
			LacksKey{Type: "DependencyListExport", Key: "status"},
			LacksKey{Type: "DependencyListExport", Key: "export_type"},
			LacksKey{Type: "DependencyListExport", Key: "send_email"},
			LacksKey{Type: "DependencyListExport", Key: "expires_at"},
		},
		Reason: "client-go models only the pipeline's dependency list export, and its DependencyListExport none of status, export_type, send_email and expires_at, so dependency.project_export_create and dependency.group_export_create post a project's and a group's export through NewRequest and decode the whole export entity themselves",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"fixture.listGroupHookEvents"},
		Predicates: []Predicate{NoMethodFor{Route: "GET /groups/:/hooks/:/events"}},
		Reason:     "client-go has no method that lists a group hook's events, so the e2e fixture reads them through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"common.uploadModelFile"},
		Predicates: []Predicate{
			NoMethodFor{Route: "PUT /projects/:/packages/ml_models/:/files/:"},
			NoMethodFor{Route: "PUT /projects/:/packages/ml_models/:/files/:/:"},
		},
		Reason: "client-go has no method that uploads a file into a model version's package, so the model registry scenario puts the file through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"ee.enablePolicyStoreSetting", "ee.deleteOrganizationPolicy"},
		Predicates: []Predicate{
			LacksKey{Type: "Settings", Key: "policy_store_experiment_enabled"},
			LacksKey{Type: "UpdateSettingsOptions", Key: "policy_store_experiment_enabled"},
			NoMethodFor{Route: "DELETE /organizations/:/security/policy_store/:"},
		},
		Reason: "client-go's Settings and UpdateSettingsOptions do not model policy_store_experiment_enabled, the application setting that turns the policy store experiment on, and client-go has no method for the delete of an organization's policy, so the policy store scenario reads and writes the setting and deletes the policy it created through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"common.pinOfflineSetting"},
		Predicates: []Predicate{
			LacksKey{Type: "Settings", Key: "offline_transfer_exports_enabled"},
			LacksKey{Type: "UpdateSettingsOptions", Key: "offline_transfer_exports_enabled"},
			LacksKey{Type: "Settings", Key: "offline_transfer_imports_enabled"},
			LacksKey{Type: "UpdateSettingsOptions", Key: "offline_transfer_imports_enabled"},
		},
		Reason: "client-go's Settings and UpdateSettingsOptions model neither offline_transfer_exports_enabled nor offline_transfer_imports_enabled, the application settings GitLab serves the offline transfers behind, so the offline export and import scenarios read and write them through NewRequest",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"toolutil.PaginationRequestOption"},
		Predicates: takesNoOptions(pagedWithoutOptions...),
		Reason:     "seventeen client-go methods of a paginated list take no options struct, so every action that lists through one writes page and per_page into the query through a request option, without which it could only ever ask for the first page",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"uploads.listQueryParameters"},
		Predicates: []Predicate{TakesNoOptions{Method: "ProjectMarkdownUploads.ListProjectMarkdownUploads"}},
		Reason:     "ListProjectMarkdownUploads takes no options, so the upload list writes its paging and ordering into the query through a request option",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"groupsshcerts.listQueryParameters"},
		Predicates: []Predicate{TakesNoOptions{Method: "GroupSSHCertificates.ListGroupSSHCertificates"}},
		Reason:     "ListGroupSSHCertificates takes no options, so the certificate list writes its paging into the query through a request option",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"terraformstates.lockInfoBody"},
		Predicates: []Predicate{TakesNoOptions{Method: "TerraformStates.Lock"}},
		Reason:     "TerraformStates.Lock takes no options and sends no body, and GitLab refuses a lock without the seven keys of terraform's lock info with 400, so admin.terraform_state_lock writes the lock info into the body through a request option",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"terraformstates.lockIDQuery"},
		Predicates: []Predicate{TakesNoOptions{Method: "TerraformStates.Unlock"}},
		Reason:     "TerraformStates.Unlock takes no options, so admin.terraform_state_unlock writes the lock ID GitLab matches the lock against into the query through a request option, only when the caller gives one; admin.terraform_state_write sends the same option",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"terraformstates.Write"},
		Predicates: []Predicate{NoMethodFor{Route: "POST /projects/:/terraform/state/:"}},
		Reason:     "client-go models the download of a Terraform state but not its write, POST /projects/:id/terraform/state/:name, the request terraform's HTTP backend sends on apply, so admin.terraform_state_write sends the state document through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"terraformstates.sendRule"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/terraform/state_protection_rules"},
			NoMethodFor{Route: "POST /projects/:/terraform/state_protection_rules"},
			NoMethodFor{Route: "PATCH /projects/:/terraform/state_protection_rules/:"},
			NoMethodFor{Route: "DELETE /projects/:/terraform/state_protection_rules/:"},
		},
		Reason: "client-go models none of a project's Terraform state protection rules (lib/api/terraform/state_protection_rules.rb), so the admin.terraform_state_protection_rule_* actions send each route through NewRequest and decode the rule into a type of their own",
	},
	{
		Category: CategoryUpstream,
		Unseen:   []string{"terraformstates.getState", "terraformstates.listPage"},
		Predicates: []Predicate{
			LacksKey{Type: "TerraformState", Key: "lockedByUser"},
			LacksKey{Type: "TerraformState", Key: "permanentDeletionAt"},
			LacksKey{Type: "TerraformState", Key: "protectionRuleExists"},
			LacksKey{Type: "TerraformState", Key: "versions"},
			LacksKey{Type: "TerraformStateVersion", Key: "createdByUser"},
			LacksKey{Type: "TerraformStateVersion", Key: "job"},
		},
		Reason: "client-go's Terraform state structs and the documents behind List and Get leave out who holds a state's lock, whether it is protected, when a deleted one goes for good, who and what job wrote a version, and every version but the latest, so admin.terraform_state_list and admin.terraform_state_get send documents of their own (the decisions in cmd/audit_1to1/internal/sdk name the methods they stand in for)",
	},
	{
		Category: CategoryUpstream,
		Unseen:   []string{"workitemsavedviews.readSavedViews"},
		Predicates: slices.Concat(
			lacksKeys("ListWorkItemSavedViewsOptions", "Search", "Sort", "SubscribedOnly"),
			lacksKeys("WorkItemSavedView", "author", "updatedAt", "shareUrl", "filterWarnings"),
		),
		Reason: "client-go's saved view list takes the four paging arguments alone and its saved view has no author, last change, share URL or filter warnings, so issue.work_item_saved_view_list and issue.work_item_saved_view_get send documents of their own",
	},
	{
		Category: CategoryUpstream,
		Unseen:   []string{"securityscanprofiles.readStatuses"},
		Predicates: slices.Concat(
			lacksKeys("ScanProfileStatus", "buildId", "consecutiveFailureCount", "consecutiveSuccessCount", "lastScanAt"),
			lacksKeys("ScanProfile", "createdAt", "description", "gitlabRecommended", "projectCount", "triggerSettings", "triggers", "updatedAt"),
		),
		Reason: "client-go's scan profile status carries the status and the profile's id, name and type, so security_scan_profile.list_project_statuses sends a document of its own for the build and run counters of the status and the rest of the profile",
	},
	{
		Category:   CategoryUpstream,
		Unseen:     []string{"securityscanprofiles.attachWithMode"},
		Predicates: []Predicate{LacksKey{Type: "AttachSecurityScanProfileOptions", Key: "Mode"}},
		Reason:     "AttachSecurityScanProfileOptions has no mode, which GitLab 19.6 added to the securityScanProfileAttach mutation, so security_scan_profile.attach sends the mutation itself when the caller sets one",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"clusteragents.sendURLConfig"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /projects/:/cluster_agents/:/url_configurations"},
			NoMethodFor{Route: "GET /projects/:/cluster_agents/:/url_configurations/:"},
			NoMethodFor{Route: "POST /projects/:/cluster_agents/:/url_configurations"},
			NoMethodFor{Route: "DELETE /projects/:/cluster_agents/:/url_configurations/:"},
		},
		Reason: "client-go's ClusterAgentsService models the agents and their tokens but none of an agent's URL configurations (ee/lib/api/clusters/agent_url_configurations.rb), so the admin.cluster_agent_url_config_* actions send each route through NewRequest and decode the configuration into a type of their own",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"dbmigrations.send"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /admin/migrations/pending"},
			NoMethodFor{Route: "GET /admin/batched_background_migrations"},
			NoMethodFor{Route: "GET /admin/batched_background_migrations/:"},
			NoMethodFor{Route: "PUT /admin/batched_background_migrations/:/pause"},
			NoMethodFor{Route: "PUT /admin/batched_background_migrations/:/resume"},
			NoMethodFor{Route: "GET /admin/batched_background_operations"},
			NoMethodFor{Route: "GET /admin/batched_background_operations/:"},
			NoMethodFor{Route: "PUT /admin/batched_background_operations/:/stop"},
			NoMethodFor{Route: "PUT /admin/batched_background_operations/:/restart"},
			NoMethodFor{Route: "GET /databases/:/dictionary/tables"},
			NoMethodFor{Route: "GET /admin/databases/:/dictionary/tables/:"},
		},
		Reason: "client-go's DatabaseMigrationsService marks a migration and models nothing else of database maintenance: the pending migrations, the batched background migrations and operations and the database dictionary, so the admin.db_migration_pending_list, admin.batched_background_migration_*, admin.batched_background_operation_* and admin.db_dictionary_table_* actions send each route through NewRequest and decode the entities into types of their own",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"sidekiq.DeleteQueueJobs", "sidekiq.sendConcurrency"},
		Predicates: []Predicate{
			NoMethodFor{Route: "DELETE /admin/sidekiq/queues/:"},
			NoMethodFor{Route: "GET /admin/sidekiq/concurrency_limits/:"},
			NoMethodFor{Route: "PUT /admin/sidekiq/concurrency_limits/:"},
			NoMethodFor{Route: "DELETE /admin/sidekiq/concurrency_limits/:"},
		},
		Reason: "client-go's SidekiqService reads the four metrics and models neither the deletion of a queue's jobs nor the concurrency limits GitLab 19.6 added, so admin.sidekiq_queue_delete and the admin.sidekiq_concurrency_limit_* actions send their request through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"datamanagement.List", "datamanagement.send"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /admin/data_management/:"},
			NoMethodFor{Route: "GET /admin/data_management/:/:"},
			NoMethodFor{Route: "PUT /admin/data_management/:/:/checksum"},
			NoMethodFor{Route: "PUT /admin/data_management/:/checksum"},
			LacksKey{Type: "ListOptions", Key: "ChecksumState"},
			LacksKey{Type: "ListOptions", Key: "Identifiers"},
		},
		Reason: "client-go models none of the data management API (ee/lib/api/admin/data_management.rb), so the admin.data_management_* actions send each route through NewRequest, the list with identifiers and checksum_state beside client-go's ListOptions, and decode the model record into a type of its own",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"aicatalog.SeedExternalAgents"},
		Predicates: []Predicate{NoMethodFor{Route: "POST /admin/ai_catalog/seed_external_agents"}},
		Reason:     "client-go models none of the AI catalog administration API (ee/lib/api/admin/ai/catalog.rb), so admin.ai_catalog_seed_external_agents sends the seed through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"instancesshcerts.List", "instancesshcerts.Create", "instancesshcerts.Delete"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /admin/ssh_certificates"},
			NoMethodFor{Route: "POST /admin/ssh_certificates"},
			NoMethodFor{Route: "DELETE /admin/ssh_certificates/:"},
		},
		Reason: "client-go's GroupSSHCertificatesService models a group's SSH certificates and nothing of the instance's (lib/api/admin/ssh_certificates.rb), so the admin.ssh_cert_* actions send each route through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"admintokens.Identify", "admintokens.Revoke"},
		Predicates: []Predicate{
			NoMethodFor{Route: "POST /admin/token"},
			NoMethodFor{Route: "DELETE /admin/token"},
		},
		Reason: "client-go models neither route of the token information API (lib/api/admin/token.rb), so admin.token_identify and admin.token_revoke send them through NewRequest, the revocation with the token in a JSON body rather than the query client-go encodes a DELETE's options into",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"systemhooks.SetCustomHeader", "systemhooks.DeleteCustomHeader"},
		Predicates: []Predicate{
			NoMethodFor{Route: "PUT /hooks/:/custom_headers/:"},
			NoMethodFor{Route: "DELETE /hooks/:/custom_headers/:"},
		},
		Reason: "client-go models the custom headers of a project's and a group's webhooks and not those of a system hook, so admin.system_hook_set_custom_header and admin.system_hook_delete_custom_header send each route through NewRequest",
	},
	{
		Category:   CategoryUpstream,
		Sites:      []string{"topics.Merge"},
		Predicates: []Predicate{NoMethodFor{Route: "POST /topics/merge"}},
		Reason:     "client-go's TopicsService creates, reads, updates and deletes topics and does not merge them, so admin.topic_merge sends the merge through NewRequest and decodes the target into client-go's Topic",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"usagedata.increment"},
		Predicates: []Predicate{
			NoMethodFor{Route: "POST /usage_data/increment_counter"},
			NoMethodFor{Route: "POST /usage_data/increment_unique_users"},
		},
		Reason: "client-go's UsageDataService tracks internal events and models neither increment route, so the admin.usage_data_increment_* actions send them through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"experiments.send"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /experiments"},
			NoMethodFor{Route: "GET /experiments/:/assignments"},
			NoMethodFor{Route: "POST /experiments/:/assignments"},
			NoMethodFor{Route: "DELETE /experiments/:/assignments"},
			NoMethodFor{Route: "DELETE /experiments/:/cache"},
		},
		Reason: "client-go models none of the experiments API (ee/lib/api/experiments.rb), so the admin.experiment_* actions send each route through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"bulkimports.listOffline", "bulkimports.sendOffline"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /offline_imports"},
			NoMethodFor{Route: "POST /offline_exports/:/cancel"},
			NoMethodFor{Route: "GET /offline_exports"},
			NoMethodFor{Route: "GET /offline_exports/:"},
			NoMethodFor{Route: "POST /offline_exports"},
			NoMethodFor{Route: "POST /offline_imports"},
			LacksKey{Type: "ListOptions", Key: "Status"},
		},
		Reason: "client-go's BulkImportsService drives the direct transfer and models none of the offline transfer (lib/api/offline_transfers.rb), so the admin.offline_export_* and admin.offline_import_* actions send each route through NewRequest, the lists with status beside client-go's ListOptions",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"license.send", "license.UsageExport"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /licenses"},
			NoMethodFor{Route: "GET /license/:"},
			NoMethodFor{Route: "GET /license/usage_export"},
			NoMethodFor{Route: "PUT /license/:/refresh_billable_users"},
		},
		Reason: "client-go's LicenseService reads the current license, adds one and deletes one, and models neither the list, the read by ID, the usage export nor the billable users refresh, so admin.license_list, admin.license_get_by_id, admin.license_usage_export and admin.license_refresh_billable_users send them through NewRequest and decode the licenses into client-go's License",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"billingadmin.send", "billingadmin.ExclusionList", "billingadmin.CreditCardUpdate"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /namespaces/:/gitlab_subscription"},
			NoMethodFor{Route: "POST /namespaces/:/gitlab_subscription"},
			NoMethodFor{Route: "PUT /namespaces/:/gitlab_subscription"},
			NoMethodFor{Route: "PUT /namespaces/:"},
			NoMethodFor{Route: "POST /namespaces/:/minutes"},
			NoMethodFor{Route: "PATCH /namespaces/:/minutes/move/:"},
			NoMethodFor{Route: "GET /namespaces/storage/limit_exclusions"},
			NoMethodFor{Route: "POST /namespaces/:/storage/limit_exclusion"},
			NoMethodFor{Route: "DELETE /namespaces/:/storage/limit_exclusion"},
			NoMethodFor{Route: "GET /namespaces/:/subscription_add_on_purchase/:"},
			NoMethodFor{Route: "POST /namespaces/:/subscription_add_on_purchase/:"},
			NoMethodFor{Route: "PUT /namespaces/:/subscription_add_on_purchase/:"},
			NoMethodFor{Route: "PUT /user/:/credit_card_validation"},
		},
		Reason: "client-go's NamespacesService reads namespaces and models none of the billing routes GitLab's subscription portal drives, nor the credit card validation of a user, so the admin.namespace_*, admin.storage_limit_exclusion_* and admin.credit_card_validation_update actions send each route through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"activecontext.send"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /admin/active_context/connections"},
			NoMethodFor{Route: "PUT /admin/active_context/connections/activate"},
			NoMethodFor{Route: "PUT /admin/active_context/connections/deactivate"},
			NoMethodFor{Route: "PUT /admin/active_context/collections/:"},
			NoMethodFor{Route: "PUT /admin/active_context/code/enabled_namespaces"},
			NoMethodFor{Route: "DELETE /admin/active_context/dead_queue"},
			NoMethodFor{Route: "POST /admin/active_context/dead_queue/replay"},
		},
		Reason: "client-go models none of the ActiveContext API (ee/lib/api/admin/ai/active_context.rb), so the admin.active_context_* actions send each route through NewRequest and decode the connection, collection and enabled namespace into types of their own",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"zoekt.send"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /admin/zoekt/shards"},
			NoMethodFor{Route: "GET /admin/zoekt/shards/:/indexed_namespaces"},
			NoMethodFor{Route: "PUT /admin/zoekt/shards/:/indexed_namespaces/:"},
			NoMethodFor{Route: "DELETE /admin/zoekt/shards/:/indexed_namespaces/:"},
			NoMethodFor{Route: "PATCH /admin/zoekt/namespaces/:"},
			NoMethodFor{Route: "PUT /admin/zoekt/projects/:/index"},
		},
		Reason: "client-go models none of the Zoekt API (ee/lib/api/admin/search/zoekt.rb), so the admin.zoekt_* actions send each route through NewRequest and decode the node and the indexed namespace into types of their own",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"searchadmin.send"},
		Predicates: []Predicate{
			NoMethodFor{Route: "GET /admin/search/migrations"},
			NoMethodFor{Route: "GET /admin/search/migrations/:"},
			NoMethodFor{Route: "PUT /elasticsearch_indexed_namespaces/rollout"},
			NoMethodFor{Route: "PUT /elasticsearch_indexed_namespaces/rollback"},
			NoMethodFor{Route: "GET /admin/knowledge_graph/namespaces"},
			NoMethodFor{Route: "PUT /admin/knowledge_graph/namespaces/:"},
			NoMethodFor{Route: "DELETE /admin/knowledge_graph/namespaces/:"},
		},
		Reason: "client-go models neither the advanced search migrations, the Elasticsearch namespace rollout nor the Knowledge Graph's enabled namespaces, so admin.search_migration_*, admin.elasticsearch_namespace_* and admin.knowledge_graph_namespace_* send each route through NewRequest and decode the migration and the enabled namespace into types of their own",
	},
	{
		Category: CategoryUpstream,
		Sites:    []string{"ee.enableZoektIndexing"},
		Predicates: []Predicate{
			LacksKey{Type: "Settings", Key: "zoekt_indexing_enabled"},
			LacksKey{Type: "UpdateSettingsOptions", Key: "zoekt_indexing_enabled"},
		},
		Reason: "client-go's Settings and UpdateSettingsOptions do not model zoekt_indexing_enabled, the application setting that turns Zoekt indexing on, so the admin search scenario reads and writes the setting through NewRequest",
	},
	{
		Category: CategoryUpstream,
		Unseen:   []string{"mergerequests.List", "mergerequests.ListGlobal", "mergerequests.ListGroup"},
		Predicates: []Predicate{
			RepeatsKey{Type: "ListProjectMergeRequestsOptions", Field: "ApprovedByUsernames"},
			RepeatsKey{Type: "ListMergeRequestsOptions", Field: "ApprovedByUsernames"},
			RepeatsKey{Type: "ListGroupMergeRequestsOptions", Field: "ApprovedByUsernames"},
		},
		Reason: "client-go writes approved_by_usernames as the bare key once per username, which GitLab, declaring an array, None or Any there, refuses with a 400, so the three merge request lists send approved_by_usernames[] themselves, and the bare key for None and Any alone",
	},
	{
		Category:   CategoryUpstream,
		Unseen:     []string{"mrcontextcommits.Delete"},
		Predicates: []Predicate{RepeatsKey{Type: "DeleteMergeRequestContextCommitsOptions", Field: "Commits"}},
		Reason:     "client-go writes the commits of the context commit removal as the bare key once per commit, of which GitLab reads the last and answers 204, so the handler sends commits[] itself",
	},
	{
		Category: CategoryUpstream,
		Unseen:   []string{"issuestatistics.Get", "issuestatistics.GetGroup", "issuestatistics.GetProject"},
		Predicates: []Predicate{
			RepeatsKey{Type: "GetIssuesStatisticsOptions", Field: "AssigneeUsername"},
			RepeatsKey{Type: "GetGroupIssuesStatisticsOptions", Field: "AssigneeUsername"},
			RepeatsKey{Type: "GetProjectIssuesStatisticsOptions", Field: "AssigneeUsername"},
		},
		Reason: "client-go writes assignee_username of the issue statistics as the bare key once per username, of which GitLab reads the last, so the three handlers send assignee_username[] themselves",
	},
	{
		Category:   CategoryUpstream,
		Unseen:     []string{"projects.ListProjectGroups"},
		Predicates: []Predicate{RepeatsKey{Type: "ListProjectGroupOptions", Field: "SkipGroups"}},
		Reason:     "client-go writes skip_groups of a project's groups as the bare key once per group, of which GitLab reads the last, where the same field of ListGroupsOptions joins the ids with commas, so the handler sends the list itself",
	},
	{
		Category:   CategoryUpstream,
		Unseen:     []string{"projects.ListInvitedGroups"},
		Predicates: []Predicate{RepeatsKey{Type: "ListProjectInvitedGroupOptions", Field: "Relation"}},
		Reason:     "client-go writes relation of a project's invited groups as the bare key once per relation, of which GitLab reads the last, where the same field of the group's list joins them with commas, so the handler sends the list itself",
	},
}

// listOptions are the go-querystring options that write a list some other way
// than as the bare key once per item.
var listOptions = []string{"comma", "space", "semicolon", "brackets", "numbered"}

// RepeatsKey holds while the query encoder writes the list field as the bare
// key once per item ("commits=a&commits=b"), of which GitLab reads the last or
// refuses all. It stops holding once the field's tag names the key with the []
// suffix, joins or numbers the items, or once the type encodes itself.
//
// It names no Target, although it is about a field: the site writes the query
// key and holds no body edit for the walk to find the JSON key in.
type RepeatsKey struct {
	Type, Field string
}

// String spells the predicate.
func (p RepeatsKey) String() string { return "RepeatsKey{" + p.Type + "." + p.Field + "}" }

// Subject names the struct.
func (p RepeatsKey) Subject() string { return p.Type }

// Holds evaluates the predicate.
func (p RepeatsKey) Holds(sdk SDK) (bool, error) {
	field, err := sdk.field(p.Type, p.Field)
	if err != nil {
		return false, err
	}
	t := field.v.Type()
	if pointer, isPointer := t.Underlying().(*types.Pointer); isPointer {
		t = pointer.Elem()
	}
	if !isSliceType(t) {
		return false, fmt.Errorf("%s.%s is not a list", p.Type, p.Field)
	}
	written, _ := field.encoding(EncoderQuery)
	options := strings.Split(field.tag.Get(EncoderQuery), ",")[1:]
	joined := field.tag.Get("del") != "" ||
		slices.ContainsFunc(options, func(option string) bool { return slices.Contains(listOptions, option) })
	encodesItself, _, _ := types.LookupFieldOrMethod(t, true, sdk.Types, "EncodeValues")
	return !written.skipped && !joined && !strings.HasSuffix(written.name, "[]") && encodesItself == nil, nil
}

// rawReasons are the raw requests and request options that wait on nothing
// upstream, each for the reason its category names.
var rawReasons = []Entry{
	{
		Category: CategoryGenericSlugDispatch,
		Sites:    []string{"integrations.GetGroupIntegration", "integrations.SetGroupIntegration", "integrations.DeleteGroupIntegration", "integrations.SetIntegration", "integrations.getIntegrationAt", "integrations.deleteIntegrationAt"},
		Replaces: []string{
			"Integrations.DeleteGroupMattermostIntegration", "Integrations.DeleteGroupMattermostSlashCommandsIntegration",
			"Integrations.DisableGroupHarbor", "Integrations.DisableGroupJira", "Integrations.DisableGroupMicrosoftTeamsNotifications",
			"Integrations.DisableGroupSlack", "Integrations.DisableGroupWebexTeams", "Integrations.DisableProjectGoogleChat",
			"Integrations.GetGroupDiscordSettings", "Integrations.GetGroupGoogleChatSettings", "Integrations.GetGroupHarborSettings",
			"Integrations.GetGroupJiraSettings", "Integrations.GetGroupMatrixSettings", "Integrations.GetGroupMattermostIntegration",
			"Integrations.GetGroupMattermostSettings", "Integrations.GetGroupMattermostSlashCommandsIntegration",
			"Integrations.GetGroupMicrosoftTeamsNotifications", "Integrations.GetGroupSlackSettings", "Integrations.GetGroupTelegramSettings",
			"Integrations.GetGroupWebexTeamsSettings", "Integrations.GetProjectGoogleChatSettings", "Integrations.SetGroupMattermostIntegration",
			"Integrations.SetGroupMattermostSlashCommandsIntegration", "Integrations.SetGroupMicrosoftTeamsNotifications",
			"Integrations.SetGroupSlackSettings", "Integrations.SetGroupWebexTeamsSettings", "Integrations.SetProjectGoogleChatSettings",
			"Integrations.SetUpGroupHarbor", "Integrations.SetUpGroupJira",
			"Services.GetSlackApplication", "Services.SetCustomIssueTrackerService", "Services.SetDataDogService", "Services.SetDiscordService",
			"Services.SetDroneCIService", "Services.SetEmailsOnPushService", "Services.SetExternalWikiService", "Services.SetGithubService",
			"Services.SetHarborService", "Services.SetJenkinsCIService", "Services.SetMatrixService", "Services.SetMattermostService",
			"Services.SetMattermostSlashCommandsService", "Services.SetMicrosoftTeamsService", "Services.SetPackagistService",
			"Services.SetPipelinesEmailService", "Services.SetRedmineService", "Services.SetSlackApplication", "Services.SetSlackService", "Services.SetSlackSlashCommandsService",
			"Services.SetTelegramService", "Services.SetYouTrackService",
		},
		Reason: "the project integration set and the group integration actions take the slug from the input and send the raw GET, PUT or DELETE for it, which covers every integration client-go models one method per slug, and the ones it does not; the project get and delete do the same for the slugs client-go has no method for",
	},
	{
		Category: CategoryStreamedDownload,
		Sites:    []string{"packages.newDownloadRequest"},
		Replaces: []string{"GenericPackages.DownloadPackageFile"},
		Reason:   "package.download streams the file to the caller under the download ceiling, which DownloadPackageFile, reading the body whole, cannot",
	},
	{
		Category: CategoryURLBuilt,
		Unseen:   []string{"repository.Archive"},
		Replaces: []string{"Repositories.Archive"},
		Reason:   "repository.archive returns the archive's download URL for the caller to fetch and sends nothing",
	},
	{
		Category: CategoryFixtureProtocol,
		Sites:    []string{"fixture.publishNpmPackage"},
		Reason:   "the e2e fixture publishes an npm package by putting the npm client's publish document, a protocol no client-go method speaks",
	},
	{
		Category: CategoryFixtureProtocol,
		Sites:    []string{"fixture.publishTerraformModule"},
		Reason:   "the e2e fixture publishes a Terraform module by putting its archive as the body of the module registry's upload route, a protocol no client-go method speaks",
	},
	{
		Category: CategoryProbe,
		Sites:    []string{"fixture.probeREST"},
		Reason:   "the e2e fixture sends whatever request a scenario names, to read the status GitLab answers a token with",
	},
	{
		Category: CategoryPagination,
		Sites:    []string{"toolutil.KeysetContinuation"},
		Reason:   "the keyset continuation every keyset list passes last, which follows the next link a keyset page answers with rather than any parameter an options struct could carry",
	},
	{
		Category: CategoryPagination,
		Sites:    []string{"workitemrest.CursorPage.Continuation"},
		Reason:   "the work item REST lists' cursor continuation: the keyset continuation, with the per_page the call names set over the one the followed next link carries, which no options struct can do once the link has replaced the query",
	},
}

// writesAlwaysJSON holds each named field of typeName to being written into
// a JSON body on every call.
func writesAlwaysJSON(typeName string, fields ...string) []Predicate {
	out := make([]Predicate, 0, len(fields))
	for _, field := range fields {
		out = append(out, WritesAlways{Type: typeName, Field: field, Encoder: EncoderJSON})
	}
	return out
}

// lacksKeys holds typeName to modeling none of keys.
func lacksKeys(typeName string, keys ...string) []Predicate {
	out := make([]Predicate, 0, len(keys))
	for _, key := range keys {
		out = append(out, LacksKey{Type: typeName, Key: key})
	}
	return out
}

// fieldKinds holds each named field of typeName to the type kind.
func fieldKinds(typeName, kind string, fields ...string) []Predicate {
	out := make([]Predicate, 0, len(fields))
	for _, field := range fields {
		out = append(out, FieldKind{Type: typeName, Field: field, Kind: kind})
	}
	return out
}

// notNullables holds each named field of typeName to being unable to send
// null.
func notNullables(typeName string, fields ...string) []Predicate {
	out := make([]Predicate, 0, len(fields))
	for _, field := range fields {
		out = append(out, NotNullable{Type: typeName, Field: field})
	}
	return out
}

// takesNoOptions holds each method to taking no options struct.
func takesNoOptions(methods ...string) []Predicate {
	out := make([]Predicate, 0, len(methods))
	for _, method := range methods {
		out = append(out, TakesNoOptions{Method: method})
	}
	return out
}

// virtualRegistryRoutes are the routes the virtual_registry.* actions send,
// spelled as NoMethodFor spells a route: every route of
// ee/lib/api/virtual_registries a token reaches, the Workhorse cache fill
// left out.
var virtualRegistryRoutes = []string{
	"GET /groups/:/-/virtual_registries/container/registries",
	"POST /groups/:/-/virtual_registries/container/registries",
	"GET /groups/:/-/virtual_registries/container/upstreams",
	"POST /groups/:/-/virtual_registries/container/upstreams/test",
	"GET /groups/:/-/virtual_registries/packages/maven/registries",
	"POST /groups/:/-/virtual_registries/packages/maven/registries",
	"GET /groups/:/-/virtual_registries/packages/maven/upstreams",
	"POST /groups/:/-/virtual_registries/packages/maven/upstreams/test",
	"GET /groups/:/-/virtual_registries/packages/npm/registries",
	"POST /groups/:/-/virtual_registries/packages/npm/registries",
	"GET /groups/:/-/virtual_registries/cleanup/policy",
	"POST /groups/:/-/virtual_registries/cleanup/policy",
	"PATCH /groups/:/-/virtual_registries/cleanup/policy",
	"DELETE /groups/:/-/virtual_registries/cleanup/policy",
	"GET /virtual_registries/container/registries/:",
	"PATCH /virtual_registries/container/registries/:",
	"DELETE /virtual_registries/container/registries/:",
	"DELETE /virtual_registries/container/registries/:/cache",
	"GET /virtual_registries/container/registries/:/upstreams",
	"POST /virtual_registries/container/registries/:/upstreams",
	"POST /virtual_registries/container/registry_upstreams",
	"PATCH /virtual_registries/container/registry_upstreams/:",
	"DELETE /virtual_registries/container/registry_upstreams/:",
	"GET /virtual_registries/container/upstreams/:",
	"PATCH /virtual_registries/container/upstreams/:",
	"DELETE /virtual_registries/container/upstreams/:",
	"DELETE /virtual_registries/container/upstreams/:/cache",
	"GET /virtual_registries/container/upstreams/:/cache_entries",
	"POST /virtual_registries/container/upstreams/:/test",
	"DELETE /virtual_registries/container/cache_entries/:",
	"GET /virtual_registries/packages/maven/registries/:",
	"PATCH /virtual_registries/packages/maven/registries/:",
	"DELETE /virtual_registries/packages/maven/registries/:",
	"DELETE /virtual_registries/packages/maven/registries/:/cache",
	"GET /virtual_registries/packages/maven/registries/:/upstreams",
	"POST /virtual_registries/packages/maven/registries/:/upstreams",
	"POST /virtual_registries/packages/maven/registries/:/local/upstreams",
	"POST /virtual_registries/packages/maven/registry_upstreams",
	"PATCH /virtual_registries/packages/maven/registry_upstreams/:",
	"DELETE /virtual_registries/packages/maven/registry_upstreams/:",
	"GET /virtual_registries/packages/maven/upstreams/:",
	"PATCH /virtual_registries/packages/maven/upstreams/:",
	"DELETE /virtual_registries/packages/maven/upstreams/:",
	"DELETE /virtual_registries/packages/maven/upstreams/:/cache",
	"GET /virtual_registries/packages/maven/upstreams/:/cache_entries",
	"GET /virtual_registries/packages/maven/upstreams/:/test",
	"POST /virtual_registries/packages/maven/upstreams/:/test",
	"GET /virtual_registries/packages/maven/local/upstreams/:",
	"PATCH /virtual_registries/packages/maven/local/upstreams/:",
	"DELETE /virtual_registries/packages/maven/local/upstreams/:",
	"DELETE /virtual_registries/packages/maven/cache_entries/:",
	"GET /virtual_registries/packages/maven/:/:",
	"GET /virtual_registries/packages/npm/registries/:",
	"PATCH /virtual_registries/packages/npm/registries/:",
	"DELETE /virtual_registries/packages/npm/registries/:",
	"DELETE /virtual_registries/packages/npm/registries/:/cache",
	"POST /virtual_registries/packages/npm/registry_upstreams",
	"PATCH /virtual_registries/packages/npm/registry_upstreams/:",
	"DELETE /virtual_registries/packages/npm/registry_upstreams/:",
	"GET /virtual_registries/packages/npm/remote/upstreams/:/cache_entries",
	"DELETE /virtual_registries/packages/npm/remote/cache_entries/:",
}

// virtualRegistryPredicates holds the virtual registry actions' raw requests
// to client-go sending none of their routes and modeling neither key the
// upstream and cache entry listings send beside its ListOptions.
func virtualRegistryPredicates() []Predicate {
	out := make([]Predicate, 0, len(virtualRegistryRoutes)+2)
	for _, route := range virtualRegistryRoutes {
		out = append(out, NoMethodFor{Route: route})
	}
	return append(out, lacksKeys("ListOptions", "upstream_name", "search")...)
}
