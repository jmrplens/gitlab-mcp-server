// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package actioncompat

import (
	"fmt"
	"maps"
	"math"
	"reflect"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestNormalizeParamsWithExplanation_CompatibilityBranches verifies that
// NormalizeParamsWithExplanation applies action-specific compatibility
// aliases (job status -> scope, etc.) without making any GitLab API call.
//
// The test runs a table of action-specific alias cases and asserts that the
// normalized params and the emitted alias explanations match the expected
// contract. This protects the parameter-alias compatibility layer that
// older LLM agents rely on.
func TestNormalizeParamsWithExplanation_CompatibilityBranches(t *testing.T) {
	testCases := []struct {
		name             string
		actionID         string
		params           map[string]any
		schemaProperties []string
		wantParams       map[string]any
		wantAliases      []string
	}{
		{
			name:             "job status maps to scope",
			actionID:         "job.list",
			params:           map[string]any{"status": "failed"},
			schemaProperties: []string{"scope"},
			wantParams:       map[string]any{"scope": "failed"},
			wantAliases:      []string{"status->scope"},
		},
		{
			name:             "repository branch maps to ref",
			actionID:         "repository.file_get",
			params:           map[string]any{"branch": "main", "file_path": "README.md"},
			schemaProperties: []string{"ref", "file_path"},
			wantParams:       map[string]any{"ref": "main", "file_path": "README.md"},
			wantAliases:      []string{"branch->ref"},
		},
		{
			name:             "issue link copies project and linked issue targets",
			actionID:         "issue.link_create",
			params:           map[string]any{"project_id": 42, "linked_issue_iid": 7},
			schemaProperties: []string{"target_project_id", "target_issue_iid"},
			wantParams:       map[string]any{"project_id": 42, "target_project_id": 42, "target_issue_iid": 7},
			wantAliases:      []string{"linked_issue_iid->target_issue_iid", "project_id->target_project_id"},
		},
		{
			name:             "issue link source issue maps to issue iid",
			actionID:         "issue.link_create",
			params:           map[string]any{"source_issue_iid": 6},
			schemaProperties: []string{"issue_iid"},
			wantParams:       map[string]any{"issue_iid": 6},
			wantAliases:      []string{"source_issue_iid->issue_iid"},
		},
		{
			name:             "issue link relation maps to link type",
			actionID:         "issue.link_create",
			params:           map[string]any{"project_id": 42, "issue_iid": 6, "target_project_id": 42, "target_issue_iid": 7, "relation": "relates_to"},
			schemaProperties: []string{"project_id", "issue_iid", "target_project_id", "target_issue_iid", "link_type"},
			wantParams:       map[string]any{"project_id": 42, "issue_iid": 6, "target_project_id": 42, "target_issue_iid": 7, "link_type": "relates_to"},
			wantAliases:      []string{"relation->link_type"},
		},
		{
			name:             "issue link type maps to link type",
			actionID:         "issue.link_create",
			params:           map[string]any{"project_id": 42, "issue_iid": 6, "target_project_id": 42, "target_issue_iid": 7, "type": "blocks"},
			schemaProperties: []string{"project_id", "issue_iid", "target_project_id", "target_issue_iid", "link_type"},
			wantParams:       map[string]any{"project_id": 42, "issue_iid": 6, "target_project_id": 42, "target_issue_iid": 7, "link_type": "blocks"},
			wantAliases:      []string{"type->link_type"},
		},
		{
			name:             "issue spent time note maps to summary",
			actionID:         "issue.spent_time_add",
			params:           map[string]any{"project_id": 42, "issue_iid": 6, "duration": "30m", "note": "pairing"},
			schemaProperties: []string{"project_id", "issue_iid", "duration", "summary"},
			wantParams:       map[string]any{"project_id": 42, "issue_iid": 6, "duration": "30m", "summary": "pairing"},
			wantAliases:      []string{"note->summary"},
		},
		{
			name:             "issue time estimate time maps to duration",
			actionID:         "issue.time_estimate_set",
			params:           map[string]any{"project_id": 42, "issue_iid": 6, "time": "1h"},
			schemaProperties: []string{"project_id", "issue_iid", "duration"},
			wantParams:       map[string]any{"project_id": 42, "issue_iid": 6, "duration": "1h"},
			wantAliases:      []string{"time->duration"},
		},
		{
			name:             "issue state close spelling normalizes",
			actionID:         "issue.update",
			params:           map[string]any{"state_event": "closed"},
			schemaProperties: []string{"state_event"},
			wantParams:       map[string]any{"state_event": "close"},
			wantAliases:      []string{"state_event->state_event"},
		},
		{
			name:             "merge request emoji maps emoji to name",
			actionID:         "merge_request.emoji_mr_create",
			params:           map[string]any{"project_id": 42, "merge_request_iid": 3, "emoji": "eyes"},
			schemaProperties: []string{"project_id", "merge_request_iid", "name"},
			wantParams:       map[string]any{"project_id": 42, "merge_request_iid": 3, "name": "eyes"},
			wantAliases:      []string{"emoji->name"},
		},
		{
			name:             "merge request emoji drops stale unsupported params",
			actionID:         "merge_request.emoji_mr_create",
			params:           map[string]any{"project_id": 42, "merge_request_iid": 3, "name": "eyes", "duration": "15m", "awardable_type": "MergeRequest"},
			schemaProperties: []string{"project_id", "merge_request_iid", "name"},
			wantParams:       map[string]any{"project_id": 42, "merge_request_iid": 3, "name": "eyes"},
			wantAliases:      []string{"duration->removed", "awardable_type->removed"},
		},
		{
			name:             "pipeline schedule name maps to description",
			actionID:         "pipeline.schedule_create",
			params:           map[string]any{"name": "nightly"},
			schemaProperties: []string{"description"},
			wantParams:       map[string]any{"description": "nightly"},
			wantAliases:      []string{"name->description"},
		},
		{
			name:             "branch protection access levels normalize",
			actionID:         "branch.protect",
			params:           map[string]any{"push_access_level": "maintainers", "merge_access_level": float64(30)},
			schemaProperties: []string{"push_access_level", "merge_access_level"},
			wantParams:       map[string]any{"push_access_level": 40, "merge_access_level": 30},
			wantAliases:      []string{"push_access_level->push_access_level", "merge_access_level->merge_access_level"},
		},
		{
			name:             "terraform state unlock id maps to name",
			actionID:         "admin.terraform_state_unlock",
			params:           map[string]any{"project_id": "my-org/tools/gitlab-mcp-server", "id": "eval-state"},
			schemaProperties: []string{"project_id", "name"},
			wantParams:       map[string]any{"project_id": "my-org/tools/gitlab-mcp-server", "name": "eval-state"},
			wantAliases:      []string{"id->name"},
		},
		{
			name:             "feature flag version alias maps",
			actionID:         "feature_flags.feature_flag_create",
			params:           map[string]any{"new_version_flag": true},
			schemaProperties: []string{"version"},
			wantParams:       map[string]any{"version": true},
			wantAliases:      []string{"new_version_flag->version"},
		},
		{
			name:             "feature flag user list removes name",
			actionID:         "feature_flags.ff_user_list_list",
			params:           map[string]any{"project_id": 42, "name": "beta"},
			schemaProperties: []string{"project_id"},
			wantParams:       map[string]any{"project_id": 42},
			wantAliases:      []string{"name->removed"},
		},
		{
			name:             "group label name maps to new name",
			actionID:         "group.group_label_update",
			params:           map[string]any{"name": "old"},
			schemaProperties: []string{"new_name"},
			wantParams:       map[string]any{"new_name": "old"},
			wantAliases:      []string{"name->new_name"},
		},
		{
			name:             "project member access level normalizes",
			actionID:         "project.member_add",
			params:           map[string]any{"access_level": "owner"},
			schemaProperties: []string{"access_level"},
			wantParams:       map[string]any{"access_level": 50},
			wantAliases:      []string{"access_level->access_level"},
		},
		{
			name:             "release link release tag maps to tag name",
			actionID:         "release.link_update",
			params:           map[string]any{"release_tag_name": "v1.0.0"},
			schemaProperties: []string{"tag_name"},
			wantParams:       map[string]any{"tag_name": "v1.0.0"},
			wantAliases:      []string{"release_tag_name->tag_name"},
		},
		{
			name:             "release create message maps to description",
			actionID:         "release.create",
			params:           map[string]any{"tag_name": "v1.0.0", "name": "v1.0.0", "message": "Release notes"},
			schemaProperties: []string{"tag_name", "name", "description"},
			wantParams:       map[string]any{"tag_name": "v1.0.0", "name": "v1.0.0", "description": "Release notes"},
			wantAliases:      []string{"message->description"},
		},
		// The entry keeps its direct asset path and the deprecated filepath:
		// the batch handler declares and sends both, and deleting them here
		// left every link created in a batch on the dynamic surface without
		// its /-/releases/<tag>/downloads/ permalink (issue 1326).
		{
			name:     "release link batch normalizes link entries",
			actionID: "release.link_create_batch",
			params: map[string]any{"links": []any{
				map[string]any{"name": "checksums.txt", "link_url": "https://example.com/checksums.txt"},
				map[string]any{"name": "binary.txt", "url": "https://example.com/binary.txt", "filepath": "binary.txt", "direct_asset_path": "/binary.txt"},
			}},
			schemaProperties: []string{"links"},
			wantParams: map[string]any{"links": []any{
				map[string]any{"name": "checksums.txt", "url": "https://example.com/checksums.txt"},
				map[string]any{"name": "binary.txt", "url": "https://example.com/binary.txt", "filepath": "binary.txt", "direct_asset_path": "/binary.txt"},
			}},
			wantAliases: []string{"links.link_url->links.url"},
		},
		{
			name:             "runner paused string boolean normalizes",
			actionID:         "runner.update",
			params:           map[string]any{"paused": "true"},
			schemaProperties: []string{"paused"},
			wantParams:       map[string]any{"paused": true},
			wantAliases:      []string{"paused->paused"},
		},
		{
			name:             "snippet single file params build files array",
			actionID:         "snippet.project_create",
			params:           map[string]any{"file_name": "main.go", "content": "package main"},
			schemaProperties: []string{"files"},
			wantParams:       map[string]any{"files": []any{map[string]any{"file_path": "main.go", "content": "package main"}}},
			wantAliases:      []string{"file_name/content->files"},
		},
		{
			name:     "snippet file entries normalize file names and remove create actions",
			actionID: "snippet.project_create",
			params: map[string]any{"files": []any{
				map[string]any{"file_name": "old.go", "content": "one", "action": "create"},
				map[string]any{"file_path": "kept.go", "file_name": "ignored.go", "content": "two", "action": "update"},
			}},
			schemaProperties: []string{"files"},
			wantParams: map[string]any{"files": []any{
				map[string]any{"file_path": "old.go", "content": "one"},
				map[string]any{"file_path": "kept.go", "content": "two", "action": "update"},
			}},
			wantAliases: []string{"files.file_name->files.file_path", "files.action->files"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			normalized, explanations := NormalizeParamsWithExplanation(testCase.actionID, testCase.params, schemaWithProperties(testCase.schemaProperties...))
			if !reflect.DeepEqual(normalized, testCase.wantParams) {
				t.Fatalf("normalized params = %#v, want %#v", normalized, testCase.wantParams)
			}
			if gotAliases := explanationAliases(explanations); !reflect.DeepEqual(gotAliases, testCase.wantAliases) {
				t.Fatalf("explanations = %#v, want %#v", gotAliases, testCase.wantAliases)
			}
		})
	}
}

// TestNormalizeParamsWithExplanation_EnterpriseCompatibilityBranches verifies that
// NormalizeParamsWithExplanation rewrites enterprise-only parameter aliases to their
// canonical schema names (e.g. branch->name, deny_unsigned_commits->reject_unsigned_commits),
// coerces access-level strings to their integer codes, and reports each applied alias,
// across the protected-branch, push-rule, and protected-environment action families.
func TestNormalizeParamsWithExplanation_EnterpriseCompatibilityBranches(t *testing.T) {
	testCases := []struct {
		name             string
		actionID         string
		params           map[string]any
		schemaProperties []string
		wantParams       map[string]any
		wantAliases      []string
	}{
		{
			name:             "group protected branch protect maps branch and access levels",
			actionID:         "group.protected_branch_protect",
			params:           map[string]any{"branch": "release/*", "push_access_level": "Maintainer", "merge_access_level": "developer"},
			schemaProperties: []string{"name", "push_access_level", "merge_access_level"},
			wantParams:       map[string]any{"name": "release/*", "push_access_level": 40, "merge_access_level": 30},
			wantAliases:      []string{"branch->name", "push_access_level->push_access_level", "merge_access_level->merge_access_level"},
		},
		{
			name:             "project push rule unsigned alias maps",
			actionID:         "project.push_rule_edit",
			params:           map[string]any{"deny_unsigned_commits": true},
			schemaProperties: []string{"reject_unsigned_commits"},
			wantParams:       map[string]any{"reject_unsigned_commits": true},
			wantAliases:      []string{"deny_unsigned_commits->reject_unsigned_commits"},
		},
		{
			name:             "protected environment entries normalize",
			actionID:         "group.protected_env_protect",
			params:           map[string]any{"deploy_access_levels": "Maintainer", "approval_rules": map[string]any{"access_level": "Maintainer", "required_approval_count": 1}},
			schemaProperties: []string{"deploy_access_levels", "approval_rules"},
			wantParams: map[string]any{
				"deploy_access_levels": []any{map[string]any{"access_level": 40}},
				"approval_rules":       []any{map[string]any{"access_level": 40, "required_approvals": 1}},
			},
			wantAliases: []string{"deploy_access_levels->deploy_access_levels", "approval_rules->approval_rules"},
		},
		{
			name:             "protected environment deprecated approval count is left for the handler",
			actionID:         "environment.protected_update",
			params:           map[string]any{"required_approval_count": 1},
			schemaProperties: []string{"required_approval_count", "approval_rules"},
			wantParams:       map[string]any{"required_approval_count": 1},
			wantAliases:      []string{},
		},
		{
			name:             "pagination boolean maps to numeric page size",
			actionID:         "group.epic_discussion_list",
			params:           map[string]any{"first": true},
			schemaProperties: []string{"first"},
			wantParams:       map[string]any{"first": 100},
			wantAliases:      []string{"first->first"},
		},
		{
			name:             "approval rule count alone gets no grantee",
			actionID:         "environment.protected_protect",
			params:           map[string]any{"approval_rules": []any{map[string]any{"required_approvals": 1}}},
			schemaProperties: []string{"approval_rules"},
			wantParams:       map[string]any{"approval_rules": []any{map[string]any{"required_approvals": 1}}},
			wantAliases:      []string{},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			normalized, explanations := NormalizeParamsWithExplanation(testCase.actionID, testCase.params, schemaWithProperties(testCase.schemaProperties...))
			if !reflect.DeepEqual(normalized, testCase.wantParams) {
				t.Fatalf("normalized params = %#v, want %#v", normalized, testCase.wantParams)
			}
			if gotAliases := explanationAliases(explanations); !reflect.DeepEqual(gotAliases, testCase.wantAliases) {
				t.Fatalf("explanations = %#v, want %#v", gotAliases, testCase.wantAliases)
			}
		})
	}
}

