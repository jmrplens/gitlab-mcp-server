// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// hook_events_test.go covers a webhook's delivered events: the listing's
// route, filters and mapping, the resend, the refusals before any request,
// the hints a refusal carries and the context each request carries.
package projects

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// hookEventsJSON is two logged deliveries: one answered 200, one that failed
// before any answer, which GitLab logs as "internal error".
const hookEventsJSON = `[` +
	`{"id":1,"url":"https://hooks.example.com","trigger":"push_hooks","request_headers":{"X-Gitlab-Token":"[REDACTED]"},` +
	`"request_data":{"object_kind":"push"},"response_headers":{"Content-Type":"text/plain"},"response_body":"ok","execution_duration":0.25,` +
	`"response_status":200,"created_at":"2026-12-01T10:00:00Z"},` +
	`{"id":2,"url":"https://hooks.example.com","trigger":"issue_hooks","execution_duration":1,"response_status":"internal error"}]`

// TestListHookEvents_SendsItsFiltersAndMapsEachDelivery holds the listing to
// its route and status filter, and each delivery to its fields, the status
// read as a number or as GitLab's text.
func TestListHookEvents_SendsItsFiltersAndMapsEachDelivery(t *testing.T) {
	client, mock := newSettingsMock(t, http.StatusOK, hookEventsJSON)
	out, err := ListHookEvents(t.Context(), client, HookEventListInput{ProjectID: "g/p", HookID: 9, Status: []string{"successful", "500"}})
	if err != nil {
		t.Fatalf("ListHookEvents() error: %v", err)
	}
	got, _ := mock.request()
	if got.method != http.MethodGet || got.path != "/api/v4/projects/g%2Fp/hooks/9/events" {
		t.Errorf("request = %s %s, want the hook's events", got.method, got.path)
	}
	if got.query != "status%5B%5D=successful&status%5B%5D=500" {
		t.Errorf("query = %q, want both statuses", got.query)
	}
	if out.HookID != 9 || len(out.Events) != 2 {
		t.Fatalf("output = %+v, want two events of hook 9", out)
	}
	first, second := out.Events[0], out.Events[1]
	if first.ResponseStatus != "200" || first.Trigger != "push_hooks" || first.CreatedAt != "2026-12-01T10:00:00Z" ||
		first.RequestHeaders["X-Gitlab-Token"] != "[REDACTED]" || first.ResponseBody != "ok" || first.ExecutionDuration != 0.25 {
		t.Errorf("first event = %+v", first)
	}
	if second.ResponseStatus != "internal error" || second.CreatedAt != "" {
		t.Errorf("second event = %+v, want the text status and no time", second)
	}
}

// TestResponseStatusText covers each shape a logged status arrives in.
func TestResponseStatusText(t *testing.T) {
	tests := []struct {
		name   string
		status any
		want   string
	}{
		{name: "absent", status: nil, want: ""},
		{name: "number", status: float64(404), want: "404"},
		{name: "text", status: "internal error", want: "internal error"},
		{name: "other", status: true, want: "true"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := responseStatusText(tt.status); got != tt.want {
				t.Errorf("responseStatusText(%v) = %q, want %q", tt.status, got, tt.want)
			}
		})
	}
}

// TestResendHookEvent_PostsToTheEventAndReportsTheStatus holds the resend to
// its route and to the status the receiver answered.
func TestResendHookEvent_PostsToTheEventAndReportsTheStatus(t *testing.T) {
	client, mock := newSettingsMock(t, http.StatusCreated, `{"response_status":202}`)
	out, err := ResendHookEvent(t.Context(), client, HookEventResendInput{ProjectID: "5", HookID: 9, HookEventID: 1})
	if err != nil {
		t.Fatalf("ResendHookEvent() error: %v", err)
	}
	got, _ := mock.request()
	if got.method != http.MethodPost || got.path != "/api/v4/projects/5/hooks/9/events/1/resend" {
		t.Errorf("request = %s %s, want the event's resend", got.method, got.path)
	}
	if out.ResponseStatus != "202" || out.HookID != 9 || out.HookEventID != 1 {
		t.Errorf("output = %+v", out)
	}
}

