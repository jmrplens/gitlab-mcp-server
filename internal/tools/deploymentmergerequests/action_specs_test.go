// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package deploymentmergerequests

import (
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
