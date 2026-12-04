// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go covers what the package format specs publish beyond
// their routes: the numeric project ID the NuGet project actions offer as
// their example.
package packageformats

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestActionSpecs_NugetProjectID_OffersANumericExample holds every project
// NuGet action's project_id to a numeric example, which numericProject
// accepts, and every other action that takes a project_id to none: the type
// alone made find's example a path, which the NuGet routes refuse before any
// request.
func TestActionSpecs_NugetProjectID_OffersANumericExample(t *testing.T) {
	specs := ActionSpecs(testutil.NewTestClient(t, http.NotFoundHandler()))
	offered := 0
	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
			projectID, takesProject := properties[fieldProjectID].(map[string]any)
			examples, hasExamples := projectID["examples"]
			switch {
			case numericProjectActions[spec.Name]:
				if !reflect.DeepEqual(examples, []any{numericProjectExample}) {
					t.Errorf("project_id examples = %v, want [%d]", examples, numericProjectExample)
				}
			case takesProject && hasExamples:
				t.Errorf("project_id examples = %v, want none on an action that takes a path", examples)
			}
		})
		if numericProjectActions[spec.Name] {
			offered++
		}
	}
	if offered != len(numericProjectActions) {
		t.Errorf("%d specs offer the numeric example, want the %d declared", offered, len(numericProjectActions))
	}
}
