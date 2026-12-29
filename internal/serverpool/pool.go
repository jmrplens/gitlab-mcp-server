// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package serverpool

import (
	"container/list"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sync/singleflight"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/telemetry"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tenancy"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actiongrants"
)

// ServerFactory creates a fully configured [*mcp.Server] with all tools,
// resources, and prompts registered for the given GitLab client and per-entry
// configuration.
// This is provided by the caller to decouple pool management from
// registration logic.
type ServerFactory func(client *gitlabclient.Client, cfg *config.ServerConfig) (*mcp.Server, error)

// Entry is one pooled credential: a GitLab client, the configuration resolved
// for it, the user it belongs to, and the MCP server that serves it.
//
// The server is deliberately not the entry's own. Since one server is built per
// configuration shape and shared by every credential that hashes to it, the same
// [*mcp.Server] answers for many entries, and a caller that holds only that
// pointer can no longer say which credential a request belongs to. Everything
// that used to be keyed on the server — the tag its sessions carry, the
// subscription watchers, the rate-limit bucket, the caller identity — is keyed
// on the entry instead, and [Entry.Owner] is the opaque name it goes by.
type Entry struct {
	server        *mcp.Server
	client        *gitlabclient.Client
	serverConfig  *config.ServerConfig
	identity      UserIdentity
	owner         string
	element       *list.Element
	createdAt     time.Time
	lastValidated time.Time
	lastUsed      time.Time
	// rejected is set the moment GitLab has refused this entry's credential,
	// by a 401 on a call that named the credential or by the probe that
	// confirmed a 401 naming nothing, before the eviction that follows has
	// taken the lock, so a request that finds the entry in between rebuilds
	// instead of reusing a credential GitLab has already refused.
	rejected atomic.Bool
	// lastConfirmProbe is when this entry last claimed the right to confirm a
	// 401 that named no cause, as the [time.Now] reading the claim was made
	// at, monotonic reading included, and nil until the first.
	// It is apart from lastValidated on purpose: that one is set when the entry
	// is built, on every successful revalidation and by a confirmation GitLab
	// accepted ([ServerPool.keepConfirmedEntry]), so measuring the window
	// from it would skip the confirmation of every refusal in the first
	// window after either, which is where a token deleted in the meantime is
	// most likely to be refused first. See [Entry.claimConfirmation].
	lastConfirmProbe atomic.Pointer[time.Time]
	// token is what the self endpoint, or the OAuth verifier, said about the
	// entry's credential: the token's kind, and for a fine-grained token that
	// may read its grant, the id the grant is re-read by on each accepted
	// revalidation. It is set when the entry is built, and replaced once by
	// the revalidation that first learns the kind of a token whose kind was
	// unknown ([redetectKind]), which is why it is read and written under
	// tokenMu once the entry is published ([Entry.tokenFacts]). The id is
	// never logged.
	token   gitlabclient.TokenFacts
	tokenMu sync.Mutex
	// rereadKept is set the first time a revalidation's re-read of a
	// fine-grained token kept its authority, so the reason is logged once per
	// entry and not on every round.
	rereadKept atomic.Bool
	// rememberBelowMinimum hands the entry's own instance and credential to
	// the record [ServerPool.RememberBelowMinimum] installed, when GitLab has
	// said the credential is below the admission minimum. It closes over the
	// token the entry's client already holds, so the entry keeps no second
	// copy anywhere a log line or a dump could reach, and it is set when the
	// entry is built.
	rememberBelowMinimum func()
	// credentialHash is [CredentialHash] of the entry's credential, so that
	// every line the pool writes about the entry, from its build to the line
	// that ends it, names it by the one handle ([entryLogArgs]). It is
	// computed when the entry's build starts, before anything can observe it,
	// and never changed. Holding it keeps no credential material: it is the
	// keyed digest those lines write, and the key never leaves the process.
	// It is not the pool key, an unkeyed digest of the token and URL that is
	// never logged.
	credentialHash string
	// provisional is set while the instance has to be asked again (register
	// row AUT-010): a step of the tier probe GitLab did not answer could raise
	// the tier the entry serves, or nothing said which build of GitLab the
	// instance runs. Nil once both were read, and under --tier once the build
	// was. It is set before the entry is published, and read and written
	// under p.mu afterwards.
	provisional *provisionalTier
}

// entrySeed is what an entry carries for its credential rather than for the
// shape it is served on: what a build learned, and what a replacement on
// another tier's shape keeps ([ServerPool.replaceTier]).
type entrySeed struct {
	client *gitlabclient.Client
	// identity is what a replacement keeps; a build leaves it zero and
	// resolves it once the entry is assembled, so the lines saying the user
	// could not be resolved name the entry ([resolveIdentity]).
	identity             UserIdentity
	token                gitlabclient.TokenFacts
	credentialHash       string
	rememberBelowMinimum func()
}

// assembleEntry returns an entry serving seed's credential from server, as cfg
// configures it, under an owner of its own. A build and a replacement both
// assemble their entry here, so a field an entry carries for its credential is
// set in one place and a replacement cannot leave it behind.
func assembleEntry(seed entrySeed, server *mcp.Server, cfg *config.ServerConfig) *Entry {
	return &Entry{
		server:       server,
		client:       seed.client,
		serverConfig: cfg,
		identity:     seed.identity,
		// Minted before anything can observe the entry, and never again: see
		// [Entry.Owner] for why it is random rather than derived.
		owner:                rand.Text(),
		credentialHash:       seed.credentialHash,
		token:                seed.token,
		rememberBelowMinimum: seed.rememberBelowMinimum,
	}
}

// seed returns what e carries for its credential, its token's facts read
// under the lock they are written under.
func (e *Entry) seed() entrySeed {
	return entrySeed{
		client:               e.client,
		identity:             e.identity,
		token:                e.tokenFacts(),
		credentialHash:       e.credentialHash,
		rememberBelowMinimum: e.rememberBelowMinimum,
	}
}

// Server returns the MCP server serving this entry, which may be shared with
// every other entry of the same configuration shape.
func (e *Entry) Server() *mcp.Server {
	if e == nil {
		return nil
	}
	return e.server
}

// Client returns the GitLab client carrying this entry's credential.
func (e *Entry) Client() *gitlabclient.Client {
	if e == nil {
		return nil
	}
	return e.client
}

// Config returns the configuration resolved for this entry: the process
// settings, plus the instance, tier and token-scope narrowing discovered when
// it was built.
func (e *Entry) Config() *config.ServerConfig {
	if e == nil {
		return nil
	}
	return e.serverConfig
}

// Identity returns the GitLab user behind this entry's credential, whose zero
// value means the lookup did not succeed.
func (e *Entry) Identity() UserIdentity {
	if e == nil {
		return UserIdentity{}
	}
	return e.identity
}

// Owner returns the opaque token naming this entry.
//
// It is minted here, from [crypto/rand.Text], and is never derived from the
// credential, the user or the instance: it travels in the `_meta` of a
// resource-updated notification so a shared server can tell whose watcher
// produced it, and anything derived from the credential would be a credential
// on the wire. It is unique per entry and per process, so a rebuilt entry for
// the same token is a different owner, which is what makes eviction forget the
// sessions that belonged to the entry that is gone.
func (e *Entry) Owner() string {
	if e == nil {
		return ""
	}
	return e.owner
}

// CredentialHash returns the handle every line the pool writes about this
// entry names its credential by ([CredentialHash] of it), so a line written
// about the same credential outside the pool can name it the same way under
// [telemetry.LogFieldCredentialHash] (issue 1780). It is the keyed digest
// those lines carry and never the token, and the empty string on a nil entry.
func (e *Entry) CredentialHash() string {
	if e == nil {
		return ""
	}
	return e.credentialHash
}

// tokenFacts returns what the entry knows of its token, read under the lock
// the revalidation that learns a token's kind writes it under.
func (e *Entry) tokenFacts() gitlabclient.TokenFacts {
	e.tokenMu.Lock()
	defer e.tokenMu.Unlock()
	return e.token
}

// setTokenFacts replaces what the entry knows of its token.
func (e *Entry) setTokenFacts(facts gitlabclient.TokenFacts) {
	e.tokenMu.Lock()
	defer e.tokenMu.Unlock()
	e.token = facts
}

// UserIdentity is the GitLab user a pooled credential belongs to.
//
// It is resolved once when the entry is built, alongside tier and scope
// discovery, and then answers for every request that reuses the entry. The
// zero value means the lookup did not succeed — an instance that refuses
// /user to this token, say — which callers must treat as "unknown", never as
// "anonymous".
type UserIdentity struct {
	UserID   string
	Username string
}

// Resolved reports whether the identity was actually determined.
func (u UserIdentity) Resolved() bool { return u.UserID != "" }

// defaultMaxSize is the fallback number of HTTP client sessions retained when
// the operator does not configure a pool size, the register's as config's is.
const defaultMaxSize = tenancy.PoolSize // register row POL-001

// DefaultRevalidateInterval is the default period between token re-validation
// checks via a lightweight GitLab API call.
const DefaultRevalidateInterval = tenancy.RevalidateInterval // register row ADM-009

// DefaultIdleTimeout is how long an entry may go unused before the pool
// reclaims it. Without it an abandoned entry survives until enough distinct
// token+URL pairs push it out of the LRU, holding a fully registered server
// and drawing a revalidation ping against GitLab every interval, forever.
const DefaultIdleTimeout = tenancy.PoolIdleTimeout // register row POL-004

// DefaultMaxCredentialAge is the longest an entry keeps serving on the
// strength of a credential check made that long ago.
//
// It exists because nothing else bounds the window between an operator
// revoking a token and this server ceasing to answer for it. An entry is
// verified once, when it is built; the fast path then returns it and refreshes
// lastUsed with no re-verification, so an entry in continuous use never idles
// out. Periodic revalidation normally keeps the window at the revalidation
// interval, but --revalidate-interval 0 is a documented, supported setting,
// and with it off an actively used entry survived for the life of the process.
// This is the floor under that: whatever the operator turns off, a credential
// is re-checked at least this often, because the entry is rebuilt from scratch
// and the rebuild runs [verifyCredential].
//
// What survives inside the window is the *surface* — initialize, tools/list,
// the catalog, the resource and prompt listings — not the tenant's data,
// since every tool call forwards the token and GitLab answers 401 the moment
// it dies. An hour bounds that disclosure while costing at most one rebuild
// per hour per active credential.
const DefaultMaxCredentialAge = tenancy.CredentialMaxAge // register row ADM-008

// maxCredentialAgeCeiling is the largest value [WithMaxCredentialAge] honors.
// A ceiling that can be set arbitrarily high is not a ceiling; this is the
// same upper bound the --revalidate-interval flag already documents.
const maxCredentialAgeCeiling = tenancy.CredentialMaxAgeCeiling // register row ADM-008

// idleSweepDivisor sets the sweep cadence as a fraction of the idle timeout,
// bounded below by idleSweepMinInterval so a small timeout cannot turn the
// sweep into a hot loop.
//
// The floor is the part worth stating plainly: an entry outlives its timeout by
// at most a quarter of it only while that quarter is longer than the floor,
// which means from a four-minute timeout upwards. Below that the floor
// dominates, and an entry configured to expire after a second can still be
// held for up to a minute. That is a deliberate trade — the sweep costs a lock
// and a walk of every entry — but it is not what "a quarter of the timeout"
// suggests on its own.
const (
	idleSweepDivisor     = tenancy.PoolIdleSweepDivisor // register row POL-004
	idleSweepMinInterval = tenancy.PoolIdleSweepFloor   // register row POL-004
)

// Metrics holds operational counters for the [ServerPool]. All counters are
// monotonically increasing and use lock-free atomic increments.
type Metrics struct {
	Hits   atomic.Int64
	Misses atomic.Int64
	// Evictions is the legacy total, and it overlaps SizeEvictions,
	// BusyEvictions, InvalidEvictions and RebuildEvictions rather than
	// complementing them: it counts all four together and always has. Keep it
	// for the callers and assertions that already read it, and never export it
	// as a series beside the four, which would double every eviction it covers.
	Evictions atomic.Int64
	// SizeEvictions and BusyEvictions split size pressure by what it took.
	// SizeEvictions counts the ordinary case, where the scan found an entry
	// doing no work of its own; BusyEvictions counts the fallback, where every
	// pooled entry was busy and the least recently used of them went anyway.
	// The second is the one an operator wants to see, because it is the only
	// path that ends a subscription somebody is waiting on.
	SizeEvictions atomic.Int64
	BusyEvictions atomic.Int64
	// InvalidEvictions counts entries dropped by [ServerPool.evictByKey], which
	// is the periodic revalidation finding that GitLab now refuses the
	// credential.
	InvalidEvictions atomic.Int64
	// RebuildEvictions counts entries dropped because a configuration shape's
	// catalog registration failed, taking every credential pointing at it:
	// [ServerPool.EvictServer] for the entries already pooled when the failure
	// landed, and [ServerPool.dropRefusedEntry] for one inserted after it,
	// which the insert callback refuses.
	RebuildEvictions       atomic.Int64
	IdleEvictions          atomic.Int64
	RevalidationsFailed    atomic.Int64
	RevalidationsSucceeded atomic.Int64
	// RevalidationsTransient counts revalidation rounds that could not reach
	// a verdict — the instance was unreachable, or answered 5xx — and left
	// the entry in place. Separated from RevalidationsFailed so an operator
	// can tell "tokens are being revoked" from "GitLab was down for a
	// minute", which used to look identical and evict the same way.
	RevalidationsTransient atomic.Int64
	// StaleCredentialEvictions counts entries dropped because their
	// credential had not been checked within [DefaultMaxCredentialAge].
	StaleCredentialEvictions atomic.Int64
	// RejectedCredentialEvictions counts entries dropped because GitLab
	// refused their credential on a call: a 401 that named the credential, or
	// a 401 that named nothing and that the credential probe then confirmed.
	// The token was revoked, expired or deleted while the entry was live, and
	// the first refused data call is the signal rather than the next periodic
	// check. A token carrying neither api nor read_api, which the GraphQL
	// endpoint answers with such a 401, is refused at admission whenever its
	// scopes can be read (issue 952), so it reaches this counter only when
	// they could not be, before a revalidation learns them. A permission refusal answered with
	// 401 is not counted here, since the probe finds the credential accepted;
	// see UnauthorizedKept.
	RejectedCredentialEvictions atomic.Int64
	// BelowMinimumEvictions counts entries dropped because GitLab said their
	// credential is below the admission minimum once the entry was serving
	// ([CauseBelowMinimum]). A credential found below it at admission builds
	// no entry and is counted by nothing here.
	BelowMinimumEvictions atomic.Int64
	// UnauthorizedKept counts 401s that named no cause and after which the
	// credential probe found GitLab still accepting the credential, so the
	// entry was kept. Each is a permission refusal GitLab answered with 401
	// rather than 403, and before the probe each one ended a valid credential's entry.
	//
	// It is read in the snapshot and exported nowhere else, like
	// RevalidationsTransient: it is not an eviction, so it belongs to none of
	// the series the eviction reason attribute splits.
	UnauthorizedKept atomic.Int64
	// TierResolvedEvictions counts entries replaced because the re-detection
	// of their provisional tier resolved another one ([CauseTierResolved]):
	// the credential is kept and served on the shape of that tier. Like the
	// below-minimum and rejected-credential counters it is not part of the
	// legacy Evictions total.
	TierResolvedEvictions atomic.Int64
	// TierRedetections counts the re-detections of provisional tiers the
	// sweep ran (register row AUT-010), whatever they concluded. It is read in
	// the snapshot alone, like UnauthorizedKept: it is no eviction. A figure
	// that keeps climbing with no tier_resolved beside it is an instance whose
	// tier probe keeps going unanswered.
	TierRedetections atomic.Int64
}

