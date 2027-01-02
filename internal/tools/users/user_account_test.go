// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// user_account_test.go covers the caller's preferences, the PATCH of its
// status, its counts and its Support PIN with an administrator's read and
// revoke of another user's: what each sends, what it reads back, what it
// refuses before sending, the hints its refusals carry, the context each
// request carries, and the Markdown of every output.
package users

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// recordBody returns a handler that records the JSON body it is sent and
// answers with status and body.
func recordBody(t *testing.T, into *map[string]any, status int, body string) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, into); err != nil {
				t.Errorf("the body %q is not JSON: %v", raw, err)
			}
		}
		if body == "" {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, body)
	}
}

// TestPreferencesGet_ReadsEveryPreference holds the read to the fields
// API::Entities::UserPreferences sends.
func TestPreferencesGet_ReadsEveryPreference(t *testing.T) {
	out, err := PreferencesGet(t.Context(), newAccountClient(t), PreferencesGetInput{})
	if err != nil {
		t.Fatalf("PreferencesGet() error: %v", err)
	}
	if out.UserID != 42 || !out.ViewDiffsFileByFile || out.EmojiSkinTone != "medium" || !out.MobilePushWorkingHoursEnabled {
		t.Errorf("output = %+v, want the preferences of user 42", out)
	}
	if out.MobilePushWorkingHoursStart == nil || *out.MobilePushWorkingHoursStart != 540 || len(out.MobilePushWorkingDays) != 2 || out.MobilePushWorkingHoursTimeZone != "Europe/Madrid" {
		t.Errorf("working hours = %v %v %q, want 540, two days and Europe/Madrid", out.MobilePushWorkingHoursStart, out.MobilePushWorkingDays, out.MobilePushWorkingHoursTimeZone)
	}
}

// TestPreferencesUpdate_SendsOnlyWhatTheCallerGave holds the update to a
// body carrying the preferences given and nothing else.
func TestPreferencesUpdate_SendsOnlyWhatTheCallerGave(t *testing.T) {
	var body map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v4/user/preferences", recordBody(t, &body, http.StatusOK, accountPreferencesJSON))
	client := testutil.NewTestClient(t, mux)

	_, err := PreferencesUpdate(t.Context(), client, PreferencesUpdateInput{
		ShowWhitespaceInDiffs: new(false), EmojiSkinTone: new("dark"), MobilePushWorkingDays: []string{"monday"},
	})
	if err != nil {
		t.Fatalf("PreferencesUpdate() error: %v", err)
	}
	if len(body) != 3 || body["show_whitespace_in_diffs"] != false || body["emoji_skin_tone"] != "dark" {
		t.Errorf("body = %v, want exactly show_whitespace_in_diffs, emoji_skin_tone and mobile_push_working_days", body)
	}
}

// TestPreferencesUpdate_Nothing_SendsNothing verifies an update with no
// preference is refused before any request, naming the preferences.
func TestPreferencesUpdate_Nothing_SendsNothing(t *testing.T) {
	_, err := PreferencesUpdate(t.Context(), refusingClient(t), PreferencesUpdateInput{})
	if err == nil || !strings.Contains(err.Error(), "emoji_skin_tone") {
		t.Fatalf("error = %v, want one listing the preferences", err)
	}
}

// TestPreferencesUpdate_EachPreferenceAlone_IsSent verifies every preference
// on its own makes an update worth sending.
func TestPreferencesUpdate_EachPreferenceAlone_IsSent(t *testing.T) {
	inputs := map[string]PreferencesUpdateInput{
		"view_diffs_file_by_file":             {ViewDiffsFileByFile: new(true)},
		"show_whitespace_in_diffs":            {ShowWhitespaceInDiffs: new(true)},
		"pass_user_identities_to_ci_jwt":      {PassUserIdentitiesToCIJWT: new(true)},
		"policy_advanced_editor":              {PolicyAdvancedEditor: new(true)},
		"emoji_skin_tone":                     {EmojiSkinTone: new("light")},
		"mobile_push_working_hours_enabled":   {MobilePushWorkingHoursEnabled: new(false)},
		"mobile_push_working_hours_start":     {MobilePushWorkingHoursStart: new(int64(0))},
		"mobile_push_working_hours_end":       {MobilePushWorkingHoursEnd: new(int64(1439))},
		"mobile_push_working_days":            {MobilePushWorkingDays: []string{}},
		"mobile_push_working_hours_time_zone": {MobilePushWorkingHoursTimeZone: new("UTC")},
	}
	for name, input := range inputs {
		t.Run(name, func(t *testing.T) {
			if _, err := PreferencesUpdate(t.Context(), newAccountClient(t), input); err != nil {
				t.Errorf("PreferencesUpdate() error: %v", err)
			}
		})
	}
}

