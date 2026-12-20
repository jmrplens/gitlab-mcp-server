// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// user_push_subscriptions_test.go covers the register and unregister of a
// device for push notifications: the bodies each sends, the token the
// unregister carries in its body rather than its path, the refusals and the
// feature flag the 404 names, the context each request carries, and the
// Markdown of both outputs.
package users

import (
	"context"
	"net/http"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestPushSubscriptionRegister_SendsOnlyWhatTheCallerGave holds the register
// to a body of the token and the attributes given.
func TestPushSubscriptionRegister_SendsOnlyWhatTheCallerGave(t *testing.T) {
	var body map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/user/push_subscriptions", recordBody(t, &body, http.StatusCreated, accountPushJSON))
	out, err := PushSubscriptionRegister(t.Context(), testutil.NewTestClient(t, mux), PushSubscriptionRegisterInput{
		DeviceToken: "abcdef", Platform: "ios", PayloadMode: "id_only",
	})
	if err != nil {
		t.Fatalf("PushSubscriptionRegister() error: %v", err)
	}
	if len(body) != 3 || body["device_token"] != "abcdef" || body["platform"] != "ios" || body["payload_mode"] != "id_only" {
		t.Errorf("body = %v, want exactly the token, the platform and the payload mode", body)
	}
	if out.ID != 11 || out.CreatedAt == "" || out.ContentKey != "missing" {
		t.Errorf("output = %+v, want subscription 11 with no content key held", out)
	}
}

// TestPushSubscriptionRegister_EveryAttribute_ReachesTheBody holds the
// register to a body that carries every attribute the input offers, each
// under the key POST /user/push_subscriptions declares.
func TestPushSubscriptionRegister_EveryAttribute_ReachesTheBody(t *testing.T) {
	var body map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/user/push_subscriptions", recordBody(t, &body, http.StatusCreated, accountPushJSON))
	_, err := PushSubscriptionRegister(t.Context(), testutil.NewTestClient(t, mux), PushSubscriptionRegisterInput{
		DeviceToken: "abcdef", Platform: "macos", APNSEnvironment: "sandbox", BundleID: "com.example.app",
		DeviceName: "Work Mac", AppVersion: "2.4.1", Locale: "es-ES", PayloadMode: "full",
		ContentKey: "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
	})
	if err != nil {
		t.Fatalf("PushSubscriptionRegister() error: %v", err)
	}
	want := map[string]any{
		"device_token": "abcdef", "platform": "macos", "apns_environment": "sandbox", "bundle_id": "com.example.app",
		"device_name": "Work Mac", "app_version": "2.4.1", "locale": "es-ES", "payload_mode": "full",
		"content_key": "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
	}
	assertSent(t, "register body", body, want)
}

// TestPushSubscriptionUnregister_CarriesTheTokenInTheBody holds the
// unregister to DELETE /user/push_subscriptions with the token in its body.
func TestPushSubscriptionUnregister_CarriesTheTokenInTheBody(t *testing.T) {
	var body map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v4/user/push_subscriptions", recordBody(t, &body, http.StatusNoContent, ""))
	out, err := PushSubscriptionUnregister(t.Context(), testutil.NewTestClient(t, mux), PushSubscriptionUnregisterInput{DeviceToken: "abcdef"})
	if err != nil {
		t.Fatalf("PushSubscriptionUnregister() error: %v", err)
	}
	if body["device_token"] != "abcdef" || !out.Unregistered {
		t.Errorf("body = %v, output = %+v; want the token sent and the device unregistered", body, out)
	}
}

// TestPushSubscription_MissingToken_SendsNothing verifies both actions refuse
// a blank device token before any request.
func TestPushSubscription_MissingToken_SendsNothing(t *testing.T) {
	client := refusingClient(t)
	if _, err := PushSubscriptionRegister(t.Context(), client, PushSubscriptionRegisterInput{DeviceToken: " "}); err == nil || !strings.Contains(err.Error(), "device_token") {
		t.Errorf("register error = %v, want one naming device_token", err)
	}
	if _, err := PushSubscriptionUnregister(t.Context(), client, PushSubscriptionUnregisterInput{}); err == nil || !strings.Contains(err.Error(), "device_token") {
		t.Errorf("unregister error = %v, want one naming device_token", err)
	}
}

// TestPushSubscription_Refusals_CarryTheirHints verifies a 404 names the
// feature flag behind the routes, and a 400 the values GitLab accepts.
func TestPushSubscription_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		name   string
		call   func(context.Context, *gitlabclient.Client) error
		status int
		want   string
	}{
		{name: "register not found", call: pushSubscriptionCalls()["register"], status: http.StatusNotFound, want: "mobile_push_registration_api"},
		{name: "register bad request", call: pushSubscriptionCalls()["register"], status: http.StatusBadRequest, want: "at most 20 devices"},
		{name: "unregister not found", call: pushSubscriptionCalls()["unregister"], status: http.StatusNotFound, want: "mobile_push_registration_api"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			if err := tt.call(t.Context(), client); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to say %q", err, tt.want)
			}
		})
	}
}

// pushSubscriptionCalls calls both actions with valid input.
func pushSubscriptionCalls() map[string]func(context.Context, *gitlabclient.Client) error {
	return map[string]func(context.Context, *gitlabclient.Client) error{
		"register": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := PushSubscriptionRegister(ctx, c, PushSubscriptionRegisterInput{DeviceToken: "abcdef"})
			return err
		},
		"unregister": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := PushSubscriptionUnregister(ctx, c, PushSubscriptionUnregisterInput{DeviceToken: "abcdef"})
			return err
		},
	}
}

// TestPushSubscriptions_Requests_CarryTheHandlersContext proves both actions
// send their request with the caller's context.
func TestPushSubscriptions_Requests_CarryTheHandlersContext(t *testing.T) {
	assertCallsCarryContext(t, pushSubscriptionCalls())
}

// TestPushSubscriptions_CancelledContext_SendsNothing verifies both actions
// honor a context already cancelled.
func TestPushSubscriptions_CancelledContext_SendsNothing(t *testing.T) {
	assertCallsHonourCancel(t, pushSubscriptionCalls())
}

// TestFormatPushSubscriptionMarkdown_RendersEachOutput verifies both cards.
func TestFormatPushSubscriptionMarkdown_RendersEachOutput(t *testing.T) {
	registered := FormatPushSubscriptionMarkdownString(PushSubscriptionOutput{ID: 11, CreatedAt: "2026-12-01T10:00:00Z", ContentKey: "missing"})
	for _, want := range []string{"Push Subscription Registered", "11", "missing", actionUserPushUnregister} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(registered, want) {
				t.Errorf("register markdown lacks %q:\n%s", want, registered)
			}
		})
	}
	if md := FormatPushSubscriptionUnregisterMarkdownString(PushSubscriptionUnregisterOutput{Unregistered: true}); !strings.Contains(md, "Push Subscription Unregistered") {
		t.Errorf("unregister markdown = %q, want its heading", md)
	}
}
