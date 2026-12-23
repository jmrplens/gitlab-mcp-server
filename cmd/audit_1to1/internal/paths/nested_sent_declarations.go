// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import "slices"

// This file answers the keys GitLab sends inside a nested object of an
// answer that no output type here publishes, where the reason is not that the
// parent keeps a compact row (embedded_compact_declarations.go says those):
// a condition the presented object can never meet, a block that always
// renders nothing, a presenter option no route of the package passes, and the
// one REST route of a package whose answers are otherwise shaped by GraphQL.
// Each declaration names the property the finding sits under, so it never
// answers the same key at the top level or under another property.

// categoryRESTRouteOfAGraphQLShape is a key one REST route of a package sends
// inside a type every other action of the package fills from GraphQL. The type
// is the shape of the GraphQL answers, and the keys only the REST entity has
// are left out so that every action of the package answers with the same
// keys. Kept apart from [categoryEntityPublishedElsewhere] because the key is
// not published anywhere else: it is a choice of shape, which a package that
// moves the route to GraphQL, or GraphQL that starts sending the key, retires.
const categoryRESTRouteOfAGraphQLShape = "rest-route-of-a-type-graphql-reads-shape"

// declaredNestedUnsurfaced is the table of nested keys this file answers.
func declaredNestedUnsurfaced() []sentDeclaration {
	return slices.Concat(
		nestedKeyByKey(categorySubclassCannotSatisfy, toolsDir+"/pipelineschedules", "VariableObject",
			"API::Entities::Ci::Variable", "variables", reasonScheduleVariableKeys,
			"description", "environment_scope", "hidden", "masked", "protected"),
		nestedKeyByKey(categorySubclassCannotSatisfy, toolsDir+"/tags", "TagAccessLevelOutput",
			"API::Entities::ProtectedRefAccess", "create_access_levels", reasonTagAccessMemberRole,
			"member_role_id", "member_role_name"),
		nestedKeyByKey(categoryConstantEmpty, toolsDir+"/projectimportexport", "FailedRelationOutput",
			"API::Entities::ProjectImportFailedRelation", "failed_relations", reasonFailedRelationMessage,
			"exception_message"),
		nestedKeyByKey(categoryOptionNeverPassed, toolsDir+"/mergerequests", "BlockingMergeRequestOutput",
			mrBasicEntity, "blocking_merge_request", reasonDependencyRenderHTML, "description_html", "title_html"),
		nestedKeyByKey(categoryOptionNeverPassed, toolsDir+"/mergerequests", "BlockingMergeRequestOutput",
			mrBasicEntity, "blocked_merge_request", reasonDependencyRenderHTML, "description_html", "title_html"),
		nestedKeyByKey(categoryOptionNeverPassed, toolsDir+"/groups", "ProjectItem",
			"API::Entities::Project", "projects", reasonGroupProjectsLicense, "license", "license_url"),
		nestedKeyByKey(categoryOptionNeverPassed, toolsDir+"/groups", "ProjectItem",
			"API::Entities::Project", "shared_projects", reasonGroupProjectsLicense, "license", "license_url"),
		nestedKeyByKey(categoryRESTRouteOfAGraphQLShape, toolsDir+"/epicdiscussions", "NoteOutput",
			noteEntity, "notes", reasonEpicResolveNoteKeys,
			"commands_changes", "commit_id", "confidential", "imported_from", "noteable_iid", "position",
			"project_id", "suggestions", "type"),
	)
}

// nestedKeyByKey is [keyByKey] for keys under one response property.
func nestedKeyByKey(category, pkg, typ, entity, under, reason string, fields ...string) []sentDeclaration {
	declarations := keyByKey(category, pkg, typ, entity, reason, fields)
	for i := range declarations {
		declarations[i].Under = under
	}
	return declarations
}

// The reasons of the nested declarations, each naming the code that decides.
const (
	reasonScheduleVariableKeys = "lib/api/entities/ci/pipeline_schedule_details.rb presents a schedule's variables " +
		"with ::API::Entities::Ci::Variable, which exposes hidden, protected, masked, environment_scope and description " +
		"only `if: ->(entity, _) { entity.respond_to?(...) }`. The objects are Ci::PipelineScheduleVariable " +
		"(app/models/ci/pipeline_schedule_variable.rb), which includes Ci::HasVariable, Ci::RawVariable and " +
		"Ci::SizeLimitedVariable and defines none of those methods or columns, so no schedule answer carries them."
	reasonTagAccessMemberRole = "ee/lib/ee/api/entities/protected_ref_access.rb exposes member_role_id and " +
		"member_role_name only when `access.respond_to?(:member_role) && access.custom_roles_licensed?`. Only " +
		"ee/app/models/concerns/ee/protected_branch_access.rb declares belongs_to :member_role; " +
		"ProtectedTag::CreateAccessLevel includes ProtectedTagAccess and ProtectedRefDeployKeyAccess and has no such " +
		"association, so a protected tag's create access levels never carry the keys, on any license."
	reasonFailedRelationMessage = "lib/api/entities/project_import_failed_relation.rb renders exception_message with " +
		"the block `do |_| nil end`, so every failed relation of an import status sends the key as null. Publishing " +
		"it would offer a key no answer fills."
	reasonDependencyRenderHTML = "lib/api/entities/merge_request_basic.rb exposes title_html and description_html " +
		"only `if: ->(_, options) { options[:render_html] }`. ee/lib/api/merge_request_dependencies.rb presents every " +
		"merge request dependency with ::API::Entities::MergeRequestDependency and current_user alone, and none of " +
		"its routes declares a render_html parameter, so the two merge requests a dependency names never carry them."
	reasonGroupProjectsLicense = "lib/api/entities/basic_project_details.rb exposes license and license_url only " +
		"`if: :license`. lib/api/entities/group_detail.rb presents a group's projects and shared_projects through " +
		"Entities::Project.prepare_relation with the group's own options, and no groups route declares a license " +
		"parameter, so the projects a group answer embeds never carry the two keys."
	reasonEpicResolveNoteKeys = "epicdiscussions.NoteOutput is the note every action of the package answers with, " +
		"and all of them read the work item GraphQL API except the thread resolution, which only " +
		"PUT /groups/:id/epics/:epic_id/discussions/:discussion_id offers and which answers with API::Entities::Note. " +
		"The keys below are the ones that entity sends and the GraphQL Note type the other actions read does not " +
		"carry under these names, so noteOutputFromREST in resolve.go leaves them out and every action of the " +
		"package answers with the same keys."
)
