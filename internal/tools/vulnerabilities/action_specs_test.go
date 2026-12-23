// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go contains integration tests for the vulnerability tool
// closures in ActionSpecs routes with a mock GitLab API.
package vulnerabilities

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const registerVulnListGQL = `{
	"project": {
		"vulnerabilities": {
			"nodes": [{
				"id": "gid://gitlab/Vulnerability/42",
				"title": "SQL Injection",
				"severity": "CRITICAL",
				"state": "DETECTED",
				"reportType": "SAST",
				"detectedAt": "2026-01-15T10:00:00Z",
				"primaryIdentifier": {"name": "CWE-89", "externalType": "cwe", "externalId": "89", "url": ""},
				"scanner": {"name": "semgrep", "vendor": "GitLab"},
				"project": {"id": "gid://gitlab/Project/1", "name": "proj", "fullPath": "g/p"}
			}],
			"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "", "startCursor": ""}
		}
	}
}`

const registerVulnGetGQL = `{
	"vulnerability": {
		"id": "gid://gitlab/Vulnerability/42",
		"title": "SQL Injection",
		"description": "Vulnerable to SQL injection",
		"severity": "CRITICAL",
		"state": "DETECTED",
		"reportType": "SAST",
		"detectedAt": "2026-01-15T10:00:00Z",
		"primaryIdentifier": {"name": "CWE-89", "externalType": "cwe", "externalId": "89", "url": ""},
		"identifiers": [{"name": "CWE-89", "externalType": "cwe", "externalId": "89", "url": ""}],
		"scanner": {"name": "semgrep", "vendor": "GitLab"},
		"project": {"id": "gid://gitlab/Project/1", "name": "proj", "fullPath": "g/p"},
		"location": {},
		"issueLinks": {"nodes": []},
		"mergeRequest": null
	}
}`

const registerMutationGQL = `{
	"vulnerabilityDismiss": {
		"vulnerability": {
			"id": "gid://gitlab/Vulnerability/42",
			"title": "SQL Injection",
			"severity": "CRITICAL",
			"state": "DISMISSED",
			"reportType": "SAST",
			"detectedAt": "2026-01-15T10:00:00Z",
			"primaryIdentifier": {"name": "CWE-89", "externalType": "cwe", "externalId": "89", "url": ""},
			"scanner": {"name": "semgrep", "vendor": "GitLab"}
		},
		"errors": []
	}
}`

const registerSeverityCountGQL = `{
	"project": {
		"vulnerabilitySeveritiesCount": {
			"critical": 5, "high": 12, "medium": 23, "low": 8, "info": 3, "unknown": 1
		}
	}
}`

const registerSecuritySummaryGQL = `{
	"project": {
		"pipeline": {
			"securityReportSummary": {
				"sast": {"vulnerabilitiesCount": 10, "scannedResourcesCount": 150, "scannedResourcesCsvPath": ""},
				"dast": {"vulnerabilitiesCount": 3, "scannedResourcesCount": 50, "scannedResourcesCsvPath": ""}
			}
		}
	}
}`

// TestActionSpecs_Metadata verifies vulnerability action spec metadata.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	specs := ActionSpecs(client)
	// The eight GraphQL actions, the list and the count over a group and over
	// the instance Security Dashboard, the nineteen REST ones R-ROUTE's fifth
	// wave added (issue 1617) and the creation from a finding.
	if len(specs) != 32 {
		t.Fatalf("len(ActionSpecs) = %d, want 32", len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "vulnerabilities" || spec.IndividualTool.Name == "" {
			t.Fatalf("unexpected ActionSpec metadata: %+v", spec)
		}
	}
}

// TestActionSpecs_DiscoveryMetadata verifies every vulnerability action spec
// carries non-generic discovery metadata: an action-specific Usage, aliases
// beyond the tool name, canonical RelatedActions cross-links, and an
// individual-tool description in the "Returns: … See also: …" form.
func TestActionSpecs_DiscoveryMetadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for _, spec := range ActionSpecs(client) {
		t.Run(spec.IndividualTool.Name, func(t *testing.T) {
			assertDiscoveryMetadata(t, spec)
		})
	}
}

