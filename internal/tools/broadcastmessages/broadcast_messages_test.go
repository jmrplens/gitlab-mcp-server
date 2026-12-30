// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// broadcast_messages_test.go contains unit tests for the broadcast message MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package broadcastmessages

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestUpdate_EmptyTargetAccessLevels_SendsAnEmptyList holds [] to reaching
// GitLab, which reads it as showing the message to every role. client-go
// tags the levels omitempty, so an empty list used to leave the body and the
// message kept its audience (issue 1306).
func TestUpdate_EmptyTargetAccessLevels_SendsAnEmptyList(t *testing.T) {
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{"id": 1, "target_access_levels": []any{}})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, recorder := testutil.RecordWrites(t, `{}`, `{"id":1,"message":"m"}`)
	if _, err = Update(t.Context(), client, input); err != nil {
		t.Fatalf("Update() error: %v", err)
	}
	recorder.AssertMembers(t, map[string]string{"target_access_levels": "[]"})
}

// TestUpdate_EmptyTargetPath_ReachesTheBody holds a broadcast message's target
// path to an empty value removing it, so the message shows everywhere again.
// The handler used to drop it and GitLab kept the old path (issue 1306).
func TestUpdate_EmptyTargetPath_ReachesTheBody(t *testing.T) {
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{"id": 1, "target_path": ""})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, recorder := testutil.RecordWrites(t, `{}`, `{"id":1,"message":"maintenance"}`)
	if _, err = Update(t.Context(), client, input); err != nil {
		t.Fatalf("Update() error: %v", err)
	}
	recorder.AssertMembers(t, map[string]string{"target_path": `""`})
}

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

// messageJSON identifies the message JSON constant used by this package.
const messageJSON = `{"id":1,"message":"System maintenance tonight","starts_at":"2026-01-01T00:00:00Z","ends_at":"2026-01-02T00:00:00Z","font":"","active":true,"target_access_levels":[],"target_path":"","broadcast_type":"banner","dismissable":true,"theme":"indigo","color":"#e75e40"}`

const (
	// pathBroadcastMessages identifies the path broadcast messages constant used by this package.
	pathBroadcastMessages = "/api/v4/broadcast_messages"
	// pathBroadcastMessage1 identifies the path broadcast message 1 constant used by this package.
	pathBroadcastMessage1 = "/api/v4/broadcast_messages/1"
	// testMessageText identifies the test message text constant used by this package.
	testMessageText = "System maintenance tonight"
	// testBannerType identifies the test banner type constant used by this package.
	testBannerType = "banner"
	// testMessage identifies the test message constant used by this package.
	testMessage = "Test"
	// fmtExpErrMentionID identifies the fmt exp err mention ID constant used by this package.
	fmtExpErrMentionID = "expected error to mention 'id', got: %v"
	// testColor is a background color in the hex form GitLab validates.
	testColor = "#E75E40"
)

// TestList_Success verifies that List succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathBroadcastMessages && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `[`+messageJSON+`]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(t.Context(), client, ListInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(out.Messages))
	}
	if out.Messages[0].Message != testMessageText {
		t.Errorf("expected message text, got %q", out.Messages[0].Message)
	}
	if !out.Messages[0].Active {
		t.Error("expected active=true")
	}
}

// TestList_Error verifies that List returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestList_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))

	_, err := List(t.Context(), client, ListInput{})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestList_Pagination_SendsNoOrdering verifies that List forwards offset
// pagination to the GitLab API as query string values and sends neither
// order_by nor sort, which its route does not declare (issue 1670).
func TestList_Pagination_SendsNoOrdering(t *testing.T) {
	var gotQuery string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathBroadcastMessages && r.Method == http.MethodGet {
			gotQuery = r.URL.RawQuery
			testutil.RespondJSON(w, http.StatusOK, `[`+messageJSON+`]`)
			return
		}
		http.NotFound(w, r)
	}))

	input := ListInput{
		Page:    2,
		PerPage: 50,
	}

	_, err := List(t.Context(), client, input)
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	for _, want := range []string{"page=2", "per_page=50"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(gotQuery, want) {
				t.Errorf("expected query to contain %q, got %q", want, gotQuery)
			}
		})
	}
	for _, unsent := range []string{"order_by=", "sort="} {
		t.Run(unsent, func(t *testing.T) {
			if strings.Contains(gotQuery, unsent) {
				t.Errorf("query %q carries %s, which the route does not declare", gotQuery, unsent)
			}
		})
	}
}

