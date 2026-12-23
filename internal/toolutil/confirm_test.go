// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// confirm_test.go contains unit tests for user confirmation helpers.
package toolutil

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// testConfirmPrompt is the question the guard tests ask. A destructive prompt
// is a catalog message, rendered for the person in the request's language and
// for the model in English, so the tests pass a real one, and
// testConfirmPromptEnglish is what it reads in English.
var testConfirmPrompt = i18n.New(i18n.ConfirmDestructiveIndividual, i18n.S("tool", "delete_project"))

// testConfirmPromptEnglish is [testConfirmPrompt] rendered in English.
const testConfirmPromptEnglish = "Confirm delete_project? This action may be irreversible."

// testProceedPrompt and testDeletePrompt are the shorter questions the
// ConfirmAction tests ask, catalog messages for the same reason.
var (
	testProceedPrompt = i18n.New(i18n.ConfirmDestructiveIndividual, i18n.S("tool", "proceed"))
	testDeletePrompt  = i18n.New(i18n.ConfirmDestructiveIndividual, i18n.S("tool", "delete"))
)

// TestIsTruthy verifies that isTruthy correctly parses boolean-like string
// values ("true", "1", "yes" and variants) as true, and everything else
// as false, using table-driven subtests.
func TestIsTruthy(t *testing.T) {
	tests := []struct {
		name string
		val  string
		want bool
	}{
		{"empty", "", false},
		{"1", "1", true},
		{"true", "true", true},
		{"TRUE", "TRUE", true},
		{"True", "True", true},
		{"yes", "yes", true},
		{"YES", "YES", true},
		{"Yes", "Yes", true},
		{"0", "0", false},
		{"false", "false", false},
		{"no", "no", false},
		{"random", "random", false},
		{"true with spaces", "  true  ", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isTruthy(tt.val); got != tt.want {
				t.Errorf("isTruthy(%q) = %v, want %v", tt.val, got, tt.want)
			}
		})
	}
}

