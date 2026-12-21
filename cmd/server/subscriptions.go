// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/resources"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/serverpool"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/subscriptions"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/telemetry"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tenancy"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// resourceReader reads a subscribed URI through the very handler the MCP
// router would dispatch to.
//
// Going through the registered handler rather than calling GitLab directly
// is what makes change detection mean something: "the content changed" has
// to mean "what resources/read returns changed", or a watcher would be
// comparing one thing and the subscriber reading another.
type resourceReader struct {
	// index is published by registration rather than passed in, because the
	// subscription machinery is built by the shell and the exclusions come from
	// the catalog, which does not exist yet at that point. Reading it before it
	// is set cannot happen: the readiness gate holds resources/subscribe until
	// registration has finished. The nil case is still answered rather than
	// dereferenced, since a wrong answer here would be a panic in a handler.
	//
	// It is per shape, not per credential: the handlers it indexes are the ones
	// the shared server registered, and they read whichever client the context
	// carries.
	index *atomic.Pointer[resources.HandlerIndex]
	// client is the credential this reader polls with.
	//
	// A watcher runs on a goroutine of its own, so its reads carry no request
	// and nothing would otherwise bind a credential to them. Binding it here is
	// what keeps the authorization check ADR-0015 relies on at the polling end:
	// the read that decides whether a subscription is allowed is made with the
	// subscriber's own token, on a server whose registered handlers belong to
	// nobody in particular.
	client *gitlabclient.Client
}

// setIndex publishes the handler index registration built, narrowed by the same
// exclusions the tool surface applied.
func (r *resourceReader) setIndex(index resources.HandlerIndex) {
	r.index.Store(&index)
}

func (r *resourceReader) Read(ctx context.Context, uri string) ([]byte, error) {
	kind, ok := subscriptions.Classify(uri)
	if !ok {
		return nil, subscriptions.ErrNotSubscribable
	}
	index := r.index.Load()
	if index == nil {
		// Not reachable through newSubscriptionShape, which seeds one, but
		// answered rather than dereferenced: a nil here would be a panic
		// inside a handler.
		return nil, subscriptions.TranslateReadError(errCatalogNotReady)
	}
	content, err := index.Read(gitlabclient.WithClient(ctx, r.client), kind.Template(), uri)
	if err != nil {
		return nil, subscriptions.TranslateReadError(err)
	}
	return content, nil
}

// errCatalogNotReady is what a read gets if it somehow arrives before
// registration published the index.
var errCatalogNotReady = errors.New("the resource catalog is not ready yet; retry")

// serverNotifier forwards a change to every session subscribed to a URI.
//
// The server pointer arrives late by necessity: mcp.ServerOptions carries
// the subscription handlers and must be built before mcp.NewServer returns
// the server those handlers notify through. It is stored atomically because
// watchers run on their own goroutines, even though in practice the pointer
// is set before the server accepts its first connection.
type serverNotifier struct {
	server atomic.Pointer[mcp.Server]
	// owner names the pool entry whose watcher produced the update.
	//
	// A shared server delivers a resource-updated notification to every session
	// subscribed to that URI, whoever they belong to, because the SDK's
	// subscription table is keyed by URI and session and knows nothing about
	// credentials. Stamping the owner is what lets [sessionOwners.sendingMiddleware]
	// keep each credential's notifications to that credential's own sessions.
	// Empty on stdio, where one server serves one credential and there is
	// nobody to be confused with.
	owner string
}

func (n *serverNotifier) attach(server *mcp.Server) {
	n.server.Store(server)
}

// watchMetaKey namespaces this server's watch state inside a notification's
// _meta. MCP reserves the io.modelcontextprotocol/ prefix for registered
// keys and defines none for subscription lifetime, so this is a vendor key
// under a domain this project controls.
const watchMetaKey = "io.github.jmrplens/watch"

func (n *serverNotifier) ResourceUpdated(ctx context.Context, update subscriptions.Update) error {
	server := n.server.Load()
	if server == nil {
		// Unreachable once attach has run; a watcher cannot exist before
		// the server does, since subscribing requires a live session.
		return nil
	}
	return server.ResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{
		URI:  update.URI,
		Meta: n.watchMeta(update),
	})
}

// ownerMetaKey carries the pool entry a resource-updated notification belongs
// to, from this notifier to the sending middleware that filters delivery.
//
// It never reaches a client: the middleware forwards a copy of the params
// whose `_meta` is a new map without it, and never writes to the params it was
// handed or to their `_meta`, which other sessions' sends may share. It is a
// random per-entry token rather than anything derived from the credential,
// precisely because a key that does leak one day should leak nothing (see
// [github.com/jmrplens/gitlab-mcp-server/v3/internal/serverpool.Entry.Owner]).
//
// The vendor prefix is this project's own, like [watchMetaKey]: MCP reserves
// io.modelcontextprotocol/ for registered keys and defines nothing for this.
const ownerMetaKey = "io.github.jmrplens/watch-owner"

// watchMeta describes the watch that produced a notification.
//
// It is built fresh on every call, never cached: the SDK shallow-copies
// these params per subscribed session and stamps its own subscription ID
// into this same map, so a shared map would be overwritten per session and
// the mutations would leak back here.
//
// Nothing obliges a client to read any of it — no client known today does —
// and everything it says is true whether or not anyone looks: the state the
// watch is in, when it slows down, and how often it is reading. What it
// deliberately does not do is dress any of this up as a resource change:
// the notification means what the schema says it means, that the content
// changed and is worth reading again.
func (n *serverNotifier) watchMeta(update subscriptions.Update) mcp.Meta {
	meta := watchMeta(update)
	if n.owner != "" {
		meta[ownerMetaKey] = n.owner
	}
	return meta
}

func watchMeta(update subscriptions.Update) mcp.Meta {
	state := "active"
	if update.Slow {
		state = "slow"
	}
	watch := map[string]any{
		"state":          state,
		"pollIntervalMs": update.Interval.Milliseconds(),
		// Any request on this session pushes the deadline out again, so a
		// client that is being used never has to do anything about it.
		"renewedByActivity": true,
	}
	if !update.RenewBy.IsZero() {
		watch["renewBy"] = update.RenewBy.UTC().Format(time.RFC3339)
	}
	return mcp.Meta{watchMetaKey: watch}
}

// sessionBridge ties a watch to the MCP session that asked for it.
//
// The session is the subscriber identity the manager counts by, which is
// what makes subscribing twice idempotent and stops one session's
// unsubscribe from touching another's watch. What the bridge adds on top is
// the ending the SDK does not report: a session that disconnects is dropped
// from the server's subscriber table without the unsubscribe handler ever
// firing, so a watch would otherwise outlive every client that could
// receive its notifications — and at least one shipping client never sends
// resources/unsubscribe at all.
type sessionBridge struct {
	manager *subscriptions.Manager[*mcp.ServerSession]

	mu      sync.Mutex
	awaited map[*mcp.ServerSession]struct{}
	// holds records which listen streams are holding each watch, so a watch
	// outlives the first stream to let go of it. See [sessionBridge.Unsubscribe].
	holds map[watchHold]map[*listenStream]struct{}
	// renewing records which streams already have a renewal ticker running, so
	// a listen carrying several URIs starts one rather than one per URI.
	renewing map[*listenStream]struct{}

	// liveRenewals counts the renewal tickers currently running. It is the
	// number of open listen streams holding their own watches, which is worth
	// being able to read directly rather than inferring from goroutine counts.
	liveRenewals atomic.Int64
	// renewals counts the renewals those tickers have performed. A test that
	// wants "the stream keeps its watch at full speed" can wait for this to
	// move instead of sleeping across a lease and reading the clock, which is
	// the shape that failed on a loaded runner.
	renewals atomic.Int64

	// watchLocks serializes the subscribes and unsubscribes of one watch. See
	// [sessionBridge.Unsubscribe].
	watchLocks watchLocks
	// beforeWatchStops, when set by a test, runs inside an unsubscribe that
	// has released the last hold, before the watch is stopped.
	beforeWatchStops func()
}

// watchLocks hands out one lock per watch, by session and URI, so the
// subscribes and unsubscribes of one watch run one at a time while those of
// different watches, each of which may wait on GitLab, do not wait on each
// other. A lock lives only while somebody holds or wants it.
type watchLocks struct {
	mu    sync.Mutex
	locks map[watchHold]*watchLock
}

// watchLock is the lock of one watch and the number of callers holding or
// waiting for it. Holding the one slot of held is holding the lock, which a
// waiter can give up on when its request ends.
type watchLock struct {
	held       chan struct{}
	contenders int
}