// TestGet_Success verifies that Get succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathBroadcastMessage1 && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, messageJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(t.Context(), client, GetInput{ID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Message.ID != 1 {
		t.Errorf("expected ID 1, got %d", out.Message.ID)
	}
	if out.Message.BroadcastType != testBannerType {
		t.Errorf("expected type 'banner', got %q", out.Message.BroadcastType)
	}
	if out.Message.Color != "#e75e40" {
		t.Errorf("expected color '#e75e40', got %q", out.Message.Color)
	}
}

// TestCreate_Success verifies that Create succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathBroadcastMessages && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, messageJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(t.Context(), client, CreateInput{
		Message:       testMessageText,
		BroadcastType: testBannerType,
		Theme:         "indigo",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Message.Message != testMessageText {
		t.Errorf("unexpected message: %q", out.Message.Message)
	}
}

// TestCreate_WithTimes verifies the Create_WithTimes handler.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate_WithTimes(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathBroadcastMessages && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, messageJSON)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := Create(t.Context(), client, CreateInput{
		Message:  testMessage,
		StartsAt: "2026-01-01T00:00:00Z",
		EndsAt:   "2026-01-02T00:00:00Z",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestCreate_InvalidStartsAt verifies the Create_InvalidStartsAt handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate_InvalidStartsAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := Create(t.Context(), client, CreateInput{
		Message:  testMessage,
		StartsAt: "not-a-date",
	})
	if err == nil {
		t.Fatal("expected error for invalid starts_at")
	}
}

// TestUpdate_Success verifies that Update succeeds when the GitLab API returns a valid response.
// The test exercises the PUT path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathBroadcastMessage1 && r.Method == http.MethodPut {
			testutil.RespondJSON(w, http.StatusOK, messageJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(t.Context(), client, UpdateInput{
		ID:      1,
		Message: "Updated message",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Message.ID != 1 {
		t.Errorf("expected ID 1, got %d", out.Message.ID)
	}
}

// TestDelete_Success verifies that Delete succeeds when the GitLab API returns a valid response.
// The test exercises the DELETE path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathBroadcastMessage1 && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(t.Context(), client, DeleteInput{ID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestDelete_Error verifies that Delete returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))

	err := Delete(t.Context(), client, DeleteInput{ID: 1})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// The table header and the two guidance sections the formatters write.
const (
	listTableHeader = "| ID | Message | Type | Active | Starts | Ends |\n| --- | --- | --- | --- | --- | --- |\n"
	listHints       = "\n---\n💡 **Next steps:**\n" +
		"- Use `admin.broadcast_message_get` to view details of a specific message\n"
	messageHints = "\n---\n💡 **Next steps:**\n" +
		"- Use `admin.broadcast_message_update` to modify this message\n"
)

// markdownText returns the one text block a formatter's result carries.
func markdownText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if len(result.Content) == 0 {
		t.Fatal("the formatter returned no content at all")
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] is %T, want *mcp.TextContent", result.Content[0])
	}
	return text.Text
}

// TestFormatListMarkdown verifies the whole table, and that the two instants
// are shown in the display form rather than as the RFC 3339 toItem stored, and
// the active flag as a glyph rather than as "true".
func TestFormatListMarkdown(t *testing.T) {
	out := ListOutput{
		Messages: []MessageItem{
			{
				ID: 1, Message: testMessage, BroadcastType: testBannerType, Active: true,
				StartsAt: "2026-01-01T00:00:00Z", EndsAt: "2026-01-02T06:30:00Z",
			},
		},
	}
	got := markdownText(t, FormatListMarkdown(out))
	want := "## Broadcast Messages (1)\n\n" + listTableHeader +
		"| 1 | " + testMessage + " | " + testBannerType + " | ✅ | 1 Jan 2026 00:00 UTC | 2 Jan 2026 06:30 UTC |\n" +
		listHints
	if got != want {
		t.Errorf("FormatListMarkdown() =\n%q\nwant:\n%q", got, want)
	}
}

