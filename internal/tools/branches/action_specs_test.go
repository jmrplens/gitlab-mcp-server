// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go holds the input schemas of the branch actions to the
// values GitLab takes.
package branches

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestActionSpecs_PermissionLevels_PublishWhatGitLabTakes holds the role an
// entry of a protected branch's three lists may name to the levels GitLab
// declares for each: No access closes a push or a merge to everyone, and
// nobody unprotects at it.
func TestActionSpecs_PermissionLevels_PublishWhatGitLabTakes(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	access, unprotect := []string{"0", "30", "40", "60"}, []string{"30", "40", "60"}
	testutil.AssertInputEnums(t, schemas, map[string][]string{
		"protect.allowed_to_push.access_level":               access,
		"protect.allowed_to_merge.access_level":              access,
		"protect.allowed_to_unprotect.access_level":          unprotect,
		"update_protected.allowed_to_push.access_level":      access,
		"update_protected.allowed_to_merge.access_level":     access,
		"update_protected.allowed_to_unprotect.access_level": unprotect,
		"update_protected.unprotect_access_level":            unprotect,
	})
}
