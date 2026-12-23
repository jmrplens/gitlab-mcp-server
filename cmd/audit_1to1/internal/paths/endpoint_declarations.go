// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import (
	"slices"
	"sort"
	"strings"
)

// endpointDeclaration records why a request this server makes is spelled out
// on no page of GitLab's API documentation.
//
// It is the same shape [silentOwnerDeclaration] has, and it exists for the same
// reason: the check that finds these is worth gating on, and it can only gate
// once the entries a human has already adjudicated are written down where the
// next reader can disagree with them. Every one of these was read against the
// documentation before it was written here.
type endpointDeclaration struct {
	// Shape is the path this covers, matched segment by segment against a
	// recorded path. A "*" matches one segment, whatever it holds, and a
	// trailing "..." matches every remaining segment. It is written as the
	// recorder writes a path: no /api/v4, and a leading slash.
	Shape string
	// Methods are the methods this covers, and empty means all of them.
	Methods []string
	// Category says what kind of absence this is.
	Category string
	// Reason says why, in the words a reviewer needs to judge whether it still
	// holds.
	Reason string
}

// Declaration categories.
const (
	// categoryUndocumentedAlias is a path GitLab still serves and no longer
	// writes down, because it renamed the endpoint and kept the old spelling
	// working.
	categoryUndocumentedAlias = "undocumented-alias"

	// categoryDocumentedElsewhere is an endpoint documented outside doc/api,
	// which is the corpus this reads.
	categoryDocumentedElsewhere = "documented-elsewhere"

	// categoryDocumentedInProse is an endpoint a page describes in a sentence
	// or a curl example and never as the `METHOD /path` line this matches.
	categoryDocumentedInProse = "documented-in-prose"

	// categoryUndocumentedMethod is an endpoint the documentation spells out
	// for another method than the one we use.
	categoryUndocumentedMethod = "undocumented-method"

	// categoryDeprecatedRoute is a route GitLab still serves and has stopped
	// writing down because it named a replacement.
	categoryDeprecatedRoute = "deprecated-route"

	// categoryUndocumentedAPI is an endpoint no page under doc/api spells as a
	// line, which today is the Knowledge Graph: its page defers to a generated
	// reference instead.
	categoryUndocumentedAPI = "undocumented-api"

	// categoryPlaceholderTakesASlash is an endpoint the documentation spells
	// with a placeholder that the route lets carry a slash, so a value with one
	// fills two segments of the recorded path where the documented line has one.
	// The comparison holds a placeholder to one segment, which is right for
	// every placeholder GitLab declares no such requirement for, and the
	// documentation does not say which ones it declares.
	categoryPlaceholderTakesASlash = "placeholder-takes-a-slash"

	// categoryClientDefect is a path we send that GitLab does not have, and
	// the defect is in client-go rather than here. It is declared rather than
	// fixed because the fix belongs upstream, and it is named here so the
	// next reader meets the analysis rather than the symptom.
	categoryClientDefect = "client-defect"
)

// workItemRESTReason is why every route of the work item REST API that an
// action sends is declared: GitLab mounts the whole API hidden, so no page
// spells any of it out.
const workItemRESTReason = "the work item REST API is hidden (every route of lib/api/work_items/ declares hidden true) and behind the " +
	"work_item_rest_api feature flag, off by default, so no doc/api page spells it out; the live record holds the route, and the " +
	"issue.work_item_*, issue.namespace_work_item_* and issue.group_work_item_* actions of workitemrelations and " +
	"workitemchildren send it."