// lock takes the lock of key's watch and returns the function that gives it
// back, or ctx's error if ctx ends first, having taken nothing. Neither it nor
// [watchLocks.lockToTheEnd] runs while sessionBridge.mu is held, which is
// taken inside them.
func (w *watchLocks) lock(ctx context.Context, key watchHold) (unlock func(), err error) {
	l, leave := w.enter(key)
	select {
	case l.held <- struct{}{}:
		return l.unlocker(leave), nil
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
}

// lockToTheEnd takes the lock of key's watch however long that takes, for a
// caller that must not give up, such as an unsubscribe whose listen has
// already ended, and returns the function that gives it back.
func (w *watchLocks) lockToTheEnd(key watchHold) (unlock func()) {
	l, leave := w.enter(key)
	l.held <- struct{}{}
	return l.unlocker(leave)
}

// enter counts the caller among the contenders of key's watch, creating its
// lock if nobody holds or wants it, and returns that lock and the function
// that stops counting the caller.
func (w *watchLocks) enter(key watchHold) (l *watchLock, leave func()) {
	w.mu.Lock()
	if w.locks == nil {
		w.locks = make(map[watchHold]*watchLock)
	}
	l = w.locks[key]
	if l == nil {
		l = &watchLock{held: make(chan struct{}, 1)}
		w.locks[key] = l
	}
	l.contenders++
	w.mu.Unlock()

	return l, func() {
		w.mu.Lock()
		l.contenders--
		if l.contenders == 0 {
			delete(w.locks, key)
		}
		w.mu.Unlock()
	}
}

// unlocker returns the function that gives a taken lock back and stops
// counting its holder.
func (l *watchLock) unlocker(leave func()) func() {
	return func() {
		<-l.held
		leave()
	}
}

// contenders reports how many callers hold or wait for the lock of key's
// watch, which is how a test tells a caller blocked on it from one that ran.
func (w *watchLocks) contenders(key watchHold) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if l := w.locks[key]; l != nil {
		return l.contenders
	}
	return 0
}

// watchHold identifies one watch as the manager counts it: by session and URI.
type watchHold struct {
	session *mcp.ServerSession
	uri     string
}

func newSessionBridge(manager *subscriptions.Manager[*mcp.ServerSession]) *sessionBridge {
	return &sessionBridge{
		manager:  manager,
		awaited:  make(map[*mcp.ServerSession]struct{}),
		holds:    make(map[watchHold]map[*listenStream]struct{}),
		renewing: make(map[*listenStream]struct{}),
	}
}

// Subscribe starts or joins a watcher on behalf of one session.
func (b *sessionBridge) Subscribe(ctx context.Context, req *mcp.SubscribeRequest) error {
	// Arranged before the subscribe rather than after it, so a session that
	// disconnects while the first read is still in flight still has its
	// interest released.
	b.awaitEnd(req.Session)
	// The join and the hold that records it happen under the watch's lock, so
	// an unsubscribe of the same watch cannot stop it between the two, or after
	// it decided no hold remained; see [sessionBridge.Unsubscribe]. A request
	// that ends while it waits for the lock stops waiting, as it would have in
	// the manager's own wait for a first read.
	unlock, err := b.watchLocks.lock(ctx, watchHold{session: req.Session, uri: req.Params.URI})
	if err != nil {
		return wireSubscribeError(err)
	}
	if err = wireSubscribeError(b.manager.Subscribe(ctx, req.Session, req.Params.URI)); err != nil {
		unlock()
		return err
	}
	b.hold(req.Session, req.Params.URI, listenStreamOf(ctx))
	unlock()
	b.renewWhileStreaming(ctx, req.Session)
	return nil
}

// renewWhileStreaming keeps a watch at full speed for as long as the
// subscriptions/listen request holding it stays open.
//
// The lease exists to answer "is anyone still there", and request traffic on
// the session is the evidence it normally uses. That evidence does not exist on
// the transport this server ships by default: every stateless POST is its own
// session, so a listen stream's session sees exactly one request — the listen
// itself — and nothing ever renews it. The watch would drop to the slow poll
// half an hour in and stay there, while the client sat on an open stream it was
// still reading.
//
// An open listen request is better evidence than traffic anyway: it is the
// subscriber, still connected, still waiting. So the stream renews the watch
// itself until its context ends, which happens when the client disconnects, the
// stream is torn down, or the server shuts down.
//
// Only the listen path takes this. A legacy resources/subscribe has no stream
// to be evidence of anything, and its session does see ordinary traffic.
func (b *sessionBridge) renewWhileStreaming(ctx context.Context, session *mcp.ServerSession) {
	stream := listenStreamOf(ctx)
	if stream == nil {
		return
	}
	// Once per stream, not once per URI. The SDK calls Subscribe for every
	// resource a listen carries, and RenewAll already renews every watch the
	// session holds, so a second ticker would wake up to do work the first one
	// just did.
	if !b.startRenewing(stream) {
		return
	}
	// Comfortably inside the lease, so a renewal is never the thing that
	// arrives late.
	interval := b.manager.Lease() / 3
	if interval <= 0 {
		return
	}

	b.liveRenewals.Add(1)
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		defer b.liveRenewals.Add(-1)
		defer b.forgetStream(stream)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				b.manager.RenewAll(session)
				b.renewals.Add(1)
			}
		}
	}()
}

// hold records that a stream is keeping a watch alive. A nil stream is the
// legacy resources/subscribe, which holds nothing: there is no second holder
// to protect it from, and the session ending is what releases it.
func (b *sessionBridge) hold(session *mcp.ServerSession, uri string, stream *listenStream) {
	if stream == nil {
		// The legacy resources/subscribe holds too, under a shared sentinel:
		// one session mixing the legacy method and subscriptions/listen on the
		// same URI must not lose the legacy half when the listen ends, and a
		// duplicate legacy subscribe is idempotent because the sentinel is one
		// key. The matching release maps nil the same way.
		stream = legacyHold
	}
	key := watchHold{session: session, uri: uri}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.holds[key] == nil {
		b.holds[key] = make(map[*listenStream]struct{}, 1)
	}
	b.holds[key][stream] = struct{}{}
}

// legacyHold stands for a resources/subscribe in the holder set, which is
// keyed by listen stream for the 2026-07-28 path.
var legacyHold = &listenStream{}

// release drops one stream's hold and reports whether the watch is now
// unheld, which is when it may actually stop.
func (b *sessionBridge) release(session *mcp.ServerSession, uri string, stream *listenStream) bool {
	if stream == nil {
		stream = legacyHold
	}
	key := watchHold{session: session, uri: uri}

	b.mu.Lock()
	defer b.mu.Unlock()
	holders := b.holds[key]
	if holders == nil {
		return true
	}
	delete(holders, stream)
	if len(holders) > 0 {
		return false
	}
	delete(b.holds, key)
	return true
}

// startRenewing claims the renewal ticker for a stream, reporting whether this
// caller is the one that should run it.
//
// The claim is never released. A stream's renewal ends with its context, and a
// stream is a pointer that exists for exactly one listen request, so the entry
// is removed when the stream is forgotten in [sessionBridge.release] and
// [sessionBridge.releaseSession] along with its holds.
func (b *sessionBridge) startRenewing(stream *listenStream) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, running := b.renewing[stream]; running {
		return false
	}
	b.renewing[stream] = struct{}{}
	return true
}

// activeRenewals reports how many renewal tickers are running.
func (b *sessionBridge) activeRenewals() int64 {
	return b.liveRenewals.Load()
}

// streamRenewals reports how many times an open listen stream has renewed the
// watches of its session so far.
func (b *sessionBridge) streamRenewals() int64 {
	return b.renewals.Load()
}

// forgetStream drops the bookkeeping for a stream that is going away.
func (b *sessionBridge) forgetStream(stream *listenStream) {
	if stream == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.renewing, stream)
}

// releaseSession forgets every hold a session had, for when it disconnects.
func (b *sessionBridge) releaseSession(session *mcp.ServerSession) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for key := range b.holds {
		if key.session == session {
			delete(b.holds, key)
		}
	}
}

// The in-band codes this server refuses a well-formed request with when a
// retry later can succeed, each the one the standard assigns to what its
// refusal says, mirrored as the HTTP status times -100 (issue 956):
// codeTooManyRequests where the caller made too many requests or holds too
// many of something (a GitLab 429 on a watch's first read, the per-credential
// listen and watcher ceilings), and codeUnavailable where the server cannot
// serve the request right now, whoever made it (the process's listen and
// watcher ceilings, shutdown, a catalog still building). Both sit outside the
// JSON-RPC reserved range: MCP 2026-07-28 tells new implementations not to use
// the legacy -32000 to -32019, where these refusals used to be answered, and a
// receiver not to read a meaning into a code there.
const (
	codeTooManyRequests = tenancy.CodeTooManyRequests // register row HLD-001
	codeUnavailable     = tenancy.CodeUnavailable     // register row HLD-002
)