// Snapshot is a point-in-time copy of pool [Metrics] plus current state.
// Safe for JSON serialization and cross-goroutine use.
type Snapshot struct {
	Hits   int64 `json:"hits"`
	Misses int64 `json:"misses"`
	// Evictions is the legacy total described on [Metrics.Evictions]: it
	// overlaps SizeEvictions, BusyEvictions, InvalidEvictions and
	// RebuildEvictions, so a reader graphing the four must leave this one out.
	Evictions int64 `json:"evictions"`
	// SizeEvictions and BusyEvictions split size pressure by whether the entry
	// it took was doing work of its own. See [Metrics.SizeEvictions].
	SizeEvictions int64 `json:"size_evictions"`
	BusyEvictions int64 `json:"busy_evictions"`
	// InvalidEvictions counts entries dropped when revalidation found GitLab
	// refusing the credential; RebuildEvictions counts entries dropped with a
	// configuration shape whose registration failed.
	InvalidEvictions         int64 `json:"invalid_evictions"`
	RebuildEvictions         int64 `json:"rebuild_evictions"`
	IdleEvictions            int64 `json:"idle_evictions"`
	RevalidationsFailed      int64 `json:"revalidations_failed"`
	RevalidationsSucceeded   int64 `json:"revalidations_succeeded"`
	RevalidationsTransient   int64 `json:"revalidations_transient"`
	StaleCredentialEvictions int64 `json:"stale_credential_evictions"`
	// RejectedCredentialEvictions counts entries dropped because GitLab
	// refused their credential on a call, by a 401 naming it or by a 401 the
	// credential probe then confirmed.
	RejectedCredentialEvictions int64 `json:"rejected_credential_evictions"`
	// BelowMinimumEvictions counts entries dropped because GitLab said their
	// credential is below the admission minimum. See
	// [Metrics.BelowMinimumEvictions].
	BelowMinimumEvictions int64 `json:"below_minimum_evictions"`
	// UnauthorizedKept counts 401s that named no cause after which the
	// credential probe found the credential still accepted, and the entry was
	// kept. See [Metrics.UnauthorizedKept].
	UnauthorizedKept int64 `json:"unauthorized_kept"`
	// TierResolvedEvictions counts entries moved to the shape of the tier a
	// re-detection resolved. See [Metrics.TierResolvedEvictions].
	TierResolvedEvictions int64 `json:"tier_resolved_evictions"`
	// TierRedetections counts the re-detections of provisional tiers. See
	// [Metrics.TierRedetections].
	TierRedetections int64     `json:"tier_redetections"`
	CurrentSize      int       `json:"current_size"`
	MaxSize          int       `json:"max_size"`
	CreatedAt        time.Time `json:"created_at"`
}

// ServerPool maintains a bounded set of [*mcp.Server] instances keyed by
// token plus GitLab URL hash (SHA-256). When the pool reaches maxSize, the
// least recently used entry is evicted. Entries are periodically re-validated
// against the GitLab API; entries with revoked tokens are evicted automatically.
type ServerPool struct {
	mu      sync.RWMutex
	entries map[string]*Entry
	lru     *list.List
	maxSize int
	cfg     *config.Config
	factory ServerFactory
	// onInsert is called with each entry the pool has just cached, and answers
	// whether the entry may stay. See [WithOnInsert].
	onInsert func(*Entry) bool
	// onEvict is called with a server the pool has just stopped owning, for
	// every removal path: LRU pressure, idle reclamation, revalidation of a
	// revoked token, and Close. It exists because a caller that keeps its own
	// per-server state — cmd/server maps each pooled server to the tag its
	// session IDs carry — otherwise has no way to learn that an entry is gone,
	// and its map grows past the pool's own size bound.
	//
	// It runs while the pool's write lock is held, so it must be cheap and
	// must not call back into the pool.
	onEvict func(*Entry, EvictionCause)
	// inUse answers whether an entry is doing work the pool cannot see, for
	// the idle sweep and for size pressure both. See [WithInUse].
	inUse func(*Entry) bool
	// belowMinimum records that GitLab accepted a credential the pool serves
	// and that it is below the admission minimum, nil until
	// [ServerPool.RememberBelowMinimum] installs one. Atomic because the door
	// that owns the record is assembled after the pool.
	belowMinimum       atomic.Pointer[func(gitlabURL, token string)]
	revalidateInterval time.Duration
	idleTimeout        time.Duration
	maxCredentialAge   time.Duration
	metrics            Metrics
	createdAt          time.Time
	// building collapses concurrent first-requests for one key into a single
	// build, so a client opening several connections at once costs one set of
	// upstream lookups rather than one per connection.
	building singleflight.Group
	// probes bounds how many credential probes may be in flight at once. See
	// [maxConcurrentCredentialProbes]; nil means unbounded, which only a pool
	// built outside [New] can be.
	probes chan struct{}
	// probeQueueTimeout is how long a build waits for one of those slots,
	// defaulting to [credentialProbeQueueTimeout].
	probeQueueTimeout time.Duration
	// confirmCooldown is how long after one confirmation of an unexplained 401
	// an entry may start the next, set by [New] to
	// [unauthorizedConfirmCooldown]. A field rather than the constant read in
	// place, so a test can put both sides of the window within reach.
	confirmCooldown time.Duration
	// detectTimeout bounds what one entry build, revalidation or re-detection
	// asks GitLab under one shared context, set by [New] to
	// [entryDetectTimeout]. A field for the reason confirmCooldown is one: a
	// test can end that context long before the membership step's own clock,
	// which is how it tells the two apart.
	detectTimeout time.Duration
	// sweepStops ends the sweeps [ServerPool.Close] ends, the tier
	// re-detection's, and sweeps counts their goroutines, so Close can wait
	// for them before it takes the lock their ticks take. sweepMu guards the
	// list.
	sweepMu    sync.Mutex
	sweepStops []context.CancelFunc
	sweeps     sync.WaitGroup
	// tierRetry is how long an entry built on a provisional tier is served
	// before the sweep first asks it again, and how often the sweep looks for
	// one whose wait is over, set by [New] to [tierProvisionalRetry]. A field
	// rather than the constant read in place, so a test can put a re-detection
	// within reach ([WithTierRetry]).
	tierRetry time.Duration
	// idleSweepInterval overrides the cadence derived from idleTimeout.
	//
	// Zero, which is what [New] leaves, means derive it: a quarter of the
	// idle timeout, floored at [idleSweepMinInterval] so an operator's short
	// timeout cannot turn the sweep into a busy loop. That floor is also why
	// this field exists: it puts the first tick a minute away, which is
	// longer than any test may wait, so the sweep goroutine's own body is
	// only reachable by shortening the cadence here.
	idleSweepInterval time.Duration
	// baseContext supplies the lifetime that bounds the GitLab lookups which
	// build an entry — the credential probe, tier and scope discovery,
	// identity resolution.
	//
	// It is the server's lifetime, not the request's: an entry is shared by
	// every request carrying the same credential, so deriving from whichever
	// one happened to trigger construction would let a single client
	// disconnecting abort work that others are already waiting on, and leave
	// the next request to start it over. Shutdown, however, must stop it.
	//
	// A function rather than a stored context, mirroring
	// [net/http.Server.BaseContext], which exists for exactly this shape: a
	// lifetime that belongs to the long-lived object rather than to any
	// caller. Storing the context itself would hide an effective deadline
	// from callers that cannot see it, which is what the guidance against
	// context fields is about.
	baseContext func() context.Context
}

// Option configures pool behavior.
type Option func(*ServerPool)

// EvictionCause says which removal path dropped an entry.
//
// It exists because "the entry is gone" is not enough for the caller to tell
// its client anything useful: a credential taken for size pressure is still
// valid and should reconnect at once, one GitLab has refused must
// re-authenticate first, and one dropped at shutdown should look for another
// instance. Without a cause, cmd/server could only say the same thing to all
// three, and it said the first.
//
// The values are the strings the eviction metric already labels its series
// with, so the log line, the counter and the callback name one path one way.
// [CausePoolClosed] is the exception, having no metric: an eviction at
// shutdown is counted by nobody, since nothing observes a metric after the
// process ends.
type EvictionCause string

// The causes, one per removal path: the call sites of [ServerPool.dropEntry],
// and [ServerPool.replaceTier], which puts a replacement in the entry's place.
// A new removal path picks one of these or adds its own; what it must not do is
// leave the zero value, which names no path and would reach the caller as an
// ending it cannot explain.
//
//nolint:gosec // G101 fires on the identifiers containing "Credential"; these name why an entry was dropped and no credential is anywhere near them.
const (
	// CauseSizePressure is a full pool taking a new credential. The entry it
	// took may or may not have been busy, and that difference is deliberately
	// not a second cause: it is the pool's own state, not this credential's,
	// and it changes nothing about what the client should do next.
	CauseSizePressure EvictionCause = "size_pressure"
	// CauseIdle is the idle sweep reclaiming an entry nobody has used.
	CauseIdle EvictionCause = "idle"
	// CauseStaleCredential is an entry whose credential has not been checked
	// against GitLab inside the ceiling, so it is rebuilt rather than trusted.
	CauseStaleCredential EvictionCause = "stale_credential"
	// CauseRejectedCredential is GitLab refusing the entry's credential on a
	// call: a 401 that named the credential, or a 401 that named nothing and
	// that the credential probe then confirmed. A permission refusal answered
	// with 401 never produces it, which is what keeps the "re-authenticate"
	// ending it maps to true.
	CauseRejectedCredential EvictionCause = "rejected_credential"
	// CauseInvalidCredential is the periodic revalidation finding that GitLab
	// now refuses the credential.
	CauseInvalidCredential EvictionCause = "invalid_credential"
	// CauseBelowMinimum is GitLab saying of a credential the pool already
	// serves that it is genuine and below the admission minimum, carrying
	// neither read_api nor api: the probe answered 403 insufficient_scope on a
	// confirmation or a revalidation, or the token's own description, asked
	// again because its kind was unknown when the entry was built, named only
	// scopes below it (issue 952). It is apart from the two causes above
	// because GitLab refused nothing: the credential works and reaches too
	// little, so its holder needs another token rather than to re-authenticate
	// the same one.
	CauseBelowMinimum EvictionCause = "below_minimum"
	// CauseRebuild is a configuration shape whose catalog registration failed,
	// taking every credential pointing at it.
	CauseRebuild EvictionCause = "rebuild"
	// CauseTierResolved is the re-detection of a provisional tier resolving
	// another one, which moves the credential to the shape of that tier
	// (register row AUT-010). GitLab refused nothing and the credential keeps
	// its client: the entry that replaces it serves the next request under an
	// owner of its own, so what the old owner held ends as a rebuild's does,
	// and its holder reconnects with the same credential.
	CauseTierResolved EvictionCause = "tier_resolved"
	// CausePoolClosed is the pool shutting down.
	CausePoolClosed EvictionCause = "pool_closed"
)

// WithOnEvict registers a callback invoked with each entry the pool removes,
// and the cause that removed it.
//
// It takes the entry rather than its server because a server is shared by every
// entry of one configuration shape: told only "this server is gone" a caller
// would drop state belonging to credentials that are still pooled.
//
// The cause is what the caller turns into a reason for the client, so a removal
// path added later has to pick one of the [EvictionCause] values rather than
// leave the zero value: an unnamed cause reaches a subscriber as an ending
// nobody can explain, and the wrong named one tells it to do the wrong thing.
//
// The callback runs under the pool's write lock: it must not block and must not
// re-enter the pool.
func WithOnEvict(fn func(*Entry, EvictionCause)) Option {
	return func(p *ServerPool) { p.onEvict = fn }
}

// WithInUse registers a callback that reports whether an entry is still doing
// work of its own, which exempts it from idle eviction.
//
// The pool measures idleness by when an entry was last handed out, and that is
// the whole truth only while every piece of work a credential has running also
// passes through the pool. It does not: an open subscriptions/listen is a
// watcher polling GitLab directly, so a client that subscribed and then went
// quiet refreshes nothing here, and after --pool-idle-timeout it was evicted
// with its subscriptions ended under it while it was being served correctly.
//
// Idle eviction skips such an entry outright. Size pressure prefers an entry
// that is not busy and takes a busy one only when every entry is
// ([ServerPool.evictLRU]), because otherwise the protection was defeasible by
// any caller willing to present --max-http-clients credentials of its own: the
// busy entries are the ones sitting at the LRU tail, precisely because their
// work does not pass through the pool. A credential GitLab has refused is
// evicted whatever this says, since there is nothing left to protect, and
// [WithOnEvict] is what tells the client in every case.
//
// Like the other callbacks it runs under the pool's write lock: it must be a
// cheap read, must not block, and must not re-enter the pool. Size pressure
// calls it once per entry it passes over, so "cheap" is meant literally.
func WithInUse(fn func(*Entry) bool) Option {
	return func(p *ServerPool) { p.inUse = fn }
}