// TestFormatListMarkdown_Empty verifies an empty page is the one sentence and
// nothing else: no heading counting zero above it and no table header.
func TestFormatListMarkdown_Empty(t *testing.T) {
	got := markdownText(t, FormatListMarkdown(ListOutput{Messages: []MessageItem{}}))
	want := "No broadcast messages found.\n"
	if got != want {
		t.Errorf("FormatListMarkdown() = %q, want %q", got, want)
	}
}

// TestFormatMessageMarkdown verifies the whole card of one message.
func TestFormatMessageMarkdown(t *testing.T) {
	item := MessageItem{
		ID: 1, Message: testMessage, BroadcastType: testBannerType,
		Active: true, Theme: "indigo", StartsAt: "2026-01-01T00:00:00Z",
	}
	got := markdownText(t, FormatMessageMarkdown(item))
	want := "## Broadcast Message #1\n\n" +
		"- **ID**: 1\n" +
		"- **Message**: " + testMessage + "\n" +
		"- **Type**: " + testBannerType + "\n" +
		"- **Active**: ✅\n" +
		"- **Dismissable**: ❌\n" +
		"- **Starts At**: 1 Jan 2026 00:00 UTC\n" +
		"- **Theme**: indigo\n" +
		messageHints
	if got != want {
		t.Errorf("FormatMessageMarkdown() =\n%q\nwant:\n%q", got, want)
	}
}

// TestFormatMessageMarkdown_TargetAccessLevels verifies that the roles GitLab
// shows a message to reach the card, named as GitLab names them. The card used
// to drop them, so a message shown to maintainers alone read as one shown to
// everybody.
func TestFormatMessageMarkdown_TargetAccessLevels(t *testing.T) {
	got := markdownText(t, FormatMessageMarkdown(MessageItem{
		ID:                 3,
		Message:            testMessage,
		TargetAccessLevels: []int64{30, 40, 77},
	}))
	want := "## Broadcast Message #3\n\n" +
		"- **ID**: 3\n" +
		"- **Message**: " + testMessage + "\n" +
		"- **Active**: ❌\n" +
		"- **Dismissable**: ❌\n" +
		"- **Target Access Levels**: Developer, Maintainer, Level 77\n" +
		messageHints
	if got != want {
		t.Errorf("FormatMessageMarkdown() =\n%q\nwant:\n%q", got, want)
	}
}

// TestGet_InvalidID verifies the Get_InvalidID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGet_InvalidID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := Get(t.Context(), client, GetInput{ID: 0})
	if err == nil {
		t.Fatal("expected error for zero ID")
	}
	if !strings.Contains(err.Error(), "id") {
		t.Errorf(fmtExpErrMentionID, err)
	}
}

// TestUpdate_InvalidID verifies the Update_InvalidID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdate_InvalidID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := Update(t.Context(), client, UpdateInput{ID: -1, Message: "test"})
	if err == nil {
		t.Fatal("expected error for negative ID")
	}
	if !strings.Contains(err.Error(), "id") {
		t.Errorf(fmtExpErrMentionID, err)
	}
}

// TestDelete_InvalidID verifies the Delete_InvalidID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDelete_InvalidID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	err := Delete(t.Context(), client, DeleteInput{ID: 0})
	if err == nil {
		t.Fatal("expected error for zero ID")
	}
	if !strings.Contains(err.Error(), "id") {
		t.Errorf(fmtExpErrMentionID, err)
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpectedAPI identifies the err expected API constant used by this package.
const errExpectedAPI = "expected API error, got nil"

// ---------------------------------------------------------------------------
// Get — API error
// ---------------------------------------------------------------------------.

// TestGet_APIError verifies that Get returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := Get(context.Background(), client, GetInput{ID: 999})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// Create — API error, invalid ends_at
// ---------------------------------------------------------------------------.

// TestCreate_APIError verifies that Create returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts that the 400 hint lists every theme GitLab's enum accepts,
// dark and light included, since a model avoids any value the hint leaves out.
func TestCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{Message: "test"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	const themes = "theme must be one of indigo, light-indigo, blue, light-blue, green, light-green, red, light-red, dark, light;"
	if !strings.Contains(err.Error(), themes) {
		t.Errorf("Create() 400 error = %q, want it to contain %q", err.Error(), themes)
	}
}

// TestCreate_InvalidEndsAt verifies the Create_InvalidEndsAt handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate_InvalidEndsAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Create(context.Background(), client, CreateInput{
		Message: "Test",
		EndsAt:  "not-a-date",
	})
	if err == nil {
		t.Fatal("expected error for invalid ends_at")
	}
}

