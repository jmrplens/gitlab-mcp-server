// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// SafeModePreview is the structured response returned when a mutating
// operation is intercepted by Safe Mode. It aliases
// [toolutil.SafeModePreview] so individual tool wrapping and the per-action
// interception used by dispatcher surfaces return the identical payload.
type SafeModePreview = toolutil.SafeModePreview

// WrapMutatingToolsForSafeMode lists all registered tools via an
// ephemeral in-memory session and replaces mutating tool handlers
// (ReadOnlyHint == false) with a handler that returns a
// [SafeModePreview] instead of executing. Returns the number of tools
// wrapped. If listing tools fails, logs the error and returns 0.
func WrapMutatingToolsForSafeMode(ctx context.Context, server *mcp.Server) int {
	return WrapMutatingToolsForSafeModeExcept(ctx, server, nil, nil)
}

// WrapMutatingToolsForSafeModeExcept wraps mutating tools as
// [WrapMutatingToolsForSafeMode] does, skipping the named tools.
//
// Dispatcher surfaces exempt their catalog-backed tools because those already
// preview per action; wrapping them would block the reads they also serve. Any
// tool registered outside the catalog — the interactive gitlab_interactive_*
// utilities, for instance — must still be wrapped here, or safe mode would let
// it execute for real.
//
// routes maps a tool name to the route of the action it runs
// ([SafeModeRoutes]): the preview redacts the secret fields of its input type,
// and a value outside an enum its served schema drops is refused rather than
// previewed ([toolutil.UnservableEnumRefusal]), since the handler that holds
// the enum guard is the one this wrapper replaces. A tool it does not name is
// echoed as the client sent it.
func WrapMutatingToolsForSafeModeExcept(ctx context.Context, server *mcp.Server, exempt map[string]struct{}, routes map[string]toolutil.ActionRoute) int {
	tools, err := toolutil.ListRegisteredTools(ctx, server, "safemode-filter")
	if err != nil {
		slog.ErrorContext(ctx, "WrapMutatingToolsForSafeMode: list registered tools failed", "error", err)
		return 0
	}

	var wrapped int
	for _, t := range tools {
		if t.Annotations != nil && t.Annotations.ReadOnlyHint {
			continue
		}
		if _, skip := exempt[t.Name]; skip {
			continue
		}
		toolCopy := *t
		server.AddTool(&toolCopy, safeModeHandler(toolCopy.Name, routes[toolCopy.Name]))
		wrapped++
	}
	return wrapped
}

// SafeModeRoutes maps every tool [WrapMutatingToolsForSafeModeExcept] can
// wrap on surface to the route of the action it runs: on the individual
// surface each tool name to the action registration bound it to, the first in
// [individualRegistrationOrder] as [IndividualActionCalls] reads it, and on
// every surface the standalone utilities registered beside the catalog by
// their tool names. The dispatcher tools of the meta and dynamic surfaces are
// not wrapped, since their catalogs preview per action, and are not mapped.
func SafeModeRoutes(surface string, catalog *actioncatalog.Catalog) map[string]toolutil.ActionRoute {
	routes := map[string]toolutil.ActionRoute{}
	if surface == config.ToolSurfaceIndividual && catalog != nil {
		for _, action := range individualRegistrationOrder(catalog) {
			name := strings.TrimSpace(action.IndividualTool.Name)
			if _, bound := routes[name]; name == "" || bound {
				continue
			}
			routes[name] = action.Route
		}
	}
	for _, spec := range standaloneSpecs() {
		routes[strings.TrimSpace(spec.Name)] = spec.Route
	}
	return routes
}

// safeModeArguments decodes a wrapped call's arguments as the object of
// params they carry, the object itself or a JSON string holding it, as some
// clients send it, and returns nil for any other body.
func safeModeArguments(arguments json.RawMessage) map[string]any {
	var params map[string]any
	if json.Unmarshal(arguments, &params) == nil {
		return params
	}
	var wrapped string
	if json.Unmarshal(arguments, &wrapped) == nil {
		_ = json.Unmarshal([]byte(wrapped), &params) // a string that holds no object leaves params nil
	}
	return params
}