// WithOnInsert registers a callback invoked with each server the pool has just
// cached, once it is reachable by key, and reporting whether the entry may
// stay.
//
// It exists for work that must not start before the entry can be found again.
// A server whose catalog is registered in the background is the case: if that
// registration fails, the failure has to remove the entry, and a factory that
// started it would be racing its own insertion. The callback runs under the
// pool's write lock, so like [WithOnEvict] it must not block and must not
// re-enter the pool; starting a goroutine is what it is for.
//
// Returning false is how a callback that has just learned the entry is unusable
// gets it out of the pool without re-entering it: the insertion is undone under
// the lock it is already holding, before [ServerPool.GetOrCreateEntry] returns,
// so the request that built the entry cannot answer its client while a poisoned
// entry is still cached for the client's retry to find. Evicting from a
// goroutine instead left exactly that window open. The entry is still handed
// back to the caller that built it, since it is the only thing to answer that
// one request with; it is simply not pooled, so the next request rebuilds.
func WithOnInsert(fn func(*Entry) bool) Option {
	return func(p *ServerPool) { p.onInsert = fn }
}

// WithMaxSize sets the maximum number of unique token entries in the pool.
// Values ≤ 0 are ignored; the default is 100.
func WithMaxSize(n int) Option {
	return func(p *ServerPool) {
		if n > 0 {
			p.maxSize = n
		}
	}
}

// WithRevalidateInterval sets the interval between periodic token
// re-validation checks. Values ≤ 0 disable revalidation.
func WithRevalidateInterval(d time.Duration) Option {
	return func(p *ServerPool) {
		p.revalidateInterval = d
	}
}

// WithBaseContext ties entry construction to a lifetime the caller controls,
// normally the server's root context.
//
// Without it the GitLab lookups that build an entry run under
// context.Background() and survive shutdown until their own timeout expires.
// They are deliberately not derived from the request that triggered them —
// see [ServerPool.baseContext] — but "not this request" is not the same as
// "no lifetime at all".
//
// The signature mirrors [net/http.Server.BaseContext]: a function, so the
// pool never holds a context of its own. A nil function is ignored, and one
// that returns nil falls back to [context.Background].
func WithBaseContext(fn func() context.Context) Option {
	return func(p *ServerPool) {
		if fn != nil {
			p.baseContext = fn
		}
	}
}

// WithIdleTimeout sets how long an entry may go unused before the pool
// reclaims it. Values <= 0 disable idle eviction, leaving the LRU bound as the
// only reclamation path.
func WithIdleTimeout(d time.Duration) Option {
	return func(p *ServerPool) {
		p.idleTimeout = d
	}
}

// WithMaxCredentialAge sets the ceiling on how long an entry serves without
// its credential having been re-checked against GitLab.
//
// Unlike the other options here it cannot be turned off, which is the point of
// it: see [DefaultMaxCredentialAge]. A value of zero or less keeps the
// default, and a value above [maxCredentialAgeCeiling] is clamped down to it.
func WithMaxCredentialAge(d time.Duration) Option {
	return func(p *ServerPool) {
		if d <= 0 {
			p.maxCredentialAge = DefaultMaxCredentialAge
			return
		}
		p.maxCredentialAge = min(d, maxCredentialAgeCeiling)
	}
}

