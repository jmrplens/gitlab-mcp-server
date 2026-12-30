// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package structs

import (
	"cmp"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"slices"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/typeutil"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/shared"
)

// Every citation below is one literal, even where several cite one page and
// could share its name as a prefix: gremlins mutates the operator of a
// constant expression and no test can execute a constant to catch it, so each
// concatenation was a mutant the gate could only report as not covered.
const (
	optionsSuffix = "Options"
	// responseStructName is the client-go pagination wrapper type. Converters that
	// take it as their SDK arg are list wrappers (the MCP list-output holds a
	// slice-of-element field plus pagination); they are validated through the
	// element converter, never paired against the wrapper. See nonResultSDKStruct.
	responseStructName = "Response"

	docJobsSingle       = "jobs.md#get-a-single-job"
	docGroupEpicBoards  = "group_epic_boards.md"
	docGroupBoards      = "group_boards.md"
	docEnvRetrieve      = "environments.md#retrieve-an-environment"
	docDeployments      = "deployments.md"
	docBoards           = "boards.md"
	docPipelineSched    = "pipeline_schedules.md"
	docPipelineTriggers = "pipeline_triggers.md"
	docMRApprovals      = "merge_request_approvals.md"
	// The notes page prints imported and imported_from on every note example
	// and commands_changes on the wiki note examples alone, though
	// lib/api/entities/note.rb exposes all three on every note; the
	// discussions page prints suggestions in the merge request field table.
	docNotesIssueList    = "notes.md#list-all-issue-notes"
	docNotesWikiRetrieve = "notes.md#retrieve-a-wiki-page-note"
	docDiscussionsMRList = "discussions.md#list-all-merge-request-discussion-items"
	// The member pages print two_factor_enabled in their example bodies and
	// name the SAML and SCIM identities under their known issues; locked,
	// public_email, membership_state and override are exposed by
	// lib/api/entities/member.rb and printed on neither page.
	docGroupMembersList   = "group_members.md#list-all-group-members"
	docProjectMembersList = "project_members.md#list-all-members-of-a-project"
	docGroupMembersAdd    = "group_members.md#add-a-group-member"
	docProjectMembersAdd  = "project_members.md#add-a-member-to-a-project"
	// The pages for the structs the review found short by a field each print
	// that field in their example bodies, except that the runner pages print
	// job_execution_status and never created_by. The key page left the list
	// when client-go v3.19.0 modeled the key's three, the two pipeline pages
	// when v3.36.0 modeled the pipeline's archived, and the lint page when
	// v3.60.0 modeled the jobs array.
	docRunnersList     = "runners.md#list-all-runners"
	docRunnersDetails  = "runners.md#retrieve-runners-details"
	docLabelsList      = "labels.md#list-all-project-labels"
	docGroupLabelsList = "group_labels.md#list-group-labels"

	docGroupsList       = "groups.md#list-all-groups"
	docGroupsGet        = "groups.md#get-a-single-group"
	docGroupHooks       = "group_webhooks.md"
	docProjectHooks     = "project_webhooks.md"
	docNamespaces       = "namespaces.md"
	docIssuesList       = "issues.md#list-issues"
	docIssueRelatedMRs  = "issues.md#list-all-merge-requests-related-to-an-issue"
	docProjectsGet      = "projects.md#get-a-single-project"
	docProjectUsersList = "projects.md#list-a-projects-users"
	// A token's granular and impersonation flags and its resource pair are
	// exposed by the entities and printed on no page, which is why the entity
	// is cited in the comment beside each block below.
	// doc/api/merge_requests.md prints merge_status and reference in every
	// example body and names approvals_before_merge and work_in_progress among
	// the deprecated keys GitLab still sends; lib/api/entities/merge_request_basic.rb
	// exposes all four unconditionally. title_html and description_html wait on
	// render_html, which of the whole record only the single-merge-request GET
	// declares, and the blocked merge request is the other end of a dependency,
	// which client-go's MergeRequestDependency does not model at all.
	docMergeRequests      = "merge_requests.md"
	docMergeRequestRender = "merge_requests.md (render_html, declared on GET /projects/:id/merge_requests/:merge_request_iid alone)"
	docMergeRequestBlocks = "merge_requests.md (blocked_merge_request on GET /projects/:id/merge_requests/:merge_request_iid/blocks)"
	// doc/api/users.md prints all ten keys UserPublic adds to the user object
	// in its single-user and current-user example bodies, and bio_html beside
	// them on the single-user one. It is cited for the three group-scoped user
	// packages too, because GitLab presents their lists `with:
	// ::API::Entities::UserPublic` and so answers with that same object;
	// doc/api/group_enterprise_users.md prints most of it and leaves discord,
	// github and is_followed out of its examples, which the entity exposes on
	// every user regardless. The two enterprise keys are exposed by
	// ee/lib/ee/api/entities/user_with_admin.rb under the domain_verification
	// license and printed on no page, which is why the entity is named here
	// rather than a section. unconfirmed_email is not a user key at all:
	// doc/api/service_accounts.md documents it on the service account object
	// POST /service_accounts answers with.
	docUsers                = "users.md"
	docUsersEnterpriseGroup = "users.md (enterprise_group_id and enterprise_group_associated_at, exposed by ee/lib/ee/api/entities/user_with_admin.rb under the domain_verification license and printed on no page)"
	docServiceAccounts      = "service_accounts.md"
	// API::Entities::RelatedIssue inherits API::Entities::Issue and adds four
	// link keys, so the issue object is what the relation list answers with
	// and doc/api/issues.md prints that object in full: every key cited here
	// appears in its example bodies. doc/api/issue_links.md is not the
	// citation because its own list example is abbreviated to fourteen keys
	// and shows none of them. The four licensed keys are exposed by
	// ee/lib/ee/api/entities/issue.rb, so the feature gating them is named
	// beside the page rather than left to the reader.
	docIssueLinksRelation = "issues.md"
	docIssueLinksEpic     = "issues.md (epic and epic_iid, exposed by ee/lib/ee/api/entities/issue.rb when the issue's group has the epics licensed feature)"
	docIssueLinksLicensed = "issues.md (health_status under the issuable_health_status licensed feature and iteration under iterations, both exposed by ee/lib/ee/api/entities/issue.rb)"
	// The member role page is the one citation here that is deliberately not a
	// page reference to the fields themselves, because no page carries them.
	// doc/api/member_roles.md prints four permission keys in its example
	// bodies and sends the reader elsewhere for the rest, so the entity is the
	// oracle: ee/lib/api/entities/member_role.rb exposes every permission by
	// looping over a constant the running application assembles, with
	// `default: false` and no condition. The names are in no source a scan
	// could read, which is why the committed live record is where they came
	// from.
	docMemberRolePermissions = "member_roles.md (ee/lib/api/entities/member_role.rb exposes every ::MemberRole.all_customizable_permissions entry with default: false and no condition; the page prints four of the fifty-three in its examples and refers to user/custom_roles/abilities.md for the rest)"
	// The twelve keys API::Entities::Ci::Pipeline adds to the basic entity
	// reach pipelines.Output through one route, the merge request pipeline
	// creation, so its section on doc/api/merge_requests.md is the citation
	// rather than doc/api/pipelines.md, whose own pipeline endpoints fill
	// pipelines.DetailOutput. That example body prints eleven of the twelve
	// and leaves queued_duration out, which the entity exposes with no
	// condition beside the other eleven.
	docMRCreatePipeline      = "merge_requests.md#create-merge-request-pipeline"
	docMRCreatePipelineQueue = "merge_requests.md#create-merge-request-pipeline (queued_duration, exposed unconditionally by lib/api/entities/ci/pipeline.rb and absent from that section's example body)"
	docPATList               = "personal_access_tokens.md#list-all-personal-access-tokens"
	docProjectTokensList     = "project_access_tokens.md#list-all-project-access-tokens"
	docGroupTokensList       = "group_access_tokens.md"
	docImpersonationPage     = "user_tokens.md#list-all-impersonation-tokens-for-a-user"
	docServiceAccountPATs    = "group_service_accounts.md"
	docGroupPATs             = "groups.md"
	// The dual-shape labels array cannot be two types under one key in a typed
	// schema, so the object half is published beside the names the way issues
	// and merge requests publish theirs.
	docEpicsLabelDetails = "epics.md#list-all-group-epics (with_labels_details returns each label whole in the labels array)"
	// The OpenAPI record lists the properties of the epic and not those of the
	// user object inside it, so the author's own field set is read off the
	// response GitLab sends.
	docEpicsAuthor = "epics.md#list-all-group-epics (a live GET /api/v4/groups/gitlab-org/epics on 2026-09-07 answered with eight author keys; gl.EpicAuthor declares six and gl.BasicUser seven, neither of them locked or public_email)"
	// notDeclaredUnderNot is the reason the issue lists offer no negated
	// search, search scope or reaction.
	notDeclaredUnderNot = "not offered: GitLab does not declare it under not (negatable_issue_filter_params, lib/api/issues.rb) and drops it"
	// epicPhantomWidget is the reason every widget-backed work item option an
	// Epic does not carry is absent from the epic inputs.
	epicPhantomWidget = "an Epic carries no ITERATION or CRM_CONTACTS widget, so GitLab refuses the field; exposed on internal/tools/workitems, where the type is the caller's to choose"
	// epicReleaseFilter is the reason the two release filters are absent, which
	// is not the widget one: the schema does accept them here, and it is the
	// epic that has nothing for them to match.
	epicReleaseFilter = "Group.workItems declares releaseTag and releaseTagWildcardId, so GitLab accepts them rather than refusing them the way it refuses the widget filters; the schema puts releases on Project and epic.list pins types to EPIC at group scope, so the filter would select epics by an association only a project's work items can have. Exposed on internal/tools/workitems, where the type is the caller's to choose"
	// bitbucketAppPasswordPair is the reason the Bitbucket Cloud import
	// publishes neither half of the app-password authentication client-go's
	// options still carry. It is one literal rather than a concatenation, so
	// the mutation tool finds no operator in a package-level initializer it
	// could never report as covered.
	bitbucketAppPasswordPair = "app-password authentication no current GitLab or Bitbucket accepts: GitLab 19.0 dropped bitbucket_username and bitbucket_app_password from POST /import/bitbucket (lib/api/import_bitbucket.rb at v19.0.0-ee), an earlier instance refuses the app password beside the bitbucket_api_token this action always sends (mutually_exclusive) and the username without the app password (all_or_none_of, both at v18.11.0-ee), and Atlassian disabled app passwords in June 2026"
	// deploymentMergeRequestsInert is the reason three merge request list
	// options are absent from the deployment merge request input.
	deploymentMergeRequestsInert = "declared by GET /projects/:id/deployments/:deployment_id/merge_requests through merge_requests_base_params and read by nothing there: lib/api/deployments.rb presents MergeRequestBasic with current_user alone, and only serializer_options_for in lib/api/merge_requests.rb turns the option into a presenter option; exposed on the merge request list inputs, where it takes effect"
	// deploymentMergeRequestsUndeclared is the reason four more merge request
	// list options are absent from the deployment merge request input.
	deploymentMergeRequestsUndeclared = "GitLab discards it: GET /projects/:id/deployments/:deployment_id/merge_requests takes merge_requests_base_params alone (lib/api/deployments.rb:273 at v19.7.0-ee), and the param comes from optional_merge_requests_search_params (ee/lib/ee/api/merge_requests.rb:19-28) or from the group and project lists of lib/api/merge_requests.rb, so Grape drops it and the list came back unfiltered; exposed on the merge request list inputs, whose routes declare it"
	// environmentNameUndeclared is the reason the environment update offers
	// no name, which client-go's EditEnvironmentOptions carries.
	environmentNameUndeclared = "GitLab discards it: PUT /projects/:id/environments/:environment_id declares no name (lib/api/environments.rb at v19.7.0-ee) and doc/ci/environments/_index.md says an environment cannot be renamed, so Grape dropped it and the answer kept the old name"
	// jiraActiveOverwritten is the reason the Jira integration offers no
	// active, which client-go's SetJiraServiceOptions carries.
	jiraActiveOverwritten = "GitLab overwrites it: the PUT merges active: true into the declared params (lib/api/integrations/integratable_operations.rb at v19.7.0-ee), so a false turned Jira on; project.integration_delete turns it off"
	// jiraTransitionAutomaticUndeclared is the reason the Jira integration
	// offers no jira_issue_transition_automatic.
	jiraTransitionAutomaticUndeclared = "GitLab discards it: Integrations::Jira keeps jira_issue_transition_automatic as a data field outside the fields the route declares (app/models/integrations/jira.rb at v19.7.0-ee), so Grape drops it and it is never stored"
	// ownEmailSkipConfirmationUndeclared is the reason the email a user adds
	// to their own account offers no skip_confirmation.
	ownEmailSkipConfirmationUndeclared = "GitLab discards it: POST /user/emails declares email alone (lib/api/users.rb:1817-1823 at v19.7.0-ee), so Grape drops it for an administrator too; user.add_email_for_user offers it, whose route declares it"
	// groupBadgePreviewNameUndeclared is the reason the group badge preview
	// offers no name, which client-go's GroupBadgePreviewOptions carries.
	groupBadgePreviewNameUndeclared = "GitLab discards it: GET /groups/:id/badges/render declares link_url and image_url alone (lib/api/badges.rb at v19.7.0-ee), so Grape drops it"
	// notificationNewEpicNotProjects is the reason the shared notification
	// events leave out new_epic, which client-go's options carry for all three
	// update routes.
	notificationNewEpicNotProjects = "declared for PUT /notification_settings and PUT /groups/:id/notification_settings and not for PUT /projects/:id/notification_settings (EE::NotificationSetting::EMAIL_EVENTS_MAPPING, ee/app/models/ee/notification_setting.rb:7-17 at v19.5.0-ee; gitlab-api-live.json, 19.6.1), so Grape drops it from a project's update on every tier; the account-wide and group inputs embed it as epicEvent and their handlers send it"
	// projectChecksumFiltersUnread is the reason the project lists offer
	// neither checksum filter, which client-go's options carry.
	projectChecksumFiltersUnread = "declared by every route that takes the project list filters (optional_filter_params_ee, ee/lib/ee/api/helpers/projects_helpers.rb:38-42 at v19.5.0-ee) and read by nothing: the finder parameters the routes build carry neither (EE::API::Helpers#project_finder_params_ee, ee/lib/ee/api/helpers.rb:119-127), and no finder, model or service names them, so a list asked for the failed checksums answered every project on every tier"
	// notificationEmailAccountWideOnly is the reason the group and project
	// notification updates offer no notification_email, which client-go's
	// options carry for all three update routes.
	notificationEmailAccountWideOnly = "declared for PUT /notification_settings and not for PUT /groups/:id/notification_settings or PUT /projects/:id/notification_settings (lib/api/notification_settings.rb; gitlab-api-live.json, 19.6.1), so Grape drops it from a group or project update; the account-wide input offers it on its own and its handler sends it"
	// appearanceURLUndeclared is the reason the appearance update offers no
	// url, which client-go's ChangeAppearanceOptions carries.
	appearanceURLUndeclared = "GitLab discards it: PUT /application/appearance declares no url (lib/api/appearance.rb; gitlab-api-live.json, 19.6.1), so Grape drops the key and a caller who set it changed nothing"
	// skypeDiscarded is the reason the user create and modify inputs offer no
	// skype, which client-go's options still carry.
	skypeDiscarded = "GitLab discards it: the users.skype column is ignored since 18.4 and neither POST /users nor PUT /users/:id declares the param, so a caller who set it changed nothing"
	// jobTitleDiscarded is the reason the user create and modify inputs offer
	// no job_title, which client-go v3.18.0 deprecated as a param GitLab
	// ignores.
	jobTitleDiscarded = "GitLab discards it: neither POST /users nor PUT /users/:id declares job_title (lib/api/users.rb; gitlab-api-live.json, 19.6.1), so Grape drops the key and a caller who set it changed nothing; client-go v3.18.0 deprecated the option"
	// userCreateMinutesDropped is the reason the user create input offers
	// neither compute minutes limit, which client-go's CreateUserOptions
	// carries.
	userCreateMinutesDropped = "POST /users declares it among optional_params_ee (ee/lib/ee/api/helpers/users_helpers.rb:11-12 at v19.7.0-ee) and drops it before the user is built: Users::BuildService#build_user_params_for_admin keeps of an administrator's params only the ones admin_create_params lists (app/services/users/build_service.rb, with auditor and composite_identity_enforced added by ee/app/services/ee/users/build_service.rb), which neither limit is among, so a create that set one changed nothing; user.modify offers both, and Users::UpdateService assigns them"
	// groupLabelPriority is the reason the group label inputs offer no
	// priority, which client-go's options still carry.
	groupLabelPriority = "GitLab discards it: neither POST nor PUT /groups/:id/labels declares priority, and the label helper applies one to a project label only, so a caller who set it changed nothing"
	tagKeyJSON         = "json"
	// tagKeyURL is the tag go-querystring names a query parameter by, which
	// client-go's Options structs carry beside their json tags.
	tagKeyURL = "url"
	// projectParamGitLabDropped is the reason a project option client-go still
	// carries is absent from the project inputs.
	projectParamGitLabDropped = "not declared by POST /projects or PUT /projects/:id in GitLab 19.3.1 (lib/api/helpers/projects_helpers.rb at v19.3.1-ee) or 19.4.1 (gitlab-api-live.json), so GitLab drops the value; client-go keeps the field"
	// projectParamUpdateOnly is the reason the project create input offers an
	// option client-go's CreateProjectOptions carries and GitLab's update
	// route alone takes.
	projectParamUpdateOnly = "declared by PUT /projects/:id and not by POST /projects in GitLab 19.5.0 (gitlab-api-live.json; the update param groups of lib/api/helpers/projects_helpers.rb and ee/lib/ee/api/helpers/projects_helpers.rb), so a create drops the value; project.update offers it, and client-go's CreateProjectOptions keeps the field"
	// groupParamUpdateOnly is the reason the group create input does not
	// offer an option client-go's CreateGroupOptions carries and GitLab's
	// update route alone takes.
	groupParamUpdateOnly = "declared by PUT /groups/:id and not by POST /groups (gitlab-api-live.json, 19.6.1-ee): the create declares optional_params alone and sends declared_params(include_missing: false) to Groups::CreateService, while the key is in optional_update_params (lib/api/helpers/groups_helpers.rb) or optional_update_params_ee (ee/lib/ee/api/helpers/groups_helpers.rb) at v19.6.1-ee, so Grape drops it from a create; group.update offers it, and client-go's CreateGroupOptions keeps the field (issue 1670)"
	// ruleNameTakenFromThePath is the reason the update of a protected branch
	// rule, a project's or a group's, offers no new name.
	ruleNameTakenFromThePath = "declared by PATCH /projects/:id/protected_branches/:name and its group twin as a new name, and never read from the body: the route's own :name is merged over it (Grape 3.2.1, the version GitLab 19.7.0 locks, run with a route of the same shape: params[:name] is the name in the path for a body and for a query alike), so GitLab answers 200 with the rule under the name it had (lib/api/protected_branches.rb and ee/lib/api/group_protected_branches.rb at v19.7.0-ee); another name takes a new rule, and client-go's options keep the field"
	// groupRuleEntryRefused is the reason an entry of a group's protected
	// branch rule offers no user, group or deploy key.
	groupRuleEntryRefused = "declared by POST and PATCH /groups/:id/protected_branches because the group's routes share their params with the project's, and no group's rule takes it: GitLab describes the param itself with 'Group protected branches accept only `access_level` and `member_role_id`' (ee/lib/ee/api/helpers/protected_branches_helpers.rb at v19.7.0-ee), and the entry's checks ask for a project the rule does not have (ee/app/models/concerns/ee/protected_ref_access.rb, app/models/concerns/protected_ref_deploy_key_access.rb); a project's own rule takes the three through branch.protect"
	// noteUpdateCreatedAtDropped is the reason a discussion note update
	// input does not offer the created_at client-go's update options carry.
	noteUpdateCreatedAtDropped = "PUT /:noteables_type/:noteable_id/discussions/:discussion_id/notes/:note_id declares body and resolved and no created_at (gitlab-api-live.json, 19.6.1-ee, for the issue, merge request, commit and snippet noteables), and update_note reads only body and confidential (lib/api/discussions.rb, lib/api/helpers/notes_helpers.rb at v19.6.1-ee), so a note's date cannot be changed; the create and add note inputs offer created_at, and client-go's update options keep the field (issue 1670)"
	// contributedProjectsUnfiltered is the reason a user's contributed
	// projects list offers only the gl.ListProjectsOptions fields that route
	// reads, of the ones client-go sends it with.
	contributedProjectsUnfiltered = "GET /users/:user_id/contributed_projects declares user_id, order_by, sort, simple, page and per_page and nothing else (gitlab-api-live.json, 19.6.1-ee), and builds ContributedProjectsFinder without params (lib/api/projects.rb); its present_projects reads four more undeclared, statistics, imported and with_programming_language in apply_filters and with_custom_attributes in API::Helpers::CustomAttributes, which the input offers too, so every other gl.ListProjectsOptions field reaches nothing there and a list sent one answered unfiltered (issue 1838)"
	// draftNotesListUnordered is the reason the draft note list offers neither
	// ordering field client-go's ListDraftNotesOptions declares of its own.
	draftNotesListUnordered = "GET /projects/:id/merge_requests/:merge_request_iid/draft_notes declares id and merge_request_iid and nothing else (gitlab-api-live.json, 19.6.1-ee), and presents load_draft_notes, the caller's draft notes of the merge request, which reads merge_request_iid alone (lib/api/draft_notes.rb:22 and :145 at v19.6.1-ee); client-go's ListDraftNotesOptions carries order_by and sort, which GitLab drops (issue 1670)"
	// projectJobsListRetriedUnread is the reason the project job list offers
	// no include_retried, which gl.ListJobsOptions carries for the pipeline
	// job list.
	projectJobsListRetriedUnread = "GET /projects/:id/jobs declares no include_retried (gitlab-api-live.json, 19.6.1-ee) and its handler reads none: it lists user_project.builds, retried jobs among them, filtered by scope and ref alone (lib/api/ci/jobs.rb:54-72 at v19.5.0-ee), so Grape dropped the value and a caller who set it changed nothing; the pipeline job list, which declares it, offers it (issue 1165)"
	// searchRefRepositoryScopes is the reason the searches of a scope that
	// reads no repository offer no ref.
	searchRefRepositoryScopes = "ref names the branch or tag a blobs, commits or wiki_blobs search reads (search.md, search within a project), and of the three search routes only GET /projects/:id/search declares it (gitlab-api-live.json, 19.6.1-ee); the issues, merge_requests, milestones, notes, projects, snippet_titles and users scopes read no repository"
	// envApprovalRuleDescription is the reason the protected environment
	// approval rule inputs offer no access_level_description.
	envApprovalRuleDescription = "approval_rules[access_level_description] is declared by none of POST /projects/:id/protected_environments, PUT /projects/:id/protected_environments/:name and their two group routes (gitlab-api-live.json, 19.6.1-ee): it is a field of the approval rule GitLab answers with, which client-go's options carry as well, so GitLab would drop the value"
	// milestoneBurndownUnpaged is the reason the project milestone burndown
	// offers neither paging field of the gl.ListOptions its options struct
	// embeds.
	milestoneBurndownUnpaged = "GET /projects/:id/milestones/:milestone_id/burndown_events declares no page or per_page (gitlab-api-live.json, 19.6.1-ee), and ee/lib/ee/api/milestone_responses.rb presents the whole Burndown without paginate, so either field would be sent and ignored"
	// groupMilestoneBurndownUnpaged is the reason the group milestone burndown
	// offers neither paging field of the gl.ListOptions its options struct
	// embeds.
	groupMilestoneBurndownUnpaged = "GET /groups/:id/milestones/:milestone_id/burndown_events declares no page or per_page (gitlab-api-live.json, 19.6.1-ee), and ee/lib/ee/api/group_milestones.rb answers it through milestone_burndown_events_for, which presents the whole Burndown without paginate (ee/lib/ee/api/milestone_responses.rb), so either field would be sent and ignored"
	// overrideParamUndeclared is the reason the import's override_params input
	// offers a field client-go's CreateProjectOptions carries.
	overrideParamUndeclared = "not declared under override_params by POST /projects/import, which takes optional_project_params there (lib/api/project_import.rb, lib/api/helpers/projects_helpers.rb; gitlab-api-live.json, 19.6.1-ee), and import_params is declared_params, so Grape drops the key; client-go's CreateProjectOptions, the type of ImportFileOptions.OverrideParams, carries it for the project create"
	// overrideParamPlacement is the reason the import's override_params input
	// offers none of the project's name, path and namespace.
	overrideParamPlacement = "not declared under override_params by POST /projects/import, which declares name, path and namespace as params of its own (lib/api/project_import.rb; gitlab-api-live.json, 19.6.1-ee), so Grape drops the override_params key; ImportFromFileInput offers the import's own name, path and namespace"
	// overrideParamNotRestored is the reason the import's override_params
	// input offers a field GitLab declares there and the import never applies.
	overrideParamNotRestored = "declared under override_params by POST /projects/import (gitlab-api-live.json, 19.6.1-ee), but the import's tree restorer merges the overrides into the archive's project attributes and keeps only those lib/gitlab/import_export/project/import_export.yml permits for a project (Gitlab::ImportExport::AttributesPermitter, through Group::RelationTreeRestorer#filter_attributes), and this one is not among them, so the import drops it; client-go's CreateProjectOptions carries it for the project create"
	// overrideParamNotAssignable is the reason the import's override_params
	// input offers neither of the two keys the import permits and cannot
	// assign.
	overrideParamNotAssignable = "declared under override_params by POST /projects/import (gitlab-api-live.json, 19.6.1-ee) and permitted for a project by lib/gitlab/import_export/project/import_export.yml, but Group::RelationTreeRestorer#update_params! hands it to Project#assign_attributes, which cannot take it: topics is the has_many :topics association with Projects::Topic (app/models/project.rb), which a list of names does not fill, and the project has no jobs_enabled writer at all (lib/api/projects.rb renames it to builds_enabled for the create and the edit alone), so either one raises, the restore fails and the import with it; builds_access_level sets what jobs_enabled would, and client-go's CreateProjectOptions carries both for the project create"
	// achievementAvatarUpload is the reason the avatar upload is absent under
	// its SDK key.
	achievementAvatarUpload = "offered as AvatarInput (avatar_filename, avatar_content_type, and avatar_file_path or avatar_content_base64), which the handler assembles into the *gl.GraphQLUpload opts.Avatar takes"
	typNameString           = "string"
	typNameInt64            = "int64"
)

