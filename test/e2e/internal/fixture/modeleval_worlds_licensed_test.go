// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// modeleval_worlds_licensed_test.go is the offline case of every world the
// licensed partition runs in, the last of the model evaluation's three
// tables. Several of these worlds are a group or a project and an identifier
// nothing holds, because what the case acts on cannot exist on a Docker
// instance; those cases hold the world to the facts alone.

package fixture_test

import (
	"net/http"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
)

// missingID is the identifier the worlds hand a case for an object nothing
// created.
const missingID = "999999999"

// groupWith is projectWith for a group: group 4 and one object created in
// it, deleted by the given path when the test ends.
func groupWith(collection string, created map[string]any, deletion string) func(*testing.T, *fixture.StubGitLab) {
	return func(_ *testing.T, s *fixture.StubGitLab) {
		scriptGroups(s, 4)
		s.Answers(http.MethodPost, groupPathOf(4, collection), fixture.StubCreated(created))
		if deletion != "" {
			s.Answers(http.MethodDelete, groupPathOf(4, deletion), fixture.StubNoContent())
		}
	}
}

// serviceAccountIn scripts the service account builders under one owner's
// route: account 41 and the token 90 minted for it, deleted when the test
// ends.
func serviceAccountIn(s *fixture.StubGitLab, accounts string) {
	s.Answers(http.MethodPost, accounts, fixture.StubCreated(map[string]any{"id": 41, "username": "svcacct"}))
	s.Answers(http.MethodPost, accounts+"/41/personal_access_tokens", fixture.StubCreated(map[string]any{"id": 90, "token": "glpat-x"}))
	s.Answers(http.MethodDelete, accounts+"/41", fixture.StubNoContent())
}

// listingVerdicts are the readings of a Verify that finds its object in a
// listing: a listing without it, one with it, and a listing GitLab refused.
func listingVerdicts(path string, without, holding any, stillThere string) []verdict {
	return []verdict{
		{script: answering(http.MethodGet, path, fixture.StubOK(without))},
		{script: answering(http.MethodGet, path, fixture.StubOK(holding)), wantHas: stillThere},
		{script: answering(http.MethodGet, path, fixture.StubRefusal(http.StatusForbidden, "403 Forbidden")), wantHas: "403 Forbidden"},
	}
}