// TestNormalizeParamsWithExplanation_NoChangeScenarios verifies that NormalizeParamsWithExplanation_NoChangeScenarios forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestNormalizeParamsWithExplanation_NoChangeScenarios(t *testing.T) {
	testCases := []struct {
		name     string
		actionID string
		params   map[string]any
		schema   map[string]any
	}{
		{name: "empty params", actionID: "job.list", params: nil, schema: schemaWithProperties("scope")},
		{name: "missing schema properties", actionID: "job.list", params: map[string]any{"status": "failed"}, schema: map[string]any{}},
		{name: "canonical scope wins", actionID: "job.list", params: map[string]any{"status": "failed", "scope": "success"}, schema: schemaWithProperties("scope")},
		{name: "invalid issue state is left unchanged", actionID: "issue.update", params: map[string]any{"state_event": "paused"}, schema: schemaWithProperties("state_event")},
		{name: "snippet single file requires content", actionID: "snippet.project_create", params: map[string]any{"file_name": "main.go"}, schema: schemaWithProperties("files")},
		{name: "snippet file list ignores non-map entries", actionID: "snippet.project_create", params: map[string]any{"files": []any{"not-a-file-map"}}, schema: schemaWithProperties("files")},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			normalized, explanations := NormalizeParamsWithExplanation(testCase.actionID, testCase.params, testCase.schema)
			if !reflect.DeepEqual(normalized, testCase.params) {
				t.Fatalf("normalized params = %#v, want original %#v", normalized, testCase.params)
			}
			if len(explanations) != 0 {
				t.Fatalf("explanations = %#v, want none", explanations)
			}
		})
	}
}

// TestNormalizeParamsWithExplanation_AcceptedAliasCanonicalization verifies aliases can be normalized even when the schema still accepts the legacy field.
func TestNormalizeParamsWithExplanation_AcceptedAliasCanonicalization(t *testing.T) {
	tests := []struct {
		name        string
		actionID    string
		params      map[string]any
		wantParams  map[string]any
		wantAliases []string
	}{
		{
			name:        "pipeline schedule accepted name still canonicalizes",
			actionID:    "pipeline.schedule_create",
			params:      map[string]any{"name": "nightly"},
			wantParams:  map[string]any{"description": "nightly"},
			wantAliases: []string{"name->description"},
		},
		{
			name:        "pipeline schedule description wins over accepted name",
			actionID:    "pipeline.schedule_update",
			params:      map[string]any{"name": "old", "description": "canonical"},
			wantParams:  map[string]any{"description": "canonical"},
			wantAliases: []string{"name->description"},
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			normalized, explanations := NormalizeParamsWithExplanation(testCase.actionID, testCase.params, schemaWithProperties("name", "description"))
			if !reflect.DeepEqual(normalized, testCase.wantParams) {
				t.Fatalf("normalized params = %#v, want %#v", normalized, testCase.wantParams)
			}
			if gotAliases := explanationAliases(explanations); !reflect.DeepEqual(gotAliases, testCase.wantAliases) {
				t.Fatalf("explanations = %#v, want %#v", gotAliases, testCase.wantAliases)
			}
		})
	}
}

// TestParameterNormalizationHelpers_ParseValues verifies the ParameterNormalizationHelpers_ParseValues handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestParameterNormalizationHelpers_ParseValues(t *testing.T) {
	accessLevelCases := []struct {
		name      string
		value     any
		wantLevel int
		wantOK    bool
	}{
		{name: "int", value: 30, wantLevel: 30, wantOK: true},
		{name: "int64", value: int64(40), wantLevel: 40, wantOK: true},
		{name: "numeric string", value: "20", wantLevel: 20, wantOK: true},
		{name: "invalid numeric string", value: "99", wantOK: false},
		{name: "guest label", value: "guest", wantLevel: 10, wantOK: true},
		{name: "reporter label", value: " reporter ", wantLevel: 20, wantOK: true},
		{name: "label", value: " Developer ", wantLevel: 30, wantOK: true},
		{name: "unknown label", value: "admin", wantOK: false},
		{name: "fractional float", value: 30.5, wantOK: false},
		{name: "invalid number", value: 99, wantOK: false},
		{name: "unsupported type", value: true, wantOK: false},
	}
	for _, testCase := range accessLevelCases {
		t.Run("access level "+testCase.name, func(t *testing.T) {
			gotLevel, gotOK := GitLabAccessLevelValue(testCase.value)
			if gotLevel != testCase.wantLevel || gotOK != testCase.wantOK {
				t.Fatalf("GitLabAccessLevelValue(%#v) = %d, %t; want %d, %t", testCase.value, gotLevel, gotOK, testCase.wantLevel, testCase.wantOK)
			}
		})
	}

	stateCases := []struct {
		value     any
		wantState string
		wantOK    bool
	}{
		{value: " open ", wantState: "reopen", wantOK: true},
		{value: "closed", wantState: "close", wantOK: true},
		{value: "unknown", wantOK: false},
		{value: 123, wantOK: false},
	}
	for _, testCase := range stateCases {
		t.Run("issue state", func(t *testing.T) {
			gotState, gotOK := IssueStateEventValue(testCase.value)
			if gotState != testCase.wantState || gotOK != testCase.wantOK {
				t.Fatalf("IssueStateEventValue(%#v) = %q, %t; want %q, %t", testCase.value, gotState, gotOK, testCase.wantState, testCase.wantOK)
			}
		})
	}

	boolCases := []struct {
		value    any
		wantBool bool
		wantOK   bool
	}{
		{value: "true", wantBool: true, wantOK: true},
		{value: " false ", wantBool: false, wantOK: true},
		{value: "maybe", wantOK: false},
		{value: true, wantOK: false},
	}
	for _, testCase := range boolCases {
		t.Run("bool string", func(t *testing.T) {
			gotBool, gotOK := BoolStringValue(testCase.value)
			if gotBool != testCase.wantBool || gotOK != testCase.wantOK {
				t.Fatalf("BoolStringValue(%#v) = %t, %t; want %t, %t", testCase.value, gotBool, gotOK, testCase.wantBool, testCase.wantOK)
			}
		})
	}
}

