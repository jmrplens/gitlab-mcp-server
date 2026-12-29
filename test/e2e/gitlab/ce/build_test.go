// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// build_test.go covers what the build decides on an instance with no license:
// the actions and the params of GitLab's Enterprise Edition code that no
// license guards, which Community Edition does not have (ADR-0028). Community
// Edition ignores such a param rather than refuse it, so a session that sent
// one would hand back a wrong answer as if it were filtered.

package ce

import (
	"maps"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The actions the scenarios here call: a listing that takes the approved_by
// filters, and an action only an Enterprise Edition build has.
const (
	actionMergeRequestList      harness.ActionID = "merge_request.list"
	actionReleaseEvidenceCreate harness.ActionID = "release.evidence_create"
)

// needsEnterpriseBuild and thisIsCommunity are the two halves of every refusal
// the build decides: what the action or the param needs, and what this
// instance is.
const (
	needsEnterpriseBuild = "needs GitLab Enterprise Edition"
	thisIsCommunity      = "this GitLab is Community Edition"
)

// wayOutOfTheTier is what the refusal of a paid param says about the instance:
// that Community Edition takes no license, where no setting can help, and on an
// Enterprise Edition image the setting the operator corrects a tier with.
func wayOutOfTheTier(e *harness.Env) string {
	if e.Runtime().Build == edition.BuildCommunity {
		return thisIsCommunity + ", which takes no license"
	}
	return "GITLAB_MCP_TIER"
}

// assertNamesTheBuild holds the answer to a withheld action to the reason, on
// the two surfaces that give one: the individual surface never registered the
// tool, and the SDK answers it as unknown.
func assertNamesTheBuild(e *harness.Env, surface harness.Surface, id harness.ActionID, said string) {
	e.T.Helper()
	if surface == harness.SurfaceIndividual {
		return
	}
	if !strings.Contains(said, needsEnterpriseBuild) || !strings.Contains(said, thisIsCommunity) {
		e.T.Errorf("%s was withheld with %q, want the answer to say it %s and that %s", id, said, needsEnterpriseBuild, thisIsCommunity)
	}
}

// TestBuild_EnterpriseOnlyAction_IsWithheldOnCommunityEdition asks for a
// release's evidence on every surface. Community Edition withholds the action
// and says why. An Enterprise Edition image without a license serves it, and
// GitLab answers the tag of a project that has no release with its own refusal,
// which is what shows the call reached it.
func TestBuild_EnterpriseOnlyAction_IsWithheldOnCommunityEdition(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("buildaction"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		params := map[string]any{"project_id": project.IDParam(), "tag_name": "v0.0.0-none"}
		if e.Runtime().Build == edition.BuildCommunity {
			assertNamesTheBuild(e, surface, actionReleaseEvidenceCreate, harness.Withheld(s, actionReleaseEvidenceCreate, params))
			return
		}
		harness.Refused(s, actionReleaseEvidenceCreate, params, harness.FailureNotFound)
	})
}

// TestBuild_ApprovedByFilters_AreRefusedOrApplied lists a project's merge
// requests by who approved them, on every surface, with one open request
// nobody approved. An Enterprise Edition image applies the filter with or
// without a license, so approved by anyone finds none and approved by nobody
// finds the request. Community Edition would list the request under either, so
// its session refuses the param and names the build, and lists the request
// without it.
func TestBuild_ApprovedByFilters_AreRefusedOrApplied(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		project := fixture.NewProject(e, fixture.WithNamePrefix("approvedby"))
		fixture.NewBranch(e, project, "unapproved")
		fixture.CommitFile(e, project, "unapproved", "unapproved.txt", "nobody approved this\n", "docs: add a file to review")
		fixture.NewMergeRequest(e, project, "unapproved", project.DefaultBranch, "docs: nobody approved this")
		return project
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		listed := func(filter map[string]any) int {
			params := map[string]any{"project_id": project.IDParam(), "state": "opened"}
			maps.Copy(params, filter)
			return len(harness.Do[mergerequests.ListOutput](s, actionMergeRequestList, params).MergeRequests)
		}
		if got := listed(nil); got != 1 {
			e.T.Fatalf("%s lists %d open merge request(s), want the one the fixture opened", actionMergeRequestList, got)
		}

		for _, param := range []string{"approved_by_ids", "approved_by_usernames"} {
			e.Run(param, func(e *harness.Env) {
				anyone, nobody := map[string]any{param: []string{"Any"}}, map[string]any{param: []string{"None"}}
				if e.Runtime().Build == edition.BuildCommunity {
					said := harness.ExpectToolError(s, actionMergeRequestList,
						map[string]any{"project_id": project.IDParam(), param: []string{"Any"}}, needsEnterpriseBuild)
					if !strings.Contains(said, param) || !strings.Contains(said, thisIsCommunity) {
						e.T.Errorf("%s was refused with %q, want the param named and that %s", param, said, thisIsCommunity)
					}
					return
				}
				if got := listed(anyone); got != 0 {
					e.T.Errorf("%s=Any lists %d merge request(s), want none: nobody approved the one there is", param, got)
				}
				if got := listed(nobody); got != 1 {
					e.T.Errorf("%s=None lists %d merge request(s), want the one nobody approved", param, got)
				}
			})
		}
	})
}