// declaredUndocumentedEndpoints holds every recorded endpoint that GitLab's own
// API documentation does not spell out, each with the reason it does not.
//
// Anything not in here fails the check, which is what the dimension was asked
// for: a path GitLab does not have is a failure and not a report. The bar for
// adding an entry is the bar every one of these met, which is a page read and
// an explanation of why the endpoint is missing from it, never a way to make
// the check quiet.
var declaredUndocumentedEndpoints = []endpointDeclaration{
	{
		Shape:    "/projects/*/services/...",
		Category: categoryUndocumentedAlias,
		Reason: "client-go addresses the project integrations through /services/, the spelling GitLab replaced with " +
			"/integrations/ and still serves. project_integrations.md documents only the new one, so every integration " +
			"endpoint we reach looks undocumented. The request works; the day it stops, client-go is where it changes.",
	},
	{
		Shape:    "/projects/*/integrations/apple-app-store",
		Methods:  []string{"GET", "DELETE"},
		Category: categoryUndocumentedAPI,
		Reason: "project_integrations.md writes the slug apple_app_store, which is none the route takes: the live record " +
			"holds apple-app-store among the values of slug, and project.integration_get and project.integration_delete send it.",
	},
	{
		Shape:    "/projects/*/integrations/google-cloud-platform-workload-identity-federation",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "project_integrations.md writes this GET as /projects/:id/integration/, in the singular, which is no " +
			"route, beside a DELETE spelled as the live record mounts it. project.integration_get sends the plural.",
	},
	{
		Shape:    "/projects/*/integrations/jira-cloud-app",
		Methods:  []string{"DELETE"},
		Category: categoryUndocumentedMethod,
		Reason: "project_integrations.md documents the PUT and the GET of the GitLab for Jira Cloud app and not its " +
			"DELETE, which the live record's one DELETE /projects/:id/integrations/:slug takes for this slug like any " +
			"other. project.integration_delete sends it.",
	},
	{
		Shape:    "/projects/*/integrations/zentao",
		Methods:  []string{"GET", "DELETE"},
		Category: categoryUndocumentedAPI,
		Reason: "no REST page under doc/api names ZenTao, and the live record holds zentao among the values of slug on both " +
			"routes, which project.integration_get and project.integration_delete send.",
	},
	{
		Shape:    "/projects/*/repository/files/*/raw",
		Methods:  []string{"HEAD"},
		Category: categoryUndocumentedMethod,
		Reason: "repository_files.md documents the GET of /raw, and spells HEAD only for the file's metadata route " +
			"(HEAD /projects/:id/repository/files/:file_path) and its blame. GitLab answers HEAD on /raw too, with the " +
			"same headers and no body, which is how repository.file_raw_metadata reads a file's size and content type " +
			"(client-go's GetRawFileMetaData) without downloading it.",
	},
	{
		Shape:    "/projects/*/repository/branches/*",
		Methods:  []string{"HEAD"},
		Category: categoryUndocumentedMethod,
		Reason: "branches.md documents the GET and the DELETE of one branch and not its HEAD. lib/api/branches.rb mounts " +
			"HEAD on the same resource ('Check if a branch exists', 204 or 404 with no body), the live record holds it, " +
			"and branch.exists sends it through NewRequest, since client-go has no method for it.",
	},
	{
		Shape:    "/projects/*/repository/branches/*/protect",
		Methods:  []string{"PUT"},
		Category: categoryDeprecatedRoute,
		Reason: "branches.md keeps a 'Protect repository branch' heading that only sends a reader to POST " +
			"/projects/:id/protected_branches, and lib/api/branches.rb still mounts PUT :id/repository/branches/:branch/protect " +
			"with developers_can_push and developers_can_merge, noting it will be deprecated in favor of the protected " +
			"branches API. The live record holds it, and branch.legacy_protect sends it.",
	},
	{
		Shape:    "/projects/*/repository/branches/*/unprotect",
		Methods:  []string{"PUT"},
		Category: categoryDeprecatedRoute,
		Reason: "the unprotect half of the same pair: branches.md's 'Unprotect repository branch' heading sends a reader to " +
			"DELETE /projects/:id/protected_branches/:name, lib/api/branches.rb still mounts PUT " +
			":id/repository/branches/:branch/unprotect, the live record holds it, and branch.legacy_unprotect sends it.",
	},
	{
		Shape:    "/projects/*/merge_requests/*/blocks/*",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedMethod,
		Reason: "merge_requests.md documents the DELETE of one merge request dependency and the list and POST of the " +
			"dependencies, and not the GET of one. GitLab's EE codebase mounts it ('Retrieve a merge request dependency', " +
			"presenting the dependency entity the list presents), the live record holds it, and merge_request.dependency_get " +
			"sends it through NewRequest, since client-go has no method for it.",
	},
	{
		Shape:    "/projects/*/merge_requests/*/approvals",
		Methods:  []string{"POST"},
		Category: categoryDeprecatedRoute,
		Reason: "merge_request_approvals.md documents the GET of a merge request's approvals and no longer its POST, the " +
			"'Change approval-related configuration' write GitLab deprecated in 16.0 for the merge request's approval " +
			"rules. GitLab's EE codebase still mounts it, the live record holds it, and " +
			"merge_request.legacy_approvals_required_set sends it through client-go's ChangeApprovalConfiguration.",
	},
	{
		Shape:    "/projects/*/packages/generic/...",
		Category: categoryDocumentedElsewhere,
		Reason: "the generic package registry is documented under doc/user/packages/generic_packages, not under " +
			"doc/api, which is the corpus this compares against.",
	},
	{
		Shape:    "/groups/*/-/search",
		Category: categoryUndocumentedAlias,
		Reason: "client-go spells the scoped search with the /-/ segment (search.go's routeGroupsIDSearch). " +
			"GitLab's route makes that segment optional and search.md documents only /groups/:id/search, so the " +
			"request works and the spelling is the SDK's.",
	},
	{
		Shape:    "/projects/*/-/search",
		Category: categoryUndocumentedAlias,
		Reason:   "the project half of the same client-go spelling (routeProjectsIDSearch).",
	},
	{
		Shape:    "/projects/*/pipelines/*/bridges",
		Category: categoryDeprecatedRoute,
		Reason: "jobs.md deprecated the bridges route in GitLab 19.2 in favor of trigger_jobs and now spells only " +
			"the new one, while still serving the old. job.list_bridges sends trigger_jobs to an instance known to " +
			"run 19.2 or later and keeps bridges, through client-go's deprecated ListPipelineBridges, for an older " +
			"instance or one whose release it cannot read, which is the request recorded here.",
	},
	{
		Shape:    "/projects/*/jobs/artifacts/*/*/download",
		Methods:  []string{"GET"},
		Category: categoryPlaceholderTakesASlash,
		Reason: "job_artifacts.md documents GET /projects/:id/jobs/artifacts/:ref_name/download, and " +
			"lib/api/ci/job_artifacts.rb mounts it with `requirements: { ref_name: /.+/ }`, so a branch named feature/x " +
			"is sent as the two segments job.download_artifacts escapes one by one (toolutil.EscapePathSegments) and " +
			"GitLab reads as one ref. The recordings are the slashed refs the handler's tests send; a ref of three " +
			"segments would be a shape of its own.",
	},
	{
		Shape:    "/projects/*/releases/*/downloads/...",
		Methods:  []string{"GET"},
		Category: categoryPlaceholderTakesASlash,
		Reason: "releases/_index.md documents GET /projects/:id/releases/:tag_name/downloads/:direct_asset_path, and " +
			"lib/api/releases.rb mounts it as downloads/*direct_asset_path, so an asset path such as /bin/app.zip is " +
			"sent as the segments release.asset_download escapes one by one and GitLab reads as one path. The " +
			"recordings are the nested paths the handler's tests send, each a shape of its own to the comparison.",
	},
	{
		Shape:    "/projects/*/snippets/*/discussions/*/notes",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedMethod,
		Reason: "discussions.md documents the POST of a project snippet discussion's notes and the PUT and DELETE of " +
			"one note, and not their GET. lib/api/discussions.rb mounts the GET of the notes and of one note for every " +
			"noteable, the live record holds both for snippets, and snippet.discussion_note_list and " +
			"snippet.discussion_note_get send them.",
	},
	{
		Shape:    "/projects/*/snippets/*/discussions/*/notes/*",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedMethod,
		Reason: "the GET of one note of a project snippet discussion, which discussions.md leaves out for the reason " +
			"the declaration of the notes route above gives; snippet.discussion_note_get sends it.",
	},
	{
		Shape:    "/projects/*/merge_requests/*/discussions/*/notes",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedMethod,
		Reason: "discussions.md documents the POST of a merge request discussion's notes and the PUT and DELETE of one " +
			"note, and not their GET. lib/api/discussions.rb mounts the GET of the notes and of one note for every " +
			"noteable, the live record holds both for merge requests, and mr_review.discussion_note_list and " +
			"mr_review.discussion_note_get send them.",
	},
	{
		Shape:    "/projects/*/merge_requests/*/discussions/*/notes/*",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedMethod,
		Reason: "the GET of one note of a merge request discussion, which discussions.md leaves out for the reason the " +
			"declaration of the notes route above gives; mr_review.discussion_note_get sends it.",
	},
	{
		Shape:    "/projects/*/issues/*/discussions/*/notes",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedMethod,
		Reason: "discussions.md documents the POST of an issue discussion's notes and the PUT and DELETE of one note, " +
			"and not their GET. lib/api/discussions.rb mounts the GET of the notes and of one note for every noteable, " +
			"the live record holds both for issues, and issue.discussion_note_list and issue.discussion_note_get send them.",
	},
	{
		Shape:    "/projects/*/issues/*/discussions/*/notes/*",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedMethod,
		Reason: "the GET of one note of an issue discussion, which discussions.md leaves out for the reason the " +
			"declaration of the notes route above gives; issue.discussion_note_get sends it.",
	},
	{
		Shape:    "/projects/*/issues/*/discussions/*",
		Methods:  []string{"PUT"},
		Category: categoryUndocumentedMethod,
		Reason: "discussions.md documents the resolve of a merge request discussion and, for an issue discussion, only " +
			"its GET. lib/api/discussions.rb mounts PUT :id/issues/:noteable_id/discussions/:discussion_id with a " +
			"required resolved for every type Noteable.resolvable_types names, Issue among them, the live record holds " +
			"it, and issue.discussion_resolve sends it.",
	},
	{
		Shape:    "/projects/*/repository/commits/*/discussions/*/notes",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedMethod,
		Reason: "discussions.md documents the POST of a commit discussion's notes and the PUT and DELETE of one note, " +
			"and not their GET. lib/api/discussions.rb mounts the GET of the notes and of one note for every noteable, " +
			"the live record holds both for commits, and repository.commit_discussion_note_list and " +
			"repository.commit_discussion_note_get send them.",
	},
	{
		Shape:    "/projects/*/repository/commits/*/discussions/*/notes/*",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedMethod,
		Reason: "the GET of one note of a commit discussion, which discussions.md leaves out for the reason the " +
			"declaration of the notes route above gives; repository.commit_discussion_note_get sends it.",
	},
	{
		Shape:    "/projects/*/terraform/state/...",
		Category: categoryDocumentedElsewhere,
		Reason: "the Terraform state backend is documented under doc/administration/terraform_state and " +
			"doc/user/infrastructure/iac, never as an API reference page.",
	},
	{
		Shape:    "/projects/*/merge_requests/*/notes/*/award_emoji",
		Category: categoryDocumentedInProse,
		Reason: "emoji_reactions.md gives the note reactions one code block, for issue notes, and leaves the merge " +
			"request and snippet variants to a sentence saying the same endpoints exist under those parents.",
	},
	{
		Shape:    "/projects/*/merge_requests/*/notes/*/award_emoji/*",
		Category: categoryDocumentedInProse,
		Reason:   "the same sentence in emoji_reactions.md, for one reaction rather than the list.",
	},
	{
		Shape:    "/projects/*/snippets/*/notes/*/award_emoji",
		Category: categoryDocumentedInProse,
		Reason:   "the same sentence in emoji_reactions.md, for a snippet note.",
	},
	{
		Shape:    "/projects/*/snippets/*/notes/*/award_emoji/*",
		Category: categoryDocumentedInProse,
		Reason:   "the same sentence in emoji_reactions.md, for one reaction on a snippet note.",
	},
	{
		Shape:    "/projects/*/analytics/deployment_frequency",
		Methods:  []string{"GET"},
		Category: categoryDocumentedElsewhere,
		Reason: "no page under doc/api spells the project deployment frequency route: doc/api/dora/metrics.md documents " +
			"only /dora/metrics, the newer read. GitLab still mounts it (ee/lib/api/analytics/" +
			"project_deployment_frequency.rb), the live record holds it, and doc/auth/tokens/fine_grained_access_tokens_rest.md " +
			"lists it beside the two DORA metrics routes under read_dora_metric. dora_metrics.deployment_frequency sends it " +
			"because it is the only deployment frequency read that filters by an environment's name.",
	},
	{
		Shape:    "/geo/node_proxy/*/graphql",
		Methods:  []string{"POST"},
		Category: categoryDocumentedElsewhere,
		Reason: "no page under doc/api spells the Geo GraphQL proxy: geo_sites.md and geo_nodes.md document the site routes " +
			"only. GitLab mounts it for its own Geo admin pages (ee/lib/ee/api/geo.rb, resource node_proxy, which " +
			"ee/app/assets/javascripts/geo_shared/graphql/geo_client.js queries a secondary through), the live record holds " +
			"it, and doc/auth/tokens/fine_grained_access_tokens_rest.md lists it as a read beside the Geo node routes under " +
			"read_geo_node. geo.proxy_graphql sends it because it is the one way to read what only a secondary holds.",
	},
	{
		Shape:    "/admin_member_roles/...",
		Methods:  []string{"GET", "POST", "DELETE"},
		Category: categoryDocumentedElsewhere,
		Reason: "no page under doc/api spells the admin role routes: doc/api/member_roles.md documents only " +
			"/member_roles and /groups/:id/member_roles. GitLab mounts them (ee/lib/api/admin_member_roles.rb), the live " +
			"record holds GET and POST /admin_member_roles and DELETE /admin_member_roles/:member_role_id, and " +
			"doc/auth/tokens/fine_grained_access_tokens_rest.md lists the three under the admin member role permissions. " +
			"member_role.list_admin, member_role.create_admin and member_role.delete_admin send them.",
	},
	{
		Shape:    "/projects/*/catalog/publish",
		Methods:  []string{"POST"},
		Category: categoryDocumentedElsewhere,
		Reason: "no page under doc/api spells the catalog publish route, on purpose: lib/api/ci/catalog.rb notes it is meant for the " +
			"CLI tools that publish a component project's release with a job token and is not to be documented in the API docs. " +
			"GitLab mounts it for any token with publish_catalog_version, the live record holds it, and " +
			"doc/auth/tokens/fine_grained_access_tokens_rest.md and doc/ci/jobs/fine_grained_permissions.md list it as " +
			"POST /projects/:id/catalog/publish. ci_catalog.publish sends it because it is the only way to publish a release " +
			"made before its project became a catalog resource.",
	},
	{
		Shape:    "/projects/*/ml/mlflow/api/2.0/mlflow-artifacts/artifacts/...",
		Methods:  []string{"GET"},
		Category: categoryDocumentedElsewhere,
		Reason: "the MLflow API GitLab serves to the MLflow client is documented under " +
			"doc/user/project/ml/experiment_tracking/mlflow_client.md, which names the tracking URI the client " +
			"appends its own routes to, and never as an API reference page. GitLab mounts the artifact file read " +
			"(lib/api/ml/mlflow_artifacts/artifacts.rb), the live record holds it, and " +
			"doc/auth/tokens/fine_grained_access_tokens_rest.md lists it under read_ml_flow_artifact. " +
			"model_registry.mlflow_artifact_download sends it, its file path spanning as many segments as the artifact's.",
	},
	{
		Shape:    "/runners/*/projects",
		Methods:  []string{"GET"},
		Category: categoryDocumentedElsewhere,
		Reason: "no page under doc/api spells the list of a runner's projects: runners.md documents the runner reads, " +
			"its jobs and its managers, and goes the other way, from a project to its runners. GitLab mounts it " +
			"(lib/api/ci/runners.rb, get ':id/projects'), the live record holds it, and " +
			"doc/auth/tokens/fine_grained_access_tokens_rest.md lists it under read_runner at the instance, group and " +
			"project boundaries. runner.projects sends it.",
	},
	{
		Shape:    "/usage_data/track_events",
		Category: categoryDocumentedInProse,
		Reason: "usage_data.md documents it in a sentence and a curl example and never as an endpoint line, " +
			"unlike track_event beside it, which it spells out.",
	},
	{
		Shape:    "/usage_data/*",
		Methods:  []string{"POST"},
		Category: categoryDocumentedElsewhere,
		Reason: "usage_data.md spells out track_event and the reads, and not increment_counter and increment_unique_users, " +
			"which lib/api/usage_data.rb mounts beside them for GitLab's own frontend and which only the generated OpenAPI " +
			"documents under doc/api/openapi describe; the live record holds both, and admin.usage_data_increment_counter " +
			"and admin.usage_data_increment_unique_users send them.",
	},
	{
		Shape:    "/namespaces/*",
		Methods:  []string{"PUT"},
		Category: categoryDeprecatedRoute,
		Reason: "namespaces.md documents GET /namespaces/:id and not the PUT ee/lib/ee/api/namespaces.rb mounts beside it for " +
			"administrators, which sets a namespace's compute minutes, purchased storage and subscription for GitLab's " +
			"subscription portal. GitLab deprecated it in 17.8 ('Deprecated in 17.8' in its desc), and " +
			"doc/development/internal_api/gitlab_subscriptions.md documents only its successor, PUT " +
			"/internal/gitlab_subscriptions/namespaces/:id, which R-ROUTE skips as internal. The live record holds it, " +
			"and admin.namespace_update sends it.",
	},
	{
		Shape:    "/namespaces/*/gitlab_subscription",
		Methods:  []string{"GET", "POST", "PUT"},
		Category: categoryDocumentedElsewhere,
		Reason: "a namespace's GitLab subscription is documented in the 'Deprecated Endpoints' section of " +
			"doc/development/internal_api/gitlab_subscriptions.md, not under doc/api, beside its successors under " +
			"/internal/gitlab_subscriptions/namespaces/:id/gitlab_subscription. ee/lib/api/gitlab_subscriptions/subscriptions.rb " +
			"mounts the creation and update with `deprecated true` ('Deprecated in GitLab 17.7'); " +
			"ee/lib/ee/api/namespaces.rb mounts the read without marking it deprecated, though the page lists it as " +
			"'Fetch a subscription (deprecated)'. The live record holds the three, and admin.namespace_subscription_get, " +
			"_create and _update send them.",
	},
	{
		Shape:    "/namespaces/*/minutes",
		Methods:  []string{"POST"},
		Category: categoryDocumentedElsewhere,
		Reason: "the record of a namespace's purchased compute minute packs is documented in the 'Deprecated Endpoints' " +
			"section of doc/development/internal_api/gitlab_subscriptions.md, not under doc/api, beside its successor POST " +
			"/internal/gitlab_subscriptions/namespaces/:id/minutes. ee/lib/api/ci/minutes.rb mounts it with `deprecated " +
			"true` ('Deprecated in GitLab 17.7'), the live record holds it, and admin.namespace_compute_minutes_create " +
			"sends it.",
	},
	{
		Shape:    "/namespaces/*/minutes/move/*",
		Methods:  []string{"PATCH"},
		Category: categoryDocumentedElsewhere,
		Reason: "the move of a namespace's compute minute packs to another is documented in the 'Deprecated Endpoints' " +
			"section of doc/development/internal_api/gitlab_subscriptions.md, not under doc/api, beside its successor PATCH " +
			"/internal/gitlab_subscriptions/namespaces/:id/minutes/move/:target_id. ee/lib/api/ci/minutes.rb mounts it " +
			"with `deprecated true` ('Deprecated in GitLab 17.7'), the live record holds it, and " +
			"admin.namespace_compute_minutes_move sends it.",
	},
	{
		Shape:    "/namespaces/*/subscription_add_on_purchase/*",
		Methods:  []string{"GET", "POST", "PUT"},
		Category: categoryDocumentedElsewhere,
		Reason: "a namespace's add-on purchase is documented in the 'Deprecated Endpoints' section of " +
			"doc/development/internal_api/gitlab_subscriptions.md, not under doc/api, beside its successors under " +
			"/internal/gitlab_subscriptions/namespaces/:id. ee/lib/api/gitlab_subscriptions/add_on_purchases.rb mounts the " +
			"read, creation and update with `deprecated true` ('Deprecated in GitLab 17.7'), the live record holds the " +
			"three, and admin.namespace_add_on_purchase_get, _create and _update send them.",
	},
	{
		Shape:    "/namespaces/storage/limit_exclusions",
		Methods:  []string{"GET"},
		Category: categoryDocumentedElsewhere,
		Reason: "the storage limit exclusions, which GitLab serves on GitLab.com only, are documented in " +
			"doc/development/internal_api/_index.md, not under doc/api; the live record holds the list, and " +
			"admin.storage_limit_exclusion_list sends it.",
	},
	{
		Shape:    "/namespaces/*/storage/limit_exclusion",
		Methods:  []string{"POST", "DELETE"},
		Category: categoryDocumentedElsewhere,
		Reason: "a namespace's storage limit exclusion is documented in doc/development/internal_api/_index.md, not under " +
			"doc/api; the live record holds its creation and removal, and admin.storage_limit_exclusion_create and " +
			"_delete send them.",
	},
	{
		Shape:    "/user/*/credit_card_validation",
		Methods:  []string{"PUT"},
		Category: categoryDeprecatedRoute,
		Reason: "lib/api/users.rb mounts the record of a user's credit card validation for GitLab's subscription portal " +
			"with `deprecated true` ('Deprecated in 17.7'), and no page spells it out: " +
			"doc/development/internal_api/gitlab_subscriptions.md documents only its successor, PUT " +
			"/internal/gitlab_subscriptions/users/:user_id/credit_card_validation, which R-ROUTE skips as internal. The " +
			"live record holds it, and admin.credit_card_validation_update sends it.",
	},
	{
		Shape:    "/offline_exports/...",
		Methods:  []string{"GET", "POST"},
		Category: categoryDocumentedElsewhere,
		Reason: "offline transfer exports are described only by the generated OpenAPI documents under doc/api/openapi, " +
			"which doc/user/import/gitlab_instances/offline-transfer-migrations.md links to, and no page under doc/api " +
			"spells them as a line. lib/api/offline_transfers.rb mounts the list, the read, the creation and, since 19.7, " +
			"the cancel, the live record holds them, and admin.offline_export_list, _get, _create and _cancel send them.",
	},
	{
		Shape:    "/offline_imports",
		Methods:  []string{"GET", "POST"},
		Category: categoryDocumentedElsewhere,
		Reason: "offline transfer imports are described only by the generated OpenAPI documents under doc/api/openapi, " +
			"which doc/user/import/gitlab_instances/offline-transfer-migrations.md links to; the live record holds the " +
			"creation and the list 19.7 added, and admin.offline_import_create and admin.offline_import_list send them.",
	},
	{
		Shape:    "/ci/catalog/bundled_components/...",
		Methods:  []string{"GET"},
		Category: categoryDocumentedElsewhere,
		Reason: "the bundled components of the GitLab-maintained catalog resources are described only by the generated " +
			"OpenAPI documents under doc/api/openapi and the permission table of " +
			"doc/auth/tokens/fine_grained_access_tokens_rest.md. lib/api/ci/catalog.rb mounts the list and the read of a " +
			"component and of a version since 19.7, the live record holds them, and ci_catalog.bundled_component_list, " +
			"bundled_component_get and bundled_version_get send them.",
	},
	{
		Shape:    "/projects/*/dependency_firewall/evaluate_cache",
		Methods:  []string{"POST"},
		Category: categoryDocumentedElsewhere,
		Reason: "GitLab marks the evaluation of a job's cached packages hidden while it is an experiment " +
			"(ee/lib/api/security/dependency_firewall/evaluations.rb:150), so no page under doc/api spells it, and lists it in " +
			"doc/auth/tokens/fine_grained_access_tokens_rest.md and doc/ci/jobs/fine_grained_permissions.md; the live record " +
			"holds it, and project.dependency_firewall_evaluate_cache sends it.",
	},
	{
		Shape:    "/hooks/*/custom_headers/*",
		Methods:  []string{"PUT", "DELETE"},
		Category: categoryUndocumentedAPI,
		Reason: "lib/api/system_hooks.rb mounts API::Hooks::CustomHeaders for system hooks as the project and group " +
			"webhooks do, and system_hooks.md spells out only the URL variables beside them; the live record holds both " +
			"routes, and admin.system_hook_set_custom_header and admin.system_hook_delete_custom_header send them.",
	},
	{
		Shape:    "/orbit/...",
		Category: categoryUndocumentedAPI,
		Reason: "the Knowledge Graph API is beta, and this server sends its routes to GitLab.com only. doc/api/orbit.md at the release the documentation " +
			"record reads lists the query, named query, grep, context and skill routes, and not POST /orbit/mcp, GitLab's " +
			"own MCP endpoint, which orbit.tools, orbit.dsl, orbit.command_list, orbit.response_format and the llm format " +
			"of orbit.schema send their JSON-RPC requests to. What the fifteen read-only Orbit actions are answered is held " +
			"instead to docs/development/orbit-responses.json, which cmd/gen_orbit_record records from GitLab.com through " +
			"the handlers, so what an entity of the live record does not judge is judged against what GitLab.com answered.",
	},
	{
		Shape:    "/vulnerabilities/*/issue_links/...",
		Category: categoryUndocumentedAPI,
		Reason: "vulnerabilities.md documents the read and the state changes of a vulnerability and not its issue links. " +
			"ee/lib/api/vulnerability_issue_links.rb mounts GET and POST /vulnerabilities/:id/issue_links and DELETE " +
			"/vulnerabilities/:id/issue_links/:issue_link_id, the live record holds the three, and " +
			"vulnerability.issue_link_list, issue_link_create and issue_link_delete send them.",
	},
	{
		Shape:    "/vulnerabilities/*/flags/ai_detection",
		Methods:  []string{"POST"},
		Category: categoryUndocumentedAPI,
		Reason: "an experiment (route_setting :lifecycle, :experiment) no doc/api page spells out: " +
			"ee/lib/api/vulnerability_flags.rb mounts it, the live record holds it, and vulnerability.ai_detection_update sends it.",
	},
	{
		Shape:    "/projects/*/vulnerabilities/*/notes/...",
		Category: categoryUndocumentedAPI,
		Reason: "notes.md documents the notes of issues, merge requests, snippets and epics and not those of a vulnerability, " +
			"which lib/api/notes.rb mounts for every noteable type and the live record holds for Vulnerability; " +
			"vulnerability.note_list, note_get, note_create, note_update and note_delete send them.",
	},
	{
		Shape:    "/projects/*/-/work_items/*/notes/...",
		Category: categoryUndocumentedAPI,
		Reason: "the work item REST API is an experiment GitLab mounts hidden (lib/api/work_items/notes.rb, behind the " +
			"work_item_rest_api flag) and no doc/api page spells out; the live record holds the five routes, and " +
			"issue.work_item_note_list, note_get, note_create, note_update and note_delete send them.",
	},
	{
		Shape:    "/namespaces/*/-/work_items/*/notes/...",
		Category: categoryUndocumentedAPI,
		Reason: "the namespace twin of the project's work item notes, hidden in lib/api/work_items/notes.rb behind the " +
			"work_item_rest_api flag and on no doc/api page; the live record holds the five routes, and " +
			"issue.namespace_work_item_note_* send them.",
	},
	{
		Shape:    "/projects/*/-/work_items/*/discussions/...",
		Category: categoryUndocumentedAPI,
		Reason: "lib/api/work_items/discussions.rb and discussion_notes.rb mount a work item's threads and their notes " +
			"hidden, behind the work_item_rest_api flag, and no doc/api page spells them out; the live record holds the " +
			"nine routes, and issue.work_item_discussion_* send them.",
	},
	{
		Shape:    "/namespaces/*/-/work_items/*/discussions/...",
		Category: categoryUndocumentedAPI,
		Reason: "the namespace twin of the project's work item threads, hidden behind the work_item_rest_api flag and on " +
			"no doc/api page; the live record holds the nine routes, and issue.namespace_work_item_discussion_* send them.",
	},
	{
		Shape:    "/groups/*/-/work_items/*/discussions/*",
		Methods:  []string{"PUT"},
		Category: categoryUndocumentedAPI,
		Reason: "the resolve of a group work item's thread, hidden in lib/api/work_items/discussions.rb behind the " +
			"work_item_rest_api flag and on no doc/api page; the live record holds it, and " +
			"issue.group_work_item_discussion_resolve sends it.",
	},
	{
		Shape:    "/occurrences/vulnerabilities",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "ee/lib/api/sbom/occurrences.rb mounts it and says the frontend no longer reads it while it goes through the " +
			"deprecation process, no doc/api page spells it out, the live record holds it, and vulnerability.occurrence_list sends it.",
	},
	{
		Shape:    "/projects/*/security_scans/sast/*",
		Methods:  []string{"POST"},
		Category: categoryUndocumentedAPI,
		Reason: "projects.md documents the experiment as POST /projects/:id/security_scans/sast/scan alone, while " +
			"ee/lib/api/security_scans.rb mounts POST /projects/:id/security_scans/sast/:sast_endpoint for any endpoint " +
			"name that contains scan, the live record holds that route, and vulnerability.sast_scan sends the endpoint " +
			"the caller names (scan_v2 in its tests).",
	},
	{
		Shape:    "/ai/duo_workflows/list_tools",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "duo_agent_platform_flows.md documents creating a flow and not the tools it may call: " +
			"ee/lib/api/ai/duo_workflows/workflows.rb mounts GET /ai/duo_workflows/list_tools, the live record holds it, " +
			"and duo.workflow_tool_list sends it.",
	},
	{
		Shape:    "/ai/duo_workflows/workflows/*/resume",
		Methods:  []string{"POST"},
		Category: categoryUndocumentedAPI,
		Reason: "duo_agent_platform_flows.md documents creating a flow and not resuming one: ee/lib/api/ai/duo_workflows/workflows.rb " +
			"mounts POST /ai/duo_workflows/workflows/:id/resume, the live record holds it, and duo.workflow_resume sends it.",
	},
	{
		Shape:    "/ai/duo_workflows/workflows/*/session_files/...",
		Category: categoryUndocumentedAPI,
		Reason: "no doc/api page spells out a flow's session files: ee/lib/api/ai/duo_workflows/workflows.rb mounts the upload, " +
			"the read and the raw download, the live record holds them, and duo.workflow_session_file_upload, " +
			"workflow_session_file_get and workflow_session_file_download send them.",
	},
	{
		Shape:    "/ai/llm/git_command",
		Methods:  []string{"POST"},
		Category: categoryUndocumentedAPI,
		Reason: "no doc/api page spells out the Git command helper: ee/lib/api/ai/llm/git_command.rb mounts " +
			"POST /ai/llm/git_command, the live record holds it, and duo.git_command sends it.",
	},
	{
		Shape:    "/projects/*/ai_agent/...",
		Category: categoryUndocumentedAPI,
		Reason: "no doc/api page spells out what an external coding agent reports on a project: ee/lib/api/ai/external_agents/ " +
			"mounts the identity (identities.rb), the sessions (sessions.rb) and their audit events (audit_events.rb), the " +
			"live record holds them, and duo.agent_identity_register, agent_session_create, agent_session_list, " +
			"agent_session_complete and agent_audit_event_create send them.",
	},
	{
		Shape:    "/projects/*/repository/archive.tar.gz",
		Methods:  []string{"GET"},
		Category: categoryDocumentedInProse,
		Reason: "repositories.md documents GET /projects/:id/repository/archive[.format], the format an optional suffix " +
			"of the last segment that the line comparison does not expand. client-go's StreamArchive appends it, and " +
			"repository.archive_download sends the tar.gz and zip spellings its tests record.",
	},
	{
		Shape:    "/projects/*/repository/archive.zip",
		Methods:  []string{"GET"},
		Category: categoryDocumentedInProse,
		Reason:   "the zip spelling of the same documented archive[.format] route.",
	},
	{
		Shape:    "/user/gpg_keys/*/revoke",
		Methods:  []string{"POST"},
		Category: categoryUndocumentedAPI,
		Reason: "user_keys.md documents the GPG key routes of the caller and of a user except their revoke, which " +
			"unverifies the commits the key signed. GitLab mounts it, the live record holds it, and user.revoke_gpg_key " +
			"sends it through NewRequest, since client-go has no method for it.",
	},
	{
		Shape:    "/users/*/gpg_keys/*/revoke",
		Methods:  []string{"POST"},
		Category: categoryUndocumentedAPI,
		Reason: "the administrator's half of the same pair: GitLab mounts the revoke of a user's GPG key, the live " +
			"record holds it, and user.revoke_gpg_key_for_user sends it.",
	},
	{
		Shape:    "/virtual_registries/packages/npm/...",
		Category: categoryUndocumentedAPI,
		Reason: "no page under doc/api documents the npm virtual registry, a feature still in development behind the " +
			"npm_virtual_registry flag, off by default: container_virtual_registries.md and maven_virtual_registries.md " +
			"document the other two kinds. ee/lib/api/virtual_registries/packages/npm mounts the registry, link and cache " +
			"entry routes, the live record holds them, and the virtual_registry.npm_* actions send them through NewRequest.",
	},
	{
		Shape:    "/groups/*/-/virtual_registries/packages/npm/...",
		Category: categoryUndocumentedAPI,
		Reason: "the group's listing and creation of npm virtual registries, which no page documents for the reason the " +
			"declaration above gives; virtual_registry.npm_registry_list and npm_registry_create send them.",
	},
	{
		Shape:    "/projects/*/merge_requests/*/approval_settings",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "no page under doc/api spells the approval settings of one merge request: " +
			"merge_request_approval_settings.md documents a group's and a project's, and merge_request_approvals.md the " +
			"rules and the state of a merge request. GitLab's EE codebase mounts it ('List approval rules for merge " +
			"request', with target_branch), the live record holds it, and merge_request.approval_settings_mr_get sends it " +
			"through NewRequest.",
	},
	{
		Shape:    "/analytics/code_review",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "Code Review Analytics is documented as a feature (doc/user/analytics/code_review_analytics.md, Premium) " +
			"and its API on no page under doc/api. GitLab's EE codebase mounts it ('List code review information about " +
			"project', for the project_id in the query), the live record holds it, and merge_request.code_review_analytics " +
			"sends it through NewRequest.",
	},
	{
		Shape:    "/token_exchange",
		Methods:  []string{"POST"},
		Category: categoryUndocumentedAPI,
		Reason: "the experimental route GitLab's EE codebase mounts to exchange a personal access token for a short-lived " +
			"JWT of one modular service's audience is spelled on no page under doc/api. The live record holds it, and " +
			"access.token_exchange sends it through NewRequest.",
	},
	{
		Shape:    "/projects/*/create_ci_config",
		Methods:  []string{"POST"},
		Category: categoryUndocumentedAPI,
		Reason: "no page under doc/api spells the route GitLab's EE codebase mounts to open a merge request adding the " +
			"Getting-Started CI/CD configuration to a project (ee/lib/ee/api/merge_requests.rb, 'Create a CI configuration " +
			"merge request'). The live record holds it under create_merge_request, and merge_request.create_ci_config " +
			"sends it through NewRequest.",
	},
	{
		Shape:    "/projects/*/packages/*/package_files/*/download",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "packages.md documents the list and the deletion of a package's files and not the download of one by its " +
			"ID, which lib/api/package_files.rb has mounted since GitLab 18.4 ('Download a package file', with download_mode). " +
			"The live record holds it, and package.file_download sends it through NewRequest.",
	},
	{
		Shape:    "/projects/*/packages/composer/archives/*/*",
		Methods:  []string{"GET"},
		Category: categoryPlaceholderTakesASlash,
		Reason: "packages/composer.md documents GET /projects/:id/packages/composer/archives/:package_name, and " +
			"lib/api/composer_packages.rb mounts it as archives/*package_name, since a Composer package is named " +
			"vendor/name: package.composer_archive_download sends the two segments and GitLab reads one name.",
	},
	{
		Shape:    "/projects/*/packages/go/...",
		Methods:  []string{"GET"},
		Category: categoryPlaceholderTakesASlash,
		Reason: "packages/go_proxy.md documents GET /projects/:id/packages/go/:module_name/@v/:module_version.mod and " +
			".zip, and lib/api/go_proxy.rb mounts them under *module_name, since a module path such as " +
			"gitlab.example.com/group/project holds slashes: package.go_module_file_download and " +
			"go_module_source_download send its segments and GitLab reads one module.",
	},
	{
		Shape:    "/projects/*/packages/cargo/*/*/download",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "no page under doc/api spells the Cargo registry GitLab mounts in lib/api/cargo_project_packages.rb " +
			"('Download a Cargo crate'). The live record holds it, and package.cargo_crate_download sends it.",
	},
	{
		Shape:    "/projects/*/packages/rpm/*/*",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "no page under doc/api spells the RPM repository GitLab mounts in lib/api/rpm_project_packages.rb " +
			"('Download RPM package files'). The live record holds it, and package.rpm_file_download sends it.",
	},
	{
		Shape:    "/groups/*/-/packages/debian/pool/*/*/*/*/*/*",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "packages/debian.md documents a project's pool download and not a group's, which " +
			"lib/api/debian_group_packages.rb mounts ('Download Debian package', with the project ID in the path). The " +
			"live record holds it, and package.group_debian_file_download sends it.",
	},
	{
		Shape:    "/projects/*/packages/terraform/modules/*/*",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "packages/terraform-modules.md documents the download of one version of a project's module and not " +
			"of its latest version, which lib/api/terraform/modules/v1/project_packages.rb mounts ('Download the " +
			"latest version of a module'). The live record holds it, and package.terraform_module_download sends it.",
	},
	{
		Shape:    "/projects/*/dependency_proxy/packages/...",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "no page under doc/api spells the dependency proxy for packages GitLab's EE codebase mounts in " +
			"ee/lib/api/dependency_proxy/packages (the Maven file and npm tarball downloads). The live record holds " +
			"both, and package.dependency_proxy_maven_download and dependency_proxy_npm_download send them.",
	},
	{
		Shape:    "/projects/*/packages/nuget/index",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "packages/nuget.md documents the push, the download and the metadata of a project's feed and not " +
			"its V3 service index, which lib/api/concerns/packages/nuget/public_endpoints.rb mounts. The live record " +
			"holds it, and package.nuget_index sends it.",
	},
	{
		Shape:    "/groups/*/-/packages/nuget/index",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason:   "the group's V3 service index, mounted by the same concern and left out for the same reason; package.group_nuget_index sends it.",
	},
	{
		Shape:    "/projects/*/packages/nuget/v2",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "the V2 service index of a project's feed, mounted by lib/api/concerns/packages/nuget/" +
			"public_endpoints.rb and spelled on no page under doc/api; package.nuget_v2_index sends it.",
	},
	{
		Shape:    "/projects/*/packages/nuget/v2/*",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "the OData documents of a project's V2 feed ($metadata, FindPackagesById(), Packages() and " +
			"Packages(Id,Version)), mounted by the public endpoints concern and lib/api/nuget_project_packages.rb and " +
			"spelled on no page under doc/api; the package.nuget_v2_* actions send them.",
	},
	{
		Shape:    "/groups/*/-/packages/nuget/v2",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason:   "the V2 service index of a group's feed, left out for the reason above; package.group_nuget_v2_index sends it.",
	},
	{
		Shape:    "/groups/*/-/packages/nuget/v2/*",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason:   "the $metadata document of a group's V2 feed, left out for the reason above; package.group_nuget_v2_metadata sends it.",
	},
	{
		Shape:    "/projects/*/packages/nuget/symbolfiles/*/*/*",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "the symbol file download of a project's NuGet symbol server, mounted by the public endpoints " +
			"concern and spelled on no page under doc/api; package.nuget_symbol_file_download sends it.",
	},
	{
		Shape:    "/groups/*/-/packages/nuget/symbolfiles/*/*/*",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason:   "the group's symbol file download, left out for the same reason; package.group_nuget_symbol_file_download sends it.",
	},
	{
		Shape:    "/vscode/settings_sync/...",
		Category: categoryUndocumentedAPI,
		Reason: "VS Code Settings Sync is the API GitLab serves the Web IDE's settings sync client, with or without a " +
			"settings context hash after settings_sync, and no page under doc/api spells it. The live record holds its " +
			"manifest, resource and collection routes, and the user.vscode_settings_* actions send them.",
	},
	{Shape: "/*/*/-/work_items/*/children", Methods: []string{"GET"}, Category: categoryUndocumentedAPI, Reason: workItemRESTReason},
	{Shape: "/*/*/-/work_items/*/children/*", Methods: []string{"PUT"}, Category: categoryUndocumentedAPI, Reason: workItemRESTReason},
	{Shape: "/*/*/-/work_items/*/award_emoji", Methods: []string{"GET"}, Category: categoryUndocumentedAPI, Reason: workItemRESTReason},
	{Shape: "/*/*/-/work_items/*/closing_merge_requests", Methods: []string{"GET"}, Category: categoryUndocumentedAPI, Reason: workItemRESTReason},
	{Shape: "/*/*/-/work_items/*/current_user_todos", Methods: []string{"GET"}, Category: categoryUndocumentedAPI, Reason: workItemRESTReason},
	{Shape: "/*/*/-/work_items/*/email_participants", Methods: []string{"GET"}, Category: categoryUndocumentedAPI, Reason: workItemRESTReason},
	{Shape: "/*/*/-/work_items/*/feature_flags", Methods: []string{"GET"}, Category: categoryUndocumentedAPI, Reason: workItemRESTReason},
	{Shape: "/*/*/-/work_items/*/linked_items", Methods: []string{"GET"}, Category: categoryUndocumentedAPI, Reason: workItemRESTReason},
	{Shape: "/*/*/-/work_items/*/linked_resources", Methods: []string{"GET"}, Category: categoryUndocumentedAPI, Reason: workItemRESTReason},
	{Shape: "/*/*/-/work_items/*/related_branches", Methods: []string{"GET"}, Category: categoryUndocumentedAPI, Reason: workItemRESTReason},
	{Shape: "/*/*/-/work_items/*/related_merge_requests", Methods: []string{"GET"}, Category: categoryUndocumentedAPI, Reason: workItemRESTReason},
	{
		Shape:    "/admin/active_context/...",
		Category: categoryUndocumentedAPI,
		Reason: "no page under doc/api spells the ActiveContext API out: ee/lib/api/admin/ai/active_context.rb mounts the " +
			"connection list, activate and deactivate, the collection update, the enabled namespace update and the dead " +
			"queue's clear and replay, the live record holds the seven, and the admin.active_context_* actions send them.",
	},
	{
		Shape:    "/admin/zoekt/...",
		Category: categoryUndocumentedAPI,
		Reason: "no page under doc/api spells the Zoekt API out: ee/lib/api/admin/search/zoekt.rb mounts the node list, a " +
			"node's indexed namespaces with their assignment and removal, a namespace's replica override and a project's " +
			"index, the live record holds the six, and the admin.zoekt_* actions send them.",
	},
	{
		Shape:    "/elasticsearch_indexed_namespaces/*",
		Methods:  []string{"PUT"},
		Category: categoryDeprecatedRoute,
		Reason: "ee/lib/api/elasticsearch_indexed_namespaces.rb marks the rollout and rollback deprecated and for GitLab.com " +
			"use only, and no page under doc/api spells them out; the live record holds both, and " +
			"admin.elasticsearch_namespace_rollout and admin.elasticsearch_namespace_rollback send them.",
	},
	{
		Shape:    "/admin/knowledge_graph/namespaces/...",
		Category: categoryUndocumentedAPI,
		Reason: "no page under doc/api spells the Knowledge Graph's enabled namespaces out: ee/lib/api/admin/knowledge_graph.rb " +
			"mounts their list, enable and disable, the live record holds the three, and the admin.knowledge_graph_namespace_* " +
			"actions send them.",
	},
	{
		Shape:    "//sidekiq/...",
		Category: categoryClientDefect,
		Reason: "client-go declares the four Sidekiq routes with a leading slash (sidekiq_metrics.go), against its " +
			"own NewRequest contract, so we send /api/v4//sidekiq/queue_metrics. gitlab.com answers that with a 308 " +
			"to the collapsed path and a self-managed front end may not. The fix is upstream; the double slash is " +
			"kept visible here rather than papered over by the comparison.",
	},
	{
		Shape:    "/organizations/*",
		Methods:  []string{"DELETE"},
		Category: categoryUndocumentedAPI,
		Reason: "organizations.md at the release the documentation record reads spells the create, the restore, the user " +
			"transfer and the four organization user routes, and not the soft delete its restore undoes: the page documented " +
			"DELETE /organizations/:id as an experiment from 19.2 and no longer does. lib/api/organizations.rb still mounts " +
			"it, the live record holds it, and group.organization_delete sends it.",
	},
	{
		Shape:    "/ldap/groups",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "no page under doc/api spells the LDAP directory listings, which only the generated openapi_v3.yaml " +
			"carries: ee/lib/api/ldap.rb mounts GET /ldap/groups, which searches the first LDAP server the instance " +
			"configures, the live record holds it, and group.ldap_group_list sends it.",
	},
	{
		Shape:    "/ldap/*/groups",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "the provider half of the same pair: ee/lib/api/ldap.rb mounts GET /ldap/:provider/groups, no page " +
			"under doc/api spells it, the live record holds it, and group.ldap_group_list_for_provider sends it.",
	},
	{
		Shape:    "/admin/batched_background_operations/...",
		Methods:  []string{"GET", "PUT"},
		Category: categoryUndocumentedAPI,
		Reason: "lib/api/admin/batched_background_operations.rb mounts the list, the read, the stop and the restart of " +
			"the batched background operations introduced in GitLab 19.1, and no page under doc/api spells them, which " +
			"only the generated OpenAPI documents carry: batched_background_migrations.md documents the older migration " +
			"routes alone. The live record holds them, and admin.batched_background_operation_list, _get, _stop and " +
			"_restart send them.",
	},
	{
		Shape:    "/admin/databases/*/dictionary/tables/*",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "lib/api/admin/dictionary.rb mounts the read of one table of a database's dictionary, and no page under " +
			"doc/api spells it, which only the generated OpenAPI documents carry. The live record holds it, and " +
			"admin.db_dictionary_table_get sends it.",
	},
	{
		Shape:    "/databases/*/dictionary/tables",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "lib/api/databases.rb mounts the list of a database's dictionary tables outside /admin, and no page " +
			"under doc/api spells it, which only the generated OpenAPI documents carry. The live record holds it, and " +
			"admin.db_dictionary_table_list sends it.",
	},
	{
		Shape:    "/groups/*/epics/*/award_emoji/...",
		Category: categoryDocumentedInProse,
		Reason: "emoji_reactions.md lists epics among the awardables and spells as lines only the project routes of " +
			"issues, merge requests and snippets; ee/lib/ee/api/helpers/award_emoji.rb adds the epic to the awardables " +
			"lib/api/award_emoji.rb mounts under /groups/:id/epics/:epic_iid. The live record holds the list, the " +
			"creation, the read and the delete, and group.emoji_epic_list, _create, _get and _delete send them.",
	},
	{
		Shape:    "/groups/*/epics/*/notes/*/award_emoji/...",
		Category: categoryDocumentedInProse,
		Reason: "the reactions to an epic's comments, mounted by lib/api/award_emoji.rb for every awardable's notes " +
			"and spelled by emoji_reactions.md for issue comments alone. The live record holds the list, the creation, " +
			"the read and the delete, and group.emoji_epic_note_list, _create, _get and _delete send them.",
	},
	{
		Shape:    "/groups/*/epics/*/discussions/*",
		Methods:  []string{"PUT"},
		Category: categoryUndocumentedMethod,
		Reason: "discussions.md documents the GET of one epic thread and not its PUT. lib/api/discussions.rb mounts the " +
			"resolve for every noteable Noteable.resolvable_types names, Epic included ('Resolve or unresolve an epic " +
			"discussion'), the live record holds it, and group.epic_discussion_resolve sends it.",
	},
	{
		Shape:    "/groups/*/transfer_to_organization",
		Methods:  []string{"POST"},
		Category: categoryUndocumentedAPI,
		Reason: "lib/api/groups.rb mounts POST :id/transfer_to_organization as an experiment (route_setting :lifecycle, " +
			":experiment), and no page under doc/api spells it, which only the generated OpenAPI documents carry. The " +
			"live record holds it, and group.transfer_to_organization sends it.",
	},
	{
		Shape:    "/integrations/jira_connect/subscriptions",
		Methods:  []string{"POST"},
		Category: categoryDocumentedElsewhere,
		Reason: "doc/administration/settings/jira_cloud_app.md lists POST /api/v4/integrations/jira_connect/subscriptions " +
			"in a table of the routes the GitLab for Jira Cloud app calls, outside doc/api. " +
			"lib/api/integrations/jira_connect/subscriptions.rb mounts it, the live record holds it, and " +
			"project.jira_connect_subscribe sends it.",
	},
	{
		Shape:    "/projects/*/approval_settings",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "ee/lib/api/project_approval_settings.rb mounts the read the merge request approvals settings page makes, " +
			"and no page under doc/api spells it: merge_request_approvals.md documents /approval_rules instead. The live " +
			"record holds it, and project.approval_setting_get sends it.",
	},
	{
		Shape:    "/projects/*/approval_settings/rules/...",
		Methods:  []string{"POST", "PUT", "DELETE"},
		Category: categoryUndocumentedAPI,
		Reason: "the rule writes of the same settings API, mounted by ee/lib/api/project_approval_settings.rb and spelled " +
			"on no page under doc/api. The live record holds the creation, the update and the delete, and " +
			"project.approval_setting_rule_create, _update and _delete send them.",
	},
	{
		Shape:    "/projects/*/import/git",
		Methods:  []string{"POST"},
		Category: categoryUndocumentedAPI,
		Reason: "lib/api/project_import.rb mounts POST :id/import/git ('Import a project from a Git URL', introduced in " +
			"GitLab 18.10), and no page under doc/api spells it, which only the generated OpenAPI documents carry. The " +
			"live record holds it, and project.import_git sends it.",
	},
	{
		Shape:    "/projects/*/pages_access",
		Methods:  []string{"GET"},
		Category: categoryUndocumentedAPI,
		Reason: "lib/api/projects.rb mounts GET :id/pages_access, which answers 200 when the caller may read the " +
			"project's Pages, and no page under doc/api spells it, which only the generated OpenAPI documents carry. The " +
			"live record holds it, and project.pages_access sends it.",
	},
	{
		Shape:    "/projects/*/repository_size",
		Methods:  []string{"POST"},
		Category: categoryUndocumentedAPI,
		Reason: "lib/api/projects.rb mounts POST :id/repository_size, which starts the recalculation of the repository's " +
			"size, and no page under doc/api spells it, which only the generated OpenAPI documents carry. The live record " +
			"holds it, and project.repository_size_recalculate sends it.",
	},
	{
		Shape:    "/projects/*/terraform/state_protection_rules/...",
		Methods:  []string{"GET", "POST", "PATCH", "DELETE"},
		Category: categoryUndocumentedAPI,
		Reason: "lib/api/terraform/state_protection_rules.rb mounts the Terraform state protection rules behind the " +
			"protected_terraform_states feature flag, and no page under doc/api or doc/user spells them, which only the " +
			"generated OpenAPI documents carry. The live record holds the list, the creation, the update and the " +
			"delete, and admin.terraform_state_protection_rule_list, _create, _update and _delete send them.",
	},
	{
		Shape:    "/groups/*/labels",
		Methods:  []string{"PUT", "DELETE"},
		Category: categoryDeprecatedRoute,
		Reason: "group_labels.md documents the update and the delete of a group label by the label in the path, and " +
			"mentions the older PUT and DELETE /groups/:id/labels with the label named in the parameters only as still " +
			"available but deprecated, never as a line. lib/api/group_labels.rb still mounts both, the live record holds " +
			"them, and group.group_label_update_by_body and group.group_label_delete_by_name send them.",
	},
}

