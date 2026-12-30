// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package gitlab

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"
	"golang.org/x/oauth2"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/mcpotel"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/telemetry"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tenancy"
)

// Client wraps the official GitLab API client with project-specific configuration.
// It includes connection resilience: when GitLab is unreachable at startup, the
// server enters degraded mode and automatically recovers when connectivity is restored.
type Client struct {
	inner   *gl.Client
	baseURL string

	// tier holds the resolved GitLab licensing tier (Free/Premium/Ultimate).
	// IsEnterprise() derives the legacy Premium/Ultimate notion from it. Stored
	// atomically for lock-free reads in the hot path, and as an int64 because
	// edition.Tier is an int: int to int64 is a widening on every platform Go
	// supports, so the store is a plain conversion rather than a narrowing
	// that would have to be argued safe. Used to select EE-specific API
	// queries (e.g. GraphQL branch rules with approval rules, code owner
	// approval, external status checks).
	tier atomic.Int64

	// tierPinned records that the operator named the tier (GITLAB_MCP_TIER or
	// --tier) through [Client.PinTier]. The edition probe then leaves tier
	// alone: /api/v4/version reports only whether the build is enterprise, so
	// letting it write would turn a pinned Ultimate into Premium, and a pinned
	// Free against an enterprise build into Premium, after the catalog was
	// registered for the pinned tier (issue 1016).
	tierPinned atomic.Bool

	// bearerAuth selects the auth scheme for the raw probes this client
	// makes outside the SDK (health/version, credential check): true sends
	// "Authorization: Bearer" (oauth HTTP mode, where gloas- tokens are
	// only valid as Bearer), false sends PRIVATE-TOKEN (PAT clients).
	bearerAuth bool

	// retriesDisabled records that the client was built with client-go's
	// retries off, which a request carrying a retry check of its own would
	// otherwise bypass: client-go asks such a check alone. See
	// [Client.membershipRetry].
	retriesDisabled bool

	// unbound marks the credential-less client from [NewUnboundClient], which
	// refuses every request. Handlers on a shared server capture it and resolve
	// the caller's own through [Client.For], so a handler that still holds this
	// one is a request nothing could attribute to a credential. See
	// [Client.IsUnbound].
	unbound bool

	// Connection resilience: lazy initialization with rate-limited recovery.
	healthURL    string       // Direct API URL for health checks (bypasses SDK)
	token        string       // Token for health check authentication
	healthClient *http.Client // Raw HTTP client without resilience wrapper

	// maxResponse caps how many bytes of one decompressed response body this
	// client will read. See [DefaultMaxResponseBytes].
	maxResponse atomic.Int64

	// destination is what this client may open a connection to. It is read
	// per request by [destinationTransport] and enforced at the dialer, so it
	// covers the first hop and every redirect alike. See [destinationPolicy]
	// and ADR-0022.
	destination atomic.Pointer[destinationPolicy]

	// initialized tracks whether Initialize() completed successfully.
	// Uses atomic.Bool for lock-free reads in the hot path (EnsureInitialized).
	initialized atomic.Bool
	// needsLazyInit is set when startup Initialize() fails, enabling
	// EnsureInitialized to attempt recovery on the next API call.
	needsLazyInit atomic.Bool
	// initMu serializes lazy re-initialization attempts.
	initMu sync.Mutex
	// lastInitAttempt prevents thundering herd on a recovering GitLab instance.
	lastInitAttempt time.Time

	// version is the instance version the last answered read of
	// /api/v4/version reported, when it is one ([validVersion]), and "" when
	// what it reported is not; nil before any read answered. See
	// [Client.Version].
	version atomic.Pointer[string]
	// plan is the instance plan the same read reported from GitLab 19.6 on,
	// as [parseInstancePlan] keeps it; nil before any read answered. It is
	// stored before version, so a reader that finds a version finds the plan
	// of that read or a later one. See [Client.tierFromInstancePlan].
	plan atomic.Pointer[instancePlan]
	// enterprise is the edition the same read reported, nil when it named
	// none or before any read answered; stored before version, as plan is.
	// See [Client.editionAsRead].
	enterprise atomic.Pointer[bool]
	// build is the build GET /license told apart where the version read said
	// nothing about it, an [edition.Build]. See [Client.ResolveBuild].
	build atomic.Uint32
	// versionRefusal is GitLab's sentence when it accepted this client's
	// credential and refused it /api/v4/version for a fine-grained permission
	// the token's grant lacks; nil otherwise. See [Client.VersionRefusal].
	versionRefusal atomic.Pointer[string]

	// onUnauthorized is told when GitLab answers a call made with this
	// client's credential with 401, and what the 401 said. The server pool
	// uses it to stop serving a credential GitLab has refused, instead of
	// serving it until the periodic check notices. See [Client.SetOnUnauthorized].
	onUnauthorized atomic.Pointer[func(UnauthorizedAnswer)]
	// unauthorizedOnce makes a 401 naming the credential reach the hook once:
	// the verdict is final, so a second one would only repeat it.
	unauthorizedOnce sync.Once
	// onRecovered is told when a lazy re-initialization succeeds. A stdio
	// start uses it to ask again what it could not ask while the instance was
	// away. See [Client.SetOnRecovered].
	onRecovered atomic.Pointer[func()]

	// authority is what this client's credential may do as a fine-grained
	// personal access token, nil for any other credential. See
	// [Client.Authority].
	authority atomic.Pointer[finegrained.Authority]
}

// SetOnUnauthorized registers fn to run when GitLab answers a call made with
// this client's credential with 401, and says what the 401 named. fn runs on
// the goroutine that made the call, so it must be cheap and must not block; a
// nil fn clears it.
//
// The two answers arrive differently, because they mean different things. A
// 401 naming the credential ([UnauthorizedCredential]) is GitLab's verdict on
// it, and reaches fn once for the client's lifetime. A 401 naming nothing
// ([UnauthorizedUnexplained]) reaches fn every time: it may be a permission
// refusal of one call, which says nothing about the next, so it must neither
// stand for the credential's verdict nor use up the one delivery that verdict
// gets. Deciding how often to act on it is fn's business.
//
// Only the SDK's requests are reported. The raw probes this client makes
// outside the SDK are not, since their callers act on the answer themselves.
func (c *Client) SetOnUnauthorized(fn func(UnauthorizedAnswer)) {
	if fn == nil {
		c.onUnauthorized.Store(nil)
		return
	}
	c.onUnauthorized.Store(&fn)
}

// notifyUnauthorized tells the registered callback what a 401 named: once for
// a 401 naming the credential, every time for one naming nothing.
func (c *Client) notifyUnauthorized(answer UnauthorizedAnswer) {
	fn := c.onUnauthorized.Load()
	if fn == nil {
		return
	}
	if answer == UnauthorizedCredential {
		c.unauthorizedOnce.Do(func() { (*fn)(answer) })
		return
	}
	(*fn)(answer)
}

// SetOnRecovered registers fn to run each time a lazy re-initialization
// succeeds ([Client.EnsureInitialized]); a nil fn clears it. fn runs on the
// goroutine whose SDK request recovered the client, holding the
// initialization lock and before that request is sent, so it must be cheap
// and must not block: a stdio start hands it a send that does not wait, and
// asks GitLab what it could not ask at startup on a goroutine of its own.
func (c *Client) SetOnRecovered(fn func()) {
	if fn == nil {
		c.onRecovered.Store(nil)
		return
	}
	c.onRecovered.Store(&fn)
}

// initCooldown is the minimum interval between lazy re-initialization attempts
// to prevent thundering herd on a recovering GitLab instance.
const initCooldown = 30 * time.Second

// healthTimeout is the HTTP timeout for direct health check requests
// used during initialization (bypasses the SDK transport chain).
const healthTimeout = 10 * time.Second

// versionAPIPath is the GitLab Version API endpoint used for health and
// edition probes.
const versionAPIPath = "/api/v4/version"

// namespacePlanPageSize and namespacePlanMaxPages bound the namespace listing
// the tier probe reads.
//
// One page was not enough: a caller whose only paid namespace sat past the
// hundredth resolved Free, and nothing said so. The probe now pages, and two
// things keep that from becoming a cost on every credential. It stops at the
// first Ultimate, since no later namespace can raise the answer, so the case
// this exists for is usually settled by the first page. And it stops after
// namespacePlanMaxPages either way, because an account may administer
// thousands and refining a tier is not worth walking all of them; a caller
// past that bound resolves lower than they should, which the warning and the
// explicit tier both answer.
const (
	namespacePlanPageSize = tenancy.TierNamespacePageSize // register row AUT-003
	namespacePlanMaxPages = tenancy.TierNamespaceMaxPages // register row AUT-003
)

