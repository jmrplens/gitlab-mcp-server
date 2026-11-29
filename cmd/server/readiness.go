// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// readiness.go answers the handshake before the tool catalog exists.
//
// A stdio client writes initialize the instant it has spawned the process.
// There is no socket to connect to and no other event it could wait for, so
// "the process exists" is the only readiness signal the binding gives it. This
// server used to build its whole catalog before it began reading stdin, which
// took 1.8 seconds where the defect was reported and 2.2 to 5.4 seconds where
// it was reproduced, depending on the tool surface. A client that gives up at
// 1.7 seconds and writes initialize again puts two messages in the pipe; when
// the server finally reads, it answers the first and refuses the second with
// `duplicate "initialize" received`, which is correct and fatal. The retry meant
// to recover the connection is what kills it.
//
// The defect is answering the handshake late, not the seconds themselves.
// Making startup faster only moves the threshold: a slower machine, a colder
// page cache or a larger catalog puts it back. So the handshake is answered
// from a connected transport within milliseconds, and everything that needs the
// catalog waits here until registration has finished.
//
// Waiting, not answering early. A client that receives an empty tools/list and
// does not act on notifications/tools/list_changed concludes the server has no
// tools, which is a worse failure than a short wait and far harder to diagnose.

package main

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/mcpotel"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// readinessGate holds back every method that needs the tool catalog until
// registration reports it is there.
type readinessGate struct {
	// ready is closed once, by markReady or markFailed, when registration has
	// finished one way or the other.
	ready chan struct{}
	// failure holds the error when registration ended without a catalog. It is
	// written before ready is closed, so a reader that has observed the close
	// observes the error too.
	failure atomic.Pointer[error]
	// lifetime is the server's own context. A waiter released by it is
	// released because the server is going away, not because it is ready.
	lifetime <-chan struct{}
	openOnce sync.Once
	// refusal, once set, is what every catalog method is answered with from
	// then on ([readinessGate.markRefused]): the process's token is one GitLab
	// accepts below the admission minimum, so there is nothing to serve it.
	refusal atomic.Pointer[jsonrpc.Error]
	// swap serializes a surface-dependent request against an in-place
	// re-registration of the tool surface ([serverShell.reregister], register
	// row AUT-010). A swap-guarded method takes it for reading around the
	// handler; [readinessGate.beginSwap] takes it for writing across the whole
	// rebuild. The two are mutually exclusive, so a stdio tier re-registration
	// cannot run while a tools/call is resolving a handler or a tools/list is
	// reading the surface, and neither can run while the rebuild has the surface
	// half-replaced (issue 1822).
	swap sync.RWMutex
}

// newReadinessGate builds a closed gate bound to the server's lifetime.
//
// The lifetime is the same context [createServer] takes, which bounds the
// server rather than any one request. It has to be in the wait because on stdio
// it is the ONLY thing that ends a parked request other than the client: the
// SDK wraps a stdio connection's context in jsonrpc2.notDone, so a request
// context there is never cancelled by shutdown, and mcp.Server.Run waits for
// in-flight requests after it closes the session. A gate watching only the
// request context would hold the process open through its own shutdown.
func newReadinessGate(lifetime context.Context) *readinessGate {
	return &readinessGate{ready: make(chan struct{}), lifetime: lifetime.Done()}
}

// markReady opens the gate and releases every waiter. Idempotent, because both
// the stdio startup path and [createServer] end by calling it and neither
// should have to know whether the other already did.
func (g *readinessGate) markReady() {
	g.openOnce.Do(func() { close(g.ready) })
}

// markFailed releases every waiter with an error instead of a catalog.
//
// Under stdio the process is leaving when registration fails, so nobody waits
// long enough to care. Under HTTP the server is one pooled entry among many and
// the process stays up, so a failure has to reach the requests parked behind
// it: holding them until their own deadline would report a timeout for
// something that already has a cause, and opening the gate as if all were well
// would answer an empty catalog, which is the one outcome this gate exists to
// prevent.
func (g *readinessGate) markFailed(cause error) {
	g.openOnce.Do(func() {
		g.failure.Store(&cause)
		close(g.ready)
	})
}

// markRefused makes every catalog method answer refusal from now on, and opens
// the gate, so a request parked in it is released into that answer rather than
// left waiting for a catalog that will not come. Stdio calls it when the
// process's token is below the admission minimum, at the start or when a later
// read first learns its scopes (issue 952); the handshake, ping and
// notifications are answered as before, so a client is told why on its first
// request rather than seeing a process that died.
func (g *readinessGate) markRefused(refusal *jsonrpc.Error) {
	g.refusal.Store(refusal)
	g.markReady()
}