// TestIsYOLOMode verifies the three spellings [IsYOLOMode] consults and their
// precedence: GITLAB_MCP_YOLO_MODE is the setting, YOLO_MODE its old spelling,
// and AUTOPILOT the alias other agent tooling sets, consulted only when
// neither of ours is set, so an inherited AUTOPILOT=true can be overridden.
func TestIsYOLOMode(t *testing.T) {
	tests := []struct {
		name      string
		prefixed  string
		yolo      string
		autopilot string
		want      bool
	}{
		{"nothing set", "", "", "", false},
		{"AUTOPILOT=true", "", "", "true", true},
		{"AUTOPILOT=yes", "", "", "yes", true},
		{"AUTOPILOT=0", "", "", "0", false},
		{"GITLAB_MCP_YOLO_MODE=true", "true", "", "", true},
		{"GITLAB_MCP_YOLO_MODE=false beats an inherited AUTOPILOT=true", "false", "", "true", false},
		// The retired spelling, which 3.1.0 stopped reading. Unlike the two
		// switches that refuse startup, ignoring this one leaves the server
		// more protected rather than less: a destructive action goes back to
		// asking for confirmation, so it is a warning at startup and no more.
		{"the retired YOLO_MODE=true no longer skips confirmation", "", "true", "", false},
		{"the retired YOLO_MODE=true does not revive an AUTOPILOT=0", "", "true", "0", false},
		{"AUTOPILOT still decides when the retired spelling is beside it", "", "false", "true", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// An empty case means the variable is absent, not present and
			// empty: IsYOLOMode consults AUTOPILOT only when the prefixed
			// name is unset, so leaving it present and empty would hide the
			// alias behind it.
			for name, value := range map[string]string{
				"GITLAB_MCP_YOLO_MODE": tt.prefixed,
				"YOLO_MODE":            tt.yolo,
				"AUTOPILOT":            tt.autopilot,
			} {
				t.Setenv(name, value)
				if value == "" {
					os.Unsetenv(name)
				}
			}

			if got := IsYOLOMode(); got != tt.want {
				t.Errorf("IsYOLOMode() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestHasExplicitConfirm verifies that hasExplicitConfirm detects truthy
// values in the "confirm" key of the tool parameters map.
func TestHasExplicitConfirm(t *testing.T) {
	tests := []struct {
		name   string
		params map[string]any
		want   bool
	}{
		{"nil params", nil, false},
		{"empty params", map[string]any{}, false},
		{"no confirm key", map[string]any{"action": "delete"}, false},
		{"confirm true bool", map[string]any{"confirm": true}, true},
		{"confirm false bool", map[string]any{"confirm": false}, false},
		{"confirm true string", map[string]any{"confirm": "true"}, true},
		{"confirm yes string", map[string]any{"confirm": "yes"}, true},
		{"confirm 1 string", map[string]any{"confirm": "1"}, true},
		{"confirm false string", map[string]any{"confirm": "false"}, false},
		{"confirm number", map[string]any{"confirm": 1}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasExplicitConfirm(tt.params); got != tt.want {
				t.Errorf("hasExplicitConfirm(%v) = %v, want %v", tt.params, got, tt.want)
			}
		})
	}
}

// TestConfirmDestructiveAction_YOLOMode verifies that [ConfirmDestructiveAction]
// returns nil (proceed) when YOLO_MODE is enabled.
func TestConfirmDestructiveAction_YOLOMode(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")

	result, guardErr := ConfirmDestructiveAction(context.Background(), nil, ActionRoute{}, nil, testConfirmPrompt)
	if guardErr != nil {
		t.Fatalf("unexpected protocol error: %v", guardErr)
	}
	if result != nil {
		t.Errorf("expected nil (proceed) in YOLO_MODE, got result")
	}
}

// TestConfirmDestructiveAction_ExplicitConfirm verifies that
// [ConfirmDestructiveAction] returns nil (proceed) when the request
// parameters contain confirm:true.
func TestConfirmDestructiveAction_ExplicitConfirm(t *testing.T) {
	params := map[string]any{"confirm": true}
	result, guardErr := ConfirmDestructiveAction(context.Background(), nil, ActionRoute{}, params, testConfirmPrompt)
	if guardErr != nil {
		t.Fatalf("unexpected protocol error: %v", guardErr)
	}
	if result != nil {
		t.Errorf("expected nil (proceed) with confirm:true, got result")
	}
}

// TestConfirmDestructiveAction_NoElicitation verifies that
// [ConfirmDestructiveAction] fails closed when the MCP request is nil
// (elicitation unsupported): the action must not proceed, and the error
// result must tell the caller how to confirm explicitly.
func TestConfirmDestructiveAction_NoElicitation(t *testing.T) {
	result, guardErr := ConfirmDestructiveAction(context.Background(), nil, ActionRoute{}, nil, testConfirmPrompt)
	if guardErr != nil {
		t.Fatalf("unexpected protocol error: %v", guardErr)
	}
	if result == nil {
		t.Fatal("expected error result when elicitation unsupported, got nil (proceed)")
	}
	if !result.IsError {
		t.Errorf("result.IsError = false, want true")
	}
	assertConfirmGuardText(t, result)
}

// TestConfirmDestructiveAction_RequestWithoutElicitation verifies named tool
// requests fail closed when the client does not support elicitation.
func TestConfirmDestructiveAction_RequestWithoutElicitation(t *testing.T) {
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "delete_project"}}
	result, guardErr := ConfirmDestructiveAction(context.Background(), req, ActionRoute{}, nil, testConfirmPrompt)
	if guardErr != nil {
		t.Fatalf("unexpected protocol error: %v", guardErr)
	}
	if result == nil {
		t.Fatal("ConfirmDestructiveAction() = nil, want fail-closed error result without elicitation support")
	}
	if !result.IsError {
		t.Errorf("result.IsError = false, want true")
	}
	assertConfirmGuardText(t, result)
}

// destructiveEffectInput is the input of the route the effect tests build.
type destructiveEffectInput struct {
	ID   int64 `json:"id" jsonschema:"ID,required"`
	Hard bool  `json:"hard,omitempty" jsonschema:"Hard"`
}

// TestConfirmDestructiveAction_WithoutElicitation_NamesTheDestructiveEffect
// verifies the refusal of a call nobody can be asked about carries what the
// route says that call destroys, between the prompt and the way to confirm,
// and that it is the text it always was for a call with no such effect, for
// arguments that do not decode, which the handler refuses whatever is
// confirmed, and for a route that declares none.
func TestConfirmDestructiveAction_WithoutElicitation_NamesTheDestructiveEffect(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "false")
	const tail = " The connected client cannot prompt for confirmation. Re-send with confirm=true only after the user explicitly approves this operation."
	declared := ActionRoute{}.WithDestructiveEffect(DestructiveEffectOf(func(input destructiveEffectInput) (i18n.Message, bool) {
		return i18n.New(i18n.ConfirmTargetProject, i18n.N("id", input.ID)), input.Hard
	}))
	tests := []struct {
		name   string
		route  ActionRoute
		params map[string]any
		want   string
	}{
		{name: "an effect", route: declared, params: map[string]any{"id": "7", "hard": true}, want: testConfirmPromptEnglish + " project 7" + tail},
		{name: "no effect", route: declared, params: map[string]any{"id": 7}, want: testConfirmPromptEnglish + tail},
		{name: "arguments that do not decode", route: declared, params: map[string]any{"id": "seven", "hard": true}, want: testConfirmPromptEnglish + tail},
		{name: "a route that declares none", params: map[string]any{"id": 7, "hard": true}, want: testConfirmPromptEnglish + tail},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ConfirmDestructiveAction(t.Context(), nil, tt.route, tt.params, testConfirmPrompt)
			if err != nil || result == nil || !result.IsError {
				t.Fatalf("ConfirmDestructiveAction() = %+v, %v, want a refusal", result, err)
			}
			if got := result.Content[0].(*mcp.TextContent).Text; !strings.Contains(got, tt.want) {
				t.Errorf("refusal =\n%q\nwant it to carry\n%q", got, tt.want)
			}
		})
	}
}

