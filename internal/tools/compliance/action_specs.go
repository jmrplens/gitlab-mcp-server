// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"slices"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical action IDs of the domain.
const (
	actionFrameworkList         = "compliance.framework_list"
	actionFrameworkListProject  = "compliance.framework_list_project"
	actionFrameworkGet          = "compliance.framework_get"
	actionFrameworkCreate       = "compliance.framework_create"
	actionFrameworkUpdate       = "compliance.framework_update"
	actionFrameworkDelete       = "compliance.framework_delete"
	actionProjectFrameworkSet   = "compliance.project_framework_set"
	actionTemplateList          = "compliance.framework_template_list"
	actionFrameworkFromTemplate = "compliance.framework_create_from_template"

	actionProjectGet = "project.get"
	actionGroupGet   = "group.get"
)

// The tiers GitLab serves the domain in (compliance_framework and
// custom_compliance_frameworks are Premium in ee/app/models/gitlab_subscriptions/
// features.rb; the pages of requirements, controls and the reports say Ultimate).
const (
	editionPremium  = "premium"
	editionUltimate = "ultimate"
)

// groupRoleUsage is who GitLab lets change the frameworks of a group.
const groupRoleUsage = "Needs the Owner or Security Manager role in the top-level group, or a custom role with the admin_compliance_framework permission."

// projectRoleUsage is who GitLab lets set the frameworks of a project. It
// checks the project there, whose policy asks its own group and not the
// top-level one.
const projectRoleUsage = "Needs the Owner or Security Manager role in the group the project is in, inherited roles included, or a custom role with the admin_compliance_framework permission."

// experimentUsage says how firm the part of the API an action uses is.
const experimentUsage = "GitLab marks this part of its API as an experiment."

// frameworkSorts is the ComplianceFrameworkSort GraphQL enum.
var frameworkSorts = []string{"NAME_ASC", "NAME_DESC", "UPDATED_AT_ASC", "UPDATED_AT_DESC"}

// ActionSpecs returns the canonical specs of the compliance actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return slices.Concat([]toolutil.ActionSpec{
		frameworkListSpec(toolutil.RouteAction(client, ListFrameworks)),
		frameworkListProjectSpec(toolutil.RouteAction(client, ListProjectFrameworks)),
		frameworkGetSpec(toolutil.RouteAction(client, GetFramework)),
		frameworkCreateSpec(toolutil.RouteAction(client, CreateFramework)),
		frameworkUpdateSpec(toolutil.RouteAction(client, UpdateFramework)),
		frameworkDeleteSpec(toolutil.DestructiveAction(client, DeleteFramework)),
		projectFrameworkSetSpec(toolutil.RouteAction(client, SetProjectFrameworks)),
		templateListSpec(toolutil.RouteAction(client, ListTemplates)),
		frameworkFromTemplateSpec(toolutil.RouteAction(client, CreateFrameworkFromTemplate)),
	}, requirementSpecs(client), reportSpecs(client))
}

// options returns the metadata every action of the domain shares: its tool
// name, the tier it needs and the phrases find matches it by. The tags are the
// ones of the whole domain. An action adds the words of its own that a query
// for it uses and its name does not spell, and the pairs that tell it from the
// other domains (a tag of several words scores when a query has them all).
func options(tool, edition string, aliases ...string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases:      append([]string{tool}, aliases...),
		Tags:         []string{"compliance", "framework"},
		OpenWorld:    true,
		Edition:      edition,
		OwnerPackage: "compliance",
		IndividualTool: toolutil.IndividualToolSpec{
			Name:  tool,
			Title: toolutil.TitleFromName(tool),
		},
	}
}

// namespacePathGuidance says which group a path of this domain is.
func namespacePathGuidance() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "group_full_path",
		ValueSource:      "Full path of a group (from group.list).",
		ExampleBinding:   "params.namespace_path:'my-group'",
		CommonConfusions: []string{"GitLab keeps compliance frameworks in the top-level group, and a subgroup's path reaches the same ones. A numeric group ID is not a path."},
	}
}

// frameworkIDGuidance says where a framework's ID comes from.
func frameworkIDGuidance() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "compliance_framework_id",
		ValueSource:      "Numeric id of a framework (from compliance.framework_list).",
		ExampleBinding:   "params.framework_id:7",
		CommonConfusions: []string{"The framework's name, such as SOC 2, is not its ID."},
	}
}

func frameworkListSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_framework_list", editionPremium,
		"list compliance frameworks", "compliance frameworks of a group", "compliance frameworks of a subgroup", "find a compliance framework by name", "which compliance framework is the default")
	opts.Tags = append(opts.Tags, "frameworks", "group_compliance_frameworks")
	opts.Usage = "List the compliance frameworks a group may use, with cursor pagination: those of its top-level group and those of the group the instance manages compliance from. Use search to match a name and read a framework's numeric ID here before any other compliance action. compliance.framework_get returns what one is made of. " + releases[opFrameworkList]
	opts.RelatedActions = []string{actionFrameworkGet, actionFrameworkCreate, actionFrameworkListProject, actionGroupGet}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"namespace_path": namespacePathGuidance()}
	opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("sort", frameworkSorts...)}
	opts.IndividualTool.Description = "List the compliance frameworks of a group. Returns: id, global id, name, description, color, default flag, namespace id, update time and page path per framework, the total count and pagination cursors. See also: gitlab_compliance_framework_get, gitlab_compliance_framework_create."
	return toolutil.NewReadActionSpec("framework_list", route, opts)
}

func frameworkListProjectSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_framework_list_project", editionPremium,
		"compliance frameworks of a project", "which compliance frameworks does a project have", "which frameworks apply", "project compliance framework")
	opts.Usage = "List the compliance frameworks one project carries, with cursor pagination. Needs at least the Reporter role in the project. Read them here before compliance.project_framework_set, which replaces the whole set. " + releases[opFrameworkListProject]
	opts.RelatedActions = []string{actionProjectFrameworkSet, actionFrameworkGet, actionFrameworkList, actionProjectGet}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"project_path": {
		SemanticRole:     "project_full_path",
		ValueSource:      "path_with_namespace of a project (from project.get).",
		ExampleBinding:   "params.project_path:'my-group/my-app'",
		CommonConfusions: []string{"This action takes the path. compliance.project_framework_set takes the numeric project ID."},
	}}
	opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("sort", frameworkSorts...)}
	opts.IndividualTool.Description = "List the compliance frameworks a project carries. Returns: id, global id, name, description, color, default flag, namespace id, update time and page path per framework, the total count and pagination cursors. See also: gitlab_compliance_project_framework_set, gitlab_compliance_framework_get."
	return toolutil.NewReadActionSpec("framework_list_project", route, opts)
}

func frameworkGetSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_framework_get", editionPremium,
		"show a compliance framework", "requirements of a compliance framework", "projects with a compliance framework", "security policies of a compliance framework")
	opts.Usage = "Read one compliance framework with its requirements and their controls, the security policies scoped to it and a page of the projects that carry it. first, after, last and before page the projects. Give the path of the top-level group to get every project: with a subgroup's, GitLab may answer only the projects of that subgroup. Requirements and controls exist on Ultimate and are absent for a framework that has none. " + releases[opFrameworkGet]
	opts.RelatedActions = []string{actionFrameworkUpdate, actionRequirementCreate, actionRequirementUpdate, actionControlCreate, actionProjectFrameworkSet, actionFrameworkList}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"namespace_path": namespacePathGuidance(), "framework_id": frameworkIDGuidance()}
	opts.ContentKind = toolutil.ActionSpecContentDetail
	opts.IndividualTool.Description = "Get one compliance framework. Returns: the framework's fields, every requirement with its controls, the first 20 security policies scoped to it, and a page of the projects that carry it with their count. See also: gitlab_compliance_framework_list, gitlab_compliance_framework_update."
	return toolutil.NewReadActionSpec("framework_get", route, opts)
}

func frameworkCreateSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_framework_create", editionPremium,
		"create a compliance framework", "add a compliance framework to a group", "define a compliance label")
	opts.Usage = "Create a compliance framework in a top-level group. name, description and color are all required. default=true gives it to every project created in the group from now on, and project_ids to existing ones. Read warnings in the answer: GitLab reports no error for a project it could not add. " + groupRoleUsage + " For a known standard, compliance.framework_create_from_template also creates its requirements. " + releases[opFrameworkCreate]
	opts.RelatedActions = []string{actionFrameworkFromTemplate, actionRequirementCreate, actionFrameworkUpdate, actionProjectFrameworkSet, actionFrameworkList}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"namespace_path": namespacePathGuidance()}
	opts.IndividualTool.Description = "Create a compliance framework in a top-level group. Returns: the framework's fields and warnings for what GitLab left undone. See also: gitlab_compliance_framework_create_from_template, gitlab_compliance_framework_update."
	return toolutil.NewCreateActionSpec("framework_create", route, opts)
}

func frameworkUpdateSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_framework_update", editionPremium,
		"rename a compliance framework", "make a compliance framework the default", "add projects to a compliance framework", "remove projects from a compliance framework")
	opts.Usage = "Change a compliance framework: a field left out stays as it is. add_project_ids and remove_project_ids change which projects carry it and touch no other framework of theirs. remove_project_ids needs confirm=true (or an approved elicitation prompt), since GitLab deletes the projects' compliance status for the framework: pass it only after the user approves. Read warnings in the answer: GitLab reports no error for a project or a default it could not change. " + groupRoleUsage + " " + releases[opFrameworkUpdate]
	opts.RelatedActions = []string{actionFrameworkGet, actionProjectFrameworkSet, actionFrameworkDelete}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"framework_id": frameworkIDGuidance()}
	opts.IndividualTool.Description = "Update a compliance framework and the projects that carry it. Returns: the framework's fields and warnings for what GitLab left undone. See also: gitlab_compliance_framework_get, gitlab_compliance_project_framework_set."
	return toolutil.NewUpdateActionSpec("framework_update", route, opts)
}

func frameworkDeleteSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_framework_delete", editionPremium,
		"delete a compliance framework", "remove a compliance framework from a group")
	opts.Usage = "Permanently delete a compliance framework with its requirements and controls, and take it from every project that carries it. GitLab refuses the default framework of a group and one a security policy with active projects uses. " + groupRoleUsage
	opts.RelatedActions = []string{actionFrameworkGet, actionFrameworkList, actionFrameworkUpdate}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"framework_id": frameworkIDGuidance()}
	opts.IndividualTool.Description = "Delete a compliance framework permanently. Returns: a confirmation naming the framework. See also: gitlab_compliance_framework_get, gitlab_compliance_framework_list."
	return toolutil.NewDeleteActionSpec("framework_delete", route, opts)
}

func projectFrameworkSetSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_project_framework_set", editionPremium,
		"assign compliance frameworks to a project", "apply a compliance framework to a project", "remove compliance frameworks from a project")
	opts.Usage = "Replace the compliance frameworks one project carries with the ones in framework_ids, at most 10. A framework the project carries and the list leaves out is removed, and GitLab deletes the compliance status it holds for it, so such a call needs confirm=true (or an approved elicitation prompt): pass it only after the user approves. A call that only adds asks nothing. clear_frameworks=true removes them all. To add a project to one framework and keep the rest, compliance.framework_update takes add_project_ids. " + projectRoleUsage
	opts.RelatedActions = []string{actionFrameworkListProject, actionFrameworkList, actionFrameworkUpdate, actionProjectGet}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		"project_id": {
			SemanticRole:     "project_id",
			ValueSource:      "Numeric id of a project (from project.get).",
			ExampleBinding:   "params.project_id:42",
			CommonConfusions: []string{"GitLab takes the numeric ID here, not the namespace/project path."},
		},
		"framework_ids": {
			SemanticRole:     "compliance_framework_ids",
			ValueSource:      "Numeric ids of frameworks of the project's top-level group (from compliance.framework_list), with the ones the project carries and is to keep (from compliance.framework_list_project).",
			ExampleBinding:   "params.framework_ids:[7,9]",
			CommonConfusions: []string{"The list is the whole set after the call, not what to add."},
		},
	}
	opts.IndividualTool.Description = "Replace the compliance frameworks of a project. Returns: the project, the frameworks it carries after the write, and warnings for a framework GitLab skipped. See also: gitlab_compliance_framework_list_project, gitlab_compliance_framework_update."
	return toolutil.NewUpdateActionSpec("project_framework_set", route, opts)
}

func templateListSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_framework_template_list", editionUltimate,
		"compliance framework templates", "SOC 2 template", "ISO 27001 template", "predefined compliance standards")
	opts.Tags = append(opts.Tags, "template", "soc", "soc_2_template", "iso_27001_template")
	opts.Usage = "List the compliance framework templates this GitLab release ships, such as SOC 2, ISO 27001 or NIST standards. With template_id, read one with the requirements and controls it creates. " + releases[opTemplateList]
	opts.RelatedActions = []string{actionFrameworkFromTemplate, actionFrameworkList}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"template_id": templateIDGuidance()}
	opts.IndividualTool.Description = "List the compliance framework templates GitLab ships, or read one. Returns: id, version, name, description and color per template, and for one template its requirements with their controls. See also: gitlab_compliance_framework_create_from_template."
	return toolutil.NewReadActionSpec("framework_template_list", route, opts)
}

func frameworkFromTemplateSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_framework_create_from_template", editionUltimate,
		"create a SOC 2 framework", "create a compliance framework from a template", "import a compliance standard")
	opts.Tags = append(opts.Tags, "template", "soc", "soc_2_framework", "iso_27001_framework")
	opts.Usage = "Create a compliance framework in a top-level group from a template GitLab ships, with its requirements and controls. name, description, color and default replace the template's. Read warnings in the answer: GitLab reports no error for a requirement or a control it could not create. " + groupRoleUsage + " " + releases[opCreateFromTemplate] + " " + experimentUsage
	opts.RelatedActions = []string{actionTemplateList, actionFrameworkGet, actionProjectFrameworkSet, actionFrameworkUpdate}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"namespace_path": namespacePathGuidance(), "template_id": templateIDGuidance()}
	opts.IndividualTool.Description = "Create a compliance framework from a template. Returns: the framework's fields, its requirements with their controls, and warnings for what GitLab left out. See also: gitlab_compliance_framework_template_list, gitlab_compliance_framework_get."
	return toolutil.NewCreateActionSpec("framework_create_from_template", route, opts)
}

// templateIDGuidance says what a template's ID looks like.
func templateIDGuidance() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "compliance_framework_template_id",
		ValueSource:      "id of a template (from compliance.framework_template_list).",
		ExampleBinding:   "params.template_id:'soc2'",
		CommonConfusions: []string{"The ID is a short name, not a number and not the template's title."},
	}
}