// TestUpdateStatus_PatchesOnlyWhatTheCallerGave holds the update to PATCH
// /user/status and to a body of the fields given, so the rest of the status
// stays as it is.
func TestUpdateStatus_PatchesOnlyWhatTheCallerGave(t *testing.T) {
	var body map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /api/v4/user/status", recordBody(t, &body, http.StatusOK, accountStatusJSON))
	client := testutil.NewTestClient(t, mux)

	out, err := UpdateStatus(t.Context(), client, UpdateStatusInput{Availability: new("busy"), Message: new("")})
	if err != nil {
		t.Fatalf("UpdateStatus() error: %v", err)
	}
	if len(body) != 2 || body["availability"] != "busy" || body["message"] != "" {
		t.Errorf("body = %v, want exactly availability and the empty message", body)
	}
	if out.Emoji != "coffee" || out.Availability != "busy" || out.MessageHTML != "Working" {
		t.Errorf("output = %+v, want the status GitLab answered", out)
	}
}

// TestUpdateStatus_EveryField_ReachesTheBody holds the update to a body that
// carries every field the input offers, the clear time among them, each
// under the key PATCH /user/status declares.
func TestUpdateStatus_EveryField_ReachesTheBody(t *testing.T) {
	var body map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /api/v4/user/status", recordBody(t, &body, http.StatusOK, accountStatusJSON))

	_, err := UpdateStatus(t.Context(), testutil.NewTestClient(t, mux), UpdateStatusInput{
		Emoji: new("coffee"), Message: new("Working"), Availability: new("busy"), ClearStatusAfter: new("3_hours"),
	})
	if err != nil {
		t.Fatalf("UpdateStatus() error: %v", err)
	}
	want := map[string]any{"emoji": "coffee", "message": "Working", "availability": "busy", "clear_status_after": "3_hours"}
	assertSent(t, "status body", body, want)
}

// TestCounts_ReadsEveryCount holds the counts read to API::Entities::UserCounts.
func TestCounts_ReadsEveryCount(t *testing.T) {
	out, err := Counts(t.Context(), newAccountClient(t), CountsInput{})
	if err != nil {
		t.Fatalf("Counts() error: %v", err)
	}
	if out.MergeRequests != 2 || out.AssignedIssues != 3 || out.AssignedMergeRequests != 4 || out.ReviewRequestedMergeRequests != 5 || out.Todos != 6 {
		t.Errorf("output = %+v, want 2, 3, 4, 5 and 6", out)
	}
}

// TestSupportPin_ReadsCreatesAndRevokes holds the four Support PIN actions
// to their routes and answers.
func TestSupportPin_ReadsCreatesAndRevokes(t *testing.T) {
	client := newAccountClient(t)
	own, err := SupportPinGet(t.Context(), client, SupportPinInput{})
	if err != nil || own.Pin != "123456" || own.ExpiresAt == "" || own.UserID != 0 {
		t.Errorf("SupportPinGet() = %+v, %v; want the caller's PIN", own, err)
	}
	created, err := SupportPinCreate(t.Context(), client, SupportPinInput{})
	if err != nil || created.Pin != "123456" {
		t.Errorf("SupportPinCreate() = %+v, %v; want the new PIN", created, err)
	}
	theirs, err := SupportPinGetForUser(t.Context(), client, SupportPinForUserInput{UserID: 42})
	if err != nil || theirs.Pin != "123456" || theirs.UserID != 42 {
		t.Errorf("SupportPinGetForUser() = %+v, %v; want user 42's PIN", theirs, err)
	}
	revoked, err := SupportPinRevokeForUser(t.Context(), client, SupportPinForUserInput{UserID: 42})
	if err != nil || !revoked.Revoked || revoked.UserID != 42 {
		t.Errorf("SupportPinRevokeForUser() = %+v, %v; want user 42's PIN revoked", revoked, err)
	}
}

// TestDeletePhoneNumber_DeletesAndRefusesAMissingUser holds the deletion to
// its route, and a missing user_id to a refusal that sends nothing.
func TestDeletePhoneNumber_DeletesAndRefusesAMissingUser(t *testing.T) {
	out, err := DeletePhoneNumber(t.Context(), newAccountClient(t), DeletePhoneNumberInput{UserID: 42})
	if err != nil || !out.Deleted || out.UserID != 42 {
		t.Errorf("DeletePhoneNumber() = %+v, %v; want user 42's number deleted", out, err)
	}
	if _, err = DeletePhoneNumber(t.Context(), refusingClient(t), DeletePhoneNumberInput{}); err == nil || !strings.Contains(err.Error(), "user_id") {
		t.Errorf("DeletePhoneNumber() error = %v, want one naming user_id", err)
	}
}

