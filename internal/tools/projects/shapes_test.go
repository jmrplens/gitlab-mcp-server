// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// shapes_test.go covers the nested-object converters that mirror client-go
// sub-objects on the project Output (namespace, owner, permissions,
// forked_from_project, _links, statistics, shared_with_groups, license,
// container_expiration_policy, custom_attributes) and the approval-rule /
// approval-config object arrays. Each converter is exercised with nil,
// fully-populated, and nil-element inputs to reach exhaustive coverage.
package projects

import (
	"net/http"
	"reflect"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestShapeConverters_NilInputs verifies every pointer/slice converter returns
// nil (or an empty result) for nil or empty inputs.
func TestShapeConverters_NilInputs(t *testing.T) {
	if namespaceOutput(nil) != nil {
		t.Error("namespaceOutput(nil) != nil")
	}
	if forkParentOutput(nil) != nil {
		t.Error("forkParentOutput(nil) != nil")
	}
	if ownerOutput(nil) != nil {
		t.Error("ownerOutput(nil) != nil")
	}
	if permissionsOutput(nil) != nil {
		t.Error("permissionsOutput(nil) != nil")
	}
	if linksOutput(nil) != nil {
		t.Error("linksOutput(nil) != nil")
	}
	if statisticsOutput(nil) != nil {
		t.Error("statisticsOutput(nil) != nil")
	}
	if sharedWithGroupsOutput(nil) != nil {
		t.Error("sharedWithGroupsOutput(nil) != nil")
	}
	if licenseOutput(nil) != nil {
		t.Error("licenseOutput(nil) != nil")
	}
	if containerExpirationPolicyOutput(nil) != nil {
		t.Error("containerExpirationPolicyOutput(nil) != nil")
	}
	if customAttributesOutput(nil) != nil {
		t.Error("customAttributesOutput(nil) != nil")
	}
	if approvalGroupsOutput(nil) != nil {
		t.Error("approvalGroupsOutput(nil) != nil")
	}
	if protectedBranchRefsWithInheritance(nil, nil) != nil {
		t.Error("protectedBranchRefsWithInheritance(nil, nil) != nil")
	}
	if approverUsersOutput(nil) != nil {
		t.Error("approverUsersOutput(nil) != nil")
	}
	if approverGroupsOutput(nil) != nil {
		t.Error("approverGroupsOutput(nil) != nil")
	}
	if toolutil.FormatTimePtr(nil) != "" {
		t.Error("toolutil.FormatTimePtr(nil) != empty")
	}
	if toolutil.FormatISOTimePtr(nil) != "" {
		t.Error("toolutil.FormatISOTimePtr(nil) != empty")
	}
}

// TestShapeConverters_NilElements verifies slice converters skip nil elements
// and collapse all-nil slices to nil.
func TestShapeConverters_NilElements(t *testing.T) {
	if got := customAttributesOutput([]*gl.CustomAttribute{nil}); got != nil {
		t.Errorf("customAttributesOutput all-nil = %v, want nil", got)
	}
	if got := approvalGroupsOutput([]*gl.Group{nil}); got != nil {
		t.Errorf("approvalGroupsOutput all-nil = %v, want nil", got)
	}
	if got := protectedBranchRefsWithInheritance([]*gl.ProtectedBranch{nil}, nil); got != nil {
		t.Errorf("protectedBranchRefsWithInheritance all-nil = %v, want nil", got)
	}
	if got := approverUsersOutput([]*gl.MergeRequestApproverUser{nil}); got != nil {
		t.Errorf("approverUsersOutput all-nil = %v, want nil", got)
	}
	if got := approverGroupsOutput([]*gl.MergeRequestApproverGroup{nil}); got != nil {
		t.Errorf("approverGroupsOutput all-nil = %v, want nil", got)
	}
}

// TestShapeConverters_SingleObjects verifies the single-object converters map
// the SDK fields to the local mirror with full fidelity, using DeepEqual against
// the complete expected output so every field is checked.
func TestShapeConverters_SingleObjects(t *testing.T) {
	// The converters render timestamps in UTC; a local clock would make the
	// expected string carry the host's offset and fail on any machine that is
	// not on UTC.
	now := time.Now().UTC()
	rfc := now.Format(time.RFC3339)

	checkEqual(t, "namespaceOutput",
		namespaceOutput(&gl.ProjectNamespace{ID: 1, Name: "n", Path: "p", Kind: "group", FullPath: "g/p", ParentID: 2, AvatarURL: "a", WebURL: "w"}),
		&NamespaceOutput{ID: 1, Name: "n", Path: "p", Kind: "group", FullPath: "g/p", ParentID: 2, AvatarURL: "a", WebURL: "w"})

	checkEqual(t, "forkParentOutput",
		forkParentOutput(&gl.ForkParent{ID: 9, Name: "up", NameWithNamespace: "u/up", Path: "up", PathWithNamespace: "u/up", HTTPURLToRepo: "h", WebURL: "w", RepositoryStorage: "s"}),
		&ForkParentOutput{ID: 9, Name: "up", NameWithNamespace: "u/up", Path: "up", PathWithNamespace: "u/up", HTTPURLToRepo: "h", WebURL: "w", RepositoryStorage: "s"})

	checkEqual(t, "ownerOutput",
		ownerOutput(&gl.User{
			ID: 7, Username: "alice", Name: "Alice", State: "active", Locked: true, AvatarURL: "a", WebURL: "w", PublicEmail: "e@x", CreatedAt: &now,
			CustomAttributes: []*gl.CustomAttribute{{Key: "team", Value: "infra"}},
		}),
		&OwnerOutput{
			ID: 7, Username: "alice", Name: "Alice", State: "active", Locked: true, AvatarURL: "a", WebURL: "w", PublicEmail: "e@x",
			CustomAttributes: []toolutil.CustomAttributeOutput{{Key: "team", Value: "infra"}},
		})

	checkEqual(t, "permissionsOutput",
		permissionsOutput(&gl.Permissions{ProjectAccess: &gl.ProjectAccess{AccessLevel: 40, NotificationLevel: 3}, GroupAccess: &gl.GroupAccess{AccessLevel: 50, NotificationLevel: 4}}),
		&PermissionsOutput{ProjectAccess: &AccessOutput{AccessLevel: 40, NotificationLevel: 3}, GroupAccess: &AccessOutput{AccessLevel: 50, NotificationLevel: 4}})

	checkEqual(t, "permissionsOutput_empty",
		permissionsOutput(&gl.Permissions{}), &PermissionsOutput{})

	checkEqual(t, "linksOutput",
		linksOutput(&gl.Links{Self: "s", Issues: "i", MergeRequests: "m", RepoBranches: "rb", Labels: "l", Events: "e", Members: "mem", ClusterAgents: "ca"}),
		&LinksOutput{Self: "s", Issues: "i", MergeRequests: "m", RepoBranches: "rb", Labels: "l", Events: "e", Members: "mem", ClusterAgents: "ca"})

	checkEqual(t, "statisticsOutput",
		statisticsOutput(&gl.Statistics{CommitCount: 10, StorageSize: 20, RepositorySize: 30, WikiSize: 40, LFSObjectsSize: 50, JobArtifactsSize: 60, PipelineArtifactsSize: 70, PackagesSize: 80, SnippetsSize: 90, UploadsSize: 100, ContainerRegistrySize: 110}),
		&StatisticsOutput{CommitCount: 10, StorageSize: 20, RepositorySize: 30, WikiSize: 40, LFSObjectsSize: 50, JobArtifactsSize: 60, PipelineArtifactsSize: 70, PackagesSize: 80, SnippetsSize: 90, UploadsSize: 100, ContainerRegistrySize: 110})

	checkEqual(t, "licenseOutput",
		licenseOutput(&gl.ProjectLicense{Key: "mit", Name: "MIT", Nickname: "n", HTMLURL: "h", SourceURL: "s"}),
		&LicenseOutput{Key: "mit", Name: "MIT", Nickname: "n", HTMLURL: "h", SourceURL: "s"})

	checkEqual(t, "containerExpirationPolicyOutput",
		containerExpirationPolicyOutput(&gl.ContainerExpirationPolicy{Cadence: "1d", KeepN: 5, OlderThan: "30d", NameRegexDelete: "d", NameRegexKeep: "k", Enabled: true, NextRunAt: &now, NameRegex: "r"}), //nolint:staticcheck // SA1019: the deprecated field is set to show the output leaves it out.
		&ContainerExpirationPolicyOutput{Cadence: "1d", KeepN: 5, OlderThan: "30d", NameRegexKeep: "k", Enabled: true, NextRunAt: rfc, NameRegex: "r"})
}

// TestShapeConverters_Collections verifies the slice converters map elements
// and skip nil entries, using DeepEqual against the complete expected output.
func TestShapeConverters_Collections(t *testing.T) {
	now := time.Now().UTC()
	iso := gl.ISOTime(now)
	isoDate := time.Time(iso).Format("2006-01-02")

	checkEqual(t, "sharedWithGroupsOutput",
		sharedWithGroupsOutput([]gl.ProjectSharedWithGroup{{GroupID: 3, GroupName: "g", GroupFullPath: "g/p", GroupAccessLevel: 30, ExpiresAt: &iso}}),
		[]SharedWithGroupOutput{{GroupID: 3, GroupName: "g", GroupFullPath: "g/p", GroupAccessLevel: 30, ExpiresAt: isoDate}})

	checkEqual(t, "customAttributesOutput",
		customAttributesOutput([]*gl.CustomAttribute{nil, {Key: "k", Value: "v"}}),
		[]CustomAttributeOutput{{Key: "k", Value: "v"}})

	checkEqual(t, "approvalGroupsOutput",
		approvalGroupsOutput([]*gl.Group{nil, {ID: 2, Name: "g", Path: "p", FullName: "fn", FullPath: "fp", Visibility: gl.PrivateVisibility, AvatarURL: "a", WebURL: "w"}}),
		[]*ApprovalGroupOutput{{ID: 2, Name: "g", Path: "p", FullName: "fn", FullPath: "fp", Visibility: "private", AvatarURL: "a", WebURL: "w"}})

	// The flag at position 0 belongs to the null entry, so the branch at
	// position 1 takes the one beside it.
	inherited := true
	checkEqual(t, "protectedBranchRefsWithInheritance",
		protectedBranchRefsWithInheritance([]*gl.ProtectedBranch{nil, {
			ID: 3, Name: "main",
			PushAccessLevels: []*gl.BranchAccessDescription{
				nil,
				{ID: 11, AccessLevel: gl.MaintainerPermissions, AccessLevelDescription: "Maintainers", DeployKeyID: 5},
			},
			MergeAccessLevels:         []*gl.BranchAccessDescription{{ID: 12, AccessLevel: gl.DeveloperPermissions, AccessLevelDescription: "Developers", UserID: 6}},
			UnprotectAccessLevels:     []*gl.BranchAccessDescription{{ID: 13, AccessLevel: gl.MaintainerPermissions, AccessLevelDescription: "Custom", GroupID: 7, MemberRoleID: 8}},
			AllowForcePush:            true,
			CodeOwnerApprovalRequired: true,
		}}, []toolutil.ProtectedBranchInheritance{{}, {Inherited: &inherited}}),
		[]*ProtectedBranchRefOutput{{
			ID: 3, Name: "main",
			PushAccessLevels:          []ProtectedBranchAccessRefOutput{{ID: 11, AccessLevel: 40, AccessLevelDescription: "Maintainers", DeployKeyID: 5}},
			MergeAccessLevels:         []ProtectedBranchAccessRefOutput{{ID: 12, AccessLevel: 30, AccessLevelDescription: "Developers", UserID: 6}},
			UnprotectAccessLevels:     []ProtectedBranchAccessRefOutput{{ID: 13, AccessLevel: 40, AccessLevelDescription: "Custom", GroupID: 7, MemberRoleID: 8}},
			AllowForcePush:            true,
			CodeOwnerApprovalRequired: true,
			Inherited:                 &inherited,
		}})

	// The SDK value carries ApprovedAt and the output does not: the project
	// approvers array is the merge request's struct reused, and only the merge
	// request's response fills that field.
	checkEqual(t, "approverUsersOutput",
		approverUsersOutput([]*gl.MergeRequestApproverUser{nil, {User: &gl.BasicUser{Username: "a"}, ApprovedAt: &now}}),
		[]*ApproverUserOutput{{User: &toolutil.BasicUserOutput{Username: "a"}}})

	checkEqual(t, "approverGroupsOutput",
		approverGroupsOutput([]*gl.MergeRequestApproverGroup{nil, {Group: gl.MergeRequestApproverNestedGroup{ID: 4, Name: "ag", Path: "p", Description: "d", Visibility: "private", AvatarURL: "a", WebURL: "w", FullName: "fn", FullPath: "fp", LFSEnabled: true, RequestAccessEnabled: true}}}),
		[]*ApproverGroupOutput{{Group: ApproverNestedGroupOutput{ID: 4, Name: "ag", Path: "p", Description: "d", Visibility: "private", AvatarURL: "a", WebURL: "w", FullName: "fn", FullPath: "fp", LFSEnabled: true, RequestAccessEnabled: true}}})
}

// checkEqual fails the test when got and want differ under reflect.DeepEqual.
func checkEqual[T any](t *testing.T, name string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %+v, want %+v", name, got, want)
	}
}

