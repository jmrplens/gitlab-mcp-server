// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// links_test.go covers the three actions that open something from a finding:
// what each asks GitLab for, how it reads the answer, and how project_id is
// told from a path.
package securityfindings

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// besideAnswer is what GitLab says beside an object it answered in part.
const besideAnswer = `,"errors":[{"message":"boom"}]`

// TestCreateIssue_FromAFinding_AnswersTheIssue verifies the whole exchange of
// security_finding.issue_create, with an answer GitLab gave in part.
func TestCreateIssue_FromAFinding_AnswersTheIssue(t *testing.T) {
	var sent sentGraphQL
	out, err := CreateIssue(t.Context(), testutil.NewTestClient(t, sent.answering(t, http.StatusOK,
		`{"data":{"securityFindingCreateIssue":{"issue":{"iid":"7","title":"Investigate vulnerability: XSS","state":"opened","webUrl":"https://gitlab.example.com/g/p/-/issues/7"},"errors":[]}}`+besideAnswer+`}`,
	)), CreateIssueInput{ProjectID: "42", UUID: testUUID})
	if err != nil {
		t.Fatalf("CreateIssue() error = %v", err)
	}
	if want := map[string]any{"project": "gid://gitlab/Project/42", "uuid": testUUID}; !reflect.DeepEqual(sent.one(t).Variables, want) {
		t.Errorf("variables = %v, want %v", sent.one(t).Variables, want)
	}
	want := CreateIssueOutput{
		UUID:    testUUID,
		Issue:   toolutil.VulnerabilityReferenceOutput{IID: 7, Title: "Investigate vulnerability: XSS", State: "opened", WebURL: "https://gitlab.example.com/g/p/-/issues/7"},
		partial: "security_finding_issue_create GraphQL errors: boom",
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("CreateIssue() = %+v, want %+v", out, want)
	}
}

// TestCreateMergeRequest_FromAFinding_AnswersTheMergeRequest verifies the
// whole exchange of security_finding.merge_request_create.
func TestCreateMergeRequest_FromAFinding_AnswersTheMergeRequest(t *testing.T) {
	var sent sentGraphQL
	out, err := CreateMergeRequest(t.Context(), testutil.NewTestClient(t, sent.answering(t, http.StatusOK,
		`{"data":{"securityFindingCreateMergeRequest":{"mergeRequest":{"iid":"9","title":"Resolve vulnerability: XSS","state":"opened","webUrl":"https://gitlab.example.com/g/p/-/merge_requests/9"},"errors":[]}}`+besideAnswer+`}`,
	)), CreateMergeRequestInput{ProjectPath: testProjectPath, UUID: testUUID})
	if err != nil {
		t.Fatalf("CreateMergeRequest() error = %v", err)
	}
	if want := map[string]any{"projectPath": testProjectPath, "uuid": testUUID}; !reflect.DeepEqual(sent.one(t).Variables, want) {
		t.Errorf("variables = %v, want %v", sent.one(t).Variables, want)
	}
	want := CreateMergeRequestOutput{
		UUID:         testUUID,
		MergeRequest: toolutil.VulnerabilityReferenceOutput{IID: 9, Title: "Resolve vulnerability: XSS", State: "opened", WebURL: "https://gitlab.example.com/g/p/-/merge_requests/9"},
		partial:      "security_finding_merge_request_create GraphQL errors: boom",
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("CreateMergeRequest() = %+v, want %+v", out, want)
	}
}