// acceptedOutputRenames suppresses specific MCP output json tags from
// R-OUTPUT-EXTRA: deliberate 1:1 renames of a genuine scalar (1:1 means data
// fidelity, not byte-identical keys). It is intentionally conservative — only
// true scalar renames belong here, never flattened-duplication tags (those are
// genuine findings, e.g. branches `commit_id` flattening `commit.id`).
//
// Key = "<package>.<MCP output type>.<tag>", the form the other five tables
// take, with a one-line rationale as the value. There is deliberately no form
// without a package: a key naming only a type and a tag excuses that tag on
// every package's type of that name, which is how a rename adjudicated for one
// package would silence an invented field in another.
//
// It is empty, and that is a healthy state rather than an unfinished one. Its
// one entry declared branches.Output's branch_name, which that type stopped
// publishing when it came to mirror gl.Branch under the SDK's own name key,
// and the entry excused nothing from then on.
var acceptedOutputRenames = &declarationTable{name: "acceptedOutputRenames", entries: map[string]string{}}

// isAcceptedRename reports whether the tag of an MCP output type is an
// allowlisted deliberate rename in that package.
func (r *diffRun) isAcceptedRename(pkg, mcpType, tag string) bool {
	return r.answer(acceptedOutputRenames, pkg+"."+mcpType+"."+tag)
}

// curatedRefSubsets marks MCP output types that are DOCUMENTED REFERENCE SUBSETS
// of a larger SDK struct: a nested object the GitLab REST API documents as
// returning only an identity subset for a given endpoint (e.g. a board's nested
// `group` returns id/name/web_url, not the full ~60-field Group). For these types
// the SDK-struct comparison would falsely count every omitted deep field as
// "missing output"; the official API doc is the 1:1 ground truth, so MissingFields
// is suppressed. ExtraFields (invented scalars) and TypeMismatches are STILL
// reported — we still forbid inventing fields and still type-check kept fields.
//
// Each entry cites the doc/api/<file> that justifies the subset, so the curation
// is criterion-based (what the endpoint documents) rather than arbitrary. The
// type also carries a `// Documented reference subset per doc/api/<file>` comment
// at its definition for inline traceability. Key = "<package>.<MCP output type>".
var curatedRefSubsets = &declarationTable{name: "curatedRefSubsets", entries: map[string]string{
	// Populated per package as outputs are reconciled to the official API docs
	// (https://gitlab.com/gitlab-org/gitlab/-/raw/master/doc/api/<file>).
	//
	// environments — nested objects of the "Retrieve an environment" response
	// (doc/api/environments.md#retrieve-an-environment).
	"environments.DeploymentOutput":            docEnvRetrieve,
	"environments.DeploymentEnvironmentOutput": docEnvRetrieve,
	"environments.DeployableUserOutput":        docEnvRetrieve,
	"environments.DeployableCommitOutput":      docEnvRetrieve,
	"environments.DeployableRunnerOutput":      docEnvRetrieve,

	// jobs — nested objects of the job response (doc/api/jobs.md#get-a-single-job).
	"jobs.CommitObject":       docJobsSingle,
	"jobs.UserObject":         docJobsSingle,
	"jobs.ProjectObject":      docJobsSingle,
	"jobs.PipelineInfoObject": "jobs.md#list-pipeline-trigger-jobs",

	// boards — nested objects of the board / board-list responses (doc/api/boards.md).
	"boards.ProjectOutput":   docBoards,
	"boards.BasicUserOutput": docBoards,
	"boards.LabelOutput":     docBoards,

	// deployments — nested objects of the deployment response (doc/api/deployments.md).
	"deployments.EnvironmentOutput":      docDeployments,
	"deployments.DeployableOutput":       docDeployments,
	"deployments.DeployableUserOutput":   docDeployments,
	"deployments.DeployableCommitOutput": docDeployments,
	"deployments.DeployableRunnerOutput": docDeployments,

	// pipelineschedules — nested objects of the schedule response (doc/api/pipeline_schedules.md).
	"pipelineschedules.OwnerOutput": docPipelineSched,

	// mrapprovals — nested user/group reference objects of the approval-rule /
	// approval-state responses (doc/api/merge_request_approvals.md).
	"mrapprovals.BasicUserOutput": docMRApprovals,
	"mrapprovals.GroupOutput":     docMRApprovals,

	// projects — owner is a documented identity subset of the full gl.User
	// (doc/api/projects.md owner.* attribute table).
	"projects.OwnerOutput": "projects.md",

	// uploads / groupmarkdownuploads — uploaded_by is a documented {id,name,username}
	// subset (doc/api/project_markdown_uploads.md, doc/api/group_markdown_uploads.md).
	"uploads.UploadedByOutput":              "project_markdown_uploads.md",
	"groupmarkdownuploads.UploadedByOutput": "group_markdown_uploads.md",

	// groupboards — nested refs of the group-board responses (doc/api/group_boards.md).
	// The board's assignee is not among them: it is read off the captured
	// answer straight into its documented shape, so no converter pairs it with
	// a client-go struct (docAddedFields below).
	"groupboards.GroupRefOutput": docGroupBoards,
	"groupboards.LabelOutput":    docGroupBoards,

	// groupepicboards — nested refs of the epic-board responses (doc/api/group_epic_boards.md).
	"groupepicboards.GroupRefOutput":  docGroupEpicBoards,
	"groupepicboards.ListLabelOutput": docGroupEpicBoards,

	// pipelinetriggers — owner/user are documented identity subsets of gl.User
	// (doc/api/pipeline_triggers.md).
	"pipelinetriggers.UserOutput":      docPipelineTriggers,
	"pipelinetriggers.BasicUserOutput": docPipelineTriggers,

	// groupreleases: the commit is a documented subset (doc/api/group_releases.md).
	"groupreleases.CommitOutput": "group_releases.md",

	// tags — the tag's nested commit is a documented identity subset (doc/api/tags.md).
	"tags.CommitOutput": "tags.md",
}}

// isCuratedRefSubset reports whether the MCP output type (scoped by package) is a
// doc-justified reference subset whose omitted-vs-full-SDK fields are not flagged.
func (r *diffRun) isCuratedRefSubset(pkg, mcpType string) bool {
	return r.answer(curatedRefSubsets, pkg+"."+mcpType)
}

// docOmittedFields lists individual top-level SDK result fields the official API
// doc does NOT include in the documented response for that endpoint, so the MCP
// output intentionally omits them: the doc is the 1:1 ground truth (we expose what
// the endpoint returns, not every field of the SDK struct). Unlike
// curatedRefSubsets (a whole nested reference type), this is per-field on a primary
// output type. Each entry cites the doc/api/<file>. Key = "<pkg>.<MCP type>.<tag>".
var docOmittedFields = &declarationTable{name: "docOmittedFields", entries: map[string]string{
	// mrapprovals and mergerequests: gl.MergeRequestApprovals declares
	// approvals_before_merge, and neither entity GitLab answers the approvals
	// GET, the approve or the unapprove with exposes it: not the four keys a
	// Community Edition instance sends, and not the approval state an
	// Enterprise one sends instead. The other nineteen keys the struct declares
	// beyond the four are published, read off the captured answer with their
	// presence, since every Enterprise build sends them.
	"mrapprovals.ConfigOutput.approvals_before_merge":    docApprovalsBeforeMergeNeverSent,
	"mergerequests.ApproveOutput.approvals_before_merge": docApprovalsBeforeMergeNeverSent,
	// runners: gl.RunnerDetails carries Token because client-go reuses one
	// struct for the runner endpoints, and GitLab mints a runner's
	// authentication token once, at registration. The runner details response
	// never carries it, so the field was the zero value on every call.
	"runners.DetailsOutput.token": docRunnerDetailsGET,
	// epics: gl.WorkItem is the struct of every work item type, and an Epic
	// does not carry the ITERATION widget, so iteration_id was null on every
	// epic response. parent is exposed flattened, as the parent_iid and
	// parent_path pair the widget carries.
	//
	// The REST epic's own omissions (user_notes_count and url, which gl.Epic
	// declares and no epic endpoint sends) are not declared here: no converter
	// pairs an epic output with gl.Epic, so a key for either would answer
	// nothing. subscribed, reference and label_details would need no key even
	// then, since gl.Epic declares none of them. Why each is absent, and what to
	// declare if a converter takes gl.Epic again, is recorded beside the
	// converters in internal/tools/epics (toLinkItem).
	"epics.Output.iteration_id": epicPhantomWidget,
	"epics.Output.parent":       "exposed flattened as parent_iid + parent_path (the two fields of gl.WorkItemIID)",
	// securityattributes: CategorySummary is the category nested under an
	// attribute, and gl.SecurityCategory is the struct of the category reads
	// too. The create and update mutations client-go sends (security_attributes.go)
	// select securityCategory { id name description multipleSelection
	// editableState templateType } and not its securityAttributes, so the
	// category under an attribute never carries the list; the attribute it
	// would list is the one the category is nested under.
	"securityattributes.CategorySummary.security_attributes": "not selected: client-go's securityAttributeCreate and " +
		"securityAttributeUpdate documents select the nested securityCategory without securityAttributes, so the key is " +
		"empty on every attribute the two mutations answer with",
}}

// docApprovalsBeforeMergeNeverSent cites the two entities the approvals GET,
// the approve and the unapprove are answered with, neither of which exposes
// the key client-go declares.
//
// It cites GitLab's source rather than doc/api/merge_request_approvals.md,
// the form most entries here take, because that page prints neither shape
// whole: its examples are a subset of the Enterprise answer, and it never
// shows the Community one. It is one literal rather than a concatenation, as
// is the one below, because gremlins mutates the operator of a constant
// expression and no test can execute a constant to catch it.
const docApprovalsBeforeMergeNeverSent = "lib/api/entities/merge_request_approvals.rb (the four keys present_approval renders on Community Edition) and ee/lib/api/entities/approval_state.rb (what ee/lib/ee/api/merge_request_approvals.rb renders on every Enterprise build instead) expose no approvals_before_merge; the key is the merge request's, exposed by ee/lib/ee/api/entities/merge_request_basic.rb"

// docApprovalStateInvalidRules cites the entity that sends the one key of the
// Enterprise approval state client-go does not declare.
const docApprovalStateInvalidRules = "ee/lib/api/entities/approval_state.rb exposes invalid_approvers_rules (Entities::ApprovalRuleShort: id, name, rule_type), which every Enterprise build answers the approvals GET, the approve and the unapprove with; gl.MergeRequestApprovals does not declare it, so it is read off the captured answer (ADR-0021)"

// docRunnerDetailsGET cites the record rather than the prose page:
// runners.md prints one example body for the whole page, so the prose
// cannot tell the registration response from the details one.
//
// The record is GitLab's generated OpenAPI document. The citation used to be
// spelled from the package that held a pinned copy of it in this repository;
// the copy is gone, replaced by a record taken from a booted GitLab, and the
// citation stays as it is because it is evidence about what was read and
// when, not a path a reader is invited to open here. It is one literal for
// the reason the constants at the top of this file are.
const docRunnerDetailsGET = "GitLab's generated OpenAPI document (doc/api/openapi/openapi_v2.yaml) (GET /api/v4/runners/{id} and PUT /api/v4/runners/{id} declare no token; POST /api/v4/runners, the registration endpoint, answers with id, token and token_expires_at, which runners.Output carries)"

// isDocOmittedField reports whether an SDK field is a doc-justified intentional
// omission on a primary MCP output type.
func (r *diffRun) isDocOmittedField(pkg, mcpType, tag string) bool {
	return r.answer(docOmittedFields, pkg+"."+mcpType+"."+tag)
}

