// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/elicitation"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
)

// IsYOLOMode returns true when destructive action confirmation should be
// skipped entirely. It reads GITLAB_MCP_YOLO_MODE (or its old spelling
// YOLO_MODE, warned about at startup like every other renamed setting) and
// falls back to AUTOPILOT, a convention other agent tooling sets. Any truthy
// value (1, true, yes — case-insensitive) enables the mode.
func IsYOLOMode() bool {
	// The specific name decides when it is set at all, and the alias is only
	// consulted when it is not. ORing the two meant an inherited AUTOPILOT=true
	// could not be overridden by --yolo-mode=false, and the most specific
	// instruction losing to an inherited one is precedence backwards.
	if value := config.Getenv("YOLO_MODE"); strings.TrimSpace(value) != "" {
		return isTruthy(value)
	}
	return isTruthy(os.Getenv("AUTOPILOT"))
}

// isTruthy returns true for common truthy string values.
func isTruthy(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

// DynamicConfirmationDescription is the text of the x_confirmation marker a
// destructive action's input schema carries on the dynamic surface, in the
// schema gitlab_find_action returns and in the one gitlab://tools/{id} serves,
// which find links every result to. Both readers take it from here, so the two
// cannot say different things.
//
// confirmationSkipped is the switch the dynamic execute gate reads
// ([IsYOLOMode], issue 1166), and it chooses the text: while the gate asks for
// confirm, the model is sent to the user for approval first, and once the
// switch skips the gate the marker says so, since an approval nobody gives
// would stall the unattended run the switch exists for.
func DynamicConfirmationDescription(confirmationSkipped bool) string {
	if confirmationSkipped {
		return "This server's configuration skips the confirmation of destructive actions, so gitlab_execute_action runs this one without confirm and still accepts a top-level confirm=true; do not put confirm inside params."
	}
	return "Set top-level confirm=true on gitlab_execute_action after explicit user approval; do not put confirm inside params."
}

// DestructiveEffect says what the call carrying params destroys beyond what
// the action's name says, and false when the name says all of it. It reads the
// arguments alone and sends nothing.
type DestructiveEffect func(params map[string]any) (i18n.Message, bool)

// WithDestructiveEffect returns a copy of route whose refusal of an
// unconfirmed call names what effect answers for it.
//
// It belongs on a destructive action whose handler asks a question of its own
// for some arguments, through [ConfirmGuardedCall]. The handler runs only
// after the general confirmation, and the confirm=true that answers that one
// answers the handler's question too, so where nobody can be asked, which is
// every call of the dynamic surface and every client that cannot elicit, the
// general refusal is the only thing a person is shown before they approve.
// effect is the handler's own question, so the two cannot say different
// things.
func (route ActionRoute) WithDestructiveEffect(effect DestructiveEffect) ActionRoute {
	route.DestructiveEffect = effect
	return route
}

// DestructiveEffectOf builds the [DestructiveEffect] of an action whose input
// is T. effect is handed the arguments as the handler would decode them, with
// aliases resolved and strings coerced, so a call is judged by what it would
// do and not by how it is spelled. Arguments the handler would refuse have no
// effect to name.
func DestructiveEffectOf[T any](effect func(input T) (i18n.Message, bool)) DestructiveEffect {
	return func(params map[string]any) (named i18n.Message, ok bool) {
		input, err := UnmarshalParams[T](params)
		if err != nil {
			return named, false
		}
		return effect(input)
	}
}

// DestructiveEffectSentence renders what route's [DestructiveEffect] answers
// for params as the sentence a refusal carries, in English because the model
// reads it, with the space that parts it from the sentence before. It is empty
// for a route that declares no effect and for a call that has none.
func (route ActionRoute) DestructiveEffectSentence(params map[string]any) string {
	if route.DestructiveEffect == nil {
		return ""
	}
	effect, ok := route.DestructiveEffect(params)
	if !ok {
		return ""
	}
	return " " + effect.English()
}

// ConfirmDestructiveAction checks whether a destructive action should proceed.
// route is the action's, read for what this call destroys beyond the action's
// name ([ActionRoute.WithDestructiveEffect]). The confirmation flow is:
//
//  1. GITLAB_MCP_YOLO_MODE / AUTOPILOT env var → skip confirmation entirely
//  2. Explicit "confirm": true in params → skip confirmation
//  3. MCP elicitation supported → ask user interactively
//  4. Elicitation unsupported and no confirm param → fail closed: return an
//     error result prompting the caller to re-send with confirm: true
//
// Returns nil, nil if the action should proceed. Returns a non-nil
// *mcp.CallToolResult if the action was canceled or requires explicit
// confirmation.
//
// The error return is for protocol faults rather than tool outcomes: a
// requestState this server did not issue, one carrying a version it does not
// know, or an inputResponses value of the wrong type. "Protocol errors
// (malformed JSON, invalid schema, internal server errors) SHOULD return a
// JSON-RPC error response with an appropriate error code and message", and none
// of those three is something the model wrote or can correct — putting them in
// a tool result asks it to fix a field its client mangled. Everything a caller
// can act on (declined, cancelled, a client that cannot prompt) stays in the
// result, which is where MCP wants tool-level failure.
//
// The prompt has two readers, so it arrives unrendered: a person is asked it
// in the request's language, and when the client cannot ask, the model reads
// it in English as the refusal's opening sentence, as it reads every other
// refusal. That refusal then names the call's destructive effect, when the
// route declares one: a person who is asked meets it in the handler's own
// question, and one who is not would otherwise never be told.
func ConfirmDestructiveAction(ctx context.Context, req *mcp.CallToolRequest, route ActionRoute, params map[string]any, prompt i18n.Message) (*mcp.CallToolResult, error) {
	tool := ""
	if req != nil {
		tool = req.Params.Name
	}

	if IsYOLOMode() {
		slog.DebugContext(ctx, "destructive action auto-confirmed (YOLO mode)", "tool", tool)
		return nil, nil //nolint:nilnil // no result and no error is the "proceed" answer; see the doc comment
	}

	if hasExplicitConfirm(params) {
		slog.DebugContext(ctx, "destructive action confirmed via explicit param", "tool", tool)
		return nil, nil //nolint:nilnil // no result and no error is the "proceed" answer; see the doc comment
	}

	// Fail closed when the client cannot prompt: without this, every client
	// that does not support elicitation (most non-interactive agents) would
	// execute destructive actions silently, while the dynamic surface's own
	// guard requires confirm=true. Mirrors that guard's contract.
	flow, err := elicitation.FlowFromRequest(ctx, req)
	if err != nil {
		slog.WarnContext(ctx, "destructive confirmation state invalid", "tool", tool, "error", err)
		return nil, InvalidParams(err)
	}
	if !flow.IsSupported() {
		slog.WarnContext(ctx, "blocked destructive action without explicit confirmation", "tool", tool)
		return ErrorResult(prompt.English() +
			route.DestructiveEffectSentence(params) +
			" The connected client cannot prompt for confirmation." +
			" Re-send with confirm=true only after the user explicitly approves this operation."), nil
	}

	return ConfirmAction(ctx, req, prompt)
}

// hasExplicitConfirm checks whether params contains "confirm": true.
func hasExplicitConfirm(params map[string]any) bool {
	if params == nil {
		return false
	}
	v, ok := params["confirm"]
	if !ok {
		return false
	}
	switch c := v.(type) {
	case bool:
		return c
	case string:
		return isTruthy(c)
	default:
		return false
	}
}

// ConfirmAction uses MCP elicitation to ask the user for confirmation before
// a destructive action. Returns nil if the user confirmed or elicitation is
// unsupported (fallback: action proceeds — destructive callers must go
// through [ConfirmDestructiveAction], which fails closed in that case).
// Returns an error tool result if the user declined or canceled. On sessions negotiated at protocol
// >= 2026-07-28 the confirmation travels as a multi round-trip input request
// (SEP-2322): the first pass returns an input-required result and the client
// retries the call with the user's answer attached. The person is asked the
// prompt in the request's language.
func ConfirmAction(ctx context.Context, req *mcp.CallToolRequest, prompt i18n.Message) (*mcp.CallToolResult, error) {
	tool := ""
	if req != nil {
		tool = req.Params.Name
	}

	flow, err := elicitation.FlowFromRequest(ctx, req)
	if err != nil {
		slog.WarnContext(ctx, "destructive confirmation state invalid", "tool", tool, "error", err)
		return nil, InvalidParams(err)
	}
	if !flow.IsSupported() {
		return nil, nil //nolint:nilnil // no result and no error is the "proceed" answer; see the doc comment
	}
	confirmed, err := flow.Confirm(ctx, elicitation.ConfirmExchangeID, prompt.Text(ctx))
	if errors.Is(err, elicitation.ErrInputPending) {
		slog.DebugContext(ctx, "destructive confirmation pending client input", "tool", tool)
		return flow.InputRequiredResult(), nil
	}
	if errors.Is(err, elicitation.ErrDeclined) {
		slog.InfoContext(ctx, "destructive action declined by user", "tool", tool)
		// Distinct from a dismissal, because the model should act differently:
		// a decision to say no means stop and offer something else, where a
		// dialog that was dismissed can reasonably be asked again later.
		return CancelledResult("The user declined this operation. Do not retry it; ask what they would like instead."), nil
	}
	if errors.Is(err, elicitation.ErrCancelled) {
		slog.InfoContext(ctx, "destructive confirmation dismissed", "tool", tool)
		return CancelledResult("The confirmation was dismissed without an answer. Nothing was changed; you may ask again if the user still wants this."), nil
	}
	// Written as ifs rather than a tagless switch so the mutation gate can see
	// this condition: a case expression carries no statement counter.
	if err != nil {
		// Fail closed: a destructive action must never proceed on a
		// malformed or failed confirmation exchange.
		slog.WarnContext(ctx, "destructive confirmation failed", "tool", tool, "error", err)
		return elicitation.ConfirmFailedResult(err), nil
	}
	if !confirmed {
		slog.InfoContext(ctx, "destructive action denied by user", "tool", tool)
		return CancelledResult("Operation canceled by user."), nil
	}
	slog.DebugContext(ctx, "destructive action confirmed by user", "tool", tool)
	return nil, nil //nolint:nilnil // no result and no error is the "proceed" answer; see the doc comment
}

// CancelledResult returns an error tool result indicating the user canceled.
//
// The operation was declined, so it produced none of the output its schema
// describes. A tool that declares an outputSchema MUST return structured
// results conforming to it, and a cancellation conforms to nothing, so this
// is reported as an error result rather than as a success carrying only
// prose, in the envelope every refusal travels in.
func CancelledResult(message string) *mcp.CallToolResult {
	return ErrorResultAnnotated(message, ContentMutate)
}

// InputRequiredResultFromError extracts the input-required tool result from a
// handler error produced by [elicitation.Flow.PendingError]. Surface
// dispatchers call this before logging so a pending multi round-trip exchange
// is returned to the client instead of being reported as a handler failure.
func InputRequiredResultFromError(err error) (*mcp.CallToolResult, bool) {
	if inputErr, ok := errors.AsType[*elicitation.InputRequiredError](err); ok {
		return inputErr.Result(), true
	}
	return nil, false
}

// ExplicitConfirmFromRequest reports whether the caller set the reserved
// confirm key on this tool call.
//
// The key never reaches a typed action input: [stripReservedKeys] removes it
// before strict unmarshalling so it cannot trip the unknown-field rejection. A
// handler that needs to know whether the caller confirmed — because its
// destructiveness depends on runtime state and cannot be declared on the route
// — must therefore read it from the raw arguments, which this does for both
// call shapes: flat on individual tools, and nested under params on the
// dispatcher surfaces.
func ExplicitConfirmFromRequest(req *mcp.CallToolRequest) bool {
	if req == nil || req.Params == nil || len(req.Params.Arguments) == 0 {
		return false
	}
	var arguments map[string]any
	if err := json.Unmarshal(req.Params.Arguments, &arguments); err != nil {
		return false
	}
	if hasExplicitConfirm(arguments) {
		return true
	}
	nested, ok := arguments["params"].(map[string]any)
	return ok && hasExplicitConfirm(nested)
}
