// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

// elicitation_declared_version_test.go holds which protocol revision decides
// how a guided flow asks its questions on stdio, when the revision a client
// asked for in initialize and the one it was negotiated differ (issue 1319).
//
// A client that sends initialize asking for 2026-07-28 is negotiated down to
// 2025-11-25, since 2026-07-28 deprecates initialize. Up to go-sdk v1.8.0 the
// SDK chose the multi round-trip shape by the version the client asked for,
// the go-sdk defect https://github.com/modelcontextprotocol/go-sdk/issues/1258,
// so such a session was answered resultType input_required with its
// inputRequests, though its protocol carries elicitation as a server-initiated
// elicitation/create request. go-sdk v1.9.0 carries the fix,
// https://github.com/modelcontextprotocol/go-sdk/pull/1266: the SDK chooses by
// the negotiated version, and when a handler that read the declared one
// answers with input requests on a session negotiated below 2026-07-28, the
// SDK sends each as an elicitation/create of its own and runs the handler
// again with the answers. internal/elicitation.FlowFromRequest still reads
// the declared version, which is all the SDK exposes per request, and the
// client is served the legacy flow either way.
//
// What this holds is that answer on the real binary: the first question goes
// out as an elicitation/create request, the call is answered once the client
// answers it, and no result carries input requests to a client of 2025-11-25.
package stdioe2e

import (
	"encoding/json"
	"testing"
	"time"
)

// TestElicitation_InitializeAskingForNewRevision_IsServedTheLegacyFlow holds
// the answer: initialize asking for 2026-07-28 is answered 2025-11-25, and a
// guided flow called on that session without any per-request protocol _meta
// sends its first question, the issue title, as an elicitation/create request
// of the server's own. The client cancels, and the call is answered with a
// result that carries neither a resultType nor input requests.
func TestElicitation_InitializeAskingForNewRevision_IsServedTheLegacyFlow(t *testing.T) {
	env := baseEnv(startFakeGitLab(t).URL)
	env["GITLAB_MCP_TOOL_SURFACE"] = "meta"
	s := startSession(t, env)

	initialized := s.call(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28",`+
		`"capabilities":{"elicitation":{"form":{}}},"clientInfo":{"name":"stdio-e2e","version":"1"}}}`)
	result, _ := initialized["result"].(map[string]any)
	if negotiated := result["protocolVersion"]; negotiated != earlierRevision {
		t.Fatalf("initialize asking for 2026-07-28 negotiated %v, want %s: the SDK's negotiation changed, and with it the premise of this test, "+
			"that such a client is negotiated down while the version it asked for is still what a request reports.",
			negotiated, earlierRevision)
	}
	s.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)

	const callID = 2
	s.send(t, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"gitlab_interactive_issue_create","arguments":{"project_id":"42"}}}`)
	request := awaitServerRequest(t, s, "elicitation/create", callID)
	params, _ := request["params"].(map[string]any)
	if _, property, _ := formOf(t, params); property != "title" {
		t.Errorf("the first elicitation/create asks for %q, want the issue title: %v", property, params)
	}

	cancelled, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": request["id"], "result": map[string]any{"action": "cancel"}})
	if err != nil {
		t.Fatalf("encoding the answer to the elicitation: %v", err)
	}
	s.send(t, string(cancelled))
	answer := awaitResponse(t, s, callID)
	called, isResult := answer["result"].(map[string]any)
	if !isResult {
		t.Fatalf("the cancelled flow was answered %v, want a result", answer)
	}
	if resultType, labeled := called["resultType"]; labeled {
		t.Errorf("the 2025-11-25 session's result carries resultType %v, which that revision does not define: %v", resultType, called)
	}
	if inputs, asks := called["inputRequests"]; asks {
		t.Errorf("the 2025-11-25 session's result carries inputRequests %v, which its client cannot answer: %v", inputs, called)
	}
	s.terminate(t, 10*time.Second)
}