// wireSubscribeError classifies a subscription failure for the wire.
//
// The manager speaks in sentinels because its callers branch with
// errors.Is; the SDK, however, sends any error that is not a
// *jsonrpc.Error as -32603 (code 0 up to go-sdk v1.8.0), which says only that
// something failed. This boundary is where the sentinel becomes a deliberate code:
// a URI that is deliberately not subscribable is an invalid parameter, an
// unreadable resource gets the code the SDK itself answers an unknown
// resources/read with, a refusal saying the caller made too many requests
// gets 429's code and one saying the server cannot serve it right now 503's,
// and anything else, a transient GitLab failure on the first read, is an
// internal error. Messages pass through untouched, since they preserve the
// upstream failure detail and say what to do next.
func wireSubscribeError(err error) error {
	if err == nil {
		return nil
	}
	// The subscription sentinels are checked first, before any code the error
	// already carries.
	//
	// That order matters since resource reads began carrying a JSON-RPC code of
	// their own: internal/resources marks an upstream failure -32603 (it reached
	// a client as code 0 up to go-sdk v1.8.0), and an inaccessible resource arrives here
	// wrapped in ErrInaccessible around exactly such an error. Honoring the
	// carried code first would answer -32603 for a subscription the caller
	// simply may not have, which is -32602 and is what the caller has to act
	// on. The sentinel is the more specific fact, so it wins.
	var code int64
	switch {
	case errors.Is(err, subscriptions.ErrNotSubscribable):
		code = jsonrpc.CodeInvalidParams
	case errors.Is(err, subscriptions.ErrInaccessible):
		// The SDK's CodeResourceNotFound is deprecated in favor of exactly
		// this: from 1.7.0 "resource not found" IS invalid params, and since
		// v1.9.0 no compatibility switch brings back -32002.
		code = jsonrpc.CodeInvalidParams
	case errors.Is(err, subscriptions.ErrRateLimited),
		errors.Is(err, subscriptions.ErrTooManySubscriptions):
		code = codeTooManyRequests
	case errors.Is(err, subscriptions.ErrServerAtCapacity),
		errors.Is(err, subscriptions.ErrClosed):
		code = codeUnavailable
	default:
		// No sentinel applies. A code chosen deliberately further down, such as
		// the stateless refusal building its own, is then the best answer there
		// is.
		if _, ok := errors.AsType[*jsonrpc.Error](err); ok {
			return err
		}
		code = jsonrpc.CodeInternalError
	}
	return &jsonrpc.Error{Code: code, Message: err.Error()}
}

// Unsubscribe drops one session's hold on a URI.
// Unsubscribe releases one holder's interest, stopping the watch only when no
// other listen stream is still holding it.
//
// The manager counts subscribers by session, which is right for the legacy
// resources/subscribe — there the session really is the subscription. It is
// wrong for 2026-07-28, where the subscription is the listen request and a
// session may hold several: the SDK unsubscribes every URI a listen carried
// when that listen ends, and with the session as the only identity, the first
// stream to close released a watch its sibling was still waiting on. The
// sibling's stream stayed open and acknowledged, and could never fire again.
//
// The release and the stop run under the watch's lock, which a subscribe of
// the same watch also takes. Without it, a session subscribing to a URI again
// while its earlier listen on that URI was being torn down could join the
// watch after the teardown had found it unheld and before it stopped it, and
// be acknowledged on a watch that no longer existed. Since go-sdk v1.9.0 keeps
// one delivery entry per listen, that resubscribe is something a client does.
func (b *sessionBridge) Unsubscribe(ctx context.Context, req *mcp.UnsubscribeRequest) error {
	// The listen's context has usually ended by now, and its teardown has to
	// run all the same, so the wait does not end with it.
	defer b.watchLocks.lockToTheEnd(watchHold{session: req.Session, uri: req.Params.URI})()
	if !b.release(req.Session, req.Params.URI, listenStreamOf(ctx)) {
		return nil
	}
	if b.beforeWatchStops != nil {
		b.beforeWatchStops()
	}
	return b.manager.Unsubscribe(req.Session, req.Params.URI)
}

// awaitEnd releases a session's subscriptions when it disconnects, once per
// session.
func (b *sessionBridge) awaitEnd(session *mcp.ServerSession) {
	b.mu.Lock()
	_, already := b.awaited[session]
	if !already {
		b.awaited[session] = struct{}{}
	}
	b.mu.Unlock()
	if already {
		return
	}

	go func() {
		_ = session.Wait()
		b.mu.Lock()
		delete(b.awaited, session)
		b.mu.Unlock()
		b.releaseSession(session)
		b.manager.UnsubscribeAll(session)
	}()
}

// methodSubscriptionsListen is SEP-2575's long-lived subscription request,
// which replaces resources/subscribe from protocol 2026-07-28. The SDK
// keeps its own constant unexported.
const methodSubscriptionsListen = "subscriptions/listen"

// watchEndMetaKey carries why the server ended a subscriptions/listen, in the
// result the SDK writes when the stream is torn down.
//
// A vendor key under a domain this project controls, like [watchMetaKey] and
// [ownerMetaKey]: MCP reserves the io.modelcontextprotocol/ prefix for
// registered keys and registers nothing for the lifetime of a subscription. It
// is added beside the SDK's own io.modelcontextprotocol/subscriptionId and
// never over it.
const watchEndMetaKey = "io.github.jmrplens/watch-end"

// The closed vocabulary of [watchEnd.reason], one value per way this server
// ends a subscription the client did not ask it to end.
//
// It is closed on purpose. A client branching on these has to be able to write
// a default case that means "an ending I do not know about" rather than one
// that means "any ending", so the set is published on the server card
// ([watchEndReasons]) and documented in the capability reference, and a new
// value is a documented addition rather than a free-text string.
//
// What none of them carries is a fact about anybody else: no counts, no other
// credential's URIs, no owner token, and no configuration. A reason names what
// happened to this subscription and nothing more.
//
// One inference is nonetheless available to the client it happens to, and it is
// recorded here rather than pretended away. [endCredentialEvicted] reaches a
// client only over an open listen, and holding one is what makes that
// credential's pool entry busy, so a client receiving it learns that at that
// instant the pool had nothing quiet to take. Merging the busy and unbusy
// evictions into one cause, which is what [serverpool.CauseSizePressure]
// already does, does not close that: the recipient's own busyness supplies the
// missing bit. Nor is the oracle new, since before this vocabulary existed a
// bare completion on a list-changed-only listen already meant "evicted or shut
// down". It is accepted for what it buys, which is a client that can tell an
// eviction from a revocation and act differently; what stays unpublished is the
// occupancy itself, to callers who are not the one being evicted, which is why
// /health still carries no pool state.
//
//nolint:gosec // G101 fires on the identifiers containing "Credential"; these are the words a client reads to learn why its subscription ended, and no credential is anywhere near them.
const (
	endCredentialEvicted = "credential_evicted"
	endCredentialReset   = "credential_reset"
	endCredentialRevoked = "credential_revoked"
	// endCredentialInsufficient is a credential GitLab accepts that carries
	// neither read_api nor api, found so once its entry was serving (issue
	// 952). Apart from endCredentialRevoked because GitLab refused nothing:
	// the same token still works, it reaches too little, and no
	// re-authentication of it changes its scopes.
	endCredentialInsufficient = "credential_insufficient"
	endResourceGone           = "resource_gone"
	endLifetimeReached        = "lifetime_reached"
	endWatcherEvicted         = "watcher_evicted"
	endShutdown               = "shutdown"
)

// watchEndReasons is the vocabulary in the order the documentation lists it,
// so the server card and the constants above cannot drift apart: the card is
// built from this slice rather than from strings written a second time.
var watchEndReasons = []string{
	endCredentialEvicted,
	endCredentialReset,
	endCredentialRevoked,
	endCredentialInsufficient,
	endResourceGone,
	endLifetimeReached,
	endWatcherEvicted,
	endShutdown,
}

// watchEnd is why one subscriptions/listen ended, ready to be stamped into the
// result the SDK writes for it.
//
// detail is a sentence of advice rather than a restatement of the reason: a
// client that does not recognize the reason word can still act on the prose,
// and a person reading a frame in a log gets the same answer as the code does.
// status is the HTTP status GitLab answered a watcher's read with, and is only
// ever set for [endResourceGone], where it is the one fact the coarse mapping
// throws away.
type watchEnd struct {
	reason string
	detail string
	status int
}

// meta renders the ending as the JSON object [watchEndMetaKey] carries.
//
// A map rather than a struct with tags, matching [watchMeta], because the SDK
// marshals `_meta` values as arbitrary JSON and a map is what the rest of this
// file already builds. status is omitted when zero rather than sent as 0,
// since a client reading a status must be able to tell "GitLab said 404" from
// "no status came with this ending".
func (e *watchEnd) meta() map[string]any {
	end := map[string]any{
		"reason": e.reason,
		"detail": e.detail,
	}
	if e.status != 0 {
		end["status"] = e.status
	}
	return end
}

// The endings that carry no varying detail, built once and shared. A watchEnd
// is never mutated after construction, so one pointer can be stamped into
// every stream that ends the same way.
var (
	endOfCredentialEviction = &watchEnd{
		reason: endCredentialEvicted,
		detail: "the server released this credential's pooled entry under capacity pressure; " +
			"reconnect and subscribe again, the credential itself is still valid",
	}
	endOfCredentialReset = &watchEnd{
		reason: endCredentialReset,
		detail: "the server released this credential's pooled entry and will rebuild it on the next request; " +
			"reconnect and subscribe again, nothing is wrong with the credential",
	}
	endOfCredentialRevocation = &watchEnd{
		reason: endCredentialRevoked,
		detail: "GitLab refused this credential; re-authenticate before subscribing again, " +
			"because the same token will be refused again",
	}
	endOfCredentialInsufficient = &watchEnd{
		reason: endCredentialInsufficient,
		detail: "GitLab accepts this credential, which carries neither the read_api nor the api scope this server needs; " +
			"replace the token with one that does before subscribing again, since a token's scopes cannot change",
	}
	endOfLifetime = &watchEnd{
		reason: endLifetimeReached,
		detail: "the subscription reached the maximum lifetime a single watch is given; " +
			"subscribe again to carry on, which is expected on a long-lived client",
	}
	endOfWatcherEviction = &watchEnd{
		reason: endWatcherEvicted,
		detail: "this watch was stopped to make room for one whose subscriber is active; " +
			"subscribe again, and keep the session busy so the watch is not demoted",
	}
	endOfShutdown = &watchEnd{
		reason: endShutdown,
		detail: "the server is shutting down; reconnect, and behind a balancer another instance will take you",
	}
)