// New creates a [ServerPool]. The cfg provides shared server-wide settings
// (GitLabURL, SkipTLSVerify, etc.). The factory function creates a fully
// registered [*mcp.Server] for each new GitLab client.
func New(cfg *config.Config, factory ServerFactory, opts ...Option) *ServerPool {
	p := &ServerPool{
		entries:            make(map[string]*Entry),
		lru:                list.New(),
		maxSize:            defaultMaxSize,
		cfg:                cfg,
		factory:            factory,
		revalidateInterval: DefaultRevalidateInterval,
		idleTimeout:        DefaultIdleTimeout,
		maxCredentialAge:   DefaultMaxCredentialAge,
		createdAt:          time.Now(),
		baseContext:        context.Background,
		probes:             make(chan struct{}, maxConcurrentCredentialProbes),
		probeQueueTimeout:  credentialProbeQueueTimeout,
		confirmCooldown:    unauthorizedConfirmCooldown,
		detectTimeout:      entryDetectTimeout,
		tierRetry:          tierProvisionalRetry,
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

// lifetime returns the context that bounds entry construction, falling back
// to [context.Background] when the configured function yields nothing.
func (p *ServerPool) lifetime() context.Context {
	if p.baseContext == nil {
		return context.Background()
	}
	if ctx := p.baseContext(); ctx != nil {
		return ctx
	}
	return context.Background()
}

// GetOrCreate returns the [*mcp.Server] for the given token and GitLab URL,
// creating one if it doesn't exist. The pool key is derived from both the
// token and gitlabURL, so the same token against different GitLab instances
// gets separate server entries. It is safe for concurrent use.
// Returns an error if the GitLab client or MCP server cannot be created.
func (p *ServerPool) GetOrCreate(token, gitlabURL string) (*mcp.Server, error) {
	return p.GetOrCreateWithScopes(token, gitlabURL, nil)
}

// GetOrCreateWithScopes is [ServerPool.GetOrCreate] for a caller that has
// already resolved the token's scopes.
//
// OAuth mode has: verifying the bearer token required reading them. Passing
// them in spares a second introspection, and more importantly it is the only
// way the entry learns them at all — the PAT self endpoint the pool would
// otherwise ask does not answer for an OAuth access token, so a read_api
// OAuth token would look like "scopes unknown" and be served a catalog it
// cannot use. A nil slice means "not resolved"; the pool then detects them
// itself, exactly as before.
func (p *ServerPool) GetOrCreateWithScopes(token, gitlabURL string, scopes []string) (*mcp.Server, error) {
	entry, err := p.GetOrCreateEntry(token, gitlabURL, scopes)
	if err != nil {
		return nil, err
	}
	return entry.server, nil
}

// GetOrCreateEntry is [ServerPool.GetOrCreateWithScopes] returning the whole
// pool entry rather than its server.
//
// It is the form every caller that has to act per credential needs, and it
// became the primary one when servers started being shared between credentials
// of the same configuration shape: the server no longer identifies the caller,
// and the entry does.
func (p *ServerPool) GetOrCreateEntry(token, gitlabURL string, scopes []string) (*Entry, error) {
	if scopes == nil {
		return p.GetOrCreateEntryWithFacts(token, gitlabURL, nil)
	}
	facts := gitlabclient.FactsFromScopes(scopes, 0)
	return p.GetOrCreateEntryWithFacts(token, gitlabURL, &facts)
}

// GetOrCreateEntryWithFacts is [ServerPool.GetOrCreateEntry] for a caller that
// has already learned what the token is: its scopes and, for a personal access
// token, its id, as the OAuth verifier's introspection read them from the same
// instance for the same token (its cache keys on both). The id is what lets a
// fine-grained token's grant be read without asking the self endpoint again.
// A nil known means nothing was learned, and the pool asks the self endpoint
// itself ([gitlabclient.DetectToken]). So does a known whose kind is unknown
// ([gitlabclient.TokenFacts.KindUnknown]), keeping what it was handed when the
// self endpoint does not answer either.
func (p *ServerPool) GetOrCreateEntryWithFacts(token, gitlabURL string, known *gitlabclient.TokenFacts) (*Entry, error) {
	if token == "" {
		return nil, errors.New("empty token: authentication required")
	}
	if gitlabURL == "" {
		return nil, errors.New("empty GitLab URL: set --gitlab-url or send GITLAB-URL header")
	}

	key := sessionKey(token, gitlabURL)

	// Fast path: read lock to check existing entry.
	//
	// Released explicitly rather than with defer, unlike every other lock site
	// in this file, and it has to be: both arms of the switch below take the
	// write lock, the rejected arm through dropRejectedCredential and the stale
	// arm through the slow path. A read lock still held there deadlocks the
	// process. The block under it is a map read and, for an entry it finds, two
	// field reads, none of which can panic, so defer buys nothing here and costs
	// the function.
	p.mu.RLock()
	cached, ok := p.entries[key]
	// Read only for an entry the pool holds, and under the same lock that
	// guards the field: lastValidated is written by the revalidation and
	// confirmation goroutines. Both stay false for a key the pool does not
	// hold, which is what lets the cases below name them alone.
	var stale, rejected bool
	if ok {
		stale = p.maxCredentialAge > 0 && time.Since(cached.lastValidated) > p.maxCredentialAge
		rejected = cached.rejected.Load()
	}
	p.mu.RUnlock()

	switch {
	case rejected:
		// GitLab refused this entry's credential on a call and the eviction
		// that follows has not taken the lock yet. Dropping it here, rather
		// than serving it once more, sends this request down the slow path,
		// which rebuilds and re-verifies; the pending eviction then finds
		// nothing to drop and does nothing.
		p.dropRejectedCredential(key, cached)
	case stale:
		// The credential behind this entry has not been checked with GitLab
		// inside the ceiling, so the entry stops being an answer. Dropping it
		// sends this very request down the slow path, which rebuilds and
		// re-runs verifyCredential — a revoked token is refused there rather
		// than served from a cache nothing re-examines.
		p.evictStaleCredential(key)
	case ok:
		p.mu.Lock()
		p.lru.MoveToFront(cached.element)
		// This is the hot path for every request on an established entry, so
		// it is what keeps an active entry out of reach of idle eviction.
		cached.lastUsed = time.Now()
		p.mu.Unlock()
		p.metrics.Hits.Add(1)
		return cached, nil
	}

	// Slow path: build WITHOUT holding p.mu. Client creation, tier and scope
	// detection and the factory all perform GitLab network I/O, and doing that
	// under the write lock would serialize every caller behind one slow
	// round-trip, stalling the whole pool whenever an instance is slow.
	//
	// Callers racing for the *same* key are collapsed into one build instead of
	// each doing their own. A client that opens several connections at once —
	// which is the normal startup burst — used to cost one credential probe,
	// one tier lookup, one scope lookup and one identity lookup per connection,
	// all for a single credential, with every result but one thrown away. The
	// waiters block exactly as long as they would have blocked building it
	// themselves, so nothing is slower and the upstream cost is one.
	// Counted here rather than inside the build, so that Hits plus Misses is
	// still the number of calls: a caller that joins someone else's in-flight
	// build found no entry, which is a miss however the work was shared.
	p.metrics.Misses.Add(1)

	built, err, _ := p.building.Do(key, func() (any, error) {
		entry, buildErr := p.buildEntry(token, gitlabURL, known)
		if buildErr != nil {
			return nil, buildErr
		}
		return p.insertEntry(key, entry), nil
	})
	if err != nil {
		return nil, err
	}
	return entryFromBuild(built)
}

// entryFromBuild converts what the shared build returned into an entry.
//
// [singleflight.Group.Do] hands back an any, so this is the boundary where a
// build result stops being typed. Everything above it returns an entry or an
// error, which is why the failure it describes cannot be produced from here;
// it exists so that a future build path returning nothing is a refused
// request that names itself rather than a nil dereference in the caller,
// which would be an HTTP 500 with a stack trace and no cause.
func entryFromBuild(built any) (*Entry, error) {
	entry, ok := built.(*Entry)
	if !ok || entry == nil {
		return nil, errors.New("creating MCP server for pool: builder returned no server")
	}
	return entry, nil
}

// buildEntry creates the GitLab client, resolves the per-entry configuration,
// and builds the MCP server for a new pool key. It performs network I/O and must
// be called without holding p.mu. The returned entry has no LRU element or
// timestamps yet; insertEntry finalizes those under the lock.
func (p *ServerPool) buildEntry(token, gitlabURL string, known *gitlabclient.TokenFacts) (*Entry, error) {
	if p.factory == nil {
		return nil, errors.New("creating MCP server for pool: server factory is nil")
	}

	// Bail before doing any work if the pool's lifetime has already ended.
	// The lookups below each bound themselves with a timeout derived from
	// this context, so a cancelled one makes them fail fast — but the
	// credential probe reports "not rejected" when it cannot reach GitLab,
	// which on a cancelled context would wave a build through and register a
	// full tool catalog after shutdown had begun. Checking here stops that
	// at the door.
	if err := p.lifetime().Err(); err != nil {
		return nil, fmt.Errorf("pool shutting down, not building entry: %w", err)
	}

	// In oauth mode every credential arrives as Authorization: Bearer, and
	// the pool must forward it the same way: an OAuth access token is only
	// valid as Bearer (GitLab rejects gloas- tokens in PRIVATE-TOKEN, which
	// is what NewClientWithToken sends), while PATs work in both schemes.
	newClient := func(baseURL, token string, skipTLSVerify bool) (*gitlabclient.Client, error) {
		return gitlabclient.NewClientWithTokenRetries(baseURL, token, skipTLSVerify, p.cfg.DisableRetries)
	}
	if p.cfg.AuthMode == "oauth" {
		newClient = gitlabclient.NewOAuthClientWithToken
	}
	client, err := newClient(
		gitlabURL, token, p.cfg.SkipTLSVerify,
	)
	if err != nil {
		return nil, fmt.Errorf("creating gitlab client for pool: %w", err)
	}
	// A deployment that publishes no instance is --allow-any-gitlab-url, so
	// this URL came out of a caller's GITLAB-URL header rather than out of the
	// operator's configuration. The client is the only place that can tell the
	// difference, and it cannot tell it from the string. See ADR-0022.
	if len(p.cfg.InstanceURLs()) == 0 {
		client.MarkInstanceCallerNamed()
	}
	// A tier named by --tier or GITLAB_MCP_TIER is pinned, so nothing the
	// entry's client learns later can move it away from the catalog built for
	// it. A pool client never re-initializes lazily today, which is the one
	// path that overwrote a pin on stdio (issue 1016), and the pin keeps it
	// that way if one ever does.
	if p.cfg.TierExplicit {
		client.PinTier(p.cfg.Tier)
	} else {
		client.SetTier(p.cfg.Tier)
	}

	releaseProbe, verifyErr := p.verifyUnderProbeBound(client)
	if verifyErr != nil {
		return nil, verifyErr
	}
	// entryConfig gives the slot back once the token is described, before the
	// tier is detected. The deferred call is for every way out before that,
	// a panic included, and does nothing after it: the release is idempotent.
	defer releaseProbe()

	// The handle every line about this entry names it by, the fine-grained
	// authority lines entryConfig writes before the entry exists among them.
	handle := CredentialHash(token)
	entryCfg, probe, err := p.entryConfig(client, gitlabURL, known, handle, releaseProbe)
	if err != nil {
		return nil, err
	}
	server, err := p.factory(client, entryCfg)
	if err != nil {
		return nil, fmt.Errorf("creating MCP server for pool: %w", err)
	}
	// A factory reporting success while handing back nothing is rejected here
	// rather than downstream, because the entry is what gets cached. Letting
	// it through poisons the key: the caller that triggered the build is told
	// about it, but every later caller for the same credential takes the fast
	// path, finds the entry, and receives a nil server with a nil error — the
	// dereference this check exists to prevent, minus the diagnosis.
	if server == nil {
		return nil, errors.New("creating MCP server for pool: factory returned no server")
	}

	entry := assembleEntry(entrySeed{
		client:         client,
		token:          probe.token,
		credentialHash: handle,
		rememberBelowMinimum: func() {
			if record := p.belowMinimum.Load(); record != nil {
				(*record)(gitlabURL, token)
			}
		},
	}, server, entryCfg)
	entry.provisional = newProvisionalTier(probe.tier)
	// Resolved once the entry exists, so the lines saying the user could not
	// be resolved name it like every other line about it. Nothing else can
	// observe the entry yet.
	entry.identity = resolveIdentity(p.lifetime(), entry)
	p.watchUnauthorized(sessionKey(token, gitlabURL), entry)
	return entry, nil
}

// watchUnauthorized points the 401 hook of entry's client at entry, pooled
// under key.
//
// The first data call GitLab refuses is the revocation signal. Without this, a
// token revoked while its entry was live kept being served until the periodic
// re-check, up to an hour, and every call in between was relayed and refused
// one by one. See [ServerPool.handleUnauthorized] for why not every 401 is
// one. A build points it at the entry it built, and a replacement on another
// tier's shape, which keeps the client, points it at the replacement.
func (p *ServerPool) watchUnauthorized(key string, entry *Entry) {
	entry.client.SetOnUnauthorized(func(answer gitlabclient.UnauthorizedAnswer) {
		p.handleUnauthorized(key, entry, answer)
	})
}

// unauthorizedConfirmCooldown is how long after one confirmation of a 401 that
// named no cause an entry may start another.
//
// Without it, a client retrying a call GitLab refuses a permission for turns
// every refusal into a second request, a GET /user, and roughly doubles what
// it costs the instance. Thirty seconds bounds that to one probe per
// credential per window, while a token deleted just after a confirmation is
// still caught by the next refused call once the window has passed, or by the
// periodic revalidation, whichever comes first.
//
// It also has to outlast the probe itself, which [credentialCheckTimeout]
// bounds: the claim that opens the window is what keeps two refusals arriving
// together from confirming twice, so a window shorter than the probe would let
// the second refusal start its own while the first was still waiting.
const unauthorizedConfirmCooldown = tenancy.UnexplainedRefusalCooldown // register row ADM-010

// handleUnauthorized decides what a 401 on a call made with entry's credential
// means for the entry.
//
// GitLab answers 401 for two different things. A 401 naming the credential
// (the RFC 6750 invalid_token code, or any 401 from the GraphQL endpoint) is
// GitLab's verdict on the token, and the entry goes at once. A 401 naming
// nothing is ambiguous: GitLab answers a permission refusal that way at a
// family of REST routes, approving a merge request one opened among them, and answers a token it no longer finds with
// the same bytes. Evicting on it ended a valid user's subscriptions,
// terminated their sessions and told them to re-authenticate a token that
// works; ignoring it would serve a deleted token until the next revalidation.
// So it is confirmed with the probe admission already trusts, and the entry
// goes only if that probe is refused.
//
// It runs inside the refused call's RoundTrip, which must not wait on a network
// probe or on the pool's write lock, so it takes no lock and hands the work to
// a goroutine of its own. A 401 naming the credential reaches it once per
// client, so that is one goroutine per revoked credential; one naming nothing
// reaches it on every refusal, so only the one that claims the confirmation
// window starts a goroutine.
//
// The mark on a verdict is synchronous and the drop is not: between the two, a
// request racing for the same key sees the mark on the fast path and rebuilds
// rather than reusing the refused credential.
func (p *ServerPool) handleUnauthorized(key string, entry *Entry, answer gitlabclient.UnauthorizedAnswer) {
	if answer == gitlabclient.UnauthorizedCredential {
		entry.rejected.Store(true)
		go p.evictRejectedCredential(key, entry)
		return
	}
	// An entry already marked is on its way out, and asking GitLab about it
	// again would only spend a probe on a verdict that has been given.
	if entry.rejected.Load() || !entry.claimConfirmation(time.Now(), p.confirmCooldown) {
		return
	}
	go p.confirmUnexplainedRefusal(key, entry)
}

// claimConfirmation reports whether the entry may confirm an unexplained 401
// at now, and if so claims the window that starts there.
//
// The check and the claim are one compare-and-swap, which is what makes the
// confirmation a single flight: of any number of refusals arriving together,
// exactly one replaces the claim and the rest find the window taken. An entry
// starts with no claim, so the first unexplained 401 it meets always claims
// the window, and is confirmed unless no probe slot is free or the entry was
// replaced first; an entry already marked rejected claims nothing.
//
// The window is the difference of two [time.Time] values rather than of two
// Unix timestamps, because between two readings of [time.Now] that difference
// is taken on the monotonic clock, the one every other interval in the pool is
// measured on. On the wall clock, a step of the system clock back by D after a
// claim would hold the window shut for D more, and a deleted token's refusals
// would go unconfirmed until revalidation.
//
// The window is spent by the claim, not by the probe: a claim whose probe
// could not be sent (no probe slot free, or the entry replaced meanwhile)
// still waits out the cooldown, which is what keeps a burst of refusals from
// retrying the slot on every one of them.
func (e *Entry) claimConfirmation(now time.Time, cooldown time.Duration) bool {
	last := e.lastConfirmProbe.Load()
	if last != nil && now.Sub(*last) < cooldown {
		return false
	}
	return e.lastConfirmProbe.CompareAndSwap(last, &now)
}

// confirmUnexplainedRefusal asks GitLab whether it still accepts entry's
// credential after a 401 that named no cause, and acts on the answer.
//
// Refused: the 401 was a token GitLab no longer finds, and the entry goes the
// way a 401 naming the credential sends it, counted and ended as a rejected
// credential. Accepted: the 401 was a permission refusal, the entry stays, and
// the probe counts as the credential check it is. No verdict: nothing is
// learned and nothing changes, the rule [verifyCredential] applies at
// admission; the question is left to the next refusal once the window has
// passed, or to revalidation.
//
// The probe slot is taken without waiting. A confirmation only refines an
// entry already being served, while an admission is a new credential waiting
// to be served, so when GitLab is slow enough to keep every slot busy, with
// admissions or with other entries' confirmations, it is the confirmation that
// gives way.
func (p *ServerPool) confirmUnexplainedRefusal(key string, entry *Entry) {
	defer recoverSweep(context.Background(), "unauthorized confirmation")
	if !p.isCurrent(key, entry) {
		return
	}
	release, ok := p.tryProbeSlot()
	if !ok {
		slog.Debug("server pool: no credential probe slot free to confirm a 401, keeping the entry", entryLogArgs(entry)...)
		return
	}
	defer release()

	ctx, cancel := context.WithTimeout(p.lifetime(), credentialCheckTimeout)
	defer cancel()
	// A credential GitLab accepted and refused the probe's own permission is
	// still one GitLab accepts, which is all this asks: the entry was built,
	// and a 401 naming nothing is then a permission refusal of the call. One
	// GitLab accepted and refused the probe for want of a scope is genuine and
	// below the minimum, so the entry it was admitted to while that was not
	// known ends, as admission would have refused it.
	switch entry.client.CheckCredential(ctx) {
	case gitlabclient.CredentialRefused:
		entry.rejected.Store(true)
		p.evictRejectedCredential(key, entry)
	case gitlabclient.CredentialAcceptedBelowMinimum:
		p.evictBelowMinimum(ctx, key, entry)
	case gitlabclient.CredentialAccepted, gitlabclient.CredentialAcceptedPermissionMissing:
		p.keepConfirmedEntry(key, entry)
	default:
		slog.Debug("server pool: could not confirm a 401 that named no cause, keeping the entry", entryLogArgs(entry)...)
	}
}

// isCurrent reports whether entry is still the one pooled under key.
func (p *ServerPool) isCurrent(key string, entry *Entry) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.entries[key] == entry
}

// tryProbeSlot takes one of the [maxConcurrentCredentialProbes] slots if one
// is free right now, returning the function that gives it back.
func (p *ServerPool) tryProbeSlot() (func(), bool) {
	if p.probes == nil {
		return func() {
			// No limiter is configured, so no slot was taken and there is
			// nothing to give back.
		}, true
	}
	select {
	case p.probes <- struct{}{}:
		return func() { <-p.probes }, true
	default:
		return nil, false
	}
}

// keepConfirmedEntry records that GitLab still accepts entry's credential
// after a 401 that named no cause, if entry is still the one under key.
//
// The probe is a credential check like any other, so it moves lastValidated
// the way a successful revalidation does, and the entry's credential-age
// ceiling runs from it.
func (p *ServerPool) keepConfirmedEntry(key string, entry *Entry) {
	p.mu.Lock()
	kept := p.entries[key] == entry
	if kept {
		entry.lastValidated = time.Now()
	}
	p.mu.Unlock()
	if !kept {
		return
	}
	p.metrics.UnauthorizedKept.Add(1)
	slog.Debug("server pool: gitlab refused a call with 401 and still accepts the credential, keeping the entry",
		entryLogArgs(entry)...)
}

// evictRejectedCredential drops entry, if it is still the one under key: a
// concurrent request may already have rebuilt the key, and that entry's
// credential has just been verified.
func (p *ServerPool) evictRejectedCredential(key string, entry *Entry) {
	// On a goroutine of its own, behind the same recover the sweeps run
	// behind: dropping the entry calls back into code the pool does not own,
	// and a panic there must not take the process with it. The lock is
	// released by a defer for the same reason, so the panic cannot leave it
	// held.
	defer recoverSweep(context.Background(), "rejected-credential eviction")
	p.dropRejectedCredential(key, entry)
}

// dropRejectedCredential removes entry, if it is still the one under key,
// and writes the line that says so. The eviction a 401 schedules and a
// request that finds the entry already marked both call it, so whichever
// takes the lock first logs and the other finds nothing to drop.
func (p *ServerPool) dropRejectedCredential(key string, entry *Entry) {
	size, dropped := p.dropRejectedEntry(key, entry)
	if dropped == nil {
		return
	}
	slog.Info("server pool: gitlab rejected the credential on a call, dropping the entry",
		entryLogArgs(dropped, "pool_size", size)...)
}

// dropRejectedEntry removes the entry under key that carries entry's
// credential ([ServerPool.holderLocked]), marked rejected, under the lock, and
// reports the pool's size once it is gone and the entry it removed, which the
// line names. The entry is nil when nothing was removed.
//
// A 401 naming the credential reaches the client's hook once, so a refusal
// handed to an entry a re-detection of its tier has just replaced is the only
// one the credential gets: dropping by identity alone would leave the
// replacement serving, and the door admitting, a credential GitLab has
// refused until the next revalidation. The replacement shares the client, and
// an entry rebuilt since the refusal has a client of its own and is left
// alone. The replacement serves another tier's shape, so the line names it
// rather than the entry the refusal reached: whether the instance is licensed
// is what the replacement resolved.
func (p *ServerPool) dropRejectedEntry(key string, entry *Entry) (size int, dropped *Entry) {
	p.mu.Lock()
	defer p.mu.Unlock()
	current := p.holderLocked(key, entry)
	if current == nil {
		return 0, nil
	}
	current.rejected.Store(true)
	if current.element != nil {
		p.lru.Remove(current.element)
	}
	p.metrics.RejectedCredentialEvictions.Add(1)
	p.dropEntry(key, CauseRejectedCredential)
	return len(p.entries), current
}

// evictBelowMinimum drops entry, if it is still the one under key, because
// GitLab has said its credential is genuine and below the admission minimum,
// counts it apart from a credential GitLab refused ([CauseBelowMinimum]), and
// hands the verdict to the record [ServerPool.RememberBelowMinimum] installed,
// so the next request carrying the credential is refused from memory rather
// than rebuilt. The record is called once the lock is released: it is the
// door's, and the pool does not know what it takes.
//
// It runs on the goroutine of the confirmation or the revalidation sweep that
// reached the verdict, each behind a recover of its own, so a panic in the
// eviction callback or the record stops there as it would for any other
// removal those make.
func (p *ServerPool) evictBelowMinimum(ctx context.Context, key string, entry *Entry) {
	size, dropped := p.dropBelowMinimumEntry(key, entry)
	if dropped == nil {
		return
	}
	// Every entry the pool builds carries the hand-off; one assembled
	// elsewhere, as the tests assemble theirs, has nothing to hand.
	if entry.rememberBelowMinimum != nil {
		entry.rememberBelowMinimum()
	}
	slog.InfoContext(ctx, "server pool: gitlab says the credential carries neither read_api nor api, dropping the entry",
		entryLogArgs(dropped, "pool_size", size)...)
}

// dropBelowMinimumEntry removes the entry under key that carries entry's
// credential ([ServerPool.holderLocked]) under the lock, and reports the
// pool's size once it is gone and the entry it removed, which the line names.
// The entry is nil when nothing was removed. The revalidation sweep walks a
// snapshot of the entries, so its verdict can reach an entry a re-detection of
// the tier has replaced since; the replacement shares the client and the
// credential, which a token's scopes are a property of, and goes in its place.
func (p *ServerPool) dropBelowMinimumEntry(key string, entry *Entry) (size int, dropped *Entry) {
	p.mu.Lock()
	defer p.mu.Unlock()
	current := p.holderLocked(key, entry)
	if current == nil {
		return 0, nil
	}
	// An entry the map holds was given its element when it was inserted, so
	// it is removed unguarded, as evictStaleCredential removes one.
	p.lru.Remove(current.element)
	p.metrics.BelowMinimumEvictions.Add(1)
	p.dropEntry(key, CauseBelowMinimum)
	return len(p.entries), current
}

// holderLocked returns the entry pooled under key that carries entry's
// credential: entry itself, or the replacement on another tier's shape that
// took its place and shares its client ([ServerPool.replaceTier]). It is nil
// when the key holds neither, gone or rebuilt with a client of its own since,
// whose credential was checked on its own. Callers hold p.mu.
func (p *ServerPool) holderLocked(key string, entry *Entry) *Entry {
	current, ok := p.entries[key]
	if !ok || (current != entry && current.client != entry.client) {
		return nil
	}
	return current
}

// resolveIdentity looks up the GitLab user behind a pooled credential, with
// the client of the entry being built for it, which nothing else can observe
// yet. The entry is taken whole so the lines saying the user could not be
// resolved name it as every other line about it does.
//
// Cost is one call per pool entry, not per request, alongside the tier and
// scope lookups the entry already performs. A failure is not fatal: the
// credential has already been verified by this point, so an instance that
// will not answer /user costs the caller a username in its log lines and
// nothing else.
//
// The context is background-scoped with its own bound, matching
// [verifyCredential] and [ServerPool.entryConfig], and that is deliberate
// rather than an oversight: an entry is shared by every request carrying the
// same credential. Deriving from the request that happened to trigger
// construction would let one client disconnecting abort a build that other
// requests are already waiting on, and leave the next one to start it over.
func resolveIdentity(base context.Context, entry *Entry) UserIdentity {
	ctx, cancel := context.WithTimeout(base, credentialCheckTimeout)
	defer cancel()

	info, err := entry.client.CurrentUser(ctx)
	if err != nil {
		slog.Debug("could not resolve the user behind a pooled token", entryLogArgs(entry, "error", err)...)
		return UserIdentity{}
	}
	// A zero id is not user zero: no such user can exist. GitLab's users.id
	// is a bigint fed by users_id_seq, whose range starts at 1 — Postgres
	// rejects setval(..., 0) as out of bounds — and the first account on a
	// fresh instance is root with id 1. So a zero here only ever means the
	// response carried no id, and formatting it would put the string "0" in
	// the logs as though it were a real user.
	if info.UserID == 0 {
		slog.Debug("gitlab returned no user id for a pooled token", entryLogArgs(entry)...)
		return UserIdentity{}
	}
	return UserIdentity{UserID: strconv.Itoa(info.UserID), Username: info.Username}
}

// IdentityFor returns the GitLab user behind a pooled credential, and whether
// the pool holds an entry for it at all.
//
// Reading rather than resolving is the point: the answer was determined when
// the entry was built, so a request costs a map lookup. A caller that gets
// ok=false has asked before [ServerPool.GetOrCreate] ran for this credential.
func (p *ServerPool) IdentityFor(token, gitlabURL string) (UserIdentity, bool) {
	key := sessionKey(token, gitlabURL)

	p.mu.RLock()
	defer p.mu.RUnlock()

	entry, ok := p.entries[key]
	if !ok {
		return UserIdentity{}, false
	}
	return entry.identity, true
}

// Admitted reports whether the pool already holds a usable entry for this
// credential: one GitLab accepted when it was built, that has not since been
// refused on a call, and whose credential is still inside the revalidation
// ceiling.
//
// It answers the question [ServerPool.GetOrCreateEntry] answers on its fast
// path, and answers only that: a false here means the next call would take the
// slow path and reach GitLab, never that the credential is bad. That is what
// makes it usable as an exemption from the per-address authentication budget —
// a credential this pool is already serving costs a hash and a map read to
// recognize, and serving it again spends nothing upstream, whoever else shares
// its address. Anything this returns false for still has to earn its entry the
// ordinary way, which is what keeps a blocked address unable to spend the
// deployment's standing with GitLab.
//
// The three conditions mirror that fast path deliberately. An entry marked
// rejected or past [WithMaxCredentialAge] is dropped and rebuilt on the next
// request, and a rebuild is a round trip, so neither may be reported as
// admitted.
func (p *ServerPool) Admitted(token, gitlabURL string) bool {
	if token == "" || gitlabURL == "" {
		return false
	}
	key := sessionKey(token, gitlabURL)

	p.mu.RLock()
	defer p.mu.RUnlock()

	entry, ok := p.entries[key]
	if !ok || entry.rejected.Load() {
		return false
	}
	// Read under the same lock that guards it: lastValidated is written by the
	// revalidation and confirmation goroutines.
	return p.maxCredentialAge <= 0 || time.Since(entry.lastValidated) <= p.maxCredentialAge
}

// insertEntry commits a freshly built entry under the write lock. If another
// goroutine created an entry for the same key while this one was building, the
// already-stored entry is returned and the freshly built one is discarded: its
// server holds no live sessions, mirroring [ServerPool.Close], which lets
// servers expire naturally rather than terminating them.
//
// An entry the insert callback refuses ([WithOnInsert]) is taken back out
// before this returns, so nothing is ever cached that the caller has already
// been told is unusable. It is still returned, because the request that built
// it has to be answered with something and that answer is the refusal its
// server produces.
func (p *ServerPool) insertEntry(key string, entry *Entry) *Entry {
	p.mu.Lock()
	defer p.mu.Unlock()

	if existing, ok := p.existingEntryLocked(key); ok {
		return existing
	}

	if p.lru.Len() >= p.maxSize {
		p.evictLRU()
	}

	now := time.Now()
	entry.element = p.lru.PushFront(key)
	entry.createdAt = now
	entry.lastValidated = now
	entry.lastUsed = now
	if entry.provisional != nil {
		entry.provisional.askAfter(now, p.tierRetry)
	}
	p.entries[key] = entry

	// After the entry is reachable by key, so a callback that starts work
	// which may later have to evict this server can find it. A callback that
	// already knows this server is unusable says so instead, and the insertion
	// is undone here rather than by an eviction racing this caller's answer.
	if p.onInsert != nil && !p.onInsert(entry) {
		p.dropRefusedEntry(key, entry)
		return entry
	}

	created := []any{
		"pool_size", len(p.entries),
		"tier", entry.serverConfig.Tier.String(),
		"tier_source", p.tierSource(entry),
		"scopes_detected", entry.serverConfig.TokenScopes != nil,
	}
	// The steps GitLab did not answer, which the operator reads beside the
	// tier: a tier served provisionally names them, and one read whole has
	// none to name. They are the line's own pairs, so the four that name the
	// credential still come last, as on every other line about the entry.
	if entry.provisional != nil {
		created = append(created, "tier_unresolved", entry.provisional.unresolved)
	}
	slog.Info("server pool: created new entry", entryLogArgs(entry, created...)...)

	return entry
}

// dropRefusedEntry undoes an insertion the insert callback refused. Callers
// hold p.mu, which is the whole point: the entry never becomes visible to a
// lookup that could hand it out.
//
// It is counted as a rebuild eviction, the same cause
// [ServerPool.EvictServer] uses, because it is the same event seen a moment
// earlier: a configuration shape whose catalog registration failed, taking a
// credential with it. Which of the two finds a given entry is decided by
// whether the failure arrived before or after this insertion, and an operator
// reading the counter should not have to know that.
func (p *ServerPool) dropRefusedEntry(key string, entry *Entry) {
	p.lru.Remove(entry.element)
	p.dropEntry(key, CauseRebuild)
	p.metrics.Evictions.Add(1)
	p.metrics.RebuildEvictions.Add(1)
	slog.Warn("server pool: dropped a new entry whose server was already unusable",
		entryLogArgs(entry, "pool_size", len(p.entries))...)
}

// existingEntryLocked returns an existing entry for key while p.mu is held.
// Every hit refreshes lastUsed, which is what idle eviction reads; the LRU
// position alone cannot serve that purpose because it only orders entries
// relative to each other and carries no wall-clock age.
//
// It counts nothing. Its only caller is the double check in [ServerPool.insertEntry],
// which is reached from the slow path where the miss has already been charged;
// counting a hit here too would make one call show up as both, and Hits plus
// Misses would stop being the number of calls.
func (p *ServerPool) existingEntryLocked(key string) (*Entry, bool) {
	entry, ok := p.entries[key]
	if !ok {
		return nil, false
	}
	p.lru.MoveToFront(entry.element)
	entry.lastUsed = time.Now()
	return entry, true
}

// ErrInvalidCredential reports that GitLab itself rejected the credential.
//
// It is distinct from every other pool error: those mean the instance could
// not be reached or the server could not be built, whereas this one is a
// verdict from GitLab about the token. Callers map it to 401 rather than 503.
var ErrInvalidCredential = errors.New("gitlab rejected the credential")

// ErrCredentialLacksProbePermission reports that GitLab accepted the
// credential and refused the credential probe a permission its fine-grained
// grant lacks: User: Read, on GET /api/v4/user.
//
// It is a verdict, like [ErrInvalidCredential], and the opposite one. The token
// is genuine, since GitLab judges a grant only after it has authenticated the
// token, so the caller must not be charged an authentication failure for it
// or told to reauthorize a token that works (INV-007); and it is not served,
// since the probe is what the pool admits on and this one was not answered.
// Callers map it to 403 and quote GitLab's sentence, which
// [PermissionMissingError] carries.
var ErrCredentialLacksProbePermission = errors.New("gitlab accepted the credential and refused it the permission the credential probe needs")

// PermissionMissingError is [ErrCredentialLacksProbePermission] with the
// sentence GitLab refused the probe with, as the instance sent it.
type PermissionMissingError struct {
	// Description is GitLab's error_description, unfiltered: the instance's
	// own text, which a caller bounds and filters before quoting it.
	Description string
}

// Error names the verdict and never the sentence, so a log line built from the
// error carries no text the instance chose.
func (e *PermissionMissingError) Error() string {
	return ErrCredentialLacksProbePermission.Error()
}

// Unwrap lets errors.Is find [ErrCredentialLacksProbePermission].
func (e *PermissionMissingError) Unwrap() error { return ErrCredentialLacksProbePermission }

// RememberBelowMinimum installs the function the pool calls with a credential
// it serves once GitLab has said the credential is below the admission
// minimum, which ends its entry ([CauseBelowMinimum]). It is the door's record
// of that verdict (register row ADM-006), so the next request carrying the
// credential is refused from memory rather than rebuilt. A pool with none
// installed ends the entry all the same, and the next request rebuilds it,
// which reaches the verdict at admission.
//
// It takes the record after [New] because the door is assembled after the
// pool it serves from; it is installed once, before the listener accepts a
// request, and is read atomically all the same.
//
// A nil record installs none: storing a pointer to a nil function would make
// the next verdict call it.
func (p *ServerPool) RememberBelowMinimum(record func(gitlabURL, token string)) {
	if record == nil {
		p.belowMinimum.Store(nil)
		return
	}
	p.belowMinimum.Store(&record)
}

// ErrCredentialBelowMinimum reports that GitLab accepted the credential and
// that it carries neither read_api nor api, the minimum every door admits at
// (ADR-0018, issue 952): the credential probe was answered 403
// insufficient_scope, or the token's own description named only scopes below
// it, read_user alone among them.
//
// It is a verdict about a genuine token, like [ErrCredentialLacksProbePermission],
// so the caller must not charge an authentication failure for it (INV-007), and
// a refusal rather than an admission, since such a token can read nothing of
// the API the catalog serves. Callers map it to 403 and remember it: a token's
// scopes cannot change after it is created.
var ErrCredentialBelowMinimum = errors.New("gitlab accepted the credential, which carries neither the read_api nor the api scope")

// verifyCredential asks GitLab whether the token is usable before the pool
// admits an entry for it.
//
// Without this, the pool builds an entry for any non-empty string, so an
// unauthenticated caller can obtain a full MCP session with PRIVATE-TOKEN: x
// and a stream of distinct invented tokens churns the LRU. Checking the token
// format instead would be wrong: GitLab lets self-managed administrators
// change the glpat- prefix, so a prefix rule would reject legitimate
// self-hosted tokens while still admitting any well-shaped fake.
//
// GET /user is the probe rather than the calls entryConfig already makes,
// because neither of those is a verdict about the credential: /license
// answers 403 to a valid non-admin token, and /personal_access_tokens/self
// answers 401 to a valid credential that is not a PAT.
//
// Only an explicit 401 or 403 rejects. Any other outcome — a network error, a
// 5xx, a 404 from a stubbed instance — means no verdict was obtained, and the
// entry is admitted: failing closed whenever GitLab is unreachable would turn
// an instance outage into a total denial of service, which is worse than the
// churn this prevents.
//
// Two 403s are not rejections, because each says the token was accepted:
// GitLab's refusal of a fine-grained permission, the token's grant lacking
// User: Read, and its refusal of a scope, the token carrying none of the
// scopes GET /api/v4/user takes. The first is refused with
// [PermissionMissingError] and the second with [ErrCredentialBelowMinimum],
// rather than admitted, because the probe the pool trusts was not answered,
// and rather than rejected, because charging a genuine credential lets its
// holder lock their own address out.
func verifyCredential(base context.Context, client *gitlabclient.Client) error {
	ctx, cancel := context.WithTimeout(base, credentialCheckTimeout)
	defer cancel()

	check := client.CheckCredentialDetail(ctx)
	if check.Verdict == gitlabclient.CredentialRefused {
		return fmt.Errorf("%w", ErrInvalidCredential)
	}
	if check.Verdict == gitlabclient.CredentialAcceptedPermissionMissing {
		return &PermissionMissingError{Description: check.Description}
	}
	if check.Verdict == gitlabclient.CredentialAcceptedBelowMinimum {
		return fmt.Errorf("%w", ErrCredentialBelowMinimum)
	}
	return nil
}

// maxConcurrentCredentialProbes is how many credential probes the pool runs at
// once: admission's, through [verifyCredential], and the confirmations of 401s
// that named no cause, through [ServerPool.confirmUnexplainedRefusal]. A build
// keeps the slot its probe took through the token's own description, which
// carries a fine-grained token's grant from GitLab 19.5, so those reads count
// against the same ceiling (issue 1863).
//
// The singleflight group collapses concurrent requests for the same credential,
// so it bounds nothing here: every distinct token is a distinct key, and a
// stream of invented ones is the whole shape of the attack. Each admitted key
// costs one GET /user against the configured instance, so without a ceiling the
// server relays an unauthenticated flood to GitLab at whatever rate it arrives,
// amplified by nothing more than the cost of inventing a string.
//
// It is the measure that covers the distributed variant. The front door's
// failure budgets bound one source at a time and need no header spoofing to
// evade: enough sources each staying under the limit produce no blocked
// request and any number of probes. This is on the other side of that, counting
// work rather than callers.
//
// Sixteen: each probe is a single round trip with a five-second ceiling, so
// sixteen in flight is a few requests per second of steady load against the
// instance for credentials it has never seen, while a legitimate burst of new
// clients drains through in well under a second at typical latencies.
const maxConcurrentCredentialProbes = tenancy.CredentialProbes // register row POL-006

// credentialProbeQueueTimeout is how long a build waits for a probe slot.
//
// A bounded wait rather than an immediate refusal: a build is a new credential
// waiting to be served, so a legitimate burst should be served late rather
// than refused, and the wait is short enough that a caller sees a retryable
// answer well inside any sane client timeout. Only builds wait. A confirmation
// takes a slot without waiting and does without one when none is free
// ([ServerPool.tryProbeSlot]): no confirmation ever queues ahead of a build,
// and a slot one holds is back within that one probe's [credentialCheckTimeout].
const credentialProbeQueueTimeout = tenancy.CredentialProbeWait // register row POL-006

// ErrCredentialProbeBusy reports that no credential probe slot came free in
// time.
//
// It is deliberately not [ErrInvalidCredential]: nothing was learned about the
// token, so the caller must map it to 503 and not to 401, and it must not be
// charged to any authentication budget. Telling a client with a perfectly good
// credential to reauthorize because the server was busy would be the same
// conflation of causes the front door already avoids for pool failures.
var ErrCredentialProbeBusy = errors.New("credential verification is saturated, retry shortly")

// acquireProbeSlot takes one of the [maxConcurrentCredentialProbes] slots,
// returning the function that gives it back.
//
// The wait is bounded by [credentialProbeQueueTimeout] and by the pool's
// lifetime, so a shutdown does not leave builds parked on a queue that will
// never move.
// probeWait is how long a build waits for a probe slot before giving up.
//
// A pool assembled outside [New] carries no timeout, and a zero one would
// make the wait expire the instant it started: the queue is not full most of
// the time, so the caller would win the race about half the time and be told
// the queue is saturated the rest, which is the least useful of the three
// possible behaviors.
func (p *ServerPool) probeWait() time.Duration {
	if p.probeQueueTimeout <= 0 {
		return credentialProbeQueueTimeout
	}
	return p.probeQueueTimeout
}

func (p *ServerPool) acquireProbeSlot() (func(), error) {
	if p.probes == nil {
		return func() {
			// No limiter is configured, so no slot was taken and there is
			// nothing to give back. Returning a no-op rather than nil keeps
			// every caller's deferred release unconditional.
		}, nil
	}
	wait := p.probeWait()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case p.probes <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-p.probes }) }, nil
	case <-p.lifetime().Done():
		return nil, fmt.Errorf("pool shutting down, not verifying credential: %w", p.lifetime().Err())
	case <-timer.C:
		slog.Warn("credential verification queue is saturated",
			"in_flight", maxConcurrentCredentialProbes,
			"waited", wait,
		)
		return nil, ErrCredentialProbeBusy
	}
}

