// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// issue_links_test.go covers a vulnerability's issue links: the routes they
// send, the identifiers they read (a numeric ID and a global ID alike), the
// fields they publish, the refusals before any request, the hints GitLab's
// refusals carry, the caller's context, and the Markdown they render.
package vulnerabilities

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// relatedIssueJSON is one VulnerabilityRelatedIssue as GitLab answers it.
const relatedIssueJSON = `{"id":501,"iid":7,"project_id":42,"title":"Fix SQL injection","description":"d","state":"opened",` +
	`"issue_type":"issue","confidential":false,"labels":["security"],"author":{"username":"alice"},` +
	`"assignees":[{"username":"bob"},null],"milestone":{"title":"v1"},"weight":3,"due_date":"2026-12-31",` +
	`"created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-03T03:04:05Z","closed_at":null,` +
	`"web_url":"https://gitlab.example.com/g/p/-/issues/7","vulnerability_link_id":9,"vulnerability_link_type":"related"}`

// issueLinkJSON is one VulnerabilityIssueLink as GitLab answers it.
const issueLinkJSON = `{"id":9,"link_type":"created","vulnerability":{"id":42,"title":"SQLi","state":"detected","severity":"critical","report_type":"sast"},` +
	`"issue":{"id":501,"iid":7,"project_id":42,"title":"Fix SQL injection","state":"opened","web_url":"https://gitlab.example.com/g/p/-/issues/7"}}`

// countingClient answers every request with status and body, counting them,
// so a test can hold a refusal to sending nothing.
func countingClient(t *testing.T, status int, body string) (*gitlabclient.Client, *atomic.Int32) {
	t.Helper()
	requests := new(atomic.Int32)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		testutil.RespondJSON(w, status, body)
	}))
	return client, requests
}

// assertRefused fails unless err names want and, for a refusal before any
// request (status 0), nothing was sent.
func assertRefused(t *testing.T, err error, want string, status int, requests *atomic.Int32) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want one naming %q", err, want)
	}
	if status == 0 && requests.Load() != 0 {
		t.Errorf("sent %d requests for an input it refuses", requests.Load())
	}
}

// TestVulnerabilityRESTID_ReadsBothSpellings holds the identifier to the
// numeric ID GitLab's REST routes take, from either spelling, and refuses
// anything else.
func TestVulnerabilityRESTID_ReadsBothSpellings(t *testing.T) {
	tests := []struct {
		name    string
		raw     toolutil.StringOrInt
		want    int64
		wantErr string
	}{
		{name: "numeric", raw: "42", want: 42},
		{name: "global ID", raw: "gid://gitlab/Vulnerability/42", want: 42},
		{name: "padded", raw: " 42 ", want: 42},
		{name: "empty", raw: "", wantErr: "vulnerability_id is required"},
		{name: "other type", raw: "gid://gitlab/Issue/42", wantErr: "not a vulnerability's global ID"},
		{name: "zero global ID", raw: "gid://gitlab/Vulnerability/0", wantErr: "not a vulnerability's global ID"},
		{name: "malformed global ID", raw: "gid://gitlab/Vulnerability/x", wantErr: "not a vulnerability's global ID"},
		{name: "word", raw: "abc", wantErr: "not a positive numeric ID"},
		{name: "zero", raw: "0", wantErr: "not a positive numeric ID"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := vulnerabilityRESTID("op", tt.raw)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("vulnerabilityRESTID(%q) error = %v, want %q", tt.raw, err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("vulnerabilityRESTID(%q) = %d, %v; want %d", tt.raw, got, err, tt.want)
			}
		})
	}
}

// TestListIssueLinks_Success_PublishesTheRelatedIssues holds the listing to
// its route and to the issue and link fields it publishes.
func TestListIssueLinks_Success_PublishesTheRelatedIssues(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/vulnerabilities/42/issue_links", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+relatedIssueJSON+`]`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListIssueLinks(t.Context(), client, IssueLinkListInput{VulnerabilityID: "gid://gitlab/Vulnerability/42"})
	if err != nil {
		t.Fatalf("ListIssueLinks() error: %v", err)
	}
	if out.VulnerabilityID != 42 || len(out.Issues) != 1 {
		t.Fatalf("ListIssueLinks() = %+v, want one issue of vulnerability 42", out)
	}
	got := out.Issues[0]
	if got.IID != 7 || got.VulnerabilityLinkID != 9 || got.VulnerabilityLinkType != "related" || got.Author != "alice" ||
		len(got.Assignees) != 1 || got.Assignees[0] != "bob" || got.Milestone != "v1" || got.Weight == nil || *got.Weight != 3 ||
		got.CreatedAt != "2026-01-02T03:04:05Z" || got.ClosedAt != "" || got.WebURL == "" {
		t.Errorf("issue = %+v, want the decoded related issue", got)
	}
}