// refusedMethods are the methods [readinessGate.markRefused] refuses: the
// ones that answer about the catalog, every one the tenant register lets an
// in-band refusal answer. Anything else that waits at the gate is served.
var refusedMethods = []string{
	"tools/list", "tools/call",
	"resources/list", "resources/templates/list", "resources/read", "resources/subscribe",
	"prompts/list", "prompts/get",
	"completion/complete", "subscriptions/listen",
}

// swapGuardedMethods are the methods a tool-surface re-registration must appear
// atomic to: those whose answer depends on the tool surface and that complete in
// bounded time. A tools/call must not resolve a handler, and a tools/list or a
// resource read of the gitlab://tools manifest must not read a surface, that the
// rebuild has half-replaced; the read-lock they take holds the write-lock
// [readinessGate.beginSwap] takes until no such request is in flight.
//
// subscriptions/listen is deliberately absent, although it is a catalog method:
// it carries list-changed notifications for the lifetime of an open stream, so
// guarding it would hold a re-registration back for as long as a client listened,
// and it reads no tool schema the rebuild could corrupt. resources/subscribe is
// absent for the same reason it is not surface-dependent here: the subscription
// index is tier-independent and not rebuilt by a tier move.
var swapGuardedMethods = map[string]struct{}{
	"tools/list":               {},
	"tools/call":               {},
	"resources/list":           {},
	"resources/templates/list": {},
	"resources/read":           {},
	"prompts/list":             {},
	"prompts/get":              {},
	"completion/complete":      {},
}

// swapGuarded reports whether method must appear atomic to a surface
// re-registration.
func swapGuarded(method string) bool {
	_, ok := swapGuardedMethods[method]
	return ok
}

// beginSwap holds every swap-guarded catalog method back until the returned
// function is called, after waiting for the ones already in flight to finish. It
// lets an in-place tool-surface re-registration ([serverShell.reregister])
// rebuild the surface without a tools/call resolving a handler, or a tools/list
// or manifest read observing a surface, that the rebuild has half-replaced
// (register row AUT-010, issue 1822).
//
// The server's own inspection listings during the rebuild are not held: they
// travel connections [withReadinessGate] never marked, so the middleware passes
// them through without taking the read-lock, and the write-lock this holds would
// otherwise deadlock the rebuild against its own listings.
func (g *readinessGate) beginSwap() func() {
	g.swap.Lock()
	return g.swap.Unlock
}

// stdioBelowMinimumMessage is the whole answer a stdio process gives every
// catalog method when its token is one GitLab accepted below the admission
// minimum (register row ADM-001). It names the two scopes and the way out, a
// new token, because a token's scopes cannot be changed after it is created,
// and the restart, because the process reads its token once. It is one literal
// rather than a concatenation, for the reason [doorPermissionAdvice] gives.
const stdioBelowMinimumMessage = "GitLab accepted the token this server was started with, which carries neither the read_api nor the api scope this server needs at least, so it serves nothing with it. A token's scopes cannot be changed after it is created: create one with read_api, or with api to write as well, and restart the server with it as GITLAB_TOKEN."

// stdioBelowMinimumRefusal is the in-band refusal [refuseStdioBelowMinimum]
// installs: -40300, the code the HTTP doors give the same verdict, since stdio
// has no status to carry it.
func stdioBelowMinimumRefusal() *jsonrpc.Error {
	return &jsonrpc.Error{Code: errCodeForbidden, Message: stdioBelowMinimumMessage}
}

// refuseStdioBelowMinimum says once, at ERROR, that the process's token is
// below the admission minimum and nothing will be served until it is replaced,
// naming its scopes and never the token, and makes the gate refuse every
// catalog method from then on.
func refuseStdioBelowMinimum(ctx context.Context, gate *readinessGate, scopes []string) {
	slog.ErrorContext(ctx, "the token carries neither read_api nor api; every catalog request is refused until the server is restarted with one that does",
		"scopes", scopes)
	gate.markRefused(stdioBelowMinimumRefusal())
}

// stdioBelowMinimumRefuser is what a stdio start hands its re-read rounds
// ([refreshStdioAuthority]) to call when a round first learns the process's
// token is below the admission minimum: [refuseStdioBelowMinimum], bound to the
// process's context and gate.
func stdioBelowMinimumRefuser(ctx context.Context, gate *readinessGate) func(scopes []string) {
	return func(scopes []string) { refuseStdioBelowMinimum(ctx, gate, scopes) }
}

// failed reports the registration error, if registration failed.
func (g *readinessGate) failed() error {
	if p := g.failure.Load(); p != nil {
		return *p
	}
	return nil
}

// isReady reports whether the catalog is in place. A gate that failed is not
// ready, so the middleware routes the request into await, which reports why.
func (g *readinessGate) isReady() bool {
	if g.failed() != nil {
		return false
	}
	select {
	case <-g.ready:
		return true
	default:
		return false
	}
}