// GitLabDotComHost is the canonical host for GitLab SaaS-only features.
const GitLabDotComHost = "gitlab.com"

// SetTier records the resolved GitLab licensing tier for this client.
func (c *Client) SetTier(t edition.Tier) { c.tier.Store(int64(t)) }

// Tier returns the resolved GitLab licensing tier for this client.
func (c *Client) Tier() edition.Tier { return edition.Tier(c.tier.Load()) }

// PinTier records a tier the operator named, and keeps it: nothing the client
// learns about the instance afterwards replaces it, a lazy re-initialization
// included. The catalog a process registers is built for this tier, so a
// handler reading [Client.IsEnterprise] must answer for the same one.
func (c *Client) PinTier(t edition.Tier) {
	c.tier.Store(int64(t))
	c.tierPinned.Store(true)
}

// TierPinned reports whether the tier was named by the operator rather than
// detected.
func (c *Client) TierPinned() bool { return c.tierPinned.Load() }

// SetEnterprise marks the client as connected to a Premium/Ultimate instance.
// It sets the tier to Premium when v is true and Free when v is false; callers
// needing the Premium/Ultimate distinction should use [Client.SetTier]. A tier
// set with [Client.PinTier] is left as it is, since the edition says less
// than the pin does.
func (c *Client) SetEnterprise(v bool) {
	if c.tierPinned.Load() {
		return
	}
	if v {
		c.SetTier(edition.Premium)
		return
	}
	c.SetTier(edition.Free)
}

// IsEnterprise reports whether the GitLab instance is Premium/Ultimate, derived
// from the resolved tier (tier >= Premium).
func (c *Client) IsEnterprise() bool { return c.Tier().IsEnterprise() }

// IsGitLabDotCom reports whether the client is configured for GitLab.com.
func (c *Client) IsGitLabDotCom() bool {
	if c == nil {
		return false
	}
	return IsGitLabDotComURL(c.baseURL)
}

// IsGitLabDotComURL reports whether rawURL targets the canonical GitLab.com host.
func IsGitLabDotComURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Hostname(), GitLabDotComHost)
}

// NewClient creates an authenticated GitLab client from the provided configuration.
// When cfg.SkipTLSVerify is true, TLS certificate verification is disabled (for self-signed certs).
// The client includes a resilience transport that enables automatic recovery
// when GitLab becomes available after being unreachable at startup.
func NewClient(cfg *config.Config) (*Client, error) {
	pools := buildDestinationPools(cfg.SkipTLSVerify)
	baseURL, login := splitBaseLogin(cfg.GitLabURL)

	c := &Client{
		baseURL:         baseURL,
		healthURL:       strings.TrimRight(baseURL, "/") + versionAPIPath,
		token:           cfg.GitLabToken,
		retriesDisabled: cfg.DisableRetries,
	}
	c.SetTier(cfg.Tier)
	c.maxResponse.Store(DefaultMaxResponseBytes)
	c.destination.Store(newDestinationPolicy(baseURL, false, allowPrivateInstances()))
	c.healthClient = newHealthClient(pools, baseURL, c)
	c.healthClient.Transport = withBaseLogin(c.healthClient.Transport, baseURL, login)

	sdkHTTPClient := &http.Client{
		Transport:     withBaseLogin(apiTransport(pools, c), baseURL, login),
		CheckRedirect: credentialSafeRedirect(baseURL),
	}

	options := []gl.ClientOptionFunc{
		gl.WithBaseURL(baseURL),
		gl.WithHTTPClient(sdkHTTPClient),
	}
	options = append(options, requestOptions()...)
	options = append(options, retryOptions()...)
	if cfg.DisableRetries {
		options = append(options, gl.WithoutRetries())
	}

	inner, err := gl.NewClient(
		cfg.GitLabToken,
		options...,
	)
	if err != nil {
		return nil, fmt.Errorf("creating gitlab client: %w", err)
	}

	c.inner = inner
	return c, nil
}

// NewClientWithToken creates an authenticated GitLab client with explicit
// parameters. Unlike [NewClient], it does not require a full [config.Config]
// and is designed for use in the server pool where each client has a
// unique token but shares the same base URL and TLS settings.
// The client includes a resilience transport that enables automatic recovery
// when GitLab becomes available after being unreachable.
func NewClientWithToken(baseURL, token string, skipTLSVerify bool) (*Client, error) {
	return NewClientWithTokenRetries(baseURL, token, skipTLSVerify, false)
}

// NewClientWithTokenRetries is [NewClientWithToken] with the retry policy
// exposed: disableRetries turns off client-go's retryablehttp wrapper
// (RetryMax 5, linear backoff), which unit tests need — a pooled client
// probing a mock that answers 5xx otherwise sleeps through the whole
// credential-check deadline instead of reading the answer it already has.
func NewClientWithTokenRetries(baseURL, token string, skipTLSVerify, disableRetries bool) (*Client, error) {
	return newTokenClient(baseURL, token, skipTLSVerify, disableRetries, maxRetryBackoff)
}

// newTokenClient is the body of [NewClientWithTokenRetries] with the backoff
// ceiling passed in rather than read from [maxRetryBackoff]. See
// [retryOptionsWithCeiling] for why that seam exists; every caller outside a
// test passes the package constant.
func newTokenClient(baseURL, token string, skipTLSVerify, disableRetries bool, retryCeiling time.Duration) (*Client, error) {
	pools := buildDestinationPools(skipTLSVerify)

	c := &Client{
		baseURL:         baseURL,
		healthURL:       strings.TrimRight(baseURL, "/") + versionAPIPath,
		token:           token,
		retriesDisabled: disableRetries,
	}
	c.maxResponse.Store(DefaultMaxResponseBytes)
	c.destination.Store(newDestinationPolicy(baseURL, false, allowPrivateInstances()))
	c.healthClient = newHealthClient(pools, baseURL, c)

	sdkHTTPClient := &http.Client{
		Transport:     apiTransport(pools, c),
		CheckRedirect: credentialSafeRedirect(baseURL),
	}

	options := []gl.ClientOptionFunc{
		gl.WithBaseURL(baseURL),
		gl.WithHTTPClient(sdkHTTPClient),
	}
	options = append(options, requestOptions()...)
	options = append(options, retryOptionsWithCeiling(retryCeiling)...)
	if disableRetries {
		options = append(options, gl.WithoutRetries())
	}

	inner, err := gl.NewClient(
		token,
		options...,
	)
	if err != nil {
		return nil, fmt.Errorf("creating gitlab client: %w", err)
	}

	c.inner = inner
	return c, nil
}

// NewOAuthClientWithToken creates a GitLab client that authenticates with
// "Authorization: Bearer" instead of the PRIVATE-TOKEN header. The server
// pool uses it in oauth HTTP mode, where every credential arrives as a
// Bearer token: an OAuth access token (gloas-...) is ONLY valid as Bearer —
// GitLab rejects it in PRIVATE-TOKEN — while personal access tokens are
// valid in both schemes, so forwarding exactly as received is correct for
// every token kind the mode admits.
func NewOAuthClientWithToken(baseURL, token string, skipTLSVerify bool) (*Client, error) {
	pools := buildDestinationPools(skipTLSVerify)

	c := &Client{
		baseURL:    baseURL,
		healthURL:  strings.TrimRight(baseURL, "/") + versionAPIPath,
		token:      token,
		bearerAuth: true,
	}
	c.maxResponse.Store(DefaultMaxResponseBytes)
	c.destination.Store(newDestinationPolicy(baseURL, false, allowPrivateInstances()))
	c.healthClient = newHealthClient(pools, baseURL, c)

	sdkHTTPClient := &http.Client{
		Transport:     apiTransport(pools, c),
		CheckRedirect: credentialSafeRedirect(baseURL),
	}

	options := []gl.ClientOptionFunc{
		gl.WithBaseURL(baseURL),
		gl.WithHTTPClient(sdkHTTPClient),
	}
	options = append(options, requestOptions()...)
	options = append(options, retryOptions()...)

	inner, err := gl.NewAuthSourceClient(
		gl.OAuthTokenSource{TokenSource: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token})},
		options...,
	)
	if err != nil {
		return nil, fmt.Errorf("creating gitlab oauth client: %w", err)
	}

	c.inner = inner
	return c, nil
}