// assertDiscoveryMetadata fails the test if spec lacks non-generic Usage,
// aliases beyond the tool name, canonical RelatedActions, or a
// "Returns: … See also: …" individual-tool description.
func assertDiscoveryMetadata(t *testing.T, spec toolutil.ActionSpec) {
	t.Helper()
	const genericUsage = "Use to execute vulnerabilities domain action."
	tool := spec.IndividualTool.Name
	if spec.Usage == "" || spec.Usage == genericUsage {
		t.Fatalf("%s: generic or empty Usage: %q", tool, spec.Usage)
	}
	if len(spec.Aliases) == 0 {
		t.Fatalf("%s: no Aliases", tool)
	}
	for _, alias := range spec.Aliases {
		if alias == tool {
			t.Fatalf("%s: alias equals tool name", tool)
		}
	}
	if len(spec.RelatedActions) == 0 {
		t.Fatalf("%s: empty RelatedActions", tool)
	}
	for _, related := range spec.RelatedActions {
		if !strings.Contains(related, ".") {
			t.Fatalf("%s: related action %q is not a canonical {domain}.{action} id", tool, related)
		}
	}
	desc := spec.IndividualTool.Description
	if !strings.Contains(desc, "Returns:") || !strings.Contains(desc, "See also:") {
		t.Fatalf("%s: description missing Returns/See also: %q", tool, desc)
	}
}

// TestActionSpecs_DismissalReasonEnum verifies that dismiss constrains
// dismissal_reason to the VulnerabilityDismissalReason enum, and that no other
// vulnerability action takes one reason: the lists and counts filter by a
// list of them, whose items TestFilterEnums_HeldToThePinnedSchema covers.
func TestActionSpecs_DismissalReasonEnum(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	want := []any{"ACCEPTABLE_RISK", "FALSE_POSITIVE", "MITIGATING_CONTROL", "NOT_APPLICABLE", "USED_IN_TESTS"}
	for _, spec := range ActionSpecs(client) {
		wantOverride := spec.IndividualTool.Name == "gitlab_dismiss_vulnerability"
		t.Run(spec.IndividualTool.Name, func(t *testing.T) {
			has := false
			for _, override := range spec.InputSchemaOverrides {
				if override.PropertyPath != "dismissal_reason" || override.Items {
					continue
				}
				has = true
				if enum, ok := override.Values["enum"].([]any); !ok || !slices.Equal(enum, want) {
					t.Errorf("dismissal_reason enum = %v, want %v", override.Values["enum"], want)
				}
			}
			if has != wantOverride {
				t.Errorf("dismissal_reason override present = %v, want %v", has, wantOverride)
			}
		})
	}
}

// TestActionSpecs_StateChanges_PublishTheLongestComment verifies that the four
// state changes publish the comment's ceiling in their input schema, the one
// the handler refuses a longer comment by, and that no other vulnerability
// action publishes one.
func TestActionSpecs_StateChanges_PublishTheLongestComment(t *testing.T) {
	client := testutil.NewTestClient(t, http.NotFoundHandler())
	changes := []string{actionVulnDismiss, actionVulnConfirm, actionVulnResolve, actionVulnRevert}
	for _, spec := range ActionSpecs(client) {
		t.Run(spec.Name, func(t *testing.T) {
			var got any
			for _, override := range spec.InputSchemaOverrides {
				if override.PropertyPath == "comment" {
					got = override.Values["maxLength"]
				}
			}
			var want any
			if slices.Contains(changes, "vulnerability."+spec.Name) {
				want = maxCommentRunes
			}
			if got != want {
				t.Errorf("comment maxLength = %v, want %v", got, want)
			}
		})
	}
}

