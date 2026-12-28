// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"context"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// queryCoverage reads the five figures of GitLab's compliance overview in one
// request. Both lists are asked for whole, up to the 100 GitLab answers.
// notApplicable is GitLab 19.6's.
const queryCoverage = `
query($fullPath: ID!, $withNotApplicable: Boolean!) {
  group(fullPath: $fullPath) {
    complianceFrameworkCoverageSummary { totalProjects coveredCount }
    complianceRequirementCoverage { passed failed pending notApplicable @include(if: $withNotApplicable) }
    complianceRequirementControlCoverage { passed failed pending notApplicable @include(if: $withNotApplicable) }
    complianceFrameworksCoverageDetails {
      nodes { coveredCount framework { id name } }
      pageInfo { hasNextPage }
    }
    complianceFrameworksNeedingAttention {
      nodes { projectsCount requirementsCount framework { id name } requirementsWithoutControls { id name } }
      pageInfo { hasNextPage }
    }
  }
}`

// opCoverageGet is the label the coverage read reports its errors under.
const opCoverageGet = "get_compliance_coverage"

// needsCoverage is who GitLab lets read the coverage of a group.
const needsCoverage = "reading the compliance coverage of a group needs " + reportReaders + " in it, and an Ultimate license"

// GetCoverageInput names the group to read the coverage of.
type GetCoverageInput struct {
	GroupPath string `json:"group_path" jsonschema:"Full path of a group. Its projects and those of the groups below it are counted,required"`
}

// CoverageCounts is how many requirements, or controls, are in each state,
// each counted once per project.
type CoverageCounts struct {
	Passed        int64  `json:"passed"`
	Failed        int64  `json:"failed"`
	Pending       int64  `json:"pending"`
	NotApplicable *int64 `json:"not_applicable,omitempty" jsonschema:"Absent before GitLab 19.6"`
}

// FrameworkCoverage is how many projects carry one framework.
type FrameworkCoverage struct {
	FrameworkRef
	CoveredProjects int64 `json:"covered_projects" jsonschema:"Projects of the group that carry the framework and are not archived"`
}

// FrameworkAttention is a framework no project carries, or one that checks
// nothing or not all it requires.
type FrameworkAttention struct {
	FrameworkRef
	ProjectsCount               int64            `json:"projects_count"                          jsonschema:"Projects of the group that carry the framework"`
	RequirementsCount           int64            `json:"requirements_count"`
	RequirementsWithoutControls []RequirementRef `json:"requirements_without_controls,omitempty" jsonschema:"Requirements nothing checks"`
}

// GetCoverageOutput is the compliance overview of a group.
type GetCoverageOutput struct {
	toolutil.HintableOutput
	ActiveProjects       int64                `json:"active_projects"                  jsonschema:"Projects of the group and its subgroups that are not archived"`
	CoveredProjects      int64                `json:"covered_projects"                 jsonschema:"Those that carry a framework"`
	Requirements         *CoverageCounts      `json:"requirements,omitempty"           jsonschema:"Requirements by the state of their controls in each project"`
	Controls             *CoverageCounts      `json:"controls,omitempty"               jsonschema:"Controls by their state in each project"`
	Frameworks           []FrameworkCoverage  `json:"frameworks"                       jsonschema:"Projects each framework covers, for the first 100 frameworks"`
	MoreFrameworks       bool                 `json:"more_frameworks,omitempty"        jsonschema:"Whether the group has more frameworks than the 100 GitLab answers"`
	NeedingAttention     []FrameworkAttention `json:"needing_attention"                jsonschema:"Frameworks no project carries, and those without requirements or with a requirement nothing checks, the first 100"`
	MoreNeedingAttention bool                 `json:"more_needing_attention,omitempty" jsonschema:"Whether more frameworks need attention than the 100 GitLab answers"`

	// partial is GitLab's account of what it answered null in the overview.
	partial string
}

// gqlCounts is the counts of requirements or of controls.
type gqlCounts struct {
	Passed        int64  `json:"passed"`
	Failed        int64  `json:"failed"`
	Pending       int64  `json:"pending"`
	NotApplicable *int64 `json:"notApplicable"`
}

// gqlFirstPage is a connection read for its first page alone.
type gqlFirstPage[N any] struct {
	Nodes    []*N `json:"nodes"`
	PageInfo struct {
		HasNextPage bool `json:"hasNextPage"`
	} `json:"pageInfo"`
}

// gqlFrameworkCoverage is how many projects carry a framework.
type gqlFrameworkCoverage struct {
	CoveredCount int64    `json:"coveredCount"`
	Framework    gqlNamed `json:"framework"`
}

