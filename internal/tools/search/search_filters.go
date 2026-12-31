// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package search

import (
	"fmt"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// maxLabelNames is the most labels a search can be narrowed to: GitLab
// declares label_name with limit: 30 (ee/lib/ee/api/search.rb).
const maxLabelNames = 30

// titleField is the one field GitLab narrows an issue or merge request search
// to (ee/lib/ee/api/search.rb declares fields with values: %w[title]).
const titleField = "title"

// The states GitLab filters a search by (search_states,
// lib/api/helpers/search_helpers.rb). An issue is never merged, so the issue
// search is offered the other three.
var (
	issueStates        = []string{"all", "opened", "closed"}
	mergeRequestStates = []string{"all", "opened", "closed", "merged"}
)

// ArchivedInput is the choice of the searches GitLab leaves archived projects
// out of: those of projects, issues, merge requests, milestones, code, commits
// and wiki pages, in a group or the whole instance. The project search
// declares no include_archived (lib/api/search.rb), so it is sent without it.
type ArchivedInput struct {
	IncludeArchived *bool `json:"include_archived,omitempty" jsonschema:"Include what archived projects hold, which a group or instance search leaves out by default. A project search answers for its project, archived or not, and is sent without it. GitLab reads it from 18.7"`
}

// IssuableFiltersInput are the filters the issue and merge request searches
// share, all of them of GitLab Enterprise Edition and of advanced search
// alone: basic search refuses each with 400 (FIELDS_SUPPORTED_SCOPES and
// MR_FILTER_SCOPES, ee/lib/ee/api/search.rb). They ask for nothing beyond the
// advanced search, so they carry its need ([searchTypeNeeds]).
type IssuableFiltersInput struct {
	Fields            []string `json:"fields,omitempty"              build:"instance-registration" jsonschema:"Match the query against these fields alone: title. Needs advanced search, and GitLab refuses it on basic search"`
	AuthorUsername    string   `json:"author_username,omitempty"     build:"instance-registration" jsonschema:"Only results this username wrote. GitLab ignores a username that matches nobody. Needs advanced search from GitLab 19.5 on, which refuses it on basic search. Earlier releases ignore it"`
	NotAuthorUsername string   `json:"not_author_username,omitempty" build:"instance-registration" jsonschema:"Leave out what this username wrote. Sent beside author_username it widens the results, since GitLab answers what either of the two matches. Needs advanced search from GitLab 19.5 on, which refuses it on basic search. Earlier releases ignore it"`
	LabelName         []string `json:"label_name,omitempty"          build:"instance-registration" jsonschema:"Only results that carry every one of these labels, 30 at most. GitLab ignores a name no label has. Needs advanced search from GitLab 19.5 on, which refuses it on basic search. Earlier releases ignore it"`
}

// optionalText is the option of a text the caller may leave out: nil for an
// empty one, so that no filter goes out as an empty value.
func optionalText(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// validate refuses more labels than GitLab takes, before any request.
func (f IssuableFiltersInput) validate(operation string) error {
	if len(f.LabelName) > maxLabelNames {
		return fmt.Errorf("%s: label_name takes at most %d labels, got %d", operation, maxLabelNames, len(f.LabelName))
	}
	return nil
}

// options are the search options the filters are sent as.
func (f IssuableFiltersInput) options() gl.SearchOptions {
	return gl.SearchOptions{
		Fields:            f.Fields,
		AuthorUsername:    optionalText(f.AuthorUsername),
		NotAuthorUsername: optionalText(f.NotAuthorUsername),
		LabelName:         f.LabelName,
	}
}

// issuableOverrides publishes what an issue or merge request search takes: the
// states it is filtered by, the one field and the number of labels, besides
// the order.
func issuableOverrides(states []string) []toolutil.InputSchemaOverride {
	return append(
		orderOverrides(titledOrderFields),
		toolutil.SchemaEnumOverride("state", states...),
		toolutil.SchemaItemsEnumOverride("fields", titleField),
		toolutil.SchemaPropertyOverride("label_name", map[string]any{"maxItems": maxLabelNames}),
	)
}

// advancedFilterHint is the hint for GitLab's refusal of a filter only
// advanced search takes.
const advancedFilterHint = "fields and the author, label and branch filters need advanced search: retry with search_type advanced where the instance has it, or leave them out. " +
	"issue.list and merge_request.list filter one project by author, labels and, for a merge request, branches, with no advanced search"

// issuableRefusalHint is the hint for a 400 GitLab answers an issue or merge
// request search with, and the empty string for one it does not explain. It
// reads GitLab's own message, which names every filter the backend that would
// answer does not take (verify_ee_param_fields! and
// verify_ee_param_mr_filters!, ee/lib/ee/api/search.rb).
func issuableRefusalHint(err error) string {
	if strings.Contains(refusalMessage(err), "supported only for advanced search") {
		return advancedFilterHint
	}
	return ""
}