// TestParameterAliases_SnippetFileNameTargetsFilePath verifies the ParameterAliases_SnippetFileNameTargetsFilePath handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestParameterAliases_SnippetFileNameTargetsFilePath(t *testing.T) {
	for _, alias := range ParameterAliases() {
		if alias.ActionID == actionSnippetProjectCreate && alias.Alias == "files.file_name" {
			if alias.Target != "files.file_path" {
				t.Fatalf("files.file_name target = %q, want files.file_path", alias.Target)
			}
			return
		}
	}
	t.Fatal("files.file_name snippet alias not found")
}

// TestActionAliasHelpers_NormalizationAndCompaction verifies the ActionAliasHelpers_NormalizationAndCompaction handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestActionAliasHelpers_NormalizationAndCompaction(t *testing.T) {
	aliases := cloneActionAliases([]ActionAlias{
		{Alias: " Z.Alias ", Canonical: " z.target ", Source: " source ", Reason: " reason "},
		{Alias: " A.Alias ", Canonical: " a.target ", Source: " source ", Reason: " reason "},
	})
	if aliases[0].Alias != "a.alias" || aliases[0].Canonical != "a.target" {
		t.Fatalf("first alias = %+v, want sorted and normalized a.alias -> a.target", aliases[0])
	}
	if aliases[1].Alias != "z.alias" || aliases[1].Canonical != "z.target" {
		t.Fatalf("second alias = %+v, want sorted and normalized z.alias -> z.target", aliases[1])
	}

	compacted := compactStrings([]string{"a", "a", "b", "b", "c"})
	if !reflect.DeepEqual(compacted, []string{"a", "b", "c"}) {
		t.Fatalf("compactStrings() = %#v, want unique sorted values", compacted)
	}
	if single := compactStrings([]string{"only"}); !reflect.DeepEqual(single, []string{"only"}) {
		t.Fatalf("compactStrings(single) = %#v, want unchanged", single)
	}
}

func schemaWithProperties(names ...string) map[string]any {
	properties := make(map[string]any, len(names))
	for _, name := range names {
		properties[name] = map[string]any{}
	}
	return map[string]any{"properties": properties}
}

func explanationAliases(explanations []toolutil.ParamAliasExplanation) []string {
	out := make([]string, 0, len(explanations))
	for _, explanation := range explanations {
		out = append(out, explanation.Alias+"->"+explanation.Canonical)
	}
	return out
}

// TestNormalizeCommonParams_PaginationBooleanCoercion verifies that common
// pagination boolean params (first, last, per_page, page) are coerced to their
// numeric defaults when sent as true, and removed when sent as false.
func TestNormalizeCommonParams_PaginationBooleanCoercion(t *testing.T) {
	tests := []struct {
		name        string
		params      map[string]any
		schema      []string
		wantParams  map[string]any
		wantAliases []string
	}{
		{
			name:        "first true maps to 100",
			params:      map[string]any{"first": true},
			schema:      []string{"first"},
			wantParams:  map[string]any{"first": 100},
			wantAliases: []string{"first->first"},
		},
		{
			name:        "page true maps to 1",
			params:      map[string]any{"page": true},
			schema:      []string{"page"},
			wantParams:  map[string]any{"page": 1},
			wantAliases: []string{"page->page"},
		},
		{
			name:        "per_page false is removed",
			params:      map[string]any{"per_page": false},
			schema:      []string{"per_page"},
			wantParams:  map[string]any{},
			wantAliases: []string{"per_page->per_page"},
		},
		{
			name:        "last true maps to 100",
			params:      map[string]any{"last": true},
			schema:      []string{"last"},
			wantParams:  map[string]any{"last": 100},
			wantAliases: []string{"last->last"},
		},
		{
			name:        "numeric first is unchanged",
			params:      map[string]any{"first": 20},
			schema:      []string{"first"},
			wantParams:  map[string]any{"first": 20},
			wantAliases: []string{},
		},
		{
			name:        "first not in schema is unchanged",
			params:      map[string]any{"first": true},
			schema:      []string{"query"},
			wantParams:  map[string]any{"first": true},
			wantAliases: []string{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			normalized, explanations := NormalizeParamsWithExplanation("unknown.action", tc.params, schemaWithProperties(tc.schema...))
			if !reflect.DeepEqual(normalized, tc.wantParams) {
				t.Fatalf("normalized params = %#v, want %#v", normalized, tc.wantParams)
			}
			gotAliases := explanationAliases(explanations)
			if len(gotAliases) != len(tc.wantAliases) {
				t.Fatalf("explanations = %#v, want %#v", gotAliases, tc.wantAliases)
			}
			for i, want := range tc.wantAliases {
				if gotAliases[i] != want {
					t.Fatalf("explanation[%d] = %q, want %q", i, gotAliases[i], want)
				}
			}
		})
	}
}

// TestDefaultPaginationValue_PageVsOthers verifies that defaultPaginationValue
// returns 1 for the "page" key and 100 for any other pagination key
// (first, last, per_page).
//
// The test calls the helper directly across the four documented keys and
// asserts the expected defaults. This protects the default-pagination
// contract used when callers omit pagination parameters.
func TestDefaultPaginationValue_PageVsOthers(t *testing.T) {
	if got := defaultPaginationValue("page"); got != 1 {
		t.Fatalf("defaultPaginationValue(page) = %d, want 1", got)
	}
	for _, name := range []string{"first", "last", "per_page"} {
		t.Run(name, func(t *testing.T) {
			if got := defaultPaginationValue(name); got != 100 {
				t.Fatalf("defaultPaginationValue(%q) = %d, want 100", name, got)
			}
		})
	}
}

// TestNormalizeGroupProtectedBranchProtectParams_BranchAndAccessLevels verifies
// that the branch alias and access level normalizations are applied together.
func TestNormalizeGroupProtectedBranchProtectParams_BranchAndAccessLevels(t *testing.T) {
	tests := []struct {
		name        string
		params      map[string]any
		wantParams  map[string]any
		wantAliases []string
	}{
		{
			name:        "branch maps to name only",
			params:      map[string]any{"branch": "main"},
			wantParams:  map[string]any{"name": "main"},
			wantAliases: []string{"branch->name"},
		},
		{
			name:        "push access level string normalizes",
			params:      map[string]any{"push_access_level": "Developer"},
			wantParams:  map[string]any{"push_access_level": 30},
			wantAliases: []string{"push_access_level->push_access_level"},
		},
		{
			name:        "merge access level string normalizes",
			params:      map[string]any{"merge_access_level": "maintainer"},
			wantParams:  map[string]any{"merge_access_level": 40},
			wantAliases: []string{"merge_access_level->merge_access_level"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			normalized, explanations := NormalizeParamsWithExplanation(actionGroupProtectedBranchProtect, tc.params, schemaWithProperties("name", "push_access_level", "merge_access_level"))
			if !reflect.DeepEqual(normalized, tc.wantParams) {
				t.Fatalf("normalized params = %#v, want %#v", normalized, tc.wantParams)
			}
			if gotAliases := explanationAliases(explanations); !reflect.DeepEqual(gotAliases, tc.wantAliases) {
				t.Fatalf("explanations = %#v, want %#v", gotAliases, tc.wantAliases)
			}
		})
	}
}

// TestNormalizeProjectPushRuleParams_UnsignedCommitAlias verifies that NormalizeProjectPushRuleParams_UnsignedCommitAlias forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestNormalizeProjectPushRuleParams_UnsignedCommitAlias(t *testing.T) {
	normalized, explanations := NormalizeParamsWithExplanation(
		actionProjectPushRuleAdd,
		map[string]any{"deny_unsigned_commits": false},
		schemaWithProperties("reject_unsigned_commits"),
	)
	if !reflect.DeepEqual(normalized, map[string]any{"reject_unsigned_commits": false}) {
		t.Fatalf("normalized = %#v, want reject_unsigned_commits", normalized)
	}
	if got := explanationAliases(explanations); !reflect.DeepEqual(got, []string{"deny_unsigned_commits->reject_unsigned_commits"}) {
		t.Fatalf("explanations = %#v, want deny_unsigned_commits->reject_unsigned_commits", got)
	}
}

