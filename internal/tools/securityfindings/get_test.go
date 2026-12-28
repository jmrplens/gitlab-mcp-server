// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// get_test.go covers the read of one finding by its UUID: what it asks GitLab
// for, what each level GitLab answers null means, and how an answer in part is
// told.
package securityfindings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/graphqlschema"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	testProjectPath = "g/p"
	testUUID        = "550e8400-e29b-41d4-a716-446655440001"

	// unavailable is the sentence GitLab refuses what it does not find or the
	// caller may not use with.
	unavailable = `{"message":"The resource that you are attempting to access does not exist or you don't have permission to perform this action"}`
)

// sentGraphQL records the one GraphQL request a handler sent and answers it
// with body.
type sentGraphQL struct {
	requests []sentFindings
}

// answering returns the handler that records and answers.
func (s *sentGraphQL) answering(t *testing.T, status int, body string) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var sent sentFindings
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("the request is not a GraphQL one: %v", err)
		}
		s.requests = append(s.requests, sent)
		testutil.RespondJSON(w, status, body)
	})
}

// one returns the only request sent.
func (s *sentGraphQL) one(t *testing.T) sentFindings {
	t.Helper()
	if len(s.requests) != 1 {
		t.Fatalf("%d requests were sent, want 1", len(s.requests))
	}
	return s.requests[0]
}

// getAnswered calls Get with GitLab answering body.
func getAnswered(t *testing.T, body string, include ...string) (GetOutput, sentFindings, error) {
	t.Helper()
	var sent sentGraphQL
	client := testutil.NewTestClient(t, sent.answering(t, http.StatusOK, body))
	out, err := Get(t.Context(), client, GetInput{ProjectPath: testProjectPath, PipelineIID: "7", UUID: testUUID, Include: include})
	return out, sent.one(t), err
}

// TestGet_Finding_IsReadWhole verifies that the fields the list reads on
// request are read always for one finding, and that the request names the
// project, the pipeline and the finding.
func TestGet_Finding_IsReadWhole(t *testing.T) {
	node := strings.TrimSuffix(strings.TrimSpace(sampleFindingNode), "}") + `,
		"aiResolutionAvailable": true, "aiResolutionEnabled": false,
		"severityOverrides": {"nodes": [{"originalSeverity": "LOW", "newSeverity": "HIGH", "createdAt": "2026-02-02T00:00:00Z", "author": null}]},
		"issueLinks": {"nodes": [{"id": "gid://gitlab/Vulnerabilities::IssueLink/3", "linkType": "CREATED", "issue": {"iid": "7", "title": "Fix it", "state": "opened", "webUrl": "https://gitlab.example.com/i/7"}}]},
		"mergeRequest": {"iid": "8", "title": "Fix", "state": "merged", "webUrl": "https://gitlab.example.com/m/8"}}`
	out, sent, err := getAnswered(t, `{"data":{"project":{"pipeline":{"securityReportFinding":`+node+`}}}}`)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	wantVars := map[string]any{"projectPath": testProjectPath, "pipelineIID": "7", "uuid": testUUID}
	if !reflect.DeepEqual(sent.Variables, wantVars) {
		t.Errorf("variables = %v, want %v", sent.Variables, wantVars)
	}
	for _, newer := range []string{"unverified", "validityDisplayState"} {
		t.Run(newer, func(t *testing.T) {
			if strings.Contains(sent.Query, newer) {
				t.Errorf("the document selects %s, which nobody asked for and an older GitLab refuses", newer)
			}
		})
	}
	unread := out.Finding
	unread.OptionalItem = OptionalItem{}
	assertSampleSecurityFinding(t, unread)
	available, enabled := true, false
	want := OptionalItem{
		AIResolution:      &toolutil.AIResolutionOutput{Available: &available, Enabled: &enabled},
		SeverityOverrides: []toolutil.VulnerabilitySeverityOverrideOutput{{OriginalSeverity: "LOW", NewSeverity: "HIGH", CreatedAt: "2026-02-02T00:00:00Z"}},
		IssueLinks:        out.Finding.IssueLinks,
		MergeRequest:      &toolutil.VulnerabilityReferenceOutput{IID: 8, Title: "Fix", State: "merged", WebURL: "https://gitlab.example.com/m/8"},
	}
	if !reflect.DeepEqual(out.Finding.OptionalItem, want) {
		t.Errorf("optional fields = %+v, want %+v", out.Finding.OptionalItem, want)
	}
	if len(out.Finding.IssueLinks) != 1 || out.Finding.IssueLinks[0].Issue == nil || out.Finding.IssueLinks[0].Issue.IID != 7 {
		t.Errorf("issue_links = %+v, want the one issue", out.Finding.IssueLinks)
	}
	if out.partial != "" {
		t.Errorf("partial = %q, want none for a finding answered whole", out.partial)
	}
}

