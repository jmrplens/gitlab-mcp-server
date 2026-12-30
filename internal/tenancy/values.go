// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tenancy

import "time"

// The policy values. Each constant has exactly the typedness of the literal it
// replaces at its site: untyped where the site was untyped, and time.Duration
// where the site multiplied by a time unit. So a site that aliases one compiles
// to what it compiled to before, and a deliberate change of value edits the
// constant here and its frozen pin in values_test.go, two lines in one package
// (INV-021).
//
// Each group names the rows that read it. The reasons stay in the comments of
// the sites, where the gate finds them; what is here is the number.

// Holdings (HLD-001 to HLD-004, HLD-007, HLD-010, HLD-011, RTC-005).
const (
	// SessionHeldDivisor is the share of the held-request ceiling the
	// stateful sessions may number, as its reciprocal: a half, so the held
	// slot each session takes for its standalone stream leaves at least half
	// of the held slots to calls (HLD-010).
	SessionHeldDivisor = 2
	// HeldRequestDescriptors is how many file descriptors one request the
	// process holds open costs it: the caller's connection and the one to
	// GitLab (HLD-011, measured through cmd/bench_resources' held mode).
	HeldRequestDescriptors = 2
	// DescriptorSpareDivisor is the share of the process's descriptor limit
	// the held-request ceiling leaves spare, as its reciprocal: an eighth
	// (HLD-011).
	DescriptorSpareDivisor = 8
	// FallbackDescriptorLimit is the descriptor limit the held-request
	// ceiling is sized against where the platform has none to read (HLD-011).
	FallbackDescriptorLimit = 1024
	// ListenStreamsPerCredential is how many subscriptions/listen streams one
	// credential may hold open (HLD-001).
	ListenStreamsPerCredential = 64
	// ListenStreamsPerProcess is how many subscriptions/listen streams the
	// process holds open across every credential (HLD-002).
	ListenStreamsPerProcess = 512
	// WatchersPerCredential is how many resource watchers one credential's
	// manager holds (HLD-003).
	WatchersPerCredential = 10
	// WatchersPerProcess is how many resource watchers the process holds
	// across every credential (HLD-004).
	WatchersPerProcess = 512
	// WatchLease is how long a watch runs at its own cadence without traffic
	// before it is demoted (HLD-007).
	WatchLease = 30 * time.Minute
	// WatchSlowInterval is the poll a demoted watch runs at (HLD-007).
	WatchSlowInterval = 10 * time.Minute
	// WatchMaxLifetime is when a watch stops however it is used (HLD-007).
	WatchMaxLifetime = 24 * time.Hour
	// WatchBaseInterval is the poll a watch starts at (HLD-007).
	WatchBaseInterval = 15 * time.Second
	// WatchMinInterval is the fastest poll a watch may run at (HLD-007; the
	// five-second floor HLD-003's cap is sized against).
	WatchMinInterval = 5 * time.Second
	// WatchRateLimitPause is the first pause of every watcher of a manager
	// that saw a GitLab 429 (RTC-005).
	WatchRateLimitPause = 30 * time.Second
	// WatchRateLimitPauseMax is the longest that pause doubles to (RTC-005).
	WatchRateLimitPauseMax = 5 * time.Minute
	// WatchRateLimitJitter is the fraction the pause is spread by (RTC-005).
	WatchRateLimitJitter = 0.2
)

// Rates (RTC-001 to RTC-003, RTC-006 to RTC-008).
const (
	// ToolCallRateHTTP is the tool-call bucket's refill, in requests a second,
	// an HTTP deployment gets unless it says otherwise (RTC-001).
	ToolCallRateHTTP = 10
	// ToolCallRateEnvDefault is the refill stdio gets when nothing is set:
	// zero, which switches the limiter off (RTC-001; the spec changes no
	// value). The HTTP environment overlay passes it too, but only as its
	// parser's default for an empty value, which the overlay's presence check
	// never lets through, so HTTP with nothing set keeps ToolCallRateHTTP.
	ToolCallRateEnvDefault = 0
	// ToolCallBurst is the tool-call bucket's size (RTC-001).
	ToolCallBurst = 40
	// ToolCallRateMax is the highest refill an operator may configure
	// (RTC-001).
	ToolCallRateMax = 1000
	// ToolCallBurstMax is the largest bucket an operator may configure
	// (RTC-001).
	ToolCallBurstMax = 10000
	// CompletionFactor is how much larger and faster the completion bucket is
	// than the tool-call one (RTC-002).
	CompletionFactor = 10
	// CatalogDivisor is how much slower the tools/list bucket refills than the
	// tool-call one (RTC-003).
	CatalogDivisor = 10
	// CatalogProcessRate is how many tools the process lists a second across
	// every credential, the refill of the tools/list bucket keyed on the
	// process beside each entry's (RTC-007).
	CatalogProcessRate = 3000
	// CatalogProcessBurst is how many tools that bucket holds (RTC-007).
	CatalogProcessBurst = 48000
	// DiscoveryRate is the refill, in requests a second, of the bucket one
	// client address draws on for the documents this server publishes without
	// a credential, the two server cards and the RFC 9728 metadata, unless the
	// operator says otherwise (RTC-008).
	DiscoveryRate = 20
	// DiscoveryBurst is that bucket's size (RTC-008).
	DiscoveryBurst = 200
	// DiscoveryRateMax is the highest refill an operator may configure
	// (RTC-008).
	DiscoveryRateMax = 1000
	// DiscoveryBurstMax is the largest bucket an operator may configure
	// (RTC-008).
	DiscoveryBurstMax = 10000
	// DiscoveryTrackedAddresses is how many client addresses those buckets are
	// kept for at once; a new address past it takes the place of the one used
	// least recently (RTC-008).
	DiscoveryTrackedAddresses = 4096
	// DiscoveryRetryAfter is the Retry-After a refused discovery request
	// advertises: the whole second in which a bucket refilling at
	// DiscoveryRate has a request to give again (RTC-008).
	DiscoveryRetryAfter = 1 * time.Second
	// UpstreamRetries is how many times a failed GitLab request is re-sent
	// (RTC-006).
	UpstreamRetries = 2
	// UpstreamRetryWaitMax caps one wait between attempts (RTC-006).
	UpstreamRetryWaitMax = 5 * time.Second
	// UpstreamRetryStep is the per-attempt wait for a failure that is not a
	// 429 (RTC-006).
	UpstreamRetryStep = 700 * time.Millisecond
)