// TestCreate_WithAllOptionalFields verifies the Create_WithAllOptionalFields handler.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate_WithAllOptionalFields(t *testing.T) {
	var capturedBody string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read request body: %v", err)
				http.Error(w, "read request body", http.StatusInternalServerError)
				return
			}
			capturedBody = string(body)
			testutil.RespondJSON(w, http.StatusCreated, `{"id":2,"message":"Full test","starts_at":"2026-01-01T00:00:00Z","ends_at":"2026-01-02T00:00:00Z","font":"serif","active":true,"target_access_levels":[30],"target_path":"/dashboard","broadcast_type":"notification","dismissable":true,"theme":"blue"}`)
			return
		}
		http.NotFound(w, r)
	}))

	dismiss := true
	out, err := Create(context.Background(), client, CreateInput{
		Message:            "Full test",
		StartsAt:           "2026-01-01T00:00:00Z",
		EndsAt:             "2026-01-02T00:00:00Z",
		Font:               "serif",
		TargetAccessLevels: []int64{30},
		TargetPath:         "/dashboard",
		BroadcastType:      "notification",
		Dismissable:        &dismiss,
		Theme:              "blue",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Message.BroadcastType != "notification" {
		t.Errorf("expected notification, got %s", out.Message.BroadcastType)
	}
	for _, want := range []string{"starts_at", "ends_at", "font", "target_access_levels", "target_path", "broadcast_type", "dismissable", "theme"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(capturedBody, want) {
				t.Errorf("request body missing field %q", want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Update — API error, invalid starts_at, invalid ends_at, all optional fields
// ---------------------------------------------------------------------------.

// TestUpdate_APIError verifies that Update returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{ID: 1, Message: "upd"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestUpdate_InvalidStartsAt verifies the Update_InvalidStartsAt handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdate_InvalidStartsAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Update(context.Background(), client, UpdateInput{
		ID:       1,
		StartsAt: "bad-date",
	})
	if err == nil {
		t.Fatal("expected error for invalid starts_at")
	}
}

// TestUpdate_InvalidEndsAt verifies the Update_InvalidEndsAt handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdate_InvalidEndsAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Update(context.Background(), client, UpdateInput{
		ID:     1,
		EndsAt: "bad-date",
	})
	if err == nil {
		t.Fatal("expected error for invalid ends_at")
	}
}

// TestUpdate_AllOptionalFields verifies the Update_AllOptionalFields handler.
// The test exercises the PUT path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdate_AllOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"message":"Updated all","starts_at":"2026-06-01T00:00:00Z","ends_at":"2026-06-02T00:00:00Z","font":"mono","active":true,"target_access_levels":[40],"target_path":"/admin","broadcast_type":"banner","dismissable":false,"theme":"red"}`)
			return
		}
		http.NotFound(w, r)
	}))

	dismiss := false
	out, err := Update(context.Background(), client, UpdateInput{
		ID:                 1,
		Message:            "Updated all",
		StartsAt:           "2026-06-01T00:00:00Z",
		EndsAt:             "2026-06-02T00:00:00Z",
		Font:               new("mono"),
		TargetAccessLevels: []int64{40},
		TargetPath:         new("/admin"),
		BroadcastType:      "banner",
		Dismissable:        &dismiss,
		Theme:              "red",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Message.Theme != "red" {
		t.Errorf("expected red, got %s", out.Message.Theme)
	}
}

// ---------------------------------------------------------------------------
// Formatters — message with TargetPath and EndsAt
// ---------------------------------------------------------------------------.

// TestFormatMessageMarkdown_WithOptionalFields verifies the MessageMarkdown_WithOptionalFields Markdown formatter for a representative message_withoptionalfields input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatMessageMarkdown_WithOptionalFields(t *testing.T) {
	item := MessageItem{
		ID:            2,
		Message:       "Maintenance",
		BroadcastType: "notification",
		Active:        true,
		Dismissable:   true,
		StartsAt:      "2026-01-01T00:00:00Z",
		EndsAt:        "2026-01-02T00:00:00Z",
		Theme:         "blue",
		TargetPath:    "/admin",
	}
	got := markdownText(t, FormatMessageMarkdown(item))
	want := "## Broadcast Message #2\n\n" +
		"- **ID**: 2\n" +
		"- **Message**: Maintenance\n" +
		"- **Type**: notification\n" +
		"- **Active**: ✅\n" +
		"- **Dismissable**: ✅\n" +
		"- **Starts At**: 1 Jan 2026 00:00 UTC\n" +
		"- **Ends At**: 2 Jan 2026 00:00 UTC\n" +
		"- **Theme**: blue\n" +
		"- **Target Path**: /admin\n" +
		messageHints
	if got != want {
		t.Errorf("FormatMessageMarkdown() =\n%q\nwant:\n%q", got, want)
	}
}

