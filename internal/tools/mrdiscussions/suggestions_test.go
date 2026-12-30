// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// suggestions_test.go covers the two applies of merge request code
// suggestions, PUT /suggestions/:id/apply and PUT /suggestions/batch_apply:
// the route and body each sends, the commit message sent only when given,
// the refusals before any request (a missing, non-positive or repeated ID),
// the hint each kind of GitLab refusal carries, the context each request
// carries, and the Markdown each renders.
package mrdiscussions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two routes the applies send, for suggestion 9 in the first.
const (
	pathSuggestion9Apply = "/api/v4/suggestions/9/apply"
	pathBatchApply       = "/api/v4/suggestions/batch_apply"
)

// appliedSuggestionJSON is suggestion 9 as GitLab answers its apply.
const appliedSuggestionJSON = `{"id":9,"from_line":3,"to_line":4,"appliable":false,"applied":true,"from_content":"old\n","to_content":"new\n"}`

// recordedRequest is what a mocked apply received, kept under a mutex
// because the handler runs on the server's goroutine.
type recordedRequest struct {
	mu     sync.Mutex
	method string
	path   string
	body   map[string]any
}

// record keeps the method, path and decoded JSON body of r, reporting a body
// that does not decode rather than aborting off the test goroutine.
func (rec *recordedRequest) record(t *testing.T, r *http.Request) {
	t.Helper()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		t.Errorf("reading the request body: %v", err)
	}
	var body map[string]any
	if len(raw) > 0 {
		if err = json.Unmarshal(raw, &body); err != nil {
			t.Errorf("decoding the request body %q: %v", raw, err)
		}
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.method, rec.path, rec.body = r.Method, r.URL.Path, body
}

// snapshot returns what was recorded.
func (rec *recordedRequest) snapshot() (method, path string, body map[string]any) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return rec.method, rec.path, rec.body
}

// TestApplySuggestion_Success_SendsThePutAndPublishesTheSuggestion holds the
// apply to its route and verb, to a body that carries the commit message
// only when one is given, and to every field of the suggestion GitLab
// answers.
func TestApplySuggestion_Success_SendsThePutAndPublishesTheSuggestion(t *testing.T) {
	tests := []struct {
		name        string
		message     string
		wantMessage any
	}{
		{name: "with a commit message", message: "Apply the review", wantMessage: "Apply the review"},
		{name: "without one", message: "", wantMessage: nil},
		{name: "blank", message: "  \n", wantMessage: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var rec recordedRequest
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				rec.record(t, r)
				testutil.RespondJSON(w, http.StatusOK, appliedSuggestionJSON)
			}))

			out, err := ApplySuggestion(t.Context(), client, ApplySuggestionInput{SuggestionID: 9, CommitMessage: tt.message})
			if err != nil {
				t.Fatalf("ApplySuggestion() error: %v", err)
			}
			method, path, body := rec.snapshot()
			if method != http.MethodPut || path != pathSuggestion9Apply {
				t.Errorf("request = %s %s, want PUT %s", method, path, pathSuggestion9Apply)
			}
			if got, ok := body["commit_message"]; tt.wantMessage == nil && ok || tt.wantMessage != nil && got != tt.wantMessage {
				t.Errorf("body = %v, want commit_message %v", body, tt.wantMessage)
			}
			want := SuggestionOutput{ID: 9, FromLine: 3, ToLine: 4, Appliable: false, Applied: true, FromContent: "old\n", ToContent: "new\n"}
			if out.ID != want.ID || out.FromLine != want.FromLine || out.ToLine != want.ToLine || out.Appliable != want.Appliable ||
				out.Applied != want.Applied || out.FromContent != want.FromContent || out.ToContent != want.ToContent {
				t.Errorf("ApplySuggestion() = %+v, want %+v", out, want)
			}
		})
	}
}