// classifyUndocumented attaches the declaration that accounts for each
// undocumented endpoint, and names the declarations that accounted for none.
func classifyUndocumented(found []Endpoint) (classified []Endpoint, unused []string) {
	used := map[string]bool{}
	classified = make([]Endpoint, 0, len(found))
	for _, endpoint := range found {
		if declaration, ok := declarationFor(endpoint); ok {
			endpoint.Category = declaration.Category
			endpoint.Reason = declaration.Reason
			used[declaration.Shape] = true
		}
		classified = append(classified, endpoint)
	}

	unused = make([]string, 0)
	for _, declaration := range declaredUndocumentedEndpoints {
		if !used[declaration.Shape] {
			unused = append(unused, declaration.Shape)
		}
	}
	sort.Strings(unused)
	return classified, unused
}

// declarationFor finds the declaration covering one endpoint.
func declarationFor(endpoint Endpoint) (endpointDeclaration, bool) {
	for _, declaration := range declaredUndocumentedEndpoints {
		if declaration.covers(endpoint) {
			return declaration, true
		}
	}
	return endpointDeclaration{}, false
}

// covers reports whether this declaration accounts for one endpoint.
func (d endpointDeclaration) covers(endpoint Endpoint) bool {
	if len(d.Methods) > 0 && !slices.Contains(d.Methods, endpoint.Method) {
		return false
	}
	return matchesDeclaredShape(strings.Split(d.Shape, "/"), strings.Split(endpoint.Path, "/"))
}

// matchesDeclaredShape compares a declared shape with a recorded path segment
// by segment, where "*" stands for one segment and a trailing "..." for the
// rest, none included.
func matchesDeclaredShape(shape, recorded []string) bool {
	for i, want := range shape {
		if want == declaredRest {
			// Every segment before this one matched a recorded segment, so
			// the recorded path is at least as long as the shape up to here
			// and whatever follows is the rest.
			return true
		}
		if i >= len(recorded) {
			return false
		}
		if want == declaredSegment || want == recorded[i] {
			continue
		}
		return false
	}
	return len(shape) == len(recorded)
}

const (
	// declaredSegment stands for one segment of a declared shape, whatever it
	// holds, since a recorded path carries whichever placeholder the fixture
	// earned and a declaration is about the endpoint rather than the fixture.
	declaredSegment = "*"

	// declaredRest stands for every remaining segment, which is how a family
	// of endpoints under one prefix is declared once.
	declaredRest = "..."
)
