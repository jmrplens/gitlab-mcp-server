// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

// The users other objects embed. GitLab renders every one of them with
// lib/api/entities/user_basic.rb or an entity built on it (MergeRequestAuthor
// and UserPath extend it), so each can carry the two keys UserBasic gates on a
// presenter option: avatar_path under only_path, which no route in the record
// declares, and custom_attributes under with_custom_attributes, which only the
// routes that declare it pass on. The keys client-go's user structs do not
// model (public_email, locked, the bot a merge request's author adds, and
// custom_attributes where a route passes the option) are read off the captured
// answer by toolutil.FillEmbeddedUsers, so the two option-gated keys are what
// the nested comparison leaves on these properties, and they are answered
// here, property by property, rather than by a splat that would also answer a
// key GitLab adds to the user later. The one other entity condition left is
// the status UserPath exposes, which [declaredUnloadedUserStatus] answers.

// mergeRequestAuthorEntity and userPathEntity are the two entities that extend
// [userBasicEntity] and that an object in the record embeds.
const (
	mergeRequestAuthorEntity = "API::Entities::MergeRequestAuthor"
	userPathEntity           = "API::Entities::UserPath"
)

// embeddedUserProperty is one property of a package's answers that holds a
// user GitLab renders with [userBasicEntity] or an entity built on it.
type embeddedUserProperty struct {
	// Package is the package's directory below [toolsDir].
	Package string
	// Entity is the entity the user is read on.
	Entity string
	// Under is the property the user sits under.
	Under string
	// CustomAttributesType narrows the custom_attributes declaration to one
	// type, where another type of the package publishes a user under the same
	// property on a route that declares with_custom_attributes.
	CustomAttributesType string
	// CustomAttributesPassed marks a property every route of which declares
	// with_custom_attributes, so the key can be on its answers and only
	// avatar_path is declared.
	CustomAttributesPassed bool
}

