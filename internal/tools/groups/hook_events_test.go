// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// hook_events_test.go covers the delivered events of a group hook: the route
// and query they send, the page size the route caps at 20, the secret token
// blanked out of a delivery's request headers, the refusals before any
// request, the caller's context and the Markdown they render.
package groups

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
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
		if r.URL.EscapedPath() != "/api/v4/groups/my%2Fgroup/hooks/4/events" || q.Get("page") != "2" || q.Get("per_page") != "20" || q.Get("status") != "500,server_failure" {
			t.Errorf("request = %s?%s, want page 2 of hook 4's events, 20 per page, by status", r.URL.EscapedPath(), r.URL.RawQuery)
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+hookEventJSON+`,null]`, testutil.PaginationHeaders{Page: "2", PerPage: "20", Total: "21", TotalPages: "2"})
	}))
	out, err := HookEventList(t.Context(), client, HookEventListInput{GroupID: "my/group", HookID: 4, Status: []string{"500", "server_failure"}, Page: 2, PerPage: 100})
	if err != nil {
		t.Fatalf("HookEventList() error: %v", err)
	}
	if len(out.Events) != 1 || out.HookID != 4 || out.Events[0].RequestHeaders["X-Gitlab-Token"] != redactedHeader ||
		out.Events[0].RequestHeaders["Content-Type"] != "application/json" {
		t.Fatalf("HookEventList() = %+v, want the one event with its token blanked", out)
	}
	if data, ok := out.Events[0].RequestData.(map[string]any); !ok || data["event_name"] != "push" {
		t.Fatalf("RequestData = %#v, want the delivered payload as an object", out.Events[0].RequestData)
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

// TestRedactHookHeaders_TheTokenHeader_IsBlankedOnlyWhenItCarriesOne verifies
// the token is blanked however the header is spelled, and that an empty one
// stays empty: written as redacted it would say the hook has a secret it has
// not.
func TestRedactHookHeaders_TheTokenHeader_IsBlankedOnlyWhenItCarriesOne(t *testing.T) {
	for _, tc := range []struct{ name, key, value, want string }{
		{name: "a token", key: "X-Gitlab-Token", value: "s3cret", want: redactedHeader},
		{name: "a token under a lower case header", key: "x-gitlab-token", value: "s3cret", want: redactedHeader},
		{name: "no token", key: "X-Gitlab-Token", value: "", want: ""},
		{name: "another header", key: "X-Gitlab-Event", value: "Push Hook", want: "Push Hook"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := redactHookHeaders(map[string]string{tc.key: tc.value})
			if value, present := got[tc.key]; !present || value != tc.want || len(got) != 1 {
				t.Errorf("redactHookHeaders(%s: %q) = %v, want %q", tc.key, tc.value, got, tc.want)
			}
		})
	}
}

// TestHookEventList_OutputSchema_AcceptsADeliveredPayload holds the published
// output schema to accepting a page whose event carries its request_data
// object. The individual surface validates every result against that schema,
// and a json.RawMessage field was given a byte-array schema that refused the
// object, so the listing failed there for every page that held an event.
func TestHookEventList_OutputSchema_AcceptsADeliveredPayload(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+hookEventJSON+`]`)
	}))
	out, err := HookEventList(t.Context(), client, HookEventListInput{GroupID: "7", HookID: 4})
	if err != nil {
		t.Fatalf("HookEventList() error: %v", err)
	}
	raw, err := json.Marshal(toolutil.SchemaForRoute[HookEventListOutput]())
	if err != nil {
		t.Fatalf("marshal schema: %v", err)
	}
	var schema jsonschema.Schema
	if err = json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatalf("resolve schema: %v", err)
	}
	body, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal output: %v", err)
	}
	var instance map[string]any
	if err = json.Unmarshal(body, &instance); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if err = resolved.Validate(instance); err != nil {
		t.Fatalf("output schema refuses a page with one event: %v", err)
	}
}

// TestHookEventList_Refusals holds the listing to refusing an incomplete
// input before any request, to the hook hint a 404 carries, and to the role
// hint a permission refusal carries and a 404 does not.
func TestHookEventList_Refusals(t *testing.T) {
	tests := []struct {
		name    string
		input   HookEventListInput
		status  int
		body    string
		want    string
		notWant string
	}{
		{name: "without group", input: HookEventListInput{HookID: 4}, want: "group_id"},
		{name: "without hook", input: HookEventListInput{GroupID: "7"}, want: "hook_id"},
		{name: "missing hook", input: HookEventListInput{GroupID: "7", HookID: 4}, status: http.StatusNotFound, body: `{"message":"404 Not found"}`, want: "group.hook_list", notWant: "Owner role"},
		{name: "caller below Owner", input: HookEventListInput{GroupID: "7", HookID: 4}, status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, want: "Owner role", notWant: "group.hook_list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := testutil.ForbiddenHandler(t)
			if tt.status != 0 {
				handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, tt.status, tt.body)
				})
			}
			client := testutil.NewTestClient(t, handler)
			_, err := HookEventList(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
			if tt.notWant != "" && strings.Contains(err.Error(), tt.notWant) {
				t.Fatalf("error = %v, want none naming %q", err, tt.notWant)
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