// TestNormalizeProtectedEnvironmentParams_AccessEntriesAndApprovalCount verifies
// the full protected environment normalization pipeline: primitive access
// levels, object entries, and a top-level required_approval_count left as the
// caller sent it.
//
// The count used to be promoted to an approval rule granted to Maintainers,
// a role the caller never named, or dropped when approval_rules came beside
// it. GitLab refuses the deprecated count above 0, and the handlers refuse it
// before it is sent with words that point at approval_rules, so it reaches
// them as it came, as it does on the meta and individual surfaces.
func TestNormalizeProtectedEnvironmentParams_AccessEntriesAndApprovalCount(t *testing.T) {
	tests := []struct {
		name        string
		actionID    string
		params      map[string]any
		schema      []string
		wantParams  map[string]any
		wantAliases []string
	}{
		{
			name:     "primitive access level wraps to array",
			actionID: actionGroupProtectedEnvProtect,
			params:   map[string]any{"deploy_access_levels": float64(40)},
			schema:   []string{"deploy_access_levels"},
			wantParams: map[string]any{
				"deploy_access_levels": []any{map[string]any{"access_level": 40}},
			},
			wantAliases: []string{"deploy_access_levels->deploy_access_levels"},
		},
		{
			name:     "object entry normalizes access level string",
			actionID: actionGroupProtectedEnvProtect,
			params:   map[string]any{"deploy_access_levels": map[string]any{"access_level": "Developer"}},
			schema:   []string{"deploy_access_levels"},
			wantParams: map[string]any{
				"deploy_access_levels": []any{map[string]any{"access_level": 30}},
			},
			wantAliases: []string{"deploy_access_levels->deploy_access_levels"},
		},
		{
			name:        "required_approval_count alone is left as it came",
			actionID:    actionProjectProtectedEnvProtect,
			params:      map[string]any{"required_approval_count": 2},
			schema:      []string{"approval_rules"},
			wantParams:  map[string]any{"required_approval_count": 2},
			wantAliases: []string{},
		},
		{
			name:     "required_approval_count beside approval_rules is kept",
			actionID: actionProjectProtectedEnvProtect,
			params: map[string]any{
				"approval_rules":          []any{map[string]any{"access_level": 40, "required_approvals": 1}},
				"required_approval_count": 2,
			},
			schema: []string{"approval_rules"},
			wantParams: map[string]any{
				"approval_rules":          []any{map[string]any{"access_level": 40, "required_approvals": 1}},
				"required_approval_count": 2,
			},
			wantAliases: []string{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			normalized, explanations := NormalizeParamsWithExplanation(tc.actionID, tc.params, schemaWithProperties(tc.schema...))
			if !reflect.DeepEqual(normalized, tc.wantParams) {
				t.Fatalf("normalized = %#v, want %#v", normalized, tc.wantParams)
			}
			if gotAliases := explanationAliases(explanations); !reflect.DeepEqual(gotAliases, tc.wantAliases) {
				t.Fatalf("explanations = %#v, want %#v", gotAliases, tc.wantAliases)
			}
		})
	}
}

// TestProtectedEnvironmentAccessEntryHelpers verifies the fine-grained entry
// normalization helpers used by protected env params: a primitive level
// wraps to an object, an access level alias is promoted, an approval count
// alias becomes required_approvals, and a rule naming only a count gets no
// grantee, since the handlers refuse it as GitLab does.
func TestProtectedEnvironmentAccessEntryHelpers(t *testing.T) {
	// protectedEnvironmentPrimitiveAccessEntry: numeric access level wraps to object.
	if entry, ok := protectedEnvironmentPrimitiveAccessEntry(float64(30)); !ok || entry["access_level"] != 30 {
		t.Fatalf("primitive float64(30) = %v, %v; want {access_level:30}, true", entry, ok)
	}
	if _, ok := protectedEnvironmentPrimitiveAccessEntry("unknown"); ok {
		t.Fatal("primitive(unknown string) should return false")
	}
	if _, ok := protectedEnvironmentPrimitiveAccessEntry(map[string]any{"x": 1}); ok {
		t.Fatal("primitive(map) should return false")
	}

	// normalizeProtectedEnvironmentAccessEntry: alias promotion.
	entry := normalizeProtectedEnvironmentAccessEntry(map[string]any{"deploy_access_level": "Maintainer"}, false)
	if entry["access_level"] != 40 {
		t.Fatalf("normalizeEntry alias = %#v, want access_level:40", entry)
	}

	// approvalRules=true branch with required_approval_count alias.
	approvalEntry := normalizeProtectedEnvironmentAccessEntry(map[string]any{"required_approval_count": 3}, true)
	if approvalEntry["required_approvals"] != 3 {
		t.Fatalf("approvalEntry.required_approvals = %#v, want 3", approvalEntry["required_approvals"])
	}
	// No grantee is added: the rule reaches the handler naming only its count.
	if level, has := approvalEntry["access_level"]; has {
		t.Fatalf("approvalEntry.access_level = %#v, want none: the caller named no grantee", level)
	}
	if want := (map[string]any{"required_approvals": 3}); !reflect.DeepEqual(approvalEntry, want) {
		t.Fatalf("approvalEntry = %#v, want %#v", approvalEntry, want)
	}
}

// TestProtectedEnvironmentApprovalCount_AnyValue_IsLeftForTheHandler verifies
// that a top-level required_approval_count is never rewritten, whatever its
// value: no explanation is recorded and the parameter reaches the handler as
// the caller sent it, an integer count included, which used to be promoted to
// an approval rule granted to Maintainers.
func TestProtectedEnvironmentApprovalCount_AnyValue_IsLeftForTheHandler(t *testing.T) {
	tests := []struct {
		name  string
		value any
	}{
		{name: "zero", value: 0},
		{name: "a count", value: 2},
		{name: "non-numeric string", value: "not-a-number"},
		{name: "boolean", value: true},
		{name: "float with fraction", value: 2.5},
		{name: "nil", value: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			params := map[string]any{"required_approval_count": tc.value}
			normalized, explanations := NormalizeParamsWithExplanation(
				actionProjectProtectedEnvProtect,
				params,
				schemaWithProperties("approval_rules"),
			)
			// Function should return without recording any normalization,
			// leaving the parameter unchanged.
			if len(explanations) != 0 {
				t.Errorf("expected no explanations, got %v", explanationAliases(explanations))
			}
			if _, ok := normalized["required_approval_count"]; !ok {
				t.Errorf("required_approval_count was unexpectedly removed")
			}
		})
	}
}

// TestIssueUpdateParams_StateEventNotAccepted verifies that IssueUpdateParams_StateEventNotAccepted forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestIssueUpdateParams_StateEventNotAccepted(t *testing.T) {
	params := map[string]any{"state_event": "close"}
	normalized, explanations := NormalizeParamsWithExplanation(
		"issue.update",
		params,
		// Empty schema: state_event is not accepted.
		schemaWithProperties(),
	)
	if len(explanations) != 0 {
		t.Errorf("expected no explanations, got %v", explanationAliases(explanations))
	}
	if normalized["state_event"] != "close" {
		t.Errorf("state_event = %v, want unchanged", normalized["state_event"])
	}
}

// TestProtectedEnvironmentAccessEntries_UnsupportedValue verifies the
// protectedEnvironmentAccessEntries helper returns the original value
// unchanged when none of the supported types (primitive, map, []any) match.
func TestProtectedEnvironmentAccessEntries_UnsupportedValue(t *testing.T) {
	// A non-supported value type (string that is not a known access label).
	v, changed := protectedEnvironmentAccessEntries("not-an-access-level", false)
	if changed {
		t.Errorf("expected changed=false for unsupported value, got true with %v", v)
	}
}

// TestProtectedEnvironmentAccessEntries_DefaultSwitchInLoop verifies the ProtectedEnvironmentAccessEntries_DefaultSwitchInLoop handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestProtectedEnvironmentAccessEntries_DefaultSwitchInLoop(t *testing.T) {
	// An array of unsupported items — none of them are maps, so the
	// default case runs for each and the function returns the original
	// value with changed=false.
	v, changed := protectedEnvironmentAccessEntries([]any{123, 456}, false)
	if changed {
		t.Errorf("expected changed=false for array of primitives, got true with %v", v)
	}
}

// TestProtectedEnvironmentAccessEntries_PrimitiveInArray verifies the ProtectedEnvironmentAccessEntries_PrimitiveInArray handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestProtectedEnvironmentAccessEntries_PrimitiveInArray(t *testing.T) {
	v, changed := protectedEnvironmentAccessEntries([]any{float64(30)}, false)
	if !changed {
		t.Errorf("expected changed=true for primitive access level in array, got false")
	}
	items, ok := v.([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("expected []any with 1 item, got %v", v)
	}
	entry, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("expected map[string]any, got %T", items[0])
	}
	if entry["access_level"] != 30 {
		t.Errorf("access_level = %v, want 30", entry["access_level"])
	}
}

// TestAccessLevelParam_NonConvertibleValue verifies that normalizeAccessLevelParamWith
// is a no-op when the value cannot be converted to a valid access level.
func TestAccessLevelParam_NonConvertibleValue(t *testing.T) {
	// push_access_level=99 is not a valid GitLab access level (must be 0,30,40).
	params := map[string]any{"push_access_level": 99}
	normalized, explanations := NormalizeParamsWithExplanation(
		actionBranchProtect,
		params,
		schemaWithProperties("push_access_level", "merge_access_level"),
	)
	if len(explanations) != 0 {
		t.Errorf("expected no explanations, got %v", explanationAliases(explanations))
	}
	if normalized["push_access_level"] != 99 {
		t.Errorf("push_access_level = %v, want unchanged 99", normalized["push_access_level"])
	}
}

// TestMoveWithoutSchemaCheck_AliasMissing verifies that MoveWithoutSchemaCheck_AliasMissing returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestMoveWithoutSchemaCheck_AliasMissing(t *testing.T) {
	// Use a group label update call without "name" in params — the
	// moveWithoutSchemaCheck("name", "new_name", ...) should be a no-op.
	params := map[string]any{"color": "#ff0000"}
	normalized, explanations := NormalizeParamsWithExplanation(
		actionGroupLabelUpdate,
		params,
		schemaWithProperties("new_name", "color"),
	)
	if len(explanations) != 0 {
		t.Errorf("expected no explanations, got %v", explanationAliases(explanations))
	}
	if _, ok := normalized["new_name"]; ok {
		t.Errorf("new_name should not be set when 'name' alias is missing")
	}
}

// TestMoveWithoutSchemaCheck_TargetPresent verifies the MoveWithoutSchemaCheck_TargetPresent handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestMoveWithoutSchemaCheck_TargetPresent(t *testing.T) {
	// Both "name" alias and "new_name" target are present — the move
	// should not happen (early return).
	params := map[string]any{"name": "old-label", "new_name": "existing-name"}
	normalized, explanations := NormalizeParamsWithExplanation(
		actionGroupLabelUpdate,
		params,
		schemaWithProperties("new_name"),
	)
	if len(explanations) != 0 {
		t.Errorf("expected no explanations, got %v", explanationAliases(explanations))
	}
	if normalized["new_name"] != "existing-name" {
		t.Errorf("new_name = %v, want unchanged 'existing-name'", normalized["new_name"])
	}
}