// docAddedFields is the symmetric carve-out to docOmittedFields: documented API
// response fields the client-go SDK struct does NOT expose, which we surface via a
// raw-REST/GraphQL fetch (client.GL().NewRequest+Do into a superset struct, per
// ADR-0006). Because the SDK struct lacks them, they would otherwise be flagged as
// R-OUTPUT-EXTRA ("invented"); they are NOT invented — the official API doc returns
// them. Each entry cites the doc/api/<file>. Key = "<pkg>.<MCPType>.<tag>". These
// fields carry `omitempty` so they degrade gracefully on older GitLab versions that
// don't return them.
var docAddedFields = &declarationTable{name: "docAddedFields", entries: withMemberRolePermissions(map[string]string{
	// jobs — documented in doc/api/jobs.md but absent from gl.Job / gl.JobRunner;
	// fetched via raw REST (rawGetJob/rawListJobs into the jobAPI superset).
	"jobs.Output.archived":          docJobsSingle,
	"jobs.Output.runner_manager":    docJobsSingle,
	"jobs.RunnerObject.ip_address":  docJobsSingle,
	"jobs.RunnerObject.online":      docJobsSingle,
	"jobs.RunnerObject.paused":      docJobsSingle,
	"jobs.RunnerObject.runner_type": docJobsSingle,
	"jobs.RunnerObject.status":      docJobsSingle,
	// The three counts API::Entities::User sends on a job's or a bridge's user
	// to a caller who may read the profile, which gl.User does not model; read
	// beside it by the jobAPI decode and off the captured answer
	// (toolutil.JobExtra).
	"jobs.UserObject.followers":   docJobsSingle,
	"jobs.UserObject.following":   docJobsSingle,
	"jobs.UserObject.is_followed": docJobsSingle,

	// deployments — deployable.project {ci_job_token_scope_enabled} is documented in
	// doc/api/deployments.md but absent from gl.DeploymentDeployable; fetched via raw
	// REST (rawGetDeployment/rawListDeployments into the deploymentAPI superset).
	"deployments.DeployableOutput.project": docDeployments,

	// mrapprovals — approval rule `overridden` is documented (approval_state/list/
	// create/update rule responses) but absent from gl.MergeRequestApprovalRule;
	// fetched via raw REST (rawApprovalState/rawListApprovalRules/rawMutateApprovalRule).
	"mrapprovals.RuleOutput.overridden": docMRApprovals,

	// mrapprovals and mergerequests: the one key of the Enterprise approval
	// state client-go does not declare, read off the captured answer rather
	// than a raw fetch, and published on both outputs that carry the state.
	"mrapprovals.ConfigOutput.invalid_approvers_rules":    docApprovalStateInvalidRules,
	"mergerequests.ApproveOutput.invalid_approvers_rules": docApprovalStateInvalidRules,

	// invites: queued_users is documented in doc/api/invitations.md on the
	// add-a-member response for an instance with member promotion management
	// enabled, and absent from gl.InvitesResult; fetched via raw REST
	// (postInvitation into the invitesResultAPI superset). The page is spelled
	// with its doc/api prefix here so -validate-docs scans it: the table's own
	// values carry only the bare file name, which docCitationRE does not match.
	"invites.InviteResultOutput.queued_users": "invitations.md#add-a-member-to-a-group-or-project",

	// epics: the object half of the dual-shape labels array belongs to the
	// endpoint whose parameter asks for it, and the author carries two keys
	// neither client-go author struct declares. The twelve fields the REST epic
	// adds to gl.Epic are not declared here, for the reason the omissions above
	// give: no converter pairs an epic output with gl.Epic.
	"epics.Output.label_details":         docEpicsLabelDetails,
	"epics.BasicUserOutput.locked":       docEpicsAuthor,
	"epics.BasicUserOutput.public_email": docEpicsAuthor,

	// notes and discussions — four fields lib/api/entities/note.rb exposes that
	// gl.Note does not declare, and the two resolution flags
	// lib/api/entities/discussion.rb exposes that gl.Discussion does not. Read
	// from the captured response beside the SDK's own decode (ADR-0021,
	// toolutil.CapturedNote and CapturedDiscussion) rather than a raw fetch, so
	// the route, the options and the pagination stay client-go's. The entities
	// are the evidence; the pages print each field somewhere, and are cited for
	// where.
	"issuenotes.Output.imported":                     docNotesIssueList,
	"issuenotes.Output.imported_from":                docNotesIssueList,
	"issuenotes.Output.commands_changes":             docNotesWikiRetrieve,
	"issuenotes.Output.suggestions":                  docDiscussionsMRList,
	"mrnotes.Output.imported":                        docNotesIssueList,
	"mrnotes.Output.imported_from":                   docNotesIssueList,
	"mrnotes.Output.commands_changes":                docNotesWikiRetrieve,
	"mrnotes.Output.suggestions":                     docDiscussionsMRList,
	"snippetnotes.Output.imported":                   docNotesIssueList,
	"snippetnotes.Output.imported_from":              docNotesIssueList,
	"snippetnotes.Output.commands_changes":           docNotesWikiRetrieve,
	"snippetnotes.Output.suggestions":                docDiscussionsMRList,
	"commitdiscussions.NoteOutput.imported":          docNotesIssueList,
	"commitdiscussions.NoteOutput.imported_from":     docNotesIssueList,
	"commitdiscussions.NoteOutput.commands_changes":  docNotesWikiRetrieve,
	"commitdiscussions.NoteOutput.suggestions":       docDiscussionsMRList,
	"commitdiscussions.Output.resolvable":            docDiscussionsMRList,
	"commitdiscussions.Output.resolved":              docDiscussionsMRList,
	"mrdiscussions.NoteOutput.imported":              docNotesIssueList,
	"mrdiscussions.NoteOutput.imported_from":         docNotesIssueList,
	"mrdiscussions.NoteOutput.commands_changes":      docNotesWikiRetrieve,
	"mrdiscussions.NoteOutput.suggestions":           docDiscussionsMRList,
	"mrdiscussions.Output.resolvable":                docDiscussionsMRList,
	"mrdiscussions.Output.resolved":                  docDiscussionsMRList,
	"issuediscussions.NoteOutput.imported":           docNotesIssueList,
	"issuediscussions.NoteOutput.imported_from":      docNotesIssueList,
	"issuediscussions.NoteOutput.commands_changes":   docNotesWikiRetrieve,
	"issuediscussions.NoteOutput.suggestions":        docDiscussionsMRList,
	"issuediscussions.Output.resolvable":             docDiscussionsMRList,
	"issuediscussions.Output.resolved":               docDiscussionsMRList,
	"snippetdiscussions.NoteOutput.imported":         docNotesIssueList,
	"snippetdiscussions.NoteOutput.imported_from":    docNotesIssueList,
	"snippetdiscussions.NoteOutput.commands_changes": docNotesWikiRetrieve,
	"snippetdiscussions.NoteOutput.suggestions":      docDiscussionsMRList,
	"snippetdiscussions.Output.resolvable":           docDiscussionsMRList,
	"snippetdiscussions.Output.resolved":             docDiscussionsMRList,

	// members — what lib/api/entities/member.rb exposes that gl.GroupMember
	// and gl.ProjectMember do not declare, read from the captured response
	// (ADR-0021, toolutil.CapturedMember and CapturedMembers) in the three
	// packages that present a member. The project struct also lacks the
	// public_email and group_saml_identity the group struct carries.
	"groupmembers.Output.locked":              docGroupMembersList,
	"groupmembers.Output.membership_state":    docGroupMembersList,
	"groupmembers.Output.two_factor_enabled":  docGroupMembersList,
	"groupmembers.Output.group_scim_identity": docGroupMembersList,
	"groupmembers.Output.override":            docGroupMembersList,
	"groups.MemberOutput.locked":              docGroupMembersList,
	"groups.MemberOutput.membership_state":    docGroupMembersList,
	"groups.MemberOutput.two_factor_enabled":  docGroupMembersList,
	"groups.MemberOutput.group_scim_identity": docGroupMembersList,
	"groups.MemberOutput.override":            docGroupMembersList,
	"members.Output.locked":                   docProjectMembersList,
	"members.Output.public_email":             docProjectMembersList,
	"members.Output.membership_state":         docProjectMembersList,
	"members.Output.group_saml_identity":      docProjectMembersList,
	"members.Output.group_scim_identity":      docProjectMembersList,
	"members.Output.override":                 docProjectMembersList,

	// The answer to adding or editing a member carries the same member, and
	// beside it what GitLab answers without one: the users an administrator
	// has to approve first, and the status of a call adding several users. The
	// server fills the status when GitLab sent the member or a queued user
	// alone.
	"groupmembers.WriteOutput.locked":              docGroupMembersList,
	"groupmembers.WriteOutput.membership_state":    docGroupMembersList,
	"groupmembers.WriteOutput.two_factor_enabled":  docGroupMembersList,
	"groupmembers.WriteOutput.group_scim_identity": docGroupMembersList,
	"groupmembers.WriteOutput.override":            docGroupMembersList,
	"groupmembers.WriteOutput.status":              docGroupMembersAdd,
	"groupmembers.WriteOutput.queued_users":        docGroupMembersAdd,
	"members.WriteOutput.locked":                   docProjectMembersList,
	"members.WriteOutput.public_email":             docProjectMembersList,
	"members.WriteOutput.membership_state":         docProjectMembersList,
	"members.WriteOutput.group_saml_identity":      docProjectMembersList,
	"members.WriteOutput.group_scim_identity":      docProjectMembersList,
	"members.WriteOutput.override":                 docProjectMembersList,
	"members.WriteOutput.status":                   docProjectMembersAdd,
	"members.WriteOutput.queued_users":             docProjectMembersAdd,

	// runners and labels: one field each (three on a runner)
	// that the entity sends on every object and the client-go struct does not
	// declare, read from the captured response (ADR-0021, the readers in
	// toolutil/sent_shapes.go).
	"runners.Output.created_at":                  docRunnersList,
	"runners.Output.created_by":                  docRunnersList,
	"runners.Output.job_execution_status":        docRunnersList,
	"runners.DetailsOutput.created_at":           docRunnersDetails,
	"runners.DetailsOutput.created_by":           docRunnersDetails,
	"runners.DetailsOutput.job_execution_status": docRunnersDetails,
	"labeldata.Output.description_html":          docLabelsList,
	"labels.Output.description_html":             docLabelsList,
	"grouplabels.Output.description_html":        docGroupLabelsList,

	// groups, issues and projects — the three entity families whose Grape
	// entity sends keys the client-go struct does not declare, read from the
	// captured response (ADR-0021, the readers in toolutil/sent_shapes.go).
	// A key appears twice where one type embeds the other, because the diff
	// sees the promoted field on both.
	"groups.Output.allow_personal_snippets":                                 docGroupsList,
	"groups.Output.auto_duo_code_review_enabled":                            docGroupsList,
	"groups.Output.built_in_project_templates_enabled":                      docGroupsList,
	"groups.Output.duo_core_features_enabled":                               docGroupsList,
	"groups.Output.duo_namespace_access_rules":                              docGroupsList,
	"groups.Output.lock_built_in_project_templates_enabled":                 docGroupsList,
	"groups.Output.lock_resource_access_token_notify_inherited":             docGroupsList,
	"groups.Output.resource_access_token_notify_inherited":                  docGroupsList,
	"groups.Output.show_diff_preview_in_email":                              docGroupsList,
	"groups.Output.web_based_commit_signing_enabled":                        docGroupsList,
	"groups.DetailOutput.allow_personal_snippets":                           docGroupsGet,
	"groups.DetailOutput.auto_ban_user_on_excessive_projects_download":      docGroupsGet,
	"groups.DetailOutput.auto_duo_code_review_enabled":                      docGroupsGet,
	"groups.DetailOutput.built_in_project_templates_enabled":                docGroupsGet,
	"groups.DetailOutput.duo_core_features_enabled":                         docGroupsGet,
	"groups.DetailOutput.duo_namespace_access_rules":                        docGroupsGet,
	"groups.DetailOutput.lock_built_in_project_templates_enabled":           docGroupsGet,
	"groups.DetailOutput.lock_resource_access_token_notify_inherited":       docGroupsGet,
	"groups.DetailOutput.resource_access_token_notify_inherited":            docGroupsGet,
	"groups.DetailOutput.service_access_tokens_expiration_enforced":         docGroupsGet,
	"groups.DetailOutput.show_diff_preview_in_email":                        docGroupsGet,
	"groups.DetailOutput.step_up_auth_required_oauth_provider":              docGroupsGet,
	"groups.DetailOutput.unique_project_download_limit":                     docGroupsGet,
	"groups.DetailOutput.unique_project_download_limit_alertlist":           docGroupsGet,
	"groups.DetailOutput.unique_project_download_limit_allowlist":           docGroupsGet,
	"groups.DetailOutput.unique_project_download_limit_interval_in_seconds": docGroupsGet,
	"groups.DetailOutput.web_based_commit_signing_enabled":                  docGroupsGet,
	"groups.HookOutput.repository_update_events":                            docGroupHooks,
	"groups.HookOutput.duo_flow_callback_enabled":                           docGroupHooks,
	"groups.HookOutput.log_successful_deliveries":                           docGroupHooks,
	"groups.HookOutput.log_failed_deliveries":                               docGroupHooks,

	"issues.BasicOutput.blocking_issues_count": docIssuesList,
	"issues.BasicOutput.start_date":            docIssuesList,
	"issues.BasicOutput.type":                  docIssuesList,
	"issues.Output.blocking_issues_count":      docIssuesList,
	"issues.Output.epic_iid":                   docIssuesList,
	"issues.Output.has_tasks":                  docIssuesList,
	"issues.Output.imported":                   docIssuesList,
	"issues.Output.imported_from":              docIssuesList,
	"issues.Output.severity":                   docIssuesList,
	"issues.Output.start_date":                 docIssuesList,
	"issues.Output.task_status":                docIssuesList,
	"issues.Output.type":                       docIssuesList,

	"projects.Output.description_html":                             docProjectsGet,
	"projects.Output.duo_dependency_bump_breaking_changes_enabled": docProjectsGet,
	"projects.Output.duo_foundational_flows_enabled":               docProjectsGet,
	"projects.Output.secret_push_protection_enabled":               docProjectsGet,
	"projects.Output.security_policy_pipeline_must_succeed":        docProjectsGet,
	"projects.Output.show_diff_preview_in_email":                   docProjectsGet,
	"projects.HookOutput.duo_flow_callback_enabled":                docProjectHooks,
	"projects.HookOutput.log_successful_deliveries":                docProjectHooks,
	"projects.HookOutput.log_failed_deliveries":                    docProjectHooks,
	"projects.ApprovalRuleOutput.coverage_minimum_threshold":       docMRApprovals,
	"projects.ProjectUserOutput.locked":                            docProjectUsersList,
	"projects.ProjectUserOutput.public_email":                      docProjectUsersList,

	// namespaces: the compute-minute usage ee/lib/ee/api/entities/namespace.rb
	// renders through ee/lib/api/entities/ci/minutes/usage.rb for an owner of
	// a top-level namespace, which client-go's Namespace does not model, read
	// from the captured response (ADR-0021, toolutil.CapturedNamespace).
	"namespaces.Output.ci_minutes_usage": docNamespaces,

	// tokens: lib/api/entities/personal_access_token.rb exposes granular on
	// every token; an impersonation token adds its own flag and the user_id
	// gl.ImpersonationToken does not model, and a project or group token adds
	// the resource pair of lib/api/entities/resource_access_token.rb. All are
	// read from the captured response (ADR-0021, the token readers in
	// toolutil/sent_shapes.go); granular_scopes and the impersonation token's
	// description come from client-go since v3.50.0, but for a group's
	// credential inventory, whose token type it does not model the scopes on,
	// and last_used_ips on every token since v3.71.0.
	"users.CurrentUserPATOutput.granular":        docPATList,
	"impersonationtokens.PATOutput.granular":     docPATList,
	"impersonationtokens.Output.granular":        docImpersonationPage,
	"impersonationtokens.Output.impersonation":   docImpersonationPage,
	"impersonationtokens.Output.user_id":         docImpersonationPage,
	"groupserviceaccounts.PATOutput.granular":    docServiceAccountPATs,
	"groupcredentials.PATOutput.granular":        docGroupPATs,
	"groupcredentials.PATOutput.granular_scopes": docGroupPATs,
	"projectserviceaccounts.PATOutput.granular":  docServiceAccountPATs,
	"accesstokens.Output.granular":               docProjectTokensList,
	"accesstokens.Output.resource_type":          docGroupTokensList,
	"accesstokens.Output.resource_id":            docGroupTokensList,

	// merge requests: what lib/api/entities/merge_request_basic.rb sends on
	// every merge request that neither gl.BasicMergeRequest nor gl.MergeRequest
	// declares, read from the captured response (ADR-0021,
	// toolutil.CapturedMergeRequest and CapturedMergeRequests). Four of them are
	// the older spelling of a key the entity also sends under a newer name and
	// GitLab keeps sending both. work_in_progress is here only on the types
	// paired with the lean struct: gl.MergeRequest declares it and
	// gl.BasicMergeRequest does not, so a list published the key and filled it
	// from nothing. The rendered pair is on toolutil.MergeRequestOutput alone,
	// which the two merge request packages alias, because it is the only shape
	// serving the one route that declares render_html.
	"mergerequests.Output.approvals_before_merge":           docMergeRequests,
	"mergerequests.Output.merge_status":                     docMergeRequests,
	"mergerequests.Output.reference":                        docMergeRequests,
	"mergerequests.Output.title_html":                       docMergeRequestRender,
	"mergerequests.Output.description_html":                 docMergeRequestRender,
	"mergerequests.DependencyOutput.blocked_merge_request":  docMergeRequestBlocks,
	"deploymentmergerequests.Output.approvals_before_merge": docMergeRequests,
	"deploymentmergerequests.Output.merge_status":           docMergeRequests,
	"deploymentmergerequests.Output.reference":              docMergeRequests,
	"deploymentmergerequests.Output.title_html":             docMergeRequestRender,
	"deploymentmergerequests.Output.description_html":       docMergeRequestRender,
	"issues.RelatedMROutput.approvals_before_merge":         docMergeRequests,
	"issues.RelatedMROutput.merge_status":                   docMergeRequests,
	"issues.RelatedMROutput.reference":                      docMergeRequests,
	"issues.RelatedMROutput.work_in_progress":               docMergeRequests,

	// The related merge requests of an issue are rendered with the entity of a
	// single one, and client-go decodes them into BasicMergeRequest. lock_version
	// is documented on the single reads and exposed by the same entity.
	"issues.RelatedMRDetailOutput.approvals_before_merge":          docIssueRelatedMRs,
	"issues.RelatedMRDetailOutput.merge_status":                    docIssueRelatedMRs,
	"issues.RelatedMRDetailOutput.reference":                       docIssueRelatedMRs,
	"issues.RelatedMRDetailOutput.work_in_progress":                docIssueRelatedMRs,
	"issues.RelatedMRDetailOutput.changes_count":                   docIssueRelatedMRs,
	"issues.RelatedMRDetailOutput.diff_refs":                       docIssueRelatedMRs,
	"issues.RelatedMRDetailOutput.first_deployed_to_production_at": docIssueRelatedMRs,
	"issues.RelatedMRDetailOutput.head_pipeline":                   docIssueRelatedMRs,
	"issues.RelatedMRDetailOutput.latest_build_finished_at":        docIssueRelatedMRs,
	"issues.RelatedMRDetailOutput.latest_build_started_at":         docIssueRelatedMRs,
	"issues.RelatedMRDetailOutput.lock_version":                    docMergeRequests,
	"issues.RelatedMRDetailOutput.merge_error":                     docIssueRelatedMRs,
	"issues.RelatedMRDetailOutput.pipeline":                        docIssueRelatedMRs,
	"issues.RelatedMRDetailOutput.user":                            docIssueRelatedMRs,

	// users: what GitLab's user entities send on a user that client-go's User
	// declares on no field of its own, read from the captured response
	// (ADR-0021, toolutil.CapturedUser and CapturedInstanceUser). The three
	// UserPublic counts are on all four types that publish a user, since every
	// route filling them presents that entity; the seven profile keys that
	// entity exposes beside them are fields of User since client-go v3.47.0.
	// The other six are on internal/tools/users alone, the only package
	// serving the routes that send them: bio_html on GET /users/:id, the
	// licensed trio on the two administrator routes, provisioned_by_project_id
	// wherever an administrator is answered, and unconfirmed_email on
	// POST /service_accounts. The three group-scoped types are held to those
	// same six by the audit and answered in
	// cmd/audit_1to1/internal/paths/sent_declarations.go instead.
	"users.Output.followers":                      docUsers,
	"users.Output.following":                      docUsers,
	"users.Output.is_followed":                    docUsers,
	"users.Output.bio_html":                       docUsers,
	"users.Output.unconfirmed_email":              docServiceAccounts,
	"users.Output.enterprise_group_id":            docUsersEnterpriseGroup,
	"users.Output.enterprise_group_associated_at": docUsersEnterpriseGroup,
	"users.Output.provisioned_by_group_id":        docUsers,
	"users.Output.provisioned_by_project_id":      docUsers,
	"enterpriseusers.Output.followers":            docUsers,
	"enterpriseusers.Output.following":            docUsers,
	"enterpriseusers.Output.is_followed":          docUsers,
	"groups.ProvisionedUserOutput.followers":      docUsers,
	"groups.ProvisionedUserOutput.following":      docUsers,
	"groups.ProvisionedUserOutput.is_followed":    docUsers,
	"groupsaml.SAMLUserOutput.followers":          docUsers,
	"groupsaml.SAMLUserOutput.following":          docUsers,
	"groupsaml.SAMLUserOutput.is_followed":        docUsers,

	// issuelinks: what API::Entities::RelatedIssue sends on a related issue
	// that client-go's IssueRelation declares on no field of its own, read
	// from the captured response (ADR-0021, issuelinks.capturedRelations).
	// RelatedIssue inherits API::Entities::Issue, so nineteen of these are on
	// every response of the one route this type serves; the four licensed
	// ones and task_status arrive under their own condition. `subscribed` is
	// the one key of that entity this type does not publish, because the
	// route turns its presenter option off, and it is answered in
	// cmd/audit_1to1/internal/paths/sent_declarations.go instead.
	"issuelinks.RelationOutput._links":                 docIssueLinksRelation,
	"issuelinks.RelationOutput.blocking_issues_count":  docIssueLinksRelation,
	"issuelinks.RelationOutput.closed_at":              docIssueLinksRelation,
	"issuelinks.RelationOutput.closed_by":              docIssueLinksRelation,
	"issuelinks.RelationOutput.discussion_locked":      docIssueLinksRelation,
	"issuelinks.RelationOutput.downvotes":              docIssueLinksRelation,
	"issuelinks.RelationOutput.epic":                   docIssueLinksEpic,
	"issuelinks.RelationOutput.epic_iid":               docIssueLinksEpic,
	"issuelinks.RelationOutput.has_tasks":              docIssueLinksRelation,
	"issuelinks.RelationOutput.health_status":          docIssueLinksLicensed,
	"issuelinks.RelationOutput.imported":               docIssueLinksRelation,
	"issuelinks.RelationOutput.imported_from":          docIssueLinksRelation,
	"issuelinks.RelationOutput.issue_type":             docIssueLinksRelation,
	"issuelinks.RelationOutput.iteration":              docIssueLinksLicensed,
	"issuelinks.RelationOutput.merge_requests_count":   docIssueLinksRelation,
	"issuelinks.RelationOutput.moved_to_id":            docIssueLinksRelation,
	"issuelinks.RelationOutput.service_desk_reply_to":  docIssueLinksRelation,
	"issuelinks.RelationOutput.severity":               docIssueLinksRelation,
	"issuelinks.RelationOutput.start_date":             docIssueLinksRelation,
	"issuelinks.RelationOutput.task_completion_status": docIssueLinksRelation,
	"issuelinks.RelationOutput.task_status":            docIssueLinksRelation,
	"issuelinks.RelationOutput.time_stats":             docIssueLinksRelation,
	"issuelinks.RelationOutput.type":                   docIssueLinksRelation,
	"issuelinks.RelationOutput.upvotes":                docIssueLinksRelation,

	// issuelinks: what API::Entities::IssueBasic sends on either issue of a
	// link that client-go's Issue declares on no field of its own, read from
	// the captured response of the get and create calls (ADR-0021,
	// issuelinks.capturedLink). lib/api/entities/issue_link.rb renders both
	// positions using IssueBasic, and doc/api/issue_links.md abbreviates the
	// two objects, so the citation is the page that prints the basic issue's
	// keys in full.
	"issuelinks.IssueRefOutput.blocking_issues_count": docIssuesList,
	"issuelinks.IssueRefOutput.start_date":            docIssuesList,
	"issuelinks.IssueRefOutput.type":                  docIssuesList,

	// pipelines: the twelve keys API::Entities::Ci::Pipeline adds to
	// API::Entities::Ci::PipelineBasic, which is what gl.PipelineInfo models.
	// Read from the captured response (ADR-0021, pipelines.CapturedOutput) on
	// the one route filling this type that presents the full entity, the
	// merge request pipeline creation in internal/tools/mergerequests. The two
	// pipeline lists present the basic entity and send none of them, which is
	// why every one carries omitempty.
	"pipelines.Output.before_sha":      docMRCreatePipeline,
	"pipelines.Output.tag":             docMRCreatePipeline,
	"pipelines.Output.yaml_errors":     docMRCreatePipeline,
	"pipelines.Output.user":            docMRCreatePipeline,
	"pipelines.Output.started_at":      docMRCreatePipeline,
	"pipelines.Output.finished_at":     docMRCreatePipeline,
	"pipelines.Output.committed_at":    docMRCreatePipeline,
	"pipelines.Output.duration":        docMRCreatePipeline,
	"pipelines.Output.queued_duration": docMRCreatePipelineQueue,
	"pipelines.Output.coverage":        docMRCreatePipeline,
	"pipelines.Output.detailed_status": docMRCreatePipeline,
	"pipelines.Output.archived":        docMRCreatePipeline,
})}