// confirmGuardServer builds an in-memory server with two destructive-guarded
// tools: "guarded" runs the normal ConfirmDestructiveAction flow, and
// "corrupt" corrupts the multi round-trip request state first so the guard's
// invalid-state branch is exercised through a real tools/call. The message of
// each question the client is asked is sent on asked when it is not nil.
func confirmGuardServer(t *testing.T, asked chan<- string) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(confirmTestImpl, nil)
	schema := map[string]any{"type": "object", "properties": map[string]any{}}
	executed := func() *mcp.CallToolResult {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "executed"}}}
	}
	server.AddTool(&mcp.Tool{Name: "guarded", Description: "guarded", InputSchema: schema},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			result, err := ConfirmDestructiveAction(ctx, req, ActionRoute{}, nil, testConfirmPrompt)
			if err != nil {
				return nil, err
			}
			if result != nil {
				return result, nil
			}
			return executed(), nil
		})
	server.AddTool(&mcp.Tool{Name: "corrupt", Description: "corrupt", InputSchema: schema},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			req.Params.RequestState = "{not json"
			result, err := ConfirmDestructiveAction(ctx, req, ActionRoute{}, nil, testConfirmPrompt)
			if err != nil {
				return nil, err
			}
			if result != nil {
				return result, nil
			}
			return executed(), nil
		})
	server.AddTool(&mcp.Tool{Name: "corrupt_confirm", Description: "corrupt confirm", InputSchema: schema},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			req.Params.RequestState = "{not json"
			result, err := ConfirmAction(ctx, req, testConfirmPrompt)
			if err != nil {
				return nil, err
			}
			if result != nil {
				return result, nil
			}
			return executed(), nil
		})

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), serverTransport, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "confirm-mrtr-client", Version: "1.0.0"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			if asked != nil {
				select {
				case asked <- req.Params.Message:
				default:
				}
			}
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirmed": true}}, nil
		},
	})
	session, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// TestConfirmDestructiveAction_MRTRRoundTrip verifies the multi round-trip
// confirmation on a modern session: the first pass returns input-required,
// the SDK client answers through its elicitation handler, and the retried
// call executes the destructive handler. The person is asked the prompt as
// the catalog renders it, which in English is the text asked before the
// prompt became a catalog message.
func TestConfirmDestructiveAction_MRTRRoundTrip(t *testing.T) {
	asked := make(chan string, 4)
	session := confirmGuardServer(t, asked)
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "guarded", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	tc, ok := result.Content[0].(*mcp.TextContent)
	if !ok || tc.Text != "executed" {
		t.Fatalf("result = %+v, want confirmed execution", result.Content[0])
	}
	select {
	case message := <-asked:
		if message != testConfirmPromptEnglish {
			t.Errorf("the person was asked %q, want %q", message, testConfirmPromptEnglish)
		}
	default:
		t.Error("the client was never asked to confirm")
	}
}

