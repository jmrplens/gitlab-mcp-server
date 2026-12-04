// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mergerequests

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// mergeRefPath is the route merge_request.merge_ref sends for !7 of project 42.
const mergeRefPath = "/api/v4/projects/42/merge_requests/7/merge_ref"

// TestMergeRef_SendsTheRouteAndReadsTheCommit asserts that the action sends
// GET .../merge_ref with no query and publishes the commit GitLab answers.
func TestMergeRef_SendsTheRouteAndReadsTheCommit(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != mergeRefPath || r.URL.RawQuery != "" {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"commit_id":"854a3a7a17acbcc0bbbea170986df1eb60435f34"}`)
	}))
	out, err := MergeRef(context.Background(), client, MergeRefInput{ProjectID: "42", MRIID: 7})
	if err != nil {
		t.Fatalf("MergeRef() unexpected error: %v", err)
	}
	if out.CommitID != "854a3a7a17acbcc0bbbea170986df1eb60435f34" || out.MergeRequestIID != 7 {
		t.Errorf("MergeRef = %+v, want the commit GitLab sent for !7", out)
	}
	md := FormatMergeRefMarkdown(out)
	for _, want := range []string{"Merge Ref of !7", "854a3a7a17acbcc0bbbea170986df1eb60435f34", actionCommitGet} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown does not hold %q:\n%s", want, md)
			}
		})
	}
}

// TestMergeRef_Refusals_CarryTheirHint asserts that GitLab's 400, which a
// merge request with conflicts answers, names the conflicts, that a 404
// names the identifiers, and that a server error carries neither.
func TestMergeRef_Refusals_CarryTheirHint(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
		absent string
	}{
		{name: "conflicts", status: http.StatusBadRequest, body: `{"message":"Merge request is not mergeable"}`, want: hintMergeRefRefused, absent: hintVerifyMR},
		{name: "unknown merge request", status: http.StatusNotFound, body: `{"message":"404 Not found"}`, want: hintVerifyMR, absent: hintMergeRefRefused},
		{name: "server error", status: http.StatusInternalServerError, body: `{"message":"500"}`, want: opMergeRef, absent: hintMergeRefRefused},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, tc.body)
			}))
			_, err := MergeRef(context.Background(), client, MergeRefInput{ProjectID: "42", MRIID: 7})
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), tc.absent) {
				t.Errorf("error = %v, want one carrying %q and not %q", err, tc.want, tc.absent)
			}
		})
	}
}

// TestMergeRef_RefusedBeforeAnyRequest asserts that a call missing the
// merge request is refused before anything reaches GitLab.
func TestMergeRef_RefusedBeforeAnyRequest(t *testing.T) {
	cases := []struct {
		name  string
		input MergeRefInput
		want  string
	}{
		{name: "no project", input: MergeRefInput{MRIID: 7}, want: "project_id is required"},
		{name: "no merge request", input: MergeRefInput{ProjectID: "42"}, want: "merge_request_iid"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if _, err := MergeRef(context.Background(), client, tc.input); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one naming %q", err, tc.want)
			}
		})
	}
}

// TestMergeRef_PassesTheCallersContext asserts that the request carries the
// caller's context.
func TestMergeRef_PassesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"commit_id":"abc"}`)
	})
	if _, err := MergeRef(ctx, client, MergeRefInput{ProjectID: "42", MRIID: 7}); !errors.Is(err, context.Canceled) {
		t.Errorf("MergeRef error = %v, want context.Canceled", err)
	}
}