// memberRolePermissionTypes are the output types that publish the customizable
// permissions API::Entities::MemberRole sends and client-go's MemberRole
// declares no field for, every one of them through toolutil.MemberRoleExtra:
// the member role routes' own output, which reads them off the capture
// (memberroles.capturedRole and capturedRoles), and the member_role a
// membership nests, published whole since issue 1603 and read off the capture
// of the member beside the SDK's decode (toolutil.CapturedMember and
// CapturedMembers, and the approved access request's ApprovedMemberExtra). The
// three packages' MemberRoleOutput are aliases of the shared shape, and the
// diff reports each under its own package.
var memberRolePermissionTypes = []string{
	"memberroles.Output",
	"toolutil.MemberRoleOutput",
	"members.MemberRoleOutput",
	"groupmembers.MemberRoleOutput",
	"groups.MemberRoleOutput",
}

// memberRolePermissions are those permissions as the pinned live record lists
// them. The entity exposes each with `default: false` and no condition, so all
// of them are on every role it renders, wherever it is nested.
var memberRolePermissions = []string{
	"admin_ai_catalog_item", "admin_ai_catalog_item_consumer", "admin_integrations",
	"admin_protected_branch", "admin_protected_environments", "admin_runners",
	"admin_security_attributes", "apply_security_scan_profiles", "archive_subgroup",
	"create_security_scan_profiles", "delete_security_scan_profiles", "destroy_package",
	"dismiss_vulnerability", "pull_container_image", "push_container_image", "read_admin_cicd",
	"read_admin_groups", "read_admin_monitoring", "read_admin_projects", "read_admin_subscription",
	"read_admin_users", "read_agent_artifacts", "read_compliance_dashboard",
	"read_container_registry_protection_rule", "read_crm_contact", "read_package_protection_rule",
	"read_security_attribute", "read_security_scan_profiles", "read_virtual_registry",
	"update_sec_ai_workflow_settings", "update_security_scan_profiles",
	"update_vulnerability_severity", "update_vulnerability_status",
}

// withMemberRolePermissions adds to entries one declaration for each pair of
// [memberRolePermissionTypes] and [memberRolePermissions], all citing
// docMemberRolePermissions, and returns entries. They are generated rather
// than spelled out because they are one fact, the entity's permission list,
// said of five types, and a list written five times is a list that drifts.
func withMemberRolePermissions(entries map[string]string) map[string]string {
	for _, typ := range memberRolePermissionTypes {
		for _, key := range memberRolePermissions {
			entries[typ+"."+key] = docMemberRolePermissions
		}
	}
	return entries
}

// isDocAddedField reports whether an MCP output field is a doc-justified field we
// surface via raw-API fetch despite the SDK struct lacking it.
func (r *diffRun) isDocAddedField(pkg, mcpType, tag string) bool {
	return r.answer(docAddedFields, pkg+"."+mcpType+"."+tag)
}

// acceptedExtraOutputs adjudicates the remaining R-OUTPUT-EXTRA fields that are
// legitimate but are NOT raw-fetched REST fields (so they don't belong in
// docAddedFields). Each entry carries an explicit rationale. Two key forms:
//   - "<pkg>.<MCPType>"        — whole-type accept (every field of a GraphQL-sourced
//     output whose SDK struct carries no json tags, so a REST-tag diff flags all
//     fields; the data is real and documented by the GraphQL schema).
//   - "<pkg>.<MCPType>.<tag>"  — single-field accept (a server-composed/derived field
//     that is not an API field, or an SDK field the SDK struct leaves json-untagged).
//
// This makes the auditor's extra-output total fully explained: every accepted extra
// is here with a reason, so any NEW extra surfaces as a genuine finding.
var acceptedExtraOutputs = &declarationTable{name: "acceptedExtraOutputs", entries: map[string]string{
	// GraphQL-sourced output type: epics maps a GraphQL response struct
	// (gl.WorkItem) that carries no REST json tags, so the REST-tag diff flags
	// every documented GraphQL field as extra. The fields are real and documented
	// by the GraphQL schema (https://docs.gitlab.com/api/graphql/reference/).
	"epics.Output": "GraphQL work-item-era epic fields (gl.Epic/gl.WorkItem GraphQL structs); documented by the GraphQL schema",

	// Server-composed convenience fields (not API fields): we derive these for the
	// model, they are additive and intentional.
	"events.ContributionEventOutput.target_url":     "server-composed clickable URL via toolutil.BuildTargetURL; not an API field",
	"events.ProjectEventOutput.target_url":          "server-composed clickable URL via toolutil.BuildTargetURL; not an API field",
	"orbit.QueryOutput.formatted_text":              "the text/plain body GitLab answers POST /orbit/query with for the llm format (writeLLMResultResponse in workhorse/internal/orbit/sendquery.go), read through QueryRaw and published under the name the other Orbit llm answers use; a body with no keys has no struct field to pair with",
	"mergerequests.ApproveOutput.approved_by_count": "server-counted length of the approved_by list GitLab sends with an approve or an unapprove; not an API field",

	// SDK-sourced field the SDK leaves json-untagged: gl.Feature.Gates exists and is
	// the documented feature-flag `gates` array; the SDK struct field carries no json
	// tag so the REST-tag diff flags the snake_case output key as extra.
	"features.FeatureItem.gates": "documented feature-flag gates array, sourced from gl.Feature.Gates (SDK field is json-untagged)",

	// SDK-sourced value the SDK exposes as a method rather than a field:
	// gl.WorkItemSavedView.GID() renders the GraphQL global ID the saved view
	// mutations address the view by, so the model needs it even though the
	// field diff has nothing to pair it with.
	"workitemsavedviews.Item.gid": "GraphQL global ID from gl.WorkItemSavedView.GID(); the SDK exposes it as a method, so there is no field to pair with",

	// GitLab's commands-only answer (issue 1999): a note create, a thread
	// create or reply, a commit comment or a note edit whose body held only
	// quick actions is answered with 202 and lib/api/entities/note.rb's
	// NoteCommands entity, {commands_changes, summary}, rather than a note or
	// a thread (API::Helpers::NotesHelpers#process_note_creation_result).
	// client-go decodes that into a zero gl.Note, gl.Discussion or
	// gl.CommitComment, so the status and the changes are read from the
	// captured answer (toolutil.CapturedNoteWrite and its siblings) and set
	// only on that answer. The note and thread types are shared, so the
	// snippet and wiki packages, whose noteables GitLab runs no quick action
	// on, carry the field and never set it.
	"toolutil.NoteOutput.quick_actions_status":                 noteCommandsReason,
	"toolutil.DiscussionThreadNoteOutput.quick_actions_status": noteCommandsReason,
	"toolutil.DiscussionThreadOutput.quick_actions_status":     noteCommandsReason,
	"toolutil.DiscussionThreadOutput.commands_changes":         noteCommandsReason,
	"issuenotes.Output.quick_actions_status":                   noteCommandsReason,
	"mrnotes.Output.quick_actions_status":                      noteCommandsReason,
	"snippetnotes.Output.quick_actions_status":                 noteCommandsReason,
	"wikis.NoteOutput.quick_actions_status":                    noteCommandsReason,
	"groupwikis.NoteOutput.quick_actions_status":               noteCommandsReason,
	"commitdiscussions.NoteOutput.quick_actions_status":        noteCommandsReason,
	"commitdiscussions.Output.quick_actions_status":            noteCommandsReason,
	"commitdiscussions.Output.commands_changes":                noteCommandsReason,
	"issuediscussions.NoteOutput.quick_actions_status":         noteCommandsReason,
	"issuediscussions.Output.quick_actions_status":             noteCommandsReason,
	"issuediscussions.Output.commands_changes":                 noteCommandsReason,
	"mrdiscussions.NoteOutput.quick_actions_status":            noteCommandsReason,
	"mrdiscussions.Output.quick_actions_status":                noteCommandsReason,
	"mrdiscussions.Output.commands_changes":                    noteCommandsReason,
	"snippetdiscussions.NoteOutput.quick_actions_status":       noteCommandsReason,
	"snippetdiscussions.Output.quick_actions_status":           noteCommandsReason,
	"snippetdiscussions.Output.commands_changes":               noteCommandsReason,
	"commits.CommentOutput.quick_actions_status":               noteCommandsReason,
	"commits.CommentOutput.commands_changes":                   noteCommandsReason,

	// The same answer to an edit: GitLab has deleted the note the edit was
	// given by then (Notes::UpdateService#delete_note), and the output names
	// it, from the request rather than the answer, which carries no ID.
	"toolutil.NoteOutput.deleted_note_id":                 deletedNoteReason,
	"toolutil.DiscussionThreadNoteOutput.deleted_note_id": deletedNoteReason,
	"issuenotes.Output.deleted_note_id":                   deletedNoteReason,
	"mrnotes.Output.deleted_note_id":                      deletedNoteReason,
	"snippetnotes.Output.deleted_note_id":                 deletedNoteReason,
	"wikis.NoteOutput.deleted_note_id":                    deletedNoteReason,
	"groupwikis.NoteOutput.deleted_note_id":               deletedNoteReason,
	"commitdiscussions.NoteOutput.deleted_note_id":        deletedNoteReason,
	"issuediscussions.NoteOutput.deleted_note_id":         deletedNoteReason,
	"mrdiscussions.NoteOutput.deleted_note_id":            deletedNoteReason,
	"snippetdiscussions.NoteOutput.deleted_note_id":       deletedNoteReason,
}}

// deletedNoteReason is why a note output carries the ID of the note an edit
// of quick actions alone deleted.
const deletedNoteReason = "set only on GitLab's 202 NoteCommands answer to an edit whose body held only quick actions, which deletes the edited note; the ID is the note_id the edit sent, since the answer carries none, and it is not a field of the note entity"

// noteCommandsReason is why a note, thread or commit comment output carries
// the quick actions status and changes of GitLab's commands-only answer.
const noteCommandsReason = "set only from GitLab's 202 NoteCommands answer to a write whose body held only quick actions, read from the captured response because client-go decodes it into a zero object; not a field of the note, discussion or commit note entity"

// isAcceptedExtraOutput reports whether an extra MCP output field/type is an
// adjudicated legitimate extra (GraphQL-sourced, server-derived, or SDK-untagged),
// checking the whole-type key first then the per-field key.
//
// The order is also what decides which key a finding uses up: a per-field key
// beside a whole-type key for the same type is never reached, so it answers
// nothing and is reported stale rather than kept as a second copy of a
// decision the whole-type key already made.
func (r *diffRun) isAcceptedExtraOutput(pkg, mcpType, tag string) bool {
	return r.answer(acceptedExtraOutputs, pkg+"."+mcpType) ||
		r.answer(acceptedExtraOutputs, pkg+"."+mcpType+"."+tag)
}