// TestInvalidRequestState_FailsClosedAsAProtocolError covers both entry points
// into the confirmation guard with a corrupted client-echoed request state.
//
// The failing-closed half must never change: a state this server did not issue
// stops the destructive action. The shape did change. It used to be an isError
// tool result, which told a model that a field its own client mangled was
// something it could correct; it is invalid params, and the assertion follows
// the wire — a client sees an error response, not a successful call carrying a
// complaint.
//
// Both paths are here because ConfirmAction has its own defensive check,
// reached when a caller invokes it without the ConfirmDestructiveAction
// pre-check, and the two must classify the same input the same way.
func TestInvalidRequestState_FailsClosedAsAProtocolError(t *testing.T) {
	tests := []struct {
		name string
		tool string
		// namesTheField is true where the message should still identify what
		// the client got wrong.
		namesTheField bool
	}{
		{name: "through the destructive guard", tool: "corrupt", namesTheField: true},
		{name: "through ConfirmAction directly", tool: "corrupt_confirm"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			session := confirmGuardServer(t, nil)
			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
				Name:      tt.tool,
				Arguments: map[string]any{},
			})
			if err == nil {
				t.Fatalf("result = %+v, want a protocol error for an invalid request state", result)
			}
			if tt.namesTheField && !strings.Contains(err.Error(), "requestState") {
				t.Errorf("err = %v, want it to name the offending field", err)
			}

			var rpcErr *jsonrpc.Error
			if !errors.As(err, &rpcErr) {
				t.Fatalf("the error carries no JSON-RPC code: %v", err)
			}
			if rpcErr.Code != jsonrpc.CodeInvalidParams {
				t.Errorf("code = %d, want %d (invalid params)", rpcErr.Code, jsonrpc.CodeInvalidParams)
			}
		})
	}
}

// assertConfirmGuardText checks the fail-closed guard result carries the
// original prompt plus the confirm=true instruction.
func assertConfirmGuardText(t *testing.T, result *mcp.CallToolResult) {
	t.Helper()
	if len(result.Content) != 1 {
		t.Fatalf("guard content length = %d, want 1", len(result.Content))
	}
	tc, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("guard content is %T, want *mcp.TextContent", result.Content[0])
	}
	if !strings.Contains(tc.Text, testConfirmPromptEnglish) || !strings.Contains(tc.Text, "confirm=true") {
		t.Errorf("guard text = %q, want prompt and confirm=true instruction", tc.Text)
	}
}

// TestCancelledResult verifies that [CancelledResult] returns a non-nil
// CallToolResult with a single TextContent entry matching the given message.
func TestCancelledResult(t *testing.T) {
	msg := "Operation canceled by user."
	result := CancelledResult(msg)
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if len(result.Content) != 1 {
		t.Fatalf("expected 1 content entry, got %d", len(result.Content))
	}
	tc, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatal("expected TextContent")
	}
	if tc.Text != msg {
		t.Errorf("expected %q, got %q", msg, tc.Text)
	}
	if !result.IsError || tc.Annotations != ContentMutate {
		t.Errorf("result = %+v, want an error result annotated as a refusal", result)
	}
}

// confirmTestImpl is a shared MCP implementation descriptor for in-memory
// confirm sessions.
var confirmTestImpl = &mcp.Implementation{Name: "confirm-test", Version: "1.0.0"}

// newConfirmSession wires a server and a legacy (protocol 2025-11-25) fake
// client with the supplied elicitation handler so direct guard invocations
// deterministically exercise the synchronous confirmation path. The multi
// round-trip confirmation path is covered by the surface/catalog tests that
// drive real tools/call round-trips.
func newConfirmSession(t *testing.T, handler func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error)) *mcp.ServerSession {
	t.Helper()

	server := mcp.NewServer(confirmTestImpl, nil)
	return testutil.ConnectLegacyElicitationClient(t.Context(), t, server, func(ctx context.Context, params *mcp.ElicitParams) (*mcp.ElicitResult, error) {
		return handler(ctx, &mcp.ElicitRequest{Params: params})
	}, testutil.LegacyClientOptions{})
}

// TestConfirmAction_UnsupportedProceeds verifies that [ConfirmAction] returns
// nil (proceed) when the client does not support elicitation.
func TestConfirmAction_UnsupportedProceeds(t *testing.T) {
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "noop"}}
	if got, guardErr := ConfirmAction(context.Background(), req, testProceedPrompt); guardErr != nil || got != nil {
		t.Errorf("ConfirmAction(unsupported) = %+v, want nil", got)
	}
}

// TestConfirmAction_ConfirmedProceeds verifies that an accepted elicitation
// (confirmed=true) lets the destructive action proceed with a nil result.
func TestConfirmAction_ConfirmedProceeds(t *testing.T) {
	ss := newConfirmSession(t, func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirmed": true}}, nil
	})

	req := &mcp.CallToolRequest{Session: ss, Params: &mcp.CallToolParamsRaw{Name: "delete"}}
	if got, guardErr := ConfirmAction(context.Background(), req, testDeletePrompt); guardErr != nil || got != nil {
		t.Errorf("ConfirmAction(confirmed) = %+v, want nil", got)
	}
}