// TestListIssueLinks_NoAssignees_LeavesThemOut holds an issue nobody is
// assigned to to no assignee list at all.
func TestListIssueLinks_NoAssignees_LeavesThemOut(t *testing.T) {
	client, _ := countingClient(t, http.StatusOK, `[{"id":1,"iid":2,"assignees":[]}]`)
	out, err := ListIssueLinks(t.Context(), client, IssueLinkListInput{VulnerabilityID: "42"})
	if err != nil {
		t.Fatalf("ListIssueLinks() error: %v", err)
	}
	if out.Issues[0].Assignees != nil || out.Issues[0].Author != "" || out.Issues[0].Milestone != "" {
		t.Errorf("issue = %+v, want no assignees, author or milestone", out.Issues[0])
	}
}

// TestListIssueLinks_AssigneesWithoutAName_AreSkipped holds the assignees to
// the ones GitLab named: a null and a user with no username are left out
// rather than published as an empty name.
func TestListIssueLinks_AssigneesWithoutAName_AreSkipped(t *testing.T) {
	client, _ := countingClient(t, http.StatusOK, `[{"id":1,"iid":2,"assignees":[null,{"id":3},{"id":4,"username":"bob"}]}]`)
	out, err := ListIssueLinks(t.Context(), client, IssueLinkListInput{VulnerabilityID: "42"})
	if err != nil {
		t.Fatalf("ListIssueLinks() error: %v", err)
	}
	if got := out.Issues[0].Assignees; !slices.Equal(got, []string{"bob"}) {
		t.Errorf("assignees = %q, want only the user GitLab named", got)
	}
}

// TestIssueLinks_Errors covers the refusals of the three actions.
func TestIssueLinks_Errors(t *testing.T) {
	tests := []struct {
		name   string
		call   func(context.Context, *gitlabclient.Client) error
		status int
		want   string
	}{
		{name: "list without vulnerability", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListIssueLinks(ctx, c, IssueLinkListInput{})
			return err
		}, want: "vulnerability_id"},
		{name: "list not found", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListIssueLinks(ctx, c, IssueLinkListInput{VulnerabilityID: "42"})
			return err
		}, status: http.StatusNotFound, want: "vulnerability.list"},
		{name: "create without vulnerability", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateIssueLink(ctx, c, IssueLinkCreateInput{TargetIssueIID: 7})
			return err
		}, want: "vulnerability_id"},
		{name: "create without issue", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateIssueLink(ctx, c, IssueLinkCreateInput{VulnerabilityID: "42"})
			return err
		}, want: "target_issue_iid"},
		{name: "create already linked", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateIssueLink(ctx, c, IssueLinkCreateInput{VulnerabilityID: "42", TargetIssueIID: 7})
			return err
		}, status: http.StatusUnprocessableEntity, want: "already linked"},
		{name: "create not found", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateIssueLink(ctx, c, IssueLinkCreateInput{VulnerabilityID: "42", TargetIssueIID: 7})
			return err
		}, status: http.StatusNotFound, want: issueLinkCreateHint},
		{name: "create forbidden", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateIssueLink(ctx, c, IssueLinkCreateInput{VulnerabilityID: "42", TargetIssueIID: 7})
			return err
		}, status: http.StatusForbidden, want: issueLinkCreateHint},
		{name: "create server error", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateIssueLink(ctx, c, IssueLinkCreateInput{VulnerabilityID: "42", TargetIssueIID: 7})
			return err
		}, status: http.StatusInternalServerError, want: "vulnerability_issue_link_create"},
		{name: "delete without vulnerability", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeleteIssueLink(ctx, c, IssueLinkDeleteInput{IssueLinkID: 9})
			return err
		}, want: "vulnerability_id"},
		{name: "delete without link", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeleteIssueLink(ctx, c, IssueLinkDeleteInput{VulnerabilityID: "42"})
			return err
		}, want: "issue_link_id"},
		{name: "delete forbidden", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeleteIssueLink(ctx, c, IssueLinkDeleteInput{VulnerabilityID: "42", IssueLinkID: 9})
			return err
		}, status: http.StatusForbidden, want: "issue_link_list"},
		{name: "delete not found", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeleteIssueLink(ctx, c, IssueLinkDeleteInput{VulnerabilityID: "42", IssueLinkID: 9})
			return err
		}, status: http.StatusNotFound, want: issueLinkDeleteHint},
		{name: "delete server error", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeleteIssueLink(ctx, c, IssueLinkDeleteInput{VulnerabilityID: "42", IssueLinkID: 9})
			return err
		}, status: http.StatusInternalServerError, want: "vulnerability_issue_link_delete"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, requests := countingClient(t, tt.status, `{"message":"refused"}`)
			assertRefused(t, tt.call(t.Context(), client), tt.want, tt.status, requests)
		})
	}
}