// TestDecorateVulnerabilityMeta_UnknownToolIsNoOp verifies that decorating an
// individual tool with no metadata entry leaves the generic options untouched.
func TestDecorateVulnerabilityMeta_UnknownToolIsNoOp(t *testing.T) {
	options := vulnerabilityOptions("gitlab_unknown_vulnerability_tool")
	before := options
	decorateVulnerabilityMeta(&options, "gitlab_unknown_vulnerability_tool")
	if options.Usage != before.Usage || options.IndividualTool.Description != before.IndividualTool.Description {
		t.Fatalf("decorateVulnerabilityMeta mutated options for unknown tool: %+v", options)
	}
	if len(options.RelatedActions) != 0 {
		t.Fatalf("expected no RelatedActions for unknown tool, got %v", options.RelatedActions)
	}
}

// TestDecorateVulnerabilityMeta_EmptyEntryLeavesEveryOptionAlone verifies that
// each metadata field is copied only when the entry supplies it.
//
// Every entry in the real table fills usage, aliases, related actions and the
// description, and only two supply schema overrides, so nothing else in the
// package reaches the other side of those guards. An action added later with
// partial metadata would otherwise lose what the generic options already
// carried: an empty alias list would replace the tool's own name, and an empty
// override list would drop the enum a sibling action depends on.
func TestDecorateVulnerabilityMeta_EmptyEntryLeavesEveryOptionAlone(t *testing.T) {
	const probe = "gitlab_vulnerability_meta_probe"
	vulnerabilityActionMeta[probe] = vulnerabilityActionMetaEntry{}
	t.Cleanup(func() { delete(vulnerabilityActionMeta, probe) })

	options := toolutil.ActionSpecOptions{
		Usage:                "generic usage",
		Aliases:              []string{"generic alias"},
		RelatedActions:       []string{"generic.related"},
		InputSchemaOverrides: []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("sort", "generic")},
	}
	options.IndividualTool.Description = "generic description"
	decorateVulnerabilityMeta(&options, probe)

	if options.Usage != "generic usage" {
		t.Errorf("Usage = %q, want the generic one untouched", options.Usage)
	}
	if options.IndividualTool.Description != "generic description" {
		t.Errorf("Description = %q, want the generic one untouched", options.IndividualTool.Description)
	}
	if !slices.Equal(options.Aliases, []string{"generic alias"}) {
		t.Errorf("Aliases = %v, want the generic one left as it was", options.Aliases)
	}
	if !slices.Equal(options.RelatedActions, []string{"generic.related"}) {
		t.Errorf("RelatedActions = %v, want the generic one left as it was", options.RelatedActions)
	}
	if len(options.InputSchemaOverrides) != 1 {
		t.Errorf("InputSchemaOverrides = %v, want the generic one left as it was", options.InputSchemaOverrides)
	}
}

