// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package deploymentmergerequests

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestActionSpecs_WIP_PublishesYesAndNo holds wip to the two words GitLab's
// merge request filter takes, where a caller of a parameter that reads as a
// flag would send true.
func TestActionSpecs_WIP_PublishesYesAndNo(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	testutil.AssertInputEnums(t, schemas, map[string][]string{"deployment_merge_requests.wip": {"yes", "no"}})
}

// TestActionSpecs_FiltersTheRouteDrops_AreRefused holds the action to refusing
// the four filters only GitLab's merge request lists declare. The deployment's
// route takes merge_requests_base_params alone, so Grape dropped each of them
// and the list came back unfiltered.
func TestActionSpecs_FiltersTheRouteDrops_AreRefused(t *testing.T) {
	spec := ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t)))[0]
	for param, value := range map[string]any{
		"approver_ids":          []any{float64(7)},
		"approved_by_ids":       []any{float64(7)},
		"approved_by_usernames": []any{"alice"},
		"non_archived":          false,
	} {
		t.Run(param, func(t *testing.T) {
			_, err := spec.Route.Handler(t.Context(), map[string]any{"project_id": "42", "deployment_id": 7, param: value})
			if err == nil || !strings.Contains(err.Error(), param) {
				t.Errorf("Handler() error = %v, want %s refused by name", err, param)
			}
		})
	}
}