// resourceGoneEnd is the ending a retired watcher produces, carrying the status
// GitLab answered the read with when there was one.
//
// The status is relayed rather than interpreted, and the detail says why: 401,
// 403 and 404 are collapsed into one outcome on purpose, because GitLab answers
// 404 for a resource the caller may not see precisely so that it cannot be told
// apart from one that does not exist. A client must not read 404 as "deleted".
func resourceGoneEnd(reason error) *watchEnd {
	end := watchEnd{
		reason: endResourceGone,
		detail: "the watched resource can no longer be read with this credential, either because it is gone " +
			"or because access to it was withdrawn, which GitLab does not distinguish; " +
			"check access before subscribing again",
	}
	switch {
	case toolutil.IsHTTPStatus(reason, http.StatusUnauthorized):
		end.status = http.StatusUnauthorized
	case toolutil.IsHTTPStatus(reason, http.StatusForbidden):
		end.status = http.StatusForbidden
	case toolutil.IsHTTPStatus(reason, http.StatusNotFound):
		end.status = http.StatusNotFound
	}
	return &end
}

// watchEndForStop turns a watcher's stop reason into the ending its client is
// told, or nil for a reason that is not one of the three the manager announces.
//
// nil is the honest answer rather than a fallback: a stream ended for a reason
// this server cannot name gets the bare result it has always got, where an
// invented reason would have the client acting on something nobody established.
func watchEndForStop(reason error) *watchEnd {
	switch {
	case errors.Is(reason, subscriptions.ErrInaccessible):
		return resourceGoneEnd(reason)
	case errors.Is(reason, subscriptions.ErrLifetimeExceeded):
		return endOfLifetime
	case errors.Is(reason, subscriptions.ErrEvicted):
		return endOfWatcherEviction
	default:
		return nil
	}
}

// watchEndForCause turns the pool's reason for dropping an entry into the
// ending that credential's subscribers are told.
//
// The grouping is by what the client should do next, which is the only thing a
// reason is for. Size pressure leaves a perfectly good credential, so its
// client should reconnect at once. Idleness, a credential too long unchecked,
// a shape that has to be rebuilt and a provisional tier that resolved to
// another one (register row AUT-010) all end in the same place, an entry the
// next request finds rebuilt or replaced, so they share a reason rather than
// each getting one that would tell the client the same thing in different
// words: start over with the same credential. A credential
// GitLab has refused, whether at revalidation or on a call, must be replaced
// before anything is retried. So must one below the admission minimum, which
// has a reason of its own all the same, because GitLab refused nothing there
// and telling its holder to re-authenticate the same token would not help.
//
// A cause this does not know produces no reason at all. That is deliberate:
// a removal path added later without a decision here should leave the client
// with the bare ending it has always had, not with the nearest reason to hand.
func watchEndForCause(cause serverpool.EvictionCause) *watchEnd {
	switch cause {
	case serverpool.CauseSizePressure:
		return endOfCredentialEviction
	case serverpool.CauseIdle, serverpool.CauseStaleCredential, serverpool.CauseRebuild, serverpool.CauseTierResolved:
		return endOfCredentialReset
	case serverpool.CauseRejectedCredential, serverpool.CauseInvalidCredential:
		return endOfCredentialRevocation
	case serverpool.CauseBelowMinimum:
		return endOfCredentialInsufficient
	case serverpool.CausePoolClosed:
		return endOfShutdown
	default:
		return nil
	}
}

// listenStream is one open subscriptions/listen request and the URIs it is
// still waiting on.
type listenStream struct {
	cancel context.CancelFunc
	live   map[string]struct{}
	// owner is the pool entry the stream belongs to, so a watch stopping for
	// one credential cannot close another's stream over the same URI. Empty on
	// stdio and for the process-wide sentinel, where there is only one owner.
	owner string
	// session is the MCP session the listen arrived on, so an eviction can tell
	// which of a credential's sessions have already been given an ending here.
	// A session that has one must not also be terminated: the completion result
	// the SDK writes when this stream's context ends is the graceful ending, and
	// closing the connection would race it. Nil for the process-wide sentinel.
	session *mcp.ServerSession
	// end is why the server ended this stream, written by whichever cause got
	// here first and read back by [listenStreams.middleware] once the SDK's
	// handler has returned. Nil while the stream is open, and nil forever on a
	// stream the client itself ended, which is the case that deliberately
	// carries no reason.
	end atomic.Pointer[watchEnd]
}

// endWith records why this stream is ending and then ends it.
//
// The order is the whole mechanism. Storing before canceling is what makes the
// value visible to the middleware: the cancel is what unblocks the SDK's
// handler, the handler returning is what hands the result back to the
// middleware, and a store that happened before the cancel has happened before
// all of it.
//
// First writer wins, because two causes can reach one stream at the same
// moment: shutdown closes the pool and cancels the streams from two different
// goroutines, and an eviction racing a SIGTERM is ordinary rather than
// exceptional. Whichever arrives first is the true one, and the second must not
// overwrite an ending the client may already have been given.
//
// A nil end cancels and records nothing, which is what a stop reason this
// server does not name produces: the bare completion result, exactly as before.
func (s *listenStream) endWith(end *watchEnd) {
	if end != nil {
		s.end.CompareAndSwap(nil, end)
	}
	s.cancel()
}

// stampWatchEnd adds this stream's ending to the result the SDK wrote for it.
//
// Added, never assigned over: the SDK stamps its own
// io.modelcontextprotocol/subscriptionId into this same map, and a client
// matching the result to its request reads that key. The map is this one
// request's own, built by the SDK's handler as it returned, so mutating it is
// safe here in a way that mutating a notification's `_meta` is not (see
// [sessionOwners.sendingMiddleware], which is handed one params value per
// subscriber and so may not touch it at all).
//
// Nothing is stamped on a stream with no recorded ending, which is a client
// that cancelled its own listen or disconnected: it caused the ending, and the
// result may never reach it anyway. Nothing is stamped either when the handler
// answered with an error instead of a result, including the typed nil pointer
// the SDK's own early returns produce.
func stampWatchEnd(result mcp.Result, stream *listenStream) {
	end := stream.end.Load()
	if end == nil {
		return
	}
	listen, ok := result.(*mcp.SubscriptionsListenResult)
	if !ok || listen == nil {
		return
	}
	if listen.Meta == nil {
		listen.Meta = mcp.Meta{}
	}
	listen.Meta[watchEndMetaKey] = end.meta()
}

// listenStreams ends a subscription stream when the server stops watching
// everything that stream asked about.
//
// A subscription at protocol 2026-07-28 is a request the client leaves
// open, and the specification says a server that tears one down should
// answer it rather than go quiet. Once the SDK's handler has acknowledged the
// stream, application code has no way to send that answer itself: a
// SubscriptionsListenResult it builds is sent only when a middleware returns
// it in place of that handler, before anything is subscribed or acknowledged
// (internal/tenancy holds this in
// TestSubscriptionsListenResult_BuiltByApplicationCode_AnswersOnlyInPlaceOfTheSDKHandler).
// The SDK's own handler produces the answer when its context ends, so
// canceling that context from middleware is the only way to close an
// acknowledged stream properly, which is what this does.
//
// Granularity is the stream, not the URI, so a stream is only closed once
// none of its URIs are watched any more, and never if it also carries
// list-changed subscriptions: a client that batched several things into one
// request must not lose the rest of them because one resource went away.
type listenStreams struct {
	mu      sync.Mutex
	streams map[*listenStream]struct{}
	// closed records that closeAll has run, so a stream armed afterwards is
	// ended straight away instead of being filed in a registry nothing will
	// read again. Shutdown stops the listener but lets in-flight requests
	// finish, and a request that was already on the wire can reach this
	// middleware after the registry has been emptied; without the flag that
	// one stream held the process open for the whole drain budget, which is
	// the very outcome closeAll exists to prevent.
	closed bool
}

func newListenStreams() *listenStreams {
	return &listenStreams{streams: make(map[*listenStream]struct{})}
}

