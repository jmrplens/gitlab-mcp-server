// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"context"
	"fmt"
	"maps"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// reportCap is how many records GitLab answers at most, in every page
// together, of a report it reads over a whole group: LIMIT in
// ProjectRequirementStatusFinder and ComplianceViolationFinder
// (ee/app/finders/compliance_management). It says nothing when it leaves some
// out.
const reportCap = 100

// reportReaders is who GitLab lets read the reports.
const reportReaders = "the Owner, Security Manager or Auditor role, or a custom role with the read_compliance_dashboard permission,"

// hintGroup is what a caller can check when GitLab answers no group.
const hintGroup = "verify group_path is the full path of a group. GitLab answers no group for a path that does not exist and for one the token cannot see"

// RequirementRef names a requirement.
type RequirementRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// gqlNamed is a framework or a requirement read for its name alone.
type gqlNamed struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// framework names a framework.
func (n gqlNamed) framework() FrameworkRef {
	return FrameworkRef{ID: gidNumber(n.ID), Name: n.Name}
}

// requirement names a requirement.
func (n gqlNamed) requirement() RequirementRef {
	return RequirementRef{ID: gidNumber(n.ID), Name: n.Name}
}

// reportData is the data of a report: a page of records of a group or of a
// project, under the names every document of a report gives them.
type reportData[N any] struct {
	Owner *struct {
		List *page[N] `json:"list"`
	} `json:"owner"`
}

// whatStatuses is what the reports of statuses list.
const whatStatuses = "the compliance statuses"

// report is one read of a report: what it asks for and what its errors name.
type report struct {
	op string
	// document is the query, vars its variables but the page, and newer the
	// flags [read] takes for the fields an older release lacks.
	document string
	vars     map[string]any
	newer    []string
	// what is what the report lists, in a reader's words.
	what string
	// hint is what to check when GitLab answers no owner, and needs who may
	// read the report.
	hint  string
	needs string
}

// reportPage is a page of a report as it is published.
type reportPage[I any] struct {
	items      []I
	pagination toolutil.GraphQLPaginationOutput
	partial    string
}

// readReport reads a page of a report and converts its records.
func readReport[N, I any](ctx context.Context, client *gitlabclient.Client, r report, input toolutil.GraphQLCursorPaginationInput, convert func(N) I) (reportPage[I], error) {
	vars, err := input.Variables(r.document)
	if err != nil {
		return reportPage[I]{}, fmt.Errorf("%s: %w", r.op, err)
	}
	maps.Copy(vars, r.vars)
	data, said, err := read[reportData[N]](ctx, client, r.op, r.document, vars, r.newer...)
	if err != nil {
		return reportPage[I]{}, err
	}
	if data.Owner == nil {
		return reportPage[I]{}, missing(r.op, r.hint, said)
	}
	if data.Owner.List == nil || data.Owner.List.Nodes == nil {
		return reportPage[I]{}, withheld(r.op, r.what, r.needs, said)
	}
	items, nulled := toolutil.NodesAnswered(data.Owner.List.Nodes, convert)
	partial, err := toolutil.GraphQLPartialPage(r.op, said, len(items), nulled)
	if err != nil {
		return reportPage[I]{}, err
	}
	return reportPage[I]{items: items, pagination: toolutil.PageInfoToOutput(data.Owner.List.PageInfo), partial: partial}, nil
}

// idFilter is a filter on the numeric ID of one object: the input that holds
// it, the name GitLab gives it and the model of the object.
type idFilter struct {
	param string
	name  string
	model string
	id    *int64
}

// setIDs sends the filters the caller gave, and refuses an ID no object has.
func setIDs(filters map[string]any, ids ...idFilter) error {
	for _, filter := range ids {
		if filter.id == nil {
			continue
		}
		if *filter.id <= 0 {
			return fmt.Errorf("%s must be a positive numeric ID, got %d", filter.param, *filter.id)
		}
		filters[filter.name] = toolutil.FormatGID(filter.model, *filter.id)
	}
	return nil
}

// reportVars are the variables of a report's document but the page: the path
// of its owner, and the filters when there is any.
func reportVars(path string, filters map[string]any) map[string]any {
	vars := map[string]any{"fullPath": path}
	if len(filters) > 0 {
		vars["filters"] = filters
	}
	return vars
}

// cappedHint says that a report GitLab cuts may have more records than it
// answers. Only its last page says so, and only when the records up to it can
// add up to the cap: every other page points at the next one.
func cappedHint(capped bool, p toolutil.GraphQLPaginationOutput, shown int) string {
	if !capped || p.HasNextPage || (!p.HasPreviousPage && shown < reportCap) {
		return ""
	}
	return fmt.Sprintf("GitLab answers at most %d records of this report over a whole group and does not say when there are more, so narrow it with the filters before reading it as complete", reportCap)
}