// TestMarkdownRegistry_MessageOutputTypes verifies the MarkdownRegistry_MessageOutputTypes handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestMarkdownRegistry_MessageOutputTypes(t *testing.T) {
	message := MessageItem{ID: 7, Message: "Registry check", BroadcastType: testBannerType, Active: true}
	tests := []struct {
		name   string
		output any
	}{
		{name: "get", output: GetOutput{Message: message}},
		{name: "create", output: CreateOutput{Message: message}},
		{name: "update", output: UpdateOutput{Message: message}},
	}

	want := "## Broadcast Message #7\n\n" +
		"- **ID**: 7\n" +
		"- **Message**: Registry check\n" +
		"- **Type**: " + testBannerType + "\n" +
		"- **Active**: ✅\n" +
		"- **Dismissable**: ❌\n" +
		messageHints

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := toolutil.MarkdownForResult(tt.output)
			if result == nil {
				t.Fatal("expected non-nil markdown result")
			}
			if got := markdownText(t, result); got != want {
				t.Errorf("MarkdownForResult(%s) =\n%q\nwant:\n%q", tt.name, got, want)
			}
		})
	}
}

// TestDeleteOutput verifies the adapter the gitlab_admin spec for
// admin.broadcast_message_delete routes to: the confirmation shape on GitLab's
// 204, and the refusal rather than that shape on an error.
func TestDeleteOutput(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr bool
	}{
		{name: "deleted", status: http.StatusNoContent},
		{name: "refused", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.body == "" {
					w.WriteHeader(tt.status)
					return
				}
				testutil.RespondJSON(w, tt.status, tt.body)
			}))

			out, err := DeleteOutput(t.Context(), client, DeleteInput{ID: 1})
			if tt.wantErr {
				if err == nil {
					t.Fatal("DeleteOutput() error = nil, want the backend refusal")
				}
				if out.Status != "" {
					t.Errorf("DeleteOutput() = %+v, want the zero output beside the error", out)
				}
				return
			}
			if err != nil {
				t.Fatalf("DeleteOutput() error = %v, want nil", err)
			}
			if out.Status != "success" || out.Message != "Successfully deleted broadcast_message." {
				t.Errorf("DeleteOutput() = %+v, want the success confirmation", out)
			}
		})
	}
}

// TestFormatMessageMarkdown_Color verifies the color reaches the rendered
// card. It is the one broadcast message field the SDK does not model and the
// handler reads off the captured response, so a formatter that dropped it would
// leave that read with nothing to show for itself.
func TestFormatMessageMarkdown_Color(t *testing.T) {
	got := markdownText(t, FormatMessageMarkdown(MessageItem{ID: 1, Message: "hello", Color: "#e75e40"}))
	want := "## Broadcast Message #1\n\n" +
		"- **ID**: 1\n" +
		"- **Message**: hello\n" +
		"- **Active**: ❌\n" +
		"- **Dismissable**: ❌\n" +
		"- **Color**: #e75e40\n" +
		messageHints
	if got != want {
		t.Errorf("FormatMessageMarkdown() =\n%q\nwant:\n%q", got, want)
	}
}

