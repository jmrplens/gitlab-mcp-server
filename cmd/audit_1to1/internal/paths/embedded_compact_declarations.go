// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import "slices"

// The compact rows other objects embed. A group detail lists the group's
// projects, and an approval rule its approver groups, each with the whole
// entity GitLab renders for the object on its own route: Entities::Project for
// a project, Entities::Group for a group. The row this server publishes keeps
// what names the object and tells it apart from its siblings, which is what a
// caller reads the parent for, and leaves the rest of the entity to the action
// that returns the object whole. That is the decision [categoryCompactRow]
// records for a top-level row, taken here for the property the row sits under,
// one key at a time, so a key GitLab adds to the entity is a finding rather
// than a decision a splat already took. The formatter of each parent names the
// detail action as a next step with the ID of an object it embeds.

// embeddedCompactProperty is one property of a package's answers that holds a
// compact row of an entity another action returns whole.
type embeddedCompactProperty struct {
	// Package is the package's directory below [toolsDir].
	Package string
	// Type is the row's output type, which every declaration names.
	Type string
	// Entity is the entity GitLab renders the embedded object with.
	Entity string
	// Under is the property the row sits under.
	Under string
	// Detail is the canonical ID of the action that returns the object whole,
	// which the reason names.
	Detail string
	// Reason says where GitLab embeds the object and what the row keeps.
	Reason string
	// Fields are the keys the row leaves out. Empty takes the keys of the
	// top-level compact row of the same type, for a row that is the same type
	// on both routes and so leaves out the same keys.
	Fields []string
}

// The reasons of the embedded compact rows.
const (
	reasonGroupDetailProjects = "lib/api/entities/group_detail.rb exposes projects and shared_projects only when the presenter " +
		"is given with_projects, which GET /groups/:id passes by default and group.get leaves on, rendering each with " +
		"Entities::Project.prepare_relation, the whole project. group.get publishes each as the ProjectItem row " +
		"group.projects returns, which keeps the names and paths, the web and clone URLs, visibility, default branch, " +
		"topics, the star and fork counts, the archived flag and the created and last-activity instants, and leaves the " +
		"rest of the project to project.get, which the group card names as a next step with the ID of a project it embeds."
	reasonApprovalRuleGroups = "ee/lib/api/entities/approval_rule.rb exposes an approval rule's groups using " +
		"::API::Entities::Group, the whole group, and the project rule (ProjectApprovalRule) and the merge request rule " +
		"(MergeRequestApprovalRule) both extend it. The rule's row of each group keeps what names it (its ID, names, paths, " +
		"visibility, avatar and web URL), which is what says who may approve, and leaves the rest of the group to " +
		"group.get, which the rule's Markdown names as a next step with the ID of a group the rule embeds."
)

// embeddedCompactProperties are the embedded rows the nested comparison
// reads, by package.
var embeddedCompactProperties = []embeddedCompactProperty{ //nolint:gochecknoglobals // the adjudication table
	{Package: "groups", Type: "ProjectItem", Entity: projectEntity, Under: "projects", Detail: "project.get", Reason: reasonGroupDetailProjects},
	{Package: "groups", Type: "ProjectItem", Entity: projectEntity, Under: "shared_projects", Detail: "project.get", Reason: reasonGroupDetailProjects},
	{
		Package: "mrapprovals", Type: "GroupOutput", Entity: groupEntity, Under: "groups", Detail: "group.get",
		Reason: reasonApprovalRuleGroups,
		Fields: approvalGroupKeys("description", "parent_id", "request_access_enabled", "lfs_enabled"),
	},
	{
		Package: "projects", Type: "ApprovalGroupOutput", Entity: groupEntity, Under: "groups", Detail: "group.get",
		Reason: reasonApprovalRuleGroups,
		Fields: approvalGroupKeys(),
	},
}

// approvalGroupKeys lists the keys of Entities::Group an approver group row
// leaves out, less the ones a row publishes on top of the identity both rows
// keep.
func approvalGroupKeys(published ...string) []string {
	keys := []string{
		"allow_personal_snippets", "archived", "auto_devops_enabled", "auto_duo_code_review_enabled",
		"built_in_project_templates_enabled", "created_at", "crm_enabled", "custom_attributes", "default_branch",
		"default_branch_protection", "default_branch_protection_defaults", "description",
		"duo_code_review_decisions_enabled", "duo_code_review_default_level", "duo_code_review_level_allowed",
		"duo_code_suggestions_enabled", "duo_core_features_enabled", "duo_features_enabled",
		"duo_namespace_access_rules", "emails_disabled", "emails_enabled", "file_template_project_id", "ldap_access",
		"ldap_cn", "ldap_group_links", "lfs_enabled", "lock_built_in_project_templates_enabled",
		"lock_duo_code_suggestions_enabled", "lock_duo_features_enabled", "lock_math_rendering_limits_enabled",
		"lock_resource_access_token_notify_inherited", "marked_for_deletion_on", "math_rendering_limits_enabled",
		"max_artifacts_size", "mentions_disabled", "organization_id", "parent_id", "project_creation_level",
		"repository_storage", "request_access_enabled", "require_two_factor_authentication",
		"resource_access_token_notify_inherited", "root_storage_statistics", "saml_group_links",
		"share_with_group_lock", "shared_runners_setting", "show_diff_preview_in_email", "statistics",
		"subgroup_creation_level", "two_factor_grace_period", "web_based_commit_signing_enabled", "wiki_access_level",
	}
	return slices.DeleteFunc(keys, func(key string) bool { return slices.Contains(published, key) })
}

// declaredEmbeddedCompactRows expands [embeddedCompactProperties] into one
// compact-row declaration per key and property, each naming the row's type and
// the property, with the reason followed by every key the row leaves out.
func declaredEmbeddedCompactRows() []sentDeclaration {
	var declarations []sentDeclaration
	for _, property := range embeddedCompactProperties {
		pkg := toolsDir + "/" + property.Package
		fields := property.Fields
		if len(fields) == 0 {
			fields = topLevelCompactKeys(pkg, property.Type)
		}
		for _, declaration := range compactRow(pkg, property.Type, property.Entity, property.Reason, fields...) {
			declaration.Under = property.Under
			declarations = append(declarations, declaration)
		}
	}
	return declarations
}

// topLevelCompactKeys reads the keys the top-level compact row of a type
// leaves out, in the order [declaredCompactRows] writes them.
func topLevelCompactKeys(pkg, typ string) []string {
	var keys []string
	for _, declaration := range declaredCompactRows() {
		if declaration.Package == pkg && declaration.Type == typ && declaration.Under == "" {
			keys = append(keys, declaration.Field)
		}
	}
	return keys
}