// licensedWorldCases are the cases of licensedWorlds.
//
//nolint:maintidx // one table of data, one entry per recipe.
func licensedWorldCases() []worldCase {
	return []worldCase{
		{
			recipe: modelcorpus.RecipeEpic,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptGroups(s, 4)
				s.QueueGraphQL(fixture.EpicCreated, fixture.EpicNoteCreated)
			},
			facts: with(groupFacts(4), map[string][]string{
				modelcorpus.FactEpicIID:          {"5"},
				modelcorpus.FactEpicNoteID:       {"91"},
				modelcorpus.FactEpicDiscussionID: {"abc123"},
			}),
			sent:    []string{createGroup},
			deletes: groupDeletes(4),
			// The note is written on the epic the creation answered, in the
			// group the world made.
			graphql: []graphqlRequest{
				{document: "workItemCreate(", variables: map[string]any{"input": map[string]any{"namespacePath": stubGroupPath(4)}}},
				{document: "createNote(", variables: map[string]any{"noteableId": "gid://gitlab/WorkItem/77"}},
			},
		},
		{
			recipe: modelcorpus.RecipeEpicIssue,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptGroups(s, 4)
				scriptProjects(s, 9)
				s.Answers(http.MethodPost, projectPath(9, "/issues"), fixture.StubCreated(map[string]any{"id": 90, "iid": 4, "title": "child"}))
				s.QueueGraphQL(fixture.EpicCreated, fixture.IssueAsWorkItem, fixture.EpicChildAssigned)
			},
			facts: with(projectFacts(9), groupFacts(4), map[string][]string{
				modelcorpus.FactEpicIID:  {"5"},
				modelcorpus.FactIssueIID: {"4"},
			}),
			sent:    []string{createGroup, createProject, "POST " + projectPath(9, "/issues")},
			deletes: concat(projectDeletes(9), groupDeletes(4)),
			// The issue is read as a work item in the project the world made,
			// and assigned to the epic the creation answered.
			graphql: []graphqlRequest{
				{document: "workItemCreate(", variables: map[string]any{"input": map[string]any{"namespacePath": stubGroupPath(4)}}},
				{document: "namespace(fullPath: $fullPath)", variables: map[string]any{"fullPath": stubProjectPath(9), "iid": "4"}},
				{document: "workItemUpdate(", variables: map[string]any{
					"id": "gid://gitlab/WorkItem/77", "childrenIds": []string{"gid://gitlab/WorkItem/88"},
				}},
			},
		},
		{
			recipe:  modelcorpus.RecipePushRule,
			script:  projectWith("/push_rule", map[string]any{"id": 3, "branch_name_regex": "^eval"}, "/push_rule"),
			facts:   projectFacts(9),
			sent:    []string{createProject, "POST " + projectPath(9, "/push_rule")},
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipeProjectServiceAccount,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				serviceAccountIn(s, projectPath(9, "/service_accounts"))
			},
			facts: with(projectFacts(9), map[string][]string{
				modelcorpus.FactServiceAccountID:      {"41"},
				modelcorpus.FactServiceAccountTokenID: {"90"},
			}),
			sent: []string{
				createProject, "POST " + projectPath(9, "/service_accounts"),
				"POST " + projectPath(9, "/service_accounts/41/personal_access_tokens"),
			},
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipeGroupServiceAccount,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptGroups(s, 4)
				serviceAccountIn(s, groupPathOf(4, "/service_accounts"))
			},
			facts: with(groupFacts(4), map[string][]string{
				modelcorpus.FactServiceAccountID:      {"41"},
				modelcorpus.FactServiceAccountTokenID: {"90"},
			}),
			sent: []string{
				createGroup, "POST " + groupPathOf(4, "/service_accounts"),
				"POST " + groupPathOf(4, "/service_accounts/41/personal_access_tokens"),
			},
			deletes: groupDeletes(4),
		},
		{
			recipe: modelcorpus.RecipeServiceAccountName,
			script: func(*testing.T, *fixture.StubGitLab) {},
			facts:  map[string][]string{},
			named:  []string{modelcorpus.FactServiceAccountUsername},
		},
		{
			recipe: modelcorpus.RecipeGroupProtectedBranch,
			script: func(t *testing.T, s *fixture.StubGitLab) {
				t.Helper()
				groupWith("/protected_branches", map[string]any{"id": 2, "name": "release/*"}, "")(t, s)
				s.AnswersUnder(http.MethodDelete, groupPathOf(4, "/protected_branches/"), fixture.StubNoContent())
			},
			facts:    with(groupFacts(4), map[string][]string{modelcorpus.FactProtectedBranchName: {"release/*"}}),
			sent:     []string{createGroup, "POST " + groupPathOf(4, "/protected_branches")},
			deletes:  groupDeletes(4),
			verdicts: goneThenThere(groupPathOf(4, "/protected_branches/release/*"), map[string]any{"id": 2}, "the protection of branch release/* is still there"),
		},
		{
			recipe:   modelcorpus.RecipeGroupProtectedEnvironment,
			script:   groupWith("/protected_environments", map[string]any{"name": "staging"}, "/protected_environments/staging"),
			facts:    with(groupFacts(4), map[string][]string{modelcorpus.FactProtectedEnvironment: {"staging"}}),
			sent:     []string{createGroup, "POST " + groupPathOf(4, "/protected_environments")},
			deletes:  groupDeletes(4),
			verdicts: goneThenThere(groupPathOf(4, "/protected_environments/staging"), map[string]any{"name": "staging"}, "the protection of environment staging is still there"),
		},
		{
			recipe: modelcorpus.RecipeGeoSite,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				s.Answers(http.MethodPost, "/api/v4/geo_sites", fixture.StubCreated(map[string]any{"id": 5, "name": "geo", "url": "https://geo.example.invalid/"}))
				s.Answers(http.MethodDelete, "/api/v4/geo_sites/5", fixture.StubNoContent())
			},
			facts: map[string][]string{modelcorpus.FactGeoSiteID: {"5"}},
			sent:  []string{"POST /api/v4/geo_sites"},
		},
		{
			recipe: modelcorpus.RecipeGeoSiteName,
			script: func(*testing.T, *fixture.StubGitLab) {},
			facts:  map[string][]string{},
			named:  []string{modelcorpus.FactGeoSiteName, modelcorpus.FactGeoSiteURL},
		},
		{
			recipe:  modelcorpus.RecipeScimIdentity,
			script:  func(_ *testing.T, s *fixture.StubGitLab) { scriptGroups(s, 4) },
			facts:   groupFacts(4),
			named:   []string{modelcorpus.FactScimUID},
			sent:    []string{createGroup},
			deletes: groupDeletes(4),
		},
		{
			recipe: modelcorpus.RecipeLDAPLink,
			script: groupWith("/ldap_group_links", map[string]any{"cn": "cn-1", "provider": fixture.LDAPProvider}, "/ldap_group_links"),
			facts: with(groupFacts(4), map[string][]string{
				modelcorpus.FactLDAPProvider:   {fixture.LDAPProvider},
				modelcorpus.FactLDAPCommonName: {"cn-1"},
			}),
			sent:    []string{createGroup, "POST " + groupPathOf(4, "/ldap_group_links")},
			deletes: groupDeletes(4),
			verdicts: listingVerdicts(groupPathOf(4, "/ldap_group_links"),
				[]map[string]any{{"cn": "other", "provider": "ldapalt"}},
				[]map[string]any{{"cn": "cn-1", "provider": fixture.LDAPProvider}},
				"the LDAP link for "+fixture.LDAPProvider+" is still there"),
		},
		{
			recipe:  modelcorpus.RecipeSAMLLink,
			script:  func(_ *testing.T, s *fixture.StubGitLab) { scriptGroups(s, 4) },
			facts:   groupFacts(4),
			named:   []string{modelcorpus.FactSAMLGroupName},
			sent:    []string{createGroup},
			deletes: groupDeletes(4),
		},
		{
			recipe:  modelcorpus.RecipeGroupSSHCertificate,
			script:  groupWith("/ssh_certificates", map[string]any{"id": 14, "title": "eval-cert"}, "/ssh_certificates/14"),
			facts:   with(groupFacts(4), map[string][]string{modelcorpus.FactSSHCertificateID: {"14"}}),
			sent:    []string{createGroup, "POST " + groupPathOf(4, "/ssh_certificates")},
			deletes: groupDeletes(4),
			verdicts: listingVerdicts(groupPathOf(4, "/ssh_certificates"),
				[]map[string]any{}, []map[string]any{{"id": 14, "title": "eval-cert"}}, "SSH certificate 14 is still there"),
		},
		{
			recipe:   modelcorpus.RecipeGroupWikiPage,
			script:   groupWith("/wikis", map[string]any{"slug": "eval-group-wiki", "title": "Eval Group Wiki"}, "/wikis/eval-group-wiki"),
			facts:    with(groupFacts(4), map[string][]string{modelcorpus.FactWikiSlug: {"eval-group-wiki"}}),
			sent:     []string{createGroup, "POST " + groupPathOf(4, "/wikis")},
			deletes:  groupDeletes(4),
			verdicts: goneThenThere(groupPathOf(4, "/wikis/eval-group-wiki"), map[string]any{"slug": "eval-group-wiki"}, "group wiki page eval-group-wiki is still there"),
		},
		{
			recipe: modelcorpus.RecipeMemberRole,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptGroups(s, 4)
				s.Answers(http.MethodPost, "/api/v4/member_roles", fixture.StubCreated(map[string]any{"id": 6, "name": "eval-role"}))
				s.Answers(http.MethodDelete, "/api/v4/member_roles/6", fixture.StubNoContent())
			},
			facts:   with(groupFacts(4), map[string][]string{modelcorpus.FactMemberRoleID: {"6"}}),
			sent:    []string{createGroup, "POST /api/v4/member_roles"},
			deletes: groupDeletes(4),
			verdicts: listingVerdicts("/api/v4/member_roles",
				[]map[string]any{{"id": 7}}, []map[string]any{{"id": 6, "name": "eval-role"}}, "instance member role 6 is still there"),
		},
		{
			recipe: modelcorpus.RecipeProjectAlias,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				s.Answers(http.MethodPost, "/api/v4/project_aliases", fixture.StubCreated(map[string]any{"name": "eval-alias", "project_id": 9}))
				s.AnswersUnder(http.MethodDelete, "/api/v4/project_aliases/", fixture.StubNoContent())
			},
			facts:   with(projectFacts(9), map[string][]string{modelcorpus.FactProjectAliasName: {"eval-alias"}}),
			sent:    []string{createProject, "POST /api/v4/project_aliases"},
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipeProjectAliasName,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				// The name is reserved by deleting it when the test ends, so
				// that an alias a case made under it does not outlive the run.
				s.AnswersUnder(http.MethodDelete, "/api/v4/project_aliases/", fixture.StubNoContent())
			},
			facts:   projectFacts(9),
			named:   []string{modelcorpus.FactProjectAliasName},
			sent:    []string{createProject},
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipeExternalStatusCheck,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptMergeRequestWorld(s)
				// The world reads the merge request's head commit back, which
				// the stub answers from the state put under its path.
				s.SetState(projectPath(9, "/merge_requests/3"), map[string]any{
					"iid": 3, "sha": "head-sha", "detailed_merge_status": "mergeable",
				})
				s.Answers(http.MethodPost, projectPath(9, "/external_status_checks"), fixture.StubCreated(map[string]any{
					"id": 21, "name": "statuscheck", "external_url": "http://fixture.test/status",
				}))
				s.Answers(http.MethodDelete, projectPath(9, "/external_status_checks/21"), fixture.StubNoContent())
			},
			facts: with(projectFacts(9), map[string][]string{
				modelcorpus.FactMergeRequestIID:       {"3"},
				modelcorpus.FactExternalStatusCheckID: {"21"},
				modelcorpus.FactCommitSHA:             {"head-sha"},
			}),
			sent:    concat(mergeRequestWorldSent, []string{"POST " + projectPath(9, "/external_status_checks")}),
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipeMergeTrainEntry,
			script: func(_ *testing.T, s *fixture.StubGitLab) { fixture.ScriptMergeTrain(s) },
			facts: map[string][]string{
				modelcorpus.FactProjectPath:     {"mergetrain-run/mergetrain", "31"},
				modelcorpus.FactProjectID:       {"31", "mergetrain-run/mergetrain"},
				modelcorpus.FactDefaultBranch:   {"main"},
				modelcorpus.FactRemoteURL:       {""},
				modelcorpus.FactMergeRequestIID: {"1"},
			},
			sent: []string{
				createGroup, createProject, "POST /api/v4/projects/31/repository/branches",
				"POST /api/v4/projects/31/repository/commits", "POST /api/v4/projects/31/merge_requests",
			},
			deletes: []string{
				"project 31 ", "project 31 full_path=mergetrain-run%2Fmergetrain-deletion_scheduled-31&permanently_remove=true",
				"group 30 ", "group 30 full_path=mergetrain-run-deletion_scheduled-30&permanently_remove=true",
			},
		},
		{
			recipe:  modelcorpus.RecipeStorageMove,
			script:  func(_ *testing.T, s *fixture.StubGitLab) { scriptGroups(s, 4) },
			facts:   with(groupFacts(4), map[string][]string{modelcorpus.FactStorageMoveID: {missingID}}),
			sent:    []string{createGroup},
			deletes: groupDeletes(4),
		},
		{
			recipe: modelcorpus.RecipeDependencyExport,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				scriptCommits(s, "ci-sha")
				s.Answers(http.MethodPost, projectPath(9, "/pipeline"), fixture.StubCreated(map[string]any{"id": 77, "ref": "main", "sha": "ci-sha", "status": "created"}))
			},
			facts: with(projectFacts(9), map[string][]string{
				modelcorpus.FactPipelineID:         {"77"},
				modelcorpus.FactDependencyExportID: {missingID},
			}),
			sent:    []string{createProject, commitTo9, pipelineIn9},
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipeInstanceAuditEvent,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				s.Answers(http.MethodGet, projectPath(9, "/audit_events"), fixture.StubOK([]any{
					map[string]any{"id": 31, "entity_type": "Project", "entity_id": 9},
				}))
				s.Answers(http.MethodGet, "/api/v4/audit_events", fixture.StubOK([]any{map[string]any{"id": 31}}))
			},
			facts:   with(projectFacts(9), map[string][]string{modelcorpus.FactAuditEventID: {"31"}}),
			sent:    []string{createProject, "GET " + projectPath(9, "/audit_events"), "GET /api/v4/audit_events"},
			deletes: projectDeletes(9),
		},
		{
			recipe:  modelcorpus.RecipeAttestation,
			script:  func(_ *testing.T, s *fixture.StubGitLab) { scriptProjects(s, 9) },
			facts:   with(projectFacts(9), map[string][]string{modelcorpus.FactAttestationIID: {missingID}}),
			sent:    []string{createProject},
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipeVulnerability,
			script: fixture.ScriptVulnerableProject,
			facts: map[string][]string{
				modelcorpus.FactProjectPath:     {fixture.VulnerableProjectPath, "2"},
				modelcorpus.FactProjectID:       {"2", fixture.VulnerableProjectPath},
				modelcorpus.FactDefaultBranch:   {"main"},
				modelcorpus.FactRemoteURL:       {""},
				modelcorpus.FactPipelineIID:     {"7"},
				modelcorpus.FactPipelineID:      {"77"},
				modelcorpus.FactVulnerabilityID: {"gid://gitlab/Vulnerability/1"},
			},
			sent: []string{
				"GET /api/v4/runners", createProject, "POST /api/v4/projects/2/repository/commits",
				"POST /api/v4/projects/2/repository/commits", "POST /api/v4/projects/2/pipeline",
			},
			deletes: []string{"project 2 ", "project 2 full_path=e2e%2Fvuln-run-deletion_scheduled-2&permanently_remove=true"},
			// The finding is looked for in the project the scan ran in.
			graphql: []graphqlRequest{{
				document:  "vulnerabilities(first: $first)",
				variables: map[string]any{"projectPath": fixture.VulnerableProjectPath},
			}},
		},
		{
			recipe:  modelcorpus.RecipeEnterpriseUser,
			runtime: admin,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptGroups(s, 4)
				s.AddUser(7, "u7")
				s.Answers(http.MethodPost, "/api/v4/users", fixture.StubCreated(map[string]any{"id": 7, "username": "u7"}))
			},
			facts:   with(groupFacts(4), map[string][]string{modelcorpus.FactUserID: {"7"}}),
			sent:    []string{createGroup, "POST /api/v4/users"},
			deletes: concat([]string{"user 7"}, groupDeletes(4)),
		},
		{
			recipe:  modelcorpus.RecipeGroupAccessToken,
			script:  groupWith("/access_tokens", map[string]any{"id": 41, "name": "e2e-gat", "token": "glpat-fixture"}, "/access_tokens/41"),
			facts:   with(groupFacts(4), map[string][]string{modelcorpus.FactGroupAccessTokenID: {"41"}}),
			sent:    []string{createGroup, "POST " + groupPathOf(4, "/access_tokens")},
			deletes: groupDeletes(4),
		},
		{
			recipe: modelcorpus.RecipeModelVersion,
			script: func(_ *testing.T, s *fixture.StubGitLab) { scriptProjects(s, 9) },
			facts: with(projectFacts(9), map[string][]string{
				modelcorpus.FactModelVersionID: {missingID},
				modelcorpus.FactModelFilePath:  {"models"},
				modelcorpus.FactModelFileName:  {"model.onnx"},
			}),
			sent:    []string{createProject},
			deletes: projectDeletes(9),
		},
		{
			recipe: modelcorpus.RecipeDeploymentApproval,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				scriptProjects(s, 9)
				s.Answers(http.MethodPost, projectPath(9, "/environments"), fixture.StubCreated(map[string]any{"id": 5, "name": "approval-run"}))
				s.Answers(http.MethodPost, projectPath(9, "/protected_environments"), fixture.StubCreated(map[string]any{"name": "approval-run"}))
				s.Answers(http.MethodDelete, projectPath(9, "/protected_environments/approval-run"), fixture.StubNoContent())
				scriptCommits(s, "deploy-sha")
				s.Answers(http.MethodPost, projectPath(9, "/deployments"), fixture.StubCreated(map[string]any{"id": 6, "sha": "deploy-sha", "status": "running"}))
			},
			facts: with(projectFacts(9), map[string][]string{
				modelcorpus.FactProtectedEnvironment: {"approval-run"},
				modelcorpus.FactEnvironmentName:      {"approval-run"},
				modelcorpus.FactDeploymentID:         {"6"},
			}),
			sent: []string{
				createProject, "POST " + projectPath(9, "/environments"), "POST " + projectPath(9, "/protected_environments"),
				commitTo9, "POST " + projectPath(9, "/deployments"),
			},
			deletes: projectDeletes(9),
		},
	}
}