// acceptedMissingInputs adjudicates R-INPUT "missing" fields that are legitimate
// and intentional — the SDK *Options field IS exposed and wired, but the auditor's
// tag diff cannot see it. Each entry carries an explicit rationale. Two key forms:
//   - "<pkg>.<MCPType>"        — whole-type accept (e.g. an input that deliberately
//     exposes only a curated subset of a very large SDK options struct).
//   - "<pkg>.<MCPType>.<tag>"  — single-field accept (deliberate json-key rename,
//     a param modeled on a nested object/slice element, a deprecated param the
//     current endpoint replaced, or an SDK options field the endpoint doesn't accept).
//
// MCPType may also name a struct of ours an input's values go through on the
// way to a helper that builds the options, the struct the helper takes
// (projects.userProjectFilter, notifications.eventFields): the key answers
// that struct's own pair and every pair found through a caller that went
// through it, in whichever package the input is declared.
//
// This makes the auditor's missing-input total fully explained: every accepted
// miss is here with a reason, so any NEW genuine gap still surfaces.
var acceptedMissingInputs = &declarationTable{name: "acceptedMissingInputs", entries: map[string]string{
	// Deliberate json-key renames: the SDK param is exposed under a clearer/doc-correct
	// MCP key and wired to the SDK field.
	"branches.CreateInput.branch":               "exposed as branch_name (wired to opts.Branch)",
	"branches.ProtectInput.name":                "exposed as branch_name (wired to opts.Name)",
	"tags.ProtectTagInput.name":                 "exposed as tag_name (wired to opts.Name)",
	"epics.ListInput.include_ancestor_groups":   "exposed as include_ancestors (wired to opts.IncludeAncestorGroups)",
	"epics.ListInput.include_descendant_groups": "exposed as include_descendants (wired to opts.IncludeDescendantGroups)",
	"epics.ListInput.labels":                    "exposed as label_name []string (wired to opts.Labels)",
	"pipelines.ListMineInput.cursor":            "exposed as page_token, the next_page_token a page publishes: a next link is applied whole by toolutil.KeysetContinuation, its cursor included, and a bare cursor is wired to opts.Cursor",

	// Declared by a route whose path carries the same name, which wins.
	"branches.ProtectedUpdateInput.name":      ruleNameTakenFromThePath,
	"groupprotectedbranches.UpdateInput.name": ruleNameTakenFromThePath,

	// Modeled by client-go on a route that does not declare it.
	"mergerequests.ListInput.non_archived":         "not offered: GET /projects/:id/merge_requests declares no non_archived (lib/api/merge_requests.rb declares it on the global and the group list alone), so GitLab drops the one ListProjectMergeRequestsOptions sends",
	"issues.ListInput.not[in]":                     notDeclaredUnderNot,
	"issues.ListInput.not[my_reaction_emoji]":      notDeclaredUnderNot,
	"issues.ListGroupInput.not[search]":            notDeclaredUnderNot,
	"issues.ListGroupInput.not[in]":                notDeclaredUnderNot,
	"issues.ListGroupInput.not[my_reaction_emoji]": notDeclaredUnderNot,
	"issues.ListAllInput.not[search]":              notDeclaredUnderNot,
	"issues.ListAllInput.not[in]":                  notDeclaredUnderNot,
	"issues.ListAllInput.not[my_reaction_emoji]":   notDeclaredUnderNot,

	// Offered under its own name and sent beside the options.
	"issuestatistics.statisticsFilters.assignee_username": "exposed as assignee_username and sent as assignee_username[], since client-go writes the list as the bare key once per name",

	// Phantom widget inputs: gl.*WorkItemOptions is the options struct of every
	// work item type, and an Epic carries neither the ITERATION nor the
	// CRM_CONTACTS widget, so GitLab refuses each of these on an epic. The
	// widgets GitLab 19.7 gives the type in
	// ee/app/models/work_items/types_framework/system_defined/definitions/epic.rb
	// are AI_SESSION, ASSIGNEES, AWARD_EMOJI, COLOR, CURRENT_USER_TODOS,
	// CUSTOM_FIELDS, DESCRIPTION, HEALTH_STATUS, HIERARCHY, LABELS,
	// LINKED_ITEMS, MILESTONE, NOTES, NOTIFICATIONS, PARTICIPANTS,
	// START_AND_DUE_DATE, STATUS, TIME_TRACKING, VERIFICATION_STATUS and
	// WEIGHT, while Issue and Task carry the other two.
	// internal/tools/workitems exposes them, because there the type is the
	// caller's to choose.
	"epics.CreateInput.iteration_id":        epicPhantomWidget,
	"epics.CreateInput.crm_contact_ids":     epicPhantomWidget,
	"epics.UpdateInput.iteration_id":        epicPhantomWidget,
	"epics.UpdateInput.crm_contact_ids":     epicPhantomWidget,
	"epics.ListInput.iteration_id":          epicPhantomWidget,
	"epics.ListInput.iteration_cadence_id":  epicPhantomWidget,
	"epics.ListInput.iteration_wildcard_id": epicPhantomWidget,
	"epics.ListInput.crm_contact_id":        epicPhantomWidget,
	"epics.ListInput.crm_organization_id":   epicPhantomWidget,

	// The release filters are left out for the other reason: Group.workItems
	// declares both, so they are accepted here, and what an epic lacks is a
	// release to be filtered by rather than the widget.
	"epics.ListInput.release_tag":             epicReleaseFilter,
	"epics.ListInput.release_tag_wildcard_id": epicReleaseFilter,

	// Work item options this action pins rather than publishes.
	"epics.ListInput.types":           "pinned to EPIC: this action lists epics, and the type is what makes it that action rather than workitems.list",
	"epics.ListInput.returned_fields": "pinned to the fragment the epic output maps; a caller choosing it could select iteration, a widget an Epic does not carry",

	// Deprecated params the current endpoint replaced.
	"grouplabels.DeleteInput.name": "deprecated DELETE /groups/:id/labels name param; current endpoint uses label_id in path",
	"grouplabels.UpdateInput.name": "deprecated PUT /groups/:id/labels name param; current endpoint uses label_id in path",
	// client-go offers a priority on both group label option structs, which no
	// group label route declares and GitLab's label helper applies to a project
	// label only (lib/api/helpers/label_helpers.rb), so it was sent and did
	// nothing (issue 1306).
	"grouplabels.CreateInput.priority": groupLabelPriority,
	"grouplabels.UpdateInput.priority": groupLabelPriority,
	// The Bitbucket Cloud app-password pair, which no current GitLab or
	// Bitbucket accepts: GitLab 19.0 dropped both from POST /import/bitbucket,
	// an earlier instance refuses them beside the API token the action always
	// sends, and Atlassian disabled app passwords in June 2026.
	"importservice.ImportFromBitbucketCloudInput.bitbucket_username":     bitbucketAppPasswordPair,
	"importservice.ImportFromBitbucketCloudInput.bitbucket_app_password": bitbucketAppPasswordPair,

	// Project params client-go still models and GitLab no longer declares:
	// neither POST /projects nor PUT /projects/:id carries them in the live
	// record (gitlab-api-live.json, 19.4.1-ee), and lib/api/helpers/
	// projects_helpers.rb at v19.3.1-ee names none of them. Grape drops an
	// undeclared param, so a value offered here would be sent and ignored.
	// automatic_rebase_enabled is not among them: PUT /projects/:id declares
	// it from 19.4, and project.update offers it.
	"projects.CreateInput.build_coverage_regex":    projectParamGitLabDropped,
	"projects.CreateInput.operations_access_level": projectParamGitLabDropped,
	"projects.UpdateInput.build_coverage_regex":    projectParamGitLabDropped,
	"projects.UpdateInput.operations_access_level": projectParamGitLabDropped,

	// Nine options client-go's CreateProjectOptions carries that only the
	// update route declares: POST /projects reads declared_params alone, so
	// Grape drops each of them from a create. project.update offers them.
	"projects.CreateInput.ci_forward_deployment_enabled":   projectParamUpdateOnly,
	"projects.CreateInput.protect_merge_request_pipelines": projectParamUpdateOnly,
	"projects.CreateInput.issues_template":                 projectParamUpdateOnly,
	"projects.CreateInput.merge_requests_template":         projectParamUpdateOnly,
	"projects.CreateInput.merge_pipelines_enabled":         projectParamUpdateOnly,
	"projects.CreateInput.merge_trains_enabled":            projectParamUpdateOnly,
	"projects.CreateInput.merge_trains_skip_train_allowed": projectParamUpdateOnly,
	"projects.CreateInput.merge_train_enforcement":         projectParamUpdateOnly,
	"projects.CreateInput.reviewer_assignment_strategy":    projectParamUpdateOnly,

	// The group create offers none of what POST /groups drops, and the four
	// discussion note updates no created_at (issue 1670).
	"groups.CreateInput.math_rendering_limits_enabled":                     groupParamUpdateOnly,
	"groups.CreateInput.web_based_commit_signing_enabled":                  groupParamUpdateOnly,
	"groups.CreateInput.allow_personal_snippets":                           groupParamUpdateOnly,
	"groups.CreateInput.auto_ban_user_on_excessive_projects_download":      groupParamUpdateOnly,
	"groups.CreateInput.unique_project_download_limit":                     groupParamUpdateOnly,
	"groups.CreateInput.unique_project_download_limit_interval_in_seconds": groupParamUpdateOnly,
	"groups.CreateInput.unique_project_download_limit_allowlist":           groupParamUpdateOnly,
	"groups.CreateInput.unique_project_download_limit_alertlist":           groupParamUpdateOnly,
	"commitdiscussions.UpdateNoteInput.created_at":                         noteUpdateCreatedAtDropped,
	"issuediscussions.UpdateNoteInput.created_at":                          noteUpdateCreatedAtDropped,
	"mrdiscussions.UpdateNoteInput.created_at":                             noteUpdateCreatedAtDropped,
	"snippetdiscussions.UpdateNoteInput.created_at":                        noteUpdateCreatedAtDropped,

	// The entries of a group's protected branch rule offer none of the three
	// keys the route shares with a project's.
	"groupprotectedbranches.BranchPermissionInput.user_id":       groupRuleEntryRefused,
	"groupprotectedbranches.BranchPermissionInput.group_id":      groupRuleEntryRefused,
	"groupprotectedbranches.BranchPermissionInput.deploy_key_id": groupRuleEntryRefused,

	// A file upload offered in the shape every upload here takes rather than
	// as the SDK's *GraphQLUpload: avatar_filename and avatar_content_type
	// with either avatar_file_path or avatar_content_base64 (AvatarInput),
	// which the handler assembles into opts.Avatar.
	"achievements.CreateInput.avatar": achievementAvatarUpload,
	"achievements.UpdateInput.avatar": achievementAvatarUpload,

	// The ordering fields of gl.ListOptions are judged per action by the
	// required scope and R-PARAM ([orderingListFields]), so no list declares
	// them here. The project job list reads no include_retried.
	"jobs.ListProjectInput.include_retried": projectJobsListRetriedUnread,
	// The draft note list's options declare order_by and sort themselves,
	// which keeps them under R-INPUT, and its route declares neither.
	"mrdraftnotes.ListInput.order_by": draftNotesListUnordered,
	"mrdraftnotes.ListInput.sort":     draftNotesListUnordered,
	// The code, commit and wiki searches offer ref, since their scopes read a
	// repository, and the others answer it here.
	"search.IssuesInput.ref":        searchRefRepositoryScopes,
	"search.MergeRequestsInput.ref": searchRefRepositoryScopes,
	"search.MilestonesInput.ref":    searchRefRepositoryScopes,
	"search.UsersInput.ref":         searchRefRepositoryScopes,
	"search.NotesInput.ref":         searchRefRepositoryScopes,
	"search.ProjectsInput.ref":      searchRefRepositoryScopes,
	"search.SnippetsInput.ref":      searchRefRepositoryScopes,
	// The approval rules of a protected environment are paired with the
	// input element each rule is built from, and GitLab declares no
	// description of the access level among their params.
	"protectedenvs.ApprovalRuleInput.access_level_description":            envApprovalRuleDescription,
	"protectedenvs.UpdateApprovalRuleInput.access_level_description":      envApprovalRuleDescription,
	"groupprotectedenvs.ApprovalRuleInput.access_level_description":       envApprovalRuleDescription,
	"groupprotectedenvs.UpdateApprovalRuleInput.access_level_description": envApprovalRuleDescription,
	// The project milestone burndown is presented whole: GitLab pages nothing
	// on that route, so the paging fields of gl.ListOptions are plumbing.
	"milestones.GetBurndownChartEventsInput.per_page": milestoneBurndownUnpaged,
	"milestones.GetBurndownChartEventsInput.page":     milestoneBurndownUnpaged,
	// The group milestone burndown is answered by the same helper.
	"groupmilestones.GetBurndownChartEventsInput.per_page": groupMilestoneBurndownUnpaged,
	"groupmilestones.GetBurndownChartEventsInput.page":     groupMilestoneBurndownUnpaged,

	// SDK options fields the route declares and never reads. The deployment
	// merge request list takes merge_requests_base_params and presents
	// `Entities::MergeRequestBasic, current_user: current_user` whatever the
	// request said (lib/api/deployments.rb): the three are turned into
	// presenter options only by serializer_options_for in
	// lib/api/merge_requests.rb, which this route does not call, and
	// MergeRequestsFinder reads none of them. Offering them would promise a
	// model label objects, a simple view or a skipped recheck it cannot get.
	"deploymentmergerequests.ListInput.view":                      deploymentMergeRequestsInert,
	"deploymentmergerequests.ListInput.with_labels_details":       deploymentMergeRequestsInert,
	"deploymentmergerequests.ListInput.with_merge_status_recheck": deploymentMergeRequestsInert,
	// SDK options fields the route does not declare, or overwrites, so a value
	// offered here did nothing or the opposite of what it said.
	"deploymentmergerequests.ListInput.approver_ids":            deploymentMergeRequestsUndeclared,
	"deploymentmergerequests.ListInput.approved_by_ids":         deploymentMergeRequestsUndeclared,
	"deploymentmergerequests.ListInput.approved_by_usernames":   deploymentMergeRequestsUndeclared,
	"deploymentmergerequests.ListInput.non_archived":            deploymentMergeRequestsUndeclared,
	"environments.UpdateInput.name":                             environmentNameUndeclared,
	"integrations.SetJiraInput.active":                          jiraActiveOverwritten,
	"integrations.SetJiraInput.jira_issue_transition_automatic": jiraTransitionAutomaticUndeclared,
	"useremails.AddInput.skip_confirmation":                     ownEmailSkipConfirmationUndeclared,
	"badges.PreviewGroupInput.name":                             groupBadgePreviewNameUndeclared,
	// An SDK options field GitLab discards: app/models/user.rb ignores the
	// users.skype column since 18.4 and lib/api/users.rb declares no skype
	// param on POST /users or PUT /users/:id, so Grape drops the key.
	"users.CreateInput.skype": skypeDiscarded,
	"users.ModifyInput.skype": skypeDiscarded,
	// job_title is the same gap on the request side alone: the user entity
	// sends the stored job title, which the user outputs publish, and neither
	// route declares the param.
	"users.CreateInput.job_title": jobTitleDiscarded,
	"users.ModifyInput.job_title": jobTitleDiscarded,
	// Both limits are declared on the create and kept by the update alone.
	"users.CreateInput.shared_runners_minutes_limit":       userCreateMinutesDropped,
	"users.CreateInput.extra_shared_runners_minutes_limit": userCreateMinutesDropped,
	// An SDK options field one of the routes it is sent to does not declare.
	// The three notification updates share one options struct, and GitLab
	// declares new_epic for the account-wide and the group settings and not
	// for a project's (EE::NotificationSetting::EMAIL_EVENTS_MAPPING), so the
	// shared events the builder copies leave it out and the two inputs that
	// take it embed it on their own.
	"notifications.eventFields.new_epic": notificationNewEpicNotProjects,
	// The same options struct carries notification_email, which only the
	// account-wide update declares, so the shared events leave it out and
	// the account-wide input offers it on its own (issue 1306).
	"notifications.eventFields.notification_email": notificationEmailAccountWideOnly,
	// An SDK options field the route does not declare: PUT
	// /application/appearance takes no url (lib/api/appearance.rb), so Grape
	// drops the key and a caller who set it changed nothing (issue 1306).
	"appearance.UpdateInput.url": appearanceURLUndeclared,
	// SDK options fields every route that takes them declares and none reads.
	// Every project list goes through userProjectFilter, so the two keys
	// answer all five lists at once.
	"projects.userProjectFilter.repository_checksum_failed": projectChecksumFiltersUnread,
	"projects.userProjectFilter.wiki_checksum_failed":       projectChecksumFiltersUnread,
	// The contributed list's route reads four of the project filters without
	// declaring them and none of the rest, so its input offers the params the
	// route reads and nothing else.
	"projects.ListUserContributedProjectsInput": contributedProjectsUnfiltered,

	// Params modeled on a nested object / slice element per the full-nested-object
	// policy (the auditor flattens the SDK nested options into the parent input).
	"releaselinks.CreateBatchInput.name":              "modeled on the links[] slice element (LinkEntry.Name); auditor does not recurse named slice types",
	"releaselinks.CreateBatchInput.url":               "modeled on the links[] slice element (LinkEntry.URL)",
	"releaselinks.CreateBatchInput.direct_asset_path": "modeled on the links[] slice element (LinkEntry.DirectAssetPath)",
	"releaselinks.CreateBatchInput.filepath":          "modeled on the links[] slice element (LinkEntry.FilePath, deprecated alias)",
	"releaselinks.CreateBatchInput.link_type":         "modeled on the links[] slice element (LinkEntry.LinkType)",

	// The CreateProjectOptions fields GitLab does not declare under the
	// override_params of an import.
	"projectimportexport.ImportOverrideParamsInput.name":                            overrideParamPlacement,
	"projectimportexport.ImportOverrideParamsInput.path":                            overrideParamPlacement,
	"projectimportexport.ImportOverrideParamsInput.namespace_id":                    overrideParamPlacement,
	"projectimportexport.ImportOverrideParamsInput.default_branch":                  overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.build_coverage_regex":            overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.ci_forward_deployment_enabled":   overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.group_with_project_templates_id": overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.import_url":                      overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.initialize_with_readme":          overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.issues_template":                 overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.merge_pipelines_enabled":         overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.merge_requests_template":         overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.merge_train_enforcement":         overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.merge_trains_enabled":            overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.merge_trains_skip_train_allowed": overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.operations_access_level":         overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.protect_merge_request_pipelines": overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.repository_object_format":        overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.reviewer_assignment_strategy":    overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.template_name":                   overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.template_project_id":             overrideParamUndeclared,
	"projectimportexport.ImportOverrideParamsInput.use_custom_template":             overrideParamUndeclared,

	// The CreateProjectOptions fields GitLab declares under the
	// override_params of an import and the import never applies.
	"projectimportexport.ImportOverrideParamsInput.ci_config_path":                               overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.cicd_catalog_enabled":                         overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.container_expiration_policy_attributes":       overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.emails_disabled":                              overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.emails_enabled":                               overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.enforce_auth_checks_on_uploads":               overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.group_runners_enabled":                        overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.issue_branch_template":                        overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.lfs_enabled":                                  overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.merge_request_title_regex":                    overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.merge_request_title_regex_description":        overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.mirror":                                       overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.mirror_trigger_builds":                        overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.mr_default_title_template":                    overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.only_allow_merge_if_all_status_checks_passed": overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.packages_enabled":                             overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.public_jobs":                                  overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.repository_storage":                           overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.resource_group_default_process_mode":          overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.show_default_award_emojis":                    overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.tag_list":                                     overrideParamNotRestored,
	"projectimportexport.ImportOverrideParamsInput.warn_about_potentially_unwanted_characters":   overrideParamNotRestored,

	// The CreateProjectOptions fields the import permits under
	// override_params and fails on.
	"projectimportexport.ImportOverrideParamsInput.topics":       overrideParamNotAssignable,
	"projectimportexport.ImportOverrideParamsInput.jobs_enabled": overrideParamNotAssignable,
}}

// isAcceptedMissingInput reports whether an input pair's missing field is an
// adjudicated legitimate omission, checking the whole-type key first then
// per-field, with the same consequence for a shadowed per-field key that
// isAcceptedExtraOutput describes.
//
// The input's own keys come first, and then those of each struct of ours the
// pair went through, through naming them as [structPair.through] does. A
// declaration written on such a struct is about every input handed through
// it: every project list goes through projects.userProjectFilter, and what
// the struct offers is what each list offers, so the reason one key gives
// for the struct is the reason for all of them.
func (r *diffRun) isAcceptedMissingInput(pkg, mcpType, tag string, through []string) bool {
	if r.answer(acceptedMissingInputs, pkg+"."+mcpType) || r.answer(acceptedMissingInputs, pkg+"."+mcpType+"."+tag) {
		return true
	}
	return slices.ContainsFunc(through, func(typeKey string) bool {
		return r.answer(acceptedMissingInputs, typeKey) || r.answer(acceptedMissingInputs, typeKey+"."+tag)
	})
}

// keysetListFields are the two parameters of gl.ListOptions that ask GitLab
// for a keyset page, pagination and page_token, which client-go declares on
// ListOptions and on no other struct (gitlab.go at v3.56.1).
//
// R-INPUT leaves both to the keyset half of R-PAGE (issue 1165), which asks
// at the action's grain, from the routes the live record says it sends,
// whether the action should offer them: page_token offered where no route
// can be paged by keyset is one of its findings, and a keyset route an action
// sends without offering it is the other. What this rule could ask instead,
// whether an input struct carries both, is the same question at the coarser
// grain of a type, which two actions sending different routes can share, and
// answering it here took one declaration per field of every list GitLab pages
// by offset alone.
var keysetListFields = map[string]struct{}{"pagination": {}, "page_token": {}}

// leftToKeysetCheck reports whether a missing input field is one R-INPUT
// leaves to R-PAGE: a keyset parameter of gl.ListOptions on an input pair.
func leftToKeysetCheck(kind, tag string) bool {
	_, keyset := keysetListFields[tag]
	return kind == "input" && keyset
}

// orderingListFields are the two ordering parameters of gl.ListOptions,
// order_by and sort, which every list option struct of client-go embeds
// whether or not the route it fills declares either (gitlab.go at v3.65.0).
//
// R-INPUT leaves both to the two scopes that ask the question at the
// action's grain, from the routes the live record says it sends (issue
// 1670): the required scope reports an ordering field an input offers that
// no route declares, and R-PARAM one a route declares that no input offers.
// The rule mirrors [keysetListFields]. Asked here, of an input struct, it
// took one declaration per field of every list whose route orders by
// GitLab's own choice. A struct of client-go that declares order_by or sort
// itself is not this rule's: that field is the route's, and R-INPUT still
// holds an input to it.
var orderingListFields = map[string]struct{}{"order_by": {}, "sort": {}}

// leftToOrderingCheck reports whether a missing input field is one R-INPUT
// leaves to the required scope and R-PARAM: an ordering parameter of an input
// pair whose SDK struct is gl.ListOptions, or reaches the field only through
// an embedded gl.ListOptions.
func leftToOrderingCheck(kind, tag string, pair structPair) bool {
	if _, ordering := orderingListFields[tag]; !ordering || kind != "input" {
		return false
	}
	return isListOptions(pair.sdkNamed) || orderingFromListOptions(pair.sdkType, tag)
}

// isListOptions reports whether named is client-go's gl.ListOptions.
func isListOptions(named *types.Named) bool {
	return named != nil && named.Obj().Name() == "ListOptions" && shared.IsClientGoObject(named.Obj())
}

// orderingFromListOptions reports whether st reaches the ordering field tag
// through an embedded gl.ListOptions and declares no field of that tag itself,
// which would shadow the embedded one.
func orderingFromListOptions(st *types.Struct, tag string) bool {
	fromListOptions := false
	for i := range st.NumFields() {
		field := st.Field(i)
		if field.Embedded() {
			named, _ := field.Type().(*types.Named)
			fromListOptions = fromListOptions || isListOptions(named)
			continue
		}
		if shared.TagName(reflect.StructTag(st.Tag(i)), []string{tagKeyURL, tagKeyJSON}) == tag {
			return false
		}
	}
	return fromListOptions
}

// gap is one diffed MCP↔SDK struct pair under a package.
type gap struct {
	Kind    string `json:"kind"` // "input" or "output"
	MCPType string `json:"mcp_type"`
	SDKType string `json:"sdk_type"`
	// Via says how an input pair was found when it was not by the literal in
	// the handler that takes the input: "caller" for a literal a helper builds
	// out of the fields its caller hands it, "nested" for a struct an options
	// struct reaches through a field, paired with the struct its values are
	// read from. Empty for a handler's own literal and for every output.
	Via            string         `json:"via,omitempty"`
	MissingFields  []missingField `json:"missing_fields,omitempty"`
	TypeMismatches []typeMismatch `json:"type_mismatches,omitempty"`
	// ExtraFields lists MCP output json tags with no SDK counterpart — invented
	// output scalars the 1:1 rule forbids (R-OUTPUT-EXTRA). Populated only for
	// output pairs; input pairs legitimately carry non-Options params (path ids).
	ExtraFields []extraField `json:"extra_fields,omitempty"`
}

type missingField struct {
	Tag     string `json:"tag"`
	SDKType string `json:"sdk_type"`
	// Entity is the component GitLab's record says sends the field on the
	// routes the output type is filled from, for a missing output field the
	// record judged. See [EntityVerdict].
	Entity string `json:"entity,omitempty"`
	// Unjudged marks a missing output field of a type the record could not
	// judge, which is reported for want of evidence rather than on it.
	Unjudged bool `json:"unjudged,omitempty"`
}

type typeMismatch struct {
	Tag     string `json:"tag"`
	MCPType string `json:"mcp_type"`
	SDKType string `json:"sdk_type"`
}

// extraField is one MCP output json tag with no SDK result counterpart.
type extraField struct {
	Tag     string `json:"tag"`
	MCPType string `json:"mcp_type"`
}

// envelopeKeys is the MCP-envelope carve-out per the 1:1 policy: resource output
// must mirror the SDK result, but MCP-protocol / structural keys (pagination
// envelope and LLM next-step hints) are legitimately additive and are therefore
// exempt from R-OUTPUT-EXTRA. A json tag of "-" is also exempt (not serialized).
var envelopeKeys = map[string]struct{}{
	"pagination":  {},
	"page":        {},
	"per_page":    {},
	"total":       {},
	"total_pages": {},
	"next_page":   {},
	"prev_page":   {},
	"next_steps":  {},
}

// packageReport aggregates the gap pairs for one internal/tools package.
type packageReport struct {
	Package            string `json:"package"`
	InputPairs         int    `json:"input_pairs"`
	OutputPairs        int    `json:"output_pairs"`
	MissingInputCount  int    `json:"missing_input_count"`
	MissingOutputCount int    `json:"missing_output_count"`
	ExtraOutputCount   int    `json:"extra_output_count"`
	Gaps               []gap  `json:"gaps"`
}

// hasFindings reports whether the package carries at least one finding of any
// of the three classes, which is what -gaps-only keeps. It is a method of its
// own because the repository is the only other input the filter ever sees,
// and a tree whose input rows are all answered cannot say whether the input
// count is read at all.
func (pr packageReport) hasFindings() bool {
	return pr.MissingInputCount != 0 || pr.MissingOutputCount != 0 || pr.ExtraOutputCount != 0
}

// report is the JSON document written to the output path.
type report struct {
	SchemaVersion int           `json:"schema_version"`
	ClientGoPath  string        `json:"client_go_path"`
	Summary       reportSummary `json:"summary"`
	// StaleDeclarations lists every declaration table key that answered no
	// candidate finding of the run. It is reported whatever -gaps-only says,
	// since it is a finding rather than a package with none.
	StaleDeclarations []staleDeclaration `json:"stale_declarations,omitempty"`
	// AnsweredByRecord lists the output fields a client-go struct declares
	// that GitLab's record took off the missing list, each with its verdict.
	// It is context rather than work, so -gaps-only leaves it out; the summary
	// counts it either way.
	AnsweredByRecord []entityAnswer  `json:"answered_by_gitlab_record,omitempty"`
	Packages         []packageReport `json:"packages"`
}

type reportSummary struct {
	Packages            int `json:"packages"`
	PackagesWithGaps    int `json:"packages_with_gaps"`
	InputPairs          int `json:"input_pairs"`
	OutputPairs         int `json:"output_pairs"`
	MissingInputFields  int `json:"missing_input_fields"`
	MissingOutputFields int `json:"missing_output_fields"`
	// MissingOutputUnjudged counts the missing output fields of types GitLab's
	// record could not judge, which are among MissingOutputFields.
	MissingOutputUnjudged int `json:"missing_output_unjudged"`
	// MissingOutputNotSent, MissingOutputPublished and MissingOutputDeclared
	// count the fields the record took off the missing list, by verdict, and
	// are not among MissingOutputFields. See [EntityVerdict].
	MissingOutputNotSent   int `json:"missing_output_not_sent"`
	MissingOutputPublished int `json:"missing_output_published"`
	MissingOutputDeclared  int `json:"missing_output_declared"`
	ExtraOutputFields      int `json:"extra_output_fields"`
	TypeMismatches         int `json:"type_mismatches"`
	StaleDeclarations      int `json:"stale_declarations"`
}

// marshalIndent is the JSON encoder, a variable so a test can reach the
// encoding failure branch that a report of strings and ints never produces.
var marshalIndent = json.MarshalIndent

// Run builds the report for the given repository root and returns it as
// indented JSON (with a trailing newline). gapsOnly filters to entries with at
// least one finding, matching the original -gaps-only flag. entities judges
// each missing output field against what GitLab's record says the type's
// routes send (see [EntityVerdict]); nil reports every one of them, unjudged.
func Run(root string, gapsOnly bool, entities EntityJudge) ([]byte, error) {
	rep, err := buildReport(root, gapsOnly, entities)
	if err != nil {
		return nil, err
	}
	content, err := marshalIndent(rep, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal report: %w", err)
	}
	return append(content, '\n'), nil
}