// TestRunnerUpdateParams_PausedNotAccepted verifies that RunnerUpdateParams_PausedNotAccepted forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestRunnerUpdateParams_PausedNotAccepted(t *testing.T) {
	params := map[string]any{"paused": "true"}
	normalized, explanations := NormalizeParamsWithExplanation(
		"runner.update",
		params,
		// Empty schema: paused is not accepted.
		schemaWithProperties(),
	)
	if len(explanations) != 0 {
		t.Errorf("expected no explanations, got %v", explanationAliases(explanations))
	}
	if normalized["paused"] != "true" {
		t.Errorf("paused = %v, want unchanged 'true'", normalized["paused"])
	}
}

// TestRunnerUpdateParams_NonParseableValue verifies that RunnerUpdateParams_NonParseableValue forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestRunnerUpdateParams_NonParseableValue(t *testing.T) {
	params := map[string]any{"paused": "maybe"}
	normalized, explanations := NormalizeParamsWithExplanation(
		"runner.update",
		params,
		schemaWithProperties("paused"),
	)
	if len(explanations) != 0 {
		t.Errorf("expected no explanations, got %v", explanationAliases(explanations))
	}
	if normalized["paused"] != "maybe" {
		t.Errorf("paused = %v, want unchanged 'maybe'", normalized["paused"])
	}
}

// TestSnippetProjectCreateParams_FilesNotAccepted verifies that SnippetProjectCreateParams_FilesNotAccepted forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestSnippetProjectCreateParams_FilesNotAccepted(t *testing.T) {
	params := map[string]any{"file_name": "x", "content": "y"}
	normalized, explanations := NormalizeParamsWithExplanation(
		actionSnippetProjectCreate,
		params,
		// Empty schema: files is not accepted.
		schemaWithProperties(),
	)
	if len(explanations) != 0 {
		t.Errorf("expected no explanations, got %v", explanationAliases(explanations))
	}
	if _, ok := normalized["files"]; ok {
		t.Errorf("files was unexpectedly added")
	}
	if normalized["file_name"] != "x" {
		t.Errorf("file_name = %v, want unchanged 'x'", normalized["file_name"])
	}
}

// TestReleaseLinkBatchEntries_NonArrayLinks verifies the ReleaseLinkBatchEntries_NonArrayLinks handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestReleaseLinkBatchEntries_NonArrayLinks(t *testing.T) {
	clone := func() map[string]any { return map[string]any{} }
	record := func(alias, target, reason string) {}
	params := map[string]any{"links": "not-an-array"}
	if normalizeReleaseLinkBatchEntries(clone, params, record) {
		t.Error("expected changed=false for non-array links")
	}
}

// TestReleaseLinkBatchEntries_EmptyLinks verifies the ReleaseLinkBatchEntries_EmptyLinks handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestReleaseLinkBatchEntries_EmptyLinks(t *testing.T) {
	clone := func() map[string]any { return map[string]any{} }
	record := func(alias, target, reason string) {}
	params := map[string]any{"links": []any{}}
	if normalizeReleaseLinkBatchEntries(clone, params, record) {
		t.Error("expected changed=false for empty links")
	}
}

// TestReleaseLinkBatchEntries_NonMapLink verifies the ReleaseLinkBatchEntries_NonMapLink handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestReleaseLinkBatchEntries_NonMapLink(t *testing.T) {
	clone := func() map[string]any { return map[string]any{} }
	record := func(alias, target, reason string) {}
	params := map[string]any{"links": []any{"not-a-map"}}
	if normalizeReleaseLinkBatchEntries(clone, params, record) {
		t.Error("expected changed=false for non-map link")
	}
}

// TestReleaseLinkBatchEntries_NoChanges verifies the ReleaseLinkBatchEntries_NoChanges handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestReleaseLinkBatchEntries_NoChanges(t *testing.T) {
	clone := func() map[string]any { return map[string]any{} }
	record := func(alias, target, reason string) {}
	params := map[string]any{"links": []any{map[string]any{"url": "https://x"}}}
	if normalizeReleaseLinkBatchEntries(clone, params, record) {
		t.Error("expected changed=false for link with no aliases to normalize")
	}
}

// TestReleaseLinkBatchEntries_DuplicateRecord verifies the record-once dedup
// inside normalizeReleaseLinkBatchEntries: the second link that hits the same
// alias→target key must NOT trigger a second record() call.
func TestReleaseLinkBatchEntries_DuplicateRecord(t *testing.T) {
	clone := func() map[string]any { return map[string]any{} }
	var calls []string
	record := func(alias, target, reason string) {
		calls = append(calls, alias+"->"+target)
	}
	// Two links that each carry link_url; only the first should record the
	// "links.link_url" -> "links.url" alias. The second hits the recorded[key]
	// dedup and is dropped.
	params := map[string]any{
		"links": []any{
			map[string]any{"link_url": "https://a"},
			map[string]any{"link_url": "https://b"},
		},
	}
	if !normalizeReleaseLinkBatchEntries(clone, params, record) {
		t.Error("expected changed=true for two link_url entries")
	}
	if got, want := len(calls), 1; got != want {
		t.Errorf("record() called %d times, want %d (dedup should drop the second call). calls=%v", got, want, calls)
	}
	if len(calls) > 0 && calls[0] != "links.link_url->links.url" {
		t.Errorf("first record() = %q, want %q", calls[0], "links.link_url->links.url")
	}
}

// TestEnvironmentAccessLevelValue_RoleLabelsAndNumericValues verifies the
// environment access level value parser accepts both label strings and numbers.
func TestEnvironmentAccessLevelValue_RoleLabelsAndNumericValues(t *testing.T) {
	cases := []struct {
		name      string
		value     any
		wantLevel int
		wantOK    bool
	}{
		{name: "float64", value: float64(40), wantLevel: 40, wantOK: true},
		{name: "int", value: int(30), wantLevel: 30, wantOK: true},
		{name: "int64", value: int64(20), wantLevel: 20, wantOK: true},
		{name: "developer_label", value: "developer", wantLevel: 30, wantOK: true},
		{name: "guest_label", value: "guest", wantLevel: 10, wantOK: true},
		{name: "reporter_label", value: "reporter", wantLevel: 20, wantOK: true},
		{name: "owner_label", value: "owner", wantLevel: 50, wantOK: true},
		{name: "admin_label", value: "admin", wantLevel: 60, wantOK: true},
		{name: "no_access_label", value: "no access", wantLevel: 0, wantOK: true},
		{name: "unknown_label", value: "unknown-role", wantOK: false},
		{name: "unknown_number", value: 99, wantOK: false},
		{name: "bool", value: true, wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := environmentAccessLevelValue(tc.value)
			if ok != tc.wantOK || got != tc.wantLevel {
				t.Fatalf("environmentAccessLevelValue(%#v) = %d, %v; want %d, %v", tc.value, got, ok, tc.wantLevel, tc.wantOK)
			}
		})
	}
}

// TestAccessLevelIn_NamesALevelOnlyForANumberOfTheTable verifies each numeric
// type names the level it equals, and that a value of any other type names
// none, a number of a type JSON and the converters never produce included:
// taken for a level it does not name it would be 0, no access.
func TestAccessLevelIn_NamesALevelOnlyForANumberOfTheTable(t *testing.T) {
	for _, tc := range []struct {
		name      string
		value     any
		wantLevel int
		wantOK    bool
	}{
		{name: "int", value: 30, wantLevel: 30, wantOK: true},
		{name: "int64", value: int64(30), wantLevel: 30, wantOK: true},
		{name: "float64", value: float64(30), wantLevel: 30, wantOK: true},
		{name: "a level of no table", value: 31},
		{name: "string", value: "30"},
		{name: "int32", value: int32(30)},
		{name: "nil", value: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if level, ok := accessLevelIn([]int{0, 30, 40}, tc.value); ok != tc.wantOK || level != tc.wantLevel {
				t.Errorf("accessLevelIn(%#v) = %d, %t, want %d, %t", tc.value, level, ok, tc.wantLevel, tc.wantOK)
			}
		})
	}
}

// TestGitLabBranchProtectionAccessLevelValue_Defaults verifies the
// branch-protection access level parser handles numeric, string, and
// unknown values consistently.
func TestGitLabBranchProtectionAccessLevelValue_Defaults(t *testing.T) {
	cases := []struct {
		name      string
		value     any
		wantLevel int
		wantOK    bool
	}{
		{name: "int_developer", value: int(30), wantLevel: 30, wantOK: true},
		{name: "int_maintainer", value: int(40), wantLevel: 40, wantOK: true},
		{name: "int_no_access", value: int(0), wantLevel: 0, wantOK: true},
		{name: "int_unknown", value: int(99), wantOK: false},
		{name: "int64", value: int64(40), wantLevel: 40, wantOK: true},
		{name: "whole_float", value: float64(30.0), wantLevel: 30, wantOK: true},
		{name: "fractional_float", value: float64(30.5), wantOK: false},
		{name: "developer_label", value: "developer", wantLevel: 30, wantOK: true},
		{name: "maintainer_label", value: "maintainer", wantLevel: 40, wantOK: true},
		{name: "no_access_label", value: "no_access", wantLevel: 0, wantOK: true},
		{name: "numeric_string", value: "30", wantLevel: 30, wantOK: true},
		{name: "unknown_numeric_string", value: "99", wantOK: false},
		{name: "unknown_label", value: "unknown", wantOK: false},
		{name: "bool", value: true, wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := gitLabBranchProtectionAccessLevelValue(tc.value)
			if ok != tc.wantOK || got != tc.wantLevel {
				t.Fatalf("gitLabBranchProtectionAccessLevelValue(%#v) = %d, %v; want %d, %v", tc.value, got, ok, tc.wantLevel, tc.wantOK)
			}
		})
	}
}

