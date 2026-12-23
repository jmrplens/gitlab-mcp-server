// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// sequence_test.go covers a commit's sequence number, GET
// /projects/:id/repository/commits/:sha/sequence: the route and query it
// sends, the count it answers with, the refusals before any request, the
// hint a 404 carries, the context the request carries, and the card it
// renders.
package commits

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestGetSequence_Success_SendsTheRouteAndAnswersTheCount holds the read to
// the route GitLab mounts, to first_parent sent only when asked for, and to
// the count GitLab answers.
func TestGetSequence_Success_SendsTheRouteAndAnswersTheCount(t *testing.T) {
	for _, tc := range []struct {
		name        string
		firstParent bool
		wantQuery   string
	}{
		{"every parent", false, ""},
		{"first parent only", true, "first_parent=true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.EscapedPath() != "/api/v4/projects/group%2Fproject/repository/commits/feature%2Fx/sequence" {
					t.Errorf("request = %s %s, want the sequence route", r.Method, r.URL.EscapedPath())
				}
				if r.URL.RawQuery != tc.wantQuery {
					t.Errorf("query = %q, want %q", r.URL.RawQuery, tc.wantQuery)
				}
				testutil.RespondJSON(w, http.StatusOK, `{"count":42}`)
			}))
			out, err := GetSequence(t.Context(), client, SequenceInput{ProjectID: "group/project", SHA: "feature/x", FirstParent: tc.firstParent})
			if err != nil {
				t.Fatalf("GetSequence() error: %v", err)
			}
			if out.Count != 42 || out.SHA != "feature/x" || out.ProjectID != "group/project" || out.FirstParent != tc.firstParent {
				t.Errorf("GetSequence() = %+v, want count 42 for feature/x", out)
			}
		})
	}
}

// TestGetSequence_Errors covers the refusals: each missing identifier before
// any request, the 404 with the hint naming the commit reads, and another
// refusal without it.
func TestGetSequence_Errors(t *testing.T) {
	valid := SequenceInput{ProjectID: "42", SHA: "abc"}
	for _, tc := range []struct {
		name     string
		input    SequenceInput
		status   int
		wantText string
		notText  string
	}{
		{name: "missing project_id", input: SequenceInput{SHA: "abc"}, wantText: "project_id"},
		{name: "missing sha", input: SequenceInput{ProjectID: "42"}, wantText: "sha is required"},
		{name: "not found", input: valid, status: http.StatusNotFound, wantText: actionCommitList},
		{name: "server error", input: valid, status: http.StatusInternalServerError, wantText: opSequence, notText: actionCommitList},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tc.status, `{"message":"refused"}`)
			}))
			_, err := GetSequence(t.Context(), client, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.wantText) {
				t.Fatalf("GetSequence() error = %v, want one naming %q", err, tc.wantText)
			}
			if tc.notText != "" && strings.Contains(err.Error(), tc.notText) {
				t.Errorf("GetSequence() error = %v, want no %q", err, tc.notText)
			}
			if tc.status == 0 && requests.Load() != 0 {
				t.Errorf("GetSequence() sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestGetSequence_CancelledContext_SendsNothing holds a call whose context has
// already ended to returning at once.
func TestGetSequence_CancelledContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := GetSequence(ctx, client, SequenceInput{ProjectID: "42", SHA: "abc"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("GetSequence() error = %v, want context.Canceled", err)
	}
}

// TestGetSequence_CarriesTheCallersContext holds the request to the handler's
// context.
func TestGetSequence_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"count":1}`)
	})
	if _, err := GetSequence(ctx, client, SequenceInput{ProjectID: "42", SHA: "abc"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("GetSequence() error = %v, want context.Canceled", err)
	}
}

// TestGetSequence_RequestNotBuilt_ReturnsTheErrorAndSendsNothing holds
// GetSequence to the error client-go reports when it cannot build the request,
// under its own operation, rather than answering a count of zero.
func TestGetSequence_RequestNotBuilt_ReturnsTheErrorAndSendsNothing(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := GetSequence(t.Context(), client, SequenceInput{ProjectID: "group/app", SHA: "feat/x"})
	refused.AssertOnly(t, err, http.MethodGet, "/api/v4/projects/group%2Fapp/repository/commits/feat%2Fx/sequence")
	if err != nil && !strings.HasPrefix(err.Error(), opSequence+": ") {
		t.Errorf("error = %v, want it reported under %s", err, opSequence)
	}
}

// TestFormatSequenceMarkdown asserts the card names the commit, escaped as a
// heading, the count and the parent mode, and points at the commit read.
func TestFormatSequenceMarkdown(t *testing.T) {
	md := FormatSequenceMarkdown(SequenceOutput{ProjectID: "group/project", SHA: "feat[1]", Count: 7, FirstParent: true})
	for _, want := range []string{"## Commit Sequence: feat&#91;1]", "group/project", "**Count**: 7", "First Parent Only", actionCommitGet} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown lacks %q:\n%s", want, md)
			}
		})
	}
}