// TestGet_Include_ReadsTheNewerFields verifies that the two fields an older
// GitLab refuses are asked for by name and published under it.
func TestGet_Include_ReadsTheNewerFields(t *testing.T) {
	out, sent, err := getAnswered(t,
		`{"data":{"project":{"pipeline":{"securityReportFinding":{"uuid":"`+testUUID+`","unverified":true,"validityDisplayState":"ACTIVE"}}}}}`,
		"unverified", "validity_display_state")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	for _, name := range []string{"unverified", "validityDisplayState"} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(sent.Query, name) {
				t.Errorf("the document does not select %s", name)
			}
		})
	}
	if out.Finding.Unverified == nil || !*out.Finding.Unverified || out.Finding.ValidityDisplayState != "ACTIVE" {
		t.Errorf("finding = %+v, want both fields", out.Finding.OptionalItem)
	}
}

// TestGet_MissingInput_IsRefusedBeforeAnyRequest verifies each required
// parameter and the include vocabulary.
func TestGet_MissingInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input GetInput
		want  string
	}{
		{"no project_path", GetInput{PipelineIID: "7", UUID: testUUID}, "project_path is required"},
		{"no pipeline_iid", GetInput{ProjectPath: testProjectPath, UUID: testUUID}, "pipeline_iid is required"},
		{"no uuid", GetInput{ProjectPath: testProjectPath, PipelineIID: "7"}, "uuid is required"},
		{"an unknown include", GetInput{ProjectPath: testProjectPath, PipelineIID: "7", UUID: testUUID, Include: []string{"issue_links"}}, `invalid include "issue_links"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent sentGraphQL
			_, err := Get(t.Context(), testutil.NewTestClient(t, sent.answering(t, http.StatusOK, `{}`)), tc.input)
			if err == nil || !strings.HasPrefix(err.Error(), "security_finding_get: ") || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one naming %q", err, tc.want)
			}
			if len(sent.requests) != 0 {
				t.Errorf("%d requests were sent, want none", len(sent.requests))
			}
		})
	}
}

// TestGet_LevelAnsweredNull_NamesWhatWasNotFound verifies that a null at each
// level is the not-found it is, naming the parameter to check, and that what
// GitLab said beside a null is passed on instead.
func TestGet_LevelAnsweredNull_NamesWhatWasNotFound(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		notFound         bool
	}{
		{"no project", `{"data":{"project":null}}`, "check project_path with project.get", true},
		{"no pipeline", `{"data":{"project":{"pipeline":null}}}`, `no pipeline with pipeline_iid "7" in "g/p"`, true},
		{"no finding", `{"data":{"project":{"pipeline":{"securityReportFinding":null}}}}`, "no finding with uuid \"" + testUUID + "\"", true},
		{"a refusal of the caller", `{"data":{"project":null},"errors":[` + unavailable + `]}`, "Suggestion: reading a pipeline's findings needs the Developer or the Security Manager role", false},
		{"a field that failed", `{"data":{"project":{"pipeline":{"securityReportFinding":null}}},"errors":[{"message":"Timeout on securityReportFinding"}]}`, "security_finding_get GraphQL errors: Timeout on securityReportFinding", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := getAnswered(t, tc.body)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one naming %q", err, tc.want)
			}
			if got := errors.Is(err, gl.ErrNotFound); got != tc.notFound {
				t.Errorf("errors.Is(err, ErrNotFound) = %t, want %t: %v", got, tc.notFound, err)
			}
		})
	}
}

// TestGet_AnsweredInPart_KeepsTheFindingAndSaysSo verifies that an error
// beside a finding is told on its card rather than losing the finding.
func TestGet_AnsweredInPart_KeepsTheFindingAndSaysSo(t *testing.T) {
	out, _, err := getAnswered(t, `{"data":{"project":{"pipeline":{"securityReportFinding":{"uuid":"`+testUUID+`","title":"T"}}}},"errors":[{"message":"evidence | timed out"}]}`)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	want := "- GitLab answered this finding in part (security_finding_get GraphQL errors: evidence &#124; timed out), so a field missing from it is unknown rather than empty\n"
	if card := FormatGetMarkdown(out); !strings.Contains(card, want) {
		t.Errorf("card =\n%s\nwant it to hold %q", card, want)
	}
}

// TestFindingReadWhole_ListsLeftShort_AreSaid verifies, for the get and for a
// change, which read a finding with the same selection, that neither takes a
// list GitLab did not answer whole for all there is: an entry or a list it
// answered null is on the card, and so is a list that goes on after the first
// page, beside a field that says so.
func TestFindingReadWhole_ListsLeftShort_AreSaid(t *testing.T) {
	const (
		override = `{"originalSeverity":"LOW","newSeverity":"HIGH"}`
		link     = `{"linkType":"CREATED"}`
		whole    = `{"hasNextPage":false}`
		further  = `{"hasNextPage":true}`
	)
	lists := func(overrides, overridesPage, links, linksPage string) string {
		return `{"uuid":"` + testUUID + `","title":"T",
			"severityOverrides":{"nodes":` + overrides + `,"pageInfo":` + overridesPage + `},
			"issueLinks":{"nodes":` + links + `,"pageInfo":` + linksPage + `}}`
	}
	nulls := func(op string, n int) string {
		return fmt.Sprintf("(%s: GitLab answered %d of the severity changes and issue links of the finding null with no error)", op, n)
	}
	for _, tc := range []struct {
		name          string
		node          string
		nulled        int
		overrides     int
		moreOverrides bool
		moreLinks     bool
		hint          string
	}{
		{name: "whole", node: lists("["+override+"]", whole, "["+link+"]", whole), overrides: 1},
		{name: "never a vulnerability", node: `{"uuid":"` + testUUID + `","severityOverrides":null,"issueLinks":null}`},
		{name: "entries null", node: lists("[null,"+override+"]", whole, "[null]", whole), nulled: 2, overrides: 1},
		{name: "lists null", node: lists("null", whole, "null", whole), nulled: 2},
		{name: "more severity changes", node: lists("["+override+"]", further, "[]", whole), overrides: 1, moreOverrides: true, hint: "GitLab answers the first 100 severity changes of a finding and this one has more"},
		{name: "more issues", node: lists("[]", whole, "["+link+"]", further), moreLinks: true, hint: "GitLab answers the first 100 linked issues of a finding and this one has more"},
		{name: "more of both", node: lists("["+override+"]", further, "["+link+"]", further), overrides: 1, moreOverrides: true, moreLinks: true, hint: "the first 100 severity changes and the first 100 linked issues of a finding"},
	} {
		check := func(t *testing.T, op string, detail FindingDetail, card string) {
			t.Helper()
			if len(detail.Finding.SeverityOverrides) != tc.overrides || detail.MoreSeverityOverrides != tc.moreOverrides || detail.MoreIssueLinks != tc.moreLinks {
				t.Errorf("detail = %+v, want %d severity changes, more of them %t and more issues %t", detail, tc.overrides, tc.moreOverrides, tc.moreLinks)
			}
			if account := nulls(op, tc.nulled); (tc.nulled > 0) != strings.Contains(card, account) || (tc.nulled == 0 && strings.Contains(card, "in part")) {
				t.Errorf("card =\n%s\nwant it to say %q only when something is null", card, account)
			}
			if (tc.hint != "") != strings.Contains(card, "do not read what is shown as all of them") || !strings.Contains(card, tc.hint) {
				t.Errorf("card =\n%s\nwant it to say %q", card, tc.hint)
			}
		}
		t.Run("get "+tc.name, func(t *testing.T) {
			out, sent, err := getAnswered(t, `{"data":{"project":{"pipeline":{"securityReportFinding":`+tc.node+`}}}}`)
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			if got := strings.Count(sent.Query, "hasNextPage"); got != 2 {
				t.Errorf("the document asks %d lists whether they go on, want both", got)
			}
			check(t, "security_finding_get", out.FindingDetail, FormatGetMarkdown(out))
		})
		t.Run("change "+tc.name, func(t *testing.T) {
			var sent sentGraphQL
			client := testutil.NewTestClient(t, sent.answering(t, http.StatusOK, `{"data":{"securityFindingConfirm":{"securityFinding":`+tc.node+`,"errors":[]}}}`))
			out, err := Confirm(t.Context(), client, StateChangeInput{ProjectPath: testProjectPath, UUID: testUUID})
			if err != nil {
				t.Fatalf("Confirm() error = %v", err)
			}
			check(t, "security_finding_state_confirm", out.FindingDetail, FormatStateChangeMarkdown(out))
		})
	}
}

// TestGet_RequestFails_IsWrapped verifies the transport failure, and that the
// request carries the caller's context.
func TestGet_RequestFails_IsWrapped(t *testing.T) {
	var sent sentGraphQL
	input := GetInput{ProjectPath: testProjectPath, PipelineIID: "7", UUID: testUUID}
	_, err := Get(t.Context(), testutil.NewTestClient(t, sent.answering(t, http.StatusForbidden, `{"message":"403 Forbidden"}`)), input)
	if err == nil || !strings.HasPrefix(err.Error(), "security_finding_get: ") {
		t.Errorf("error = %v, want the wrapped failure", err)
	}
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"data":{"project":null}}`)
	})
	if _, err = Get(ctx, client, input); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want the caller's cancellation", err)
	}
}