// TestSupportPinForUser_MissingUserID_SendsNothing verifies both
// administrator actions refuse a missing user_id before any request.
func TestSupportPinForUser_MissingUserID_SendsNothing(t *testing.T) {
	client := refusingClient(t)
	if _, err := SupportPinGetForUser(t.Context(), client, SupportPinForUserInput{}); err == nil || !strings.Contains(err.Error(), "user_id") {
		t.Errorf("SupportPinGetForUser() error = %v, want one naming user_id", err)
	}
	if _, err := SupportPinRevokeForUser(t.Context(), client, SupportPinForUserInput{}); err == nil || !strings.Contains(err.Error(), "user_id") {
		t.Errorf("SupportPinRevokeForUser() error = %v, want one naming user_id", err)
	}
}

// TestAccount_Refusals_CarryTheirHints drives the account actions against
// the refusals they name a hint for.
func TestAccount_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		name   string
		call   func(context.Context, *gitlabclient.Client) error
		status int
		want   string
	}{
		{name: "preferences update bad request", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := PreferencesUpdate(ctx, c, PreferencesUpdateInput{EmojiSkinTone: new("blue")})
			return err
		}, status: http.StatusBadRequest, want: "emoji_skin_tone must be"},
		{name: "status update bad request", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateStatus(ctx, c, UpdateStatusInput{Emoji: new(":x:")})
			return err
		}, status: http.StatusBadRequest, want: "without colons"},
		{name: "own pin not found", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SupportPinGet(ctx, c, SupportPinInput{})
			return err
		}, status: http.StatusNotFound, want: "user.support_pin_create"},
		{name: "user's pin forbidden", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SupportPinGetForUser(ctx, c, SupportPinForUserInput{UserID: 42})
			return err
		}, status: http.StatusForbidden, want: "administrator token"},
		{name: "user's pin not found", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SupportPinGetForUser(ctx, c, SupportPinForUserInput{UserID: 42})
			return err
		}, status: http.StatusNotFound, want: "seven days"},
		{name: "revoke forbidden", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SupportPinRevokeForUser(ctx, c, SupportPinForUserInput{UserID: 42})
			return err
		}, status: http.StatusForbidden, want: "administrator token"},
		{name: "revoke not found", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SupportPinRevokeForUser(ctx, c, SupportPinForUserInput{UserID: 42})
			return err
		}, status: http.StatusNotFound, want: "seven days"},
		{name: "phone number forbidden", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeletePhoneNumber(ctx, c, DeletePhoneNumberInput{UserID: 42})
			return err
		}, status: http.StatusForbidden, want: phoneNumberAdminHint},
		{name: "phone number not found", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeletePhoneNumber(ctx, c, DeletePhoneNumberInput{UserID: 42})
			return err
		}, status: http.StatusNotFound, want: phoneNumberNotFoundHint},
		{name: "counts server error", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Counts(ctx, c, CountsInput{})
			return err
		}, status: http.StatusInternalServerError, want: opUserCounts},
		{name: "preferences server error", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := PreferencesGet(ctx, c, PreferencesGetInput{})
			return err
		}, status: http.StatusInternalServerError, want: opPreferencesGet},
		{name: "pin create server error", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SupportPinCreate(ctx, c, SupportPinInput{})
			return err
		}, status: http.StatusUnprocessableEntity, want: opSupportPinCreate},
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

// accountCalls calls every account action of this file with valid input.
func accountCalls() map[string]func(context.Context, *gitlabclient.Client) error {
	return map[string]func(context.Context, *gitlabclient.Client) error{
		"preferences get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := PreferencesGet(ctx, c, PreferencesGetInput{})
			return err
		},
		"preferences update": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := PreferencesUpdate(ctx, c, PreferencesUpdateInput{ViewDiffsFileByFile: new(true)})
			return err
		},
		"status update": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateStatus(ctx, c, UpdateStatusInput{Message: new("m")})
			return err
		},
		"counts": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Counts(ctx, c, CountsInput{})
			return err
		},
		"pin get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SupportPinGet(ctx, c, SupportPinInput{})
			return err
		},
		"pin create": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SupportPinCreate(ctx, c, SupportPinInput{})
			return err
		},
		"pin get for user": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SupportPinGetForUser(ctx, c, SupportPinForUserInput{UserID: 42})
			return err
		},
		"phone number delete": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeletePhoneNumber(ctx, c, DeletePhoneNumberInput{UserID: 42})
			return err
		},
		"pin revoke for user": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SupportPinRevokeForUser(ctx, c, SupportPinForUserInput{UserID: 42})
			return err
		},
	}
}

// TestAccount_Requests_CarryTheHandlersContext proves every action of this
// file sends its request with the caller's context.
func TestAccount_Requests_CarryTheHandlersContext(t *testing.T) {
	assertCallsCarryContext(t, accountCalls())
}