// verifyUnderProbeBound runs [verifyCredential] holding one of the pool's probe
// slots, and when GitLab did not refuse the credential returns the slot still
// held, with the function that gives it back.
//
// The slot outlives the probe because the build's next request, the token's
// own description ([gitlabclient.DetectToken]), is as much an unauthenticated
// flood's lever as the probe is: every newly minted token is a new key, and
// from GitLab 19.5 the answer carries a fine-grained token's grant, decoded
// under RQB-011's bounds of up to 1 MiB. Holding the same slot through it
// bounds those reads across the builds of distinct credentials at the slot
// count (issue 1863) and adds no wait, a classic token's included: the build
// already holds the slot, so it only keeps it one round trip longer. The
// caller gives it back once the token is described ([ServerPool.entryConfig]).
//
// The slot is given back here by a deferred call whenever no slot is handed
// on: a panic escaping the client would otherwise retire a slot permanently,
// and a ceiling that only ever shrinks ends up refusing every new credential on
// a server that is otherwise healthy.
func (p *ServerPool) verifyUnderProbeBound(client *gitlabclient.Client) (func(), error) {
	release, err := p.acquireProbeSlot()
	if err != nil {
		return nil, err
	}
	handedOn := false
	defer func() {
		if !handedOn {
			release()
		}
	}()
	if verifyErr := verifyCredential(p.lifetime(), client); verifyErr != nil {
		return nil, verifyErr
	}
	handedOn = true
	return release, nil
}