// TestUserGroupNames_NilElements covers the Markdown helpers that flatten the
// approval-rule object arrays to name strings, including nil-element skipping.
func TestUserGroupNames_NilElements(t *testing.T) {
	if userNames(nil) != nil {
		t.Error("userNames(nil) != nil")
	}
	if groupNames(nil) != nil {
		t.Error("groupNames(nil) != nil")
	}
	if got := userNames([]*toolutil.BasicUserOutput{nil, {Username: "a"}}); len(got) != 1 || got[0] != "a" {
		t.Errorf("userNames = %v", got)
	}
	if got := groupNames([]*ApprovalGroupOutput{nil, {Name: "g"}}); len(got) != 1 || got[0] != "g" {
		t.Errorf("groupNames = %v", got)
	}
}

// TestProtectedBranchRefsWithInheritance_FewerFlagsThanBranches_LeavesTheRestUnset
// verifies that each branch takes the flag at its own position, and that one
// past the last flag keeps none rather than reading beyond them.
func TestProtectedBranchRefsWithInheritance_FewerFlagsThanBranches_LeavesTheRestUnset(t *testing.T) {
	refs := protectedBranchRefsWithInheritance(
		[]*gl.ProtectedBranch{{ID: 1, Name: "main"}, {ID: 2, Name: "stable"}},
		[]toolutil.ProtectedBranchInheritance{{Inherited: new(true)}},
	)
	if len(refs) != 2 {
		t.Fatalf("protectedBranchRefsWithInheritance() = %d branches, want 2", len(refs))
	}
	if refs[0].Inherited == nil || !*refs[0].Inherited {
		t.Errorf("main inherited = %v, want true", refs[0].Inherited)
	}
	if refs[1].Inherited != nil {
		t.Errorf("stable inherited = %v, want nothing said", *refs[1].Inherited)
	}
}