// TestAccount_CancelledContext_SendsNothing verifies every action of this
// file returns the context's error before sending anything.
func TestAccount_CancelledContext_SendsNothing(t *testing.T) {
	assertCallsHonourCancel(t, accountCalls())
}

// TestFormatAccountMarkdown_RendersEachOutput verifies the cards of the
// preferences, the counts and the Support PIN outputs.
func TestFormatAccountMarkdown_RendersEachOutput(t *testing.T) {
	start, end := int64(540), int64(1020)
	tests := []struct {
		name  string
		md    string
		wants []string
	}{
		{name: "preferences", md: FormatPreferencesMarkdownString(PreferencesOutput{
			EmojiSkinTone: "dark", MobilePushWorkingHoursStart: &start, MobilePushWorkingHoursEnd: &end,
			MobilePushWorkingDays: []string{"monday", "friday"}, MobilePushWorkingHoursTimeZone: "UTC",
		}), wants: []string{"User Preferences", "dark", "09:00 to 17:00", "monday, friday", "UTC", actionUserPreferencesUpdate}},
		{name: "counts", md: FormatCountsMarkdownString(CountsOutput{Todos: 6, ReviewRequestedMergeRequests: 5}), wants: []string{"User Counts", "6", "5", "user.todo_list"}},
		{name: "own pin", md: FormatSupportPinMarkdownString(SupportPinOutput{Pin: "123456", ExpiresAt: "2026-12-10T00:00:00Z"}), wants: []string{"Support PIN", "`123456`"}},
		{name: "user's pin", md: FormatSupportPinMarkdownString(SupportPinOutput{UserID: 42, Pin: "1"}), wants: []string{"User ID", "42"}},
		{name: "phone number", md: FormatDeletePhoneNumberMarkdown(DeletePhoneNumberOutput{UserID: 42, Deleted: true}), wants: []string{"Phone Number Deleted", "42"}},
		{name: "revoke", md: FormatSupportPinRevokeMarkdownString(SupportPinRevokeOutput{UserID: 42, Revoked: true}), wants: []string{"Support PIN Revoked", "42"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, want := range tt.wants {
				if !strings.Contains(tt.md, want) {
					t.Errorf("markdown lacks %q:\n%s", want, tt.md)
				}
			}
		})
	}
}

// TestFormatPreferencesMarkdown_HalfAWorkingWindow_HasNoRow verifies that the
// working hours are a row only when GitLab sent both ends of the window: an
// account can store one of them, or neither, and one end is no window.
func TestFormatPreferencesMarkdown_HalfAWorkingWindow_HasNoRow(t *testing.T) {
	nine := int64(540)
	tests := []struct {
		name string
		out  PreferencesOutput
	}{
		{name: "neither end", out: PreferencesOutput{EmojiSkinTone: "dark"}},
		{name: "a start alone", out: PreferencesOutput{EmojiSkinTone: "dark", MobilePushWorkingHoursStart: &nine}},
		{name: "an end alone", out: PreferencesOutput{EmojiSkinTone: "dark", MobilePushWorkingHoursEnd: &nine}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := FormatPreferencesMarkdownString(tt.out)
			if !strings.Contains(md, "- **Emoji skin tone**: dark\n") || strings.Contains(md, "**Working hours**") {
				t.Errorf("markdown = %q, want the card without a working hours row", md)
			}
		})
	}
}

// refusingClient fails the test on any request it receives.
func refusingClient(t *testing.T) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
}

// assertCallsCarryContext proves each call sends its first request with the
// caller's context: the context ends when the request reaches the mock.
func assertCallsCarryContext(t *testing.T, calls map[string]func(context.Context, *gitlabclient.Client) error) {
	t.Helper()
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
			}
		})
	}
}

// assertCallsHonourCancel verifies each call returns the context's error
// when called with a context already cancelled, sending nothing.
func assertCallsHonourCancel(t *testing.T, calls map[string]func(context.Context, *gitlabclient.Client) error) {
	t.Helper()
	client := refusingClient(t)
	ctx := testutil.CancelledCtx(t)
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			assertEndedBeforeRequest(t, call(ctx, client))
		})
	}
}

// assertCancelled verifies a handler that leaves the check of the context to
// client-go answers with the context's error and no other.
func assertCancelled(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

// assertEndedBeforeRequest verifies the error of a call made with an ended
// context is the context's own and nothing around it. client-go refuses such a
// request too, later and inside the operation's error, so an assertion that
// takes any error passes with the handler's own check gone.
func assertEndedBeforeRequest(t *testing.T, err error) {
	t.Helper()
	if err == nil || err.Error() != context.Canceled.Error() {
		t.Errorf("error = %v, want %v and nothing around it", err, context.Canceled)
	}
}