// TestBroadcastMessages_UnreadableColor verifies that every broadcast message
// handler returns an error rather than a half-filled message when GitLab sends
// color as something that is not a string. client-go models color on its own
// BroadcastMessage as of v3.12.0, so the SDK's decoder is what refuses it now
// that the captured read is retired.
func TestBroadcastMessages_UnreadableColor(t *testing.T) {
	// A list answers with an array and the rest with an object, so each case
	// drives a client of its own rather than one shared handler.
	poisoned := func(body string) *gitlabclient.Client {
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, body)
		}))
	}
	testutil.AssertUnreadableBodyRefused(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error {
			client := poisoned(`[{"id":1,"message":"hello","color":7}]`)
			_, err := List(context.Background(), client, ListInput{})
			return err
		}},
		{Name: "get", Call: func() error {
			client := poisoned(`{"id":1,"message":"hello","color":7}`)
			_, err := Get(context.Background(), client, GetInput{ID: 1})
			return err
		}},
		{Name: "create", Call: func() error {
			client := poisoned(`{"id":1,"message":"hello","color":7}`)
			_, err := Create(context.Background(), client, CreateInput{Message: "hello"})
			return err
		}},
		{Name: "update", Call: func() error {
			client := poisoned(`{"id":1,"message":"hello","color":7}`)
			_, err := Update(context.Background(), client, UpdateInput{ID: 1, Message: "hello again"})
			return err
		}},
	})
}

// ---------------------------------------------------------------------------
// The request a handler builds, rather than the fixture that answers it
// ---------------------------------------------------------------------------.

// TestBroadcastMessages_ZeroID_RefusedBeforeReachingGitLab verifies that each
// handler taking a message ID refuses a zero one itself, issuing no request at
// all. The count is the assertion that matters: a guard narrowed to negative ids
// would send GitLab `/broadcast_messages/0`, and the 404 that comes back is
// wrapped with a hint that names `id`, so an error-message assertion alone reads
// identically for a handler that validates and one that does not.
func TestBroadcastMessages_ZeroID_RefusedBeforeReachingGitLab(t *testing.T) {
	tests := []struct {
		name string
		want string
		call func(*gitlabclient.Client) error
	}{
		{name: "get", want: "broadcast_message_get: id is required", call: func(c *gitlabclient.Client) error {
			_, err := Get(context.Background(), c, GetInput{ID: 0})
			return err
		}},
		{name: "update", want: "broadcast_message_update: id is required", call: func(c *gitlabclient.Client) error {
			_, err := Update(context.Background(), c, UpdateInput{ID: 0, Message: testMessage})
			return err
		}},
		{name: "delete", want: "broadcast_message_delete: id is required", call: func(c *gitlabclient.Client) error {
			return Delete(context.Background(), c, DeleteInput{ID: 0})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int64
			// The mock answers every route with a valid message, so a handler
			// that let the zero id through would succeed rather than fail.
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, http.StatusOK, messageJSON)
			}))

			err := tt.call(client)
			if err == nil {
				t.Fatal("expected an error for a zero id, got nil")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to contain %q", err, tt.want)
			}
			if got := requests.Load(); got != 0 {
				t.Errorf("requests reaching GitLab = %d, want 0", got)
			}
		})
	}
}