// HTTPTransport returns the GitLab HTTP transport configured with the same TLS
// policy used by authenticated GitLab clients.
//
// A request made through it carries no destination policy, so the dialer
// applies tier A and nothing else, as it always has: a caller that borrows the
// transport chose its own destination (ADR-0022). Without skipped
// verification it is the permissive half of [sharedDestinationPools], which is
// the pool such a request belongs in: a connection it finds there leads to an
// address tier A allows, and one it opens is one any request routed there
// would have been allowed to dial as well.
//
// Every request it sends is counted in [UpstreamRequests], as the requests of
// this package's own clients are: the OAuth verifier is its borrower, and a
// verification spends the budgets GitLab keeps as a tool call does.
func HTTPTransport(skipTLSVerify bool) http.RoundTripper {
	return upstreamCountedTransport{base: buildBaseTransport(skipTLSVerify)}
}

// Ping validates connectivity and authentication by calling the GitLab version endpoint.
// Returns the GitLab version string on success.
// Callers should wrap ctx with context.WithTimeout to bound the network round-trip.
func (c *Client) Ping(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	// client-go builds every request from context.Background() and only
	// WithContext replaces it, so without this the caller's deadline bounds
	// the check above and nothing else.
	v, _, err := c.inner.Version.GetVersion(gl.WithContext(ctx))
	if err != nil {
		return "", fmt.Errorf("gitlab ping failed: %w", err)
	}
	if v == nil || v.Version == "" {
		return "", errors.New("gitlab ping failed: empty version in response")
	}
	return v.Version, nil
}

// CurrentUserInfo holds the identity of the authenticated GitLab user.
type CurrentUserInfo struct {
	UserID   int
	Username string
}

// CurrentUser returns the identity of the authenticated GitLab user.
// It calls the /user API endpoint and returns both the numeric ID and username.
func (c *Client) CurrentUser(ctx context.Context) (*CurrentUserInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	u, _, err := c.inner.Users.CurrentUser(gl.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("fetching current user: %w", err)
	}
	return &CurrentUserInfo{UserID: int(u.ID), Username: u.Username}, nil
}

// CurrentUsername returns the username of the authenticated GitLab user.
//
// Deprecated: Use [Client.CurrentUser] which returns both ID and username.
func (c *Client) CurrentUsername(ctx context.Context) (string, error) {
	info, err := c.CurrentUser(ctx)
	if err != nil {
		return "", err
	}
	return info.Username, nil
}

// GL returns the underlying gitlab client for use in tool handlers.
func (c *Client) GL() *gl.Client {
	return c.inner
}

// BearerToken returns a request option that sends this client's token as
// "Authorization: Bearer" on the one request it is handed.
//
// It is for a GitLab route that authenticates through that header alone. The
// ML model package files route declares its token types sent through the
// Bearer header and reads no other, so the PRIVATE-TOKEN header a personal
// access token client sends everywhere else leaves the request
// unauthenticated there, and a private project answers 404. The option adds the header beside the
// client's own rather than replacing it, since client-go applies the client's
// header after the request options and only when that header is absent; an
// OAuth client already sends the same Bearer value, so on one it changes
// nothing.
func (c *Client) BearerToken() gl.RequestOptionFunc {
	return gl.WithToken(gl.OAuthToken, c.token)
}

// BasicAuth returns a request option that sends this client's token as the
// password of HTTP Basic authentication, under username, on the one request
// it is handed.
//
// It is for the package registry routes whose authenticate_with block reads a
// token through HTTP Basic alone (the Conan, Helm, RubyGems, RPM, Debian,
// NuGet and Terraform module downloads among them): the PRIVATE-TOKEN header
// a personal access token client sends everywhere else is none of their
// locators, so the request would reach them unauthenticated. Several of them
// hold the username to the token's owner, which is why the caller names it.
// Like [Client.BearerToken] it adds a header beside the client's own rather
// than replacing its scheme. An OAuth access token sent this way is no
// personal access token, so those routes refuse it.
func (c *Client) BasicAuth(username string) gl.RequestOptionFunc {
	credentials := base64.StdEncoding.EncodeToString([]byte(username + ":" + c.token))
	return gl.WithHeader("Authorization", "Basic "+credentials)
}

// SendsBearer reports whether every request this client makes carries its
// token as "Authorization: Bearer", which is what the client of an oauth HTTP
// mode session does ([NewOAuthClientWithToken]). A handler asks it when a
// route refuses some Bearer tokens and not others, so that a refusal there can
// name the cause GitLab's answer does not.
func (c *Client) SendsBearer() bool {
	return c.bearerAuth
}