// TestBatchApplySuggestions_Success_SendsEveryIDOnce holds the batch to its
// route and verb, to a body naming the IDs as GitLab spells them, ids, and
// to every suggestion GitLab answers.
func TestBatchApplySuggestions_Success_SendsEveryIDOnce(t *testing.T) {
	var rec recordedRequest
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(t, r)
		testutil.RespondJSON(w, http.StatusOK, `[`+appliedSuggestionJSON+`,{"id":10,"from_line":7,"to_line":7,"applied":true}]`)
	}))

	out, err := BatchApplySuggestions(t.Context(), client, BatchApplySuggestionsInput{SuggestionIDs: []int64{9, 10}, CommitMessage: "Apply both"})
	if err != nil {
		t.Fatalf("BatchApplySuggestions() error: %v", err)
	}
	method, path, body := rec.snapshot()
	if method != http.MethodPut || path != pathBatchApply {
		t.Errorf("request = %s %s, want PUT %s", method, path, pathBatchApply)
	}
	ids, _ := body["ids"].([]any)
	if len(ids) != 2 || ids[0] != float64(9) || ids[1] != float64(10) || body["commit_message"] != "Apply both" {
		t.Errorf("body = %v, want ids [9 10] and the commit message", body)
	}
	if _, named := body["suggestion_ids"]; named {
		t.Errorf("body = %v, carries the input's name suggestion_ids rather than GitLab's ids", body)
	}
	if len(out.Suggestions) != 2 || out.Suggestions[0].ID != 9 || out.Suggestions[1].ID != 10 || !out.Suggestions[1].Applied {
		t.Errorf("BatchApplySuggestions() = %+v, want suggestions 9 and 10 applied", out.Suggestions)
	}
}

// TestBatchApplySuggestions_EmptyAnswer_IsAnEmptyList holds a batch GitLab
// answered with null to an empty list rather than null.
func TestBatchApplySuggestions_EmptyAnswer_IsAnEmptyList(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `null`)
	}))
	out, err := BatchApplySuggestions(t.Context(), client, BatchApplySuggestionsInput{SuggestionIDs: []int64{9}})
	if err != nil {
		t.Fatalf("BatchApplySuggestions() error: %v", err)
	}
	if out.Suggestions == nil || len(out.Suggestions) != 0 {
		t.Errorf("Suggestions = %#v, want an empty list rather than null", out.Suggestions)
	}
}

// suggestionErrorCase is one refusal of an apply: the input, what GitLab
// answers when the input reaches it (no status means it must not), and the
// text the error must carry.
type suggestionErrorCase struct {
	name     string
	status   int
	body     string
	wantText string
}

// gitLabRefusals are the refusals both applies share once a request is
// sent: a suggestion not found, one GitLab judges not appliable, and the
// caller's missing permission, each with its own hint.
var gitLabRefusals = []suggestionErrorCase{
	{name: "not found", status: http.StatusNotFound, body: `{"message":"404 Not found"}`, wantText: "a note ID is not a suggestion ID"},
	{name: "not appliable", status: http.StatusBadRequest, body: `{"message":"A suggestion is not applicable."}`, wantText: "mr_review.discussion_note_get"},
	{name: "forbidden", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, wantText: "permission to push"},
	{name: "conflict", status: http.StatusConflict, body: `{"message":"conflict"}`, wantText: "conflict"},
}

// runSuggestionErrorCases calls apply once per case against a GitLab that
// answers it, and holds each to its error text and, for an input refused
// before sending, to no request.
func runSuggestionErrorCases(t *testing.T, cases []suggestionErrorCase, apply func(context.Context, *gitlabclient.Client) error) {
	t.Helper()
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			err := apply(t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestApplySuggestion_Errors covers the refusals of the single apply: a
// missing suggestion ID before any request, and GitLab's refusals.
func TestApplySuggestion_Errors(t *testing.T) {
	t.Run("missing suggestion_id", func(t *testing.T) {
		client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
		_, err := ApplySuggestion(t.Context(), client, ApplySuggestionInput{})
		if err == nil || !strings.Contains(err.Error(), "suggestion_id") {
			t.Fatalf("ApplySuggestion() error = %v, want one naming suggestion_id", err)
		}
	})
	runSuggestionErrorCases(t, gitLabRefusals, func(ctx context.Context, client *gitlabclient.Client) error {
		_, err := ApplySuggestion(ctx, client, ApplySuggestionInput{SuggestionID: 9})
		return err
	})
}

// TestBatchApplySuggestions_Errors covers the refusals of the batch: an
// empty list, a non-positive ID and an ID named twice, each before any
// request, and GitLab's refusals.
func TestBatchApplySuggestions_Errors(t *testing.T) {
	local := []struct {
		name     string
		ids      []int64
		wantText string
	}{
		{name: "no IDs", ids: nil, wantText: "suggestion_ids is required"},
		{name: "a zero ID", ids: []int64{9, 0}, wantText: "holds 0"},
		{name: "a negative ID", ids: []int64{-3}, wantText: "holds -3"},
		{name: "an ID twice", ids: []int64{9, 10, 9}, wantText: "names 9 twice"},
	}
	for _, tt := range local {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			_, err := BatchApplySuggestions(t.Context(), client, BatchApplySuggestionsInput{SuggestionIDs: tt.ids})
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("BatchApplySuggestions() error = %v, want one naming %q", err, tt.wantText)
			}
		})
	}
	runSuggestionErrorCases(t, gitLabRefusals, func(ctx context.Context, client *gitlabclient.Client) error {
		_, err := BatchApplySuggestions(ctx, client, BatchApplySuggestionsInput{SuggestionIDs: []int64{9, 10}})
		return err
	})
}