// credentialCheckTimeout bounds the GET /user probe, in verifyCredential and in
// the confirmation of a 401 that named no cause. The first runs once per new
// pool entry and the second at most once per [unauthorizedConfirmCooldown] per
// entry, neither per request, and the probe does not retry, so this is a
// ceiling on a single round trip rather than on a retry budget.
const credentialCheckTimeout = 5 * time.Second

// entryDetectTimeout bounds what an entry build asks GitLab after the
// credential probe under one context: the token's own description, the
// tier's license and namespace reads, and for a fine-grained token its grant
// and the instance version. The tier's membership step runs on a clock of its
// own (register row AUT-003's TierMembershipTimeout), so the reads before it
// cannot spend it. It also bounds one revalidation's probe and re-reads, and
// one re-detection's license and namespace reads of a provisional tier.
const entryDetectTimeout = 10 * time.Second

// entryProbe is what an entry build learned from GitLab beside the
// configuration it resolved: the token, which the entry keeps for its
// revalidations, and how the tier was resolved, which says whether the entry
// serves it provisionally.
type entryProbe struct {
	token gitlabclient.TokenFacts
	// tier carries the operator's tier under --tier, which asks for the
	// build alone.
	tier gitlabclient.TierResolution
}

// entryConfig builds the per-pool-entry server configuration, applying the
// resolved GitLab URL plus optional edition and token-scope discovery, and
// attaches what a fine-grained token may be shown to the entry's client. It
// returns what was learned about the token and the tier ([entryProbe]), and
// fails when the token's own description names scopes below the admission
// minimum ([ErrCredentialBelowMinimum]) or when the fine-grained reads after
// the tier found no probe slot free ([ErrCredentialProbeBusy]).
//
// The token is asked about before the tier, so a token refused for its scopes
// costs no tier request and leaves no warning about a tier nobody will be
// served. It is asked holding the probe slot the credential probe took
// ([ServerPool.verifyUnderProbeBound], POL-006), which releaseProbe gives back
// once the token is described and before the tier is detected, since holding
// it through the tier's namespace paging would keep it for no reason. A token
// the caller described, as the OAuth verifier does, is asked nothing and gives
// the slot back at the same point. The handle is the credential's
// [CredentialHash], which the lines about a fine-grained token's authority
// name it by, as every later line about its entry does.
func (p *ServerPool) entryConfig(client *gitlabclient.Client, gitlabURL string, known *gitlabclient.TokenFacts, handle string, releaseProbe func()) (*config.ServerConfig, entryProbe, error) {
	entryCfg := p.cfg.ServerConfig()
	entryCfg.GitLabURL = gitlabURL

	ctx, cancel := context.WithTimeout(p.lifetime(), p.detectTimeout)
	defer cancel()

	// The PAT self endpoint does not answer for an OAuth access token, which
	// is why the caller may hand what it learned in: in oauth mode the
	// verifier already asked the same instance about the same token, and
	// asking GitLab a second question it cannot answer would only lose the
	// answer. It is asked under --ignore-scopes too: that flag skips the scope
	// filter and the read_api narrowing, and the token's kind decides what a
	// fine-grained token is withheld, which is not scope filtering, so
	// skipping the request would silently serve such a token every action.
	// What the verifier handed in is asked about too when its kind is
	// unknown, which is when no introspection endpoint answered and its scopes
	// are an assumption: the self endpoint is then asked the question that went
	// unanswered, and its answer replaces the assumption, while a self
	// endpoint that does not answer either leaves it in place.
	facts := gitlabclient.TokenFacts{KindUnknown: true}
	if known != nil {
		facts = *known
	}
	if facts.KindUnknown {
		if detected := gitlabclient.DetectToken(ctx, client.GL()); known == nil || !detected.KindUnknown {
			facts = detected
		}
	}
	releaseProbe()
	// A token whose own description names no scope that reaches the API, a
	// read_user one among them, is refused here, under --ignore-scopes too:
	// that flag skips the scope filter and the read_api narrowing, never the
	// minimum (issue 952). Scopes nothing answered for are not below it.
	probe := entryProbe{token: facts}
	if gitlabclient.BelowMinimum(facts) {
		return nil, probe, fmt.Errorf("%w", ErrCredentialBelowMinimum)
	}

	// Detect the tier only when the operator did not pin it explicitly via
	// --tier/GITLAB_MCP_TIER, and the build either way, which no setting names
	// and which a pinned tier is held to (ADR-0028). The membership step runs
	// on a clock of its own measured from the pool's lifetime (register row
	// AUT-003), so the steps before it cannot spend it, and a tier a step went
	// unanswered for is served provisionally, which the entry carries.
	if p.cfg.TierExplicit {
		probe.tier = client.DetectPinnedTier(ctx, p.cfg.Tier, p.cfg.TierSpelledCE)
	} else {
		probe.tier = client.DetectTier(ctx, p.lifetime())
	}
	entryCfg.SetServed(edition.Served{Tier: probe.tier.Tier, Build: probe.tier.Build})

	// What a fine-grained token may be shown, on the entry's own client, since
	// the entry is per credential and every request of it binds that client
	// (register rows AUT-007 and AUT-008). A classic token gets nil.
	authority, err := p.fineGrainedAuthority(ctx, client, facts, entryCfg, handle)
	if err != nil {
		return nil, probe, err
	}
	client.SetAuthority(authority)
	// An OAuth access token is refused by GitLab on the routes that act on the
	// calling token itself whatever scopes it carries, so the entry's catalog
	// leaves out what no way of it can run (issue 1238, register row
	// AUT-009). It is the token's kind, not its scopes, so --ignore-scopes
	// does not skip it, as it does not skip a fine-grained token's authority.
	entryCfg.OAuthCredential = facts.OAuth
	if p.cfg.IgnoreScopes {
		return entryCfg, probe, nil
	}
	entryCfg.TokenScopes = facts.Scopes
	applyTokenScope(entryCfg)
	return entryCfg, probe, nil
}

// fineGrainedAuthority returns what a fine-grained token may be shown, judged
// from its grant and the instance version, and nil for any other token.
//
// The reads a token that may read its grant costs, the version when the tier
// probe did not already read it (a pinned tier; issue 1491 made it the probe's
// first read, so an entry asks /version once) and, when the self answer the
// token was described with did not carry the grant, the grant by id (issue
// 1400), are made holding one of
// the pool's credential probe slots (POL-006), taken only around them, after
// the tier was detected, and given back at once: every new minted token is a
// new key, so these reads are as much an unauthenticated flood's lever as the
// credential probe and the self read are, while holding the slot through the
// tier's namespace paging would keep it for no reason. The self read, which
// carries the grant from GitLab 19.5, was made under the slot the credential
// probe took ([ServerPool.verifyUnderProbeBound]). No slot free within the
// probe wait is [ErrCredentialProbeBusy], the 503 that row already answers.
// A token that may not read its grant reads nothing and takes no slot.
//
// An authority it builds is logged once at INFO, in either phase, with its
// [finegrained.Authority.LogArgs]: in phase A that the grant was not
// evaluated, and in phase B that it was read and what it decides, so an
// operator can tell an entry judged by its grant from a classic one, and one
// on the prerelease past the table, judged for the listing alone, from one
// judged for the calls too (issue 1417). The line names the credential as
// every line about its entry does ([credentialLogArgs]), by the configuration
// being built for it and its handle, since the entry does not exist yet.
func (p *ServerPool) fineGrainedAuthority(ctx context.Context, client *gitlabclient.Client, facts gitlabclient.TokenFacts, entryCfg *config.ServerConfig, handle string) (*finegrained.Authority, error) {
	if !facts.FineGrained {
		return nil, nil //nolint:nilnil // no authority and no error is what a token that is not fine-grained is worth, and the entry stores it as such
	}
	reading := finegrained.Reading{Fallback: finegrained.FallbackGrantUnreadable}
	if facts.GrantReadable {
		var err error
		if reading, err = p.readUnderProbeSlot(ctx, client, facts); err != nil {
			return nil, err
		}
	}
	authority := actiongrants.Build(true, reading)
	if authority.Phase() == finegrained.PhaseUnknown {
		slog.InfoContext(ctx, "server pool: a fine-grained token's grant was not evaluated; withholding what no grant reaches",
			credentialLogArgs(entryCfg, handle, authority.LogArgs()...)...)
		return authority, nil
	}
	slog.InfoContext(ctx, "server pool: a fine-grained token's grant was read; it decides "+authority.GrantDecides(),
		credentialLogArgs(entryCfg, handle, authority.LogArgs()...)...)
	return authority, nil
}

// readUnderProbeSlot makes a fine-grained token's reads holding one of the
// pool's probe slots, released by defer for the reason
// [ServerPool.verifyUnderProbeBound] gives.
func (p *ServerPool) readUnderProbeSlot(ctx context.Context, client *gitlabclient.Client, facts gitlabclient.TokenFacts) (finegrained.Reading, error) {
	release, err := p.acquireProbeSlot()
	if err != nil {
		return finegrained.Reading{}, err
	}
	defer release()
	return client.ReadFineGrainedOnce(ctx, facts), nil
}

// refreshAuthority re-reads a fine-grained entry's grant and the instance
// version after its credential was accepted on revalidation, and replaces the
// authority its client carries when the reads answered
// ([gitlabclient.Client.RefreshAuthority]). It takes no probe slot: the sweep
// is one goroutine walking the entries in turn, so it adds at most one read in
// flight, under the context the sweep already gives each entry, and a slow
// instance lengthens the sweep without holding a slot another tenant waits
// for. A re-read that moved the token to another verdict, such as an instance
// upgraded to a release no table records, is logged with the same arguments an
// entry build logs its authority with, and one that found the verdict it had
// writes nothing; one that kept the authority is logged once per entry, with
// its reason and the pairs naming the entry. An entry whose token's kind is
// still unknown is asked that instead ([redetectKind]), and ends if the answer
// names scopes below the admission minimum, as admission would have refused
// it.
func (p *ServerPool) refreshAuthority(ctx context.Context, key string, entry *Entry) {
	facts := entry.tokenFacts()
	if facts.KindUnknown {
		if p.redetectKind(ctx, key, entry) {
			p.evictBelowMinimum(ctx, key, entry)
		}
		return
	}
	moved, reason := entry.client.RefreshAuthority(ctx, facts, actiongrants.Table())
	if moved != nil {
		slog.InfoContext(ctx, "server pool: a fine-grained token's re-read moved what it is shown",
			entryLogArgs(entry, moved.LogArgs()...)...)
		return
	}
	if reason != "" && entry.rereadKept.CompareAndSwap(false, true) {
		slog.InfoContext(ctx, "server pool: a fine-grained token's re-read could not be used; keeping what it was shown",
			entryLogArgs(entry, "reason", reason)...)
	}
}

