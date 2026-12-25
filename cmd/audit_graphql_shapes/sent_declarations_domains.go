// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import "slices"

// The answers for five domains that send documents of their own: branch rules,
// the CI/CD catalog, custom emoji, and the reads of Terraform states and saved
// views. The security attribute and category mutations all go through
// client-go's documents (issue 1784), answered in sdk_declarations_sent.go.
//
// Each field the pinned schema offered at an object these packages decode, and
// no document of theirs selected, was triaged. The ones a caller needs are
// selected and published: who may push, merge and unprotect a branch, the
// security-policy flags of a protection, an approval rule's eligible approvers,
// a catalog version's README, author and commit, and an input's options,
// pattern and conditional rules. What is left is answered below, each with the
// reason a reviewer can check against GitLab's own GraphQL reference or
// resolvers.

// Where the findings answered here are filed.
const (
	branchRulesPackage     = "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/branchrules"
	ciCatalogPackage       = "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/cicatalog"
	customEmojiPackage     = "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/customemoji"
	terraformStatesPackage = "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/terraformstates"
	savedViewsPackage      = "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemsavedviews"
)

// terraformStateDeclarations answers what the two Terraform state reads leave
// out of a state, a version, and the user and the job each names.
func terraformStateDeclarations() []sentDeclaration {
	return []sentDeclaration{
		{
			Package: terraformStatesPackage, SchemaType: "TerraformState", Field: "id", Category: categoryUnusedIdentifier,
			Reason: "The state's GraphQL ID. Every Terraform state action of this server names a state by its " +
				"project path and name, which is how GitLab's REST state routes and client-go's methods name it too, " +
				"and nothing here takes the ID.",
		},
		{
			Package: terraformStatesPackage, SchemaType: "TerraformStateVersion", Field: "id", Category: categoryUnusedIdentifier,
			Reason: "The latest version's GraphQL ID. A version is named by its serial, which the list publishes and " +
				"admin.terraform_version_delete takes, and the download path ends in it; nothing here takes the ID.",
		},
		{
			Package: terraformStatesPackage, SchemaType: "UserCore", Field: declaredSegment, Category: categoryNotThisResponse,
			Reason: userReferenceReason("the user holding a state's lock or the one who wrote a version",
				"the id, username, name and web URL"),
		},
		{
			Package: terraformStatesPackage, SchemaType: "CiJob", Field: declaredSegment, Category: categoryNotThisResponse,
			Reason: referenceStub("CI job wrote a state version", "job.get") +
				" The version carries the job's id, name and page, which identify it.",
		},
	}
}

// userReferenceReason is why a user named by something other than a note is
// named with its identity and nothing more. role says what the user is to the
// response, and selection what the document selects of it.
func userReferenceReason(role, selection string) string {
	return "The object is " + role + ", named so a reader knows who it is, and the document selects " +
		selection + " of it. Its own fields are the users domain's surface, which publishes them through " +
		"gitlab_user, and answering them here would be that domain a second time through a document nobody " +
		"maintains against it."
}

// domainSentDeclarations answers the sent findings of the five domains this
// file covers.
func domainSentDeclarations() []sentDeclaration {
	return slices.Concat(branchRuleDeclarations(), ciCatalogDeclarations(), terraformStateDeclarations(),
		savedViewDeclarations(), emojiDeclarations())
}

// savedViewDeclarations answers what the two saved view reads leave out of a
// view and of the user who wrote it.
func savedViewDeclarations() []sentDeclaration {
	const source = "app/graphql/types/work_items/saved_views/saved_view_type.rb"
	view := func(field, category, reason string) sentDeclaration {
		return sentDeclaration{Package: savedViewsPackage, SchemaType: "WorkItemSavedViewType", Field: field, Category: category, Reason: reason}
	}
	return []sentDeclaration{
		{
			Package: savedViewsPackage, SchemaType: "UserCore", Field: declaredSegment, Category: categoryNotThisResponse,
			Reason: userReferenceReason("the user who created a saved view", "the id, username, name and web URL"),
		},
		view("lastUpdatedBy", categoryExperiment, "GitLab marks the field an experiment (experiment: { milestone: '18.10' } in "+
			source+"), which it may change or remove without notice, and it refuses a whole document that names a field "+
			"it no longer has. When the view last changed is published as updated_at."),
		view("namespaceId", categoryRestated, "The namespace the view belongs to, which the caller names by namespace_path "+
			"and the output repeats."),
		view("private", categoryDeprecated, "GitLab deprecates the field in "+source+" in 18.10 for isPrivate, which both "+
			"documents select."),
		view("userPermissions", categoryViewer, "What the token's own user may do with the view, which says nothing about "+
			"the view, and which this server answers by attempting the action and reporting GitLab's refusal."),
		view("workItems", categorySeparateAction, "The work items the view matches: a connection a caller pages through, "+
			"resolved once per request and marked an experiment in "+source+". issue.work_item_list with the view's filters "+
			"answers it."),
	}
}

// emojiDeclarations answers what the custom emoji listing leaves out: the
// viewer's permissions on an emoji.
func emojiDeclarations() []sentDeclaration {
	return []sentDeclaration{
		{
			Package:    customEmojiPackage,
			SchemaType: "CustomEmoji",
			Field:      "userPermissions",
			Category:   categoryViewer,
			Reason: "CustomEmojiPermissions says whether the token's own user may create, delete or read the emoji, " +
				"which is a property of the caller and not of the emoji, and GitLab's REST entities carry no " +
				"equivalent. This server answers that question by attempting the action and reporting GitLab's " +
				"refusal, which is authoritative where a permissions snapshot taken at listing time can be stale.",
		},
	}
}