// TestHookEvents_Refusals covers the hints a refusal carries, an error that
// is not one, and the inputs refused before any request.
func TestHookEvents_Refusals(t *testing.T) {
	hinted := []struct {
		name   string
		status int
		call   func(context.Context, *gitlab.Client) error
		hint   string
	}{
		{name: "list not found", status: http.StatusNotFound, hint: "seven days", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListHookEvents(ctx, c, HookEventListInput{ProjectID: "5", HookID: 9})
			return err
		}},
		{name: "list forbidden", status: http.StatusForbidden, hint: "Maintainer role", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListHookEvents(ctx, c, HookEventListInput{ProjectID: "5", HookID: 9})
			return err
		}},
		{name: "list server error", status: http.StatusInternalServerError, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListHookEvents(ctx, c, HookEventListInput{ProjectID: "5", HookID: 9})
			return err
		}},
		{name: "resend not found", status: http.StatusNotFound, hint: hintHookEventResend, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ResendHookEvent(ctx, c, HookEventResendInput{ProjectID: "5", HookID: 9, HookEventID: 1})
			return err
		}},
		{name: "resend forbidden", status: http.StatusForbidden, hint: hintHookEventResend, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ResendHookEvent(ctx, c, HookEventResendInput{ProjectID: "5", HookID: 9, HookEventID: 1})
			return err
		}},
		{name: "resend rate limited", status: http.StatusTooManyRequests, hint: "five resends", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ResendHookEvent(ctx, c, HookEventResendInput{ProjectID: "5", HookID: 9, HookEventID: 1})
			return err
		}},
		{name: "resend server error", status: http.StatusInternalServerError, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ResendHookEvent(ctx, c, HookEventResendInput{ProjectID: "5", HookID: 9, HookEventID: 1})
			return err
		}},
	}
	for _, tt := range hinted {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := newSettingsMock(t, tt.status, `{"message":"refused"}`)
			err := tt.call(t.Context(), client)
			if err == nil {
				t.Fatal("error = nil, want the refusal")
			}
			if tt.hint != "" && !strings.Contains(err.Error(), tt.hint) {
				t.Errorf("error = %v, want the hint naming %q", err, tt.hint)
			}
			if tt.hint == "" && (strings.Contains(err.Error(), "five resends") || strings.Contains(err.Error(), "seven days")) {
				t.Errorf("error = %v, want no hint", err)
			}
		})
	}
	refused := map[string]func(context.Context, *gitlab.Client) error{
		"list without project": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListHookEvents(ctx, c, HookEventListInput{HookID: 9})
			return err
		},
		"list without hook": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListHookEvents(ctx, c, HookEventListInput{ProjectID: "5"})
			return err
		},
		"resend without project": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ResendHookEvent(ctx, c, HookEventResendInput{HookID: 9, HookEventID: 1})
			return err
		},
		"resend without hook": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ResendHookEvent(ctx, c, HookEventResendInput{ProjectID: "5", HookEventID: 1})
			return err
		},
		"resend without event": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ResendHookEvent(ctx, c, HookEventResendInput{ProjectID: "5", HookID: 9})
			return err
		},
	}
	for name, call := range refused {
		t.Run(name, func(t *testing.T) {
			client, mock := newSettingsMock(t, http.StatusOK, `{}`)
			if err := call(t.Context(), client); err == nil {
				t.Fatal("error = nil, want a refusal")
			}
			if _, hits := mock.request(); hits != 0 {
				t.Errorf("%d requests sent, want none", hits)
			}
		})
	}
}

// TestHookEvents_CarryTheCallersContext holds each request to the handler's
// context, and a cancelled one to no request at all.
func TestHookEvents_CarryTheCallersContext(t *testing.T) {
	calls := map[string]func(context.Context, *gitlab.Client) error{
		"list": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListHookEvents(ctx, c, HookEventListInput{ProjectID: "5", HookID: 9})
			return err
		},
		"resend": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ResendHookEvent(ctx, c, HookEventResendInput{ProjectID: "5", HookID: 9, HookEventID: 1})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
		t.Run(name+" cancelled", func(t *testing.T) {
			client, mock := newSettingsMock(t, http.StatusOK, `[]`)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
			if _, hits := mock.request(); hits != 0 {
				t.Errorf("%d requests sent, want none", hits)
			}
		})
	}
}

// TestListHookEvents_EveryOfferedField_ReachesTheQuery sets every filter the
// event listing offers and holds each to the query, which is what R-PARAM
// reads from the request inventory. The status filter goes as status[].
func TestListHookEvents_EveryOfferedField_ReachesTheQuery(t *testing.T) {
	var sent sentKeysRecorder
	input := HookEventListInput{ProjectID: "42"}
	fillOffered(&input, map[string]any{"status": []string{"successful"}}, "project_id")
	if _, err := ListHookEvents(t.Context(), recordingClient(t, &sent, `[]`), input); err != nil {
		t.Fatalf("ListHookEvents() error: %v", err)
	}
	sent.assertSent(t, offeredKeys(reflect.TypeFor[HookEventListInput](), "project_id", "hook_id"), nil)
}