// Initialize validates GitLab connectivity via a direct HTTP health check
// (bypassing the SDK transport chain to avoid recursion). On success it
// marks the client as initialized and returns the GitLab version string.
//
// One refusal is a success too: GitLab accepting the credential and refusing
// it /api/v4/version for a fine-grained permission its grant lacks, which at
// v19.4.1-ee is Metadata: Read (lib/api/metadata.rb declares read_metadata at
// the instance boundary). The instance answered and authenticated the token,
// so it is reachable, and the client is marked initialized with the version
// and the edition unknown and the empty string returned: [Client.VersionRefusal]
// carries GitLab's sentence for the caller that has to say so. Read as a
// failure, it put the client into lazy re-initialization for good, since a
// token's grant cannot be changed after it is created: every SDK request then
// paid a refused /api/v4/version once per [initCooldown], and a caller that
// only runs identity and tier detection after a successful start never ran
// them at all.
func (c *Client) Initialize(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	versionInfo, err := c.versionDirect(ctx)
	if _, refused := errors.AsType[*versionRefusedError](err); refused {
		c.initialized.Store(true)
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if versionInfo.Enterprise != nil {
		c.SetEnterprise(*versionInfo.Enterprise)
	}

	c.initialized.Store(true)
	return versionInfo.Version, nil
}

// EnsureInitialized attempts lazy re-initialization if the client was not
// initialized at startup (e.g. GitLab was down). This allows automatic
// recovery when GitLab becomes available again. Thread-safe via initMu.
// Includes a 30-second cooldown between attempts to avoid hammering GitLab.
// Called automatically by [resilienceTransport] on every SDK request.
func (c *Client) EnsureInitialized(ctx context.Context) {
	if !c.needsLazyInit.Load() {
		return
	}

	c.initMu.Lock()
	defer c.initMu.Unlock()

	// Double-check after acquiring lock.
	if c.initialized.Load() {
		return
	}

	// Rate limit: at most one attempt per cooldown period.
	if time.Since(c.lastInitAttempt) < initCooldown {
		return
	}
	c.lastInitAttempt = time.Now()

	if _, err := c.Initialize(ctx); err != nil {
		slog.DebugContext(ctx, "lazy re-initialization failed", "error", err)
		return
	}
	c.needsLazyInit.Store(false)
	slog.InfoContext(ctx, "gitlab client recovered. Lazy initialization succeeded")
	if fn := c.onRecovered.Load(); fn != nil {
		(*fn)()
	}
}

// EnableLazyInit enables lazy re-initialization on subsequent API calls.
// Called when startup Initialize() fails so that the server can recover
// automatically when GitLab becomes available again.
func (c *Client) EnableLazyInit() { c.needsLazyInit.Store(true) }

// IsInitialized returns true if Initialize() completed successfully.
func (c *Client) IsInitialized() bool { return c.initialized.Load() }

// MarkInitialized sets the initialized flag without running the full
// Initialize flow. Intended for test setups where the client is preconfigured
// with a token or mock credentials.
func (c *Client) MarkInitialized() { c.initialized.Store(true) }

// Version returns the GitLab version the instance reported the last time
// /api/v4/version answered this client, and the empty string when it has not
// answered, refused the credential the permission to ask, or reported
// something that is not a version.
//
// Only a version [validVersion] accepts is returned, because the string is the
// instance's: under --allow-any-gitlab-url the instance is one a caller named,
// and a version a reader prints or matches against a recorded release has to
// be one, of a bounded length, whoever sent it.
func (c *Client) Version() string {
	if v := c.version.Load(); v != nil {
		return *v
	}
	return ""
}

// VersionRefusal returns GitLab's sentence and true when the instance accepted
// this client's credential and refused it /api/v4/version for a fine-grained
// permission the token's grant lacks, and false otherwise. The sentence is the
// instance's text as sent, so a reader that quotes it bounds and filters it
// first ([PermissionRefusal]).
//
// Once seen, the refusal stands until a later read of the version endpoint is
// answered: [Client.DetectEnterprise] does not ask while it stands, because a
// token's grant cannot be changed after it is created. A read that is answered
// clears it, which is what GitLab's one refusal that can change while a
// process runs, fine-grained tokens not yet enabled for the token's user,
// needs once an administrator enables them.
func (c *Client) VersionRefusal() (string, bool) {
	if refusal := c.versionRefusal.Load(); refusal != nil {
		return *refusal, true
	}
	return "", false
}

// ReadVersion asks /api/v4/version now, through the health client, and returns
// the version the instance reported when it is one ([Client.Version]'s rule),
// with whether the instance answered at all.
//
// An answer is a 200 naming a version, readable or not, or GitLab's refusal of
// the fine-grained permission the endpoint needs (Metadata: Read): both say
// what this token will be told, and both leave the version "" when it is not
// one this server can read. A transport failure, a timeout, any other status
// and a body naming no version are no answer, which a caller holding a version
// from an earlier read keeps, rather than reading an instance that did not
// answer as one with no version.
//
// It is the read a fine-grained token's authority is chosen by (the bucket of
// the recorded table it is matched against), made when a pool entry is built
// and again on each accepted revalidation, and on stdio by the same timer.
func (c *Client) ReadVersion(ctx context.Context) (string, bool) {
	_, err := c.versionDirect(ctx)
	if _, refused := errors.AsType[*versionRefusedError](err); refused {
		return "", true
	}
	if err != nil {
		return "", false
	}
	return c.Version(), true
}

// AtLeast reports whether the instance is known to run release major.minor or
// a later one: true only when it reported a version that is. A prerelease
// counts as the minor it names, so GitLab.com's 19.6.0-pre is past 19.5.
//
// It is for a handler that sends a route GitLab added in a known release and
// keeps the older route for an instance that may predate it, so the answer
// errs towards false: a version the instance refused this token (Metadata:
// Read, [Client.VersionRefusal]), one it did not answer, and one that is not a
// version are all "not known", which is false.
//
// It reads [Client.Version], and asks [Client.ReadVersion] when no read has
// answered yet, since an empty version is the common case rather than an old
// instance: an HTTP pool entry asks only to read a fine-grained token's
// authority or when its tier fell back to Free unpinned. An answer is kept, so
// a client asks at most once while the instance answers, a refusal is not
// asked again (a token's grant cannot change after it is created), and an
// instance that did not answer is asked again by the next call. ctx bounds
// the read.
func (c *Client) AtLeast(ctx context.Context, major, minor int) bool {
	if version := c.version.Load(); version != nil {
		return versionAtLeast(*version, major, minor)
	}
	if _, refused := c.VersionRefusal(); refused {
		return false
	}
	//gitlab:request optional: the version is asked only while no read of it has answered, and is kept from the first answer on
	version, _ := c.ReadVersion(ctx)
	return versionAtLeast(version, major, minor)
}

// RunsRelease reports whether the instance is known to run release
// major.minor itself or a later one, and what it reports, worded for the
// error of a handler that sends nothing otherwise. It is [Client.AtLeast]
// for a parameter an older instance ignores where ignoring it makes the write
// reach further than asked, or leaves a credential that outlives what was
// asked, so it is stricter with a prerelease of the release itself
// (19.7.0-pre, 19.7.0-rc42): the version does not say whether that build
// already reads the parameter, while a prerelease of a later minor does. The
// one suffix a release carries is its edition, -ee, so any other marks a
// prerelease.
func (c *Client) RunsRelease(ctx context.Context, major, minor int) (runs bool, reports string) {
	known := c.AtLeast(ctx, major, minor)
	version := c.Version()
	if version == "" {
		return false, c.unreadVersion()
	}
	_, suffix, _ := strings.Cut(version, "-")
	released := suffix == "" || suffix == "ee"
	return known && (released || versionAtLeast(version, major, minor+1)), "this instance reports " + version
}

// unreadVersion words why [Client.RunsRelease] has no version to report. A
// refusal of the version endpoint has a way out an instance that did not
// answer does not, so it is said apart: Metadata: Read is the permission
// GitLab declares for /api/v4/version (lib/api/metadata.rb), and GitLab's two
// other sentences say no permission would help.
func (c *Client) unreadVersion() string {
	sentence, refused := c.VersionRefusal()
	if !refused {
		return "this instance's version could not be read"
	}
	switch ParseGranularRefusal(sentence).Kind {
	case GranularRefusalDisabled:
		return "this instance has not enabled fine-grained tokens for this token's user, so it did not report its version"
	case GranularRefusalUnsupported:
		return "this instance reports its version to no fine-grained token"
	default:
		return "this instance refused this token its version, which a fine-grained token reads only when it grants Metadata: Read"
	}
}

// versionAtLeast reports whether version, as [validVersion] keeps one, names
// release major.minor or a later one. It compares the major.minor bucket a
// fine-grained table is chosen by ([finegrained.Bucket]), so a prerelease or
// an edition suffix reads as the minor it carries, and it is false for no
// version and for a number no int holds.
func versionAtLeast(version string, major, minor int) bool {
	majorText, minorText, _ := strings.Cut(finegrained.Bucket(version), ".")
	gotMajor, majorErr := strconv.Atoi(majorText)
	gotMinor, minorErr := strconv.Atoi(minorText)
	if majorErr != nil || minorErr != nil {
		return false
	}
	return gotMajor > major || gotMajor == major && gotMinor >= minor
}

// versionPattern is the shape of a version GitLab reports: three numbers and
// its suffixes, of which a release candidate of the Enterprise Edition carries
// two (19.4.1-ee, 19.5.0-pre, 19.7.0-rc42-ee). versionMaxBytes bounds it,
// since the pattern alone lets the suffixes run on.
var versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.]+)*$`)

const versionMaxBytes = 64

// validVersion returns reported when it is a version GitLab could have sent
// ([versionPattern], at most [versionMaxBytes] long), and the empty string
// otherwise.
func validVersion(reported string) string {
	if len(reported) > versionMaxBytes || !versionPattern.MatchString(reported) {
		return ""
	}
	return reported
}

// pingDirect performs a raw HTTP GET to /api/v4/version using the dedicated
// health client, bypassing the SDK transport chain entirely. This prevents
// recursion when called from [EnsureInitialized] inside [resilienceTransport].
func (c *Client) pingDirect(ctx context.Context) error {
	_, err := c.versionDirect(ctx)
	return err
}

// DetectEnterprise updates the client edition flag from /api/v4/version when
// GitLab exposes it, returning fallback when the field is absent or detection
// fails.
//
// A token GitLab refuses the version endpoint for a fine-grained permission
// ([Client.VersionRefusal]) is not asked again, and its refusal is logged at
// debug rather than as a failed detection: the refusal is a fact about the
// token's grant, which cannot change. Who reports it depends on the mode. A
// stdio start warns once, since its token is the operator's own
// (cmd/server's warnVersionRefused, from [Client.VersionRefusal]). The tier
// probe reads the edition with [Client.readEdition], which stores nothing.
func (c *Client) DetectEnterprise(ctx context.Context, fallback bool) bool {
	answer, versionInfo, err := c.readEdition(ctx)
	switch answer {
	case editionUnreadable:
		return c.editionUnreadable(ctx, fallback)
	case editionUnknown:
		if err != nil {
			slog.WarnContext(ctx, "failed to detect GitLab edition, using configured enterprise mode", "error", err, "fallback", fallback)
		} else {
			slog.DebugContext(ctx, "GitLab version endpoint did not report edition, using configured enterprise mode", "version", versionInfo.Version, "fallback", fallback)
		}
		c.SetEnterprise(fallback)
		return fallback
	}
	enterprise := answer == editionEnterprise
	c.SetEnterprise(enterprise)
	slog.InfoContext(ctx, "detected GitLab edition", "version", versionInfo.Version, "enterprise", enterprise)
	return enterprise
}

// editionAnswer is what /api/v4/version said about the instance's edition.
type editionAnswer uint8

const (
	// editionUnknown is no answer, or an answer that named no edition.
	editionUnknown editionAnswer = iota
	// editionCE is a Community Edition build.
	editionCE
	// editionEnterprise is an Enterprise Edition build, licensed or not.
	editionEnterprise
	// editionUnreadable is GitLab refusing the token the endpoint for a
	// fine-grained permission its grant lacks ([Client.VersionRefusal]).
	editionUnreadable
)

// readEdition asks /api/v4/version which edition the instance runs and
// returns what it said, the version answer when there was one, and why the
// edition is unknown when the endpoint could not be read. It stores nothing
// about the edition on the client, and a token GitLab refused the endpoint
// for a fine-grained permission is not asked again (see
// [Client.DetectEnterprise]).
func (c *Client) readEdition(ctx context.Context) (editionAnswer, *gitLabVersionInfo, error) {
	if _, refused := c.VersionRefusal(); refused {
		return editionUnreadable, nil, nil
	}
	versionInfo, err := c.versionDirect(ctx)
	if _, refused := errors.AsType[*versionRefusedError](err); refused {
		return editionUnreadable, nil, nil
	}
	if err != nil {
		return editionUnknown, nil, err
	}
	if versionInfo.Enterprise == nil {
		return editionUnknown, versionInfo, nil
	}
	if *versionInfo.Enterprise {
		return editionEnterprise, versionInfo, nil
	}
	return editionCE, versionInfo, nil
}

// editionAsRead is the edition the last answered read of /api/v4/version
// reported, without asking again, and false when no read has answered yet. A
// refusal of the fine-grained permission the endpoint needs is an answer, the
// edition unreadable, as [Client.readEdition] reads it. The tier probe reads
// the version first from GitLab 19.6 on (issue 1491), so what it learned is
// what an entry's warning and its membership step read, and an entry asks
// /version once.
func (c *Client) editionAsRead() (editionAnswer, bool) {
	if _, refused := c.VersionRefusal(); refused {
		return editionUnreadable, true
	}
	if c.version.Load() == nil {
		return editionUnknown, false
	}
	enterprise := c.enterprise.Load()
	switch {
	case enterprise == nil:
		return editionUnknown, true
	case *enterprise:
		return editionEnterprise, true
	default:
		return editionCE, true
	}
}

// editionUnreadable is [Client.DetectEnterprise]'s answer for a token GitLab
// refuses the version endpoint for a fine-grained permission: the fallback,
// with the reason at debug.
func (c *Client) editionUnreadable(ctx context.Context, fallback bool) bool {
	slog.DebugContext(ctx, "the token may not read the instance version, so its edition is unknown; using configured enterprise mode",
		"fallback", fallback)
	c.SetEnterprise(fallback)
	return fallback
}

// tierFromLicense reads the instance license, which only an administrator may
// do on a self-managed instance and nobody may do on GitLab.com.
//
// A refusal and a license with no plan are answers that name no tier, and the
// probe goes on to the namespaces. A read GitLab did not answer
// ([tierReadUnresolved]) goes on as well, and is marked unresolved: an
// administrator's token whose license read met a 502 holds whatever the
// license says, which the read did not learn.
func (c *Client) tierFromLicense(ctx context.Context) tierStep {
	captureCtx, capture := WithResponseCapture(ctx)
	lic, resp, err := c.inner.License.GetLicense(gl.WithContext(captureCtx))
	if resp != nil {
		// Every answer tells the build as well, a refusal included, since only
		// Enterprise Edition has this route. The body is the captured one: the
		// SDK drops a 404's, and decodes the null of an instance without a
		// license as a license of no plan. One that is not JSON tells nothing.
		var body json.RawMessage
		_ = capture.DecodeValue(&body)
		c.learnBuild(buildFromLicense(resp.StatusCode, body))
	}
	if err != nil {
		unresolved := tierReadUnresolved(err)
		slog.DebugContext(ctx, "the instance license is not readable with this token, trying the namespace plan",
			"error", err, "unresolved", unresolved)
		return tierStep{unresolved: unresolved}
	}
	if lic == nil || strings.TrimSpace(lic.Plan) == "" {
		slog.DebugContext(ctx, "GitLab license reported no plan, trying the namespace plan")
		return tierStep{}
	}
	tier := edition.TierFromPlan(lic.Plan)
	slog.InfoContext(ctx, "detected GitLab tier from the instance license", "plan", lic.Plan, "tier", tier.String())
	return tierStep{tier: tier, answered: true}
}

// tierFromNamespaces reads the plan of the namespaces the caller administers
// and answers with the highest paid one.
//
// **The highest rather than the caller's own**, and the asymmetry is the same
// one ADR-0018 records for token scopes: a tier resolved too low silently
// removes tools, and the caller cannot tell the difference between a capability
// this deployment lacks and one it was not given, while a tier resolved too
// high surfaces as GitLab's own refusal on the one call that needed it. A
// GitLab.com account whose personal namespace is Free and who administers an
// Ultimate group is the case this exists for; one who is only a member of it
// is [Client.tierFromMembership]'s.
//
// **"default" is the one plan that answers nothing**, and telling it apart from
// "free" is what keeps the warning honest. Measured on 2026-09-22: GitLab.com
// reports "free" for a namespace on the free plan, and self-managed reports
// "default" for every namespace whatever the instance is licensed for. So a
// namespace saying "free" has answered the question, and its caller is served
// Free with no warning; a namespace saying "default" has not, and an enterprise
// build falls through to one. Reading both as Free would warn every GitLab.com
// account on the free plan, on every startup, about a tier that is correct.
//
// **It pages**, under the two bounds namespacePlanPageSize and
// namespacePlanMaxPages describe: reading only the first page resolved Free for
// a caller whose paid namespace sat past the hundredth. A page that fails after
// an earlier one answered keeps that answer rather than discarding it, and a
// page GitLab did not answer ([tierReadUnresolved]) marks the step unresolved,
// since a paid plan on it, or past it, was never seen.
func (c *Client) tierFromNamespaces(ctx context.Context) tierStep {
	opts := &gl.ListNamespacesOptions{}
	opts.PerPage = namespacePlanPageSize
	opts.Page = 1

	best, found, unresolved := edition.Free, false, false
	// No bound in the loop header: the page cap below is what ends the walk,
	// and it has to be the one that does, since it is where the walk says it
	// stopped short. A second copy of the bound up here could never be reached
	// first, which is a condition that reads as a limit and decides nothing.
	for page := 1; ; page++ {
		namespaces, resp, err := c.inner.Namespaces.ListNamespaces(opts, gl.WithContext(ctx))
		if err != nil {
			// A page that fails after an earlier one answered keeps what it
			// answered: the tier found so far is a fact, and discarding it
			// would resolve lower than the caller has already been shown to
			// hold.
			unresolved = tierReadUnresolved(err)
			slog.DebugContext(ctx, "could not list namespaces to resolve the tier", "page", page, "error", err, "unresolved", unresolved)
			break
		}

		for _, ns := range namespaces {
			if ns == nil || !namespacePlanAnswers(ns.Plan) {
				continue
			}
			// Free is the lowest tier and best starts there, so max needs no
			// case for the first answer. Every namespace that answers is
			// logged, which is what the line says; logging only a raise left
			// a comparison whose boundary decided nothing but whether a
			// second namespace on the tier already held was named.
			tier := edition.TierFromPlan(ns.Plan)
			best, found = max(best, tier), true
			slog.DebugContext(ctx, "a namespace reports a plan", "namespace", ns.FullPath, "plan", ns.Plan, "tier", tier.String())
		}

		// Nothing a later page carries can raise the answer past the highest
		// tier there is, so stop asking.
		if best == edition.Ultimate {
			break
		}
		next := nextNamespacePage(resp)
		if next <= 0 {
			break
		}
		if page == namespacePlanMaxPages {
			slog.DebugContext(ctx, "stopped reading namespaces at the page bound; a paid plan past it is not seen",
				"pages", namespacePlanMaxPages, "per_page", namespacePlanPageSize)
			break
		}
		opts.Page = next
	}

	if found {
		slog.InfoContext(ctx, "detected GitLab tier from the namespace plan", "tier", best.String())
	}
	return tierStep{tier: best, answered: found, unresolved: unresolved}
}

// nextNamespacePage is the page GitLab says follows resp, or zero when it names
// none.
//
// client-go hands back a response with every nil error, so the SDK never
// brings a nil one here. The check stays so that a change on its side ends the
// walk instead of panicking in the middle of resolving a tier, and it lives in
// a function of its own because that is the one place a test can hand it nil.
func nextNamespacePage(resp *gl.Response) int64 {
	if resp == nil {
		return 0
	}
	return resp.NextPage
}

// namespacePlanAnswers reports whether a namespace's plan says anything about
// the tier.
//
// Everything does except the empty string, which a namespace the caller does
// not administer carries, and "default", which is what self-managed reports for
// every namespace because a subscription is a GitLab.com concept. Both mean the
// question went unanswered rather than that the answer is Free.
func namespacePlanAnswers(plan string) bool {
	switch strings.ToLower(strings.TrimSpace(plan)) {
	case "", "default":
		return false
	default:
		return true
	}
}

// warnUnresolvedTier says so when falling back to Free may be wrong, and stays
// quiet when it cannot be.
//
// On a CE build Free is the truth and a warning every startup would be noise
// an operator learns to ignore. On an enterprise build it may well be a
// licensed instance whose license this token cannot read, and the surface the
// caller gets is smaller than the one they are paying for, which is worth one
// line naming the setting that fixes it.
//
// A token GitLab refuses the version endpoint for a fine-grained permission
// leaves the edition unknown, so neither holds: the tier is Free and the reason
// is logged at debug. A stdio start has already said once, at warning, that
// the edition could not be read and what settles the tier; in HTTP mode the
// refusal is a fact about one caller's grant rather than the deployment, so
// nothing above debug reports it there.
//
// An edition the endpoint did not answer is not called CE either (issue
// 1782): the line says it could not be read, at debug, with the reason. It
// reads the edition the probe's own version read reported
// ([Client.editionAsRead]) and asks [Client.readEdition] only when that read
// did not answer, so the client keeps the tier [Client.DetectTier] stores and
// an entry asks /version once.
func (c *Client) warnUnresolvedTier(ctx context.Context) {
	answer, known := c.editionAsRead()
	var err error
	if !known {
		answer, _, err = c.readEdition(ctx)
	}
	switch answer {
	case editionEnterprise:
		slog.WarnContext(ctx, "could not determine the licensing tier of this enterprise instance, serving the Free tool surface; "+
			"the license is readable only by an administrator, no namespace the token administers reports a plan, "+
			"and no group it is a member of answered for one. From GitLab 19.6 the instance reports its plan to every token. "+
			"Set GITLAB_MCP_TIER (or --tier in HTTP mode) to premium or ultimate if this instance is licensed")
	case editionUnreadable:
		slog.DebugContext(ctx, "no license, no paid namespace plan and no edition the token may read; the tier is free")
	case editionUnknown:
		slog.DebugContext(ctx, "no license, no paid namespace plan, and the edition could not be read; the tier is free", "error", err)
	default:
		slog.DebugContext(ctx, "no license and no paid namespace plan on a CE instance; the tier is free")
	}
}

// gitLabVersionInfo captures the subset of /api/v4/version needed for health
// checks, GitLab edition detection and, from GitLab 19.6, the instance plan
// the tier probe asks first (issue 1491). Plan is raw, because an absent key
// and null mean different things there and a *string would read both as nil;
// [parseInstancePlan] reads it.
type gitLabVersionInfo struct {
	Version    string          `json:"version"`
	Enterprise *bool           `json:"enterprise"`
	Plan       json.RawMessage `json:"plan"`
}

// setAuthHeader applies this client's auth scheme to a raw request.
func (c *Client) setAuthHeader(req *http.Request) {
	if c.bearerAuth {
		req.Header.Set("Authorization", "Bearer "+c.token)
		return
	}
	req.Header.Set("PRIVATE-TOKEN", c.token)
}

// versionDirect queries the GitLab Version API through the raw health client.
// It bypasses the resilient SDK wrapper so edition detection can run during
// client initialization and degraded-mode recovery. The URL it asks is
// healthURL, derived once from the client's normalized base URL: an instance
// the operator configured or published, or, under --allow-any-gitlab-url, one
// a caller named in the GITLAB-URL header, which the destination guard judges
// on every hop (ADR-0022).
//
// It records what it learns on the client: the version an answer reports
// ([Client.Version]) and, from 19.6, the instance plan beside it
// ([parseInstancePlan]), and GitLab's sentence when it refuses the credential the
// endpoint for a fine-grained permission ([Client.VersionRefusal]), which it
// returns as a *versionRefusedError.
func (c *Client) versionDirect(ctx context.Context) (*gitLabVersionInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.healthURL, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("creating health request: %w", err)
	}
	c.setAuthHeader(req)

	resp, err := c.healthClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gitlab ping failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, c.versionFailure(resp)
	}

	var versionInfo gitLabVersionInfo
	if err = json.NewDecoder(resp.Body).Decode(&versionInfo); err != nil {
		return nil, fmt.Errorf("gitlab ping: decoding version: %w", err)
	}
	if versionInfo.Version == "" {
		return nil, errors.New("gitlab ping failed: empty version in response")
	}

	version := validVersion(versionInfo.Version)
	plan := parseInstancePlan(versionInfo.Plan)
	c.plan.Store(&plan)
	c.enterprise.Store(versionInfo.Enterprise)
	c.version.Store(&version)
	c.versionRefusal.Store(nil)
	return &versionInfo, nil
}

// versionFailure is [Client.versionDirect]'s error for an answer other than a
// 200: a *versionRefusedError for GitLab's refusal of a fine-grained
// permission, recorded on the client, [errVersionScopeRefused] for its refusal
// of a scope, and the status with the start of the body for anything else.
//
// It reads as far as a refusal GitLab writes can reach, since the refusals are
// told apart only by their body, and quotes no more of it than the error has
// always quoted.
func (c *Client) versionFailure(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, refusalBodyBytes))
	if resp.StatusCode == http.StatusForbidden {
		if description, missing := PermissionRefusal(body); missing {
			c.versionRefusal.Store(&description)
			return &versionRefusedError{description: description}
		}
		if errorCode(body) == scopeRefusalCode {
			return errVersionScopeRefused
		}
	}
	return &versionStatusError{status: resp.StatusCode, quote: string(body[:min(len(body), versionErrorBodyBytes)])}
}

// versionStatusError is [Client.versionFailure]'s error for an answer that is
// neither of GitLab's refusals: the status, which the tier probe reads to tell
// an instance that answered from one that did not ([versionReadUnresolved]),
// and the start of the body.
type versionStatusError struct {
	status int
	quote  string
}

// Error names the status and quotes the start of the body.
func (e *versionStatusError) Error() string {
	return fmt.Sprintf("gitlab ping: HTTP %d: %s", e.status, e.quote)
}

// versionErrorBodyBytes is how much of an unexpected answer's body the version
// probe's error quotes.
const versionErrorBodyBytes = 512

// errVersionScopeRefused is what [Client.versionDirect] returns when GitLab
// refuses the version endpoint to a token it found and whose scopes do not
// reach it: a 403 carrying insufficient_scope. GitLab answers it to a classic
// token carrying none of read_user, ai_features, ai_workflows, api and read_api
// (self_rotate or read_repository alone, measured on 19.4.1-ee), so the token
// is below the admission minimum, and the instance answered, which no other
// error of the probe says.
var errVersionScopeRefused = errors.New("gitlab ping: GitLab accepted the token and refused it the instance version for want of a scope")

// VersionRefusedForScope reports whether err is [Client.Initialize]'s failure
// for a token whose scopes do not reach the version endpoint, which a stdio
// start reads as an instance that answered rather than one it could not reach.
func VersionRefusedForScope(err error) bool {
	return errors.Is(err, errVersionScopeRefused)
}

// versionRefusedError is what [Client.versionDirect] returns when GitLab
// accepted the credential and refused it the version endpoint for a
// fine-grained permission its grant lacks: a 403 whose body is
// [PermissionRefusal]'s. It is not an unreachable instance, which is what
// every other error of the probe means to its callers.
type versionRefusedError struct {
	description string
}

// Error names the refusal and not GitLab's sentence, which is the instance's
// text: a reader that wants it asks [Client.VersionRefusal], and bounds it.
func (e *versionRefusedError) Error() string {
	return "gitlab ping: GitLab accepted the token and refused it the fine-grained permission to read the instance version"
}

// CredentialVerdict is what GitLab answered when asked whether it accepts a
// credential. See [Client.CheckCredential].
type CredentialVerdict uint8

const (
	// CredentialUnanswered means no verdict was obtained: a transport error, a
	// timeout, a 404 from a stubbed instance, a 5xx. It is the zero value,
	// because a question nobody answered must never read as either answer.
	CredentialUnanswered CredentialVerdict = iota
	// CredentialAccepted means GitLab answered the probe with a 2xx.
	CredentialAccepted
	// CredentialRefused means GitLab answered the probe with 401 or 403, other
	// than the two 403s [CredentialAcceptedPermissionMissing] and
	// [CredentialAcceptedBelowMinimum] read.
	CredentialRefused
	// CredentialAcceptedPermissionMissing means GitLab accepted the credential
	// and refused the probe a permission its fine-grained grant lacks: a 403
	// whose body carries [GranularScopeRefusalCode] ([PermissionRefusal]). The
	// token is genuine, since GitLab judges a grant only after it has
	// authenticated the token, and on GET /api/v4/user the grant it lacks is
	// User: Read.
	CredentialAcceptedPermissionMissing
	// CredentialAcceptedBelowMinimum means GitLab accepted the credential and
	// refused the probe for want of a scope: a 403 whose body carries the RFC
	// 6750 code insufficient_scope. The token is genuine, since GitLab's API
	// guard checks a token's scopes only after it has found the token, and on
	// GET /api/v4/user it carries none of api, read_api and read_user, so it
	// is below the read_api minimum every door admits at ([MeetsMinimum]).
	CredentialAcceptedBelowMinimum
)

// CheckCredential asks GitLab whether it accepts this credential, and reports
// which of the five answers it got.
//
// Five and not two, because the callers need different parts of them.
// Admission needs to know whether GitLab refused, and admits on no verdict so
// that an instance outage is not a total denial of service; it also needs the
// two accepting 403s apart, because a credential GitLab accepted and refused
// the probe's permission, or the probe for want of a scope, is neither a
// refusal to charge nor a credential to serve ([Client.CheckCredentialDetail]
// carries GitLab's sentence for the first). The pool's confirmation of a 401
// that named no cause needs to know whether GitLab accepted, and ends an entry
// whose credential is below the minimum: keeping an entry and recording that
// its credential was just checked is only honest on a real answer, and a 500
// read as "accepted" would push back the credential-age ceiling on the
// strength of a question GitLab never answered. The pool's
// periodic revalidation reads them all, through [Client.CheckCredentialDetail]
// so it can log what each was read from: it evicts on a refusal or a
// credential below the minimum, stamps the entry on an acceptance, and counts
// anything else as no verdict, since treating a briefly unreachable GitLab as
// a refusal would evict every tenant at once.
//
// It issues GET /api/v4/user through the raw health client rather than the SDK
// on purpose: client-go wraps requests in retryablehttp with RetryMax 5 and a
// linear backoff, which turns a refused connection or a struggling instance
// into seconds of stalling. A liveness question about a credential should be
// asked once and answered fast. The health client also does not report its
// 401s to the unauthorized hook, which is what lets the pool ask this question
// about a 401, or on its revalidation sweep, without the answer raising
// another.
//
// The probe URL is built from the client's normalized base URL, as
// [Client.versionDirect]'s is: an instance the operator configured or
// published, or, under --allow-any-gitlab-url, one a caller named, which the
// destination guard judges on every hop (ADR-0022).
func (c *Client) CheckCredential(ctx context.Context) CredentialVerdict {
	return c.CheckCredentialDetail(ctx).Verdict
}

// CredentialCheck is one credential probe's verdict together with what it was
// read from, for a caller that has to say why no verdict was reached.
type CredentialCheck struct {
	// Verdict is what [Client.CheckCredential] reports.
	Verdict CredentialVerdict
	// Status is the HTTP status GitLab answered the probe with, and 0 when no
	// response arrived.
	Status int
	// Description is GitLab's own sentence for a
	// [CredentialAcceptedPermissionMissing] verdict, as the instance sent it,
	// and empty for every other verdict. It is the instance's text, so a door
	// that quotes it bounds and filters it first.
	Description string
	// Err is nil when GitLab answered with a verdict. Otherwise it says why
	// there was none: the error that stopped the request from being built or
	// answered (a refused connection, a TLS failure, a timeout), or, when a
	// response arrived with a status that is neither verdict, that status.
	Err error
}

// CheckCredentialDetail is [Client.CheckCredential] with the cause kept.
//
// The verdict alone serves admission and the pool's confirmation of a 401,
// which act on it and log nothing about the probe. The pool's periodic
// revalidation logs every round that reaches no verdict, and a warning that
// cannot say whether GitLab answered 500, 429 or a redirect, or never
// answered at all, gives an operator who sees it on every round nothing to go
// on.
func (c *Client) CheckCredentialDetail(ctx context.Context) CredentialCheck {
	probeURL := strings.TrimRight(c.baseURL, "/") + "/api/v4/user"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, http.NoBody)
	if err != nil {
		return CredentialCheck{Err: fmt.Errorf("build the credential probe: %w", err)}
	}
	c.setAuthHeader(req)

	resp, err := c.healthClient.Do(req)
	if err != nil {
		return CredentialCheck{Err: err}
	}
	defer resp.Body.Close()
	// Read whatever the answer is, so the connection can be reused, and keep
	// it: the one 403 that is not a refusal is told apart only by its body. A
	// body longer than this is not one GitLab writes for that 403, and is
	// read as far as this and no further.
	body, _ := io.ReadAll(io.LimitReader(resp.Body, refusalBodyBytes))

	check := CredentialCheck{Verdict: credentialVerdictFor(resp.StatusCode, body), Status: resp.StatusCode}
	switch check.Verdict {
	case CredentialUnanswered:
		check.Err = fmt.Errorf("the credential probe was answered HTTP %d, which is neither an acceptance nor a refusal", resp.StatusCode)
	case CredentialAcceptedPermissionMissing:
		check.Description, _ = PermissionRefusal(body)
	}
	return check
}

// refusalBodyBytes is how much of a refusal the raw probes read, the
// credential probe's answer and the version probe's unexpected one: enough
// for GitLab's error document naming a missing fine-grained permission, whose
// sentence is a few hundred bytes, and a bound on what an instance can make a
// probe hold.
const refusalBodyBytes = 4 << 10

// credentialVerdictFor reads the status and body the credential probe was
// answered with. Only an explicit 401 or 403 refuses and only a 2xx accepts;
// every other status is no verdict at all. The exceptions are two 403s that
// say the credential was accepted: GitLab's refusal of a fine-grained
// permission ([PermissionRefusal]), which refused the probe's own permission,
// and its refusal of a scope (insufficient_scope), which refused a token
// carrying none of the scopes GET /api/v4/user takes.
//
// Written as ifs rather than a tagless switch, because a case expression
// carries no statement counter of its own: the mutation gate reports every
// mutant in one as not covered, and the boundaries of the 2xx range are
// exactly where a mutant is worth seeing killed.
func credentialVerdictFor(status int, body []byte) CredentialVerdict {
	if status == http.StatusForbidden {
		if _, missing := PermissionRefusal(body); missing {
			return CredentialAcceptedPermissionMissing
		}
		if errorCode(body) == scopeRefusalCode {
			return CredentialAcceptedBelowMinimum
		}
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return CredentialRefused
	}
	if status >= http.StatusOK && status < http.StatusMultipleChoices {
		return CredentialAccepted
	}
	return CredentialUnanswered
}

// newHealthClient builds the raw HTTP client used for the version, credential
// and edition probes that bypass the SDK.
//
// It carries the same redirect policy as the SDK client, and needs it more:
// this client sets PRIVATE-TOKEN or Authorization by hand in [Client.setAuthHeader]
// and runs at startup, before any tool call, so an instance answering
// /api/v4/version with a redirect collects the credential before the server
// has served a single request.
//
// The response ceiling is here for the same reason and not because these
// bodies are large: the version probe is the first request the process makes
// and it runs again on every SDK call while degraded, so it is the earliest
// point at which a configured instance gets to answer with whatever it likes.
// It is the client's own ceiling rather than a private one, so
// [Client.SetMaxResponseBytes] means the same thing everywhere.
//
// A 401 it is answered with is not reported to the unauthorized hook, unlike
// one the SDK is answered with: see [responseLimitTransport.reportsUnauthorized].
func newHealthClient(pools destinationPools, baseURL string, c *Client) *http.Client {
	return &http.Client{
		Transport:     &responseLimitTransport{base: &destinationTransport{pools: pools, client: c}, client: c},
		Timeout:       healthTimeout,
		CheckRedirect: credentialSafeRedirect(baseURL),
	}
}

// responseHeaderTimeout bounds the wait for an upstream's response headers.
//
// [http.Client.Timeout] would be the obvious knob and is the wrong one here:
// it covers the body as well, so any ceiling low enough to be useful against a
// stalled instance also kills a legitimate artifact or export download that is
// streaming fine. A response-header timeout separates the two — an upstream
// that accepts the connection and never answers is bounded, a slow but
// progressing download is not — which is the case that otherwise pins a
// goroutine and a socket with no upper bound at all, since client-go's clients
// carry no timeout and net/http's default transport sets none.
//
// Sixty seconds is above anything GitLab takes to produce headers (its own
// worker timeout is of that order) and far below "forever".
const responseHeaderTimeout = 60 * time.Second

// sharedDestinationPools is the pair of verifying transports every client
// shares.
//
// They are built once because the connection pool lives in the transport: a
// per-client transport would give each of up to --max-http-clients pool
// entries its own idle-connection set. They are clones rather than
// [http.DefaultTransport] itself because setting ResponseHeaderTimeout on that
// would change the behavior of every other package in the process. There are
// two rather than one for the reason [destinationPools] gives: a single pool
// let a request the destination guard refuses reuse a connection a request it
// permits had opened.
var sharedDestinationPools = sync.OnceValue(func() destinationPools {
	return destinationPools{
		permissive: newBaseTransport(nil),
		strict:     newBaseTransport(nil),
	}
})

// newBaseTransport clones net/http's default transport and applies this
// package's timeouts, optionally replacing the TLS configuration.
//
// The dialer is this package's own so that [guardDestination] can run as
// ControlContext: it fires after resolution and once per candidate address,
// which is the only position from which a name that resolves somewhere else
// than it claims can be judged by what it resolved to. Its timeouts restate
// net/http's defaults, because replacing DialContext replaces the dialer that
// carried them. It is reached through [guardedDial], which is the only place
// that can tell the guard a dial is to a proxy rather than to a destination.
//
// Proxy is kept as the clone carries it, which for net/http's own default is
// [http.ProxyFromEnvironment]. [destinationTransport] asks that same field
// which proxy a request goes through, so for a deterministic function, which
// ProxyFromEnvironment is since it reads the environment once per process,
// the router and the transport read one answer. [proxyDialAddress] says what
// is and is not covered when the function is not deterministic.
func newBaseTransport(tlsConfig *tls.Config) *http.Transport {
	var t *http.Transport
	if def, ok := http.DefaultTransport.(*http.Transport); ok {
		t = def.Clone()
	} else {
		t = &http.Transport{}
	}
	t.ResponseHeaderTimeout = responseHeaderTimeout
	t.DialContext = guardedDial(baseDialer())
	if tlsConfig != nil {
		t.TLSClientConfig = tlsConfig
	}
	return t
}

// baseDialer is the dialer every transport this package builds dials through.
//
// It is a function of its own rather than a literal inside [newBaseTransport]
// because a dialer reached only as the method value `DialContext` cannot be
// asked what it was configured with: neither its timeouts nor the hook it
// carries are readable back through the transport, so nothing could assert
// either and a mutation of either went unnoticed.
//
// The timeouts restate net/http's own defaults deliberately. Setting
// [http.Transport.DialContext] replaces the dialer that carried them, so
// leaving them out does not inherit them, it removes them.
func baseDialer() *net.Dialer {
	return &net.Dialer{
		Timeout:        30 * time.Second,
		KeepAlive:      30 * time.Second,
		ControlContext: guardDestination,
	}
}

// buildBaseTransport returns the base HTTP round tripper with optional TLS
// configuration, for a caller that makes its own requests with no destination
// policy (see [HTTPTransport]). When skipTLSVerify is true, TLS certificate
// verification is disabled to support self-signed certificates in development
// environments.
func buildBaseTransport(skipTLSVerify bool) http.RoundTripper {
	if skipTLSVerify {
		return newBaseTransport(insecureTLSConfig())
	}
	return sharedDestinationPools().permissive
}

// buildDestinationPools returns the pair of transports one client routes its
// requests between.
//
// A client that skips certificate verification gets a pair of its own, as it
// always got a transport of its own, because the shared pair verifies. The pair
// is split for the same reason the shared one is: a client's policy answers
// differently for its own instance and for a hop away from it, and the pool
// is what a reused connection is judged by.
func buildDestinationPools(skipTLSVerify bool) destinationPools {
	if skipTLSVerify {
		return destinationPools{
			permissive: newBaseTransport(insecureTLSConfig()),
			strict:     newBaseTransport(insecureTLSConfig()),
		}
	}
	return sharedDestinationPools()
}

// insecureTLSConfig is the TLS configuration of a transport whose operator
// asked for certificate verification to be skipped.
func insecureTLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, //nolint:gosec // G402: user-configured opt-in for self-signed certificates via GITLAB_MCP_SKIP_TLS_VERIFY
	}
}

// apiTransport is the full chain the GitLab SDK client speaks through.
//
// Two things happen here and only one of them is telemetry.
//
// The span is the visible half: without it a tool call is a single opaque
// duration, and an operator cannot tell one slow GitLab call from eleven fast
// paginated ones. It is unconditional, because the OpenTelemetry API is a no-op
// when no SDK is installed, so a flag would only add a branch that can disagree
// with whether telemetry is running.
//
// The boundary is the half that matters more and is easy to forget.
// propagation.Baggage.Inject writes a caller's baggage into any outgoing
// request whenever the context carries some, and this server's global
// propagator includes Baggage. So the moment this transport participates in
// tracing, an MCP client's baggage would ride outward to the customer's GitLab
// instance under this server's credential unless something clears it. Not
// forwarding is an action, not a default, and this is where the action goes:
// at the seam between a context that came from a caller and a request we make.
// The trace context itself is untouched, so a distributed trace still joins up.
//
// The health client deliberately does NOT go through here. It probes on a timer
// rather than in response to anything, so its spans would have no parent and
// would arrive steadily forever, burying the calls somebody actually asked for
// under an unbounded stream of liveness checks. The count of upstream requests
// is therefore not taken here but at [destinationTransport], where the health
// client's chain ends as well: counted on this chain, the probes would be
// missing from it as they are from the duration histogram, and they spend the
// same budgets.
//
// The response ceiling is the innermost wrapper for the same kind of reason:
// what it must bound is the body net/http has already decompressed, so it
// belongs on the far side of the base transport rather than anywhere that
// happens to see the wire bytes. The capture sits just outside it, so the
// body a handler reads a field from under [WithResponseCapture] is the
// bounded one.
//
// The destination stamp is one layer further in still, because what it must
// name is the request as the dialer will see it: each redirect hop reaches
// this chain as a request of its own, and the stamp says whether that hop's
// URL is still the instance's own host. The same layer chooses which of the
// two pools serves the hop, for the reason [destinationPools] gives.
//
// [pathTraversalGuardTransport] sits just inside [dotUnescapeTransport] so it
// reads the final path after the "%2E" -> "." rewrite and refuses one that
// carries a dot segment on any hop, the first included.
func apiTransport(pools destinationPools, c *Client) http.RoundTripper {
	return mcpotel.NewTransport(&outboundBoundaryTransport{
		base: &dotUnescapeTransport{
			base: &pathTraversalGuardTransport{
				base: &resilienceTransport{
					base: &captureTransport{
						base: &responseLimitTransport{
							base:                &destinationTransport{pools: pools, client: c},
							client:              c,
							reportsUnauthorized: true,
						},
					},
					client: c,
				},
			},
		},
	})
}

// outboundBoundaryTransport strips a caller's baggage from every request this
// client makes. See [instrumented] for why this is not the default.
type outboundBoundaryTransport struct {
	base http.RoundTripper
}

func (t *outboundBoundaryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.base.RoundTrip(req.WithContext(telemetry.OutboundContext(req.Context())))
}

// resilienceTransport wraps an [http.RoundTripper] and calls
// [Client.EnsureInitialized] before each request. This enables transparent
// recovery when GitLab becomes available after being unreachable at startup.
// The overhead in normal operation is a single atomic read (fast path).
type resilienceTransport struct {
	base   http.RoundTripper
	client *Client
}

// RoundTrip calls [Client.EnsureInitialized] for automatic recovery, then
// delegates to the base transport.
func (t *resilienceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.client.EnsureInitialized(req.Context())
	return t.base.RoundTrip(req)
}

// dotUnescapeTransport reverses the percent-encoding of dots (%2E → .) in URL
// paths. The gitlab client-go/v2 library's PathEscape intentionally encodes
// dots, but some GitLab instances (behind certain reverse proxies or WAFs)
// reject %2E-encoded URLs with 403 Forbidden.
type dotUnescapeTransport struct {
	base http.RoundTripper
}

// RoundTrip replaces percent-encoded dots (%2E) with literal dots in the
// request URL path, then delegates to the base transport.
func (t *dotUnescapeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.RawPath != "" {
		req.URL.RawPath = strings.ReplaceAll(req.URL.RawPath, "%2E", ".")
	}
	return t.base.RoundTrip(req)
}