// ciCatalogDeclarations answers what the two catalog documents leave out: the
// user and the commit a version names, a rule's parsed condition, and the
// Enterprise field that lists the projects using a resource.
func ciCatalogDeclarations() []sentDeclaration {
	return []sentDeclaration{
		{
			Package:    ciCatalogPackage,
			SchemaType: "UserCore",
			Field:      declaredSegment,
			Category:   categoryNotThisResponse,
			Reason: userReferenceReason("the user who published a catalog version",
				"the id, username, name, web URL and avatar"),
		},
		{
			Package:    ciCatalogPackage,
			SchemaType: "Commit",
			Field:      declaredSegment,
			Category:   categoryNotThisResponse,
			Reason: referenceStub("commit a catalog version was released from", "repository.commit_get") +
				" The version carries the SHA, short id, title and web URL, which identify the commit.",
		},
		{
			Package:    ciCatalogPackage,
			SchemaType: "CiInputsRule",
			Field:      "conditionTree",
			Category:   categoryRecursiveShape,
			Reason: "conditionTree is GitLab's parse of the rule's if expression into a CiInputsCondition, whose " +
				"children are CiInputsConditions again, so a document could only select it to a depth fixed in " +
				"advance. GitLab builds it from the if expression for its own frontend to evaluate " +
				"(Types::Ci::Inputs::RuleType#condition_tree), and the expression, which is selected and published " +
				"as written, is the whole of what it says.",
		},
		{
			Package:    ciCatalogPackage,
			SchemaType: "CiCatalogResource",
			Field:      "projectComponentUsages",
			Category:   categoryTierAboveDomain,
			Reason: "CiCatalogResource.projectComponentUsages (the projects using the resource's components) is " +
				"defined in GitLab's Enterprise edition alone (ee/app/graphql/ee/types/ci/catalog/resource_type.rb " +
				"prepends it), and the catalog get is served on every tier, so a Community instance would refuse the " +
				"whole get document for naming it. On an Enterprise one its resolver " +
				"(ee/app/graphql/resolvers/ci/catalog/resources/project_component_usages_resolver.rb) raises a " +
				"resource-not-available error unless the resource's top-level namespace holds the Premium feature " +
				"ci_component_usages_in_projects, and answers null to anyone but a maintainer of the resource " +
				"project. It was also added in 18.11, past the get's 18.10 floor, and carries FieldCallCount limit 1, " +
				"so no listing can ask it of a page of resources.",
		},
	}
}

// branchRuleDeclarations answers what the branch rule documents leave out: the
// recursive parent of a granted group, what a complexity budget with seven
// points left has no room for, and the users an approval rule names.
func branchRuleDeclarations() []sentDeclaration {
	return []sentDeclaration{
		{
			Package:    branchRulesPackage,
			SchemaType: "UserCore",
			Field:      declaredSegment,
			Category:   categoryNotThisResponse,
			Reason: userReferenceReason("a user an approval rule lets approve",
				"the identity GitLab's own access-level user carries (id, username, name, public email, avatar and "+
					"web URL and path), which is the shape every user a branch rule names is published in"),
		},
		{
			Package:    branchRulesPackage,
			SchemaType: "MemberRole",
			Field:      declaredSegment,
			Category:   categoryNotThisResponse,
			Reason: referenceStub("custom role a grant names", "the member_role actions") +
				" The grant publishes the role's name, and its id is left out for the same budget as the squash " +
				"option's help text: at a page of 100 the newest Enterprise document scores 243 of the 250 GitLab " +
				"allows an authenticated caller, and one more field under each of the three grant lists passes it.",
		},
		{
			Package:    branchRulesPackage,
			SchemaType: "SquashOption",
			Field:      "helpText",
			Category:   categoryWebRendering,
			Reason: "The sentence GitLab's settings page prints under the squash option, one fixed text per option " +
				"(Projects::BranchRules::SquashOptionPresenter#help_text), so it says nothing the option, which is published, " +
				"does not. It also costs a point per rule in a document that scores 243 of 250 at a page of 100.",
		},
		{
			Package:    branchRulesPackage,
			SchemaType: "AccessLevelGroup",
			Field:      "webPath",
			Category:   categoryPublishedElsewhere,
			Reason: "The path part of the granted group's web URL, which is published whole as web_url. A second key " +
				"carrying a substring of the first gives a caller nothing to act on, and the newest Enterprise " +
				"document has no complexity left for it at a page of 100.",
		},
		{
			Package:    branchRulesPackage,
			SchemaType: "AccessLevelGroup",
			Field:      "parent",
			Category:   categoryRecursiveShape,
			Reason: "parent is an AccessLevelGroup itself, so the chain above a granted group can only be selected to " +
				"a depth fixed in advance, and the group's web_url, which is published, already spells its whole " +
				"path. Selecting one level of it under the three grant lists also took the Enterprise document to a " +
				"complexity of 256 at a page of 100 on GitLab.com (2026-09-26), past the 250 GitLab allows an " +
				"authenticated caller, where without it the document scores 226.",
		},
		{
			Package:    branchRulesPackage,
			SchemaType: "BranchProtection",
			Field:      "isGroupLevel",
			Category:   categoryPublishedElsewhere,
			Reason: "Whether the protection was created at the group level. GitLab answers it and the rule's own " +
				"isGroupLevel from the same ProtectedBranch#group_level?, and the rule's is selected and published " +
				"as is_group_level.",
		},
	}
}
