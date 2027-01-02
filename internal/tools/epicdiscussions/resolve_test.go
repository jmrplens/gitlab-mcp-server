// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// resolve_test.go covers the resolution of an epic thread over REST: the
// route it sends by the epic's ID and the thread's hex ID, the body it
// carries, the thread it decodes, the refusals before any request, the hint
// a 404 carries, a request that cannot be built and the caller's context.
package epicdiscussions

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// resolvedThreadJSON is a thread GitLab answers after resolving it: a
// resolvable note, resolved and imported, and a system note that is not
// resolvable.
const resolvedThreadJSON = `{"id":"abc123","individual_note":false,"notes":[` +
	`{"id":31,"body":"first","author":{"username":"alice"},"created_at":"2026-01-02T03:04:05Z","noteable_id":4,"noteable_type":"Epic","imported":true,` +
	`"resolvable":true,"resolved":true,"resolved_at":"2026-01-03T03:04:05Z","resolved_by":{"username":"bob"}},` +
	`{"id":32,"body":"changed","author":{"username":"bot"},"system":true,"resolvable":false},null]}`

// TestResolve_Success_SendsTheResolutionAndDecodesTheThread holds the action
// to its route, its body, and the thread's resolution it reads off the notes.
func TestResolve_Success_SendsTheResolutionAndDecodesTheThread(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.EscapedPath() != "/api/v4/groups/my%2Fgroup/epics/4/discussions/abc123" {
			t.Errorf("request = %s %s", r.Method, r.URL.EscapedPath())
		}
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"resolved":true`) {
			t.Errorf("body = %s, want resolved true", body)
		}
		testutil.RespondJSON(w, http.StatusOK, resolvedThreadJSON)
	}))
	resolved := true
	out, err := Resolve(t.Context(), client, ResolveInput{FullPath: "my/group", EpicID: 4, DiscussionID: "gid://gitlab/Discussion/abc123", Resolved: &resolved})
	if err != nil {
		t.Fatalf("Resolve() error: %v", err)
	}
	if out.ID != "abc123" || !out.Resolvable || !out.Resolved || out.ResolvedBy != "bob" || len(out.Notes) != 2 || out.Notes[0].Author != "alice" {
		t.Fatalf("Resolve() = %+v, want the resolved thread abc123 with its two notes", out)
	}
	// client-go's Note does not model imported; the flag is read from the
	// same answer, note by note.
	if !out.Notes[0].Imported || out.Notes[1].Imported {
		t.Errorf("imported = %t, %t; want the first note imported and the second not", out.Notes[0].Imported, out.Notes[1].Imported)
	}
	if md := FormatMarkdownString(out); !strings.Contains(md, "first") {
		t.Errorf("Markdown = %s, want the thread's note", md)
	}
}

// TestDiscussionOutputFromREST_Unresolved_ClearsTheResolver holds a thread
// with one unresolved resolvable note to an unresolved thread with no
// resolver, and a thread of no resolvable note to one that is not resolvable.
func TestDiscussionOutputFromREST_Unresolved_ClearsTheResolver(t *testing.T) {
	tests := []struct {
		name           string
		resolvedNotes  []bool
		wantResolvable bool
		wantResolved   bool
	}{
		{name: "one of two resolved", resolvedNotes: []bool{true, false}, wantResolvable: true},
		{name: "the second of two resolved", resolvedNotes: []bool{false, true}, wantResolvable: true},
		{name: "both resolved", resolvedNotes: []bool{true, true}, wantResolvable: true, wantResolved: true},
		{name: "none resolvable", resolvedNotes: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				notes := make([]string, 0, len(tt.resolvedNotes))
				for i, r := range tt.resolvedNotes {
					resolvedBy := `{}`
					if r {
						resolvedBy = `{"username":"bob"}`
					}
					notes = append(notes, `{"id":`+strconv.Itoa(i+1)+`,"resolvable":true,"resolved":`+strconv.FormatBool(r)+`,"resolved_by":`+resolvedBy+`}`)
				}
				if len(notes) == 0 {
					notes = append(notes, `{"id":1,"resolvable":false}`)
				}
				testutil.RespondJSON(w, http.StatusOK, `{"id":"d","notes":[`+strings.Join(notes, ",")+`]}`)
			}))
			reopen := false
			out, err := Resolve(t.Context(), client, ResolveInput{FullPath: "g", EpicID: 4, DiscussionID: "d", Resolved: &reopen})
			if err != nil {
				t.Fatalf("Resolve() error: %v", err)
			}
			if out.Resolvable != tt.wantResolvable || out.Resolved != tt.wantResolved || (!tt.wantResolved && out.ResolvedBy != "") {
				t.Errorf("thread = %+v, want resolvable %t, resolved %t", out, tt.wantResolvable, tt.wantResolved)
			}
		})
	}
}

// TestResolve_Refusals holds the action to refusing an incomplete input
// before any request, and to the hint naming the epic's ID a 404 carries.
func TestResolve_Refusals(t *testing.T) {
	yes := true
	tests := []struct {
		name   string
		input  ResolveInput
		status int
		want   string
	}{
		{name: "without group", input: ResolveInput{EpicID: 4, DiscussionID: "d", Resolved: &yes}, want: "full_path"},
		{name: "without epic", input: ResolveInput{FullPath: "g", DiscussionID: "d", Resolved: &yes}, want: "epic_id"},
		{name: "without thread", input: ResolveInput{FullPath: "g", EpicID: 4, DiscussionID: " ", Resolved: &yes}, want: "discussion_id"},
		{name: "without resolution", input: ResolveInput{FullPath: "g", EpicID: 4, DiscussionID: "d"}, want: "resolved"},
		{name: "an iid for the epic", input: ResolveInput{FullPath: "g", EpicID: 2, DiscussionID: "d", Resolved: &yes}, status: http.StatusNotFound, want: "not its iid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := testutil.ForbiddenHandler(t)
			if tt.status != 0 {
				handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, tt.status, `{"message":"404 Not found"}`)
				})
			}
			client := testutil.NewTestClient(t, handler)
			if _, err := Resolve(t.Context(), client, tt.input); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestResolve_UndecodableThread_IsAnError holds an answer that does not
// decode, whether its notes or one note's fields, to an error rather than a
// thread read in part.
func TestResolve_UndecodableThread_IsAnError(t *testing.T) {
	yes := true
	for _, tt := range []struct{ name, body string }{
		{name: "notes not a list", body: `{"id":"d","notes":"x"}`},
		{name: "a note's date", body: `{"id":"d","notes":[{"id":1,"created_at":"yesterday"}]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tt.body)
			}))
			if _, err := Resolve(t.Context(), client, ResolveInput{FullPath: "g", EpicID: 4, DiscussionID: "d", Resolved: &yes}); err == nil {
				t.Fatal("Resolve() error = nil, want the decoding error")
			}
		})
	}
}

// TestResolve_RequestNotBuilt_IsReportedAndSendsNothing holds a resolution
// whose request could not be built to that error under its operation. The path
// is made of escaped segments and the body holds one boolean, so no input
// makes the request fail.
func TestResolve_RequestNotBuilt_IsReportedAndSendsNothing(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	yes := true
	_, err := Resolve(t.Context(), client, ResolveInput{FullPath: "my-group", EpicID: 7, DiscussionID: "abc", Resolved: &yes})
	refused.AssertOnly(t, err, http.MethodPut, "/api/v4/groups/my-group/epics/7/discussions/abc")
	if err != nil && !strings.Contains(err.Error(), "epic_discussion_resolve") {
		t.Errorf("error = %v, want it reported under epic_discussion_resolve", err)
	}
}

// TestResolve_CarriesTheCallersContext holds the action to sending its
// request with the caller's context, and nothing under one that ended.
func TestResolve_CarriesTheCallersContext(t *testing.T) {
	yes := true
	input := ResolveInput{FullPath: "g", EpicID: 4, DiscussionID: "d", Resolved: &yes}
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	})
	if _, err := Resolve(ctx, client, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	ended := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := Resolve(testutil.CancelledCtx(t), ended, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}