// TestCreateExternalIssue_FromAFinding_AnswersTheLink verifies the whole
// exchange of security_finding.external_issue_create, whether or not Jira says
// what the issue is.
func TestCreateExternalIssue_FromAFinding_AnswersTheLink(t *testing.T) {
	for _, tc := range []struct {
		name, issue string
		want        *toolutil.VulnerabilityExternalIssueOutput
	}{
		{
			"with the issue", `{"title":"XSS","relativeReference":"SEC-3","status":"To Do","externalTracker":"jira","webUrl":"https://jira.example.com/browse/SEC-3","createdAt":"2026-02-02T00:00:00Z","updatedAt":"2026-02-03T00:00:00Z"}`,
			&toolutil.VulnerabilityExternalIssueOutput{
				Title: "XSS", Reference: "SEC-3", Status: "To Do", Tracker: "jira", WebURL: "https://jira.example.com/browse/SEC-3",
				CreatedAt: "2026-02-02T00:00:00Z", UpdatedAt: "2026-02-03T00:00:00Z",
			},
		},
		{"without it", `null`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent sentGraphQL
			out, err := CreateExternalIssue(t.Context(), testutil.NewTestClient(t, sent.answering(t, http.StatusOK,
				`{"data":{"securityFindingExternalIssueLinkCreate":{"externalIssueLink":{"id":"gid://gitlab/Vulnerabilities::ExternalIssueLink/5","linkType":"CREATED","externalIssue":`+tc.issue+`},"errors":[]}}`+besideAnswer+`}`,
			)), CreateIssueInput{ProjectID: "gid://gitlab/Project/42", UUID: testUUID})
			if err != nil {
				t.Fatalf("CreateExternalIssue() error = %v", err)
			}
			if want := map[string]any{"project": "gid://gitlab/Project/42", "uuid": testUUID}; !reflect.DeepEqual(sent.one(t).Variables, want) {
				t.Errorf("variables = %v, want %v", sent.one(t).Variables, want)
			}
			want := CreateExternalIssueOutput{
				UUID:              testUUID,
				ExternalIssueLink: toolutil.VulnerabilityExternalIssueLinkOutput{ID: "gid://gitlab/Vulnerabilities::ExternalIssueLink/5", LinkType: "CREATED", Issue: tc.want},
				partial:           "security_finding_external_issue_create GraphQL errors: boom",
			}
			if !reflect.DeepEqual(out, want) {
				t.Errorf("CreateExternalIssue() = %+v, want %+v", out, want)
			}
		})
	}
}

// TestLinks_WhatTheyCannotSend_IsRefusedByName verifies that each of the three
// refuses what GitLab would answer with a sentence naming no parameter, before
// any request.
func TestLinks_WhatTheyCannotSend_IsRefusedByName(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a request was sent")
	}))
	inProject := map[string]func(CreateIssueInput) error{
		"security_finding_issue_create": func(input CreateIssueInput) error {
			_, err := CreateIssue(t.Context(), client, input)
			return err
		},
		"security_finding_external_issue_create": func(input CreateIssueInput) error {
			_, err := CreateExternalIssue(t.Context(), client, input)
			return err
		},
	}
	for name, call := range inProject {
		for _, tc := range []struct {
			name  string
			input CreateIssueInput
			want  string
		}{
			{"no project", CreateIssueInput{UUID: testUUID}, "project_id is required"},
			{"no finding", CreateIssueInput{ProjectID: "42"}, "uuid is required"},
			{"a path", CreateIssueInput{ProjectID: "g/p", UUID: testUUID}, `project_id "g/p" is not the ID of a project`},
			{"zero", CreateIssueInput{ProjectID: "0", UUID: testUUID}, `project_id "0" is not the ID of a project`},
			{"a negative number", CreateIssueInput{ProjectID: "-1", UUID: testUUID}, `project_id "-1" is not the ID of a project`},
			{"another object", CreateIssueInput{ProjectID: "gid://gitlab/Group/42", UUID: testUUID}, `project_id "gid://gitlab/Group/42" is not the ID of a project`},
		} {
			t.Run(name+" "+tc.name, func(t *testing.T) {
				if err := call(tc.input); err == nil || !strings.HasPrefix(err.Error(), name) || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("error = %v, want one of %s naming %q", err, name, tc.want)
				}
			})
		}
	}
	for _, tc := range []struct {
		name  string
		input CreateMergeRequestInput
		want  string
	}{
		{"no project", CreateMergeRequestInput{UUID: testUUID}, "project_path is required"},
		{"no finding", CreateMergeRequestInput{ProjectPath: testProjectPath}, "uuid is required"},
	} {
		t.Run("security_finding_merge_request_create "+tc.name, func(t *testing.T) {
			if _, err := CreateMergeRequest(t.Context(), client, tc.input); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one naming %q", err, tc.want)
			}
		})
	}
}