// TestProjectGet_GatedFlags_AreLeftOutWhenGitLabDoesNotSendThem holds the
// flags GitLab sends only with a license, an edition, a mirror, a fork, a
// role, from 19.4 or on the routes of one project to the three answers they
// have: on and off as GitLab sends them, and nothing when it sends nothing,
// where client-go decodes a false that reads as a setting the project has
// switched off.
func TestProjectGet_GatedFlags_AreLeftOutWhenGitLabDoesNotSendThem(t *testing.T) {
	flags := []string{
		"merge_pipelines_enabled", "merge_trains_enabled", "merge_trains_skip_train_allowed",
		"mirror", "mirror_trigger_builds", "only_mirror_protected_branches", "mirror_overwrites_diverged_branches",
		"allow_pipeline_trigger_approve_deployment", "prevent_merge_without_jira_issue",
		"requirements_enabled", "security_and_compliance_enabled",
		"pre_receive_secret_detection_enabled", "auto_duo_code_review_enabled",
		"ci_forward_deployment_enabled", "ci_forward_deployment_rollback_allowed", "ci_job_token_scope_enabled",
		"ci_separated_caches", "ci_allow_fork_pipelines_to_run_in_parent_project", "keep_latest_artifact",
		"restrict_user_defined_variables", "group_runners_enabled", "auto_devops_enabled",
		"ci_push_repository_for_job_token_allowed", "protect_merge_request_pipelines", "ci_display_pipeline_variables",
		"mr_default_target_self", "cicd_catalog_enabled", "automatic_rebase_enabled",
	}
	published := func(t *testing.T, answer string) map[string]any {
		t.Helper()
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, answer)
		}))
		out, err := Get(t.Context(), client, GetInput{ProjectID: "42"})
		if err != nil {
			t.Fatalf(fmtGetUnexpErr, err)
		}
		return jsonObject(t, out)
	}
	for _, flag := range flags {
		for value, want := range map[string]any{"true": true, "false": false} {
			t.Run(flag+"="+value, func(t *testing.T) {
				if got := published(t, oneKeyJSON(flag, value))[flag]; got != want {
					t.Errorf("%s = %v, want the %v GitLab sent", flag, got, want)
				}
			})
		}
		t.Run(flag+" not sent", func(t *testing.T) {
			if got, sent := published(t, `{"id":42}`)[flag]; sent {
				t.Errorf("%s = %v, want it left out of an answer that did not carry it", flag, got)
			}
		})
	}
}