// TestSuggestions_RequestThatCannotBeBuilt_ReturnsTheError holds both applies
// to the failure that refuses their request before it is sent.
func TestSuggestions_RequestThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	t.Run("one", func(t *testing.T) {
		client, refused := testutil.NewRefusingClient(t)
		_, err := ApplySuggestion(t.Context(), client, ApplySuggestionInput{SuggestionID: 9})
		refused.AssertOnly(t, err, http.MethodPut, pathSuggestion9Apply)
	})
	t.Run("batch", func(t *testing.T) {
		client, refused := testutil.NewRefusingClient(t)
		_, err := BatchApplySuggestions(t.Context(), client, BatchApplySuggestionsInput{SuggestionIDs: []int64{9}})
		refused.AssertOnly(t, err, http.MethodPut, pathBatchApply)
	})
}

// TestSuggestions_CancelledContext_SendsNothing holds both applies, called
// with a context that has already ended, to returning at once.
func TestSuggestions_CancelledContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ApplySuggestion(ctx, client, ApplySuggestionInput{SuggestionID: 9}); !errors.Is(err, context.Canceled) {
		t.Errorf("ApplySuggestion() error = %v, want context.Canceled", err)
	}
	if _, err := BatchApplySuggestions(ctx, client, BatchApplySuggestionsInput{SuggestionIDs: []int64{9}}); !errors.Is(err, context.Canceled) {
		t.Errorf("BatchApplySuggestions() error = %v, want context.Canceled", err)
	}
}

// TestApplySuggestion_CarriesTheCallersContext holds the single apply's
// request to the handler's context.
func TestApplySuggestion_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, appliedSuggestionJSON)
	})
	if _, err := ApplySuggestion(ctx, client, ApplySuggestionInput{SuggestionID: 9}); !errors.Is(err, context.Canceled) {
		t.Fatalf("ApplySuggestion() error = %v, want context.Canceled", err)
	}
}

// TestBatchApplySuggestions_CarriesTheCallersContext holds the batch's
// request to the handler's context.
func TestBatchApplySuggestions_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	})
	if _, err := BatchApplySuggestions(ctx, client, BatchApplySuggestionsInput{SuggestionIDs: []int64{9}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("BatchApplySuggestions() error = %v, want context.Canceled", err)
	}
}

// TestFormatSuggestionMarkdown covers the card of one applied suggestion:
// its ID, a line range and a single line, its flags, content that holds a
// fence of its own kept inside a longer one, and the next steps.
func TestFormatSuggestionMarkdown(t *testing.T) {
	got := FormatSuggestionMarkdown(SuggestionOutput{ID: 9, FromLine: 3, ToLine: 4, Applied: true, FromContent: "```\nold\n", ToContent: "new\n"})
	for _, want := range []string{"## Suggestion 9", "- **Lines**: 3-4", "- **Applied**: " + toolutil.BoolEmoji(true), "````\n```\nold\n````", actionDiscussionNoteGet, actionMRChangesGet} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("card lacks %q:\n%s", want, got)
			}
		})
	}
	if single := FormatSuggestionMarkdown(SuggestionOutput{ID: 1, FromLine: 5, ToLine: 5}); !strings.Contains(single, "- **Lines**: 5\n") {
		t.Errorf("a one-line suggestion rendered %q, want its line alone", single)
	}
}

// TestFormatSuggestionListMarkdown covers the table of a batch: the empty
// batch, and a row per suggestion with the next steps.
func TestFormatSuggestionListMarkdown(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		if got := FormatSuggestionListMarkdown(SuggestionListOutput{}); got != "No applied suggestions found.\n" {
			t.Errorf("empty batch rendered %q", got)
		}
	})
	t.Run("rows", func(t *testing.T) {
		got := FormatSuggestionListMarkdown(SuggestionListOutput{Suggestions: []toolutil.SuggestionOutput{
			{ID: 9, FromLine: 3, ToLine: 4, Applied: true},
			{ID: 10, FromLine: 7, ToLine: 7, Applied: true},
		}})
		for _, want := range []string{"Applied Suggestions (2)", "| 9 | 3-4 |", "| 10 | 7 |", actionDiscussionList, actionMRChangesGet} {
			t.Run(want, func(t *testing.T) {
				if !strings.Contains(got, want) {
					t.Errorf("table lacks %q:\n%s", want, got)
				}
			})
		}
	})
}