// TestConfirmAction_ConfirmedFalseCancels verifies that an elicitation
// response with confirmed=false returns a CancelledResult.
func TestConfirmAction_ConfirmedFalseCancels(t *testing.T) {
	ss := newConfirmSession(t, func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirmed": false}}, nil
	})

	req := &mcp.CallToolRequest{Session: ss, Params: &mcp.CallToolParamsRaw{Name: "delete"}}
	got, guardErr := ConfirmAction(context.Background(), req, testDeletePrompt)
	if guardErr != nil {
		t.Fatalf("unexpected protocol error: %v", guardErr)
	}
	if got == nil {
		t.Fatal("ConfirmAction(denied) = nil, want CancelledResult")
	}
	if !strings.Contains(surfaceToolText(got), "canceled") {
		t.Errorf("canceled text = %q, want it to contain 'canceled'", surfaceToolText(got))
	}
}

// TestConfirmAction_DeclinedCancels verifies that a user-declined elicitation
// returns a CancelledResult and surfaces the user-canceled message.
func TestConfirmAction_DeclinedCancels(t *testing.T) {
	ss := newConfirmSession(t, func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{Action: "decline"}, nil
	})

	req := &mcp.CallToolRequest{Session: ss, Params: &mcp.CallToolParamsRaw{Name: "delete"}}
	got, guardErr := ConfirmAction(context.Background(), req, testDeletePrompt)
	if guardErr != nil {
		t.Fatalf("unexpected protocol error: %v", guardErr)
	}
	if got == nil {
		t.Fatal("ConfirmAction(declined) = nil, want CancelledResult")
	}
}

// TestConfirmAction_NilReqProceeds verifies that a nil request causes
// [ConfirmAction] to skip elicitation and return nil.
func TestConfirmAction_NilReqProceeds(t *testing.T) {
	if got, guardErr := ConfirmAction(context.Background(), nil, testProceedPrompt); guardErr != nil || got != nil {
		t.Errorf("ConfirmAction(nil req) = %+v, want nil", got)
	}
}

// TestConfirmAction_UnknownActionFailsClosed verifies that a malformed
// elicitation answer (an unrecognized action value) fails closed with an
// error result instead of letting the destructive action proceed.
func TestConfirmAction_UnknownActionFailsClosed(t *testing.T) {
	ss := newConfirmSession(t, func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{Action: "weird-action"}, nil
	})

	req := &mcp.CallToolRequest{Session: ss, Params: &mcp.CallToolParamsRaw{Name: "delete"}}
	got, guardErr := ConfirmAction(context.Background(), req, testDeletePrompt)
	if guardErr != nil {
		t.Fatalf("unexpected protocol error: %v", guardErr)
	}
	if got == nil {
		t.Fatal("ConfirmAction(unknown action) = nil, want fail-closed error result")
	}
	if !got.IsError {
		t.Error("ConfirmAction(unknown action).IsError = false, want true")
	}
	if !strings.Contains(surfaceToolText(got), "Confirmation failed") {
		t.Errorf("fail-closed text = %q, want it to mention 'Confirmation failed'", surfaceToolText(got))
	}
}

// TestExplicitConfirmFromRequest verifies that ExplicitConfirmFromRequest
// detects the reserved confirm key on both call shapes it must support
// (flat on individual tools, nested under params on dispatcher surfaces),
// and fails closed (false) for a nil/malformed request instead of panicking
// or misreporting confirmation. This matters because clear_guard.go gates a
// destructive workitems action on this return value: a false positive here
// would let a destructive call bypass confirmation, and a JSON-decode panic
// would crash the handler on any malformed client payload.
func TestExplicitConfirmFromRequest(t *testing.T) {
	tests := []struct {
		name string
		req  *mcp.CallToolRequest
		want bool
	}{
		{"nil request", nil, false},
		{"nil params", &mcp.CallToolRequest{Params: nil}, false},
		{"empty arguments", &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Arguments: nil}}, false},
		{
			name: "malformed JSON arguments",
			req: &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
				Arguments: []byte("{not valid json"),
			}},
			want: false,
		},
		{
			name: "flat confirm true",
			req: &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
				Arguments: []byte(`{"confirm":true}`),
			}},
			want: true,
		},
		{
			name: "flat confirm false",
			req: &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
				Arguments: []byte(`{"confirm":false}`),
			}},
			want: false,
		},
		{
			name: "nested params confirm true",
			req: &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
				Arguments: []byte(`{"action":"delete","params":{"confirm":true}}`),
			}},
			want: true,
		},
		{
			name: "no confirm anywhere",
			req: &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
				Arguments: []byte(`{"action":"delete","params":{}}`),
			}},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ExplicitConfirmFromRequest(tt.req); got != tt.want {
				t.Errorf("ExplicitConfirmFromRequest() = %v, want %v", got, tt.want)
			}
		})
	}
}