// TestToOutput_NestedObjects verifies ToOutput populates the full nested-object
// keys from a richly-populated gl.Project, plus the deprecated additive fields.
func TestToOutput_NestedObjects(t *testing.T) {
	now := time.Now().UTC()
	delAt := gl.ISOTime(now)
	p := &gl.Project{
		ID:                        1,
		Name:                      "proj",
		Owner:                     &gl.User{ID: 5, Username: "owner"},
		Permissions:               &gl.Permissions{ProjectAccess: &gl.ProjectAccess{AccessLevel: 50}},
		Links:                     &gl.Links{Self: "self"},
		Statistics:                &gl.Statistics{CommitCount: 3},
		SharedWithGroups:          []gl.ProjectSharedWithGroup{{GroupID: 9}},
		License:                   &gl.ProjectLicense{Key: "mit"},
		CustomAttributes:          []*gl.CustomAttribute{{Key: "k", Value: "v"}},
		MarkedForDeletionAt:       &delAt, //nolint:staticcheck // deprecated SDK field/API is exposed deliberately: the 1:1 parity policy mirrors the full surface while upstream keeps it
		ContainerExpirationPolicy: &gl.ContainerExpirationPolicy{Cadence: "1d"},
		TagList:                   []string{"t1"}, //nolint:staticcheck // deprecated SDK field/API is exposed deliberately: the 1:1 parity policy mirrors the full surface while upstream keeps it
		IssuesAccessLevel:         gl.EnabledAccessControl,
		PublicJobs:                true,
	}
	out := ToOutput(p, toolutil.ProjectExtra{})
	assertNestedObjects(t, out)
	if out.MarkedForDeletionAt == "" {
		t.Error("expected MarkedForDeletionAt populated")
	}
	if len(out.TagList) != 1 || out.TagList[0] != "t1" {
		t.Errorf("TagList = %+v", out.TagList)
	}
	if out.IssuesAccessLevel != "enabled" || !out.PublicJobs {
		t.Errorf("scalar mirrors not populated: %+v", out)
	}
}

