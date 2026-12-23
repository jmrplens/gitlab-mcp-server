// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projectiterations

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/iterationdata"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The name this spec registers under, and the canonical catalog IDs it names:
// its own, the sibling actions its RelatedActions point a model at, and the
// two the hints in markdown.go name. One block, because the ID the spec
// publishes and the ID a hint names are the same string and used to be written
// in two files; the milestone entry here was "milestone.list_project", under a
// domain the catalog does not have, and resolved to nothing.
const (
	// domainIssue is the catalog group this spec is aggregated into, by
	// buildIssueActionSpecs in internal/tools/action_specs.go.
	domainIssue = "issue."

	specListProject = "iteration_list_project"

	actionListProject   = domainIssue + specListProject
	actionListGroup     = domainIssue + "iteration_list_group"
	actionIssueList     = domainIssue + "list"
	actionMilestoneList = "project.milestone_list"
)

// IssueActionSpecs returns canonical specs for project iteration actions exposed through gitlab_issue.
func IssueActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		issueIterationReadSpec(specListProject, toolutil.RouteAction(client, List), "gitlab_list_project_iterations", "projectiterations"),
	}
}

func issueIterationReadSpec(name string, route toolutil.ActionRoute, individualTool, ownerPackage string) toolutil.ActionSpec {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{
			"list project iterations",
			"show project sprints",
			"project iteration cadences",
		},
		Usage:          "List the iterations (time-boxed sprints) scoped to one project, including those inherited from ancestor groups unless include_ancestors is false. Use this when the prompt asks for a project's sprints, current iteration, or upcoming cadences. Filter by state (opened, upcoming, current, closed, all), search by title or, with in, by cadence title, and narrow by updated date. Iterations are a Premium/Ultimate feature: a 404 usually means the instance or project tier lacks iteration support, not that the project is missing.",
		Tags:           []string{"issue", "iteration", "sprint"},
		RelatedActions: []string{actionListGroup, actionIssueList, actionMilestoneList},
		ParameterGuidance: map[string]toolutil.ParameterGuidance{
			"project_id": {
				SemanticRole:     "scope_project",
				ValueSource:      "Project ID or URL-encoded namespace path whose iterations should be listed.",
				ExampleBinding:   `params.project_id:"group/project"`,
				CommonConfusions: []string{"Iterations are defined at the group level. Pass the project here: the list holds those of its group and of that group's ancestors."},
			},
			"state": {
				ValueSource:      "Iteration lifecycle filter requested by the user: opened, upcoming, current, closed, or all.",
				ExampleBinding:   `params.state:"current"`,
				CommonConfusions: []string{"Use current (singular) for the active iteration. There is no active or in_progress value."},
			},
			"include_ancestors": {
				ValueSource:    "Pass false to leave out the iterations of the ancestors of the project's group, which GitLab includes otherwise.",
				ExampleBinding: "params.include_ancestors:false",
			},
		},
		// https://docs.gitlab.com/api/iterations/#list-project-iterations
		InputSchemaOverrides: iterationdata.ListFilterSchema(),
		OpenWorld:            true,
		Edition:              "premium",
		OwnerPackage:         ownerPackage,
		IndividualTool: toolutil.IndividualToolSpec{
			Name:        individualTool,
			Title:       toolutil.TitleFromName(individualTool),
			Description: "List iterations (sprints) for a project, those of ancestor groups included unless include_ancestors is false. Returns: iterations with id, iid, sequence, group_id, title, description, state, start/due dates, timestamps, web URL, and pagination metadata. See also: gitlab_list_group_iterations, gitlab_issue_list, gitlab_milestone_list.",
		},
	}
	return toolutil.NewReadActionSpec(name, route, options)
}
