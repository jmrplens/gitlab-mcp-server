// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// hook_events_test.go covers the delivered events of a group hook: the route
// and query they send, the page size the route caps at 20, the secret token
// blanked out of a delivery's request headers, the refusals before any
// request, the caller's context and the Markdown they render.
package groups

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// hookEventJSON is one WebHookLog entity, written by a release that did not
// redact the token.
const hookEventJSON = `{"id":9,"url":"https://hooks.example.com/x","trigger":"push_hooks","request_headers":{"X-Gitlab-Token":"s3cret","Content-Type":"application/json"},` +
	`"request_data":{"event_name":"push"},"response_headers":{"Server":"x"},"response_body":"ok","execution_duration":0.25,"response_status":"200","created_at":"2026-01-02T03:04:05Z"}`

// TestHookEventList_Success_CapsThePageAndBlanksTheToken holds the listing to
// its route and query, to a page no larger than 20, and to a delivery whose
// token never reaches the output.
func TestHookEventList_Success_CapsThePageAndBlanksTheToken(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.EscapedPath() != "/api/v4/groups/my%2Fgroup/hooks/4/events" || q.Get("per_page") != "20" || q.Get("status") != "500,server_failure" {
			t.Errorf("request = %s?%s, want hook 4's events, 20 per page, by status", r.URL.EscapedPath(), r.URL.RawQuery)
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+hookEventJSON+`,null]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))
	out, err := HookEventList(t.Context(), client, HookEventListInput{GroupID: "my/group", HookID: 4, Status: []string{"500", "server_failure"}, PerPage: 100})
	if err != nil {
		t.Fatalf("HookEventList() error: %v", err)
	}
	if len(out.Events) != 1 || out.HookID != 4 || out.Events[0].RequestHeaders["X-Gitlab-Token"] != redactedHeader ||
		out.Events[0].RequestHeaders["Content-Type"] != "application/json" || string(out.Events[0].RequestData) != `{"event_name":"push"}` {
		t.Fatalf("HookEventList() = %+v, want the one event with its token blanked", out)
	}
	md := FormatHookEventListMarkdown(out)
	if strings.Contains(md, "s3cret") || !strings.Contains(md, "push_hooks") || !strings.Contains(md, "0.25") {
		t.Errorf("Markdown = %s, want the event without its token", md)
	}
	if !strings.Contains(FormatHookEventListMarkdown(HookEventListOutput{HookID: 4}), "No events") {
		t.Errorf("empty Markdown does not say there are none")
	}
	if redactHookHeaders(nil) != nil {
		t.Errorf("redactHookHeaders(nil) is not nil")
	}
}

// TestHookEventList_Refusals holds the listing to refusing an incomplete
// input before any request, and to the hint a 404 carries.
func TestHookEventList_Refusals(t *testing.T) {
	tests := []struct {
		name   string
		input  HookEventListInput
		status int
		want   string
	}{
		{name: "without group", input: HookEventListInput{HookID: 4}, want: "group_id"},
		{name: "without hook", input: HookEventListInput{GroupID: "7"}, want: "hook_id"},
		{name: "missing hook", input: HookEventListInput{GroupID: "7", HookID: 4}, status: http.StatusNotFound, want: "group.hook_list"},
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
			if _, err := HookEventList(t.Context(), client, tt.input); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestHookEventList_CarriesTheCallersContext holds the listing to sending its
// request with the caller's context.
func TestHookEventList_CarriesTheCallersContext(t *testing.T) {
	input := HookEventListInput{GroupID: "7", HookID: 4}
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	})
	if _, err := HookEventList(ctx, client, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	ended := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := HookEventList(testutil.CancelledCtx(t), ended, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}