// safeModeHandler returns an [mcp.ToolHandler] that builds a
// [SafeModePreview] from the request and returns it as the preview card
// [toolutil.FormatSafeModePreviewMarkdown] writes, without executing the real
// operation.
//
// The result carries IsError. The tool did not run, so it produced none of the
// output its schema describes, and the specification is unconditional about
// what a declared schema obliges: "If an output schema is provided: Servers
// MUST provide structured results that conform to this schema." The tool copy
// keeps its OutputSchema, so a plain success here would be a schema-carrying
// result with nothing structured in it, across every mutating tool at once,
// 561 of the 1065 registered on the individual surface at Ultimate. Populating
// StructuredContent instead is not open to us: the individual schemas are
// additionalProperties:false with required lists, and a preview satisfies none
// of them.
//
// IsError is also the honest reading. Safe mode intercepts a call rather than
// serving it, which is what the flag means, and the dynamic surface already
// answers its destructive guard the same way.
//
// route is the route of the action the tool runs, the zero route for a tool
// no catalog describes. Every field its input type declares secret is echoed
// as [toolutil.RedactedSecretValue] ([toolutil.RedactSecretArguments]): the
// card is a tool result, read by the model and kept in the client's
// transcript, and before issue 2000 it carried the token or password of a
// blocked call verbatim. A value outside an enum its served schema drops is
// refused first, as every dispatcher refuses it before a preview, because the
// handler whose guard would refuse it is the one a wrapped tool no longer
// runs (issue 1508).
func safeModeHandler(toolName string, route toolutil.ActionRoute) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if refused := toolutil.UnservableEnumRefusal(toolName, route, safeModeArguments(req.Params.Arguments)); refused != nil {
			toolutil.LogToolRefusal(ctx, req, toolName, toolutil.RefusalInvalidParams)
			return refused, nil
		}
		// Recorded as a refusal, as the dispatcher surfaces record theirs
		// ([toolutil.SafeModeActionFunc]): without it an intercepted call on
		// this surface reached the span, the metric and the log as an ordinary
		// failing call, and a deployment in safe mode could not count what it
		// intercepted.
		toolutil.LogToolRefusal(ctx, req, toolName, toolutil.RefusalSafeMode)
		// The arguments arrive as the client sent them, and the card echoes
		// them in a fence; a body that is not JSON is refused rather than
		// echoed, since the preview exists to be reviewed as the call it
		// would have made.
		if !json.Valid(req.Params.Arguments) {
			return toolutil.ErrorResult("safe mode: failed to marshal preview"), nil
		}
		return toolutil.SafeModePreviewResult(SafeModePreview{
			Status: "blocked",
			Mode:   "safe",
			Tool:   toolName,
			Params: toolutil.RedactSecretArguments(route.InputType, req.Params.Arguments),
			Hint:   toolutil.SafeModeHint,
		}), nil
	}
}

// RemoveNonReadOnlyTools removes every registered tool that does not advertise
// ReadOnlyHint, implementing read-only mode for surfaces whose tools map one to
// one onto actions. Returns the number of tools removed.
//
// Dispatcher surfaces (meta-tools, the dynamic execute tool) must not rely on
// this: one of their tools covers many actions, so read-only filtering happens
// in the catalog instead — see [actioncatalog.Catalog.FilterReadOnlyActions].
func RemoveNonReadOnlyTools(ctx context.Context, server *mcp.Server) int {
	registered, err := toolutil.ListRegisteredTools(ctx, server, "readonly-filter")
	if err != nil {
		slog.ErrorContext(ctx, "RemoveNonReadOnlyTools: list registered tools failed", "error", err)
		return 0
	}
	var toRemove []string
	for _, tool := range registered {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			toRemove = append(toRemove, tool.Name)
		}
	}
	// Called unconditionally: RemoveTools decides per name, so an empty list
	// removes nothing and notifies nobody. A guard in front of it could only
	// ever skip taking the server's lock, which no client can observe.
	server.RemoveTools(toRemove...)
	return len(toRemove)
}