// gqlFrameworkAttention is a framework that needs attention.
type gqlFrameworkAttention struct {
	ProjectsCount     int64       `json:"projectsCount"`
	RequirementsCount int64       `json:"requirementsCount"`
	Framework         gqlNamed    `json:"framework"`
	WithoutControls   []*gqlNamed `json:"requirementsWithoutControls"`
}

// coverageData is the data of [queryCoverage], each part null when GitLab does
// not let the caller read it.
type coverageData struct {
	Group *struct {
		Summary *struct {
			TotalProjects int64 `json:"totalProjects"`
			CoveredCount  int64 `json:"coveredCount"`
		} `json:"complianceFrameworkCoverageSummary"`
		Requirements     *gqlCounts                           `json:"complianceRequirementCoverage"`
		Controls         *gqlCounts                           `json:"complianceRequirementControlCoverage"`
		Frameworks       *gqlFirstPage[gqlFrameworkCoverage]  `json:"complianceFrameworksCoverageDetails"`
		NeedingAttention *gqlFirstPage[gqlFrameworkAttention] `json:"complianceFrameworksNeedingAttention"`
	} `json:"group"`
}

// output converts the counts, or nothing for the ones GitLab does not show.
func (c *gqlCounts) output() (counts *CoverageCounts, nulled int) {
	if c == nil {
		return nil, 1
	}
	return &CoverageCounts{Passed: c.Passed, Failed: c.Failed, Pending: c.Pending, NotApplicable: c.NotApplicable}, 0
}

// output converts the coverage of a framework.
func (f gqlFrameworkCoverage) output() FrameworkCoverage {
	return FrameworkCoverage{FrameworkRef: f.Framework.framework(), CoveredProjects: f.CoveredCount}
}

// output converts a framework that needs attention.
func (f gqlFrameworkAttention) output() FrameworkAttention {
	return FrameworkAttention{
		FrameworkRef:                f.Framework.framework(),
		ProjectsCount:               f.ProjectsCount,
		RequirementsCount:           f.RequirementsCount,
		RequirementsWithoutControls: toolutil.NestedNodes(f.WithoutControls, gqlNamed.requirement),
	}
}

// firstPage converts the first page of a connection, with whether there is
// another and how many entries GitLab answered null, the whole connection
// counting as one.
func firstPage[N, I any](answered *gqlFirstPage[N], convert func(N) I) (items []I, more bool, nulled int) {
	if answered == nil {
		return []I{}, false, 1
	}
	items, _ = toolutil.NodesAnswered(answered.Nodes, convert)
	return items, answered.PageInfo.HasNextPage, toolutil.HiddenNodes(answered.Nodes)
}

// GetCoverage returns the compliance overview of a group: how many of its
// projects carry a framework, how the requirements and controls stand, and the
// frameworks that need attention.
func GetCoverage(ctx context.Context, client *gitlabclient.Client, input GetCoverageInput) (GetCoverageOutput, error) {
	path, err := requirePath("group_path", input.GroupPath)
	if err != nil {
		return GetCoverageOutput{}, err
	}
	data, said, err := read[coverageData](ctx, client, opCoverageGet, queryCoverage, map[string]any{"fullPath": path}, flagNotApplicable)
	if err != nil {
		return GetCoverageOutput{}, err
	}
	if data.Group == nil {
		return GetCoverageOutput{}, missing(opCoverageGet, hintGroup, said)
	}
	if data.Group.Summary == nil {
		return GetCoverageOutput{}, withheld(opCoverageGet, "the compliance coverage", needsCoverage, said)
	}
	out := GetCoverageOutput{ActiveProjects: data.Group.Summary.TotalProjects, CoveredProjects: data.Group.Summary.CoveredCount}
	var hidden [4]int
	out.Requirements, hidden[0] = data.Group.Requirements.output()
	out.Controls, hidden[1] = data.Group.Controls.output()
	out.Frameworks, out.MoreFrameworks, hidden[2] = firstPage(data.Group.Frameworks, gqlFrameworkCoverage.output)
	out.NeedingAttention, out.MoreNeedingAttention, hidden[3] = firstPage(data.Group.NeedingAttention, gqlFrameworkAttention.output)
	nulled := 0
	if attention := data.Group.NeedingAttention; attention != nil {
		nulled = toolutil.SumNodes(attention.Nodes, func(f gqlFrameworkAttention) int { return toolutil.HiddenNodes(f.WithoutControls) })
	}
	for _, count := range hidden {
		nulled += count
	}
	// The summary was answered, so the overview is never empty and
	// GraphQLPartialPage has no error to return.
	out.partial, _ = toolutil.GraphQLPartialPage(opCoverageGet, said, 1, nulled)
	return out, nil
}