func buildReport(root string, gapsOnly bool, entities EntityJudge) (report, error) {
	pkgs, err := shared.LoadToolPackages(root)
	if err != nil {
		return report{}, err
	}
	run := newDiffRun()
	run.entities = entities
	analyzed := make([]packageReport, 0, len(pkgs))
	reports := make([]packageReport, 0, len(pkgs))
	for _, pkg := range withSharedShapes(pkgs) {
		pr, ok := run.analyzePackage(pkg)
		if !ok {
			continue
		}
		analyzed = append(analyzed, pr)
		if gapsOnly && !pr.hasFindings() {
			continue
		}
		reports = append(reports, pr)
	}
	slices.SortFunc(reports, func(a, b packageReport) int { return strings.Compare(a.Package, b.Package) })
	// Judged after the loop and over every package, including the clean ones
	// -gaps-only is about to drop from the report: a declaration that answers a
	// candidate in a package with no finding left is doing its job. The
	// summary counts them too, so the flag shortens the list and changes no
	// count: a package with no missing or extra field still has its pairs and
	// its type mismatches.
	stale := run.staleDeclarations(declarationTables)
	summary := summarize(analyzed)
	summary.StaleDeclarations = len(stale)
	countAnswers(&summary, run.entityAnswers)
	answered := run.entityAnswers
	if gapsOnly {
		answered = nil
	}
	return report{
		SchemaVersion:     shared.SchemaVersion,
		ClientGoPath:      shared.ClientGoPkgPath,
		Summary:           summary,
		StaleDeclarations: stale,
		AnsweredByRecord:  answered,
		Packages:          reports,
	}, nil
}

// sharedShapesPathSuffix is how the package the domain packages share response
// shapes through ends its import path.
const sharedShapesPathSuffix = "/internal/toolutil"

// withSharedShapes returns the tool packages followed by the shared shapes
// package they import, when the load carries it with its syntax, which
// [shared.LoadToolPackages] does for a tree that has one.
//
// The field diff is the one rule that reads a converter, and the converters of
// the shapes every domain nests live there: toolutil.NewPipelineOutput fills a
// merge request's head_pipeline, NewBasicUserOutput every author. Read from
// the domain packages alone, a shape no domain package declares a converter of
// was paired with nothing, so a key client-go adds to gl.Pipeline reached no
// finding anywhere, since the domain's converter calls the shared one rather
// than reading the field itself. [CollectPairs] and [CollectOutputPairings]
// are left as they are: the enum rule and the type grain of the paths scope
// join on them, and what they would make of the shared pairs is a measurement
// of its own.
func withSharedShapes(pkgs []*packages.Package) []*packages.Package {
	out := slices.Clone(pkgs)
	for _, pkg := range pkgs {
		for path, imported := range pkg.Imports {
			if strings.HasSuffix(path, sharedShapesPathSuffix) && len(imported.Syntax) > 0 && imported.TypesInfo != nil {
				return append(out, imported)
			}
		}
	}
	return out
}

// Pair is one (MCP struct, SDK struct) pairing the field diff runs over,
// exported for the enum rule, which walks the same pairs and asks a different
// question of their fields: not whether a field exists on both sides, but
// whether the values a client-go enum type declares are the values we offer.
type Pair struct {
	// Kind is "input" (an MCP input struct against the SDK Options struct its
	// handler constructs) or "output" (an MCP output struct against the SDK
	// result struct its converter reads).
	Kind string
	// MCPName and MCPType are the MCP-side struct.
	MCPName string
	MCPType *types.Struct
	// MCPNamed is the named type behind MCPName once an alias is unwrapped.
	// For a local struct it lives in the tool package; for an alias such as
	// `type Output = toolutil.MergeRequestOutput` it is the target type, in
	// the target's package, which is the identity reflect reports for it.
	MCPNamed *types.Named
	// SDKName and SDKType are the client-go struct, the name qualified with
	// the last segment of its package path.
	SDKName string
	SDKType *types.Struct
	// SDKNamed is the client-go named type behind SDKName, the identity a rule
	// that meets the same struct as a method's parameter keys on.
	SDKNamed *types.Named
	// SDKURLTags is true for an Options struct, whose fields are named by
	// their url tag first and json tag second.
	SDKURLTags bool
	// Via is how an input pair was found, as [gap] spells it: empty for the
	// literal in the handler that takes the input, ViaCaller or ViaNested
	// otherwise.
	Via string
}

// The two ways an input pair is found besides the literal in the handler that
// takes the input.
const (
	// ViaCaller is a literal a helper with no input of its own builds, paired
	// with the input of a function that calls it with that input's fields.
	ViaCaller = "caller"
	// ViaNested is a literal of a struct an options struct reaches through a
	// field, paired with the struct its values are read from.
	ViaNested = "nested"
)

// CollectPairs returns every pairing analyzePackage diffs for one tool
// package, phantom inputs already dropped, inputs before outputs and each in
// (MCP name, SDK name) order.
func CollectPairs(pkg *packages.Package) []Pair {
	inputPairs, outputPairs := discoverPairs(pkg)
	out := make([]Pair, 0, len(inputPairs)+len(outputPairs))
	for _, pair := range sortedPairs(inputPairs) {
		if disjointPhantomInput(pair, inputPairs) {
			continue
		}
		out = append(out, pair.exported("input"))
	}
	for _, pair := range sortedPairs(outputPairs) {
		out = append(out, pair.exported("output"))
	}
	return out
}

// discoverPairs walks every function declaration of pkg and records the
// converter-derived output pairs and the handler-derived input pairs, the
// generic converters pkg instantiates with a type of its own included.
//
// The input pairs come in three kinds, recorded in that order so a pair two of
// them find keeps the more direct route: the literal in a handler, the
// literal a helper builds out of the fields a handler hands it, and the
// nested struct paired with the struct its values are read from.
func discoverPairs(pkg *packages.Package) (inputPairs, outputPairs map[[2]string]structPair) {
	inputPairs = map[[2]string]structPair{}
	outputPairs = map[[2]string]structPair{}
	decls := funcDecls(pkg)
	for _, file := range pkg.Syntax {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			collectConverter(pkg, fn, outputPairs)
			collectHandlerInputs(pkg, fn, decls, inputPairs)
		}
	}
	collectCallerInputs(pkg, inputPairs)
	collectNestedInputs(pkg, inputPairs)
	collectInstantiatedConverters(pkg, outputPairs)
	return inputPairs, outputPairs
}

func (r *diffRun) analyzePackage(pkg *packages.Package) (packageReport, bool) {
	inputPairs, outputPairs := discoverPairs(pkg)
	if len(inputPairs) == 0 && len(outputPairs) == 0 {
		return packageReport{}, false
	}
	pr := packageReport{Package: shortPackage(pkg.PkgPath)}
	for _, pair := range sortedPairs(inputPairs) {
		// FIX B: drop phantom input pairings where an Options composite-literal
		// built inside a secondary helper lookup (e.g. validatePosition building
		// ListMergeRequestDiffsOptions) is mis-attributed to an unrelated input
		// struct. See disjointPhantomInput for the exact (disjoint-and-not-sole)
		// rule that suppresses these without dropping genuine single-pairing gaps.
		if disjointPhantomInput(pair, inputPairs) {
			continue
		}
		pr.InputPairs++
		g := r.diffPair(pr.Package, "input", pair)
		pr.MissingInputCount += len(g.MissingFields)
		appendGapIfAny(&pr, g)
	}
	// FIX A: an MCP output type may be produced by MULTIPLE converters, each
	// pairing it to a DIFFERENT SDK result struct (e.g. mergerequests Output is
	// built from both BasicMergeRequest and the fuller MergeRequest). Diffing each
	// pairing independently falsely reports MergeRequest-only fields as EXTRA when
	// diffed vs the leaner BasicMergeRequest (and symmetrically MISSING). Group
	// output pairs by MCP type and diff once against the UNION of all paired SDK
	// structs so a field is MISSING/EXTRA only when absent from EVERY pairing.
	for _, group := range outputGroups(outputPairs) {
		pr.OutputPairs += len(group.pairs)
		g := r.diffOutputGroup(pr.Package, group)
		pr.MissingOutputCount += len(g.MissingFields)
		pr.ExtraOutputCount += len(g.ExtraFields)
		appendGapIfAny(&pr, g)
	}
	return pr, true
}

// outputGroup is the set of (MCP output, SDK result) pairs that share the same
// MCP output type name. Diffing is done once per group against the union of the
// SDK field maps (FIX A: union multi-converter pairings).
type outputGroup struct {
	mcpName string
	mcpType *types.Struct
	pairs   []structPair
}

// outputGroups buckets output pairs by their MCP type name and returns the
// groups in deterministic (mcpName) order. The MCP struct is identical across a
// group's pairs (same converter return type), so the first pair's struct is
// used as the canonical MCP side.
func outputGroups(pairs map[[2]string]structPair) []outputGroup {
	byName := map[string]*outputGroup{}
	for _, pair := range sortedPairs(pairs) {
		grp, ok := byName[pair.mcpName]
		if !ok {
			grp = &outputGroup{mcpName: pair.mcpName, mcpType: pair.mcpType}
			byName[pair.mcpName] = grp
		}
		grp.pairs = append(grp.pairs, pair)
	}
	out := make([]outputGroup, 0, len(byName))
	for _, grp := range byName {
		out = append(out, *grp)
	}
	slices.SortFunc(out, func(a, b outputGroup) int { return strings.Compare(a.mcpName, b.mcpName) })
	return out
}

// diffOutputGroup diffs one MCP output type against the UNION of every SDK
// result struct paired to it. A json tag is MISSING only when absent from the
// union of all paired SDK fields, and EXTRA only when absent from the union
// (after shared.NormalizeSDKTag + envelope carve-out + accepted-rename allowlist). A
// TypeMismatch is reported for a tag only when the MCP type is incompatible with
// the SDK type in EVERY pairing that carries that tag, so a field that is
// compatible in at least one pairing is not double-flagged.
func (r *diffRun) diffOutputGroup(pkg string, group outputGroup) gap {
	mcpFields := flattenFields(group.mcpType, []string{tagKeyJSON})

	// unionSDK maps each SDK json tag to one representative SDK type string (used
	// for the missing-field SDKType label). sdkTypesByTag collects every SDK type
	// seen for a tag so a mismatch is reported only when ALL are incompatible.
	unionSDK := map[string]string{}
	sdkTypesByTag := map[string][]string{}
	sdkNames := make([]string, 0, len(group.pairs))
	for _, pair := range group.pairs {
		sdkNames = append(sdkNames, pair.sdkName)
		for tag, sdkType := range flattenFields(pair.sdkType, []string{tagKeyJSON}) {
			if _, ok := unionSDK[tag]; !ok {
				unionSDK[tag] = sdkType
			}
			sdkTypesByTag[tag] = append(sdkTypesByTag[tag], sdkType)
		}
	}
	sort.Strings(sdkNames)

	g := gap{Kind: "output", MCPType: group.mcpName, SDKType: strings.Join(sdkNames, "|")}
	tags := make([]string, 0, len(unionSDK))
	for tag := range unionSDK {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	for _, tag := range tags {
		mcpType, present := mcpFields[tag]
		if !present {
			if alt, ok := mcpFields[shared.NormalizeSDKTag(tag)]; ok {
				mcpType, present = alt, true
			}
		}
		if !present {
			// Doc-grounded omissions intentionally drop SDK fields the endpoint does
			// not return (the cited API doc is the 1:1 ground truth): whole nested
			// reference subsets, and individual top-level fields.
			if r.isCuratedRefSubset(pkg, group.mcpName) || r.isDocOmittedField(pkg, group.mcpName, tag) {
				continue
			}
			// What is left is held to the entity the type's routes render, so a
			// field client-go declares and GitLab does not send there is no gap.
			judgment := r.judgeMissing(pkg, group.mcpName, g.SDKType, tag)
			if judgment.Verdict.reported() {
				g.MissingFields = append(g.MissingFields, missingField{
					Tag: tag, SDKType: unionSDK[tag], Entity: judgment.Entity,
					Unjudged: r.entities != nil && judgment.Verdict == EntityUnjudged,
				})
			}
			continue
		}
		// Report a mismatch only when the MCP type is incompatible with the SDK
		// type in EVERY pairing that carries this tag.
		if sdk, ok := allIncompatible(mcpType, sdkTypesByTag[tag]); ok {
			g.TypeMismatches = append(g.TypeMismatches, typeMismatch{Tag: tag, MCPType: mcpType, SDKType: sdk})
		}
	}
	g.ExtraFields = r.extraOutputFields(pkg, group.mcpName, mcpFields, unionSDK)
	return g
}

// allIncompatible reports whether mcpType is incompatible with EVERY SDK type in
// sdkTypes, returning a representative incompatible SDK type for the report. If
// the tag is compatible with at least one pairing it is not flagged (ok=false).
func allIncompatible(mcpType string, sdkTypes []string) (string, bool) {
	if len(sdkTypes) == 0 {
		return "", false
	}
	for _, sdk := range sdkTypes {
		if typesCompatible(mcpType, sdk) {
			return "", false
		}
	}
	return sdkTypes[0], true
}

func appendGapIfAny(pr *packageReport, g gap) {
	if len(g.MissingFields) > 0 || len(g.TypeMismatches) > 0 || len(g.ExtraFields) > 0 {
		pr.Gaps = append(pr.Gaps, g)
	}
}

// structPair links an MCP struct with the SDK struct it must mirror.
type structPair struct {
	mcpName  string
	mcpType  *types.Struct
	mcpNamed *types.Named
	sdkName  string
	sdkType  *types.Struct
	sdkNamed *types.Named
	// tag preference for the SDK side: url first for Options, json for results.
	sdkURLTags bool
	// via is how an input pair was found; see [Pair.Via].
	via string
	// through names, for a pair found through the caller of a helper, the
	// structs of ours the values went through on the way to the literal, as
	// a declaration key names a type ("projects.userProjectFilter"), sorted.
	// A declaration of acceptedMissingInputs written on one of them answers
	// the pair as it answers that struct's own pair.
	through []string
}

// exported renders the pair in its exported form.
func (p structPair) exported(kind string) Pair {
	return Pair{
		Kind:    kind,
		MCPName: p.mcpName, MCPType: p.mcpType, MCPNamed: p.mcpNamed,
		SDKName: p.sdkName, SDKType: p.sdkType, SDKNamed: p.sdkNamed,
		SDKURLTags: p.sdkURLTags,
		Via:        p.via,
	}
}

// inputPair is the record of an input pair between the MCP struct mcpNamed
// and the client-go struct sdkNamed, found by the route via.
func inputPair(mcpNamed *types.Named, mcpStruct *types.Struct, sdkNamed *types.Named, sdkStruct *types.Struct, via string) structPair {
	return structPair{
		mcpName: mcpNamed.Obj().Name(), mcpType: mcpStruct, mcpNamed: mcpNamed,
		sdkName: sdkTypeName(sdkNamed), sdkType: sdkStruct, sdkNamed: sdkNamed,
		sdkURLTags: true, via: via,
	}
}

// recordInputPair records pair unless a more direct route already recorded
// the same two structs. A pair recorded through a caller goes through what
// every route recorded after it went through: only a route through a caller
// goes through anything, and the kinds are recorded in order, so a later
// route is through a caller too or adds nothing.
func recordInputPair(out map[[2]string]structPair, pair structPair) {
	key := [2]string{pair.mcpName, pair.sdkNamed.Obj().Name()}
	recorded, exists := out[key]
	if !exists {
		out[key] = pair
		return
	}
	if recorded.via != ViaCaller {
		return
	}
	merged := append(slices.Clip(recorded.through), pair.through...)
	slices.Sort(merged)
	recorded.through = slices.Compact(merged)
	out[key] = recorded
}

func sortedPairs(pairs map[[2]string]structPair) []structPair {
	out := make([]structPair, 0, len(pairs))
	for _, pair := range pairs {
		out = append(out, pair)
	}
	slices.SortFunc(out, func(a, b structPair) int {
		return cmp.Or(strings.Compare(a.mcpName, b.mcpName), strings.Compare(a.sdkName, b.sdkName))
	})
	return out
}

// collectConverter detects func(...src *gl.Y...) LocalStruct converters and
// records the (MCP output, SDK result) pair.
func collectConverter(pkg *packages.Package, fn *ast.FuncDecl, out map[[2]string]structPair) {
	if fn.Type.Results == nil || len(fn.Type.Results.List) == 0 {
		return
	}
	resultExpr := fn.Type.Results.List[0].Type
	resultType := pkg.TypesInfo.TypeOf(resultExpr)
	mcpNamed, mcpStruct, mcpName, ok := localOrAliasNamedStruct(pkg, resultExpr, resultType)
	if !ok {
		return
	}
	var params []types.Type
	if fn.Type.Params != nil {
		for _, field := range fn.Type.Params.List {
			params = append(params, pkg.TypesInfo.TypeOf(field.Type))
		}
	}
	recordConverter(mcpNamed, mcpStruct, mcpName, params, out)
}

// collectInstantiatedConverters records the pairs of the generic converters
// pkg instantiates with an output type of its own, reading each
// instantiation's signature as collectConverter reads a declared one. A
// discussion package naming toolutil.CapturedThread[Output] converts a
// gl.Discussion into its own Output as surely as a converter it declared
// would, and without this the output falls out of the audit once the package
// stops declaring a wrapper around the call.
func collectInstantiatedConverters(pkg *packages.Package, out map[[2]string]structPair) {
	for _, instance := range pkg.TypesInfo.Instances {
		signature, isFunc := instance.Type.(*types.Signature)
		if !isFunc || signature.Results().Len() == 0 {
			continue
		}
		mcpNamed, mcpStruct, ok := localNamedStruct(pkg, signature.Results().At(0).Type())
		if !ok {
			continue
		}
		params := make([]types.Type, 0, signature.Params().Len())
		for param := range signature.Params().Variables() {
			params = append(params, param.Type())
		}
		recordConverter(mcpNamed, mcpStruct, mcpNamed.Obj().Name(), params, out)
	}
}

// recordConverter records the (MCP output, SDK result) pair of a converter
// answering with the MCP struct and taking params, when exactly one of them
// is a client-go result struct.
func recordConverter(mcpNamed *types.Named, mcpStruct *types.Struct, mcpName string, params []types.Type, out map[[2]string]structPair) {
	var sdkNamed *types.Named
	var sdkStruct *types.Struct
	sdkCount := 0
	for _, param := range params {
		named, st, isSDK := clientGoNamedStruct(param)
		if !isSDK {
			continue
		}
		// Exclude non-result SDK arguments so the output pair is not formed
		// against the wrong struct (R-OUTPUT-EXTRA false positives):
		//   - the pagination Response wrapper of list converters (the data
		//     slice would look "extra");
		//   - *Options request structs and time value types (ISOTime/time.Time)
		//     a converter may also accept alongside no genuine result struct.
		if nonResultSDKStruct(named) {
			continue
		}
		sdkNamed, sdkStruct = named, st
		sdkCount++
	}
	// When no genuine result struct remains after exclusion (e.g. a converter that
	// only took a Response wrapper or an *Options/time arg), skip the pair rather
	// than mis-pairing the MCP output against a non-result SDK struct.
	if sdkCount != 1 {
		return
	}
	// Skip unexported converter result types: they are internal mapping
	// intermediates (e.g. commits.commitFields, a shared struct embedded into the
	// real exported Output/DetailOutput), not serialized MCP output structs. Their
	// fields carry no json tags, so pairing them against the SDK result would flag
	// every SDK field as missing. Real MCP output structs are always exported.
	//
	// An empty name needs no check of its own: ast.IsExported("") is false, so
	// the name a resolver could not read is skipped by this same line.
	if !ast.IsExported(mcpName) {
		return
	}
	key := [2]string{mcpName, sdkNamed.Obj().Name()}
	out[key] = structPair{
		mcpName: mcpName, mcpType: mcpStruct, mcpNamed: mcpNamed,
		sdkName: sdkTypeName(sdkNamed), sdkType: sdkStruct, sdkNamed: sdkNamed, sdkURLTags: false,
	}
}

// collectHandlerInputs attributes every request literal inside fn to fn's MCP
// input struct: an &gl.XxxOptions{}, or a struct a client-go service method
// receives under another name. A nested struct is left to
// [collectNestedInputs], which pairs it with the struct its values are read
// from rather than with the handler's input.
//
// A literal fn sends that reads nothing of the input is a lookup of fn's
// own, and attributed to nothing, unless fn is a handler. A handler is what
// a model's call reaches, in one of the two shapes the catalog's routes
// take: answering with an output and an error, or exported and answering
// with an error alone, as the delete handlers are.
// pipelines.pipelineFailure is neither: it takes the wait's input, answers
// with an error alone and lists the failed jobs with constants, and the job
// list it sends is no request the wait's input describes. It sends the list
// whether it calls the service itself or hands the literal to a function of
// decls, the functions of the package with a body, that does, however deep
// the chain. A builder that sends nothing (systemhooks.hookAddOptions)
// builds for its input however the literal is filled, a helper call that
// fills it included, and so does one whose helpers send only options of
// their own, which it never hands them.
func collectHandlerInputs(pkg *packages.Package, fn *ast.FuncDecl, decls map[*types.Func]*ast.FuncDecl, out map[[2]string]structPair) {
	if fn.Body == nil {
		return
	}
	mcpNamed, mcpStruct, input, ok := handlerInputParam(pkg, fn)
	if !ok {
		return
	}
	handler := isHandler(pkg.TypesInfo, fn)
	var reading map[*ast.CompositeLit]bool
	if !handler {
		reading = readingLiterals(pkg.TypesInfo, fn.Body, input, decls)
	}
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		lit, isLit := node.(*ast.CompositeLit)
		if !isLit {
			return true
		}
		for _, named := range builtRequests(pkg.TypesInfo.TypeOf(lit)) {
			if !handler && !reading[lit] && sentThrough(pkg.TypesInfo, fn.Body, lit, named.Obj(), decls) {
				continue
			}
			_, st, _ := derefNamedStruct(named)
			recordInputPair(out, inputPair(mcpNamed, mcpStruct, named, st, ""))
		}
		return true
	})
}

