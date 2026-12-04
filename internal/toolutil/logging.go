// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/mcpotel"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/telemetry"
)

// wasCancelled reports whether a tool call ended because its caller went away
// rather than because anything went wrong.
//
// A client canceling a request, or a deadline it set expiring, is the protocol
// working: "Implementations SHOULD log cancellation reasons for debugging", and
// logging them at ERROR says the opposite of what happened. It also fills an
// operator's error dashboard with entries nobody can act on — a long list on
// stdio, where canceling a slow call is ordinary.
//
// The reason a client sent with the cancellation is not logged. Up to go-sdk
// v1.8.0 it could not be, since the SDK discarded it; since v1.9.0 it is the
// cause of the handler's context ("request cancelled by the peer: <reason>"),
// but it is free text the client chose, and nothing it says changes what an
// operator does about the call, so what is recorded is the outcome and how
// long it took.
func wasCancelled(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// Reasons a call was declined before its handler ran, recorded as the reason
// attribute of [LogToolRefusal].
//
// They are a closed set on purpose: an operator computing a refusal rate needs
// to group by something, and free text does not group.
const (
	RefusalSafeMode          = "safe_mode"
	RefusalNeedsConfirmation = "needs_confirmation"
	RefusalInvalidParams     = "invalid_params"
	RefusalUnknownAction     = "unknown_action"
	RefusalRateLimited       = "rate_limited"
	// RefusalFineGrained is an action a fine-grained personal access token
	// may not run (issue 952), declined before anything of it ran.
	RefusalFineGrained = "fine_grained"
)

// LogToolCallAll logs a tool call to stderr (slog). It is the standard logging
// function for all tool handlers. When the request contains authenticated user
// identity (any mode), it includes the user in the log output for audit trail
// purposes.
//
// result is what the handler returned, taken so the record can say whether the
// call actually succeeded. A handler that reports failure in its result rather
// than as a Go error, which [NotFoundResult] does in every get handler that uses it, used
// to be logged as "tool call completed" with nothing distinguishing it from a
// call that worked. An operator could not compute an error rate from this stream,
// because the stream did not contain one.
func LogToolCallAll(ctx context.Context, req *mcp.CallToolRequest, tool string, start time.Time, result any, err error) {
	user := ResolveIdentity(ctx, req)
	if user.IsAuthenticated() {
		logToolCallWithUser(ctx, tool, start, resultIsError(result), err, user)
		return
	}
	logToolCall(ctx, tool, start, resultIsError(result), err)
}

// LogToolRefusal records a call the server declined to run.
//
// These paths returned an error result to the model and wrote nothing at all:
// safe-mode previews, unknown actions, missing parameters and unconfirmed
// destructive actions each returned before reaching [LogToolCallAll]. They are
// refusals rather than failures, so they are INFO, and they are exactly the
// events an operator most wants to count: a deployment refusing every third
// call because its clients have not learned the parameter shape looks identical
// to a healthy one from the logs.
//
// It is the second half of the observability item ADR-0011 already accepted:
// "add observability for find query, selected action, validation failure,
// policy block, and destructive confirmation events". Only the destructive one
// was delivered.
func LogToolRefusal(ctx context.Context, req *mcp.CallToolRequest, tool, reason string) {
	// The span too, and from here rather than from the middleware. A refusal
	// travels as an error result, which is a successful response carrying a
	// failure for the model, so from outside the handler it is
	// indistinguishable from a call that ran and failed. Without this, a
	// deployment refusing every third request looks exactly like one whose
	// GitLab is erroring.
	mcpotel.RecordRefusal(ctx, reason)

	user := ResolveIdentity(ctx, req)
	if user.IsAuthenticated() {
		slog.InfoContext(ctx, "tool call refused",
			append([]any{"tool", tool, "reason", reason}, identityAttrs(user)...)...)
		return
	}
	slog.InfoContext(ctx, "tool call refused", "tool", tool, "reason", reason)
}

// identityAttrs are the log fields naming who made a call.
//
// The instance is included only when the caller knows one, which every HTTP
// request does: the gate and the OAuth verifier each record the instance the
// request selected. stdio resolves its one identity against its one instance
// and records none, so the field would be a constant repeated on every line
// rather than something to group by. See [UserIdentity.Instance].
//
// The field names are the telemetry package's, because the exported copy of
// the line is rewritten by the identity policy, which finds them by name.
func identityAttrs(user UserIdentity) []any {
	attrs := []any{telemetry.LogFieldUser, user.Username, telemetry.LogFieldUserID, user.UserID}
	if user.Instance != "" {
		attrs = append(attrs, telemetry.LogFieldInstance, user.Instance)
	}
	return attrs
}

// resultIsError reports whether a handler's return value is an error result.
//
// The dispatchers log before formatting, so what they hold is the raw value.
// When a handler has already built a [mcp.CallToolResult], which is how
// [NotFoundResult] reports a 404 without raising a Go error, the flag is right
// there on it.
func resultIsError(result any) bool {
	callResult, ok := result.(*mcp.CallToolResult)
	return ok && callResult != nil && callResult.IsError
}

// logToolCall writes the anonymous form of the record: the tool name, the
// elapsed duration, and how the call ended.
//
// It replaced an exported LogToolCall of the same shape without the isError
// argument. Nothing outside this package called it, and leaving both would have
// left one that could not say whether the call actually succeeded.
func logToolCall(ctx context.Context, tool string, start time.Time, isError bool, err error) {
	duration := time.Since(start)
	if wasCancelled(err) {
		slog.InfoContext(ctx, "tool call canceled", "tool", tool, "duration", duration, "cause", err)
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "tool call failed", "tool", tool, "duration", duration, "error", err)
		return
	}
	slog.InfoContext(ctx, "tool call completed", "tool", tool, "duration", duration, "is_error", isError)
}

// logToolCallWithUser logs a tool call including the authenticated user identity.
func logToolCallWithUser(ctx context.Context, tool string, start time.Time, isError bool, err error, user UserIdentity) {
	args := append([]any{"tool", tool, "duration", time.Since(start)}, identityAttrs(user)...)
	if wasCancelled(err) {
		slog.InfoContext(ctx, "tool call canceled", append(args, "cause", err)...)
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "tool call failed", append(args, "error", err)...)
		return
	}
	slog.InfoContext(ctx, "tool call completed", append(args, "is_error", isError)...)
}