// embeddedUserProperties are the properties the nested comparison reads a
// user under, by package. The jobs and keys packages are not here: their
// users are a whole User and UserPublic, not an embedded UserBasic, and are
// answered with the issue that publishes them.
//
// The five properties marked as passing with_custom_attributes are the ones
// whose routes the record says declare it: the creator of a user (GET /users
// and GET /users/:id, read by users, enterpriseusers, groupsaml and the
// provisioned users of groups) and the owner of a project (every project
// list and GET /projects/:id). Their custom_attributes stays a finding.
var embeddedUserProperties = []embeddedUserProperty{ //nolint:gochecknoglobals // the adjudication table
	{Package: "accessrequests", Entity: userBasicEntity, Under: "created_by"},
	{Package: "awardemoji", Entity: userBasicEntity, Under: "user"},
	{Package: "boards", Entity: userBasicEntity, Under: "assignee"},
	{Package: "commitdiscussions", Entity: userBasicEntity, Under: "author"},
	{Package: "commitdiscussions", Entity: userBasicEntity, Under: "resolved_by"},
	{Package: "commits", Entity: mergeRequestAuthorEntity, Under: "author"},
	{Package: "commits", Entity: userBasicEntity, Under: "author"},
	{Package: "deploymentmergerequests", Entity: mergeRequestAuthorEntity, Under: "author"},
	{Package: "deploymentmergerequests", Entity: userBasicEntity, Under: "assignee"},
	{Package: "deploymentmergerequests", Entity: userBasicEntity, Under: "assignees"},
	{Package: "deploymentmergerequests", Entity: userBasicEntity, Under: "closed_by"},
	{Package: "deploymentmergerequests", Entity: userBasicEntity, Under: "merge_user"},
	{Package: "deploymentmergerequests", Entity: userBasicEntity, Under: "merged_by"},
	{Package: "deploymentmergerequests", Entity: userBasicEntity, Under: "reviewers"},
	{Package: "deployments", Entity: userBasicEntity, Under: "user"},
	{Package: "enterpriseusers", Entity: userBasicEntity, Under: "created_by", CustomAttributesPassed: true},
	{Package: "epics", Entity: userBasicEntity, Under: "author"},
	{Package: "events", Entity: userBasicEntity, Under: "author"},
	{Package: "groupboards", Entity: userBasicEntity, Under: "assignee"},
	{Package: "groupmembers", Entity: userBasicEntity, Under: "created_by"},
	{Package: "groupmilestones", Entity: mergeRequestAuthorEntity, Under: "author"},
	{Package: "groupmilestones", Entity: userBasicEntity, Under: "assignees"},
	{Package: "groupmilestones", Entity: userBasicEntity, Under: "author"},
	{Package: "groupmilestones", Entity: userBasicEntity, Under: "reviewers"},
	{Package: "groupreleases", Entity: userBasicEntity, Under: "author"},
	{Package: "groups", Entity: userBasicEntity, Under: "created_by", CustomAttributesType: "MemberUserOutput"},
	{Package: "groupsaml", Entity: userBasicEntity, Under: "created_by", CustomAttributesPassed: true},
	{Package: "groupwikis", Entity: userBasicEntity, Under: "author"},
	{Package: "groupwikis", Entity: userBasicEntity, Under: "resolved_by"},
	{Package: "issuediscussions", Entity: userBasicEntity, Under: "author"},
	{Package: "issuediscussions", Entity: userBasicEntity, Under: "resolved_by"},
	{Package: "issuelinks", Entity: userBasicEntity, Under: "assignee"},
	{Package: "issuelinks", Entity: userBasicEntity, Under: "assignees"},
	{Package: "issuelinks", Entity: userBasicEntity, Under: "author"},
	{Package: "issuelinks", Entity: userBasicEntity, Under: "closed_by"},
	{Package: "issuenotes", Entity: userBasicEntity, Under: "author"},
	{Package: "issuenotes", Entity: userBasicEntity, Under: "resolved_by"},
	{Package: "issues", Entity: mergeRequestAuthorEntity, Under: "author"},
	{Package: "issues", Entity: userBasicEntity, Under: "assignee"},
	{Package: "issues", Entity: userBasicEntity, Under: "assignees"},
	{Package: "issues", Entity: userBasicEntity, Under: "author"},
	{Package: "issues", Entity: userBasicEntity, Under: "closed_by"},
	{Package: "issues", Entity: userBasicEntity, Under: "merge_user"},
	{Package: "issues", Entity: userBasicEntity, Under: "merged_by"},
	{Package: "issues", Entity: userBasicEntity, Under: "reviewers"},
	{Package: "members", Entity: userBasicEntity, Under: "created_by"},
	{Package: "mergerequests", Entity: mergeRequestAuthorEntity, Under: "author"},
	{Package: "mergerequests", Entity: userBasicEntity, Under: "assignee"},
	{Package: "mergerequests", Entity: userBasicEntity, Under: "assignees"},
	{Package: "mergerequests", Entity: userBasicEntity, Under: "author"},
	{Package: "mergerequests", Entity: userBasicEntity, Under: "closed_by"},
	{Package: "mergerequests", Entity: userBasicEntity, Under: "merge_user"},
	{Package: "mergerequests", Entity: userBasicEntity, Under: "merged_by"},
	{Package: "mergerequests", Entity: userBasicEntity, Under: "reviewers"},
	{Package: "mergetrains", Entity: userBasicEntity, Under: "user"},
	{Package: "milestones", Entity: mergeRequestAuthorEntity, Under: "author"},
	{Package: "milestones", Entity: userBasicEntity, Under: "assignees"},
	{Package: "milestones", Entity: userBasicEntity, Under: "author"},
	{Package: "milestones", Entity: userBasicEntity, Under: "reviewers"},
	{Package: "mrapprovals", Entity: userBasicEntity, Under: "eligible_approvers"},
	{Package: "mrapprovals", Entity: userBasicEntity, Under: "suggested_approvers"},
	{Package: "mrapprovals", Entity: userBasicEntity, Under: "users"},
	{Package: "mrcontextcommits", Entity: userPathEntity, Under: "author"},
	{Package: "mrdiscussions", Entity: userBasicEntity, Under: "author"},
	{Package: "mrdiscussions", Entity: userBasicEntity, Under: "resolved_by"},
	{Package: "mrnotes", Entity: userBasicEntity, Under: "author"},
	{Package: "mrnotes", Entity: userBasicEntity, Under: "resolved_by"},
	{Package: "pipelines", Entity: userBasicEntity, Under: "user"},
	{Package: "pipelineschedules", Entity: userBasicEntity, Under: "owner"},
	{Package: "pipelinetriggers", Entity: userBasicEntity, Under: "owner"},
	{Package: "pipelinetriggers", Entity: userBasicEntity, Under: "user"},
	{Package: "projects", Entity: userBasicEntity, Under: "eligible_approvers"},
	{Package: "projects", Entity: userBasicEntity, Under: "owner", CustomAttributesPassed: true},
	{Package: "projects", Entity: userBasicEntity, Under: "user"},
	{Package: "projects", Entity: userBasicEntity, Under: "users"},
	{Package: "releases", Entity: userBasicEntity, Under: "author"},
	{Package: "resourceevents", Entity: userBasicEntity, Under: "user"},
	{Package: "runners", Entity: userBasicEntity, Under: "created_by"},
	{Package: "snippets", Entity: userBasicEntity, Under: "author"},
	{Package: "snippetdiscussions", Entity: userBasicEntity, Under: "author"},
	{Package: "snippetdiscussions", Entity: userBasicEntity, Under: "resolved_by"},
	{Package: "snippetnotes", Entity: userBasicEntity, Under: "author"},
	{Package: "snippetnotes", Entity: userBasicEntity, Under: "resolved_by"},
	{Package: "todos", Entity: userBasicEntity, Under: "author"},
	{Package: "users", Entity: userBasicEntity, Under: "author"},
	{Package: "users", Entity: userBasicEntity, Under: "created_by", CustomAttributesPassed: true},
	{Package: "vulnerabilities", Entity: userBasicEntity, Under: "author"},
	{Package: "vulnerabilities", Entity: userBasicEntity, Under: "resolved_by"},
	{Package: "wikis", Entity: userBasicEntity, Under: "author"},
	{Package: "wikis", Entity: userBasicEntity, Under: "resolved_by"},
	{Package: "workitemdiscussions", Entity: userBasicEntity, Under: "author"},
	{Package: "workitemdiscussions", Entity: userBasicEntity, Under: "resolved_by"},
	{Package: "workitemnotes", Entity: userBasicEntity, Under: "author"},
	{Package: "workitemnotes", Entity: userBasicEntity, Under: "resolved_by"},
}