// The pool (POL-001, POL-004, POL-006).
const (
	// PoolSize is how many entries the pool keeps unless the operator says
	// otherwise (POL-001).
	PoolSize = 100
	// PoolSizeMax is the largest pool an operator may configure (POL-001).
	PoolSizeMax = 10000
	// PoolIdleTimeout is how long an entry may go unused before it is
	// reclaimed (POL-004).
	PoolIdleTimeout = 1 * time.Hour
	// PoolIdleTimeoutMax is the longest idle timeout an operator may configure
	// (POL-004).
	PoolIdleTimeoutMax = 24 * time.Hour
	// PoolIdleSweepDivisor sets the idle sweep's cadence as a fraction of the
	// timeout (POL-004).
	PoolIdleSweepDivisor = 4
	// PoolIdleSweepFloor is the floor under that cadence (POL-004).
	PoolIdleSweepFloor = 1 * time.Minute
	// CredentialProbes is how many credential probes the pool runs at once
	// (POL-006).
	CredentialProbes = 16
	// CredentialProbeWait is how long a build waits for a probe slot
	// (POL-006).
	CredentialProbeWait = 5 * time.Second
)

// Admission (ADM-002, ADM-005, ADM-006, ADM-008 to ADM-010, ADM-014, IDN-011,
// END-005).
const (
	// UpstreamRetryAfter is the Retry-After a gate refusal advertises when
	// GitLab failed the verification without saying when to come back
	// (ADM-002), and the one the three ceilings on the process's own work
	// advertise, the verification slots (ADM-014), the stateful sessions
	// (HLD-010) and the held requests (HLD-011).
	UpstreamRetryAfter = 30 * time.Second
	// OAuthCacheTTL is how long a verified OAuth token is reused (ADM-005).
	OAuthCacheTTL = 15 * time.Minute
	// OAuthCacheTTLFloor is the shortest cache lifetime an operator may
	// configure (ADM-005).
	OAuthCacheTTLFloor = 1 * time.Minute
	// OAuthCacheTTLMax is the longest cache lifetime an operator may configure
	// (ADM-005).
	OAuthCacheTTLMax = 2 * time.Hour
	// OAuthCacheSweepDivisor sets the cache sweep's cadence as a fraction of
	// the lifetime (ADM-005).
	OAuthCacheSweepDivisor = 4
	// OAuthCacheSweepFloor is the floor under that cadence (ADM-005).
	OAuthCacheSweepFloor = 30 * time.Second
	// OAuthCacheCapacity is how many verified OAuth identities the cache
	// holds before an expired or least recently used one makes room
	// (ADM-005). It equals PoolSizeMax, the largest pool an operator may
	// configure, and the values test holds the two equal.
	OAuthCacheCapacity = 10000
	// OAuthVerifications is how many OAuth token verifications the process
	// runs at once (ADM-014).
	OAuthVerifications = 16
	// OAuthVerificationWait is how long a verification waits for one of those
	// slots before it is refused (ADM-014).
	OAuthVerificationWait = 5 * time.Second
	// RejectedTokenTTL is how long a rejected token is remembered (ADM-006).
	RejectedTokenTTL = 5 * time.Minute
	// RejectedTokenCapacity is how many rejected tokens are remembered
	// (ADM-006).
	RejectedTokenCapacity = 4096
	// CredentialMaxAge is the longest an entry serves on the strength of one
	// credential check (ADM-008).
	CredentialMaxAge = 1 * time.Hour
	// CredentialMaxAgeCeiling is the largest age the pool option honors
	// (ADM-008).
	CredentialMaxAgeCeiling = 24 * time.Hour
	// RevalidateInterval is how often every entry's credential is re-probed,
	// and on stdio how often the process's fine-grained token is re-read
	// (ADM-009).
	RevalidateInterval = 15 * time.Minute
	// RevalidateIntervalMax is the longest interval an operator may configure
	// (ADM-009).
	RevalidateIntervalMax = 24 * time.Hour
	// UnexplainedRefusalCooldown is how long a 401 that named no cause waits
	// before another one is confirmed with a probe (ADM-010).
	UnexplainedRefusalCooldown = 30 * time.Second
	// RequestStateTTL is how long signed multi-round-trip request state stays
	// usable (IDN-011).
	RequestStateTTL = 10 * time.Minute
	// SessionIdleTimeout is how long a stateful session may sit idle before
	// the SDK closes it (END-005).
	SessionIdleTimeout = 30 * time.Minute
	// SessionIdleTimeoutMax is the longest idle timeout an operator may
	// configure (END-005).
	SessionIdleTimeoutMax = 24 * time.Hour
)