// TestCreateIssueLink_Success_SendsTheIssueAndDecodesTheLink holds the create
// to its route, the body it sends and the link it publishes.
func TestCreateIssueLink_Success_SendsTheIssueAndDecodesTheLink(t *testing.T) {
	var body atomic.Value
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/vulnerabilities/42/issue_links", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body.Store(string(raw))
		testutil.RespondJSON(w, http.StatusCreated, issueLinkJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := CreateIssueLink(t.Context(), client, IssueLinkCreateInput{VulnerabilityID: "42", TargetIssueIID: 7, TargetProjectID: "g/p", LinkType: "created"})
	if err != nil {
		t.Fatalf("CreateIssueLink() error: %v", err)
	}
	var sent map[string]any
	if err = json.Unmarshal([]byte(body.Load().(string)), &sent); err != nil {
		t.Fatalf("body %v: %v", body.Load(), err)
	}
	if sent["target_issue_iid"] != float64(7) || sent["target_project_id"] != "g/p" || sent["link_type"] != "created" {
		t.Errorf("body = %v, want the issue, its project and the link type", sent)
	}
	if out.ID != 9 || out.LinkType != "created" || out.Vulnerability == nil || out.Vulnerability.Severity != "critical" || out.Issue == nil || out.Issue.IID != 7 {
		t.Errorf("CreateIssueLink() = %+v, want the decoded link", out)
	}
}

// TestCreateIssueLink_LeavesOutWhatTheCallerDidNotSet holds the body to the
// issue alone when nothing else was given, so GitLab applies its defaults.
func TestCreateIssueLink_LeavesOutWhatTheCallerDidNotSet(t *testing.T) {
	var body atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body.Store(string(raw))
		testutil.RespondJSON(w, http.StatusCreated, `{"id":9,"link_type":"related"}`)
	}))
	out, err := CreateIssueLink(t.Context(), client, IssueLinkCreateInput{VulnerabilityID: "42", TargetIssueIID: 7})
	if err != nil {
		t.Fatalf("CreateIssueLink() error: %v", err)
	}
	if got := body.Load().(string); got != `{"target_issue_iid":7}` {
		t.Errorf("body = %s, want the issue alone", got)
	}
	if out.Vulnerability != nil || out.Issue != nil {
		t.Errorf("CreateIssueLink() = %+v, want no ends GitLab did not send", out)
	}
}

// TestDeleteIssueLink_Success_DecodesTheRemovedLink holds the delete to its
// route and the link GitLab answers.
func TestDeleteIssueLink_Success_DecodesTheRemovedLink(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v4/vulnerabilities/42/issue_links/9", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, issueLinkJSON)
	})
	client := testutil.NewTestClient(t, mux)
	out, err := DeleteIssueLink(t.Context(), client, IssueLinkDeleteInput{VulnerabilityID: "42", IssueLinkID: 9})
	if err != nil {
		t.Fatalf("DeleteIssueLink() error: %v", err)
	}
	if out.ID != 9 {
		t.Errorf("DeleteIssueLink() = %+v, want link 9", out)
	}
}

// TestIssueLinks_CarryTheCallersContext holds each request to the handler's
// context.
func TestIssueLinks_CarryTheCallersContext(t *testing.T) {
	calls := map[string]func(context.Context, *gitlabclient.Client) error{
		"list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListIssueLinks(ctx, c, IssueLinkListInput{VulnerabilityID: "42"})
			return err
		},
		"create": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateIssueLink(ctx, c, IssueLinkCreateInput{VulnerabilityID: "42", TargetIssueIID: 7})
			return err
		},
		"delete": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeleteIssueLink(ctx, c, IssueLinkDeleteInput{VulnerabilityID: "42", IssueLinkID: 9})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestIssueLinks_EndedContext_SendsNothing holds every action to sending
