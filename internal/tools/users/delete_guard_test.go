// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// delete_guard_test.go holds the deletion of a user to the confirmations it
// owes: the one every destructive action raises, and a second one, in words
// that name what goes with the account, when the call sends hard_delete.
package users

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// hardDeleteQuestion is what a person is asked before user 42 is deleted
// with hard_delete.
const hardDeleteQuestion = "Delete user 42 together with everything they contributed? GitLab deletes their personal projects, issues," +
	" merge requests, comments and other contributions, and every group they alone own with the projects in it. No call brings any of it back."

// deletePath is the route of the deletion the tests here drive.
const deletePath = "DELETE /api/v4/users/42"

// TestDelete_HardDelete_IsRefusedUntilItIsApproved verifies that a hard
// delete nobody has been asked about is refused with the question, word for
// word, before anything reaches GitLab.
func TestDelete_HardDelete_IsRefusedUntilItIsApproved(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := Delete(t.Context(), client, DeleteInput{UserID: 42, HardDelete: new(true)})
	want := "delete_user: " + hardDeleteQuestion + " Re-send the same call with confirm=true once the user has approved it"
	if err == nil || err.Error() != want {
		t.Errorf("refusal =\n%v\nwant\n%q", err, want)
	}
}

// TestDelete_RouteEffect_IsTheHandlersOwnQuestion verifies that the route of
// user.delete carries the hard delete's question as its destructive effect,
// word for word, with the arguments read as the handler reads them, and that
// a deletion without the flag has no effect to name. The dispatchers put that
// text in the refusal of a call nobody has confirmed, and confirm=true then
// answers the handler's question unasked.
func TestDelete_RouteEffect_IsTheHandlersOwnQuestion(t *testing.T) {
	route := userSpecsByTool(t, ActionSpecs(newUserActionSpecClient(t)))["gitlab_delete_user"].Route
	tests := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{name: "true", params: map[string]any{"user_id": 42, "hard_delete": true}, want: " " + hardDeleteQuestion},
		{name: "true with the id as text", params: map[string]any{"user_id": "42", "hard_delete": true}, want: " " + hardDeleteQuestion},
		{name: "false", params: map[string]any{"user_id": 42, "hard_delete": false}},
		{name: "omitted", params: map[string]any{"user_id": 42}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := route.DestructiveEffectSentence(tt.params); got != tt.want {
				t.Errorf("DestructiveEffectSentence() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestDelete_EachMode_SendsWhatTheCallNames drives the three forms of the
// flag with confirmation switched off, so what is held is the request: an
// omitted flag sends nothing, which is the call this action always made, and
// one that is given reaches GitLab as given.
func TestDelete_EachMode_SendsWhatTheCallNames(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	tests := []struct {
		name  string
		input DeleteInput
		want  string
	}{
		{name: "omitted", input: DeleteInput{UserID: 42}, want: ""},
		{name: "true", input: DeleteInput{UserID: 42, HardDelete: new(true)}, want: "hard_delete=true"},
		{name: "false", input: DeleteInput{UserID: 42, HardDelete: new(false)}, want: "hard_delete=false"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent []string
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent = append(sent, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
				w.WriteHeader(http.StatusNoContent)
			}))
			out, err := Delete(t.Context(), client, tt.input)
			if err != nil || !out.Deleted {
				t.Fatalf("Delete() = %+v, %v, want the user deleted", out, err)
			}
			if want := []string{deletePath + "?" + tt.want}; !slices.Equal(sent, want) {
				t.Errorf("sent %v, want %v", sent, want)
			}
		})
	}
}

// TestDelete_ThroughADispatcher_AsksOnceForTheAccountAndAgainForTheRest
// drives user.delete through the meta dispatcher with a client that can
// answer. A deletion raises the question every destructive action raises. A
// hard delete raises a second one that names what goes with the account, the
// answer to the first carried across the round trip, and refusing that second
// one deletes nothing and tells the model what to send instead.
func TestDelete_ThroughADispatcher_AsksOnceForTheAccountAndAgainForTheRest(t *testing.T) {
	const general = "destructive"
	tests := []struct {
		name        string
		params      map[string]any
		approveHard bool
		wantAsked   []string
		wantSent    []string
		wantText    string
	}{
		{
			name: "a deletion", params: map[string]any{"user_id": 42},
			wantAsked: []string{general}, wantSent: []string{deletePath + "?"},
		},
		{
			name: "a deletion that says false", params: map[string]any{"user_id": 42, "hard_delete": false},
			wantAsked: []string{general}, wantSent: []string{deletePath + "?hard_delete=false"},
		},
		{
			name: "a hard delete approved twice", params: map[string]any{"user_id": 42, "hard_delete": true}, approveHard: true,
			wantAsked: []string{general, hardDeleteQuestion}, wantSent: []string{deletePath + "?hard_delete=true"},
		},
		{
			name: "a hard delete declined at the second question", params: map[string]any{"user_id": 42, "hard_delete": true},
			wantAsked: []string{general, hardDeleteQuestion}, wantText: "delete it without hard_delete to keep the contributions",
		},
		{
			name: "a hard delete the call confirms", params: map[string]any{"user_id": 42, "hard_delete": true, "confirm": true},
			wantSent: []string{deletePath + "?hard_delete=true"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITLAB_MCP_YOLO_MODE", "")
			t.Setenv("AUTOPILOT", "")
			var sent, asked []string
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent = append(sent, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
				w.WriteHeader(http.StatusNoContent)
			}))
			answer := func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				message, confirmed := general, true
				if req.Params.Message == hardDeleteQuestion {
					message, confirmed = hardDeleteQuestion, tt.approveHard
				}
				asked = append(asked, message)
				return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirmed": confirmed}}, nil
			}
			route := userSpecsByTool(t, ActionSpecs(client))["gitlab_delete_user"].Route
			session := userDispatcherSession(t, toolutil.ActionMap{"delete": route}, answer)

			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
				Name: "gitlab_user", Arguments: map[string]any{"action": "delete", "params": tt.params},
			})
			if err != nil {
				t.Fatalf("CallTool() error: %v", err)
			}
			if !slices.Equal(asked, tt.wantAsked) {
				t.Errorf("asked %q, want %q", asked, tt.wantAsked)
			}
			if !slices.Equal(sent, tt.wantSent) {
				t.Errorf("sent %v, want %v", sent, tt.wantSent)
			}
			if tt.wantText != "" && (!result.IsError || !strings.Contains(resultText(result), tt.wantText)) {
				t.Errorf("answer = %q (error %t), want a refusal saying %q", resultText(result), result.IsError, tt.wantText)
			}
		})
	}
}

// userDispatcherSession connects a client that answers elicitations with
// answer to a server whose gitlab_user dispatcher holds the given routes.
func userDispatcherSession(t *testing.T, routes toolutil.ActionMap, answer func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error)) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "gitlab_user", Description: "Users."}, toolutil.MakeMetaHandler("gitlab_user", routes, nil))
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, &mcp.ClientOptions{ElicitationHandler: answer})
	session, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// resultText joins the text blocks of a tool result.
func resultText(result *mcp.CallToolResult) string {
	var parts []string
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			parts = append(parts, text.Text)
		}
	}
	return strings.Join(parts, "\n")
}