// declaredEmbeddedUserOptions expands [embeddedUserProperties] into the
// declarations of the two presenter-gated keys, one per key and property.
func declaredEmbeddedUserOptions() []sentDeclaration {
	declarations := make([]sentDeclaration, 0, 2*len(embeddedUserProperties))
	for _, property := range embeddedUserProperties {
		pkg := toolsDir + "/" + property.Package
		declarations = append(declarations, sentDeclaration{
			Package: pkg, Entity: property.Entity, Under: property.Under, Field: "avatar_path",
			Category: categoryOptionNeverPassed, Reason: reasonOnlyPathNeverPassed,
		})
		if property.CustomAttributesPassed {
			continue
		}
		declarations = append(declarations, sentDeclaration{
			Package: pkg, Type: property.CustomAttributesType, Entity: property.Entity, Under: property.Under,
			Field: "custom_attributes", Category: categoryOptionNeverPassed, Reason: reasonCustomAttributesNeverPassed,
		})
	}
	return declarations
}

// reasonUserStatusNeverLoaded is why a context commit's author never carries
// the status UserPath exposes.
const reasonUserStatusNeverLoaded = "app/serializers/concerns/user_status_tooltip.rb, which API::Entities::UserPath includes, exposes " +
	"availability and status_tooltip_html only when the user's status association is loaded. The context commits routes present " +
	"each commit's author through Commit#lazy_author, which looks the user up by email and preloads its emails, never its status, so " +
	"neither key is on one of their answers."

// declaredUnloadedUserStatus answers the two status keys of the author a
// context commit embeds.
var declaredUnloadedUserStatus = []sentDeclaration{ //nolint:gochecknoglobals // the adjudication table
	{
		Package: mrContextCommitsPkg, Entity: userPathEntity, Under: "author", Field: "availability",
		Category: categoryAssociationNeverPreloaded, Reason: reasonUserStatusNeverLoaded,
	},
	{
		Package: mrContextCommitsPkg, Entity: userPathEntity, Under: "author", Field: "status_tooltip_html",
		Category: categoryAssociationNeverPreloaded, Reason: reasonUserStatusNeverLoaded,
	},
}