// surfaceToolText concatenates text content of a CallToolResult for assertions.
func surfaceToolText(result *mcp.CallToolResult) string {
	if result == nil {
		return ""
	}
	var b strings.Builder
	for _, c := range result.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// TestConfirmAction_MalformedAnswerIsNotAUserDecision pins what a destructive
// confirmation reports when the client's answer cannot be read.
//
// "The server SHOULD treat [an invalid response] as if the input request had
// not been fulfilled." A client that accepts the confirmation but sends content
// failing the schema it was handed used to be reported as "Operation canceled
// by user." The action was correctly stopped; the explanation was invented.
// That reaches a model as a decision a person made, so the model does not
// retry, and it tells the user they declined something they were never shown.
//
// The guard is called directly rather than through a client session, because
// the SDK client cannot produce this input: it validates elicitation content
// against the requested schema and refuses to send a mismatch, and it fulfills
// input requests itself rather than handing the state back to the caller. With
// a go-sdk client the case is unreachable. It is reachable from any client that
// does not validate, which is where it was observed, so the test speaks that
// client's part directly.
//
// Both properties are asserted: the action still does not proceed, and the
// reason is attributed to the user only when a user actually decided.
func TestConfirmAction_MalformedAnswerIsNotAUserDecision(t *testing.T) {
	tests := []struct {
		name              string
		content           map[string]any
		wantsUserDecision bool
	}{
		{
			name:              "an explicit refusal is a user decision",
			content:           map[string]any{"confirmed": false},
			wantsUserDecision: true,
		},
		{
			name:              "an answer to a different question is not",
			content:           map[string]any{"title": "some unrelated field"},
			wantsUserDecision: false,
		},
		{
			name:              "a non-boolean confirmation is not",
			content:           map[string]any{"confirmed": "yes"},
			wantsUserDecision: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &mcp.CallToolRequest{
				Session: &mcp.ServerSession{},
				Params: &mcp.CallToolParamsRaw{
					Name: "guarded",
					Meta: mcp.Meta{
						"io.modelcontextprotocol/protocolVersion": "2026-07-28",
						"io.modelcontextprotocol/clientCapabilities": map[string]any{
							"elicitation": map[string]any{"form": map[string]any{}},
						},
					},
					InputResponses: mcp.InputResponseMap{
						"confirm": &mcp.ElicitResult{Action: "accept", Content: tt.content},
					},
				},
			}

			result, guardErr := ConfirmDestructiveAction(context.Background(), req, ActionRoute{}, nil, testConfirmPrompt)
			if guardErr != nil {
				t.Fatalf("unexpected protocol error: %v", guardErr)
			}
			if result == nil {
				t.Fatal("the guard let the destructive action proceed")
			}

			var text string
			if len(result.Content) > 0 {
				if tc, isText := result.Content[0].(*mcp.TextContent); isText {
					text = tc.Text
				}
			}
			// A decision attributed to a person, however it is worded. The
			// failure this guards against is a client-side schema bug being
			// reported as something the user did.
			mentionsUser := strings.Contains(text, "user declined") ||
				strings.Contains(text, "canceled by user") ||
				strings.Contains(text, "cancelled by user")
			if mentionsUser != tt.wantsUserDecision {
				t.Errorf("result = %q; attributing this to the user = %v, want %v",
					text, mentionsUser, tt.wantsUserDecision)
			}
			if !result.IsError {
				t.Error("the result is not marked as an error, so a declared output schema goes unsatisfied")
			}
		})
	}
}