// arm registers a stream and returns the function that unregisters it.
func (s *listenStreams) arm(uris []string, owner string, session *mcp.ServerSession, cancel context.CancelFunc) (stream *listenStream, release func()) {
	stream = &listenStream{
		cancel:  cancel,
		live:    make(map[string]struct{}, len(uris)),
		owner:   owner,
		session: session,
	}
	for _, uri := range uris {
		stream.live[uri] = struct{}{}
	}

	s.mu.Lock()
	closed := s.closed
	if !closed {
		s.streams[stream] = struct{}{}
	}
	s.mu.Unlock()

	if closed {
		// Outside the lock, like every other ending here: the SDK's handler
		// unwinds through the unsubscribe path. The reason is shutdown because
		// that is the only thing that sets the flag.
		//
		// The reason reaches the client whenever the SDK still produces a result
		// for this request, which a listen asking only for list-changed
		// notifications does: it skips the per-URI subscribe loop, finds its
		// context already cancelled and returns the completion the stamp goes
		// on. One naming a resource runs that loop on the cancelled context, and
		// the SDK returns the first subscribe failure instead of a result, so
		// its client is answered with an error rather than a reason. Both are
		// answered rather than left hanging, which is what matters during a
		// drain.
		stream.endWith(endOfShutdown)
	}

	return stream, func() {
		s.mu.Lock()
		delete(s.streams, stream)
		s.mu.Unlock()
	}
}

// stoppedFor records that a URI is no longer watched for one owner, closing any
// of that owner's streams that were waiting only on URIs that have all stopped.
//
// The owner is what keeps a shared server honest. Watchers are per credential,
// so "this URI stopped" is a statement about one credential's watch; without
// the scope, one tenant's watcher retiring on a 404 would close every other
// tenant's open listen over the same URI, and the specification's graceful
// completion result would be sent to clients whose subscription is perfectly
// alive.
//
// The reason travels with it. A stream carrying several URIs is ended by
// whichever one empties the set, so that URI's reason is the one its client is
// given, which is the ending that actually closed the stream rather than the
// first thing that went wrong on it.
func (s *listenStreams) stoppedFor(owner, uri string, reason error) {
	s.mu.Lock()
	var finished []*listenStream
	for stream := range s.streams {
		if stream.owner != owner {
			continue
		}
		if _, waiting := stream.live[uri]; !waiting {
			continue
		}
		delete(stream.live, uri)
		if len(stream.live) == 0 {
			finished = append(finished, stream)
			delete(s.streams, stream)
		}
	}
	s.mu.Unlock()

	// Canceling unblocks the SDK's handler, which then writes its normal
	// result: the graceful end the specification asks for. Done outside the
	// lock, since the handler unwinds through the unsubscribe path.
	end := watchEndForStop(reason)
	for _, stream := range finished {
		stream.endWith(end)
	}
}

// closeOwner ends every open listen stream one credential holds, whatever it
// asked to be notified about.
//
// It is what the pool's eviction calls, and it is the difference between a
// client being told and a client going quiet. Stopping the watchers cannot do
// it: [github.com/jmrplens/gitlab-mcp-server/v3/internal/subscriptions.Manager.Close]
// is by contract the one stop path that fires no OnStop, so nothing reaches
// [listenStreams.stoppedFor] and the stream stays open and silent for the rest
// of its life. A stream carrying only list-changed subscriptions is ended too:
// its credential is gone, so the alternative is a stream whose slot in the
// process-wide ceiling is held by an entry that no longer exists.
//
// An empty owner ends nothing. That is stdio and the single-credential server,
// where every stream carries it and nothing evicts anything.
//
// It reports which sessions it ended a stream on, because those are the
// sessions the client is already being told about: the SDK writes each stream's
// completion result when its context ends, and that is the graceful ending the
// specification asks for. A session-era resources/subscribe holds no stream and
// appears in no answer here, which is what
// [sessionOwners.endSessionsWithoutStreams] is for.
//
// end is why the pool dropped the credential, which this cannot work out for
// itself: only the eviction callback is told the cause, so it is threaded down
// here rather than guessed at. A session-era subscriber still learns nothing,
// for the reason [sessionOwners.endSessionsWithoutStreams] records: it holds no
// open request for an answer to be written on.
func (s *listenStreams) closeOwner(owner string, end *watchEnd) map[*mcp.ServerSession]struct{} {
	if s == nil || owner == "" {
		return nil
	}

	s.mu.Lock()
	var owned []*listenStream
	told := make(map[*mcp.ServerSession]struct{})
	for stream := range s.streams {
		if stream.owner != owner {
			continue
		}
		owned = append(owned, stream)
		if stream.session != nil {
			told[stream.session] = struct{}{}
		}
		delete(s.streams, stream)
	}
	s.mu.Unlock()

	// Outside the lock, like every other ending here: the SDK's handler
	// unwinds through the unsubscribe path, and writes the completion result
	// the specification asks for as it goes.
	for _, stream := range owned {
		stream.endWith(end)
	}
	return told
}

// closeAll ends every open listen stream.
//
// Called on shutdown, where the alternative is not exiting: the SDK's listen
// handler blocks until its context ends, and nothing else ends it, so a server
// with one open subscription ignored SIGTERM entirely and had to be killed —
// which is a worse outcome than the missing completion result, since a
// supervisor's next step is SIGKILL, possibly mid-write.
//
// Canceling is also how each stream gets its completion result: the SDK writes
// one when its handler's context ends, and application code cannot send one for
// a stream the handler has already acknowledged.
func (s *listenStreams) closeAll() {
	s.mu.Lock()
	open := make([]*listenStream, 0, len(s.streams))
	for stream := range s.streams {
		open = append(open, stream)
	}
	clear(s.streams)
	s.closed = true
	s.mu.Unlock()

	for _, stream := range open {
		stream.endWith(endOfShutdown)
	}
}

// middleware intercepts subscriptions/listen so its handler can be ended
// from outside.
func (s *listenStreams) middleware() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method != methodSubscriptionsListen {
				return next(ctx, method, req)
			}
			// Every listen is armed, not only the ones that can be closed by
			// their URIs stopping. Registration is what makes a stream
			// reachable at shutdown, and a stream nobody can reach is one that
			// blocks the process from exiting. Passing no URIs is what marks a
			// stream as not closable that way: stopped() only ever looks at
			// streams waiting on the URI it was given.
			uris, closableByURI := closableListenURIs(method, req)
			if !closableByURI {
				uris = nil
			}
			streamCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			session, _ := req.GetSession().(*mcp.ServerSession)
			stream, release := s.arm(uris, ownerOfRequest(ctx), session, cancel)
			defer release()

			// The stream travels in the context for every listen, including
			// one that also carries list-changed subscriptions. It answers two
			// questions further down: which method a subscribe is serving, and
			// which stream is holding a watch. The SDK's deferred unsubscribe
			// runs with this same context, so the second answer is still there
			// when the stream is torn down.
			result, err := next(withListenStream(streamCtx, stream), method, req)
			// Here rather than anywhere else because this is the only place the
			// SDK's own result passes through application code, and it is
			// written to the wire the moment this middleware returns. A result
			// of this middleware's own making would be sent only in place of
			// the handler, before anything was acknowledged, so the handler's
			// result is the one a watch-end reason can go on.
			stampWatchEnd(result, stream)
			return result, err
		}
	}
}

// listenStreamKey carries the subscriptions/listen stream a request belongs to.
//
// It serves two purposes at once, both of which come from the SDK giving
// subscriptions/listen and resources/subscribe a single handler.
//
// The first is telling them apart: subscriptionsListen calls SubscribeHandler
// once per resource URI it carries and returns that handler's error before it
// acknowledges anything, so a handler that refuses every subscribe refuses
// subscriptions/listen too, whatever it meant to say.
//
// The second is telling two listens apart. A session may open several, and
// 2026-07-28 makes the listen request the subscription's identity; the SDK's
// own table holds one request ID per session per URI, and the session is what
// the watch manager counts by. So without this, one stream's teardown released
// a watch another stream was still holding.
type listenStreamKey struct{}

// withListenStream records which listen stream a request belongs to.
func withListenStream(ctx context.Context, stream *listenStream) context.Context {
	return context.WithValue(ctx, listenStreamKey{}, stream)
}

// listenStreamOf returns the listen stream a request belongs to, or nil for a
// client's own resources/subscribe.
func listenStreamOf(ctx context.Context) *listenStream {
	stream, _ := ctx.Value(listenStreamKey{}).(*listenStream)
	return stream
}

// isListenSubscribe reports whether this subscribe came from a
// subscriptions/listen request rather than a client's resources/subscribe.
func isListenSubscribe(ctx context.Context) bool {
	return listenStreamOf(ctx) != nil
}

// closableListenURIs reports the resource URIs of a listen request that
// exists only to carry them, and so can be ended when they stop.
func closableListenURIs(method string, req mcp.Request) ([]string, bool) {
	if method != methodSubscriptionsListen {
		return nil, false
	}
	listen, isListen := req.(*mcp.SubscriptionsListenRequest)
	if !isListen || listen.Params == nil || listen.Params.Notifications == nil {
		return nil, false
	}
	wanted := listen.Params.Notifications
	if len(wanted.ResourceSubscriptions) == 0 {
		return nil, false
	}
	if wanted.ToolsListChanged || wanted.PromptsListChanged || wanted.ResourcesListChanged {
		// The stream carries more than these resources; ending it would
		// silently cancel subscriptions that are still perfectly valid.
		return nil, false
	}
	return wanted.ResourceSubscriptions, true
}

