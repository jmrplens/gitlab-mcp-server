// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package iterationdata

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestListFilters_Read_ParsesTheSpan verifies that each end of the updated
// span is read into its own time, and that an end left out stays nil.
func TestListFilters_Read_ParsesTheSpan(t *testing.T) {
	want := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)

	after, err := ListFilters{UpdatedAfter: "2026-01-02", In: []string{"title"}}.Read("sprint")
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if after.After == nil || !after.After.Equal(want) || after.Before != nil {
		t.Errorf("Read(updated_after) = %+v, want only After at %s", after, want)
	}

	before, err := ListFilters{UpdatedBefore: "2026-01-02T00:00:00Z"}.Read("")
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if before.Before == nil || !before.Before.Equal(want) || before.After != nil {
		t.Errorf("Read(updated_before) = %+v, want only Before at %s", before, want)
	}
}

// TestListFilters_Read_RefusesWhatGitLabWouldNotRead verifies that a date that
// does not parse and an in with nothing to search for are refused by name.
func TestListFilters_Read_RefusesWhatGitLabWouldNotRead(t *testing.T) {
	cases := []struct {
		name    string
		filters ListFilters
		want    string
	}{
		{name: "updated_after", filters: ListFilters{UpdatedAfter: "yesterday"}, want: "updated_after must be"},
		{name: "updated_before", filters: ListFilters{UpdatedBefore: "tomorrow"}, want: "updated_before must be"},
		{name: "in without search", filters: ListFilters{In: []string{"cadence_title"}}, want: "pass search with it"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.filters.Read(""); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Read() error = %v, want one saying %q", err, tc.want)
			}
		})
	}
}

// TestListFilterSchema_ClosesTheSearchedFields verifies that the vocabulary of
// in is published on the list's items, where an array satisfies it.
func TestListFilterSchema_ClosesTheSearchedFields(t *testing.T) {
	route := toolutil.RouteAction(testutil.NewTestClient(t, testutil.ForbiddenHandler(t)),
		func(context.Context, *gitlabclient.Client, ListFilters) (Output, error) { return Output{}, nil })
	spec := toolutil.NewReadActionSpec("list", route, toolutil.ActionSpecOptions{
		OwnerPackage:         "iterationdata",
		InputSchemaOverrides: ListFilterSchema()[1:],
	})

	properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
	in, _ := properties["in"].(map[string]any)
	items, _ := in["items"].(map[string]any)
	if got, want := fmt.Sprint(items["enum"]), "[title cadence_title]"; got != want {
		t.Errorf("in items enum = %s, want %s", got, want)
	}
}