// nothing under a context that already ended.
func TestIssueLinks_EndedContext_SendsNothing(t *testing.T) {
	client, requests := countingClient(t, http.StatusOK, `{}`)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for name, err := range map[string]error{
		"list": func() error {
			_, err := ListIssueLinks(ctx, client, IssueLinkListInput{VulnerabilityID: "42"})
			return err
		}(),
		"create": func() error {
			_, err := CreateIssueLink(ctx, client, IssueLinkCreateInput{VulnerabilityID: "42"})
			return err
		}(),
		"delete": func() error {
			_, err := DeleteIssueLink(ctx, client, IssueLinkDeleteInput{VulnerabilityID: "42"})
			return err
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			if !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
		})
	}
	if requests.Load() != 0 {
		t.Errorf("sent %d requests under an ended context", requests.Load())
	}
}

// TestFormatIssueLinkListMarkdown_LinkHint_FollowsTheLinks verifies that the
// listing asks for its links to be kept when any of its rows has one, wherever
// that row is, and never when none has: an issue whose address GitLab did not
// send is named without a link.
func TestFormatIssueLinkListMarkdown_LinkHint_FollowsTheLinks(t *testing.T) {
	linked := RelatedIssueOutput{IID: 7, Title: "linked", WebURL: "https://gitlab.example.com/g/p/-/issues/7"}
	plain := RelatedIssueOutput{IID: 8, Title: "plain"}
	tests := []struct {
		name   string
		issues []RelatedIssueOutput
		want   bool
	}{
		{"a linked row and then a plain one", []RelatedIssueOutput{linked, plain}, true},
		{"a plain row and then a linked one", []RelatedIssueOutput{plain, linked}, true},
		{"only a plain row", []RelatedIssueOutput{plain}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatIssueLinkListMarkdown(IssueLinkListOutput{VulnerabilityID: 42, Issues: tt.issues})
			if hinted := strings.Contains(got, toolutil.HintPreserveLinks); hinted != tt.want {
				t.Errorf("listing asks for its links to be kept: %t, want %t:\n%s", hinted, tt.want, got)
			}
			if !strings.Contains(got, "| #8 | plain |") {
				t.Errorf("listing lacks the row of the issue with no address:\n%s", got)
			}
		})
	}
}

// TestFormatIssueLinkMarkdown covers the listing's table and empty answer and
// the link's card.
func TestFormatIssueLinkMarkdown(t *testing.T) {
	list := FormatIssueLinkListMarkdown(IssueLinkListOutput{VulnerabilityID: 42, Issues: []RelatedIssueOutput{{
		IID: 7, Title: "Fix | it", State: "opened", ProjectID: 42, VulnerabilityLinkID: 9, VulnerabilityLinkType: "related",
		WebURL: "https://gitlab.example.com/g/p/-/issues/7",
	}}})
	empty := FormatIssueLinkListMarkdown(IssueLinkListOutput{VulnerabilityID: 42})
	card := FormatIssueLinkMarkdown(issueLinkOutput(&issueLinkAPI{ID: 9, LinkType: "created"}))
	full := FormatIssueLinkMarkdown(IssueLinkOutput{
		ID: 9, LinkType: "related",
		Vulnerability: &LinkedVulnerabilityOutput{ID: 42, Title: "SQLi", Severity: "critical"},
		Issue:         &LinkedIssueOutput{IID: 7, Title: "Fix", WebURL: "https://gitlab.example.com/g/p/-/issues/7"},
	})
	for name, check := range map[string]struct{ got, want string }{
		"list link":     {list, "[#7](https://gitlab.example.com/g/p/-/issues/7)"},
		"list escaped":  {list, "Fix &#124; it"},
		"list hint":     {list, actionVulnIssueLinkDelete},
		"list keeps":    {list, toolutil.HintPreserveLinks},
		"empty":         {empty, "No issues related to vulnerability 42"},
		"empty hint":    {empty, actionVulnIssueLinkCreate},
		"card heading":  {card, "Vulnerability Issue Link 9"},
		"card type":     {card, "created"},
		"full sections": {full, "SQLi"},
		"full issue":    {full, "#7 Fix"},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(check.got, check.want) {
				t.Errorf("Markdown lacks %q:\n%s", check.want, check.got)
			}
		})
	}
}
