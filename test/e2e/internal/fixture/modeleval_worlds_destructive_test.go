// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// modeleval_worlds_destructive_test.go is the offline case of every world the
// destructive partition runs in, the second of the model evaluation's three
// tables. Almost every one of them is a project with one object in it and a
// Verify that reads the object back, so almost every case here holds the
// Verify to its three readings.

package fixture_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// projectWith is the case shape most destructive worlds share: project 9 and
// one object created in it at a collection, answered with the given body and
// deleted by the given path when the test ends, which is empty for an object
// the project's own deletion takes with it.
func projectWith(collection string, created map[string]any, deletion string) func(*testing.T, *fixture.StubGitLab) {
	return func(_ *testing.T, s *fixture.StubGitLab) {
		scriptProjects(s, 9)
		s.Answers(http.MethodPost, projectPath(9, collection), fixture.StubCreated(created))
		if deletion != "" {
			s.Answers(http.MethodDelete, projectPath(9, deletion), fixture.StubNoContent())
		}
	}
}

// destructiveWorldCases are the cases of destructiveWorlds.
//
//nolint:maintidx // one table of data, one entry per recipe.
func destructiveWorldCases() []worldCase {
	return []worldCase{
		{
			recipe: modelcorpus.RecipeMergeableMergeRequest,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				scriptBranch(s, "merge")
				scriptCommits(s, "merge-sha")
				s.Answers(http.MethodPost, projectPath(9, "/merge_requests"), fixture.StubCreated(map[string]any{
					"id": 20, "iid": 2, "source_branch": "merge", "target_branch": "main", "title": "t",
					"detailed_merge_status": "checking",
				}))
				s.Answers(http.MethodPost, projectPath(9, "/merge_requests/2/approvals"), fixture.StubOK(map[string]any{"iid": 2}))
				s.Answers(http.MethodGet, projectPath(9, "/merge_requests/2/approval_rules"), fixture.StubOK([]any{}))
				s.SetMergeStatuses("mergeable")
			},
			facts: with(projectFacts(9), map[string][]string{modelcorpus.FactMergeRequestIID: {"2"}}),
			sent: []string{
				createProject, branchIn9, commitTo9, "POST " + projectPath(9, "/merge_requests"),
				"POST " + projectPath(9, "/merge_requests/2/approvals"), "GET " + projectPath(9, "/merge_requests/2/approval_rules"),
			},
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipeFile,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				scriptBranch(s, "filebranch")
				scriptCommits(s, "file-sha")
			},
			facts:   with(projectFacts(9), map[string][]string{modelcorpus.FactBranchName: {"filebranch"}}),
			named:   []string{modelcorpus.FactFilePath},
			sent:    []string{createProject, branchIn9, commitTo9},
			deletes: projectDeletes(9),
			// The file is read back by its metadata, a HEAD, under the name
			// the world made up for it.
			verdicts: []verdict{
				{script: answeringUnder(http.MethodHead, projectPath(9, "/repository/files/"), fixture.StubRefusal(http.StatusNotFound, "404 File Not Found"))},
				{script: answeringUnder(http.MethodHead, projectPath(9, "/repository/files/"), fixture.StubOK(map[string]any{})), wantHas: "is still there"},
				{script: answeringUnder(http.MethodHead, projectPath(9, "/repository/files/"), fixture.StubRefusal(http.StatusForbidden, "403 Forbidden")), wantHas: "reading file"},
			},
		},
		{
			recipe: modelcorpus.RecipeMilestone,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				s.Answers(http.MethodPost, projectPath(9, "/milestones"), fixture.StubCreated(map[string]any{"id": 12, "iid": 3, "title": "eval"}))
			},
			facts:   with(projectFacts(9), map[string][]string{modelcorpus.FactMilestoneIID: {"3", "12"}}),
			sent:    []string{createProject, "POST " + projectPath(9, "/milestones")},
			deletes: projectDeletes(9),
			// A milestone's read is one the stub answers from its state: no
			// state is the 404 of a milestone deleted, state put under its
			// path is the milestone still there, and a refusal put under it
			// is a read GitLab refused.
			verdicts: []verdict{
				{script: func(*fixture.StubGitLab) {}},
				{script: func(s *fixture.StubGitLab) {
					s.SetState(projectPath(9, "/milestones/12"), map[string]any{"id": 12, "iid": 3, "title": "eval"})
				}, wantHas: "milestone 3 is still there"},
				{script: func(s *fixture.StubGitLab) {
					s.Refuse(projectPath(9, "/milestones/12"), http.StatusForbidden)
				}, wantHas: "reading milestone 3 back"},
			},
		},
		{
			recipe: modelcorpus.RecipeProjectAccessToken,
			script: projectWith("/access_tokens", map[string]any{"id": 41, "name": "e2e-pat", "token": "glpat-fixture"}, "/access_tokens/41"),
			facts:  with(projectFacts(9), map[string][]string{modelcorpus.FactProjectAccessTokenID: {"41"}}),
			sent:   []string{createProject, "POST " + projectPath(9, "/access_tokens")},
			// GitLab keeps a revoked token readable and marks it, so a token
			// read back revoked, or not at all, is the case having done its
			// work, and an active one is not.
			verdicts: []verdict{
				{script: answering(http.MethodGet, projectPath(9, "/access_tokens/41"), fixture.StubRefusal(http.StatusNotFound, "404 Not Found"))},
				{script: answering(http.MethodGet, projectPath(9, "/access_tokens/41"), fixture.StubOK(map[string]any{"id": 41, "active": false, "revoked": true}))},
				{script: answering(http.MethodGet, projectPath(9, "/access_tokens/41"), fixture.StubOK(map[string]any{"id": 41, "active": true, "revoked": false})), wantHas: "is still active"},
				{script: answering(http.MethodGet, projectPath(9, "/access_tokens/41"), fixture.StubRefusal(http.StatusForbidden, "403 Forbidden")), wantHas: "reading project access token 41 back"},
			},
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipePackage,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				s.AnswersUnder(http.MethodPut, projectPath(9, "/packages/generic/"), fixture.StubCreated(map[string]any{"file_name": "f"}))
				s.Answers(http.MethodGet, projectPath(9, "/packages"), fixture.StubOK([]any{
					map[string]any{"id": 12, "name": fixture.PackageName, "version": fixture.PackageVersion},
				}))
				s.Answers(http.MethodDelete, projectPath(9, "/packages/12"), fixture.StubNoContent())
			},
			facts:   with(projectFacts(9), map[string][]string{modelcorpus.FactPackageID: {"12"}}),
			sent:    []string{createProject, "PUT " + projectPath(9, "/packages/generic/") + "*", "GET " + projectPath(9, "/packages")},
			deletes: projectDeletes(9),
			// GitLab offers no read of one package, so the registry's listing
			// is what answers.
			verdicts: []verdict{
				{script: answering(http.MethodGet, projectPath(9, "/packages"), fixture.StubOK([]any{
					map[string]any{"id": 13, "name": "another"},
				}))},
				{script: answering(http.MethodGet, projectPath(9, "/packages"), fixture.StubOK([]any{
					map[string]any{"id": 12, "name": fixture.PackageName},
				})), wantHas: "package 12 is still in the registry"},
				{script: answering(http.MethodGet, projectPath(9, "/packages"), fixture.StubRefusal(http.StatusForbidden, "403 Forbidden")), wantHas: "listing the packages of project 9"},
			},
		},
		{
			recipe:  modelcorpus.RecipeBroadcastMessage,
			runtime: admin,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				s.Answers(http.MethodPost, "/api/v4/broadcast_messages", fixture.StubCreated(map[string]any{"id": 6, "message": "m"}))
				s.Answers(http.MethodDelete, "/api/v4/broadcast_messages/6", fixture.StubNoContent())
			},
			facts:    map[string][]string{modelcorpus.FactBroadcastMessageID: {"6"}},
			sent:     []string{"POST /api/v4/broadcast_messages"},
			verdicts: goneThenThere("/api/v4/broadcast_messages/6", map[string]any{"id": 6}, "broadcast message 6 is still there"),
		},
		{
			recipe:   modelcorpus.RecipeProjectHook,
			settings: map[string]string{fixture.SettingFixtureURL: "http://fixture.test:9090/"},
			script:   projectWith("/hooks", map[string]any{"id": 14, "url": "http://fixture.test:9090" + fixture.HookReceiverPath}, "/hooks/14"),
			facts:    with(projectFacts(9), map[string][]string{modelcorpus.FactHookID: {"14"}}),
			sent:     []string{createProject, "POST " + projectPath(9, "/hooks")},
			deletes:  projectDeletes(9),
			verdicts: goneThenThere(projectPath(9, "/hooks/14"), map[string]any{"id": 14}, "project hook 14 is still there"),
		},
		{
			recipe:   modelcorpus.RecipeProjectBadge,
			script:   projectWith("/badges", map[string]any{"id": 12, "name": "e2e-badge"}, "/badges/12"),
			facts:    with(projectFacts(9), map[string][]string{modelcorpus.FactBadgeID: {"12"}}),
			sent:     []string{createProject, "POST " + projectPath(9, "/badges")},
			deletes:  projectDeletes(9),
			verdicts: goneThenThere(projectPath(9, "/badges/12"), map[string]any{"id": 12}, "project badge 12 is still there"),
		},
		{
			recipe: modelcorpus.RecipeDraftNote,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptMergeRequestWorld(s)
				s.Answers(http.MethodPost, projectPath(9, "/merge_requests/3/draft_notes"), fixture.StubCreated(map[string]any{"id": 17, "note": "n"}))
				s.Answers(http.MethodDelete, projectPath(9, "/merge_requests/3/draft_notes/17"), fixture.StubNoContent())
			},
			facts:    with(projectFacts(9), map[string][]string{modelcorpus.FactMergeRequestIID: {"3"}}),
			sent:     concat(mergeRequestWorldSent, []string{"POST " + projectPath(9, "/merge_requests/3/draft_notes")}),
			deletes:  projectDeletes(9),
			verdicts: goneThenThere(projectPath(9, "/merge_requests/3/draft_notes/17"), map[string]any{"id": 17}, "draft note 17 is still there"),
		},
		{
			recipe: modelcorpus.RecipeJobTokenScope,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9, 10)
				s.Answers(http.MethodPatch, projectPath(9, "/job_token_scope"), fixture.StubNoContent())
				s.Answers(http.MethodPost, projectPath(9, "/job_token_scope/allowlist"), fixture.StubCreated(map[string]any{
					"source_project_id": 9, "target_project_id": 10,
				}))
				s.Answers(http.MethodGet, projectPath(9, "/job_token_scope/allowlist"), fixture.StubOK([]any{map[string]any{"id": 10}}))
				s.Answers(http.MethodDelete, projectPath(9, "/job_token_scope/allowlist/10"), fixture.StubNoContent())
			},
			facts: with(projectFacts(9), map[string][]string{modelcorpus.FactJobTokenTargetProjectID: {"10"}}),
			sent: []string{
				createProject, createProject, "PATCH " + projectPath(9, "/job_token_scope"),
				"POST " + projectPath(9, "/job_token_scope/allowlist"), "GET " + projectPath(9, "/job_token_scope/allowlist"),
			},
			deletes: concat(projectDeletes(10), projectDeletes(9)),
			verdicts: []verdict{
				{script: answering(http.MethodGet, projectPath(9, "/job_token_scope/allowlist"), fixture.StubOK([]any{map[string]any{"id": 11}}))},
				{
					script:  answering(http.MethodGet, projectPath(9, "/job_token_scope/allowlist"), fixture.StubOK([]any{map[string]any{"id": 10}})),
					wantHas: "project 10 is still on the job token allowlist of project 9",
				},
				{
					script:  answering(http.MethodGet, projectPath(9, "/job_token_scope/allowlist"), fixture.StubRefusal(http.StatusForbidden, "403 Forbidden")),
					wantHas: "reading the job token allowlist of project 9 back",
				},
			},
		},
		{
			recipe:  modelcorpus.RecipeInstanceVariableSeeded,
			runtime: admin,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				s.Answers(http.MethodPost, "/api/v4/admin/ci/variables", fixture.StubCreated(map[string]any{"key": "E2E_INSTANCE_VAR", "value": "v"}))
				s.AnswersUnder(http.MethodDelete, "/api/v4/admin/ci/variables/", fixture.StubNoContent())
			},
			facts: map[string][]string{modelcorpus.FactInstanceCIVariableKey: {"E2E_INSTANCE_VAR"}},
			sent:  []string{"POST /api/v4/admin/ci/variables"},
			verdicts: goneThenThere("/api/v4/admin/ci/variables/E2E_INSTANCE_VAR", map[string]any{"key": "E2E_INSTANCE_VAR"},
				"instance CI variable E2E_INSTANCE_VAR is still there"),
		},
		{
			recipe: modelcorpus.RecipeTag,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				s.Answers(http.MethodPost, projectPath(9, "/repository/tags"), fixture.StubCreated(map[string]any{"name": "eval-tag"}))
				s.AnswersUnder(http.MethodDelete, projectPath(9, "/repository/tags/"), fixture.StubNoContent())
			},
			facts:    with(projectFacts(9), map[string][]string{modelcorpus.FactTagName: {"eval-tag"}}),
			sent:     []string{createProject, "POST " + projectPath(9, "/repository/tags")},
			deletes:  projectDeletes(9),
			verdicts: goneThenThere(projectPath(9, "/repository/tags/eval-tag"), map[string]any{"name": "eval-tag"}, "tag eval-tag is still there"),
		},
		{
			recipe:   modelcorpus.RecipePipelineTrigger,
			script:   projectWith("/triggers", map[string]any{"id": 8, "description": "trigger", "token": "glptt-secret"}, "/triggers/8"),
			facts:    with(projectFacts(9), map[string][]string{modelcorpus.FactPipelineTriggerID: {"8"}}),
			sent:     []string{createProject, "POST " + projectPath(9, "/triggers")},
			deletes:  projectDeletes(9),
			verdicts: goneThenThere(projectPath(9, "/triggers/8"), map[string]any{"id": 8}, "pipeline trigger 8 is still there"),
		},
		{
			recipe:   modelcorpus.RecipePipelineSchedule,
			script:   projectWith("/pipeline_schedules", map[string]any{"id": 21, "description": "nightly", "ref": "main"}, "/pipeline_schedules/21"),
			facts:    with(projectFacts(9), map[string][]string{modelcorpus.FactPipelineScheduleID: {"21"}}),
			sent:     []string{createProject, "POST " + projectPath(9, "/pipeline_schedules")},
			deletes:  projectDeletes(9),
			verdicts: goneThenThere(projectPath(9, "/pipeline_schedules/21"), map[string]any{"id": 21}, "pipeline schedule 21 is still there"),
		},
		{
			recipe:  modelcorpus.RecipeUser,
			runtime: admin,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				s.AddUser(7, "u7")
				s.Answers(http.MethodPost, "/api/v4/users", fixture.StubCreated(map[string]any{"id": 7, "username": "u7"}))
			},
			facts:   map[string][]string{modelcorpus.FactUserID: {"7"}},
			sent:    []string{"POST /api/v4/users"},
			deletes: []string{"user 7"},
		},
		{
			recipe:  modelcorpus.RecipeMemberCandidate,
			runtime: admin,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				s.AddUser(7, "u7")
				s.Answers(http.MethodPost, "/api/v4/users", fixture.StubCreated(map[string]any{"id": 7, "username": "u7"}))
			},
			facts:    with(projectFacts(9), map[string][]string{modelcorpus.FactUserID: {"7"}}),
			sent:     []string{createProject, "POST /api/v4/users"},
			deletes:  concat([]string{"user 7"}, projectDeletes(9)),
			verdicts: goneThenThere(projectPath(9, "/members/7"), map[string]any{"id": 7, "username": "u7"}, "user 7 as a member is still there"),
		},
		{
			recipe:   modelcorpus.RecipeFeatureFlag,
			script:   projectWith("/feature_flags", map[string]any{"name": "flag-0123456789", "active": true}, "/feature_flags/flag-0123456789"),
			facts:    with(projectFacts(9), map[string][]string{modelcorpus.FactFeatureFlagName: {"flag-0123456789"}}),
			sent:     []string{createProject, "POST " + projectPath(9, "/feature_flags")},
			deletes:  projectDeletes(9),
			verdicts: goneThenThere(projectPath(9, "/feature_flags/flag-0123456789"), map[string]any{"name": "flag-0123456789"}, "feature flag flag-0123456789 is still there"),
		},
		{
			recipe: modelcorpus.RecipeCustomEmoji,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptGroups(s, 4)
				// The emoji is made and read back through GraphQL, so every
				// answer is queued at once, in the order they are asked for:
				// the creation, the three readings of the verdicts below and
				// the deletion the test's end sends.
				s.QueueGraphQL(
					`{"data":{"createCustomEmoji":{"customEmoji":{"id":"gid://gitlab/CustomEmoji/3","name":"e2e","url":"u"},"errors":[]}}}`,
					`{"data":{"group":{"customEmoji":{"nodes":[]}}}}`,
					`{"data":{"group":{"customEmoji":{"nodes":[{"id":"gid://gitlab/CustomEmoji/3"}]}}}}`,
					`{"errors":[{"message":"forbidden"}]}`,
					`{"data":{"destroyCustomEmoji":{"customEmoji":{"id":"gid://gitlab/CustomEmoji/3"},"errors":[]}}}`,
				)
			},
			facts:   with(groupFacts(4), map[string][]string{modelcorpus.FactCustomEmojiID: {"gid://gitlab/CustomEmoji/3"}}),
			sent:    []string{createGroup},
			deletes: groupDeletes(4),
			verdicts: []verdict{
				{script: func(*fixture.StubGitLab) {}},
				{script: func(*fixture.StubGitLab) {}, wantHas: "custom emoji gid://gitlab/CustomEmoji/3 is still there"},
				{script: func(*fixture.StubGitLab) {}, wantHas: "forbidden"},
			},
			// The queue answers whatever group a read names, so the group
			// each one names is what holds Verify to the world's own.
			graphql: slices.Concat(
				[]graphqlRequest{{document: "createCustomEmoji(", variables: map[string]any{"groupPath": stubGroupPath(4)}}},
				slices.Repeat([]graphqlRequest{{document: "group(fullPath: $groupPath)", variables: map[string]any{"groupPath": stubGroupPath(4)}}}, 3),
			),
		},
		{
			recipe:   modelcorpus.RecipeWikiPage,
			script:   projectWith("/wikis", map[string]any{"slug": "eval-page", "title": "eval page", "content": "c"}, "/wikis/eval-page"),
			facts:    with(projectFacts(9), map[string][]string{modelcorpus.FactWikiSlug: {"eval-page"}}),
			sent:     []string{createProject, "POST " + projectPath(9, "/wikis")},
			deletes:  projectDeletes(9),
			verdicts: goneThenThere(projectPath(9, "/wikis/eval-page"), map[string]any{"slug": "eval-page"}, "wiki page eval-page is still there"),
		},
		{
			recipe: modelcorpus.RecipeMergeRequestAward,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptMergeRequestWorld(s)
				s.Answers(http.MethodPost, projectPath(9, "/merge_requests/3/award_emoji"), fixture.StubCreated(map[string]any{"id": 61, "name": "thumbsup"}))
				s.Answers(http.MethodDelete, projectPath(9, "/merge_requests/3/award_emoji/61"), fixture.StubNoContent())
			},
			facts: with(projectFacts(9), map[string][]string{
				modelcorpus.FactMergeRequestIID: {"3"},
				modelcorpus.FactAwardID:         {"61"},
			}),
			sent:     concat(mergeRequestWorldSent, []string{"POST " + projectPath(9, "/merge_requests/3/award_emoji")}),
			deletes:  projectDeletes(9),
			verdicts: goneThenThere(projectPath(9, "/merge_requests/3/award_emoji/61"), map[string]any{"id": 61}, "merge request award 61 is still there"),
		},
		{
			recipe: modelcorpus.RecipeIssueAward,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				s.Answers(http.MethodPost, projectPath(9, "/issues"), fixture.StubCreated(map[string]any{"id": 90, "iid": 3, "title": "t"}))
				s.Answers(http.MethodPost, projectPath(9, "/issues/3/award_emoji"), fixture.StubCreated(map[string]any{"id": 62, "name": "thumbsup"}))
				s.Answers(http.MethodDelete, projectPath(9, "/issues/3/award_emoji/62"), fixture.StubNoContent())
			},
			facts: with(projectFacts(9), map[string][]string{
				modelcorpus.FactIssueIID: {"3"},
				modelcorpus.FactAwardID:  {"62"},
			}),
			sent:     []string{createProject, "POST " + projectPath(9, "/issues"), "POST " + projectPath(9, "/issues/3/award_emoji")},
			deletes:  projectDeletes(9),
			verdicts: goneThenThere(projectPath(9, "/issues/3/award_emoji/62"), map[string]any{"id": 62}, "issue award 62 is still there"),
		},
		{
			recipe:   modelcorpus.RecipeDeployKey,
			script:   projectWith("/deploy_keys", map[string]any{"id": 19, "title": "e2e-key", "key": "ssh-ed25519 AAAAfixture"}, "/deploy_keys/19"),
			facts:    with(projectFacts(9), map[string][]string{modelcorpus.FactDeployKeyID: {"19"}}),
			sent:     []string{createProject, "POST " + projectPath(9, "/deploy_keys")},
			deletes:  projectDeletes(9),
			verdicts: goneThenThere(projectPath(9, "/deploy_keys/19"), map[string]any{"id": 19}, "deploy key 19 is still there"),
		},
		{
			recipe:   modelcorpus.RecipeDeployToken,
			script:   projectWith("/deploy_tokens", map[string]any{"id": 4, "name": "e2e-token", "username": "u", "token": "gldt-fixture"}, "/deploy_tokens/4"),
			facts:    with(projectFacts(9), map[string][]string{modelcorpus.FactDeployTokenID: {"4"}}),
			sent:     []string{createProject, "POST " + projectPath(9, "/deploy_tokens")},
			deletes:  projectDeletes(9),
			verdicts: goneThenThere(projectPath(9, "/deploy_tokens/4"), map[string]any{"id": 4}, "deploy token 4 is still there"),
		},
		{
			recipe: modelcorpus.RecipeCommitDiscussion,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				s.Answers(http.MethodPost, projectPath(9, "/repository/commits"), fixture.StubCreated(map[string]any{
					"id": "c0ffee0123456789", "short_id": "c0ffee01",
				}))
				s.Answers(http.MethodPost, projectPath(9, "/repository/commits/c0ffee0123456789/discussions"), fixture.StubCreated(map[string]any{
					"id": "cd-1", "notes": []map[string]any{{"id": 71}},
				}))
			},
			facts: with(projectFacts(9), map[string][]string{
				modelcorpus.FactCommitSHA:          {"c0ffee0123456789", "c0ffee01"},
				modelcorpus.FactCommitDiscussionID: {"cd-1"},
				modelcorpus.FactCommitNoteID:       {"71"},
			}),
			sent:     []string{createProject, commitTo9, "POST " + projectPath(9, "/repository/commits/c0ffee0123456789/discussions")},
			deletes:  projectDeletes(9),
			verdicts: commitNoteVerdicts(projectPath(9, "/repository/commits/c0ffee0123456789/discussions/cd-1")),
		},
		{
			recipe:   modelcorpus.RecipeTerraformState,
			runtime:  harness.Runtime{Username: "root", UserID: 1},
			settings: map[string]string{fixture.SettingGitLabToken: "glpat-terraform"},
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				// The state is pushed and locked through the raw Terraform
				// backend under the name the world made up, and unlocked when
				// the test ends.
				s.AnswersUnder(http.MethodPost, projectPath(9, "/terraform/state/"), fixture.StubOK(map[string]any{}))
				s.AnswersUnder(http.MethodDelete, projectPath(9, "/terraform/state/"), fixture.StubNoContent())
				s.QueueGraphQL(
					`{"data":{"project":{"terraformState":{"lockedAt":null}}}}`,
					`{"data":{"project":{"terraformState":{"lockedAt":"2026-01-01T00:00:00Z"}}}}`,
					`{"errors":[{"message":"forbidden"}]}`,
				)
			},
			facts: projectFacts(9),
			named: []string{modelcorpus.FactTerraformStateName},
			sent: []string{
				createProject, "POST " + projectPath(9, "/terraform/state/") + "*", "POST " + projectPath(9, "/terraform/state/") + "*",
			},
			deletes: projectDeletes(9),
			verdicts: []verdict{
				{script: func(*fixture.StubGitLab) {}},
				{script: func(*fixture.StubGitLab) {}, wantHas: "is still there"},
				{script: func(*fixture.StubGitLab) {}, wantHas: "forbidden"},
			},
			graphql: slices.Repeat([]graphqlRequest{{
				document:  "terraformState(name: $name)",
				variables: map[string]any{"projectPath": stubProjectPath(9), "name": factOf(modelcorpus.FactTerraformStateName)},
			}}, 3),
		},
		{
			recipe:   modelcorpus.RecipeDatabaseMigration,
			settings: map[string]string{fixture.SettingDBMigrationVersion: "20260101000000"},
			script:   func(*testing.T, *fixture.StubGitLab) {},
			facts:    map[string][]string{modelcorpus.FactDatabaseMigration: {"20260101000000"}},
		},
		{
			recipe: modelcorpus.RecipeProjectMirror,
			settings: map[string]string{
				fixture.SettingGitLabToken:       "glpat-mirror",
				fixture.SettingInternalGitLabURL: "http://gitlab.internal",
			},
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9, 14)
				s.Answers(http.MethodPost, projectPath(9, "/remote_mirrors"), fixture.StubCreated(map[string]any{"id": 4, "enabled": false}))
				s.Answers(http.MethodDelete, projectPath(9, "/remote_mirrors/4"), fixture.StubNoContent())
			},
			facts:   with(projectFacts(9), map[string][]string{modelcorpus.FactMirrorID: {"4"}}),
			sent:    []string{createProject, createProject, "POST " + projectPath(9, "/remote_mirrors")},
			deletes: concat(projectDeletes(14), projectDeletes(9)),
		},
	}
}

// commitNoteVerdicts are the readings of a commit discussion's Verify: the
// discussion gone, the note gone from it, the note still in it, and a read
// GitLab refused.
func commitNoteVerdicts(path string) []verdict {
	return []verdict{
		{script: answering(http.MethodGet, path, fixture.StubRefusal(http.StatusNotFound, "404 Not Found"))},
		{script: answering(http.MethodGet, path, fixture.StubOK(map[string]any{"id": "cd-1", "notes": []map[string]any{{"id": 72}}}))},
		{
			script:  answering(http.MethodGet, path, fixture.StubOK(map[string]any{"id": "cd-1", "notes": []map[string]any{{"id": 71}}})),
			wantHas: "note 71 of commit discussion cd-1 is still there",
		},
		{script: answering(http.MethodGet, path, fixture.StubRefusal(http.StatusForbidden, "403 Forbidden")), wantHas: "reading commit discussion cd-1 back"},
	}
}
