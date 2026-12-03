// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// broadcast_message_test.go drives the broadcast message builder against the
// stub, and pins the window the file's comment rests on: a message that is
// live from before now and ends after any run.

package fixture

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestNewBroadcastMessage_Administrator_ReturnsItAndRegistersDeletion drives
// the whole builder against the stub as an administrator's run: one create
// carrying a run-scoped text, the message GitLab answered, and a deletion at
// cleanup.
func TestNewBroadcastMessage_Administrator_ReturnsItAndRegistersDeletion(t *testing.T) {
	stub, e := adminStub(t)
	stub.answers(http.MethodPost, "/api/v4/broadcast_messages", stubCreated(map[string]any{
		"id": 6, "message": "e2e broadcast fixture",
	}))
	stub.answers(http.MethodDelete, "/api/v4/broadcast_messages/6", stubNoContent())

	got := NewBroadcastMessage(e)

	if want := (BroadcastMessage{ID: 6, Message: "e2e broadcast fixture"}); got != want {
		t.Errorf("NewBroadcastMessage() = %+v, want %+v", got, want)
	}
	requireSent(t, stub, "POST /api/v4/broadcast_messages")
	if text, _ := stub.recordedRequests()[0].Body["message"].(string); !strings.Contains(text, e.RunID()) {
		t.Errorf("the message was sent as %q, want it to carry the run %s", text, e.RunID())
	}
}

// TestNewBroadcastMessage_NotAnAdministrator_SkipsBeforeAnyRequest checks the
// branch every administrator builder shares: a run whose token is not an
// administrator's skips the test that asked, sending nothing.
func TestNewBroadcastMessage_NotAnAdministrator_SkipsBeforeAnyRequest(t *testing.T) {
	var skipped *testing.T
	var stub *stubGitLab
	returned := false

	t.Run("not an administrator", func(t *testing.T) {
		skipped = t
		var e *harness.Env
		stub, e = detachedStub(t)
		NewBroadcastMessage(e)
		returned = true
	})

	if !skipped.Skipped() || returned {
		t.Errorf("the test was skipped = %t and the builder returned = %t, want it skipped before returning", skipped.Skipped(), returned)
	}
	if sent := sentPaths(stub); len(sent) != 0 {
		t.Errorf("the builder sent %v, want nothing", sent)
	}
}

// TestCreateBroadcastMessage_Created_IsLiveFromBeforeNow checks that the
// message is active the moment it exists, whatever clock skew there is
// between this process and the instance, and that it outlives a run.
func TestCreateBroadcastMessage_Created_IsLiveFromBeforeNow(t *testing.T) {
	stub, client := newStubGitLab(t)
	stub.answers(http.MethodPost, "/api/v4/broadcast_messages", stubCreated(map[string]any{
		"id": 6, "message": "e2e broadcast fixture",
	}))

	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	got, err := createBroadcastMessage(t.Context(), client, "e2e broadcast fixture", now)
	if err != nil {
		t.Fatalf("createBroadcastMessage() error = %v, want nil", err)
	}
	if got != (BroadcastMessage{ID: 6, Message: "e2e broadcast fixture"}) {
		t.Errorf("createBroadcastMessage() = %+v, want the message GitLab answered with", got)
	}

	requests := stub.recordedRequests()
	if len(requests) != 1 {
		t.Fatalf("createBroadcastMessage() sent %d requests, want 1", len(requests))
	}
	startsAt, endsAt := parseSentTime(t, requests[0].Body, "starts_at"), parseSentTime(t, requests[0].Body, "ends_at")
	if !startsAt.Before(now) {
		t.Errorf("createBroadcastMessage() sent starts_at %s, want it before %s so the message is live at once", startsAt, now)
	}
	if !endsAt.After(now.Add(broadcastMessageLifetime - time.Minute)) {
		t.Errorf("createBroadcastMessage() sent ends_at %s, want it to outlive a run", endsAt)
	}
}

// TestDeleteBroadcastMessage_Endings_ToleratesOneACaseDeleted checks that a
// message a case already deleted is not a cleanup failure and any other
// refusal is.
func TestDeleteBroadcastMessage_Endings_ToleratesOneACaseDeleted(t *testing.T) {
	cases := []struct {
		name    string
		answer  scriptedAnswer
		wantErr bool
	}{
		{name: "deleted", answer: stubNoContent()},
		{name: "already gone", answer: stubRefusal(http.StatusNotFound, "404 Not found")},
		{name: "refused", answer: stubRefusal(http.StatusForbidden, "403 Forbidden"), wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub, client := newStubGitLab(t)
			stub.answers(http.MethodDelete, "/api/v4/broadcast_messages/6", tc.answer)

			err := deleteBroadcastMessage(t.Context(), client, 6)
			if (err != nil) != tc.wantErr {
				t.Errorf("deleteBroadcastMessage() error = %v, wantErr = %t", err, tc.wantErr)
			}
		})
	}
}

// parseSentTime reads one RFC 3339 field out of a recorded request body.
func parseSentTime(t *testing.T, body map[string]any, field string) time.Time {
	t.Helper()
	raw, ok := body[field].(string)
	if !ok {
		t.Fatalf("the request carried no %s; body was %v", field, body)
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		t.Fatalf("parsing the %s the request carried (%q): %v", field, raw, err)
	}
	return parsed
}