// TestConfirmDestructiveAction_ProtocolFaultsAreJSONRPCErrors pins which
// failures belong in a tool result and which do not.
//
// "Protocol errors (malformed JSON, invalid schema, internal server errors)
// SHOULD return a JSON-RPC error response with an appropriate error code and
// message."
//
// Three faults used to come back as successful JSON-RPC responses carrying an
// isError tool result: a requestState this server did not issue, one carrying a
// version it does not know, and an inputResponses value of the wrong type. None
// of the three is something the model wrote, so putting them in tool output
// invites it to fix a field its own client mangled — and a client that cannot
// see them as protocol errors has no reason to stop resending them.
//
// The distinction is the point, and it cuts the other way just as firmly: a
// user declining, a client that cannot prompt, a GitLab refusal are all tool
// outcomes and stay in the result, which is where MCP asks for them. Both sides
// are asserted here so a later change cannot quietly move the line.
func TestConfirmDestructiveAction_ProtocolFaultsAreJSONRPCErrors(t *testing.T) {
	mrtrMeta := mcp.Meta{
		"io.modelcontextprotocol/protocolVersion": "2026-07-28",
		"io.modelcontextprotocol/clientCapabilities": map[string]any{
			"elicitation": map[string]any{"form": map[string]any{}},
		},
	}

	tests := []struct {
		name         string
		params       *mcp.CallToolParamsRaw
		wantRPCError bool
	}{
		{
			name: "a requestState this server did not issue",
			params: &mcp.CallToolParamsRaw{
				Name: "guarded", Meta: mrtrMeta,
				RequestState: "not-json-at-all",
			},
			wantRPCError: true,
		},
		{
			name: "a requestState from a version this build does not know",
			params: &mcp.CallToolParamsRaw{
				Name: "guarded", Meta: mrtrMeta,
				RequestState: "v99.eyJ2Ijo5OX0.bWFj",
			},
			wantRPCError: true,
		},
		{
			name: "an inputResponse of the wrong type",
			params: &mcp.CallToolParamsRaw{
				Name: "guarded", Meta: mrtrMeta,
				InputResponses: mcp.InputResponseMap{
					// Every InputResponse that is not an ElicitResult is
					// deprecated (sampling and roots, SEP-2577), so a wrong
					// type can only be spelled with one. That is the case
					// under test: whatever arrives, it is not what was asked
					// for.
					"confirm": &mcp.ListRootsResult{}, //nolint:staticcheck // see above
				},
			},
			wantRPCError: true,
		},
		{
			name: "a user declining is a tool outcome, not a protocol fault",
			params: &mcp.CallToolParamsRaw{
				Name: "guarded", Meta: mrtrMeta,
				InputResponses: mcp.InputResponseMap{
					"confirm": &mcp.ElicitResult{Action: "decline"},
				},
			},
			wantRPCError: false,
		},
		{
			name: "a client that cannot elicit is a tool outcome",
			params: &mcp.CallToolParamsRaw{
				Name: "guarded",
				Meta: mcp.Meta{
					"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
					"io.modelcontextprotocol/clientCapabilities": map[string]any{},
				},
			},
			wantRPCError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &mcp.CallToolRequest{Session: &mcp.ServerSession{}, Params: tt.params}

			result, err := ConfirmDestructiveAction(context.Background(), req, ActionRoute{}, nil, testConfirmPrompt)

			if !tt.wantRPCError {
				if err != nil {
					t.Fatalf("a tool outcome was reported as a protocol error: %v", err)
				}
				if result == nil {
					t.Fatal("the destructive action was allowed to proceed")
				}
				return
			}

			if err == nil {
				t.Fatalf("a protocol fault was reported as a tool result: %+v", result)
			}
			if result != nil {
				t.Errorf("a protocol error also produced a tool result: %+v", result)
			}

			var rpcErr *jsonrpc.Error
			if !errors.As(err, &rpcErr) {
				t.Fatalf("the error carries no JSON-RPC code: %v", err)
			}
			if rpcErr.Code != jsonrpc.CodeInvalidParams {
				t.Errorf("code = %d, want %d (invalid params)", rpcErr.Code, jsonrpc.CodeInvalidParams)
			}
		})
	}
}

// forgedRequestState returns a tools/call request from a 2026-07-28 client that
// can prompt, carrying a requestState this server never issued: the input on
// which the confirmation guard fails as a protocol fault rather than as a tool
// outcome. The dispatchers are handed it directly, so what is measured is the
// dispatcher's answer to the guard rather than whatever an SDK session does
// with the state before a handler sees it.
func forgedRequestState(name string) *mcp.CallToolRequest {
	return &mcp.CallToolRequest{Session: &mcp.ServerSession{}, Params: &mcp.CallToolParamsRaw{
		Name: name,
		Meta: mcp.Meta{
			"io.modelcontextprotocol/protocolVersion": "2026-07-28",
			"io.modelcontextprotocol/clientCapabilities": map[string]any{
				"elicitation": map[string]any{"form": map[string]any{}},
			},
		},
		RequestState: "not-a-state-this-server-issued",
	}}
}