// subscriptionShape holds the resource-subscription machinery one configuration
// shape owns: the parts that have to exist before the server, because its
// handlers travel in mcp.ServerOptions, and that are the same for every
// credential the shape serves.
//
// What is deliberately NOT here is the watchers. A watcher polls GitLab with a
// credential, and ADR-0015 makes its first read the authorization check for the
// subscription, so a watcher shared between credentials would poll with
// whichever token happened to create it and hand the result to everybody else.
// Watchers therefore live in a [subscriptionRuntime] per pool entry, which this
// shape mints on demand.
type subscriptionShape struct {
	// opts is the cadence and limits template each runtime is built from.
	opts subscriptions.Options
	// streams is per shape because a listen request belongs to a session on
	// this server, not to a watcher. Each stream records its own owner so a
	// watch stopping only closes that credential's streams.
	streams *listenStreams
	// index is the handler index registration publishes, shared by every
	// runtime because the handlers it names are the shared server's own.
	index *atomic.Pointer[resources.HandlerIndex]
	// stateless records that this server runs on a sessionless HTTP transport,
	// where the legacy subscribe path cannot be honored. See
	// [subscriptionShape.handlers].
	stateless bool
}

// subscriptionRuntime is one credential's watchers on a shared server.
type subscriptionRuntime struct {
	manager  *subscriptions.Manager[*mcp.ServerSession]
	notifier *serverNotifier
	bridge   *sessionBridge
	reader   *resourceReader
}

// close stops every watcher this credential holds, for an entry the pool has
// evicted. A nil runtime is a surface that offers no subscriptions.
func (r *subscriptionRuntime) close() {
	if r == nil {
		return
	}
	r.manager.Close()
}

// newSubscriptionShape builds the machinery behind resources/subscribe,
// or nil when subscriptions are not offered.
//
// Nil is the case whenever the GitLab resources themselves are not
// registered: advertising the capability then would let a client subscribe
// to URIs this server never serves, and every such subscription would be
// refused.
func newSubscriptionShape(
	client *gitlabclient.Client,
	cfg *config.ServerConfig,
	opts subscriptions.Options,
) *subscriptionShape {
	if config.EffectiveCapabilitySurface(cfg.CapabilitySurface) != config.CapabilitySurfaceFull {
		return nil
	}
	// The same redactor rule the MCP spans use, so a poll span and the
	// subscribe span that caused it describe the resource the same way.
	if redactor := telemetryResources(); redactor != nil {
		opts.ResourceAttributes = redactor.ResourceAttributes
	}
	// Every shape shares the process ceiling unless the caller brought a gate
	// of its own, which only a test does: withSubscriptionOptions is how a test
	// gets a ceiling small enough to reach without opening 512 subscriptions.
	if opts.SharedWatchers == nil {
		opts.SharedWatchers = processWatchers
	}
	index := &atomic.Pointer[resources.HandlerIndex]{}
	// Seeded with the unnarrowed index so the machinery behaves exactly as it
	// did before registration exists to narrow it. Registration replaces it
	// with the view that honors --exclude-tools; until then nothing can reach
	// it anyway, because the readiness gate holds resources/subscribe.
	seed := resources.NewHandlerIndex(client)
	index.Store(&seed)
	return &subscriptionShape{
		opts:      opts,
		streams:   newListenStreams(),
		index:     index,
		stateless: cfg.Stateless,
	}
}

// setIndex publishes the handler index registration built, narrowed by the same
// exclusions the tool surface applied.
func (s *subscriptionShape) setIndex(index resources.HandlerIndex) {
	if s == nil {
		return
	}
	s.index.Store(&index)
}

// newRuntime builds one credential's watchers over this shape.
//
// owner is the pool entry's opaque token, stamped into every notification the
// runtime emits and into every listen stream it holds. It is empty on stdio,
// where the process serves one credential.
func (s *subscriptionShape) newRuntime(owner string, client *gitlabclient.Client) *subscriptionRuntime {
	if s == nil {
		return nil
	}
	notifier := &serverNotifier{owner: owner}
	reader := &resourceReader{index: s.index, client: client}
	opts := s.opts
	opts.OnStop = func(uri string, reason error) { s.streams.stoppedFor(owner, uri, reason) }
	manager := subscriptions.New[*mcp.ServerSession](reader, notifier, opts)
	return &subscriptionRuntime{
		manager:  manager,
		notifier: notifier,
		bridge:   newSessionBridge(manager),
		reader:   reader,
	}
}

// handlers adapts the shape to the SDK's handler signatures, or returns a
// nil pair when there is no subscription machinery at all.
//
// They are always produced together because the SDK panics at construction
// if only one of the two is set — a deliberate guard, since a server that
// accepts subscriptions but cannot cancel them would leak watchers.
//
// Each call is routed to the runtime of the pool entry the request belongs to,
// resolved from the request context by the caller-supplied function. A request
// that resolves to nothing is refused rather than served from a default: on a
// shared server the default watches with the unbound client, so serving it
// would mean answering a subscription with a watcher that can never read.
func (s *subscriptionShape) handlers(runtimeFor func(context.Context) *subscriptionRuntime) (
	subscribe func(context.Context, *mcp.SubscribeRequest) error,
	unsubscribe func(context.Context, *mcp.UnsubscribeRequest) error,
) {
	if s == nil {
		return nil, nil
	}
	subscribe = func(ctx context.Context, req *mcp.SubscribeRequest) error {
		runtime := runtimeFor(ctx)
		if runtime == nil {
			return unboundSubscribeError(ctx)
		}
		if s.stateless {
			return runtime.bridge.subscribeUnlessStateless(ctx, req)
		}
		return runtime.bridge.Subscribe(ctx, req)
	}
	unsubscribe = func(ctx context.Context, req *mcp.UnsubscribeRequest) error {
		runtime := runtimeFor(ctx)
		if runtime == nil {
			return unboundSubscribeError(ctx)
		}
		return runtime.bridge.Unsubscribe(ctx, req)
	}
	return subscribe, unsubscribe
}

// errUnboundSubscribe answers a subscription this server cannot attribute to a
// credential.
//
// It is an internal error rather than an invalid request because nothing is
// wrong with what the client asked for: the server failed to resolve which
// pooled credential the request belongs to, which is a wiring defect on this
// side. Failing here rather than watching with the unbound client is the same
// fail-closed choice [github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab.NewUnboundClient]
// makes for tool handlers.
//
// It keeps the noun ("subscription", because that is what was asked for) and
// otherwise says what the tool, resource and prompt surfaces say, clause for
// clause. The clause that nothing was sent is the one that matters and the one
// that had gone missing here: an operator meeting this and one of the others
// should see one fact, not two symptoms of it.
var errUnboundSubscribe = &jsonrpc.Error{
	Code: jsonrpc.CodeInternalError,
	Message: "this subscription could not be attributed to a credential and was not sent to GitLab; " +
		"retry, and report it if it persists",
}

// unboundSubscribeError is [errUnboundSubscribe] for a request that is still
// live, and the reason it ended for one that is not. See
// [toolutil.UnattributedRequestErrorFor], which decides the same question for
// the other three surfaces.
func unboundSubscribeError(ctx context.Context) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return errUnboundSubscribe
}

// ErrStatelessSubscribe explains why a legacy subscription cannot be
// honored on a sessionless transport. It is a *jsonrpc.Error so the wire
// carries a deliberate code: a plain error would reach the client as code
// 0, which generic clients render as "unknown error". -32601 would be
// wrong — the server does support subscriptions, just not via the
// session-era method on this transport — so the refusal is classified as
// an invalid request for the session state it arrived in.
var errStatelessSubscribe = &jsonrpc.Error{
	Code: jsonrpc.CodeInvalidRequest,
	Message: "resources/subscribe cannot be honored in stateless HTTP mode, because the session ends " +
		"with the request that created it and there is no stream left to notify on; " +
		"use protocol 2026-07-28 (subscriptions/listen), or run the server with --stateless=false",
}

// subscribeUnlessStateless refuses a legacy subscribe that this transport
// could never deliver on, and only that one.
//
// The capability itself stays advertised, because the SDK requires it for
// the 2026-07-28 subscriptions/listen path, which works in stateless mode
// precisely because the subscription IS an open request. What cannot work
// is the older resources/subscribe: the SDK gives each stateless POST its
// own session and closes it when the POST returns, so the subscription the
// server just acknowledged would be cancelled microseconds later — after
// having spent a GitLab round-trip on the authorization read. Refusing says
// so, where accepting would leave the client waiting forever for a
// notification with nowhere to go.
//
// The mark is what makes that distinction possible. Refusing unconditionally
// looked equivalent and was not: the SDK routes a listen's resource URIs
// through this same handler and returns the first error before acknowledging
// anything, so the refusal reached every listen carrying a resource — which
// is to say the whole feature, on the default configuration, while the
// handshake went on advertising resources.subscribe. A mixed listen was worse
// still: its list-changed half died with the resource half.
func (b *sessionBridge) subscribeUnlessStateless(ctx context.Context, req *mcp.SubscribeRequest) error {
	if isListenSubscribe(ctx) {
		return b.Subscribe(ctx, req)
	}
	return errStatelessSubscribe
}