// isHandler reports whether fn is a function a model's call reaches, in one
// of the two shapes toolutil.RouteAction and toolutil.RouteVoidAction take:
// one answering with an output and an error, the shape a handler registered
// from inside the package has too, and one the package exports answering
// with an error alone. An exported function of any other shape is a utility
// no route takes.
func isHandler(info *types.Info, fn *ast.FuncDecl) bool {
	return answersOutputAndError(info, fn) || (fn.Name.IsExported() && answersErrorAlone(info, fn))
}

// answersOutputAndError reports whether fn answers with two results, the
// second an error. The count is of results, every name of a field that
// declares several included, so (first, second Output, err error) is three.
func answersOutputAndError(info *types.Info, fn *ast.FuncDecl) bool {
	return fn.Type.Results.NumFields() == 2 && lastResultIsError(info, fn)
}

// answersErrorAlone reports whether fn answers with one result, an error.
func answersErrorAlone(info *types.Info, fn *ast.FuncDecl) bool {
	return fn.Type.Results.NumFields() == 1 && lastResultIsError(info, fn)
}

// lastResultIsError reports whether the last result fn declares is an error.
// It is asked only of a function that declares one.
func lastResultIsError(info *types.Info, fn *ast.FuncDecl) bool {
	results := fn.Type.Results.List
	return types.Identical(info.TypeOf(results[len(results)-1].Type), types.Universe.Lookup("error").Type())
}

// readingLiterals returns the composite literals of body that read something
// of input: one whose values read the input or a variable holding something
// of it, and one assigned to a variable that holds something of it, which is
// what a variable filled from the input after the literal built it holds,
// field by field, through a pointer to it or by a call that fills it, a
// call of one of decls read through its body. A function whose input has no
// name reads nothing of it.
func readingLiterals(info *types.Info, body *ast.BlockStmt, input *types.Var, decls map[*types.Func]*ast.FuncDecl) map[*ast.CompositeLit]bool {
	if input == nil {
		return map[*ast.CompositeLit]bool{}
	}
	return readingIn(info, body, heldFrom(info, body, input, decls))
}

// heldFrom returns input and the variables of body that hold something of
// it, filled from it after they were built included. Of several results of
// one call of a function of decls assigned at once, only those it hands
// back something of what it is handed in hold it, as
// [intermediates.assign] reads them.
func heldFrom(info *types.Info, body *ast.BlockStmt, input *types.Var, decls map[*types.Func]*ast.FuncDecl) map[*types.Var]bool {
	filled := holdIntermediates(info, body, input, nil, decls)
	for filled.fillThroughPointers(body, decls) {
		filled.hold(body)
	}
	return filled.from
}

// readingIn returns the composite literals of body that read one of held,
// in their values or through the variable they are assigned to.
func readingIn(info *types.Info, body *ast.BlockStmt, held map[*types.Var]bool) map[*ast.CompositeLit]bool {
	reading := map[*ast.CompositeLit]bool{}
	// A literal is a value of its own on the right of an assignment, so the
	// target in its place is the one it is assigned to: a call is the only
	// value assigned to several, and it is no literal.
	assigned := func(lhs, rhs []ast.Expr) {
		for i, value := range rhs {
			if lit := compositeOf(value); lit != nil && held[rootVar(info, lhs[i])] {
				reading[lit] = true
			}
		}
	}
	ast.Inspect(body, func(node ast.Node) bool {
		switch typed := node.(type) {
		case *ast.CompositeLit:
			reading[typed] = reading[typed] || reads(info, typed, held)
		case *ast.AssignStmt:
			assigned(typed.Lhs, typed.Rhs)
		case *ast.ValueSpec:
			assigned(specNames(typed), typed.Values)
		}
		return true
	})
	return reading
}

// specNames returns the names a declaration declares, as the targets of an
// assignment.
func specNames(spec *ast.ValueSpec) []ast.Expr {
	names := make([]ast.Expr, len(spec.Names))
	for i, name := range spec.Names {
		names[i] = name
	}
	return names
}

// fillThroughPointers runs a pass over body that marks the variables filled
// from the input through a pointer into them, and reports whether it marked
// any: the one a pointer that holds something of the input was taken from
// (p := &opts, then p.Search = &in.Search), and the one a call that is
// handed something of the input is handed a pointer into, or called on by
// a method of a pointer receiver (fill(opts, in.Search)), which is how a
// helper fills what it is handed. A client-go service method sends what it
// is handed and fills none of it, and a function of decls fills only what
// its body writes through. What the pass finds is marked once it ends, so
// the next pass is the first to read it.
func (h *intermediates) fillThroughPointers(body *ast.BlockStmt, decls map[*types.Func]*ast.FuncDecl) bool {
	var filled []*types.Var
	ast.Inspect(body, func(node ast.Node) bool {
		switch typed := node.(type) {
		case *ast.AssignStmt:
			filled = append(filled, h.aliased(typed.Lhs, typed.Rhs)...)
		case *ast.ValueSpec:
			filled = append(filled, h.aliased(specNames(typed), typed.Values)...)
		case *ast.CallExpr:
			filled = append(filled, h.filledByCall(typed, decls)...)
		}
		return true
	})
	grew := false
	for _, variable := range filled {
		grew = h.mark(variable) || grew
	}
	return grew
}

// aliased returns the variable each value of rhs points into, when the
// target it is assigned to holds something of the input.
func (h *intermediates) aliased(lhs, rhs []ast.Expr) []*types.Var {
	var filled []*types.Var
	for i, target := range lhs {
		value := assignedValue(rhs, i)
		if value == nil || !h.from[rootVar(h.info, target)] {
			continue
		}
		if pointed := pointee(h.info, value); pointed != nil {
			filled = append(filled, pointed)
		}
	}
	return filled
}

// filledByCall returns what call can fill, when something it is handed
// reads the input: the variable each argument points into, and the receiver
// of a method of a pointer receiver. When the function called is one of
// decls, its body says which of them it can fill: only those it writes
// through, so a helper that reads what it is handed (check(opts,
// in.Search)) fills nothing. Any other function, one of another package or
// a function value, is out of sight and can fill every one.
func (h *intermediates) filledByCall(call *ast.CallExpr, decls map[*types.Func]*ast.FuncDecl) []*types.Var {
	if sendsRequest(h.info, call) {
		return nil
	}
	fn, receiver := calledFunc(h.info, call)
	handed := call.Args
	if receiver != nil {
		handed = append(slices.Clip(handed), receiver)
	}
	if !slices.ContainsFunc(handed, func(expr ast.Expr) bool { return reads(h.info, expr, h.from) }) {
		return nil
	}
	decl := calleeDecl(fn, decls)
	var filled []*types.Var
	for i, arg := range call.Args {
		if pointed := pointee(h.info, arg); pointed != nil && h.writesEntry(decl, paramEntry(h.info, decl, i)) {
			filled = append(filled, pointed)
		}
	}
	if receiver != nil && isPointer(fn.Signature().Recv().Type()) && h.writesEntry(decl, receiverVar(h.info, decl)) {
		if variable := rootVar(h.info, receiver); variable != nil {
			filled = append(filled, variable)
		}
	}
	return filled
}

// calleeDecl returns the declaration of fn among decls, nil when fn is nil or
// the package declares no body for it.
func calleeDecl(fn *types.Func, decls map[*types.Func]*ast.FuncDecl) *ast.FuncDecl {
	if fn == nil {
		return nil
	}
	return decls[fn.Origin()]
}

// paramEntry returns the parameter of decl an argument at position is bound
// to, nil for no declaration or a parameter with no name.
func paramEntry(info *types.Info, decl *ast.FuncDecl, position int) *types.Var {
	if decl == nil {
		return nil
	}
	return paramAt(fieldVars(info, decl.Type.Params), position)
}

// receiverVar returns the variable decl's receiver is bound to, nil for no
// declaration or a receiver with no name.
func receiverVar(info *types.Info, decl *ast.FuncDecl) *types.Var {
	if decl == nil {
		return nil
	}
	return fieldVars(info, decl.Recv)[0]
}

// writesEntry reports whether a function declared as decl can write through
// what it takes in entry, the variable a pointer it is handed is bound to:
// every one can when decl is out of sight, none through an entry with no
// name, and one that is no pointer can, since what it holds is out of sight
// (an interface asserted back to the pointer, a variadic list of them).
// Otherwise it is what [writesThrough] reads in the body.
func (h *intermediates) writesEntry(decl *ast.FuncDecl, entry *types.Var) bool {
	if decl == nil {
		return true
	}
	return entry != nil && (!isPointer(entry.Type()) || writesThrough(h.info, decl.Body, entry))
}

// writesThrough reports whether body can write through variable, a pointer
// it is bound to: when it assigns, increments or decrements something rooted
// at the variable other than the variable itself, which an assignment only
// rebinds; when it takes the address of anything rooted at it or calls a
// method of a pointer receiver on such a thing, the variable itself
// included; when it hands on a pointer or an interface rooted at it, in a
// call, an assignment, a declaration, a literal, a return or a send, to
// whoever may write through it in turn; or when it hands a slice or a map
// rooted at it, as the first argument, to one of [inPlaceWriters], which
// writes in place what that argument holds (copy(opts.Labels, in.Labels),
// delete(opts.Vars, key)). The variable's own address is counted although
// taking it writes nothing: it is a pointer to the pointer, and a write
// through that alias, (*p).N after p := &b, is rooted at p, which this walk
// does not follow. A body that reads a field of it, compares it or copies
// what it points to writes nothing through it, and neither does one that
// hands a slice or a map read off it to any other function, append and
// slices.Contains among them, or to one of those writers in another place,
// as copy's source. That leaves the fills this walk misses: a slice or a map
// read off the variable and written by any other function it is handed to,
// one of the package included, or through a variable it is assigned to.
func writesThrough(info *types.Info, body *ast.BlockStmt, variable *types.Var) bool {
	use := pointerUse{info: info, variable: variable}
	found := false
	ast.Inspect(body, func(node ast.Node) bool {
		found = found || use.writes(node)
		return !found
	})
	return found
}

// pointerUse is what a body does with variable, a pointer it is bound to.
type pointerUse struct {
	info     *types.Info
	variable *types.Var
}

// writes reports whether node, on its own, writes through the variable or
// hands it on: see [writesThrough].
func (u pointerUse) writes(node ast.Node) bool {
	switch typed := node.(type) {
	case *ast.AssignStmt:
		return slices.ContainsFunc(typed.Lhs, u.writesInto) || u.handsOn(typed.Rhs...)
	case *ast.IncDecStmt:
		return u.rooted(typed.X)
	case *ast.UnaryExpr:
		return typed.Op == token.AND && u.rooted(typed.X)
	case *ast.SelectorExpr:
		return callsPointerMethod(u.info, typed) && u.rooted(typed.X)
	case *ast.CallExpr:
		return u.handsOn(typed.Args...) || u.writesInPlace(typed)
	case *ast.ValueSpec:
		return u.handsOn(typed.Values...)
	case *ast.CompositeLit:
		return u.handsOn(elementValues(typed)...)
	case *ast.ReturnStmt:
		return u.handsOn(typed.Results...)
	case *ast.SendStmt:
		return u.handsOn(typed.Value)
	}
	return false
}

// rooted reports whether expr is the variable or reaches it through
// selectors, dereferences and indexes.
func (u pointerUse) rooted(expr ast.Expr) bool {
	return writeRoot(u.info, expr) == u.variable
}

// writesInto reports whether an assignment to lhs writes through the
// variable: one rooted at it other than the variable itself, which an
// assignment only rebinds.
func (u pointerUse) writesInto(lhs ast.Expr) bool {
	return u.rooted(lhs) && identVar(u.info, identOf(lhs)) != u.variable
}

// handsOn reports whether one of exprs hands on a pointer or an interface
// rooted at the variable.
func (u pointerUse) handsOn(exprs ...ast.Expr) bool {
	return slices.ContainsFunc(exprs, func(expr ast.Expr) bool { return u.rooted(expr) && aliases(u.info.TypeOf(expr)) })
}

// writesInPlace reports whether call hands what its first argument holds,
// rooted at the variable, to one of [inPlaceWriters]. A type-checked call of
// one of them has a first argument.
func (u pointerUse) writesInPlace(call *ast.CallExpr) bool {
	return inPlaceWriters[calleeName(u.info, call)] && u.rooted(call.Args[0])
}

// inPlaceWriters names the builtins, and by their full names the functions
// of the standard library's maps, slices and sort packages, that write in
// place what their first argument holds: the elements of a slice, which
// every copy of the slice shares with the one a struct holds, or the entries
// of a map. A function that only reads it, or writes past its length as
// append does, is none of them.
var inPlaceWriters = map[string]bool{
	"clear":  true,
	"copy":   true,
	"delete": true,

	"maps.Copy":       true,
	"maps.DeleteFunc": true,
	"maps.Insert":     true,

	"slices.Compact":        true,
	"slices.CompactFunc":    true,
	"slices.Delete":         true,
	"slices.DeleteFunc":     true,
	"slices.Insert":         true,
	"slices.Replace":        true,
	"slices.Reverse":        true,
	"slices.Sort":           true,
	"slices.SortFunc":       true,
	"slices.SortStableFunc": true,

	"sort.Float64s":    true,
	"sort.Ints":        true,
	"sort.Slice":       true,
	"sort.SliceStable": true,
	"sort.Strings":     true,
}

// calleeName names what call calls the way [inPlaceWriters] does: a builtin
// by its name, a function by its full name, an explicit instantiation
// included, and anything else (a function value, a conversion) by nothing.
func calleeName(info *types.Info, call *ast.CallExpr) string {
	switch callee := typeutil.Callee(info, call).(type) {
	case *types.Builtin:
		return callee.Name()
	case *types.Func:
		return callee.FullName()
	}
	return ""
}

// writeRoot returns the variable at the root of a chain of selectors,
// dereferences, indexes and slicings (opts in opts.Labels[0] and in
// opts.Labels[1:]), or nil.
func writeRoot(info *types.Info, expr ast.Expr) *types.Var {
	for {
		switch e := ast.Unparen(expr).(type) {
		case *ast.SelectorExpr:
			expr = e.X
		case *ast.StarExpr:
			expr = e.X
		case *ast.IndexExpr:
			expr = e.X
		case *ast.SliceExpr:
			expr = e.X
		default:
			return identVar(info, identOf(e))
		}
	}
}

// identOf returns expr as an identifier, nil for any other expression.
func identOf(expr ast.Expr) *ast.Ident {
	ident, _ := ast.Unparen(expr).(*ast.Ident)
	return ident
}

// aliases reports whether a value of type t reaches what another value
// points to: a pointer or an interface does.
func aliases(t types.Type) bool {
	return isPointer(t) || types.IsInterface(t)
}

// callsPointerMethod reports whether sel names a method of a pointer
// receiver, which can write through what it is called on.
func callsPointerMethod(info *types.Info, sel *ast.SelectorExpr) bool {
	selection, isSelection := info.Selections[sel]
	if !isSelection || selection.Kind() != types.MethodVal {
		return false
	}
	method, _ := selection.Obj().(*types.Func)
	return isPointer(method.Signature().Recv().Type())
}

// sendsRequest reports whether call calls a method of a client-go service.
func sendsRequest(info *types.Info, call *ast.CallExpr) bool {
	sel, isSelector := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !isSelector {
		return false
	}
	_, isService := shared.ClientGoServiceInterface(info.TypeOf(sel.X))
	return isService
}

// pointee returns the variable expr points into: the one whose address, or
// the address of a field of which, it takes, and the one it reads a pointer
// off; nil for any other expression.
func pointee(info *types.Info, expr ast.Expr) *types.Var {
	if unary, isUnary := ast.Unparen(expr).(*ast.UnaryExpr); isUnary && unary.Op == token.AND {
		return rootVar(info, unary.X)
	}
	if isPointer(info.TypeOf(expr)) {
		return rootVar(info, expr)
	}
	return nil
}

// isPointer reports whether t is a pointer type.
func isPointer(t types.Type) bool {
	_, pointer := t.Underlying().(*types.Pointer)
	return pointer
}

// handlerInputStruct returns the first parameter whose type is a struct named
// in the handler's own package (the typed MCP input).
func handlerInputStruct(pkg *packages.Package, fn *ast.FuncDecl) (*types.Named, *types.Struct, bool) {
	named, st, _, ok := handlerInputParam(pkg, fn)
	return named, st, ok
}

// handlerInputParam is [handlerInputStruct] together with the variable the
// input is bound to, nil when the parameter is unnamed.
//
// A struct no field of which carries a json tag, its embeds' included, is no
// input: a model sends JSON, and such a struct names none of the keys it
// would send. It is a value of ours a function is handed
// (waitpoll.TransferTarget, the project or group a transfer moved), and the
// parameters after it are read for the input.
func handlerInputParam(pkg *packages.Package, fn *ast.FuncDecl) (*types.Named, *types.Struct, *types.Var, bool) {
	if fn.Type.Params == nil {
		return nil, nil, nil, false
	}
	for _, field := range fn.Type.Params.List {
		named, st, ok := localNamedStruct(pkg, pkg.TypesInfo.TypeOf(field.Type))
		if !ok || !carriesJSONTag(st) {
			continue
		}
		var bound *types.Var
		if len(field.Names) > 0 {
			bound, _ = pkg.TypesInfo.Defs[field.Names[0]].(*types.Var)
		}
		return named, st, bound, true
	}
	return nil, nil, nil, false
}