// redetectKind asks the self endpoint again about an entry whose token's kind
// nothing has said yet: its build found the endpoint unanswered, or was handed
// the OAuth verifier's assumption when no introspection endpoint answered. An
// answer replaces what the entry knows of its token, so later revalidations
// re-read a fine-grained token's grant like any other, and a fine-grained
// token's client is given its authority at once, judged from its grant and the
// version as an entry build judges it, but with no probe slot, for the reason
// [ServerPool.refreshAuthority] gives. Until then the entry is served as a
// classic token with the scopes its build read, which withholds nothing a
// grant would.
//
// The entry's configuration is not rebuilt: its scope filter and read-only
// narrowing stay what its build decided, since they name the server the entry
// shares with every credential of its shape, while a fine-grained token's
// authority is its client's own. The line written once the kind is learned
// carries the arguments an entry build logs its authority with, and never the
// token's id.
//
// It reports whether the answer names scopes below the admission minimum, a
// read_user token being the usual one, which the caller ends the entry for:
// it was admitted because nothing said what its scopes were, and the minimum
// holds whenever that is learned (issue 952). The entry's facts are left as
// they were, since the entry is about to go.
//
// What is learned is kept by the entry that carries entry's client when the
// answer arrives ([ServerPool.learnTokenFacts]), which is entry itself unless a
// re-detection of its tier replaced it meanwhile, since a replacement keeps
// the client and copies the facts it found.
func (p *ServerPool) redetectKind(ctx context.Context, key string, entry *Entry) (belowMinimum bool) {
	detected := gitlabclient.RedetectToken(ctx, entry.client.GL())
	if detected.KindUnknown {
		return false
	}
	if gitlabclient.BelowMinimum(detected) {
		return true
	}
	p.learnTokenFacts(key, entry, detected)
	if !detected.FineGrained {
		return false
	}
	authority := actiongrants.Build(true, entry.client.ReadFineGrained(ctx, detected))
	slog.InfoContext(ctx, "server pool: a token whose kind was not known is a fine-grained one; serving it what it may be shown",
		entryLogArgs(entry, authority.LogArgs()...)...)
	entry.client.SetAuthority(authority)
	return false
}

// learnTokenFacts records what the self endpoint said of the token of entry,
// pooled under key, on the entry that carries entry's client now: the entry
// under key when it shares that client, which a replacement on another tier's
// shape does ([ServerPool.replaceTier]), and entry itself otherwise.
//
// The write is made holding the pool's read lock, which the replacement's write
// lock excludes, and the replacement copies the facts under that write lock:
// so the answer lands either before the copy, which carries it across, or on
// the replacement. Written to entry alone, an answer arriving while the tier was
// being replaced stayed on the entry that had just left, and the replacement
// asked the self endpoint the same question again at its next revalidation.
func (p *ServerPool) learnTokenFacts(key string, entry *Entry, facts gitlabclient.TokenFacts) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	holder := entry
	if current, ok := p.entries[key]; ok && current.client == entry.client {
		holder = current
	}
	holder.setTokenFacts(facts)
}

// applyTokenScope narrows an entry to what its token reaches when the token
// carries read_api and not api, which is what makes the write check a
// property of the action rather than of the deployment.
//
// A deployment that serves writes had to demand a write-capable token from
// everyone, because the only check ran at the door: a read_api token was
// refused at initialize, before it could so much as list the tools it was
// perfectly entitled to call (ADR-0018). What read_api reaches is decided per
// action from the requests it sends, which the generated table carries
// (ADR-0026), so the entry such a token gets is the catalog of the actions
// GitLab accepts from read_api. Nothing new decides what GitLab accepts; the
// decision is read from what the action sends and applied where the
// authority is actually known.
//
// The narrowing is per pool entry, and an entry is per token, so one client's
// read_api token cannot narrow another client's api token.
func applyTokenScope(entryCfg *config.ServerConfig) {
	gitlabclient.NarrowToTokenScope(entryCfg)
}

// tierSource returns the label the logs give to how entry's licensing tier
// was selected: configured by --tier, detected whole, or detected_provisional
// when a step of the probe went unanswered. Callers hold p.mu once the entry
// is published.
func (p *ServerPool) tierSource(entry *Entry) string {
	if p.cfg.TierExplicit {
		return "configured"
	}
	if entry.provisional != nil && entry.provisional.tier {
		return "detected_provisional"
	}
	return "detected"
}

// Size returns the current number of entries in the pool.
func (p *ServerPool) Size() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.entries)
}

// Stats returns a point-in-time [Snapshot] of pool metrics and state.
func (p *ServerPool) Stats() Snapshot {
	p.mu.RLock()
	size := len(p.entries)
	p.mu.RUnlock()

	return Snapshot{
		Hits:                        p.metrics.Hits.Load(),
		Misses:                      p.metrics.Misses.Load(),
		Evictions:                   p.metrics.Evictions.Load(),
		SizeEvictions:               p.metrics.SizeEvictions.Load(),
		BusyEvictions:               p.metrics.BusyEvictions.Load(),
		InvalidEvictions:            p.metrics.InvalidEvictions.Load(),
		RebuildEvictions:            p.metrics.RebuildEvictions.Load(),
		IdleEvictions:               p.metrics.IdleEvictions.Load(),
		RevalidationsFailed:         p.metrics.RevalidationsFailed.Load(),
		RevalidationsSucceeded:      p.metrics.RevalidationsSucceeded.Load(),
		RevalidationsTransient:      p.metrics.RevalidationsTransient.Load(),
		StaleCredentialEvictions:    p.metrics.StaleCredentialEvictions.Load(),
		RejectedCredentialEvictions: p.metrics.RejectedCredentialEvictions.Load(),
		BelowMinimumEvictions:       p.metrics.BelowMinimumEvictions.Load(),
		UnauthorizedKept:            p.metrics.UnauthorizedKept.Load(),
		TierResolvedEvictions:       p.metrics.TierResolvedEvictions.Load(),
		TierRedetections:            p.metrics.TierRedetections.Load(),
		CurrentSize:                 size,
		MaxSize:                     p.maxSize,
		CreatedAt:                   p.createdAt,
	}
}

// Close removes all entries from the pool. Active MCP sessions for evicted
// servers are not forcefully terminated — they will expire naturally via
// [StreamableHTTPOptions.SessionTimeout].
//
// It ends the tier re-detection sweep first and waits for it, so nothing the
// sweep asks GitLab or writes to the log outlives the pool: the sweep runs
// whatever the configuration says, and a server whose listener never came up
// closes its pool while the context the sweep was started with is still live.
func (p *ServerPool) Close() {
	p.stopSweeps()
	p.mu.Lock()
	defer p.mu.Unlock()
	for key := range p.entries {
		p.dropEntry(key, CausePoolClosed)
	}
	p.lru.Init()
	slog.Info("server pool: closed all entries")
}

// stopSweeps ends the sweeps Close ends and waits for their goroutines, an ask
// in flight included, since its context is the one ended. It runs without
// p.mu, which a tick takes.
func (p *ServerPool) stopSweeps() {
	p.sweepMu.Lock()
	stops := p.sweepStops
	p.sweepStops = nil
	p.sweepMu.Unlock()
	for _, stop := range stops {
		stop()
	}
	p.sweeps.Wait()
}

// dropEntry removes one entry and notifies the eviction callback with the cause
// that removed it. It is the only place an entry leaves p.entries with nothing
// in its place, so a new removal path cannot silently skip the notification,
// and taking the cause as an argument is what stops one being added without
// saying what it is; [ServerPool.replaceTier], the one place an entry is
// replaced under its key, notifies the callback with its own cause. Must be
// called with the write lock held; the caller remains responsible for the LRU
// list, which differs per path.
func (p *ServerPool) dropEntry(key string, cause EvictionCause) *Entry {
	entry, ok := p.entries[key]
	if !ok {
		return nil
	}
	delete(p.entries, key)
	if p.onEvict != nil {
		p.onEvict(entry, cause)
	}
	return entry
}

// evictLRU removes the least recently used entry that is not doing work of its
// own, falling back to the least recently used of all when every entry is.
// Must be called with write lock held.
//
// Skipping the busy ones is what makes [WithInUse] a protection rather than a
// delay. It used to take the tail unconditionally, which handed size pressure
// exactly the entries the idle sweep had just decided to keep: a credential
// whose only activity is an open subscriptions/listen refreshes nothing here,
// so it sits at the tail, and any caller could evict every quiet subscriber in
// the pool by presenting --max-http-clients credentials of its own, repeatably.
// The idle sweep declining to evict those entries an hour in was not much of a
// protection when a stranger could evict them in a second.
//
// The fallback is what keeps the pool bounded. An entry is only skipped in
// favor of another one, never in favor of growing past --max-http-clients, so
// a pool in which everything is busy still evicts its oldest, which is the case
// TestSharedServer_AnEvictedCredentialsListenIsEnded drives with a maximum of
// one. What a credential is told when that happens is [WithOnEvict]'s job.
//
// The scan costs one map lookup and one callback per entry it passes, under the
// write lock, and only when a full pool takes a new credential. It is short in
// practice because a kept entry is moved to the front by [ServerPool.evictIdle],
// so busy entries drift away from the tail rather than accumulating at it.
func (p *ServerPool) evictLRU() {
	victim, busy := p.lruVictimLocked()
	if victim == nil {
		return
	}
	key, _ := victim.Value.(string)
	if entry := p.dropEntry(key, CauseSizePressure); entry != nil {
		p.metrics.Evictions.Add(1)
		// Two messages rather than one message at two levels, so an operator
		// can grep for exactly this event. The busy one is the fallback firing:
		// it means the pool held nothing quiet to take, which is the condition
		// --max-http-clients exists to keep out of reach, and the number to
		// raise is on the line beside it.
		if busy {
			p.metrics.BusyEvictions.Add(1)
			slog.Warn("server pool: evicted an entry that was serving a subscription", entryLogArgs(entry,
				"pool_size", len(p.entries),
				"max_size", p.maxSize,
				"in_use", true,
			)...)
		} else {
			p.metrics.SizeEvictions.Add(1)
			slog.Info("server pool: evicted LRU entry", entryLogArgs(entry,
				"pool_size", len(p.entries),
				"max_size", p.maxSize,
				"in_use", false,
			)...)
		}
	}
	p.lru.Remove(victim)
}

// lruVictimLocked picks the element size pressure should drop: the least
// recently used entry the caller does not report as busy, or the tail when
// every entry is busy. Callers hold p.mu.
//
// busy reports that the scan found nothing unbusy and fell back to the tail,
// which is the event worth a warning: it is the only path on which a credential
// doing work of its own is taken. It is false when no [WithInUse] was
// registered, when the list is empty, and when the element returned names no
// entry, because in none of those cases did the pool decide against a
// subscription it could see.
func (p *ServerPool) lruVictimLocked() (victim *list.Element, busy bool) {
	back := p.lru.Back()
	if back == nil || p.inUse == nil {
		return back, false
	}
	for element := back; element != nil; element = element.Prev() {
		key, _ := element.Value.(string)
		// An element naming no entry is already stale, so dropping it costs
		// nobody anything and tidies the list.
		if entry, ok := p.entries[key]; !ok || !p.inUse(entry) {
			return element, false
		}
	}
	return back, true
}

// tokenHash returns a hex-encoded SHA-256 hash of the token.
func tokenHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// sessionKey returns a hex-encoded SHA-256 hash of the token combined with
// the GitLab URL. This ensures the same token against different GitLab
// instances results in separate pool entries.
func sessionKey(token, gitlabURL string) string {
	h := sha256.Sum256([]byte(token + "\x00" + gitlabURL))
	return hex.EncodeToString(h[:])
}

// credentialHashBytes is how much of the HMAC a credential handle keeps: 64
// bits, sixteen hex characters, which tells apart every credential one process
// meets while keeping a log line short.
const credentialHashBytes = 8

// credentialHashKey keys [CredentialHash]. It is drawn once per process and
// written nowhere, so a handle can be matched against another handle of the
// same process and against nothing else.
var credentialHashKey = newCredentialHashKey()

// newCredentialHashKey draws the key [CredentialHash] is computed under.
//
// crypto/rand.Read has not returned an error since Go 1.24: a broken entropy
// source ends the process inside the call instead. So there is no failure to
// handle here, and none that could be reached by a test.
func newCredentialHashKey() []byte {
	key := make([]byte, sha256.Size)
	_, _ = rand.Read(key)
	return key
}

// CredentialHash names a credential in a log line without writing any of it:
// the first eight bytes of an HMAC-SHA-256 of the token, under a key drawn once
// per process, in hex.
//
// It replaced the token's last four characters, which were credential material
// in clear: four characters of a working token on every pooled credential, or
// most of a short secret pasted where a token belongs. The handle keeps what
// the suffix was there for, tying a refusal, every line the pool writes about
// an entry from its build to whatever ends it ([entryLogArgs]), and an
// ignored-options warning to the same credential within one process, and
// nothing else. It is keyed rather than a plain digest so that a log cannot
// confirm a guess: hashing a candidate password yields its handle only with the
// key, and the key never leaves the process. The price is that an operator
// cannot compute the handle from a client's token, and that one credential's
// handle differs across restarts and between replicas.
//
// The name is load-bearing beyond this package: static analysis of clear-text
// logging treats a call whose name says it hashes as the end of a credential's
// flow, which is true of this function and would be false of a renamed suffix.
func CredentialHash(token string) string {
	mac := hmac.New(sha256.New, credentialHashKey)
	_, _ = mac.Write([]byte(token))
	return hex.EncodeToString(mac.Sum(nil)[:credentialHashBytes])
}

// recoverSweep keeps a panic raised inside a background sweep from taking the
// process down, and names the sweep that raised it.
//
// Every sweep calls back into the caller: the idle one asks whether an entry
// is still in use, and both evictions tell the caller to stop that
// credential's watchers. A panic in one of those is a bug in this process, but
// losing the goroutine to it is worse than the bug is: the sweep stops
// silently, and the pool then grows to its cap holding credentials nothing has
// re-checked since startup. Deferred by all three goroutines, so they recover
// the same way and the rule is stated once.
func recoverSweep(ctx context.Context, sweep string) {
	if r := recover(); r != nil {
		slog.ErrorContext(ctx, "server pool: "+sweep+" goroutine panicked", "panic", r)
	}
}

// sweepTick runs one sweep with the recovery around that tick alone, so a
// panic costs the tick and not the sweep.
//
// Recovering in the goroutine's own defer, which is where this started, only
// looks like it does the same thing: the panic unwinds the whole goroutine
// before the recover sees it, so the ticker is gone and no sweep ever runs
// again. That is precisely the outcome the comment above says is worse than
// the bug. The goroutine keeps its own defer as the last resort, for a panic
// raised outside the tick.
func sweepTick(ctx context.Context, sweep string, run func()) {
	defer recoverSweep(ctx, sweep)
	run()
}