// gatedConnectionKey marks a connection whose requests are subject to the gate.
type gatedConnectionKey struct{}

// withReadinessGate marks the context a client's transport is served on, so
// requests arriving over it wait for the catalog.
//
// The gate is opt-in per connection, and that direction is deliberate. This
// server talks MCP to itself while it is being built: the exclusion pass, the
// read-only and safe-mode filters and the one listing the tool count and the
// gitlab://tools manifest share each connect an in-memory client and call
// tools/list, some of them on a context.Background() with no deadline. Under
// an opt-OUT gate every one of those had to remember to exempt itself, and the
// first that did not deadlocked registration against itself, waiting for a
// step that could not finish until the call returned. Under this one, the
// default is to pass, and the only thing that waits is a connection somebody
// deliberately handed to a client.
//
// A context value reaches the handler: the SDK derives every request context
// from the one passed to Server.Connect, and jsonrpc2.notDone forwards Value
// even where it suppresses cancellation.
func withReadinessGate(ctx context.Context) context.Context {
	return context.WithValue(ctx, gatedConnectionKey{}, gatedConnectionKey{})
}

// readinessEnforced reports whether this request arrived over a connection the
// gate applies to.
func readinessEnforced(ctx context.Context) bool {
	return ctx.Value(gatedConnectionKey{}) != nil
}

// readinessExempt reports whether a method may be served before the catalog
// exists.
//
// Three calls say nothing about the catalog. initialize reports the server's
// capabilities, which come from configuration and are final before any
// registration happens. server/discover is the same answer for a client
// speaking 2026-07-28, where initialize no longer exists, plus the protocol
// versions the transport supports. ping is liveness. Everything else (tools,
// resources, prompts, completion) would answer about a catalog that is not
// there yet.
//
// That initialize and server/discover are genuinely final is what
// newServerShell declares resources.subscribe for rather than leaving to the
// SDK, which would otherwise add the bit only once a resource had been
// registered and make the handshake depend on the half that is still running.
//
// Notifications pass as a class, and that is a correctness requirement rather
// than a courtesy. The SDK's connection runs its handler queue sequentially and
// moves to the next entry only when a handler calls jsonrpc2.Async, which it
// does for calls and not for notifications: one blocked here would stall every
// message queued behind it. notifications/cancelled is the sharpest case. The
// SDK's preempter has already cancelled the target request by the time the
// notification reaches a handler, so blocking it does not delay the
// cancellation itself, but it does stall whatever the client sends next. A
// notification carries no response either way, so letting one through costs
// nothing.
func readinessExempt(method string) bool {
	switch method {
	case "initialize", "server/discover", "ping":
		return true
	}
	return strings.HasPrefix(method, "notifications/")
}

// middleware returns the receiving middleware that enforces the gate.
//
// Installed as the FIRST middleware, which makes it the innermost: the SDK
// wraps the current handler on each AddReceivingMiddleware call, so the last
// one added runs first. Everything that can refuse or answer a request without
// the catalog therefore does so before any waiting starts: capguard's -32601
// for an undeclared capability, the rate limiter, the argument-shape limit.
// And everything that observes the outcome, telemetry included, sees the real
// one with the wait inside its span.
func (g *readinessGate) middleware() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if !readinessEnforced(ctx) || readinessExempt(method) {
				return next(ctx, method, req)
			}
			if !g.isReady() {
				if err := g.await(ctx, method); err != nil {
					return nil, err
				}
			}
			if refusal := g.refusal.Load(); refusal != nil && slices.Contains(refusedMethods, method) {
				return nil, refusal
			}
			// Hold a surface-dependent method against an in-place
			// re-registration, so none resolves a handler or reads a surface the
			// rebuild has half-replaced ([readinessGate.beginSwap], issue 1822).
			// The read-lock spans the handler, so a re-registration waits for the
			// calls in flight to finish and the next ones wait for it.
			if swapGuarded(method) {
				g.swap.RLock()
				defer g.swap.RUnlock()
			}
			return next(ctx, method, req)
		}
	}
}

// await blocks until the catalog is ready, the request ends, or the server
// does.
func (g *readinessGate) await(ctx context.Context, method string) error {
	started := time.Now()
	select {
	case <-g.ready:
		if cause := g.failed(); cause != nil {
			return g.abandoned(ctx, method, started, cause)
		}
		// At DEBUG so an operator debugging a slow start can see which methods
		// waited and for how long, without the everyday startup paying for it.
		slog.DebugContext(ctx, "method waited for the tool catalog",
			"method", method, "waited_ms", time.Since(started).Milliseconds())
		return nil
	case <-ctx.Done():
		return g.abandoned(ctx, method, started, ctx.Err())
	case <-g.lifetime:
		return g.abandoned(ctx, method, started, errStoppedBeforeReady)
	}
}