// assertNestedObjects checks the full nested-object keys on a converted Output.
func assertNestedObjects(t *testing.T, out Output) {
	t.Helper()
	if out.Owner == nil || out.Owner.Username != "owner" {
		t.Errorf("Owner = %+v", out.Owner)
	}
	if out.Permissions == nil || out.Permissions.ProjectAccess == nil || out.Permissions.ProjectAccess.AccessLevel != 50 {
		t.Errorf("Permissions = %+v", out.Permissions)
	}
	if out.Links == nil || out.Links.Self != "self" {
		t.Errorf("Links = %+v", out.Links)
	}
	if out.Statistics == nil || out.Statistics.CommitCount != 3 {
		t.Errorf("Statistics = %+v", out.Statistics)
	}
	if len(out.SharedWithGroups) != 1 || out.SharedWithGroups[0].GroupID != 9 {
		t.Errorf("SharedWithGroups = %+v", out.SharedWithGroups)
	}
	if out.License == nil || out.License.Key != "mit" {
		t.Errorf("License = %+v", out.License)
	}
	if len(out.CustomAttributes) != 1 || out.CustomAttributes[0].Value != "v" {
		t.Errorf("CustomAttributes = %+v", out.CustomAttributes)
	}
	if out.ContainerExpirationPolicy == nil || out.ContainerExpirationPolicy.Cadence != "1d" {
		t.Errorf("ContainerExpirationPolicy = %+v", out.ContainerExpirationPolicy)
	}
}
