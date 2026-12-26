// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// token_status_test.go covers asking whether the token a finding exposed still
// works.
package securityfindings

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestRefreshTokenStatus_OfASecret_AnswersTheStatus verifies the whole
// exchange, with an answer GitLab gave in part.
func TestRefreshTokenStatus_OfASecret_AnswersTheStatus(t *testing.T) {
	var sent sentGraphQL
	out, err := RefreshTokenStatus(t.Context(), testutil.NewTestClient(t, sent.answering(t, http.StatusOK,
		`{"data":{"refreshSecurityFindingTokenStatus":{"findingTokenStatus":{"status":"ACTIVE","lastVerifiedAt":"2026-02-03T00:00:00Z","createdAt":"2026-02-01T00:00:00Z","updatedAt":"2026-02-03T00:00:00Z"},"errors":[]}}`+besideAnswer+`}`,
	)), RefreshTokenStatusInput{ProjectPath: testProjectPath, UUID: testUUID})
	if err != nil {
		t.Fatalf("RefreshTokenStatus() error = %v", err)
	}
	if want := map[string]any{"projectPath": testProjectPath, "uuid": testUUID}; !reflect.DeepEqual(sent.one(t).Variables, want) {
		t.Errorf("variables = %v, want %v", sent.one(t).Variables, want)
	}
	want := RefreshTokenStatusOutput{
		UUID:        testUUID,
		TokenStatus: toolutil.VulnerabilityTokenStatusOutput{Status: "ACTIVE", LastVerifiedAt: "2026-02-03T00:00:00Z", CreatedAt: "2026-02-01T00:00:00Z", UpdatedAt: "2026-02-03T00:00:00Z"},
		partial:     "security_finding_secret_validity_check GraphQL errors: boom",
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("RefreshTokenStatus() = %+v, want %+v", out, want)
	}
}

// TestRefreshTokenStatus_MissingInput_IsRefusedByName verifies that nothing is
// sent without both halves of the finding's address.
func TestRefreshTokenStatus_MissingInput_IsRefusedByName(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a request was sent")
	}))
	for _, tc := range []struct {
		name  string
		input RefreshTokenStatusInput
		want  string
	}{
		{"no project", RefreshTokenStatusInput{UUID: testUUID}, "project_path is required"},
		{"no finding", RefreshTokenStatusInput{ProjectPath: testProjectPath}, "uuid is required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := RefreshTokenStatus(t.Context(), client, tc.input); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one naming %q", err, tc.want)
			}
		})
	}
}
