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
// What this holds is that answer on the real binary: each question goes out
// as an elicitation/create request, an accepted answer moves the flow to the
// next question rather than asking it again, the call is answered once the
// client stops answering, and no result carries input requests to a client of
// 2025-11-25.
package stdioe2e

import (
	"encoding/json"
	"testing"
	"time"
)

// declaredVersionCallID is the id of the guided flow's tools/call in this
// file's tests.
const declaredVersionCallID = 2

// TestElicitation_InitializeAskingForNewRevision_IsServedTheLegacyFlow holds
// the answer: initialize asking for 2026-07-28 is answered 2025-11-25, and a
// guided flow called on that session without any per-request protocol _meta
// sends its first question, the issue title, as an elicitation/create request
// of the server's own. The client cancels, and the call is answered with a
// result that carries neither a resultType nor input requests.
func TestElicitation_InitializeAskingForNewRevision_IsServedTheLegacyFlow(t *testing.T) {
	s := startNegotiatedDownFlow(t)

	request := awaitQuestion(t, s, "title")
	answerElicitation(t, s, request, map[string]any{"action": "cancel"})
	requireLegacyResult(t, awaitResponse(t, s, declaredVersionCallID))
	s.terminate(t, 10*time.Second)
}

// TestElicitation_InitializeAskingForNewRevision_CarriesAnswersToTheNextQuestion
// holds what the SDK's fulfillment of input requests must keep on a session
// negotiated down to 2025-11-25: the handler is run again with every answer
// the client accepted and the state the flow signed, so the title and the
// description, each accepted, are asked once, and the third request asks for
// the labels. A fulfillment that dropped either would ask the title again and
// leave the person unable to finish. The client cancels the third question,
// and the call is answered with a result of the legacy shape.
func TestElicitation_InitializeAskingForNewRevision_CarriesAnswersToTheNextQuestion(t *testing.T) {
	s := startNegotiatedDownFlow(t)

	title := awaitQuestion(t, s, "title")
	answerElicitation(t, s, title, map[string]any{"action": "accept", "content": map[string]any{"title": "Declared version"}})
	description := awaitQuestion(t, s, "description")
	answerElicitation(t, s, description, map[string]any{"action": "accept", "content": map[string]any{"description": "Asked once each"}})
	labels := awaitQuestion(t, s, "labels")
	answerElicitation(t, s, labels, map[string]any{"action": "cancel"})
	requireLegacyResult(t, awaitResponse(t, s, declaredVersionCallID))
	s.terminate(t, 10*time.Second)
}

// startNegotiatedDownFlow starts a meta session whose initialize asks for
// 2026-07-28, checks it was negotiated 2025-11-25, and calls the guided issue
// creation under declaredVersionCallID with no per-request protocol _meta.
func startNegotiatedDownFlow(t *testing.T) *session {
	t.Helper()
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
	s.send(t, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"gitlab_interactive_issue_create","arguments":{"project_id":"42"}}}`)
	return s
}

// awaitQuestion reads the next elicitation/create the server sends during the
// guided flow's call and fails unless its one field is property.
func awaitQuestion(t *testing.T, s *session, property string) map[string]any {
	t.Helper()
	request := awaitServerRequest(t, s, "elicitation/create", declaredVersionCallID)
	params, _ := request["params"].(map[string]any)
	if _, asked, _ := formOf(t, params); asked != property {
		t.Fatalf("the elicitation/create asks for %q, want %q: %v", asked, property, params)
	}
	return request
}

// answerElicitation sends result as the client's answer to request.
func answerElicitation(t *testing.T, s *session, request, result map[string]any) {
	t.Helper()
	answer, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": request["id"], "result": result})
	if err != nil {
		t.Fatalf("encoding the answer to the elicitation: %v", err)
	}
	s.send(t, string(answer))
}

// requireLegacyResult fails unless answer is a result of the shape 2025-11-25
// defines: no resultType and no inputRequests.
func requireLegacyResult(t *testing.T, answer map[string]any) {
	t.Helper()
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
}