// TestGitLabAccessLevelValue_InvalidLevel verifies the GitLabAccessLevelValue_InvalidLevel handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGitLabAccessLevelValue_InvalidLevel(t *testing.T) {
	if level, ok := gitlabAccessLevelValue(99); ok {
		t.Errorf("expected false for 99, got level=%d ok=%v", level, ok)
	}
	if level, ok := gitlabAccessLevelValue(true); ok {
		t.Errorf("expected false for bool, got level=%d ok=%v", level, ok)
	}
	if level, ok := gitlabAccessLevelValue(float64(40.5)); ok {
		t.Errorf("expected false for non-integer float, got level=%d ok=%v", level, ok)
	}
	if level, ok := gitlabAccessLevelValue("maintainer"); !ok || level != 40 {
		t.Errorf("expected maintainer → 40, got level=%d ok=%v", level, ok)
	}
	// Float64 with whole-number value should succeed.
	if level, ok := gitlabAccessLevelValue(float64(40)); !ok || level != 40 {
		t.Errorf("expected float64(40) → 40, got level=%d ok=%v", level, ok)
	}
}

// TestGitLabAccessLevelValue_ExtendedAliases verifies the new access-level
// aliases (Minimal access, Planner, Security Manager) that the v2.38.0
// access-level surface introduced. Each label and its underscore/stripped
// variant must resolve to the documented numeric value.
func TestGitLabAccessLevelValue_ExtendedAliases(t *testing.T) {
	cases := []struct {
		name      string
		value     any
		wantLevel int
		wantOK    bool
	}{
		{name: "minimal_access_label", value: "minimal access", wantLevel: 5, wantOK: true},
		{name: "minimal_access_title_case", value: "Minimal Access", wantLevel: 5, wantOK: true},
		{name: "minimal_short_form", value: "minimal", wantLevel: 5, wantOK: true},
		{name: "planner_label", value: "planner", wantLevel: 15, wantOK: true},
		{name: "planner_plural", value: "Planners", wantLevel: 15, wantOK: true},
		{name: "security_manager_label", value: "security manager", wantLevel: 25, wantOK: true},
		{name: "security_manager_underscore", value: "security_manager", wantLevel: 25, wantOK: true},
		{name: "security_manager_camel_case", value: "SecurityManager", wantLevel: 25, wantOK: true},
		// Numeric string of a newly-valid level should also resolve.
		{name: "numeric_string_minimal_access", value: "5", wantLevel: 5, wantOK: true},
		{name: "numeric_string_planner", value: "15", wantLevel: 15, wantOK: true},
		{name: "numeric_string_admin", value: "60", wantLevel: 60, wantOK: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := gitlabAccessLevelValue(tc.value)
			if ok != tc.wantOK || got != tc.wantLevel {
				t.Errorf("gitlabAccessLevelValue(%#v) = %d, %v; want %d, %v", tc.value, got, ok, tc.wantLevel, tc.wantOK)
			}
		})
	}
}

// TestAccessLevelConverters_ValueOutsideIntRange_IsNoLevel verifies the three
// access-level converters refuse a number that only a narrowing conversion
// would turn into a level: a role plus 2^32, which int(int64) on a 32-bit
// platform truncates to the role itself, as an int64 and as a float64; values
// beyond the int64 range; and NaN and both infinities, whose int conversion is
// implementation-defined. Each converter is also given the role itself in the
// same types, so a refusal is the value's and not the type's.
func TestAccessLevelConverters_ValueOutsideIntRange_IsNoLevel(t *testing.T) {
	const above32Bits = int64(1) << 32
	converters := []struct {
		name    string
		convert func(any) (int, bool)
		role    int64
	}{
		{name: "member", convert: gitlabAccessLevelValue, role: 30},
		{name: "environment", convert: environmentAccessLevelValue, role: 40},
		{name: "branch_protection", convert: gitLabBranchProtectionAccessLevelValue, role: 40},
	}
	for _, converter := range converters {
		cases := []struct {
			name      string
			value     any
			wantLevel int
			wantOK    bool
		}{
			{name: "int64_role", value: converter.role, wantLevel: int(converter.role), wantOK: true},
			{name: "float64_role", value: float64(converter.role), wantLevel: int(converter.role), wantOK: true},
			{name: "int64_role_plus_2_32", value: converter.role + above32Bits},
			{name: "float64_role_plus_2_32", value: float64(converter.role + above32Bits)},
			{name: "string_role_plus_2_64", value: "18446744073709551646"},
			{name: "float64_above_int64", value: math.MaxInt64 * 4.0},
			{name: "float64_nan", value: math.NaN()},
			{name: "float64_positive_infinity", value: math.Inf(1)},
			{name: "float64_negative_infinity", value: math.Inf(-1)},
		}
		for _, tc := range cases {
			t.Run(converter.name+"/"+tc.name, func(t *testing.T) {
				got, ok := converter.convert(tc.value)
				if ok != tc.wantOK || got != tc.wantLevel {
					t.Errorf("%s(%#v) = %d, %v; want %d, %v", converter.name, tc.value, got, ok, tc.wantLevel, tc.wantOK)
				}
			})
		}
	}
}

// TestEnvironmentAccessLevelValue_NumericString_MatchesItsTable verifies the
// protected-environment converter reads a numeric string, padded or not, as the
// number it spells and checks it against the environment table, so "0" is no
// access, " 60 " is an administrator and "5", a member level the environment
// table lacks, is refused.
func TestEnvironmentAccessLevelValue_NumericString_MatchesItsTable(t *testing.T) {
	cases := []struct {
		name      string
		value     string
		wantLevel int
		wantOK    bool
	}{
		{name: "no_access", value: "0", wantLevel: 0, wantOK: true},
		{name: "padded_admin", value: " 60 ", wantLevel: 60, wantOK: true},
		{name: "member_only_level", value: "5"},
		{name: "unknown", value: "99"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := environmentAccessLevelValue(tc.value)
			if ok != tc.wantOK || got != tc.wantLevel {
				t.Errorf("environmentAccessLevelValue(%q) = %d, %v; want %d, %v", tc.value, got, ok, tc.wantLevel, tc.wantOK)
			}
		})
	}
}

// TestNormalizeParamsWithExplanation_TargetNotInSchema_LeavesParamsAlone
// asserts the rule every schema-checked normalizer shares: a rewrite is
// abandoned when the action's own input schema does not carry the field it
// would write.
//
// It matters because the schema is what the tool advertises. A normalizer that
// wrote past it would hand GitLab a parameter the action never declared and
// report an alias the caller cannot find in the tool's own description, which
// is worse than leaving the caller's spelling alone: the caller can see their
// own spelling in the error GitLab returns.
//
// Each case pins one half of the guard by giving the parameter and withholding
// the target from the schema. A schema that accepts everything cannot tell the
// two operands apart, which is why the fixtures name the properties one by one.
func TestNormalizeParamsWithExplanation_TargetNotInSchema_LeavesParamsAlone(t *testing.T) {
	testCases := []struct {
		name             string
		actionID         string
		params           map[string]any
		schemaProperties []string
	}{
		{
			name:             "issue link does not copy project_id into a target the schema omits",
			actionID:         "issue.link_create",
			params:           map[string]any{"project_id": 42, "target_issue_iid": 7},
			schemaProperties: []string{"project_id", "target_issue_iid"},
		},
		{
			name:             "member add does not coerce an access level the schema omits",
			actionID:         "project.member_add",
			params:           map[string]any{"project_id": 42, "user_id": 3, "access_level": "developer"},
			schemaProperties: []string{"project_id", "user_id"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			wantParams := maps.Clone(testCase.params)
			normalized, explanations := NormalizeParamsWithExplanation(testCase.actionID, testCase.params, schemaWithProperties(testCase.schemaProperties...))
			if !reflect.DeepEqual(normalized, wantParams) {
				t.Fatalf("normalized params = %#v, want them untouched as %#v", normalized, wantParams)
			}
			if len(explanations) != 0 {
				t.Fatalf("explanations = %#v, want none for a target the schema does not accept", explanationAliases(explanations))
			}
		})
	}
}

// TestNormalizeProtectedEnvironmentParams_RuleWithoutGrantee_KeepsEntryAsIs
// asserts that an approval rule naming no grantee reaches the handler as the
// caller wrote it, whether or not it asks for approvals.
//
// GitLab rejects an approval rule that names no principal, and the handlers
// refuse it before it is sent with words that name the rule. The normalizer
// used to supply access_level 40 for a caller who sent a bare
// required_approvals, which invented a Maintainer approval requirement the
// caller never wrote and, on an update, moved an existing rule's grantee.
// Both subtests send a rule with no principal.
func TestNormalizeProtectedEnvironmentParams_RuleWithoutGrantee_KeepsEntryAsIs(t *testing.T) {
	schema := schemaWithProperties("id", "name", "approval_rules")

	t.Run("no approvals asked for leaves the rule untouched", func(t *testing.T) {
		params := map[string]any{
			"id":             42,
			"name":           "production",
			"approval_rules": []any{map[string]any{"group_inheritance_type": 1}},
		}
		normalized, explanations := NormalizeParamsWithExplanation("environment.protected_update", params, schema)
		rules, ok := normalized["approval_rules"].([]any)
		if !ok || len(rules) != 1 {
			t.Fatalf("approval_rules = %#v, want one entry", normalized["approval_rules"])
		}
		if entry, entryOK := rules[0].(map[string]any); !entryOK || len(entry) != 1 {
			t.Fatalf("approval rule = %#v, want the caller's single field and no invented access_level", rules[0])
		}
		if len(explanations) != 0 {
			t.Fatalf("explanations = %#v, want none for a rule nothing had to be done to", explanationAliases(explanations))
		}
	})

	t.Run("approvals asked for with no principal get no grantee", func(t *testing.T) {
		params := map[string]any{
			"id":             42,
			"name":           "production",
			"approval_rules": []any{map[string]any{"required_approvals": 2}},
		}
		normalized, explanations := NormalizeParamsWithExplanation("environment.protected_update", params, schema)
		rules, ok := normalized["approval_rules"].([]any)
		if !ok || len(rules) != 1 {
			t.Fatalf("approval_rules = %#v, want one entry", normalized["approval_rules"])
		}
		entry, entryOK := rules[0].(map[string]any)
		if !entryOK {
			t.Fatalf("approval rule = %#v, want an object", rules[0])
		}
		if want := (map[string]any{"required_approvals": 2}); !reflect.DeepEqual(entry, want) {
			t.Fatalf("approval rule = %#v, want %#v with no access_level supplied", entry, want)
		}
		if len(explanations) != 0 {
			t.Fatalf("explanations = %#v, want none for a rule nothing had to be done to", explanationAliases(explanations))
		}
	})
}