// TestIsYOLOMode_TheFlagOverridesTheInheritedAlias pins the precedence a review
// caught backwards: with AUTOPILOT=true inherited from the environment,
// --yolo-mode=false writes GITLAB_MCP_YOLO_MODE=false and that has to win.
// ORing the two variables meant the most specific instruction lost to an
// inherited one, and a destructive-action bypass that cannot be turned off is
// a safety setting in name only.
//
// Only the prefixed name is tried now. The bare spelling used to decide the
// same way, being the same setting under its previous name, and 3.1.0 stopped
// reading it: what the table above pins is that it no longer overrides
// anything, and what this pins is that the name which replaced it still does.
func TestIsYOLOMode_TheFlagOverridesTheInheritedAlias(t *testing.T) {
	const name = "GITLAB_MCP_YOLO_MODE"

	// Claim both spellings through t.Setenv so the cleanup restores them, then
	// remove them: a present-but-empty prefixed name is still the name that
	// decides, which is not the case under test.
	// sequential: two spellings cleared in turn to reach one starting state, not two cases
	for _, spelling := range []string{name, "YOLO_MODE"} {
		t.Setenv(spelling, "")
		if err := os.Unsetenv(spelling); err != nil {
			t.Fatalf("unsetting %s: %v", spelling, err)
		}
	}
	t.Setenv("AUTOPILOT", "true")
	t.Setenv(name, "false")

	if IsYOLOMode() {
		t.Errorf("%s=false lost to an inherited AUTOPILOT=true; the specific name must decide when set", name)
	}

	if err := os.Unsetenv(name); err != nil {
		t.Fatalf("unsetting %s: %v", name, err)
	}
	if !IsYOLOMode() {
		t.Errorf("with %s unset, the AUTOPILOT alias must still work", name)
	}
}

// TestDynamicConfirmationDescription_TheSwitchChoosesWhatTheMarkerSays pins
// the two texts of the x_confirmation marker the dynamic surface serves in
// gitlab_find_action's schemas and in gitlab://tools/{id} alike (issue 1166).
//
// With the switch off the model is sent to the user before it confirms; with
// it on the marker says the confirmation is skipped and that a confirm sent
// anyway is still accepted, since sending the model to a user nobody is
// watching would stall the unattended run the switch exists for. Each text
// is held to what it must say and to what only the other may say, so a swap
// of the two branches fails here as well as a lost phrase.
func TestDynamicConfirmationDescription_TheSwitchChoosesWhatTheMarkerSays(t *testing.T) {
	tests := []struct {
		name    string
		skipped bool
		want    []string
		deny    string
	}{
		{
			name:    "switch off asks for approval first",
			skipped: false,
			want:    []string{"Set top-level confirm=true on gitlab_execute_action after explicit user approval", "do not put confirm inside params"},
			deny:    "skips",
		},
		{
			name:    "switch on says the confirmation is skipped",
			skipped: true,
			want:    []string{"skips the confirmation of destructive actions", "gitlab_execute_action runs this one without confirm", "still accepts a top-level confirm=true", "do not put confirm inside params"},
			deny:    "approval",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DynamicConfirmationDescription(tt.skipped)
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("DynamicConfirmationDescription(%v) = %q, want it to contain %q", tt.skipped, got, want)
				}
			}
			if strings.Contains(got, tt.deny) {
				t.Errorf("DynamicConfirmationDescription(%v) = %q, must not contain %q", tt.skipped, got, tt.deny)
			}
		})
	}
}

// TestConfirmAction_ADismissedDialogIsNotARefusal covers the third outcome of a
// confirmation, distinct from both an accept and a decline.
//
// The model is meant to act differently on each: a decision to say no means
// stop and offer something else, while a dialog that was dismissed without an
// answer can reasonably be asked again later. Collapsing the two would either
// nag a user who already said no, or silently drop a request the user never
// actually answered — so the two results are asserted to differ in what they
// tell the model to do next.
func TestConfirmAction_ADismissedDialogIsNotARefusal(t *testing.T) {
	tests := []struct {
		name   string
		action string
		want   string
	}{
		{name: "dismissed without answering", action: "cancel", want: "you may ask again"},
		{name: "declined deliberately", action: "decline", want: "Do not retry"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ss := newConfirmSession(t, func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				return &mcp.ElicitResult{Action: tt.action}, nil
			})
			req := &mcp.CallToolRequest{Session: ss, Params: &mcp.CallToolParamsRaw{Name: "delete"}}

			got, guardErr := ConfirmAction(context.Background(), req, testDeletePrompt)

			if guardErr != nil {
				t.Fatalf("unexpected protocol error: %v", guardErr)
			}
			if got == nil {
				t.Fatal("ConfirmAction returned no result for an unanswered confirmation")
			}
			var text strings.Builder
			for _, content := range got.Content {
				if tc, ok := content.(*mcp.TextContent); ok {
					text.WriteString(tc.Text)
				}
			}
			if !strings.Contains(text.String(), tt.want) {
				t.Errorf("result = %q, want it to say %q", text.String(), tt.want)
			}
		})
	}
}
