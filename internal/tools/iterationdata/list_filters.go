// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package iterationdata

import (
	"errors"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ListFilters are the filters GET /groups/:id/iterations and GET
// /projects/:id/iterations both declare and neither client-go option struct
// has a field for (list_params, ee/lib/api/iterations.rb at v19.7.0-ee).
type ListFilters struct {
	In                 []string `json:"in,omitempty" jsonschema:"Fields search is matched against: title (the default), cadence_title, or both. Needs search"`
	IncludeDescendants bool     `json:"include_descendants,omitempty" jsonschema:"Include iterations of the group's subgroups. On a project, of the subgroups of the project's group"`
	UpdatedAfter       string   `json:"updated_after,omitempty" jsonschema:"Return iterations updated on or after this date (ISO 8601, e.g. 2025-01-01T00:00:00Z)"`
	UpdatedBefore      string   `json:"updated_before,omitempty" jsonschema:"Return iterations updated on or before this date (ISO 8601, e.g. 2025-12-31T23:59:59Z)"`
}

// UpdatedRange is the span [ListFilters] narrows a list to, with nil for an
// end the caller left open.
type UpdatedRange struct {
	After, Before *time.Time
}

// Read parses the span the filters name. It refuses a date it cannot read,
// and in beside no search, which GitLab takes and drops: it puts in on the
// finder only when it searches.
func (f ListFilters) Read(search string) (UpdatedRange, error) {
	var span UpdatedRange
	if len(f.In) > 0 && search == "" {
		return span, errors.New("in chooses the fields search is matched against, so pass search with it")
	}
	err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "updated_after", Value: f.UpdatedAfter, Dest: &span.After},
		toolutil.TimeInput{Field: "updated_before", Value: f.UpdatedBefore, Dest: &span.Before},
	)
	return span, err
}

// ListFilterSchema closes the vocabularies of the filters both iteration lists
// share. in is a list, so its values belong to its items.
func ListFilterSchema() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{
		toolutil.SchemaEnumOverride("state", "opened", "upcoming", "current", "closed", "all"),
		toolutil.SchemaPropertyOverride("in", map[string]any{
			"items": map[string]any{"type": "string", "enum": []any{"title", "cadence_title"}},
		}),
	}
}