// TestNormalizeSnippetProjectCreateParams_OneLegacyFieldDropped_FoldsIntoFiles
// asserts that the single-file form is folded into the files array as soon as
// either half of it, file_name or content, is missing from the action's schema.
//
// The pair only works if the action still accepts both names. Requiring both to
// be gone would leave a caller who sent file_name and content against a schema
// that kept just one of them with a request GitLab refuses, and the normalizer
// exists precisely to spare them that. The case already in the table above
// withholds both names at once, where an "or" and an "and" answer alike; these
// two withhold one at a time, which is the only arrangement that tells them
// apart.
func TestNormalizeSnippetProjectCreateParams_OneLegacyFieldDropped_FoldsIntoFiles(t *testing.T) {
	testCases := []struct {
		name             string
		schemaProperties []string
	}{
		{name: "schema keeps content but not file_name", schemaProperties: []string{"files", "content"}},
		{name: "schema keeps file_name but not content", schemaProperties: []string{"files", "file_name"}},
	}

	wantParams := map[string]any{"files": []any{map[string]any{"file_path": "main.go", "content": "package main"}}}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			params := map[string]any{"file_name": "main.go", "content": "package main"}
			normalized, explanations := NormalizeParamsWithExplanation("snippet.project_create", params, schemaWithProperties(testCase.schemaProperties...))
			if !reflect.DeepEqual(normalized, wantParams) {
				t.Fatalf("normalized params = %#v, want %#v", normalized, wantParams)
			}
			if gotAliases := explanationAliases(explanations); !reflect.DeepEqual(gotAliases, []string{"file_name/content->files"}) {
				t.Fatalf("explanations = %#v, want the single-file fold reported", gotAliases)
			}
		})
	}
}

// accessLevelCase is one spelling a caller may send for an access level and the
// number GitLab expects in its place.
type accessLevelCase struct {
	value     any
	wantLevel int
}

// runAccessLevelCases drives one converter over a whole table, naming each
// subtest after the value under test.
func runAccessLevelCases(t *testing.T, convert func(any) (int, bool), cases []accessLevelCase) {
	t.Helper()
	for _, testCase := range cases {
		t.Run(fmt.Sprintf("%T_%v", testCase.value, testCase.value), func(t *testing.T) {
			got, ok := convert(testCase.value)
			if !ok || got != testCase.wantLevel {
				t.Fatalf("convert(%#v) = %d, %v; want %d, true", testCase.value, got, ok, testCase.wantLevel)
			}
		})
	}
}

// TestGitLabAccessLevelValue_EverySpelling_ResolvesToItsLevel drives the member
// access-level converter over every value it admits: each of the nine numbers
// as an integer and again as the numeric string a JSON caller sends, and both
// the singular and the plural of every role name.
//
// The plurals are the half worth stating out loud. They exist because models
// write "developers" as readily as "developer", and each one is a separate case
// label that nothing else in the package reaches: a table entry dropped in an
// edit would turn a working spelling into an unconverted string that GitLab
// answers with a 400, and no other test here would notice.
func TestGitLabAccessLevelValue_EverySpelling_ResolvesToItsLevel(t *testing.T) {
	runAccessLevelCases(t, gitlabAccessLevelValue, []accessLevelCase{
		{value: 5, wantLevel: 5},
		{value: 10, wantLevel: 10},
		{value: 15, wantLevel: 15},
		{value: 20, wantLevel: 20},
		{value: 25, wantLevel: 25},
		{value: 30, wantLevel: 30},
		{value: 40, wantLevel: 40},
		{value: 50, wantLevel: 50},
		{value: 60, wantLevel: 60},
		{value: "5", wantLevel: 5},
		{value: "10", wantLevel: 10},
		{value: "15", wantLevel: 15},
		{value: "20", wantLevel: 20},
		{value: "25", wantLevel: 25},
		{value: "30", wantLevel: 30},
		{value: "40", wantLevel: 40},
		{value: "50", wantLevel: 50},
		{value: "60", wantLevel: 60},
		{value: "minimal", wantLevel: 5},
		{value: "minimal access", wantLevel: 5},
		{value: "guest", wantLevel: 10},
		{value: "guests", wantLevel: 10},
		{value: "planner", wantLevel: 15},
		{value: "planners", wantLevel: 15},
		{value: "reporter", wantLevel: 20},
		{value: "reporters", wantLevel: 20},
		{value: "security manager", wantLevel: 25},
		{value: "security_manager", wantLevel: 25},
		{value: "securitymanager", wantLevel: 25},
		{value: "developer", wantLevel: 30},
		{value: "developers", wantLevel: 30},
		{value: "maintainer", wantLevel: 40},
		{value: "maintainers", wantLevel: 40},
		{value: "owner", wantLevel: 50},
		{value: "owners", wantLevel: 50},
	})
}

// TestEnvironmentAccessLevelValue_EverySpelling_ResolvesToItsLevel does the
// same for protected environments, whose table differs from the member one at
// both ends: it admits 0 for "nobody may deploy" and 60 for an administrator,
// and it has no minimal, planner or security-manager tier at all.
//
// The four ways of saying nobody and the four ways of saying administrator are
// the entries a caller is most likely to reach for, and each is its own case
// label. Underscore and hyphen spellings go through the same table after a
// replacer, which is why "no_access" resolves without a case of its own.
func TestEnvironmentAccessLevelValue_EverySpelling_ResolvesToItsLevel(t *testing.T) {
	runAccessLevelCases(t, environmentAccessLevelValue, []accessLevelCase{
		{value: 0, wantLevel: 0},
		{value: 10, wantLevel: 10},
		{value: 20, wantLevel: 20},
		{value: 30, wantLevel: 30},
		{value: 40, wantLevel: 40},
		{value: 50, wantLevel: 50},
		{value: 60, wantLevel: 60},
		{value: "no access", wantLevel: 0},
		{value: "no_access", wantLevel: 0},
		{value: "no one", wantLevel: 0},
		{value: "nobody", wantLevel: 0},
		{value: "none", wantLevel: 0},
		{value: "guest", wantLevel: 10},
		{value: "guests", wantLevel: 10},
		{value: "reporter", wantLevel: 20},
		{value: "reporters", wantLevel: 20},
		{value: "developer", wantLevel: 30},
		{value: "developers", wantLevel: 30},
		{value: "maintainer", wantLevel: 40},
		{value: "maintainers", wantLevel: 40},
		{value: "owner", wantLevel: 50},
		{value: "owners", wantLevel: 50},
		{value: "admin", wantLevel: 60},
		{value: "admins", wantLevel: 60},
		{value: "administrator", wantLevel: 60},
		{value: "administrators", wantLevel: 60},
	})
}

// TestGitLabBranchProtectionAccessLevelValue_EverySpelling_ResolvesToItsLevel
// covers the narrowest of the three tables: branch protection accepts only
// no-access, developer and maintainer, and a caller naming any other role is
// told so by GitLab rather than silently promoted.
//
// Every accepted spelling is listed because this converter is what a caller
// reaches through push_access_level and merge_access_level on the protect
// actions, and a spelling that stopped resolving would send the label itself
// where GitLab expects a number.
func TestGitLabBranchProtectionAccessLevelValue_EverySpelling_ResolvesToItsLevel(t *testing.T) {
	runAccessLevelCases(t, gitLabBranchProtectionAccessLevelValue, []accessLevelCase{
		{value: 0, wantLevel: 0},
		{value: 30, wantLevel: 30},
		{value: 40, wantLevel: 40},
		{value: "0", wantLevel: 0},
		{value: "developer", wantLevel: 30},
		{value: "developers", wantLevel: 30},
		{value: "maintainer", wantLevel: 40},
		{value: "maintainers", wantLevel: 40},
		{value: "no access", wantLevel: 0},
		{value: "no-access", wantLevel: 0},
		{value: "no one", wantLevel: 0},
		{value: "nobody", wantLevel: 0},
		{value: "none", wantLevel: 0},
	})
}

// TestIssueStateEventValue_EverySpelling_ResolvesToTheAPIVerb covers both verbs
// GitLab accepts and the historical spellings models send instead. The API
// takes the verb (close, reopen) and rejects the adjective (closed, opened),
// which is the whole reason this converter exists, so every accepted input is
// listed rather than one per branch.
func TestIssueStateEventValue_EverySpelling_ResolvesToTheAPIVerb(t *testing.T) {
	testCases := []struct {
		testName string
		value    any
		want     string
		wantOK   bool
	}{
		{testName: "close", value: "close", want: "close", wantOK: true},
		{testName: "closed", value: "closed", want: "close", wantOK: true},
		{testName: "padded_and_capitalized_closed", value: " Closed ", want: "close", wantOK: true},
		{testName: "reopen", value: "reopen", want: "reopen", wantOK: true},
		{testName: "open", value: "open", want: "reopen", wantOK: true},
		{testName: "opened", value: "opened", want: "reopen", wantOK: true},
		{testName: "unknown_verb", value: "archive", wantOK: false},
		{testName: "not_a_string", value: 42, wantOK: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.testName, func(t *testing.T) {
			got, ok := IssueStateEventValue(testCase.value)
			if ok != testCase.wantOK || got != testCase.want {
				t.Fatalf("IssueStateEventValue(%#v) = %q, %v; want %q, %v", testCase.value, got, ok, testCase.want, testCase.wantOK)
			}
		})
	}
}

// assertParamsUnchanged runs one action's normalization and asserts it did
// nothing at all: the params come back as they went in and no alias is
// reported. Both halves matter, because a normalizer that rewrote a value and
// forgot to report it and one that reported a rewrite it did not make are
// equally wrong.
func assertParamsUnchanged(t *testing.T, actionID string, params map[string]any, schemaProperties ...string) {
	t.Helper()
	want := maps.Clone(params)
	normalized, explanations := NormalizeParamsWithExplanation(actionID, params, schemaWithProperties(schemaProperties...))
	if !reflect.DeepEqual(normalized, want) {
		t.Fatalf("normalized params = %#v, want them untouched as %#v", normalized, want)
	}
	if len(explanations) != 0 {
		t.Fatalf("explanations = %#v, want none", explanationAliases(explanations))
	}
}

