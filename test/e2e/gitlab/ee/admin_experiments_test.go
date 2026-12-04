// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// admin_experiments_test.go covers the experiments API of governance (issue
// 1952), which only an Enterprise Edition instance mounts
// (ee/lib/api/experiments.rb) and which answers GitLab team members only, so
// what a Docker instance shows is its refusal.

package ee

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The experiment and the cache key the scenario names. No experiment by
// either name needs to exist: GitLab refuses the caller before it reads the
// name.
const (
	experimentName    = "e2e_experiment"
	experimentVariant = "control"
)

// TestAdminExperiments_AnswerGitLabTeamMembersOnly holds the list, the read,
// the forced assignment and the clearing of an experiment assignment and the
// clearing of an experiment's cache to the 403 GitLab answers anyone who is
// not a GitLab team member with, on every surface.
//
// The body of that 403 is the plain forbidden of any refused route, but only
// an instance that mounts the route answers it: a Community Edition instance
// answers the same requests with its catch-all 404, so the 403 proves each
// request reached the experiments API. The refusal is also held to the hint
// that names who the API answers.
func TestAdminExperiments_AnswerGitLabTeamMembersOnly(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium), harness.NeedAdmin))
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		named := map[string]any{"experiment_name": experimentName}
		assertTeamMembersOnly(e, s, actionAdminExperimentList, nil)
		assertTeamMembersOnly(e, s, actionAdminExperimentAssignmentGet, named)
		assertTeamMembersOnly(e, s, actionAdminExperimentAssignmentCreate, withParams(named, map[string]any{"variant": experimentVariant}))
		assertTeamMembersOnly(e, s, actionAdminExperimentAssignmentDelete, named)
		assertTeamMembersOnly(e, s, actionAdminExperimentCacheDelete, map[string]any{"name": experimentName})
	})
}

// assertTeamMembersOnly holds one call to the 403 GitLab answers the
// experiments API with, and to the hint that names GitLab team members.
func assertTeamMembersOnly(e *harness.Env, s *harness.Session, id harness.ActionID, params map[string]any) {
	e.T.Helper()
	refusal := harness.Refused(s, id, params, harness.FailureForbidden)
	if !strings.Contains(refusal, "GitLab team members") {
		e.T.Errorf("%s was refused with %q, want the refusal that names GitLab team members", id, firstLine(refusal))
	}
}
