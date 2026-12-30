// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// workitemrest_test.go covers what the work item REST packages share: the
// refusals before any request, the cursor page's bounds and its two ways of
// carrying a page_token, and the hint a 404 carries.
package workitemrest

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestRequireTarget_Inputs_RefuseWhatNamesNothing holds the target check to
// refusing an ended context, an empty scope and a work item iid below one,
// each naming the parameter, and to passing a complete target.
func TestRequireTarget_Inputs_RefuseWhatNamesNothing(t *testing.T) {
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	tests := []struct {
		name  string
		ctx   context.Context
		scope toolutil.StringOrInt
		iid   int64
		want  string
	}{
		{name: "ended context", ctx: ended, scope: "42", iid: 1, want: context.Canceled.Error()},
		{name: "empty scope", ctx: t.Context(), scope: "", iid: 1, want: ParamNamespaceID},
		{name: "blank scope", ctx: t.Context(), scope: "  ", iid: 1, want: ParamNamespaceID},
		{name: "zero iid", ctx: t.Context(), scope: "group/project", iid: 0, want: ParamWorkItemIID},
		{name: "negative iid", ctx: t.Context(), scope: "group/project", iid: -3, want: ParamWorkItemIID},
		{name: "complete", ctx: t.Context(), scope: "group/project", iid: 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := RequireTarget(tt.ctx, "op", ParamNamespaceID, tt.scope, tt.iid)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("RequireTarget() error = %v, want none", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("RequireTarget() error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestRequireDiscussionAndNote_Empty_NameTheParameter holds the two item
// checks to naming the parameter they refuse and passing a value.
func TestRequireDiscussionAndNote_Empty_NameTheParameter(t *testing.T) {
	if err := RequireDiscussion("op", " "); err == nil || !strings.Contains(err.Error(), "discussion_id") {
		t.Errorf("RequireDiscussion(blank) error = %v, want one naming discussion_id", err)
	}
	if err := RequireDiscussion("op", "abc"); err != nil {
		t.Errorf("RequireDiscussion(abc) error = %v, want none", err)
	}
	if err := RequireNote("op", 0); err == nil || !strings.Contains(err.Error(), "note_id") {
		t.Errorf("RequireNote(0) error = %v, want one naming note_id", err)
	}
	if err := RequireNote("op", 5); err != nil {
		t.Errorf("RequireNote(5) error = %v, want none", err)
	}
}

// TestRequireThreadNote_EachPiece_IsRefusedInOrder holds the thread checks to
// refusing the target first, then the discussion, then the note, and to
// passing a complete thread note.
func TestRequireThreadNote_EachPiece_IsRefusedInOrder(t *testing.T) {
	tests := []struct {
		name       string
		scope      toolutil.StringOrInt
		discussion string
		note       int64
		want       string
	}{
		{name: "no scope", scope: "", discussion: "abc", note: 1, want: ParamGroupID},
		{name: "no discussion", scope: "g", discussion: "", note: 1, want: "discussion_id"},
		{name: "no note", scope: "g", discussion: "abc", note: 0, want: "note_id"},
		// Several pieces missing at once name the first in the order above, so
		// a check that ran in another order would name another piece.
		{name: "nothing named", scope: "", discussion: "", note: 0, want: ParamGroupID},
		{name: "neither discussion nor note", scope: "g", discussion: "", note: 0, want: "discussion_id"},
		{name: "complete", scope: "g", discussion: "abc", note: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := RequireThreadNote(t.Context(), "op", ParamGroupID, tt.scope, 1, tt.discussion, tt.note)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("RequireThreadNote() error = %v, want none", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("RequireThreadNote() error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestCursorPage_Check_HoldsPerPageToGitLabsBounds holds per_page to 0 (the
// default) through 100.
func TestCursorPage_Check_HoldsPerPageToGitLabsBounds(t *testing.T) {
	tests := []struct {
		perPage int
		refused bool
	}{
		{perPage: 0},
		{perPage: 1},
		{perPage: MaxPerPage},
		{perPage: -1, refused: true},
		{perPage: MaxPerPage + 1, refused: true},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("per_page=%d", tt.perPage), func(t *testing.T) {
			err := CursorPage{PerPage: tt.perPage}.Check("op")
			if (err != nil) != tt.refused {
				t.Fatalf("Check(per_page=%d) error = %v, want refused=%t", tt.perPage, err, tt.refused)
			}
			if err != nil && !strings.Contains(err.Error(), "per_page") {
				t.Errorf("Check(per_page=%d) error = %v, want one naming per_page", tt.perPage, err)
			}
		})
	}
}

// TestCursorPage_PageToken_SentAsCursorOrAppliedAsTheLink holds a bare
// cursor to the cursor parameter and a published next link to the whole
// query of the request, with the query the call built dropped.
func TestCursorPage_PageToken_SentAsCursorOrAppliedAsTheLink(t *testing.T) {
	link := "https://gitlab.example.com/api/v4/projects/1/-/work_items/2/notes?cursor=eyJpZCI6IjE0In0&per_page=5"
	tests := []struct {
		name       string
		token      string
		perPage    int
		wantCursor string
		wantQuery  string
	}{
		{name: "first page", token: "", wantCursor: "", wantQuery: "sort=asc"},
		// A per_page the call names is the caller's page size, set over the
		// one the link carries.
		{name: "next link with a per_page of its own", token: link, perPage: 50, wantCursor: "", wantQuery: "cursor=eyJpZCI6IjE0In0&per_page=50"},
		{name: "bare cursor", token: "eyJpZCI6IjE0In0", wantCursor: "eyJpZCI6IjE0In0", wantQuery: "sort=asc"},
		{name: "next link", token: link, wantCursor: "", wantQuery: "cursor=eyJpZCI6IjE0In0&per_page=5"},
		// A '?' alone does not make a link: a token that does not parse as one
		// with a query is sent as the cursor, which GitLab refuses, rather than
		// being neither sent nor applied and answering the first page.
		{name: "question mark with no query", token: "abc?", wantCursor: "abc?", wantQuery: "sort=asc"},
		{name: "bad escape before the query", token: "https://gitlab.example.com/%zz?cursor=a", wantCursor: "https://gitlab.example.com/%zz?cursor=a", wantQuery: "sort=asc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			page := CursorPage{PageToken: tt.token, PerPage: tt.perPage}
			if got := page.Cursor(); got != tt.wantCursor {
				t.Errorf("Cursor() = %q, want %q", got, tt.wantCursor)
			}
			req, err := retryablehttp.NewRequest("GET", "https://gitlab.example.com/api/v4/projects/1/-/work_items/2/notes?sort=asc", nil)
			if err != nil {
				t.Fatalf("NewRequest: %v", err)
			}
			if err = page.Continuation()(req); err != nil {
				t.Fatalf("Continuation() error = %v", err)
			}
			// A query that does not parse fails the row: ParseQuery returns the
			// pairs it could read beside the error, which could compare equal.
			got, err := url.ParseQuery(req.URL.RawQuery)
			if err != nil {
				t.Fatalf("the request query %q does not parse: %v", req.URL.RawQuery, err)
			}
			want, err := url.ParseQuery(tt.wantQuery)
			if err != nil {
				t.Fatalf("the expected query %q does not parse: %v", tt.wantQuery, err)
			}
			if got.Encode() != want.Encode() {
				t.Errorf("query = %q, want %q", req.URL.RawQuery, tt.wantQuery)
			}
		})
	}
}

// TestCursorPage_CredentialInLink_IsRefused holds a page_token that carries
// a token to a refusal, since no next link GitLab writes carries one, with a
// per_page of the caller's own and without, and to leaving the request's query
// as it was.
func TestCursorPage_CredentialInLink_IsRefused(t *testing.T) {
	for _, tt := range []struct {
		name    string
		perPage int
	}{
		{name: "the link's page size"},
		{name: "a per_page of its own", perPage: 50},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req, err := retryablehttp.NewRequest("GET", "https://gitlab.example.com/api/v4/x?sort=asc", nil)
			if err != nil {
				t.Fatalf("NewRequest: %v", err)
			}
			page := CursorPage{PageToken: "https://gitlab.example.com/api/v4/x?cursor=a&private_token=secret", PerPage: tt.perPage}
			err = page.Continuation()(req)
			if err == nil || !strings.Contains(err.Error(), "private_token") {
				t.Fatalf("Continuation() error = %v, want a refusal naming private_token", err)
			}
			if req.URL.RawQuery != "sort=asc" {
				t.Errorf("query = %q after the refusal, want it unchanged", req.URL.RawQuery)
			}
		})
	}
}

// notFoundTestInput is the input of the read [TestWrapNotFound_404_IsAnInformationalResult]
// wraps, named as a note read names its target.
type notFoundTestInput struct {
	ProjectID   string `json:"project_id"`
	WorkItemIID int64  `json:"work_item_iid"`
	NoteID      int64  `json:"note_id"`
}

// TestWrapNotFound_404_IsAnInformationalResult holds a read GitLab answers
// 404 to a not-found result rather than an error: it names the object by the
// parameters as the caller wrote them, a large ID in full, and carries the
// flag that answers the same 404. Any other answer passes through.
func TestWrapNotFound_404_IsAnInformationalResult(t *testing.T) {
	var answer error
	get := func(_ context.Context, _ *gitlabclient.Client, _ notFoundTestInput) (string, error) {
		return "found", answer
	}
	route := WrapNotFound(toolutil.RouteAction(&gitlabclient.Client{}, get), "Work Item Note", ParamProjectID, ParamWorkItemIID, "note_id")
	input := map[string]any{"project_id": "group/project", "work_item_iid": float64(7), "note_id": float64(31234567)}

	answer = fmt.Errorf("noteGet: %w", gl.ErrNotFound)
	got, err := route.Handler(t.Context(), input)
	if err != nil {
		t.Fatalf("Handler() error = %v, want the not-found output", err)
	}
	want := NotFoundOutput{Resource: "Work Item Note", Identifier: "project_id group/project, work_item_iid 7, note_id 31234567"}
	if got != want {
		t.Fatalf("Handler() = %#v, want %#v", got, want)
	}
	result := formatNotFound(want)
	if !result.IsError {
		t.Error("the not-found result is not marked as an error result")
	}
	text := result.Content[0].(*mcp.TextContent).Text
	for _, part := range []string{"Work Item Note Not Found", "note_id 31234567", "work_item_rest_api", "issue.work_item_get"} {
		t.Run(part, func(t *testing.T) {
			if !strings.Contains(text, part) {
				t.Errorf("not-found text lacks %q:\n%s", part, text)
			}
		})
	}

	answer = nil
	if got, err = route.Handler(t.Context(), input); err != nil || got != "found" {
		t.Errorf("Handler() = %v, %v; want the read's own answer", got, err)
	}
}

// TestNotFoundHint_Verify_NamesTheFlag holds the 404 hint to what to verify
// followed by the flag.
func TestNotFoundHint_Verify_NamesTheFlag(t *testing.T) {
	got := NotFoundHint("verify note_id")
	if !strings.HasPrefix(got, "verify note_id; ") || !strings.Contains(got, "work_item_rest_api") {
		t.Errorf("NotFoundHint() = %q, want the verify step then the flag", got)
	}
}