// streamRegistry returns the registry that can end this server's open
// subscriptions/listen requests, building a standalone one when there is no
// subscription runtime at all.
//
// A server without a runtime still needs one. Whether resource subscriptions
// are offered is what the capability surface decides; whether a stream the SDK
// is already holding can be closed is not. The SDK acknowledges a listen
// carrying only list-changed notifications on every surface (the go-sdk client
// opens one by itself at connect time whenever it registers a list-changed
// handler), and it keeps that request open until the handler's context ends.
// Nothing else ends it.
//
// So wiring the registry beside the runtime left --capability-surface=minimal
// with open streams nobody could reach: SIGTERM was answered by the full
// [httpShutdownTimeout] of waiting, then "http server shutdown: context
// deadline exceeded" and exit 1, with the streams never getting their
// completion result either. Since [shutdownHTTPServer] the same bug would end
// in a forced close rather than that error, so what gives it away is the delay
// and the missing completion results, which is what the tests assert on. The
// per-credential and per-process ceilings on open streams reduce how many can
// pile up and do not change that outcome for the ones that do.
func (s *subscriptionShape) streamRegistry() *listenStreams {
	if s == nil {
		return newListenStreams()
	}
	return s.streams
}

// attach installs the middlewares the subscription machinery needs on the
// shared server, arranges for shutdown to reach the open listen streams, and
// returns the registry holding them.
//
// The registry is returned because eviction needs it as much as shutdown does:
// a credential the pool drops has to have its own streams ended, and on the
// minimal capability surface there is no shape to hold that registry, only the
// standalone one built here.
//
// The stream-registry half runs even on a nil shape, which is why this is not
// the usual early return: see [subscriptionShape.streamRegistry].
//
// The server is not stored here any more. A notifier belongs to one credential
// and is created with its runtime, so [subscriptionShape.attachRuntime] is what
// points each one at the server it sends through.
func (s *subscriptionShape) attach(ctx context.Context, server *mcp.Server, runtimeFor func(context.Context) *subscriptionRuntime) *listenStreams {
	streams := s.streamRegistry()
	middlewares := make([]mcp.Middleware, 0, 2)
	if s != nil {
		// Traffic on a session is the only evidence this server gets that
		// a subscriber is still there, so it is what holds the watchers at
		// full speed. Which watchers depends on the request's credential.
		middlewares = append(middlewares, renewOnActivity(runtimeFor))
	}
	middlewares = append(middlewares, streams.middleware())

	// Shutdown has to reach the open listen streams, and nothing else does:
	// their handlers block on contexts derived from each session, which the
	// SDK does not end while it is waiting for those same handlers to return.
	go func() {
		<-ctx.Done()
		streams.closeAll()
	}()
	server.AddReceivingMiddleware(middlewares...)
	return streams
}

// renewOnActivity returns middleware that keeps a session's subscriptions
// at full speed for as long as that session is being used.
//
// A subscription's lease is really a proxy for "is anyone still there", and
// the only evidence of that this server ever gets is traffic. Renewing on
// any request — not on reads of the watched URI — is deliberate: a watcher
// only speaks up when something actually changed, so a quiet resource
// produces no notification and no re-read, and a URI-scoped renewal would
// let the watch slow down during precisely the wait its subscriber cares
// about.
// The manager is resolved per request rather than captured: on a shared server
// the watchers belong to the request's own pool entry, and renewing another
// credential's leases because this one is busy would defeat the lease entirely.
func renewOnActivity(runtimeFor func(context.Context) *subscriptionRuntime) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, req)
			runtime := runtimeFor(ctx)
			if runtime == nil {
				return result, err
			}
			manager := runtime.manager
			// Renewing after the handler rather than before it is what
			// keeps the watcher cap workable: a subscribe request is
			// itself activity, so renewing first would un-demote every
			// watcher a fraction of a second before that same request
			// looked for a demoted one to evict, and the eviction could
			// never fire. Renewing afterwards means the request still
			// counts, but only once it has had its slot.
			if session, ok := activeSession(method, req); ok {
				manager.RenewAll(session)
			}
			return result, err
		}
	}
}

// activeSession reports the session a request proves is still being used,
// or false when the request is not evidence of that.
func activeSession(method string, req mcp.Request) (*mcp.ServerSession, bool) {
	if !isClientActivity(method) || req == nil {
		return nil, false
	}
	session, ok := req.GetSession().(*mcp.ServerSession)
	return session, ok
}

// isClientActivity reports whether a method means a client is still working
// through this session.
//
// Keep-alive traffic and the handshake do not count: a ping proves a socket
// is open, not that anyone is waiting on the other end of it, and treating
// it as activity would make the lease unreachable for any connected client
// — which is the same as having no lease at all.
func isClientActivity(method string) bool {
	switch method {
	case "ping", "initialize":
		return false
	}
	return !strings.HasPrefix(method, "notifications/")
}

// serverOption adjusts how [createServer] builds a server, for the few
// knobs that are not part of the user-facing configuration.
type serverOption func(*serverSettings)

// serverSettings holds those knobs. The zero value is what production runs
// on: every field falls back to its package's own defaults.
type serverSettings struct {
	subscriptions subscriptions.Options
	// credentials is the registry the per-request credential binding reads.
	// Nil in stdio mode and in every test that builds a server directly, where
	// the server's own client is the answer and nothing is shared.
	credentials *credentialStates
	// sessions records which credential each session belongs to, and filters
	// notification delivery by it. Nil wherever credentials is nil.
	sessions *sessionOwners
	// keepAlive overrides the server-initiated ping interval. Nil leaves the
	// transport default in place; a pointer to zero disables the ping.
	keepAlive *time.Duration
	// transport names how this server is spoken to, for the
	// network.transport attribute on every span and measurement. The
	// convention's note fixes the vocabulary rather than leaving it to taste:
	// "pipe" for stdio, "tcp" for HTTP. Empty omits the attribute, which is
	// what the server-card build wants: it drives an in-memory session that is
	// neither.
	transport string
	// identity carries the one caller identity stdio resolves at startup into
	// request contexts, once it has been resolved. Nil everywhere else: HTTP
	// resolves an identity per request from the credential that request
	// carried.
	identity *deferredIdentity
}

// withKeepAlive overrides the server keepalive interval for this server.
func withKeepAlive(d time.Duration) serverOption {
	return func(s *serverSettings) { s.keepAlive = &d }
}

// withTransport records how this server is reached, for telemetry.
//
// Passed explicitly rather than inferred from some other field that happens to
// distinguish the transports today. Deriving one fact from an unrelated one is
// how an attribute starts lying after a refactor nobody connected to it.
func withTransport(name string) serverOption {
	return func(s *serverSettings) { s.transport = name }
}

// withSharedCredentials makes this server one that many credentials are served
// by, binding each request to the pool entry that authenticated it.
//
// It is what turns the server from "one credential's" into "one configuration
// shape's": every per-credential decision the server used to make by capture
// (the client, the watchers, the rate-limit bucket, the listen ceiling, the
// session's owner) is made per request instead.
func withSharedCredentials(states *credentialStates, sessions *sessionOwners) serverOption {
	return func(s *serverSettings) {
		s.credentials = states
		s.sessions = sessions
	}
}

// withDeferredIdentity installs the overlay that puts the stdio caller's
// identity into request contexts once startup has resolved it.
//
// Only stdio passes this, and only because stdio now answers requests before
// it has asked GitLab who the token belongs to.
func withDeferredIdentity(identity *deferredIdentity) serverOption {
	return func(s *serverSettings) { s.identity = identity }
}

func newServerSettings(opts []serverOption) serverSettings {
	var settings serverSettings
	for _, opt := range opts {
		opt(&settings)
	}
	return settings
}

// withSubscriptionOptions overrides the resource-subscription manager's
// polling cadence and limits.
//
// Only tests pass this. Production polls on intervals derived from GitLab's
// rate limits — fifteen seconds between reads, five at the floor — which is
// far longer than a test can reasonably wait for a notification. Threading
// it through as an option rather than a package-level variable keeps the
// production defaults immutable and scopes the override to one server, so
// tests running in parallel cannot change each other's cadence.
func withSubscriptionOptions(opts subscriptions.Options) serverOption {
	return func(settings *serverSettings) { settings.subscriptions = opts }
}

// Concurrency ceilings on open subscriptions/listen streams.
//
// A listen is a request the client leaves open, and the SDK holds its handler
// on <-ctx.Done() for the lifetime of the connection: a blocked goroutine, an
// ephemeral session and transport, and a file descriptor each. Nothing bounded
// how many one caller could open. MaxWatchers reads like the valve for this
// and is not: it counts resource watchers created through manager.Subscribe,
// so a listen asking only for list-changed notifications creates none, and one
// carrying a resource joins an existing watcher's subscriber set without a cap
// check either. Measured at 2000 concurrent streams on one token: 2007 file
// descriptors and 55 to 100 KB retained per stream, roughly tenfold what the
// idle connection underneath already costs. With a container RLIMIT_NOFILE of
// 1024, about a thousand held streams stop the process accepting anything.
//
// Two ceilings, because one is not enough in either direction. Per credential
// is per pool entry, which is per token and instance, and bounds what one
// credential holds open; it multiplies by however many tokens a caller holds,
// so the process-wide one is what bounds the process. Both are generous next
// to any real client, which opens a handful.
const (
	maxListenStreamsPerCredential = tenancy.ListenStreamsPerCredential // register row HLD-001
	maxListenStreamsPerProcess    = tenancy.ListenStreamsPerProcess    // register row HLD-002
)

