// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command standin is the server the model evaluation's own tests start in
// place of the real one.
//
// The evaluation opens its sessions through the harness, which starts a
// binary, speaks MCP to it over the binary's pipes and checks that what it
// lists is what the server's own catalog assemblers say the configuration
// serves. Every step of that is about a process, so none of it can be
// exercised against a server in the test's own process; and building the real
// server for every offline run would cost a minute of linking to learn nothing
// about the evaluation. This program answers the same contract for the
// dynamic surface in a few dozen lines: it lists the two tools that surface
// registers whatever the catalog holds, and answers a call to either.
//
// A call of gitlab_execute_action naming the action standin.elicit asks the
// client one question first and answers with what the client said, which is
// how a test reaches the evaluation's scripted elicitation responder through
// a real session. Any other call is answered with a text block naming the
// tool and the action, and the same as structured content.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The two tools the dynamic surface registers. They are spelled here rather
// than imported, so this program stays a few dozen lines with no dependency on
// the server; a rename on the server's side fails the harness's own check of
// what a session serves, which is where a drift between the two shows.
const (
	findActionTool    = "gitlab_find_action"
	executeActionTool = "gitlab_execute_action"
)

// elicitAction is the action a test names to have the call ask the client a
// question before it answers.
const elicitAction = "standin.elicit"

// toolSchema is the input schema both tools publish: an object, as every
// adapter the evaluation drives requires, with the one property each reads.
func toolSchema(property string) map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{property: map[string]any{"type": "string"}},
	}
}

// arguments reads a call's arguments, which arrive as raw JSON.
func arguments(req *mcp.CallToolRequest) map[string]any {
	read := map[string]any{}
	if req.Params != nil && len(req.Params.Arguments) > 0 {
		_ = json.Unmarshal(req.Params.Arguments, &read)
	}
	return read
}

// answer is the result every call that asks nothing is given.
func answer(tool string, args map[string]any) *mcp.CallToolResult {
	text := fmt.Sprintf("%s answered %v", tool, args["action"])
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: text}},
		StructuredContent: map[string]any{"tool": tool, "action": args["action"]},
	}
}

// confirmRequest is the one input request the elicitation action asks for.
const confirmRequest = "confirm"

// execute answers gitlab_execute_action, asking the client first when the
// call names elicitAction.
//
// The question is asked the way the protocol the harness speaks requires
// (2026-07-28, multi round-trip requests): the first call is answered with
// the input request and nothing else, the client's SDK asks its elicitation
// handler and calls again carrying the answer, and the second call is
// answered with what the client said.
func execute(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := arguments(req)
	if args["action"] != elicitAction {
		return answer(executeActionTool, args), nil
	}
	if answered, ok := req.Params.InputResponses[confirmRequest].(*mcp.ElicitResult); ok {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "the client answered " + answered.Action}},
		}, nil
	}
	return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{confirmRequest: &mcp.ElicitParams{
		Message: "Proceed with the stand-in action?",
		RequestedSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"confirm": map[string]any{"type": "boolean"}},
			"required":   []string{"confirm"},
		},
	}}}, nil
}

func main() {
	server := mcp.NewServer(&mcp.Implementation{Name: "gitlab-mcp-server", Version: "standin"}, nil)
	server.AddTool(&mcp.Tool{
		Name: findActionTool, Description: "Find the action that does what you describe.", InputSchema: toolSchema("query"),
	}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return answer(findActionTool, arguments(req)), nil
	})
	server.AddTool(&mcp.Tool{
		Name: executeActionTool, Description: "Run one action by its canonical ID.", InputSchema: toolSchema("action"),
	}, execute)

	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatalf("standin: %v", err)
	}
}
