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
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/settings"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The actions the scenarios here call: a listing that takes the approved_by
// filters, an action only an Enterprise Edition build has, and the two that
// read and write the settings of the instance.
const (
	actionAdminSettingsGet      harness.ActionID = "admin.settings_get"
	actionAdminSettingsUpdate   harness.ActionID = "admin.settings_update"
	actionGroupGet              harness.ActionID = "group.get"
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

// TestBuild_KeysOnlyEnterpriseEditionSends_AreNotStated reads a group and a
// protected branch on every surface. GitLab's Enterprise Edition code adds keys
// to both whatever the license, and an answer on Community Edition, whose
// GitLab sends none of them, must not state false for one. An Enterprise Edition
// image sends them, and its answer carries them.
func TestBuild_KeysOnlyEnterpriseEditionSends_AreNotStated(t *testing.T) {
	e := harness.New(t)

	type subject struct {
		group   fixture.Group
		project fixture.Project
	}
	// The rule is one of its own: whether GitLab protects the default branch of
	// a new project is a setting of the instance, and the Docker stacks turn it
	// off.
	const protected = "buildkeys-release"
	harness.SurfacesWith(e, func(e *harness.Env) subject {
		on := subject{
			group:   fixture.NewGroup(e, fixture.WithGroupNamePrefix("buildkeys")),
			project: fixture.NewProject(e, fixture.WithNamePrefix("buildkeys")),
		}
		rule := &gl.ProtectRepositoryBranchesOptions{Name: new(protected)}
		if _, _, err := e.Client().GL().ProtectedBranches.ProtectRepositoryBranches(on.project.ID, rule, gl.WithContext(e.Ctx)); err != nil {
			e.T.Fatalf("protecting %s of project %d: %v", protected, on.project.ID, err)
		}
		return on
	}, func(e *harness.Env, surface harness.Surface, on subject) {
		s := e.On(surface)
		sends := e.Runtime().Build != edition.BuildCommunity
		for _, tc := range []struct {
			id     harness.ActionID
			params map[string]any
			keys   []string
		}{
			{actionGroupGet, map[string]any{"group_id": on.group.IDParam()}, []string{"membership_lock", "prevent_forking_outside_group"}},
			{
				actionBranchGetProtected,
				map[string]any{"project_id": on.project.IDParam(), "branch_name": protected},
				[]string{"code_owner_approval_required", "inherited"},
			},
		} {
			e.Run(string(tc.id), func(e *harness.Env) {
				answer := harness.Do[map[string]json.RawMessage](s, tc.id, tc.params)
				for _, key := range tc.keys {
					if value, stated := answer[key]; stated != sends {
						e.T.Errorf("%s states %s = %t (%s), want %t on this build", tc.id, key, stated, value, sends)
					}
				}
			})
		}
	})
}

// TestBuild_InstanceSettings_AreRefusedOrSaved writes two settings only GitLab's
// Enterprise Edition code declares, on every surface. GitLab answers 200 to one
// it does not save, so each is refused before it is sent where it would not be:
// the one that needs the build alone on Community Edition, and the one a
// license gates on both. An Enterprise Edition image saves the first, which is
// sent the value it already holds, so the run leaves the instance as it was.
func TestBuild_InstanceSettings_AreRefusedOrSaved(t *testing.T) {
	const ofTheBuild, ofALicense = "elasticsearch_max_bulk_concurrency", "npm_package_requests_forwarding"
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		patch := func(name string, value any) map[string]any {
			return map[string]any{"settings": map[string]any{name: value}}
		}
		said := harness.ExpectToolError(s, actionAdminSettingsUpdate, patch(ofALicense, true), "needs GitLab Premium or Ultimate")
		if !strings.Contains(said, ofALicense) {
			e.T.Errorf("%s was refused with %q, want the setting named", ofALicense, said)
		}

		if e.Runtime().Build == edition.BuildCommunity {
			said = harness.ExpectToolError(s, actionAdminSettingsUpdate, patch(ofTheBuild, 10), needsEnterpriseBuild)
			if !strings.Contains(said, ofTheBuild) || !strings.Contains(said, thisIsCommunity) {
				e.T.Errorf("%s was refused with %q, want the setting named and that %s", ofTheBuild, said, thisIsCommunity)
			}
			return
		}
		held := harness.Do[settings.GetOutput](s, actionAdminSettingsGet, map[string]any{"names": []string{ofTheBuild}}).Settings[ofTheBuild]
		if held == nil {
			e.T.Fatalf("settings_get answered no %s, want an Enterprise Edition instance to have one", ofTheBuild)
		}
		updated := harness.Do[settings.UpdateOutput](s, actionAdminSettingsUpdate, patch(ofTheBuild, held))
		if got := updated.Settings[ofTheBuild]; got != held || len(updated.Unconfirmed) != 0 {
			e.T.Errorf("settings_update answered %s %v with %v unconfirmed, want %v confirmed", ofTheBuild, got, updated.Unconfirmed, held)
		}
		assertSizeLimitSentInMegabytes(e, s)
	})
}

// assertSizeLimitSentInMegabytes writes the size limit of a repository, which
// GitLab takes in megabytes and answers in bytes, and puts back the one the
// instance had: the update confirms it, where it compared the two numbers and
// said the setting was not saved. The cleanup puts it back too, since an update
// that fails ends the test before the second write, on an instance the limit is
// everybody's.
func assertSizeLimitSentInMegabytes(e *harness.Env, s *harness.Session) {
	e.T.Helper()
	const name, megabyte = "repository_size_limit", 1024 * 1024
	held, _ := harness.Do[settings.GetOutput](s, actionAdminSettingsGet, map[string]any{"names": []string{name}}).Settings[name].(float64)
	e.Defer("instance setting "+name, func(ctx context.Context) error {
		_, err := harness.Undo[settings.UpdateOutput](ctx, s, actionAdminSettingsUpdate,
			map[string]any{"settings": map[string]any{name: held / megabyte}})
		return err
	})
	// sequential: the second write puts back what the first replaced
	for _, sent := range []float64{4096, held / megabyte} {
		updated := harness.Do[settings.UpdateOutput](s, actionAdminSettingsUpdate, map[string]any{"settings": map[string]any{name: sent}})
		if got := updated.Settings[name]; got != sent*megabyte || len(updated.Unconfirmed) != 0 {
			e.T.Errorf("settings_update answered %s %v with %v unconfirmed after %v megabytes, want %v confirmed", name, got, updated.Unconfirmed, sent, sent*megabyte)
		}
	}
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