// maxListenStreamsEnv overrides the per-credential ceiling. Zero disables it,
// which leaves the process-wide one in place. --max-listen-streams writes it
// on either transport (envBackedFlags), so a flag and the variable are one
// setting with one reader.
const maxListenStreamsEnv = "GITLAB_MCP_MAX_LISTEN_STREAMS"

// maxListenStreamsSetting is the same variable without its prefix, the name
// [config.TrimmedGetenv] reads it under (issue 957); the warning names the
// variable in full, as an operator exports it.
const maxListenStreamsSetting = "MAX_LISTEN_STREAMS"

// listenCounter counts open streams against a ceiling.
type listenCounter struct {
	open atomic.Int64
	// credentialHash is the handle of the pooled credential whose streams
	// this counts ([serverpool.Entry.CredentialHash]), which the refusal of a
	// stream past that credential's ceiling names it by (issue 1780). Empty
	// for the process-wide counter and for a credential no pool entry holds,
	// the one a stdio process serves.
	credentialHash string
}

// acquire takes a slot, or reports that the ceiling is reached. A
// non-positive limit means no ceiling, and the slot is still counted.
//
// Counting and capping are two jobs, and this counter does both: the cap
// refuses a stream, and the count is the only evidence that a credential is
// holding one open, which is what keeps it from being idle-swept. Skipping the
// increment when no cap is configured used to switch both off at once, so
// removing the ceiling quietly made every listening credential look quiet and
// evictable. That is the opposite of what removing a ceiling asks for.
func (c *listenCounter) acquire(limit int) bool {
	// A nil counter is a request nothing could attribute to a credential. It is
	// let through here and stopped by the process-wide ceiling, which is the
	// one that actually bounds the process.
	if c == nil {
		return true
	}
	if held := c.open.Add(1); limit > 0 && held > int64(limit) {
		c.open.Add(-1)
		return false
	}
	return true
}

// release gives a slot back, and is paired with every acquire that returned
// true, ceiling or none.
func (c *listenCounter) release() {
	if c == nil {
		return
	}
	c.open.Add(-1)
}

// count is how many slots are currently held.
func (c *listenCounter) count() int64 {
	if c == nil {
		return 0
	}
	return c.open.Load()
}

// listenLimits bounds concurrent subscriptions/listen streams for one
// credential and for the process it runs in.
//
// The per-credential counter is not a field: one server now answers for every
// credential of a configuration shape, so a counter captured here would be one
// budget shared by every tenant and the first to fill it would refuse the rest.
// The middleware resolves the counter of the request's own pool entry instead.
type listenLimits struct {
	perCredential int
	perProcess    int
	processOpen   *listenCounter
}

// processListenStreams is the ceiling shared by every server this process
// builds. In HTTP mode one server serves each configuration shape and every
// credential keeps its own counter on its pool entry, so that counter alone
// would multiply by however many tokens the caller holds.
var processListenStreams = &listenCounter{}

// maxWatchersPerProcess bounds concurrent resource watchers across every
// credential this process serves, as maxListenStreamsPerProcess bounds streams.
//
// It is the same number for a reason that is worth one sentence rather than a
// subtraction: a pool entry counts as busy when it holds a listen stream or a
// watcher, both of which are now bounded process-wide, so at rest the number of
// busy entries cannot exceed the sum, and --max-http-clients above 1024 makes
// the pool's busy eviction fallback unreachable on both transports. Two
// different numbers would make that rule two sentences and an arithmetic step.
//
// It is generous next to any real client: 512 watchers is more than fifty
// credentials at the per-credential cap of ten, or 512 credentials watching one
// resource each, where a real client watches a handful. And it is affordable,
// because a watcher is a goroutine, a timer, a 32 byte digest and a subscriber
// set, plus one request per interval: 512 of them at the five second floor is
// about 102 outbound requests a second from this process, and about 34 at the
// fifteen second base. Nothing changes per credential, where
// [subscriptions.Options.MaxWatchers] holds one credential to ten watchers, so
// to two requests a second at the floor, all of the 120 a minute a throttled
// self-managed instance gives one user, and a second credential doubles that.
//
// Like the stream ceiling it is deliberately not configurable, and for the same
// reason: the per-credential number multiplies by however many credentials a
// caller holds, so only this one bounds the process, and an operator who can
// raise it can undo the bound. The lever an operator does have is
// --max-http-clients.
const maxWatchersPerProcess = tenancy.WatchersPerProcess // register row HLD-004

// processWatchers is the watcher ceiling every subscription shape shares. It is
// a value the shape injects rather than state internal/subscriptions holds,
// because that package knows nothing about the process it runs in.
var processWatchers = subscriptions.NewWatcherGate(maxWatchersPerProcess)

// listenLimitsFromEnv builds the ceilings for one server, reading the
// per-credential override and sharing the process-wide counter.
//
// A bad value warns rather than refusing startup, for the same reason the
// stdio line limit does: a mistyped number should not take the client down
// with it.
func listenLimitsFromEnv() listenLimits {
	limits := listenLimits{
		perCredential: maxListenStreamsPerCredential,
		perProcess:    maxListenStreamsPerProcess,
		processOpen:   processListenStreams,
	}
	raw := config.TrimmedGetenv(maxListenStreamsSetting)
	if raw == "" {
		return limits
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		slog.Warn("listen stream limit could not be parsed; using the default",
			"variable", maxListenStreamsEnv, "value", config.NotShown, "default", maxListenStreamsPerCredential)
		return limits
	}
	limits.perCredential = value
	return limits
}

// middleware refuses a subscriptions/listen once either ceiling is reached,
// and holds a slot for as long as the stream is open.
//
// It is installed on EVERY server, unconditionally, rather than beside the
// rest of the subscription machinery: under --capability-surface=minimal the
// subscription runtime is nil while the SDK still acknowledges and holds a
// list-changed listen. A cap that is absent on one configuration is not a cap.
// The same reasoning is why [subscriptionRuntime.attach] installs the stream
// registry on a nil runtime as well: a ceiling on how many streams may exist is
// not a way to end the ones that do.
//
// Refusing with a retry-later code rather than closing the stream is
// deliberate: the request is well formed and a retry later can succeed. Which
// code depends on whose ceiling refused it (issue 956): a caller past its own
// holds too many, and one past the process's is refused because the server
// cannot open another stream for anybody right now.
func (l listenLimits) middleware(counterFor func(context.Context) *listenCounter) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method != methodSubscriptionsListen {
				return next(ctx, method, req)
			}
			credential := counterFor(ctx)
			if !credential.acquire(l.perCredential) {
				return nil, l.tooMany(ctx, l.perCredential, credential.credentialHash)
			}
			defer l.releaseCredential(credential)
			if !l.processOpen.acquire(l.perProcess) {
				return nil, l.full(ctx, l.perProcess)
			}
			defer l.releaseProcess()
			return next(ctx, method, req)
		}
	}
}

// releaseCredential and releaseProcess give back the slot acquire took, which
// it takes whether or not a ceiling is configured: the count is what says a
// credential is busy, and only the refusal depends on the limit.
func (l listenLimits) releaseCredential(counter *listenCounter) {
	counter.release()
}

func (l listenLimits) releaseProcess() {
	l.processOpen.release()
}

// tooMany is the refusal of a listen past its caller's own ceiling. It says
// the caller holds too many and what to do about it, with 429's code, and
// names the ceiling and its number so an operator reading the client's error
// knows which setting to raise. The line names the credential by its handle
// when a pool entry holds it, as every pool line about that entry does, and
// names none on stdio, where the process serves one credential.
func (l listenLimits) tooMany(ctx context.Context, limit int, handle string) error {
	args := []any{"scope", "per-credential", "limit", limit}
	if handle != "" {
		args = append(args, telemetry.LogFieldCredentialHash, handle)
	}
	slog.WarnContext(ctx, "subscriptions/listen refused: too many open streams", args...)
	return &jsonrpc.Error{
		Code: codeTooManyRequests,
		Message: fmt.Sprintf(
			"too many open subscriptions/listen streams (per-credential limit %d); close one and retry", limit,
		),
	}
}

// full is the refusal of a listen past the process's ceiling. The caller may
// hold no stream at all, so it is told the server cannot open another right
// now, with 503's code, rather than that it holds too many; the ceiling and its
// number are named as tooMany names its own, and the one bit that gives away,
// that the process is at its bound, is what INV-019 accepts for a bound keyed
// on the process.
func (l listenLimits) full(ctx context.Context, limit int) error {
	slog.WarnContext(ctx, "subscriptions/listen refused: too many open streams",
		"scope", "server-wide", "limit", limit)
	return &jsonrpc.Error{
		Code: codeUnavailable,
		Message: fmt.Sprintf(
			"the server cannot open another subscriptions/listen stream now (server-wide limit %d); retry later", limit,
		),
	}
}