// diffPair diffs one input pair (the MCP handler input struct against the SDK
// Options struct its handler constructs). Output pairs are diffed by
// diffOutputGroup against the union of their SDK structs (FIX A); diffPair is
// input-only. SDK fields absent from the MCP struct are MISSING (R-INPUT);
// fields present but type-divergent are advisory TypeMismatches.
func (r *diffRun) diffPair(pkg, kind string, pair structPair) gap {
	mcpFields := flattenFields(pair.mcpType, []string{tagKeyJSON})
	sdkTagKeys := []string{tagKeyJSON}
	if pair.sdkURLTags {
		sdkTagKeys = []string{tagKeyURL, tagKeyJSON}
	}
	sdkFields := flattenFields(pair.sdkType, sdkTagKeys)

	g := gap{Kind: kind, MCPType: pair.mcpName, SDKType: pair.sdkName, Via: pair.via}
	tags := make([]string, 0, len(sdkFields))
	for tag := range sdkFields {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	for _, tag := range tags {
		sdkType := sdkFields[tag]
		mcpType, present := mcpFields[tag]
		if !present {
			// SDK url tags use array/negation notation (iids[], not[author_id])
			// that maps to snake_case MCP json names (iids, not_author_id).
			if alt, ok := mcpFields[shared.NormalizeSDKTag(tag)]; ok {
				mcpType, present = alt, true
			}
		}
		if !present {
			if leftToKeysetCheck(kind, tag) || leftToOrderingCheck(kind, tag, pair) {
				continue
			}
			// Adjudicated legitimate input omission (deliberate rename, nested-object
			// modeling, deprecated/non-accepted param, or curated subset) — each
			// carries a rationale in acceptedMissingInputs.
			if kind == "input" && r.isAcceptedMissingInput(pkg, pair.mcpName, tag, pair.through) {
				continue
			}
			g.MissingFields = append(g.MissingFields, missingField{Tag: tag, SDKType: sdkType})
			continue
		}
		if !typesCompatible(mcpType, sdkType) {
			g.TypeMismatches = append(g.TypeMismatches, typeMismatch{Tag: tag, MCPType: mcpType, SDKType: sdkType})
		}
	}
	return g
}

// inputPairTags returns the comparable tag sets for an input pair: the MCP
// struct's json tags and the SDK Options' tags (url-first, normalized to the
// snake_case form the MCP side uses). Used by disjointPhantomInput to measure
// field overlap.
//
// Neither set filters the unnamed and the excluded tag, because flattenFields
// keys nothing under either: it drops both before recording a field, and its
// untagged fallback keys by a Go field name, which can be neither. A second
// copy of that rule here would be a filter nothing can observe, so what holds
// the property is a test of the producer rather than a check of the consumer.
func inputPairTags(pair structPair) (mcp, sdk map[string]struct{}) {
	mcp = map[string]struct{}{}
	for tag := range flattenFields(pair.mcpType, []string{tagKeyJSON}) {
		mcp[tag] = struct{}{}
	}
	sdk = map[string]struct{}{}
	sdkKeys := []string{tagKeyJSON}
	if pair.sdkURLTags {
		sdkKeys = []string{tagKeyURL, tagKeyJSON}
	}
	for tag := range flattenFields(pair.sdkType, sdkKeys) {
		sdk[shared.NormalizeSDKTag(tag)] = struct{}{}
	}
	return mcp, sdk
}

// inputPairsOverlap reports whether the MCP and SDK tag sets of an input pair
// share at least one field name (after SDK-tag normalization).
func inputPairsOverlap(pair structPair) bool {
	mcp, sdk := inputPairTags(pair)
	for tag := range sdk {
		if _, ok := mcp[tag]; ok {
			return true
		}
	}
	return false
}

// disjointPhantomInput reports whether an input pairing is a phantom produced by
// an Options composite-literal that some secondary helper builds for an
// unrelated lookup, then mis-attributes to this MCP input struct.
//
// FIX B: the auditor attributes every &gl.XxxOptions{} literal in a function
// body to that function's local input struct. A helper such as
// mrdiscussions/mrdraftnotes validatePosition takes a *DiffPosition (which
// mirrors gl.PositionOptions) yet internally builds gl.ListMergeRequestDiffsOptions
// for a diff lookup, so DiffPosition is falsely diffed against the list options
// (phantom missing order_by/page/per_page/sort/...).
//
// The rule is deliberately narrow — disjoint-AND-not-sole — so it never drops a
// genuine single-pairing R-INPUT candidate (e.g. groups GetInput, whose only
// pairing is the path-id-only input vs the all-query GetGroupOptions): an input
// pairing is a phantom only when
//
//   - the MCP struct's tags share ZERO overlap with this SDK Options' tags, AND
//   - the SAME MCP input struct has at least one OTHER Options pairing that DOES
//     overlap (its genuine request options, e.g. DiffPosition↔PositionOptions).
//
// When the disjoint pairing is the input struct's only pairing it is kept, since
// a path-id-only input legitimately pairs against an options struct it does not
// surface and that remains a candidate gap a human adjudicates.
//
// A nested pair is never a phantom: it is paired with the struct its values
// are read from, not attributed to whatever input the function it sits in
// takes, so a nested struct whose fields the input carries under other names
// (an export's upload url offered as upload_url) is a rename to adjudicate
// rather than a mis-attribution to drop.
func disjointPhantomInput(pair structPair, all map[[2]string]structPair) bool {
	if pair.via == ViaNested || inputPairsOverlap(pair) {
		return false
	}
	for _, other := range all {
		if other.mcpName != pair.mcpName || other.sdkName == pair.sdkName {
			continue
		}
		if inputPairsOverlap(other) {
			return true
		}
	}
	return false
}

// extraOutputFields reports MCP output json tags with no SDK result counterpart:
// invented output scalars the 1:1 rule forbids (R-OUTPUT-EXTRA). An MCP tag is
// extra when it is neither a key of sdkFields nor the shared.NormalizeSDKTag image of
// any SDK key, is not the MCP-envelope carve-out, is not the "-" sentinel, and
// is not an allowlisted deliberate rename (per the 1:1 data-fidelity policy).
func (r *diffRun) extraOutputFields(pkg, mcpType string, mcpFields, sdkFields map[string]string) []extraField {
	sdkNorm := make(map[string]struct{}, len(sdkFields))
	for sdkTag := range sdkFields {
		sdkNorm[shared.NormalizeSDKTag(sdkTag)] = struct{}{}
	}
	tags := make([]string, 0, len(mcpFields))
	for tag := range mcpFields {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	var extras []extraField
	for _, tag := range tags {
		if tag == "-" {
			continue
		}
		if _, exempt := envelopeKeys[tag]; exempt {
			continue
		}
		if _, ok := sdkFields[tag]; ok {
			continue
		}
		if _, ok := sdkNorm[tag]; ok {
			continue
		}
		if r.isAcceptedRename(pkg, mcpType, tag) {
			continue
		}
		// Documented field surfaced via raw-API fetch (SDK struct lacks it): not
		// invented — the official API doc returns it.
		if r.isDocAddedField(pkg, mcpType, tag) {
			continue
		}
		// Adjudicated legitimate extra (GraphQL-sourced type, server-derived field,
		// or SDK-untagged field) — each carries a rationale in acceptedExtraOutputs.
		if r.isAcceptedExtraOutput(pkg, mcpType, tag) {
			continue
		}
		extras = append(extras, extraField{Tag: tag, MCPType: mcpFields[tag]})
	}
	return extras
}

// maxEmbedDepth bounds the embedded-struct recursion of both walks: six levels
// of embedding is the deepest a field is still read from.
const maxEmbedDepth = 6

// encoder is the serializer whose output a flattened struct describes.
//
// Where several fields of one struct meet under one name, the two a client-go
// struct passes through resolve it differently, and a flattened name is
// labeled with the type of the field that is written, which is what the diff
// compares and what decides a type mismatch. Keeping the first field a walk
// met instead labeled an Options struct's sort and order_by with the plain
// string of the embedded ListOptions, declared ahead of the struct's own
// field, rather than with the field a handler sets.
type encoder int

const (
	// encodingJSON is encoding/json: of the fields sharing a name the
	// shallowest is written, a tagged one beats an untagged one at the same
	// depth, and any other tie at that depth writes none of them.
	encodingJSON encoder = iota
	// encodingQuery is go-querystring, which client-go builds a request's
	// query from an Options struct with. It writes every field it meets, a
	// struct's own fields before an embedded struct's, so the shallowest is the
	// one a handler sets and labels the name, and a tie at that depth keeps the
	// first declared rather than dropping a parameter the query still carries.
	encodingQuery
)

// encoderFor is the encoder a tag preference describes: url first is an
// Options struct read the way its query is built, anything else is json.
//
// An Options struct a request sends as a JSON body is written by encoding/json
// instead. The two differ in two places: a tie at the shallowest depth, which
// encoding/json drops and this keeps as the first declared, and a shallower
// untagged field of the name, which hides a deeper tagged one from
// encoding/json and hides nothing from a query. Both come to the same thing:
// the query reading keeps a key the JSON body might leave out, never the
// reverse, and labels a key both keep with the same field. The difference
// therefore reports a candidate for a person to adjudicate rather than hiding
// one.
func encoderFor(tagKeys []string) encoder {
	if len(tagKeys) > 0 && tagKeys[0] == tagKeyURL {
		return encodingQuery
	}
	return encodingJSON
}

// fieldCandidate is one field a walk met that an encoder could write under
// name: the type the diff labels it with, how deep in the embedding it sits,
// whether a tag named it, and whether the walk keys it at all.
//
// A field that is met without being keyed is an untagged field of a struct
// that tags others. The tag walk keys none of those, by design (see
// flattenFields), but encoding/json still writes one under its Go name, so it
// can still be the field that is written under a name some deeper tagged field
// spells alike, and then that deeper field is not written at all.
type fieldCandidate struct {
	name   string
	typ    string
	depth  int
	tagged bool
	keyed  bool
}

// flattenFields walks a struct (recursing into embedded structs) and returns a
// map of tag-name → type string for every field carrying one of the tag keys,
// each name labeled with the field the encoder the keys describe would write.
func flattenFields(st *types.Struct, tagKeys []string) map[string]string {
	enc := encoderFor(tagKeys)
	var met []fieldCandidate
	if flattenInto(st, tagKeys, &met, 0) {
		return promote(met, enc)
	}
	// A struct that carries no tag of the kind we index by cannot be compared
	// by tag at all: every field on our side is then reported as one the SDK
	// does not have, which says nothing about either. client-go's Achievement
	// and UserAchievement are exactly that, and they produced the only 18
	// entries left in the backlog while our field names matched theirs one for
	// one. encoding/json serializes such a field under its own name, so that is
	// what the comparison uses.
	//
	// The fallback is per struct rather than per field on purpose. An untagged
	// field in a struct that tags the rest is also serialized by its name, but
	// changing that case would re-open every gap somebody has already
	// adjudicated, for a shape nothing has yet been found in.
	met = met[:0]
	flattenNamesInto(st, &met, 0)
	return promote(met, enc)
}

// carriesJSONTag reports whether an exported field of st, or of an embed
// under it whose tag names no key, carries a json tag, which is what a
// struct a model fills from the JSON it sends has. A tag that names no key
// (json:",omitempty") is one too: encoding/json keys that field by its own
// name. A tag of "-", the one encoding/json writes nothing for, is not.
func carriesJSONTag(st *types.Struct) bool {
	return carriesJSONTagAt(st, 0)
}

// carriesJSONTagAt is [carriesJSONTag] for a struct depth embeds below the
// input, which stops at the depth [flattenInto] stops at.
func carriesJSONTagAt(st *types.Struct, depth int) bool {
	if st == nil || depth > maxEmbedDepth {
		return false
	}
	for i := range st.NumFields() {
		field, raw := st.Field(i), reflect.StructTag(st.Tag(i))
		embedded, isStruct := structUnder(field.Type())
		if field.Embedded() && isStruct && shared.TagName(raw, []string{tagKeyJSON}) == "" && carriesJSONTagAt(embedded, depth+1) {
			return true
		}
		tag, tagged := raw.Lookup(tagKeyJSON)
		if tagged && tag != "-" && field.Exported() {
			return true
		}
	}
	return false
}

// flattenNamesInto is flattenInto keyed by the Go field name, for a struct that
// tags nothing: every exported field is met, keyed and untagged, and an
// embedded struct is descended into whether or not its type is exported,
// since encoding/json promotes an unexported embed's exported fields.
func flattenNamesInto(st *types.Struct, met *[]fieldCandidate, depth int) {
	if st == nil || depth > maxEmbedDepth {
		return
	}
	for field := range st.Fields() {
		if field.Embedded() {
			if embedded, ok := structUnder(field.Type()); ok {
				flattenNamesInto(embedded, met, depth+1)
				continue
			}
		}
		if !field.Exported() {
			continue
		}
		*met = append(*met, fieldCandidate{
			name:  shared.FieldNameTag(field.Name()),
			typ:   types.TypeString(field.Type(), shortQualifier),
			depth: depth,
			keyed: true,
		})
	}
}

// flattenInto collects every field of st and of the untagged embeds under it
// that an encoder could write, and reports whether any of them carries one of
// the tag keys, which is what decides whether the struct is compared by tag at
// all.
//
// A tagged field is met under its tag and keyed. An exported untagged field is
// met under its Go name without being keyed, since encoding/json writes it and
// it can hide a deeper field of that name. An unexported field that is not an
// embed, and one tagged "-", are written by no encoder and not met at all.
func flattenInto(st *types.Struct, tagKeys []string, met *[]fieldCandidate, depth int) bool {
	if st == nil || depth > maxEmbedDepth {
		return false
	}
	tagged := false
	for i := range st.NumFields() {
		field := st.Field(i)
		tagName := shared.TagName(reflect.StructTag(st.Tag(i)), tagKeys)
		if field.Embedded() && tagName == "" {
			if embedded, ok := structUnder(field.Type()); ok {
				tagged = flattenInto(embedded, tagKeys, met, depth+1) || tagged
				continue
			}
		}
		if tagName == "-" || !field.Exported() {
			continue
		}
		name := tagName
		if name == "" {
			name = field.Name()
		}
		*met = append(*met, fieldCandidate{
			name:   name,
			typ:    types.TypeString(field.Type(), shortQualifier),
			depth:  depth,
			tagged: tagName != "",
			keyed:  tagName != "",
		})
		tagged = tagged || tagName != ""
	}
	return tagged
}

// promote keeps, for every name the walk met, the field enc writes under it,
// and returns the keyed ones labeled with their types.
//
// go-querystring lets no field hide another, so an unkeyed field does not take
// part under encodingQuery; under encodingJSON it does, and a name it wins is
// left out, since the field written there is one the walk keys nothing for.
func promote(met []fieldCandidate, enc encoder) map[string]string {
	byName := map[string][]fieldCandidate{}
	for _, candidate := range met {
		if enc == encodingQuery && !candidate.keyed {
			continue
		}
		byName[candidate.name] = append(byName[candidate.name], candidate)
	}
	out := make(map[string]string, len(byName))
	for name, group := range byName {
		if written, ok := dominant(group, enc); ok && written.keyed {
			out[name] = written.typ
		}
	}
	return out
}

// dominant is the field enc writes of a group sharing one name, in the order
// the walk met them, and false when it writes none.
//
// The group is ordered shallowest first and, at one depth, tagged first, with
// the walk's order kept otherwise; that is encoding/json's own ordering, and
// under go-querystring, where every field is tagged, it is the order the query
// is written in. encoding/json then writes the first unless the second sits at
// the same depth with the same tagging, which it drops as ambiguous.
func dominant(group []fieldCandidate, enc encoder) (fieldCandidate, bool) {
	slices.SortStableFunc(group, byDepthThenTag)
	first := group[0]
	if enc == encodingJSON && len(group) > 1 && group[1].depth == first.depth && group[1].tagged == first.tagged {
		return fieldCandidate{}, false
	}
	return first, true
}

// byDepthThenTag orders two candidates shallowest first and, at one depth, a
// tagged one before an untagged one.
//
// Written as a chain of returns rather than a tagless switch, whose case
// expressions carry no statement counter for the mutation gate to see.
func byDepthThenTag(a, b fieldCandidate) int {
	if byDepth := cmp.Compare(a.depth, b.depth); byDepth != 0 {
		return byDepth
	}
	if a.tagged == b.tagged {
		return 0
	}
	if a.tagged {
		return -1
	}
	return 1
}

// typesCompatible reports whether an MCP field type acceptably represents an
// SDK field type. Pointer-ness is ignored (optional inputs stay pointers in the
// SDK); known scalar projections (enum Value types → int/string, time types →
// string) are treated as compatible because the domain maps them deliberately.
func typesCompatible(mcpType, sdkType string) bool {
	mcp := normalizeType(mcpType)
	sdk := normalizeType(sdkType)
	if mcp == sdk {
		return true
	}
	if scalarLike(mcp) && scalarLike(sdk) {
		return true
	}
	// SDK enum/value types projected to scalars.
	if strings.HasSuffix(sdk, "value") && (mcp == "int" || mcp == typNameString || mcp == typNameInt64) {
		return true
	}
	if sdkTimeLike(sdk) && (mcp == typNameString || mcp == typNameInt64) {
		return true
	}
	// SDK label collections (LabelOptions/Labels, both defined as []string) are
	// represented as []string on the MCP side.
	if mcp == "[]string" && (strings.HasSuffix(sdk, "labeloptions") || strings.HasSuffix(sdk, "labels")) {
		return true
	}
	return false
}

// sdkTimeLike reports whether a normalized SDK type is one of the client-go
// time representations (ISOTime, time.Time) that the domain renders as strings.
func sdkTimeLike(sdk string) bool {
	return sdk == "time" || sdk == "time.time" || strings.HasSuffix(sdk, "isotime")
}

func normalizeType(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "*")
	return s
}

func scalarLike(s string) bool {
	switch s {
	case "int", typNameInt64, "int32", "float64", "float32", "bool", typNameString:
		return true
	default:
		return false
	}
}

// localNamedStruct returns the named struct if t (deref'd) is a struct declared
// in pkg itself.
func localNamedStruct(pkg *packages.Package, t types.Type) (*types.Named, *types.Struct, bool) {
	named, st, ok := derefNamedStruct(t)
	if !ok {
		return nil, nil, false
	}
	if named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != pkg.PkgPath {
		return nil, nil, false
	}
	return named, st, true
}

// localOrAliasNamedStruct resolves the converter result type to its underlying
// struct and the name to attribute the MCP output pair under. It accepts two
// shapes:
//
//   - a struct named in the converter's own package (the original case), or
//   - a struct reached through a LOCAL alias declared in that package, e.g.
//     `type Output = toolutil.MergeRequestOutput`. Shared output shapes were
//     lifted into internal/toolutil to remove duplication; without following
//     the alias the converter would be dropped and the type would silently fall
//     out of 1:1 audit coverage. The pair is attributed under the local alias
//     name (e.g. "Output"), keeping per-package accept-list keys stable.
//
// resultExpr is the AST result-type expression (used to detect the alias);
// resultType is its resolved go/types type (the alias target).
func localOrAliasNamedStruct(pkg *packages.Package, resultExpr ast.Expr, resultType types.Type) (*types.Named, *types.Struct, string, bool) {
	if named, st, ok := localNamedStruct(pkg, resultType); ok {
		return named, st, named.Obj().Name(), true
	}
	ident := identForExpr(resultExpr)
	if ident == nil {
		return nil, nil, "", false
	}
	aliasObj, isTypeName := pkg.TypesInfo.Uses[ident].(*types.TypeName)
	if !isTypeName || !aliasObj.IsAlias() ||
		aliasObj.Pkg() == nil || aliasObj.Pkg().Path() != pkg.PkgPath {
		return nil, nil, "", false
	}
	// Go materializes type aliases as *types.Alias; unwrap to the target named
	// struct (e.g. Output -> toolutil.MergeRequestOutput) before reading fields.
	// types.Unalias only unwraps a top-level alias, so a *Alias pointer result
	// (the thin-wrapper converter shape, e.g. *MemberUserOutput) must be
	// dereferenced first or the alias inside the pointer stays opaque and the
	// pair silently falls out of audit coverage.
	target := resultType
	if ptr, isPtr := target.(*types.Pointer); isPtr {
		target = ptr.Elem()
	}
	named, st, ok := derefNamedStruct(types.Unalias(target))
	if !ok {
		return nil, nil, "", false
	}
	// The alias keeps its local name for the report, and the target type
	// travels beside it: a rule that has to meet reflect on the same identity
	// (the enum rule's catalog index) keys on the target, not on the alias.
	return named, st, aliasObj.Name(), true
}

// identForExpr returns the identifier naming the type in a result expression,
// unwrapping a single pointer (so both `Output` and `*Output` resolve to the
// `Output` identifier). It returns nil for any other expression shape.
func identForExpr(expr ast.Expr) *ast.Ident {
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	if ident, ok := expr.(*ast.Ident); ok {
		return ident
	}
	return nil
}

// clientGoNamedStruct returns the named struct if t (deref'd) is a struct in the
// client-go SDK module.
func clientGoNamedStruct(t types.Type) (*types.Named, *types.Struct, bool) {
	named, st, ok := derefNamedStruct(t)
	if !ok {
		return nil, nil, false
	}
	if named.Obj().Pkg() == nil || !strings.Contains(named.Obj().Pkg().Path(), shared.ClientGoPkgPath) {
		return nil, nil, false
	}
	return named, st, true
}

// nonResultSDKStruct reports whether a client-go named struct is NOT a result
// type and must therefore be excluded when forming an OUTPUT pair. This covers
// three false-positive classes the converter param scan would otherwise pair
// against:
//
//   - the pagination Response wrapper (named "Response"): list converters take
//     it so the MCP list-output's element slice looks "extra";
//   - *Options request structs (name ends in "Options"): request inputs, not
//     results, sometimes accepted by GraphQL converters;
//   - time value types (ISOTime, time.Time, anything in the `time` package):
//     scalar value args, not result structs.
func nonResultSDKStruct(named *types.Named) bool {
	obj := named.Obj()
	if nonResultStructName(obj.Name()) {
		return true
	}
	if pkg := obj.Pkg(); pkg != nil && pkg.Path() == "time" {
		return true
	}
	return false
}

// nonResultStructName reports whether a bare struct name identifies a non-result
// SDK type (pagination wrapper, *Options request struct, or a time value type).
// Split out from nonResultSDKStruct so the name-based rule is unit-testable
// without synthesizing go/types objects.
//
// Written as one boolean return rather than a tagless switch, whose case
// expressions carry no statement counter for the mutation gate to see.
func nonResultStructName(name string) bool {
	return name == responseStructName ||
		strings.HasSuffix(name, optionsSuffix) ||
		name == "ISOTime" || name == "Time"
}

func derefNamedStruct(t types.Type) (*types.Named, *types.Struct, bool) {
	if t == nil {
		return nil, nil, false
	}
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	named, ok := t.(*types.Named)
	if !ok {
		return nil, nil, false
	}
	st, ok := named.Underlying().(*types.Struct)
	if !ok {
		return nil, nil, false
	}
	return named, st, true
}

func structUnder(t types.Type) (*types.Struct, bool) {
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	if named, ok := t.(*types.Named); ok {
		t = named.Underlying()
	}
	st, ok := t.(*types.Struct)
	return st, ok
}

func sdkTypeName(named *types.Named) string {
	pkg := named.Obj().Pkg()
	if pkg == nil {
		return named.Obj().Name()
	}
	return lastPathSegment(pkg.Path()) + "." + named.Obj().Name()
}

func shortQualifier(pkg *types.Package) string {
	return lastPathSegment(pkg.Path())
}

func lastPathSegment(path string) string {
	if _, segment, found := strings.CutLast(path, "/"); found {
		return segment
	}
	return path
}

func shortPackage(pkgPath string) string {
	_, after, ok := strings.Cut(pkgPath, shared.ToolsPkgInfix)
	if !ok {
		return lastPathSegment(pkgPath)
	}
	return after
}

func summarize(reports []packageReport) reportSummary {
	s := reportSummary{Packages: len(reports)}
	for _, pr := range reports {
		if pr.MissingInputCount > 0 || pr.MissingOutputCount > 0 || pr.ExtraOutputCount > 0 {
			s.PackagesWithGaps++
		}
		s.InputPairs += pr.InputPairs
		s.OutputPairs += pr.OutputPairs
		s.MissingInputFields += pr.MissingInputCount
		s.MissingOutputFields += pr.MissingOutputCount
		s.ExtraOutputFields += pr.ExtraOutputCount
		for _, g := range pr.Gaps {
			s.TypeMismatches += len(g.TypeMismatches)
			for _, field := range g.MissingFields {
				if field.Unjudged {
					s.MissingOutputUnjudged++
				}
			}
		}
	}
	return s
}