// TestActionSpecs_CallRoutes verifies all 8 vulnerability routes execute successfully.
func TestActionSpecs_CallRoutes(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{
		"vulnerabilities": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, registerVulnListGQL)
		},
		"vulnerability(id": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, registerVulnGetGQL)
		},
		"vulnerabilityDismiss": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, registerMutationGQL)
		},
		"vulnerabilityConfirm": func(w http.ResponseWriter, _ *http.Request) {
			resp := `{"vulnerabilityConfirm":{"vulnerability":{"id":"gid://gitlab/Vulnerability/42","title":"t","severity":"CRITICAL","state":"CONFIRMED","reportType":"SAST","detectedAt":"2026-01-15T10:00:00Z","confirmedAt":"2026-02-01T12:00:00Z","primaryIdentifier":{"name":"CWE-89","externalType":"cwe","externalId":"89","url":""},"scanner":{"name":"semgrep","vendor":"GitLab"}},"errors":[]}}`
			testutil.RespondGraphQL(w, http.StatusOK, resp)
		},
		"vulnerabilityResolve": func(w http.ResponseWriter, _ *http.Request) {
			resp := `{"vulnerabilityResolve":{"vulnerability":{"id":"gid://gitlab/Vulnerability/42","title":"t","severity":"CRITICAL","state":"RESOLVED","reportType":"SAST","detectedAt":"2026-01-15T10:00:00Z","resolvedAt":"2026-02-01T12:00:00Z","primaryIdentifier":{"name":"CWE-89","externalType":"cwe","externalId":"89","url":""},"scanner":{"name":"semgrep","vendor":"GitLab"}},"errors":[]}}`
			testutil.RespondGraphQL(w, http.StatusOK, resp)
		},
		"vulnerabilityRevertToDetected": func(w http.ResponseWriter, _ *http.Request) {
			resp := `{"vulnerabilityRevertToDetected":{"vulnerability":{"id":"gid://gitlab/Vulnerability/42","title":"t","severity":"CRITICAL","state":"DETECTED","reportType":"SAST","detectedAt":"2026-01-15T10:00:00Z","primaryIdentifier":{"name":"CWE-89","externalType":"cwe","externalId":"89","url":""},"scanner":{"name":"semgrep","vendor":"GitLab"}},"errors":[]}}`
			testutil.RespondGraphQL(w, http.StatusOK, resp)
		},
		"vulnerabilitySeveritiesCount": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, registerSeverityCountGQL)
		},
		"securityReportSummary": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, registerSecuritySummaryGQL)
		},
	})
	client := testutil.NewTestClient(t, handler)
	specs := ActionSpecs(client)
	specByTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		specByTool[spec.IndividualTool.Name] = spec
	}

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_list_vulnerabilities", map[string]any{"project_path": "g/p"}},
		{"gitlab_get_vulnerability", map[string]any{"id": "gid://gitlab/Vulnerability/42"}},
		{"gitlab_dismiss_vulnerability", map[string]any{"id": "gid://gitlab/Vulnerability/42"}},
		{"gitlab_confirm_vulnerability", map[string]any{"id": "gid://gitlab/Vulnerability/42"}},
		{"gitlab_resolve_vulnerability", map[string]any{"id": "gid://gitlab/Vulnerability/42"}},
		{"gitlab_revert_vulnerability", map[string]any{"id": "gid://gitlab/Vulnerability/42"}},
		{"gitlab_vulnerability_severity_count", map[string]any{"project_path": "g/p"}},
		{"gitlab_pipeline_security_summary", map[string]any{"project_path": "g/p", "pipeline_iid": "1"}},
	}
	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			spec, ok := specByTool[tt.name]
			if !ok {
				t.Fatalf("missing ActionSpec for %s", tt.name)
			}
			result, err := spec.Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.name, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tt.name)
			}
		})
	}
}

// TestActionIDs_AreTheDomainPlusTheSpecName holds every action ID the REST
// actions cross-link with to the catalog's spelling, the vulnerability domain
// and the spec's name, so a renamed spec cannot leave a dangling link.
func TestActionIDs_AreTheDomainPlusTheSpecName(t *testing.T) {
	for _, tt := range []struct{ id, spec string }{
		{actionVulnIssueLinkList, specIssueLinkList},
		{actionVulnIssueLinkCreate, specIssueLinkCreate},
		{actionVulnIssueLinkDelete, specIssueLinkDelete},
		{actionVulnAIDetectionUpdate, specAIDetectionUpdate},
		{actionVulnNoteList, specNoteList},
		{actionVulnNoteGet, specNoteGet},
		{actionVulnNoteCreate, specNoteCreate},
		{actionVulnNoteUpdate, specNoteUpdate},
		{actionVulnNoteDelete, specNoteDelete},
		{actionVulnExportProjectCreate, specExportProjectCreate},
		{actionVulnExportGroupCreate, specExportGroupCreate},
		{actionVulnExportInstanceCreate, specExportInstanceCreate},
		{actionVulnExportGet, specExportGet},
		{actionVulnExportDownload, specExportDownload},
		{actionVulnArchiveExportCreate, specArchiveExportCreate},
		{actionVulnArchiveExportGet, specArchiveExportGet},
		{actionVulnArchiveExportDownload, specArchiveExportDownload},
		{actionVulnOccurrenceList, specOccurrenceList},
		{actionVulnSASTScan, specSASTScan},
	} {
		t.Run(tt.spec, func(t *testing.T) {
			if want := "vulnerability." + tt.spec; tt.id != want {
				t.Errorf("action ID = %q, want %q", tt.id, want)
			}
		})
	}
}

