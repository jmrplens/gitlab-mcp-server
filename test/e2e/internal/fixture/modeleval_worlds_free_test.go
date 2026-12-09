// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// modeleval_worlds_free_test.go is the offline case of every world the Free
// corpus runs in, the first of the model evaluation's three tables.

package fixture_test

import (
	"net/http"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
)

// The requests the free worlds share.
var (
	commitTo9   = "POST " + projectPath(9, "/repository/commits")
	branchIn9   = "POST " + projectPath(9, "/repository/branches")
	pipelineIn9 = "POST " + projectPath(9, "/pipeline")
)

// scriptCommits answers every commit to project 9 with the commit sha.
func scriptCommits(s *fixture.StubGitLab, sha string) {
	s.Answers(http.MethodPost, projectPath(9, "/repository/commits"), fixture.StubCreated(map[string]any{"id": sha, "short_id": sha}))
}

// scriptBranch answers the branch project 9 is given.
func scriptBranch(s *fixture.StubGitLab, name string) {
	s.Answers(http.MethodPost, projectPath(9, "/repository/branches"), fixture.StubCreated(map[string]any{
		"name": name, "commit": map[string]any{"id": "branch-sha"},
	}))
}

// scriptMergeRequestWorld answers what newMergeRequestWorld asks for: project
// 9, a branch ahead of its default one and merge request !3 from it, which
// GitLab reports mergeable at once.
func scriptMergeRequestWorld(s *fixture.StubGitLab) {
	scriptProjects(s, 9)
	scriptBranch(s, "feature")
	scriptCommits(s, "feature-sha")
	s.Answers(http.MethodPost, projectPath(9, "/merge_requests"), fixture.StubCreated(map[string]any{
		"id": 30, "iid": 3, "source_branch": "feature", "target_branch": "main", "title": "fixture",
	}))
	s.SetMergeStatuses("mergeable")
}

// sharedWorldSent is what the build of the shared World sends, scripted by
// ScriptSharedWorld: the core, every extra, the pipeline it cancels, and the
// reads the digest is taken from.
var sharedWorldSent = []string{
	createGroup, createProject,
	"POST " + projectPath(2, "/repository/branches"), "POST " + projectPath(2, "/repository/commits"),
	"POST " + projectPath(2, "/merge_requests"), "POST " + projectPath(2, "/issues"),
	"POST " + projectPath(2, "/labels"), "POST " + projectPath(2, "/milestones"),
	"POST " + projectPath(2, "/repository/tags"), "POST " + projectPath(2, "/repository/tags"),
	"POST " + projectPath(2, "/releases"), "POST " + projectPath(2, "/environments"),
	"POST " + projectPath(2, "/deployments"), "POST " + projectPath(2, "/feature_flags"),
	"POST " + projectPath(2, "/deploy_keys"), "POST " + projectPath(2, "/snippets"),
	"POST /api/v4/snippets", "POST " + projectPath(2, "/wikis"),
	"POST " + groupPathOf(1, "/labels"), "POST " + groupPathOf(1, "/milestones"),
	"POST " + projectPath(2, "/repository/commits"), "POST " + projectPath(2, "/pipeline"),
	"GET " + projectPath(2, "/pipelines/77/jobs"), "POST " + projectPath(2, "/pipelines/77/cancel"),
	"GET " + projectPath(2, "/repository/tags/world-tag-run"), "GET " + projectPath(2, "/releases/world-tag-run"),
	"GET " + projectPath(2, "/environments/5"), "GET " + projectPath(2, "/deployments/6"),
	"GET " + projectPath(2, "/feature_flags/flag-0123456789"), "GET " + projectPath(2, "/deploy_keys/7"),
	"GET " + projectPath(2, "/boards/8"), "GET " + projectPath(2, "/snippets/9"),
	"GET /api/v4/snippets/10", "GET " + projectPath(2, "/wikis/world-wiki-run"),
	"GET " + groupPathOf(1, "/labels/11"), "GET " + groupPathOf(1, "/milestones/12"),
	"GET " + projectPath(2, "/jobs/88"),
}

// mergeRequestWorldSent is what newMergeRequestWorld sends.
var mergeRequestWorldSent = []string{createProject, branchIn9, commitTo9, "POST " + projectPath(9, "/merge_requests")}