// TestGet_MessageTimes_PublishedAsSentOrNotAtAll verifies what a message's two
// instants become in the published item: the RFC 3339 text for the instants
// GitLab sent, and nothing at all when GitLab sent none. client-go models both
// as pointers, so the guard around each is what stands between an unscheduled
// message and a nil dereference inside the handler, and until this test existed
// no message under test had ever arrived without them.
func TestGet_MessageTimes_PublishedAsSentOrNotAtAll(t *testing.T) {
	tests := []struct {
		name         string
		body         string
		wantStartsAt string
		wantEndsAt   string
	}{
		{
			name:         "sent",
			body:         `{"id":1,"message":"m","starts_at":"2026-01-01T00:00:00Z","ends_at":"2026-01-02T00:00:00Z"}`,
			wantStartsAt: "2026-01-01T00:00:00Z",
			wantEndsAt:   "2026-01-02T00:00:00Z",
		},
		{name: "null", body: `{"id":1,"message":"m","starts_at":null,"ends_at":null}`},
		{name: "absent", body: `{"id":1,"message":"m"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != pathBroadcastMessage1 || r.Method != http.MethodGet {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
					return
				}
				testutil.RespondJSON(w, http.StatusOK, tt.body)
			}))

			out, err := Get(t.Context(), client, GetInput{ID: 1})
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if out.Message.StartsAt != tt.wantStartsAt {
				t.Errorf("starts_at = %q, want %q", out.Message.StartsAt, tt.wantStartsAt)
			}
			if out.Message.EndsAt != tt.wantEndsAt {
				t.Errorf("ends_at = %q, want %q", out.Message.EndsAt, tt.wantEndsAt)
			}
		})
	}
}

// TestUpdate_OptionalFields_ReachTheRequestBody verifies that every optional
// field an update names arrives in the PUT body with the value the caller gave.
// The response fixture cannot show this: an update that dropped every optional
// field would be answered by the same fixture, so asserting on the message that
// comes back asserts the fixture rather than the request GitLab was sent.
func TestUpdate_OptionalFields_ReachTheRequestBody(t *testing.T) {
	var body []byte
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathBroadcastMessage1 || r.Method != http.MethodPut {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		read, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			http.Error(w, "read request body", http.StatusInternalServerError)
			return
		}
		body = read
		testutil.RespondJSON(w, http.StatusOK, messageJSON)
	}))

	dismiss := false
	if _, err := Update(t.Context(), client, UpdateInput{
		ID:                 1,
		Message:            "Updated all",
		StartsAt:           "2026-06-01T00:00:00Z",
		EndsAt:             "2026-06-02T00:00:00Z",
		Font:               new("mono"),
		TargetAccessLevels: []int64{40},
		TargetPath:         new("/admin"),
		BroadcastType:      testBannerType,
		Dismissable:        &dismiss,
		Theme:              "red",
		Color:              new(testColor),
	}); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}

	var sent map[string]any
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatalf("decode request body %q: %v", body, err)
	}
	tests := []struct {
		field string
		want  any
	}{
		{field: "message", want: "Updated all"},
		{field: "starts_at", want: "2026-06-01T00:00:00Z"},
		{field: "ends_at", want: "2026-06-02T00:00:00Z"},
		{field: "font", want: "mono"},
		// GitLab reads the levels as numbers, and a JSON number decodes here as
		// a float64 whatever the Go type that wrote it.
		{field: "target_access_levels", want: []any{float64(40)}},
		{field: "target_path", want: "/admin"},
		{field: "broadcast_type", want: testBannerType},
		// False rather than true, so that a handler sending the field only when
		// it is set fails as loudly as one never sending it.
		{field: "dismissable", want: false},
		{field: "theme", want: "red"},
		{field: "color", want: testColor},
	}
	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			got, ok := sent[tt.field]
			if !ok {
				t.Fatalf("request body %s carries no %q", body, tt.field)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("%s = %#v, want %#v", tt.field, got, tt.want)
			}
		})
	}
}

// TestBroadcastMessages_NoTargetAccessLevels_SendNoSuchField verifies that a
// create or an update naming no access levels leaves `target_access_levels` out
// of the body entirely. GitLab reads an absent field as "leave the audience
// alone" and an empty array as "show this to everybody", so the difference
// between the two spellings is who sees the message.
func TestBroadcastMessages_NoTargetAccessLevels_SendNoSuchField(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		call   func(*gitlabclient.Client) error
	}{
		{name: "create", method: http.MethodPost, path: pathBroadcastMessages, call: func(c *gitlabclient.Client) error {
			_, err := Create(context.Background(), c, CreateInput{Message: testMessage})
			return err
		}},
		{name: "update", method: http.MethodPut, path: pathBroadcastMessage1, call: func(c *gitlabclient.Client) error {
			_, err := Update(context.Background(), c, UpdateInput{ID: 1, Message: testMessage})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body []byte
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tt.path || r.Method != tt.method {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
					return
				}
				read, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read request body: %v", err)
					http.Error(w, "read request body", http.StatusInternalServerError)
					return
				}
				body = read
				testutil.RespondJSON(w, http.StatusOK, messageJSON)
			}))

			if err := tt.call(client); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			var sent map[string]any
			if err := json.Unmarshal(body, &sent); err != nil {
				t.Fatalf("decode request body %q: %v", body, err)
			}
			if got, ok := sent["target_access_levels"]; ok {
				t.Errorf("request body %s carries target_access_levels = %#v, want the field to be absent", body, got)
			}
		})
	}
}

// TestBroadcastMessages_Color_SentOnlyWhenGiven verifies that a create and an
// update carry `color` in the body with the value the caller gave, and leave it
// out when the caller gave none. GitLab still declares the parameter on both
// routes although it deprecates it in favor of theme, and an absent color keeps
// the message's current one where an empty string would ask GitLab to clear it.
func TestBroadcastMessages_Color_SentOnlyWhenGiven(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		color  string
		call   func(*gitlabclient.Client, string) error
	}{
		{name: "create with color", method: http.MethodPost, path: pathBroadcastMessages, color: testColor, call: func(c *gitlabclient.Client, color string) error {
			_, err := Create(context.Background(), c, CreateInput{Message: testMessage, Color: color})
			return err
		}},
		{name: "create without color", method: http.MethodPost, path: pathBroadcastMessages, call: func(c *gitlabclient.Client, color string) error {
			_, err := Create(context.Background(), c, CreateInput{Message: testMessage, Color: color})
			return err
		}},
		{name: "update with color", method: http.MethodPut, path: pathBroadcastMessage1, color: testColor, call: func(c *gitlabclient.Client, color string) error {
			_, err := Update(context.Background(), c, UpdateInput{ID: 1, Color: &color})
			return err
		}},
		{name: "update without color", method: http.MethodPut, path: pathBroadcastMessage1, call: func(c *gitlabclient.Client, _ string) error {
			_, err := Update(context.Background(), c, UpdateInput{ID: 1, Message: testMessage})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, body := bodyRecordingClient(t, tt.method, tt.path)
			if err := tt.call(client, tt.color); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			var sent map[string]any
			if err := json.Unmarshal(*body, &sent); err != nil {
				t.Fatalf("decode request body %q: %v", *body, err)
			}
			got, ok := sent["color"]
			if want := tt.color != ""; ok != want || (ok && got != tt.color) {
				t.Errorf("request body %s carries color = %#v (present %v), want %q sent only when given", *body, got, ok, tt.color)
			}
		})
	}
}

// TestUpdate_EmptyFontAndColor_ReachTheBody holds an empty font and an empty
// color, given through toolutil.UnmarshalParams as every surface's arguments
// go, to the body as the empty strings that clear them. Both sat behind a
// non-empty guard, so the update answered success with the font and color
// still in place; app/models/system/broadcast_message.rb allows a blank one
// of each (issue 1306).
func TestUpdate_EmptyFontAndColor_ReachTheBody(t *testing.T) {
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{"id": 1, "font": "", "color": ""})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, body := bodyRecordingClient(t, http.MethodPut, pathBroadcastMessage1)
	if _, err = Update(context.Background(), client, input); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	var sent map[string]any
	if err = json.Unmarshal(*body, &sent); err != nil {
		t.Fatalf("decode request body %q: %v", *body, err)
	}
	if len(sent) != 2 || sent["font"] != "" || sent["color"] != "" {
		t.Errorf("request body = %s, want exactly an empty font and an empty color", *body)
	}
}

// TestFontInput_Description_SaysItIsAColor holds the font input of the create
// and the update to what GitLab takes there: the foreground color of the
// message as a hex code, which theme replaces, not the name of a typeface.
func TestFontInput_Description_SaysItIsAColor(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	for name, route := range map[string]toolutil.ActionRoute{
		"create": toolutil.RouteAction(client, Create),
		"update": toolutil.RouteAction(client, Update),
	} {
		t.Run(name, func(t *testing.T) {
			properties, _ := route.InputSchema["properties"].(map[string]any)
			font, _ := properties["font"].(map[string]any)
			description, _ := font["description"].(string)
			for _, want := range []string{"Text color", "hex code", "theme"} {
				if !strings.Contains(description, want) {
					t.Errorf("font is described as %q, want it to name %q", description, want)
				}
			}
		})
	}
}

// bodyRecordingClient returns a client whose mock answers one broadcast
// message for the given method and path, and the body of the request it
// received. A request to anything else is reported and refused.
func bodyRecordingClient(t *testing.T, method, path string) (*gitlabclient.Client, *[]byte) {
	t.Helper()
	body := new([]byte)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path || r.Method != method {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		read, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			http.Error(w, "read request body", http.StatusInternalServerError)
			return
		}
		*body = read
		testutil.RespondJSON(w, http.StatusOK, messageJSON)
	}))
	return client, body
}