// idleSweepCadence is how often the idle sweep runs.
//
// A quarter of the idle timeout, so an entry is noticed within a quarter of
// the deadline of passing it, floored at [idleSweepMinInterval] so a short
// timeout cannot turn the sweep into a busy loop, and overridden by
// idleSweepInterval where a test has to reach a tick.
func (p *ServerPool) idleSweepCadence() time.Duration {
	if p.idleSweepInterval > 0 {
		return p.idleSweepInterval
	}
	return max(p.idleTimeout/idleSweepDivisor, idleSweepMinInterval)
}

// StartIdleEviction launches a background goroutine that reclaims entries
// unused for longer than the configured idle timeout. Cancel the context to
// stop it. It is a no-op when idle eviction is disabled.
//
// Idle eviction runs independently of revalidation so that disabling one does
// not silently disable the other. It also needs no network I/O: an idle entry
// is dropped on its timestamp alone. That is the point, since the entries it
// reclaims are exactly the ones revalidation would otherwise keep pinging
// GitLab about on behalf of a client that is gone.
func (p *ServerPool) StartIdleEviction(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background() //nolint:contextcheck // defensive: nil-ctx guard for callers that pass uninitialized context
	}
	if p.idleTimeout <= 0 {
		slog.InfoContext(ctx, "server pool: idle eviction disabled")
		return
	}

	interval := p.idleSweepCadence()
	slog.InfoContext(ctx, "server pool: starting idle eviction",
		"idle_timeout", p.idleTimeout, "sweep_interval", interval)

	go func() {
		defer recoverSweep(ctx, "idle eviction")

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				slog.InfoContext(ctx, "server pool: idle eviction stopped")
				return
			case <-ticker.C:
				sweepTick(ctx, "idle eviction", p.evictIdle)
			}
		}
	}()
}

// evictIdle removes every entry whose last use is older than the idle timeout
// and that the caller does not report as still in use.
//
// Eviction ends what the entry owns: [WithOnEvict] is where the caller stops
// the credential's watchers and closes the streams it holds open, because the
// server that answered for it is shared and the entry is what said which
// credential a session belonged to. It is not the reference-drop it used to be
// when each credential had a server to itself.
//
// Which is why "idle" cannot be read off lastUsed alone. That timestamp is
// refreshed by pool hits, and a credential whose only activity is an open
// subscriptions/listen never produces one: its watcher polls GitLab directly.
// After --pool-idle-timeout such a client looked exactly like an abandoned one.
// [WithInUse] is how the caller answers that. It is consulted by
// [ServerPool.evictLRU] as well, so size pressure cannot take back what this
// sweep grants; only a credential GitLab has refused is evicted regardless.
func (p *ServerPool) evictIdle() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.idleTimeout <= 0 {
		return
	}
	cutoff := time.Now().Add(-p.idleTimeout)
	for key, entry := range p.entries {
		if entry.lastUsed.After(cutoff) {
			continue
		}
		if p.inUse != nil && p.inUse(entry) {
			// Kept, and its clock restarted: an entry doing work the pool
			// cannot see is not idle, and rechecking it every sweep would
			// otherwise cost a callback per sweep for as long as the work runs.
			//
			// Moved in the LRU as well, because the pool keeps two clocks and
			// this decision has to reach both. Restarting lastUsed alone left
			// the entry where it was, at the tail, since a subscription
			// refreshes nothing here, so the sweep protected it and size
			// pressure took it first. [ServerPool.evictLRU] is what enforces
			// the decision; this is what keeps the ordering honest, and what
			// keeps that scan short.
			entry.lastUsed = time.Now()
			p.lru.MoveToFront(entry.element)
			continue
		}
		p.lru.Remove(entry.element)
		p.dropEntry(key, CauseIdle)
		p.metrics.IdleEvictions.Add(1)
		slog.Info("server pool: evicted idle entry", entryLogArgs(entry,
			"pool_size", len(p.entries),
			"idle_for", time.Since(entry.lastUsed).Round(time.Second),
		)...)
	}
}

// StartRevalidation launches a background goroutine that periodically
// checks all pool entries for token validity using a lightweight GitLab API
// call. Entries that fail validation are evicted. Cancel the context to stop.
func (p *ServerPool) StartRevalidation(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background() //nolint:contextcheck // defensive: nil-ctx guard for callers that pass uninitialized context
	}

	if p.revalidateInterval <= 0 {
		slog.InfoContext(ctx, "server pool: token revalidation disabled")
		return
	}

	slog.InfoContext(ctx, "server pool: starting token revalidation", "interval", p.revalidateInterval)

	go func() {
		defer recoverSweep(ctx, "revalidation")

		ticker := time.NewTicker(p.revalidateInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				slog.InfoContext(ctx, "server pool: revalidation stopped")
				return
			case <-ticker.C:
				sweepTick(ctx, "revalidation", func() { p.revalidateAll(ctx) })
			}
		}
	}()
}

// revalidateAll checks each pool entry's token with the credential probe,
// [gitlabclient.Client.CheckCredentialDetail]. Entries GitLab refuses are
// evicted; entries whose check could not reach a verdict are left alone. Both
// warnings carry the status GitLab answered with, and the one that keeps an
// entry carries why no verdict was reached as well, since that warning can
// repeat on every round and is what an operator diagnoses the instance from.
//
// The probe and not an SDK call, because the probe's answer is read by status
// alone and never reported to the unauthorized hook. An SDK call's 401 is, and
// the one a deleted token gets names no cause, so the hook would claim the
// confirmation window and send a second probe about an entry this sweep is
// already evicting.
//
// The classification matters as much as the check. Evicting on any error at
// all makes a GitLab that is briefly unreachable, or answers 500 for ten
// seconds, drop every tenant's entry at once — and each is then rebuilt on its
// next request with a fresh credential probe, tier lookup, scope lookup and
// identity lookup, which is a thundering herd against an instance that has
// only just come back. [verifyCredential] is careful about exactly this
// distinction at admission time, and this path now inherits it.
func (p *ServerPool) revalidateAll(ctx context.Context) {
	p.mu.RLock()
	snapshot := make(map[string]*Entry, len(p.entries))
	maps.Copy(snapshot, p.entries)
	p.mu.RUnlock()

	for key, entry := range snapshot {
		if ctx.Err() != nil {
			return
		}

		p.revalidateEntry(ctx, key, entry)
	}
}

// revalidateEntry is one entry's turn of [ServerPool.revalidateAll]: the
// credential probe, and for an accepted fine-grained token the re-read of its
// grant and of the instance version, or for an accepted token whose kind is
// not known the question of its kind, all under the one context the sweep gives
// the entry, so a slow instance lengthens the sweep and never holds anything
// another tenant waits for.
func (p *ServerPool) revalidateEntry(ctx context.Context, key string, entry *Entry) {
	checkCtx, cancel := context.WithTimeout(ctx, p.detectTimeout)
	defer cancel()
	check := entry.client.CheckCredentialDetail(checkCtx)

	// An accepted credential refused the probe's own permission is read as
	// accepted: the question here is whether GitLab still takes the token, and
	// the entry already serves what its grant allows.
	switch check.Verdict {
	case gitlabclient.CredentialRefused:
		slog.WarnContext(ctx, "server pool: gitlab rejected a pooled credential, evicting entry", entryLogArgs(entry,
			"status", check.Status,
			"age", time.Since(entry.createdAt).Round(time.Second),
		)...)
		p.metrics.RevalidationsFailed.Add(1)
		p.evictByKey(key)
	case gitlabclient.CredentialAcceptedBelowMinimum:
		// Admitted while nothing said what its scopes were, and below the
		// minimum all along, since a token's scopes cannot change: it ends
		// as admission would have refused it, counted apart from a refusal.
		// GitLab still takes the token, which is what a revalidation asks,
		// so the round counts as one that succeeded, as the re-read of a
		// token's kind counts the same verdict; the eviction has its own
		// counter.
		p.metrics.RevalidationsSucceeded.Add(1)
		p.evictBelowMinimum(ctx, key, entry)
	case gitlabclient.CredentialAccepted, gitlabclient.CredentialAcceptedPermissionMissing:
		p.metrics.RevalidationsSucceeded.Add(1)
		p.mu.Lock()
		if e, ok := p.entries[key]; ok {
			e.lastValidated = time.Now()
		}
		p.mu.Unlock()
		// A busy entry is never rebuilt, since an accepted revalidation keeps
		// its credential inside the age ceiling, so this re-read is what keeps
		// a fine-grained token's authority in step with its instance, and what
		// learns the kind of a token its build could not tell.
		p.refreshAuthority(checkCtx, key, entry)
	default:
		slog.WarnContext(ctx, "server pool: token revalidation could not reach a verdict, keeping entry", entryLogArgs(entry,
			"status", check.Status,
			"error", check.Err,
			"age", time.Since(entry.createdAt).Round(time.Second),
		)...)
		p.metrics.RevalidationsTransient.Add(1)
	}
}

// evictStaleCredential removes an entry whose credential has not been checked
// against GitLab inside [ServerPool.maxCredentialAge], counting it apart from
// the evictions that mean GitLab said no.
func (p *ServerPool) evictStaleCredential(key string) {
	p.mu.Lock()
	entry, ok := p.entries[key]
	// Re-checked under the write lock, not just under the read lock that
	// spotted it: a concurrent request may already have rebuilt this key
	// between the two, and dropping that entry would throw away a check made
	// a moment ago and send the next caller round again.
	if !ok || p.maxCredentialAge <= 0 || time.Since(entry.lastValidated) <= p.maxCredentialAge {
		p.mu.Unlock()
		return
	}
	age := time.Since(entry.lastValidated).Round(time.Second)
	p.lru.Remove(entry.element)
	p.dropEntry(key, CauseStaleCredential)
	p.metrics.StaleCredentialEvictions.Add(1)
	p.mu.Unlock()

	slog.Info("server pool: credential not re-checked within the ceiling, rebuilding entry", entryLogArgs(entry,
		"unverified_for", age,
		"ceiling", p.maxCredentialAge,
	)...)
}

// evictByKey removes the entry with the given key from the pool.
func (p *ServerPool) evictByKey(key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if entry, ok := p.entries[key]; ok {
		p.lru.Remove(entry.element)
		p.dropEntry(key, CauseInvalidCredential)
		p.metrics.Evictions.Add(1)
		p.metrics.InvalidEvictions.Add(1)
		slog.Info("server pool: evicted invalid entry", entryLogArgs(entry, "pool_size", len(p.entries))...)
	}
}

// EvictServer removes every entry served by srv, and reports whether it found
// any.
//
// It exists for a build that fails after the entry is already cached. A server
// whose catalog registration ran in the background and failed is not usable and
// must not be handed to the next request for that credential: the pool would
// otherwise serve the poisoned entry until an idle timeout or a revalidation
// happened to replace it, which is an hour by default. Dropping it makes the
// next request rebuild, which is what a synchronous failure already does.
//
// Every entry rather than the first: one server now answers for every
// credential of a configuration shape, and a registration that failed failed
// for all of them. Stopping at the first match would leave the others holding a
// server with no tools, which is the exact condition this exists to clear.
//
// The scan is linear over the pool, which is bounded by --max-http-clients and
// only walked when a registration has failed, so it is not on any hot path.
func (p *ServerPool) EvictServer(srv *mcp.Server) bool {
	if srv == nil {
		return false
	}
	// Held across the search AND the removal. Releasing between the two would
	// let a replacement entry be built for the same key and then delete that
	// replacement instead: its sessions would go with it, and its own stateful
	// requests would start being refused as if they belonged to somebody else.
	p.mu.Lock()
	defer p.mu.Unlock()
	evicted := false
	for key, entry := range p.entries {
		// Through the nil-safe accessor rather than the field: the map is
		// never given a nil entry, so a separate guard here would be a
		// branch nothing can take, and the accessor keeps the same answer
		// if one ever were.
		if entry.Server() != srv {
			continue
		}
		p.lru.Remove(entry.element)
		p.dropEntry(key, CauseRebuild)
		p.metrics.Evictions.Add(1)
		p.metrics.RebuildEvictions.Add(1)
		evicted = true
		slog.Info("server pool: evicted entry whose build did not finish",
			entryLogArgs(entry, "pool_size", len(p.entries))...)
	}
	return evicted
}

// entryLogArgs returns args, the pairs a line about one pooled entry says of
// what happened to it, followed by the pairs every such line names the entry
// by ([credentialLogArgs]). Every line this package writes about one entry
// goes through it, from the one that creates the entry to the one that ends
// it, which is what lets an operator follow one credential through them all
// by its handle, and what keeps a line added later from forgetting the handle.
//
// An entry that is not there at all is named by an empty instance and handle,
// and one assembled without a configuration, as the tests assemble theirs, by
// an empty instance, rather than by a panic: a log line is not worth one in an
// eviction path.
//
// The build is the one the entry was made with, or, where nobody had read it
// then, the one its client has learned since: an entry whose build changed
// nothing it serves is kept as it was made ([ServerPool.keepResolvedTier]).
func entryLogArgs(entry *Entry, args ...any) []any {
	if entry == nil {
		return credentialLogArgs(nil, "", args...)
	}
	cfg := entry.serverConfig
	if cfg != nil && cfg.Build == edition.BuildUnknown && entry.client != nil {
		learned := *cfg
		learned.Build = entry.client.Build()
		cfg = &learned
	}
	return credentialLogArgs(cfg, entry.credentialHash, args...)
}

// credentialLogArgs returns args followed by the four pairs that name the
// credential a pool line is about: the instance it was presented to
// (gitlab_url), whether that instance is licensed (enterprise), which build of
// GitLab it runs (gitlab_build, since the start line names the server's own
// build as build), and the credential's handle ([CredentialHash]) under
// [telemetry.LogFieldCredentialHash], the name the OTLP export strips from
// every record. Nothing of the token itself, no unkeyed digest of it and not
// the pool key is among them.
//
// It takes the configuration and the handle rather than an entry because the
// lines about a fine-grained token's authority are written while its entry is
// still being built; [entryLogArgs] is the form every other line uses. args is
// clipped before the pairs are appended, so the pairs always land in a new
// array and never in spare capacity of a slice the caller still holds.
func credentialLogArgs(entryCfg *config.ServerConfig, handle string, args ...any) []any {
	gitlabURL, enterprise, build := "", false, edition.BuildUnknown
	if entryCfg != nil {
		gitlabURL, enterprise, build = entryCfg.GitLabURL, entryCfg.Enterprise(), entryCfg.Build
	}
	return append(slices.Clip(args),
		"gitlab_url", gitlabURL,
		"enterprise", enterprise,
		"gitlab_build", build.String(),
		telemetry.LogFieldCredentialHash, handle,
	)
}