// errStoppedBeforeReady is the cause recorded when the server's own lifetime,
// rather than the request, is what ended the wait.
var errStoppedBeforeReady = errors.New("the server stopped before its tool catalog was ready")

// abandoned answers a request that stopped waiting.
//
// It answers rather than returning nothing, because a call must produce a
// response and the SDK writes one even for a request the client has cancelled
// (jsonrpc2 hands the write a notDone context on purpose). The only choice left
// is what that response says.
//
// The code is 503's (issue 956), since what the answer says is that the server
// cannot serve the request yet, and it is honest here: the request was well
// formed and the same request a moment later succeeds. Returning ctx.Err()
// instead would be marshaled as -32001, "unknown error", which tells a client
// nothing and is indistinguishable from a bug; the cause goes to the log, where
// whoever is debugging a slow start can read it.
func (g *readinessGate) abandoned(ctx context.Context, method string, started time.Time, cause error) error {
	slog.DebugContext(ctx, "method gave up waiting for the tool catalog",
		"method", method, "waited_ms", time.Since(started).Milliseconds(), "cause", cause)
	return &jsonrpc.Error{
		Code: codeUnavailable,
		Message: "the server is still building its tool catalog and this request ended before it was ready; " +
			"retry it",
	}
}

// deferredCallIdentifier lets telemetry be installed before the catalog it
// resolves calls against exists.
//
// The receiving middleware chain has to be complete before the first request
// arrives, because the SDK snapshots it per request: a tools/list that arrives
// during startup and parks in the gate would otherwise be released into
// whatever chain existed when it arrived, skipping every middleware added since
// (the input-schema lockdown and the pagination bounds among them, both of
// which shape what that very response says). So mcpotel.Middleware is installed
// with the rest, and the one thing it needs from registration arrives later
// through here.
//
// A call cannot reach Identify before the catalog is set: tools/call is not
// exempt from the gate, and nothing else is identified.
type deferredCallIdentifier struct {
	resolved atomic.Pointer[mcpotel.CallIdentifier]
}

// set publishes the identifier registration built.
func (d *deferredCallIdentifier) set(identifier mcpotel.CallIdentifier) {
	d.resolved.Store(&identifier)
}

// Identify implements [mcpotel.CallIdentifier].
func (d *deferredCallIdentifier) Identify(toolName string, arguments any) (mcpotel.Identity, bool) {
	held := d.resolved.Load()
	if held == nil || *held == nil {
		return mcpotel.Identity{}, false
	}
	return (*held).Identify(toolName, arguments)
}

// IdentifyDispatch implements [mcpotel.DispatchIdentifier] by delegating to the
// identifier registration built, when that one resolves dispatches.
//
// Without it the middleware's type assertion finds only Identify on this
// wrapper, so the route a dispatcher reports is dropped and every span keeps
// the action predicted from the arguments; the unit tests of the identifier
// cannot see that, since they never go through this wrapper.
func (d *deferredCallIdentifier) IdentifyDispatch(tool, action string) (mcpotel.Identity, bool) {
	held := d.resolved.Load()
	if held == nil || *held == nil {
		return mcpotel.Identity{}, false
	}
	resolver, ok := (*held).(mcpotel.DispatchIdentifier)
	if !ok {
		return mcpotel.Identity{}, false
	}
	return resolver.IdentifyDispatch(tool, action)
}

// deferredIdentity carries the stdio caller's identity into request contexts
// once startup has resolved it.
//
// stdio resolves one identity for the whole process by asking GitLab who the
// token belongs to, and used to do it before serving so the answer could simply
// live in the context handed to Server.Run. That call is a network round trip,
// which is exactly what must no longer sit between spawn and the handshake, so
// the identity now arrives while the server is already answering. Tool-call
// logging and the telemetry identity policy both read it from the request
// context, so it is put back there per request instead.
//
// Only stdio installs this. HTTP resolves identity per request in auth_gate.go,
// from the credential that request carried.
type deferredIdentity struct {
	resolved atomic.Pointer[toolutil.UserIdentity]
}

// set publishes the identity startup resolved.
func (d *deferredIdentity) set(identity toolutil.UserIdentity) {
	d.resolved.Store(&identity)
}

// middleware overlays the identity onto each request context.
//
// Installed OUTSIDE mcpotel.Middleware, which resolves the caller through
// toolutil.ResolveIdentity from the context it is given: inside it, a span
// would record nobody while the log line for the same call named someone.
func (d *deferredIdentity) middleware() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if identity := d.resolved.Load(); identity != nil {
				ctx = toolutil.IdentityToContext(ctx, *identity)
			}
			return next(ctx, method, req)
		}
	}
}