// freeWorldCases are the cases of freeWorlds.
//
//nolint:maintidx // one table of data, one entry per recipe.
func freeWorldCases() []worldCase {
	return []worldCase{
		{
			recipe: modelcorpus.RecipeWorld,
			script: fixture.ScriptSharedWorld,
			facts: map[string][]string{
				modelcorpus.FactProjectPath:   {"e2e-world-group-run/e2e-world-project-run", "2"},
				modelcorpus.FactProjectID:     {"2", "e2e-world-group-run/e2e-world-project-run"},
				modelcorpus.FactDefaultBranch: {"main"},
				modelcorpus.FactRemoteURL:     {""},
				modelcorpus.FactGroupPath:     {"e2e-world-group-run", "1"},
				modelcorpus.FactGroupID:       {"1", "e2e-world-group-run"},
			},
			sent: sharedWorldSent,
			// The shared World's board is created over GraphQL in its project.
			graphql: []graphqlRequest{{
				document:  "createBoard(",
				variables: map[string]any{"projectPath": "e2e-world-group-run/e2e-world-project-run"},
			}},
			// The world's interactive case creates a project, so the flow's
			// every answer names something that does not exist yet and none
			// comes from the world.
			respond: map[string]string{},
		},
		{
			recipe: modelcorpus.RecipeProject,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				scriptCommits(s, "ci-sha")
				s.Answers(http.MethodPost, projectPath(9, "/repository/tags"), fixture.StubCreated(map[string]any{"name": "eval-tag"}))
				s.AnswersUnder(http.MethodDelete, projectPath(9, "/repository/tags/"), fixture.StubNoContent())
			},
			facts:   projectFacts(9),
			sent:    []string{createProject, commitTo9, "POST " + projectPath(9, "/repository/tags")},
			deletes: projectDeletes(9),
			respond: map[string]string{"tag_name": "eval-tag"},
		},
		{
			recipe: modelcorpus.RecipeGroup,
			script: func(_ *testing.T, s *fixture.StubGitLab) { scriptGroups(s, 4) },
			facts:  groupFacts(4),
			sent:   []string{createGroup},
			// A top-level group is marked for deletion and then removed for
			// good, like a project.
			deletes: groupDeletes(4),
		},
		{
			recipe: modelcorpus.RecipeBranch,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				scriptBranch(s, "feature")
			},
			facts:   with(projectFacts(9), map[string][]string{modelcorpus.FactBranchName: {"feature"}}),
			sent:    []string{createProject, branchIn9},
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipeIssue,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				s.Answers(http.MethodPost, projectPath(9, "/issues"), fixture.StubCreated(map[string]any{"id": 90, "iid": 3, "title": "t"}))
			},
			facts:   with(projectFacts(9), map[string][]string{modelcorpus.FactIssueIID: {"3"}}),
			sent:    []string{createProject, "POST " + projectPath(9, "/issues")},
			deletes: projectDeletes(9),
		},
		{
			recipe:  modelcorpus.RecipeMergeRequest,
			script:  func(_ *testing.T, s *fixture.StubGitLab) { scriptMergeRequestWorld(s) },
			facts:   with(projectFacts(9), map[string][]string{modelcorpus.FactMergeRequestIID: {"3"}}),
			sent:    mergeRequestWorldSent,
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipeMergeRequestDiscussion,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptMergeRequestWorld(s)
				s.Answers(http.MethodPost, projectPath(9, "/merge_requests/3/discussions"), fixture.StubCreated(map[string]any{
					"id": "disc-1", "notes": []map[string]any{{"id": 51, "resolvable": true}},
				}))
			},
			facts: with(projectFacts(9), map[string][]string{
				modelcorpus.FactMergeRequestIID: {"3"},
				modelcorpus.FactDiscussionID:    {"disc-1"},
			}),
			sent:     concat(mergeRequestWorldSent, []string{"POST " + projectPath(9, "/merge_requests/3/discussions")}),
			deletes:  projectDeletes(9),
			verdicts: discussionVerdicts(projectPath(9, "/merge_requests/3/discussions/disc-1")),
		},
		{
			recipe: modelcorpus.RecipeMergeRequestSource,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				scriptBranch(s, "source")
				scriptCommits(s, "source-sha")
			},
			facts:   with(projectFacts(9), map[string][]string{modelcorpus.FactMergeRequestSource: {"source"}}),
			sent:    []string{createProject, branchIn9, commitTo9},
			deletes: projectDeletes(9),
			respond: map[string]string{"source_branch": "source", "target_branch": "main"},
		},
		{
			recipe: modelcorpus.RecipePipelineJob,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				scriptCommits(s, "ci-sha")
				s.Answers(http.MethodPost, projectPath(9, "/pipeline"), fixture.StubCreated(map[string]any{"id": 77, "ref": "main", "sha": "ci-sha", "status": "created"}))
				s.Answers(http.MethodGet, projectPath(9, "/pipelines/77/jobs"), fixture.StubOK([]map[string]any{
					{"id": 87, "name": "build", "status": "pending"},
					{"id": 88, "name": fixture.ManualJobName, "status": "manual"},
				}))
			},
			facts: with(projectFacts(9), map[string][]string{
				modelcorpus.FactPipelineID: {"77"},
				modelcorpus.FactJobID:      {"88"},
			}),
			sent:    []string{createProject, commitTo9, pipelineIn9, "GET " + projectPath(9, "/pipelines/77/jobs")},
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipeFailedJob,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				s.Answers(http.MethodGet, "/api/v4/runners", fixture.OneRunner)
				scriptCommits(s, "ci-sha")
				s.Answers(http.MethodPost, projectPath(9, "/pipeline"), fixture.StubCreated(map[string]any{"id": 5, "ref": "main", "sha": "ci-sha", "status": "created"}))
				s.Answers(http.MethodGet, projectPath(9, "/pipelines/5/jobs"), fixture.StubOK([]map[string]any{
					{"id": 71, "name": "failing-fixture", "status": "failed"},
				}))
			},
			facts: with(projectFacts(9), map[string][]string{
				modelcorpus.FactPipelineID:   {"5"},
				modelcorpus.FactJobID:        {"71"},
				modelcorpus.FactArtifactPath: {fixture.FailedJobArtifactPath},
			}),
			sent:    []string{createProject, "GET /api/v4/runners", commitTo9, pipelineIn9, "GET " + projectPath(9, "/pipelines/5/jobs")},
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipeEnvironment,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				s.Answers(http.MethodPost, projectPath(9, "/environments"), fixture.StubCreated(map[string]any{"id": 5, "name": "eval-env"}))
				scriptCommits(s, "deploy-sha")
				s.Answers(http.MethodPost, projectPath(9, "/deployments"), fixture.StubCreated(map[string]any{"id": 6, "sha": "deploy-sha", "status": "running"}))
			},
			facts: with(projectFacts(9), map[string][]string{
				modelcorpus.FactEnvironmentID:   {"5"},
				modelcorpus.FactEnvironmentName: {"eval-env"},
				modelcorpus.FactDeploymentID:    {"6"},
			}),
			sent:    []string{createProject, "POST " + projectPath(9, "/environments"), commitTo9, "POST " + projectPath(9, "/deployments")},
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipeRelease,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				s.Answers(http.MethodPost, projectPath(9, "/repository/tags"), fixture.StubCreated(map[string]any{"name": "rel"}))
				s.Answers(http.MethodPost, projectPath(9, "/releases"), fixture.StubCreated(map[string]any{"tag_name": "rel", "name": "Release rel"}))
			},
			facts: with(projectFacts(9), map[string][]string{
				modelcorpus.FactReleaseTagName: {"rel"},
				modelcorpus.FactReleaseName:    {"Release rel"},
			}),
			sent:    []string{createProject, "POST " + projectPath(9, "/repository/tags"), "POST " + projectPath(9, "/releases")},
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipeSnippet,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				s.Answers(http.MethodPost, "/api/v4/snippets", fixture.StubCreated(map[string]any{"id": 10, "title": "t"}))
				s.Answers(http.MethodDelete, "/api/v4/snippets/10", fixture.StubNoContent())
			},
			facts: map[string][]string{modelcorpus.FactSnippetID: {"10"}},
			sent:  []string{"POST /api/v4/snippets"},
		},
		{
			recipe:  modelcorpus.RecipeMember,
			runtime: admin,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				s.AddUser(7, "u7")
				s.Answers(http.MethodPost, "/api/v4/users", fixture.StubCreated(map[string]any{"id": 7, "username": "u7"}))
				s.Answers(http.MethodPost, projectPath(9, "/members"), fixture.StubCreated(map[string]any{"id": 7, "username": "u7", "access_level": 30}))
			},
			facts:   projectFacts(9),
			sent:    []string{createProject, "POST /api/v4/users", "POST " + projectPath(9, "/members")},
			deletes: concat([]string{"user 7"}, projectDeletes(9)),
		},
		{
			recipe: modelcorpus.RecipeRunner,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				scriptCommits(s, "ci-sha")
				s.Answers(http.MethodGet, "/api/v4/runners", fixture.OneRunner)
				s.Answers(http.MethodPost, projectPath(9, "/pipeline"), fixture.StubCreated(map[string]any{"id": 77, "ref": "main", "sha": "ci-sha", "status": "created"}))
				s.SetPipelineStatuses("success")
				s.Answers(http.MethodPost, "/api/v4/user/runners", fixture.StubCreated(map[string]any{"id": 31, "token": "glrt-secret"}))
				s.Answers(http.MethodDelete, "/api/v4/runners/31", fixture.StubNoContent())
				s.Answers(http.MethodGet, projectPath(9, "/pipelines/77/jobs"), fixture.StubOK([]map[string]any{
					{"id": 87, "name": "build", "status": "success"},
				}))
			},
			facts: with(projectFacts(9), map[string][]string{
				modelcorpus.FactRunnerID:   {"31"},
				modelcorpus.FactJobID:      {"87"},
				modelcorpus.FactPipelineID: {"77"},
			}),
			sent: []string{
				createProject, commitTo9, "GET /api/v4/runners", pipelineIn9,
				"POST /api/v4/user/runners", "GET " + projectPath(9, "/pipelines/77/jobs"),
			},
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipeCIVariable,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				s.Answers(http.MethodPost, projectPath(9, "/variables"), fixture.StubCreated(map[string]any{"key": "E2E_PROJECT_VAR", "value": "v"}))
				s.AnswersUnder(http.MethodDelete, projectPath(9, "/variables/"), fixture.StubNoContent())
			},
			facts:   with(projectFacts(9), map[string][]string{modelcorpus.FactCIVariableKey: {"E2E_PROJECT_VAR"}}),
			sent:    []string{createProject, "POST " + projectPath(9, "/variables")},
			deletes: projectDeletes(9),
		},
		{
			recipe:  modelcorpus.RecipeInstanceVariable,
			runtime: admin,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				// The world reserves the name and creates nothing, and its
				// cleanup removes whatever the case made under it: a case that
				// made nothing leaves a 404, which is not a failure.
				s.AnswersUnder(http.MethodDelete, "/api/v4/admin/ci/variables/", fixture.StubRefusal(http.StatusNotFound, "404 Variable Not Found"))
			},
			named: []string{modelcorpus.FactInstanceCIVariableKey},
		},
		{
			recipe: modelcorpus.RecipePackageFiles,
			script: func(_ *testing.T, s *fixture.StubGitLab) { scriptProjects(s, 9) },
			facts:  projectFacts(9),
			named: []string{
				modelcorpus.FactPackageDir, modelcorpus.FactPackageFilesDisplay, modelcorpus.FactPackageName,
				modelcorpus.FactPackageVersion, modelcorpus.FactPackageTag,
			},
			sent:    []string{createProject},
			deletes: projectDeletes(9),
		},
	}
}

// discussionVerdicts are the readings of a merge request discussion's
// Verify: resolved, still unresolved, and unreadable.
func discussionVerdicts(path string) []verdict {
	return []verdict{
		{script: answering(http.MethodGet, path, fixture.StubOK(map[string]any{
			"id": "disc-1", "notes": []map[string]any{{"id": 51, "resolvable": true, "resolved": true}},
		}))},
		{script: answering(http.MethodGet, path, fixture.StubOK(map[string]any{
			"id": "disc-1", "notes": []map[string]any{{"id": 51, "resolvable": true, "resolved": false}},
		})), wantHas: "is still unresolved"},
		{script: answering(http.MethodGet, path, fixture.StubRefusal(http.StatusForbidden, "403 Forbidden")), wantHas: "reading discussion disc-1"},
	}
}