// TestDocuments_EveryOne_IsServedByTheReleaseAndCostsLittle holds every
// document that reads one finding to the schema of the release the REST record
// is taken from, beside the gitlab.com pin the test transport judges by, and
// to what GitLab answers an authenticated caller.
func TestDocuments_EveryOne_IsServedByTheReleaseAndCostsLittle(t *testing.T) {
	release, err := graphqlschema.ReleaseSchema()
	if err != nil {
		t.Fatalf("graphqlschema.ReleaseSchema() error: %v", err)
	}
	for name, document := range map[string]string{
		"get":                       queryGetFinding,
		"state_confirm":             mutationConfirm,
		"state_resolve":             mutationResolve,
		"state_revert":              mutationRevert,
		"state_dismiss":             mutationDismiss,
		"detected_severity_replace": mutationSeverityOverride,

		"issue_create":          mutationCreateIssue,
		"merge_request_create":  mutationCreateMergeRequest,
		"external_issue_create": mutationCreateExternalIssue,
		"secret_validity_check": mutationRefreshTokenStatus,
		"remediation_schedule":  mutationSetDueDates,
	} {
		t.Run(name, func(t *testing.T) {
			if err = graphqlschema.ValidateDocumentAgainst(release, document); err != nil {
				t.Errorf("the release refuses the document: %v", err)
			}
			flags, _, selectErr := getOptionalFields.Select([]string{"unverified", "validity_display_state"})
			if selectErr != nil {
				t.Fatalf("Select() error = %v", selectErr)
			}
			vars := map[string]any{"comment": "c", "dismissalReason": "FALSE_POSITIVE"}
			cost, costErr := testutil.GitLabQueryComplexity(toolutil.TrimGraphQLDocument(document, vars, flags...), vars)
			if costErr != nil {
				t.Fatalf("GitLabQueryComplexity() error = %v", costErr)
			}
			if cost > testutil.GitLabAuthenticatedMaxComplexity {
				t.Errorf("the document costs %d, more than the %d GitLab allows", cost, testutil.GitLabAuthenticatedMaxComplexity)
			}
		})
	}
}