// Authentication failure budgets (AUB-001 to AUB-006).
const (
	// AuthFailureLimit is how many failed authentications one address may
	// produce inside the window before it is blocked (AUB-001).
	AuthFailureLimit = 10
	// AuthFailureWindow is the window that budget counts in, and the step the
	// distinct-credential escalation is built from (AUB-001, AUB-003).
	AuthFailureWindow = 1 * time.Minute
	// AuthFailureLimitMax is the largest limit an operator may configure
	// (AUB-001).
	AuthFailureLimitMax = 100000
	// AuthFailureWindowMax is the longest window an operator may configure
	// (AUB-001).
	AuthFailureWindowMax = 24 * time.Hour
	// TransportSourceDistinctKeys is how many distinct failing primary keys
	// one transport source may produce inside the window (AUB-002).
	TransportSourceDistinctKeys = 500
	// AuthDistinctTokenLimit is how many distinct refused credentials one
	// address may have inside its window before it is blocked (AUB-003).
	AuthDistinctTokenLimit = 50
	// AuthDistinctTokenWindow is the window that budget counts in (AUB-003).
	AuthDistinctTokenWindow = 10 * time.Minute
	// AuthDistinctTokenLimitMax is the largest limit an operator may configure
	// (AUB-003).
	AuthDistinctTokenLimitMax = 100000
	// AuthDistinctTokenWindowMax is the longest window an operator may
	// configure (AUB-003).
	AuthDistinctTokenWindowMax = 24 * time.Hour
	// AuthEscalationFirst is the first block's length in steps (AUB-003).
	AuthEscalationFirst = 1
	// AuthEscalationSecond is the second block's length in steps (AUB-003).
	AuthEscalationSecond = 10
	// AuthEscalationThird is the third and every later block's length in
	// steps (AUB-003).
	AuthEscalationThird = 60
	// AuthTrackedSources is how many keys each authentication table tracks:
	// the failure table, the distinct-credential table and the /48 table
	// (AUB-004).
	AuthTrackedSources = 4096
	// AuthSweepInterval is how often the authentication tables, and the
	// discovery documents' table of RTC-008, are swept (AUB-005).
	AuthSweepInterval = 5 * time.Minute
	// AuthNetworkFailingPrefixes is how many distinct IPv6 /64s inside one
	// /48 may have a credential refused inside AUB-003's window before the
	// /48 is blocked (AUB-006).
	AuthNetworkFailingPrefixes = 10
)

// The tier (AUT-003).
const (
	// TierNamespacePageSize is the page size of the namespace listing the
	// tier probe reads (AUT-003).
	TierNamespacePageSize = 100
	// TierNamespaceMaxPages is how many pages of it the probe reads at most
	// (AUT-003).
	TierNamespaceMaxPages = 10
	// TierMembershipPageSize is the page size of the top-level groups the tier
	// probe reads on GitLab.com, each with the licensed features its plan
	// carries (AUT-003). It is GitLab's largest page, at which the document
	// costs 22 of the 250 GitLab refuses a query above.
	TierMembershipPageSize = 100
	// TierMembershipMaxPages is how many pages of them the probe reads at most
	// (AUT-003).
	TierMembershipMaxPages = 10
	// TierMembershipTimeout bounds the membership step on a clock of its own,
	// so the license and namespace steps before it cannot spend it (AUT-003,
	// issue 1782). It covers one page with its two retries, or several
	// healthy pages.
	TierMembershipTimeout = 8 * time.Second
	// TierProvisionalRetry is how long a pool entry serves a provisional tier,
	// or a build nobody read, before it is first asked again, and how often the
	// pool's sweep looks for one whose wait is over (AUT-010).
	TierProvisionalRetry = 1 * time.Minute
	// TierProvisionalRetryMax is the longest the wait between two asks of a
	// tier or a build that stays unread grows to, doubling from
	// TierProvisionalRetry (AUT-010).
	TierProvisionalRetryMax = 15 * time.Minute
)
