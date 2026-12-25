// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go holds the commit actions' schemas to the SHA each
// route reads: a full one where GitLab compares it as written, any revision
// elsewhere.
package commits

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestActionSpecs_ClosedInputs_OfferWhatTheCommitRoutesTake holds both names
// of the commit list to the methods its route takes and to offset, the earlier
// name of legacy, which the handler sends as legacy because GitLab answers it
// with 400, and to the two orders it lists commits in. The content of a file an
// action of a commit writes is one of the two encodings the create declares.
func TestActionSpecs_ClosedInputs_OfferWhatTheCommitRoutesTake(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(nil) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	testutil.AssertInputEnums(t, schemas, map[string][]string{
		"commit_list.pagination":  {"legacy", "keyset", "offset"},
		"file_history.pagination": {"legacy", "keyset", "offset"},
		"commit_list.order":       {"default", "topo"},
		"file_history.order":      {"default", "topo"},

		"commit_create.actions.encoding": {"text", "base64"},
	})
}

// TestActionSpecs_CommitStatusesSHA_IsTheOneHeldToAFullSHA verifies that
// repository.commit_statuses publishes its sha with
// toolutil.FullCommitSHAPattern: GitLab finds the commit by any revision and
// then lists the statuses whose pipeline sha equals the value as written, so
// a branch name or an abbreviated SHA lists none (issue 1272). Every other
// commit action resolves the revision to its commit and keeps no pattern,
// so the branch names and short SHAs it takes still pass.
func TestActionSpecs_CommitStatusesSHA_IsTheOneHeldToAFullSHA(t *testing.T) {
	for _, spec := range ActionSpecs(nil) {
		t.Run(spec.Name, func(t *testing.T) {
			properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
			sha, _ := properties["sha"].(map[string]any)
			var want any
			if spec.Name == "commit_statuses" {
				want = toolutil.FullCommitSHAPattern
			}
			if got := sha["pattern"]; got != want {
				t.Errorf("%s sha pattern = %v, want %v", spec.Name, got, want)
			}
		})
	}
	if got := commitSpecsByTool(t, ActionSpecs(nil))["gitlab_commit_statuses"].ParameterGuidance["sha"].ExampleBinding; got != `params.sha:"5957a570eee0ac4580ec027fb874ad7514d1e576"` {
		t.Errorf("commit_statuses sha guidance binds %s, want a full SHA", got)
	}
}