// TestActionSpecs_RESTRoutes runs each REST action through its catalog route
// against a GitLab that answers every one of them, and holds the two
// destructive ones to the destructive classification.
func TestActionSpecs_RESTRoutes(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.EscapedPath()
		switch {
		case strings.HasSuffix(path, "/download"):
			w.Header().Set("Content-Type", "text/csv")
			_, _ = w.Write([]byte("a,b\n"))
		case strings.HasSuffix(path, "/issue_links") && r.Method == http.MethodGet,
			strings.HasSuffix(path, "/notes") && r.Method == http.MethodGet,
			strings.HasSuffix(path, "/occurrences/vulnerabilities"):
			testutil.RespondJSON(w, http.StatusOK, `[]`)
		case r.Method == http.MethodDelete && strings.Contains(path, "/notes/"):
			w.WriteHeader(http.StatusNoContent)
		default:
			testutil.RespondJSON(w, http.StatusOK, `{"id":9}`)
		}
	}))
	specByTool := make(map[string]toolutil.ActionSpec)
	for _, spec := range ActionSpecs(client) {
		specByTool[spec.IndividualTool.Name] = spec
	}
	tests := []struct {
		tool        string
		args        map[string]any
		destructive bool
	}{
		{toolVulnIssueLinkList, map[string]any{paramVulnerabilityID: "42"}, false},
		{toolVulnIssueLinkCreate, map[string]any{paramVulnerabilityID: "42", "target_issue_iid": 7}, false},
		{toolVulnIssueLinkDelete, map[string]any{paramVulnerabilityID: "42", "issue_link_id": 9, "confirm": true}, true},
		{toolVulnAIDetectionUpdate, map[string]any{paramVulnerabilityID: "42", "confidence_score": 10, "description": "d"}, false},
		{toolVulnNoteList, map[string]any{"project_id": "42", paramVulnerabilityID: "7"}, false},
		{toolVulnNoteGet, map[string]any{"project_id": "42", paramVulnerabilityID: "7", "note_id": 1}, false},
		{toolVulnNoteCreate, map[string]any{"project_id": "42", paramVulnerabilityID: "7", "body": "b"}, false},
		{toolVulnNoteUpdate, map[string]any{"project_id": "42", paramVulnerabilityID: "7", "note_id": 1, "body": "b"}, false},
		{toolVulnNoteDelete, map[string]any{"project_id": "42", paramVulnerabilityID: "7", "note_id": 1, "confirm": true}, true},
		{toolVulnExportProjectCreate, map[string]any{"project_id": "42"}, false},
		{toolVulnExportGroupCreate, map[string]any{"group_id": "7"}, false},
		{toolVulnExportInstanceCreate, map[string]any{}, false},
		{toolVulnExportGet, map[string]any{"export_id": 5}, false},
		{toolVulnExportDownload, map[string]any{"export_id": 5}, false},
		{toolVulnArchiveExportCreate, map[string]any{"project_id": "42", "start_date": "2025-01-01", "end_date": "2025-01-02"}, false},
		{toolVulnArchiveExportGet, map[string]any{"export_id": 6}, false},
		{toolVulnArchiveExportDownload, map[string]any{"export_id": 6}, false},
		{toolVulnOccurrenceList, map[string]any{"occurrence_id": 12}, false},
		{toolVulnSASTScan, map[string]any{"project_id": "42", "file_path": "a", "content": "b"}, false},
		{toolVulnCreateFromFinding, map[string]any{"project_id": "42", "finding_id": 3}, false},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			spec, ok := specByTool[tt.tool]
			if !ok {
				t.Fatalf("missing ActionSpec for %s", tt.tool)
			}
			if spec.Destructive != tt.destructive {
				t.Errorf("%s Destructive = %v, want %v", tt.tool, spec.Destructive, tt.destructive)
			}
			result, err := spec.Route.Handler(t.Context(), tt.args)
			if err != nil || result == nil {
				t.Fatalf("Route.Handler(%s) = %v, %v", tt.tool, result, err)
			}
		})
	}
}