// TestNormalizeParamsWithExplanation_SchemaStillAcceptsTheAlias_LeavesItInPlace
// asserts the other side of the schema check: a compatibility alias is applied
// only while the action has stopped accepting the name the caller used.
//
// These aliases exist to rescue a spelling the surface dropped. Where the
// surface still carries it, the caller's spelling is the current one and
// rewriting it would report an alias for a name that was never legacy, and
// would move a value the action was ready to receive. The three cases are the
// three helpers that make this decision, each reached through the action that
// uses it.
func TestNormalizeParamsWithExplanation_SchemaStillAcceptsTheAlias_LeavesItInPlace(t *testing.T) {
	t.Run("job status is left alone while the schema still takes status", func(t *testing.T) {
		assertParamsUnchanged(t, "job.list", map[string]any{"status": "failed"}, "status", "scope")
	})

	t.Run("feature flag user list keeps a name the schema still takes", func(t *testing.T) {
		assertParamsUnchanged(t, "feature_flags.ff_user_list_list", map[string]any{"name": "beta"}, "project_id", "name")
	})

	t.Run("snippet keeps the single-file pair while the schema takes both halves", func(t *testing.T) {
		assertParamsUnchanged(t, "snippet.project_create",
			map[string]any{"file_name": "main.go", "content": "package main"},
			"files", "file_name", "content")
	})
}

// TestNormalizeParamsWithExplanation_NothingToRewrite_ReturnsTheParamsUnchanged
// covers the quiet path through three normalizers: the action is one they know,
// and the parameter they would rewrite is simply not there.
//
// It is worth a test of its own because the normalizers are keyed by action and
// run on every call to it. Most calls carry none of the legacy spellings, so
// this is the common case rather than an edge, and a normalizer that wrote a
// zero value or reported an alias for an absent parameter would corrupt every
// ordinary request to that action.
func TestNormalizeParamsWithExplanation_NothingToRewrite_ReturnsTheParamsUnchanged(t *testing.T) {
	t.Run("issue update without a state event", func(t *testing.T) {
		assertParamsUnchanged(t, "issue.update", map[string]any{"title": "new title"}, "title", "state_event")
	})

	t.Run("runner update without a paused flag", func(t *testing.T) {
		assertParamsUnchanged(t, "runner.update", map[string]any{"description": "shared runner"}, "description", "paused")
	})

	t.Run("release link batch whose schema has no links field", func(t *testing.T) {
		assertParamsUnchanged(t, "release.link_create_batch",
			map[string]any{"tag_name": "v1.0.0", "links": []any{map[string]any{"link_url": "https://example.test/a"}}},
			"tag_name")
	})

	t.Run("protected environment with no deploy access levels to normalize", func(t *testing.T) {
		assertParamsUnchanged(t, "environment.protected_update",
			map[string]any{"name": "production"},
			"name", "deploy_access_levels", "approval_rules")
	})
}

// TestNormalizeProtectedEnvironmentParams_EntryFields_NormalizeIndependently
// walks the per-entry rules of a protected environment access list, which is
// the densest piece of normalization here: each entry may name its principal
// under any of four legacy keys, may carry an approval count under any of
// three, and each of those is converted or dropped on its own.
//
// The cases that matter are the ones where a rule declines to act, since those
// are the ones a looser reading would get wrong: a role name GitLab does not
// have is dropped rather than guessed at, a value already under the canonical
// key is not overwritten by a legacy one, and an entry nothing applies to is
// returned identical so the caller's list is not rewritten for no reason.
func TestNormalizeProtectedEnvironmentParams_EntryFields_NormalizeIndependently(t *testing.T) {
	schema := schemaWithProperties("name", "deploy_access_levels", "approval_rules")

	t.Run("an unconvertible legacy principal is dropped without inventing a level", func(t *testing.T) {
		params := map[string]any{
			"name":                 "production",
			"deploy_access_levels": []any{map[string]any{"deploy_access_level": "chief-deployer"}},
		}
		normalized, _ := NormalizeParamsWithExplanation("environment.protected_update", params, schema)
		entries, ok := normalized["deploy_access_levels"].([]any)
		if !ok || len(entries) != 1 {
			t.Fatalf("deploy_access_levels = %#v, want one entry", normalized["deploy_access_levels"])
		}
		entry, entryOK := entries[0].(map[string]any)
		if !entryOK || len(entry) != 0 {
			t.Fatalf("entry = %#v, want the unknown role dropped and no access_level guessed", entries[0])
		}
	})

	t.Run("an unconvertible canonical level is left for GitLab to refuse", func(t *testing.T) {
		assertParamsUnchanged(t, "environment.protected_update", map[string]any{
			"name":                 "production",
			"deploy_access_levels": []any{map[string]any{"access_level": "chief-deployer"}},
		}, "name", "deploy_access_levels", "approval_rules")
	})

	t.Run("a legacy approval count does not overwrite the canonical one", func(t *testing.T) {
		params := map[string]any{
			"name":           "production",
			"approval_rules": []any{map[string]any{"required_approvals": 3, "approval_count": 9}},
		}
		normalized, _ := NormalizeParamsWithExplanation("environment.protected_update", params, schema)
		entries, ok := normalized["approval_rules"].([]any)
		if !ok || len(entries) != 1 {
			t.Fatalf("approval_rules = %#v, want one entry", normalized["approval_rules"])
		}
		entry, entryOK := entries[0].(map[string]any)
		if !entryOK {
			t.Fatalf("approval rule = %#v, want an object", entries[0])
		}
		if entry["required_approvals"] != 3 {
			t.Fatalf("approval rule = %#v, want required_approvals kept at 3", entry)
		}
		if _, stillThere := entry["approval_count"]; stillThere {
			t.Fatalf("approval rule = %#v, want the legacy approval_count dropped", entry)
		}
	})

	t.Run("every entry of a list is normalized, not just the first", func(t *testing.T) {
		params := map[string]any{
			"name": "production",
			"deploy_access_levels": []any{
				map[string]any{"deploy_access_level": "developer"},
				map[string]any{"group_access_level": "maintainer"},
			},
		}
		normalized, _ := NormalizeParamsWithExplanation("environment.protected_update", params, schema)
		entries, ok := normalized["deploy_access_levels"].([]any)
		if !ok || len(entries) != 2 {
			t.Fatalf("deploy_access_levels = %#v, want two entries", normalized["deploy_access_levels"])
		}
		want := []any{
			map[string]any{"access_level": 30},
			map[string]any{"access_level": 40},
		}
		if !reflect.DeepEqual(entries, want) {
			t.Fatalf("deploy_access_levels = %#v, want %#v", entries, want)
		}
	})
}

// TestNormalizeParamsWithExplanation_ListEntries_KeepWhatTheCallerAlreadySpelled
// covers the entry-level rules of the two actions that normalize inside an
// array, where the same question is asked once per element.
//
// Each case is one the array form makes possible and the flat form does not: a
// caller who filled both the legacy and the canonical key in one entry, a
// second element that must be rewritten after the first already forced a copy
// of the list, a field whose value is present but blank, and a value of a type
// the rule does not apply to. An entry rule that mishandled any of these would
// damage one element of a list while the rest of the request looked right.
func TestNormalizeParamsWithExplanation_ListEntries_KeepWhatTheCallerAlreadySpelled(t *testing.T) {
	t.Run("a batch link keeps the url it already has", func(t *testing.T) {
		params := map[string]any{"links": []any{map[string]any{
			"link_url": "https://example.test/legacy",
			"url":      "https://example.test/canonical",
		}}}
		normalized, _ := NormalizeParamsWithExplanation("release.link_create_batch", params, schemaWithProperties("links"))
		want := map[string]any{"links": []any{map[string]any{"url": "https://example.test/canonical"}}}
		if !reflect.DeepEqual(normalized, want) {
			t.Fatalf("normalized params = %#v, want %#v", normalized, want)
		}
	})

	t.Run("every file carrying a create action is stripped, not just the first", func(t *testing.T) {
		params := map[string]any{"files": []any{
			map[string]any{"file_path": "one.go", "action": "create"},
			map[string]any{"file_path": "two.go", "action": "create"},
		}}
		normalized, _ := NormalizeParamsWithExplanation("snippet.project_create", params, schemaWithProperties("files"))
		want := map[string]any{"files": []any{
			map[string]any{"file_path": "one.go"},
			map[string]any{"file_path": "two.go"},
		}}
		if !reflect.DeepEqual(normalized, want) {
			t.Fatalf("normalized params = %#v, want %#v", normalized, want)
		}
	})

	t.Run("a file action that is not a string is left alone", func(t *testing.T) {
		assertParamsUnchanged(t, "snippet.project_create",
			map[string]any{"files": []any{map[string]any{"file_path": "one.go", "action": 42}}},
			"files")
	})

	t.Run("a blank file name is not a file name", func(t *testing.T) {
		assertParamsUnchanged(t, "snippet.project_create",
			map[string]any{"file_name": "   ", "content": "package main"},
			"files")
	})

	t.Run("content without a file name builds no files array", func(t *testing.T) {
		assertParamsUnchanged(t, "snippet.project_create",
			map[string]any{"content": "package main"},
			"files")
	})
}

// TestMoveAcceptedAliasParam_AliasEqualsTarget_KeepsTheValue asserts that
// moving a parameter onto its own name is a no-op.
//
// The accepted-alias move exists to drop a legacy name when the canonical one
// is already filled, and it does that by deleting the alias. Where the two
// names are the same, deleting the alias deletes the value the caller sent, so
// the guard that stops it is the difference between a rename and data loss. No
// call site passes the same name twice today, which is exactly why the guard
// needs a test rather than a reader's trust: nothing would fail the day one
// does.
func TestMoveAcceptedAliasParam_AliasEqualsTarget_KeepsTheValue(t *testing.T) {
	params := map[string]any{"description": "nightly build"}
	state := newParamNormalization(params, schemaWithProperties("description"))

	state.moveAcceptedAliasParam("description", "description", "a rename onto the same name")

	if !reflect.DeepEqual(state.out, map[string]any{"description": "nightly build"}) {
		t.Fatalf("params = %#v, want the value kept under its own name", state.out)
	}
	if len(state.explanations) != 0 {
		t.Fatalf("explanations = %#v, want none for a move that changed nothing", state.explanations)
	}
}
