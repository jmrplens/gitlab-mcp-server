// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tenancy"
)

// DefaultMaxFileSize and MaxFileSize define the default and upper bound for
// GitLab upload payload sizes.
const (
	DefaultMaxFileSize = 2 * 1024 * 1024 * 1024    // 2 GB
	MaxFileSize        = 1024 * 1024 * 1024 * 1024 // 1 TB upper bound
)

// HTTP pool defaults.
const (
	DefaultMaxHTTPClients     = tenancy.PoolSize           // register row POL-001
	DefaultSessionTimeout     = tenancy.SessionIdleTimeout // register row END-005
	DefaultRevalidateInterval = tenancy.RevalidateInterval // register row ADM-009
	DefaultPoolIdleTimeout    = tenancy.PoolIdleTimeout    // register row POL-004
	// DefaultActionTimeout bounds one action's handler: it ends one that would
	// otherwise park until its client gave up, and never cuts a legitimate
	// wait; a file transfer still running at the limit ends with its action.
	// It is the longest wait any action offers, a pipeline wait's 3600-second
	// ceiling, plus five minutes for the calls around it, since the deadline
	// starts before the handler does and a default equal to the wait would
	// end it a moment before it returned on its own. toolutil pins the
	// inequality in a test, since this package cannot import the constant it
	// must exceed.
	DefaultActionTimeout = 65 * time.Minute
	// DefaultDrainDelay is zero: on SIGTERM the listener closes at once, as
	// it always has. A deployment behind a balancer that polls /health sets
	// it to at least one probe interval, so the 503 the endpoint answers
	// while draining is seen before the close is. It is declared as a typed
	// zero rather than as zero seconds: a product with zero in it is zero
	// whatever the operator, so that spelling carried an operation no test
	// could hold to anything.
	DefaultDrainDelay     = time.Duration(0)
	MaxHTTPClients        = tenancy.PoolSizeMax           // register row POL-001
	MaxSessionTimeout     = tenancy.SessionIdleTimeoutMax // register row END-005
	MaxRevalidateInterval = tenancy.RevalidateIntervalMax // register row ADM-009
	MaxPoolIdleTimeout    = tenancy.PoolIdleTimeoutMax    // register row POL-004
	MaxActionTimeout      = 24 * time.Hour
	// MaxDrainDelay caps the announcement: a delay longer than this holds a
	// stopping process open past what any supervisor waits.
	MaxDrainDelay = 5 * time.Minute
)

// OAuth defaults.
const (
	DefaultOAuthCacheTTL = tenancy.OAuthCacheTTL      // register row ADM-005
	MinOAuthCacheTTL     = tenancy.OAuthCacheTTLFloor // register row ADM-005
	MaxOAuthCacheTTL     = tenancy.OAuthCacheTTLMax   // register row ADM-005
)

// DefaultRateLimitBurst is the bucket size used when rps > 0 and the operator
// did not set RATE_LIMIT_BURST explicitly.
//
// DefaultHTTPRateLimitRPS is the tool-call limit an HTTP deployment gets unless
// the operator says otherwise. The specification requires a server exposing
// tools to rate limit their invocation, and an HTTP deployment is the shared
// one: every call it forwards is charged to its own egress address, so one
// looping client's volume lands on every other tenant and on the instance's
// limits. The number itself is a judgement call, not a spec value: far above
// any human-driven session, and still a bound on a retry loop. Stdio keeps 0,
// the position issue 959 decided: a process serving one person with their own
// token has no co-tenant to protect, so a limiter there would only refuse its
// one user's own calls, and GitLab's own per-user limits still apply to every
// call it forwards. Explicit 0 remains the opt-out in both, and RATE_LIMIT_RPS
// above zero is how a stdio deployment turns the limiter on.
const (
	DefaultRateLimitBurst   = tenancy.ToolCallBurst    // register row RTC-001
	DefaultHTTPRateLimitRPS = tenancy.ToolCallRateHTTP // register row RTC-001
	MaxRateLimitRPS         = tenancy.ToolCallRateMax  // register row RTC-001
	MaxRateLimitBurst       = tenancy.ToolCallBurstMax // register row RTC-001
)

// The bucket each client address draws on for the documents an HTTP
// deployment publishes without a credential: the SEP-2127 server card, the
// legacy enumerating card and the RFC 9728 protected resource metadata, which
// share it (register row RTC-008). A rate or a burst of zero turns it off, for
// a deployment whose reverse proxy already limits those paths. The defaults
// are what issue 1053's pull request measured, sized so that a hosted
// client's shared egress address, from which many users fetch the metadata
// after a 401 challenge, is not refused; the maxima are sanity bounds.
const (
	DefaultDiscoveryRateLimitRPS   = tenancy.DiscoveryRate     // register row RTC-008
	DefaultDiscoveryRateLimitBurst = tenancy.DiscoveryBurst    // register row RTC-008
	MaxDiscoveryRateLimitRPS       = tenancy.DiscoveryRateMax  // register row RTC-008
	MaxDiscoveryRateLimitBurst     = tenancy.DiscoveryBurstMax // register row RTC-008
)

// The two authentication budgets an HTTP deployment charges before a
// credential is read, and the bounds each is held to.
//
// The fast one asks how many authentications an address failed inside a short
// window: ten in a minute is a stuck client retrying one bad token as much as
// it is an attack, and a minute's block is the right answer to both.
//
// The slow one asks how many *distinct* credentials that address had refused
// over a longer one. Fifty in ten minutes is only an attack: a person has one
// token and a fleet behind a NAT has one each, so the distinct count is what a
// legitimate neighbor never produces and a sprayer cannot avoid producing. It
// also bounds what the fast one cannot: a sprayer kept under ten failures a
// minute is never blocked by the fast budget, yet every distinct refused
// credential of its that reaches verification is an unauthenticated request
// GitLab counts against this server's address once its unauthenticated API
// throttle is on; the budget's own type in internal/serverpool records what
// GitLab 19.5 and GitLab.com were observed to count, and what that costs.
//
// The escalation the slow budget imposes is derived from the fast window
// rather than configured on its own: one window, then ten, then sixty, reset
// after sixty of silence. At the defaults that is a minute, ten minutes and an
// hour, which is the ladder the design asked for, and a deployment that shortens
// the window to test the behavior shortens the whole ladder with it.
//
// The maxima are sanity bounds rather than judgements: a window longer than a
// day makes a block outlive the incident that caused it, and a limit in the
// millions is a budget that never fires.
const (
	DefaultAuthFailureLimit       = tenancy.AuthFailureLimit        // register row AUB-001
	DefaultAuthFailureWindow      = tenancy.AuthFailureWindow       // register row AUB-001
	DefaultAuthDistinctTokenLimit = tenancy.AuthDistinctTokenLimit  // register row AUB-003
	DefaultAuthDistinctWindow     = tenancy.AuthDistinctTokenWindow // register row AUB-003

	MaxAuthFailureLimit       = tenancy.AuthFailureLimitMax        // register row AUB-001
	MaxAuthFailureWindow      = tenancy.AuthFailureWindowMax       // register row AUB-001
	MaxAuthDistinctTokenLimit = tenancy.AuthDistinctTokenLimitMax  // register row AUB-003
	MaxAuthDistinctWindow     = tenancy.AuthDistinctTokenWindowMax // register row AUB-003
)

// Meta-tool param schema modes.
const (
	// MetaParamSchemaOpaque keeps the legacy `params: object` envelope.
	// This is the default and produces the smallest tools/list payload.
	MetaParamSchemaOpaque = "opaque"
	// MetaParamSchemaCompact serves each action's params under `$defs`, named
	// after the action, cut down to property names, types and enums.
	MetaParamSchemaCompact = "compact"
	// MetaParamSchemaFull serves each action's params under `$defs`, named
	// after the action, with the complete JSON Schema each action's params are
	// served with.
	MetaParamSchemaFull = "full"
	// DefaultMetaParamSchema is the default mode applied when neither the
	// META_PARAM_SCHEMA env var nor the --meta-param-schema flag is set.
	DefaultMetaParamSchema = MetaParamSchemaOpaque
)

// Tool surface modes select which tool catalog is exposed by the server.
const (
	// ToolSurfaceMeta exposes the current domain meta-tool catalog.
	ToolSurfaceMeta = "meta"
	// ToolSurfaceIndividual exposes the full individual tool catalog.
	ToolSurfaceIndividual = "individual"
	// ToolSurfaceDynamic exposes the default low-token find/execute catalog.
	ToolSurfaceDynamic = "dynamic"
	// DefaultToolSurface selects the low-token find/execute catalog by default.
	DefaultToolSurface = ToolSurfaceDynamic
)

// DefaultSocketMode is the permission mode a unix listening socket is created
// with: owner and group may connect, nobody else. A reverse proxy therefore
// reaches the server by sharing a group with it, which is the grant an
// operator makes deliberately — 0666 would let every local account reach an
// endpoint whose whole point is that it is not exposed.
const DefaultSocketMode os.FileMode = 0o660

// Authentication modes select how HTTP mode authenticates a request.
const (
	// AuthModeLegacy accepts a GitLab personal access token supplied per
	// request, in either the PRIVATE-TOKEN header or Authorization: Bearer.
	AuthModeLegacy = "legacy"
	// AuthModeOAuth accepts only Authorization: Bearer, verified against the
	// GitLab instance, and advertises discovery through RFC 9728.
	AuthModeOAuth = "oauth"
	// DefaultAuthMode preserves the static-token behavior for deployments
	// that set no mode at all.
	DefaultAuthMode = AuthModeLegacy
)

// Capability surface modes select which non-tool MCP capabilities are exposed.
const (
	// CapabilitySurfaceFull exposes the current resource and prompt catalog.
	CapabilitySurfaceFull = "full"
	// CapabilitySurfaceMinimal exposes only capabilities required for dynamic use.
	CapabilitySurfaceMinimal = "minimal"
	// DefaultCapabilitySurface preserves the existing resource and prompt catalog.
	DefaultCapabilitySurface = CapabilitySurfaceFull
)

// Config holds all configuration values for the MCP server.
type Config struct {
	GitLabURL string
	// GitLabURLs is the full set of instances an HTTP deployment publishes,
	// in the order they were configured; GitLabURL is its first entry.
	//
	// More than one turns the per-request GITLAB-URL header from a free
	// choice into a selection among published instances, which is what makes
	// it safe in oauth mode: the server validates the bearer token against
	// the instance it is about to use, so a caller naming a host of their own
	// would be handed the token. Empty or single-valued behaves exactly as
	// GitLabURL alone always has.
	GitLabURLs        []string
	GitLabToken       string
	SkipTLSVerify     bool
	DisableRetries    bool // Disable GitLab client retries for unit tests.
	ToolSurface       string
	CapabilitySurface string

	// Tier is the resolved GitLab licensing tier for this configuration.
	// When TierExplicit is false it holds the conservative default
	// (edition.Free); callers detect the real tier from the instance license.
	Tier edition.Tier
	// TierExplicit reports whether the tier was set explicitly via GITLAB_MCP_TIER
	// (stdio) or --tier (HTTP). When true, no instance license check is
	// performed and Tier is used as given, except on an instance GitLab
	// reports as Community Edition, which is served as Free whatever was named
	// (ADR-0028). When false, the tier is detected per instance, falling back
	// to edition.Free.
	TierExplicit bool
	// TierSpelledCE records that the tier was named "ce" ([TierSpelledCE]).
	TierSpelledCE bool

	ReadOnly bool
	SafeMode bool

	EmbeddedResources bool // Append EmbeddedResource content blocks to get_* tool results (default true)

	UploadMaxFileSize int64

	// Language is what the texts a client shows a person are rendered in
	// (elicitation questions, form field titles, progress messages), in both
	// transports, and for every credential of a process alike. What the model
	// reads stays English whatever it is.
	Language i18n.Language

	MaxHTTPClients int           // Maximum unique tokens in the server pool (HTTP mode only)
	SessionTimeout time.Duration // Idle MCP session timeout (HTTP mode only)
	// RevalidateInterval is how often a credential is read again, in both
	// transports: each HTTP pool entry's token is re-probed at it, and a stdio
	// process re-reads its fine-grained token's grant and the instance version
	// at it, or asks again what its token is while that is unknown. 0 stops
	// the periodic read (issue 1171 gave stdio the setting, which it used to
	// parse and then ignore for the default).
	RevalidateInterval time.Duration
	// ActionTimeout bounds one action's handler in both transports: a call
	// still running after this long is cancelled and answered with the
	// deadline error. 0 disables the bound.
	ActionTimeout time.Duration
	// DrainDelay is how long, after SIGTERM, the HTTP listener stays open
	// answering /health with 503 draining before it closes, so a balancer
	// takes the instance out of rotation first. 0 closes at once.
	DrainDelay time.Duration
	// PoolIdleTimeout is how long a pooled per-token-and-URL server entry may go unused
	// before it is reclaimed; 0 keeps entries until the pool's size bound
	// evicts them (HTTP mode only).
	PoolIdleTimeout time.Duration

	// Stateless enables sessionless streamable HTTP (SEP-2567, protocol
	// 2026-07-28): the server neither reads nor sets Mcp-Session-Id, every
	// POST is self-contained, and GET/DELETE return 405 (HTTP mode only).
	Stateless bool
	// JSONResponse returns application/json bodies instead of
	// text/event-stream (SSE) for streamable responses (HTTP mode only).
	JSONResponse bool
	// MaxRequestBodyBytes caps the size of incoming streamable HTTP request
	// bodies. 0 uses the SDK default (4 MiB); negatives are rejected at
	// validation (HTTP mode only).
	//
	// The default stays at the SDK's 4 MiB rather than being cut to 256 KiB or
	// 1 MiB, which a hardening review proposed against the cost of parsing a
	// deeply nested body. That defense now lives where the shape of the attack
	// is, in the inbound JSON depth cap: a smaller byte budget only narrows the
	// window, since a quarter of a megabyte still spells a hundred thousand
	// levels of nesting, and a wide-but-shallow body of the full size
	// unmarshals in tens of milliseconds either way. Cutting it would break the
	// documented inline-upload path, where content_base64 is the only way a
	// remote caller can send a file at all, for every deployment that never
	// configured the flag. An operator who wants a smaller ceiling still has
	// the flag.
	MaxRequestBodyBytes int64

	// TLSCertFile and TLSKeyFile enable TLS on the listener itself, for a
	// deployment where the proxy does not share a machine with the server
	// and the hop between them crosses a network. They are set together or
	// not at all (HTTP mode only).
	TLSCertFile string
	TLSKeyFile  string
	// SocketMode is the permission bits applied to a unix socket named by
	// the listen address. 0 means the default, [DefaultSocketMode].
	SocketMode os.FileMode

	AuthMode      string        // Auth mode for HTTP: "legacy" (default) or "oauth"
	OAuthCacheTTL time.Duration // OAuth token cache TTL (HTTP mode, oauth auth mode)
	// OAuthClientUIDs pins the OAuth applications whose tokens this
	// deployment admits, by GitLab application uid. Empty — the default —
	// admits any credential the instance accepts.
	//
	// It is the only recipient check available: GitLab's authorization server
	// publishes no resource_indicators_supported, so RFC 8707 audience
	// restriction cannot be used, and the specification's "or otherwise verify
	// that they are the intended recipient" is met by comparing the
	// application a token was minted for. It is a set because --gitlab-url is
	// repeatable and every published instance has its own application.
	//
	// Off by default because turning it on refuses personal access tokens
	// outright: a PAT belongs to no application, and it is a supported
	// credential here.
	OAuthClientUIDs []string
	// PublicURL is the externally reachable origin of this deployment
	// (scheme://host[:port][/path], no trailing slash). Required in oauth
	// mode: RFC 9728 defines the protected-resource identifier as an https
	// URL, and deriving it from the bind address produces host-less or
	// wrong-origin identifiers behind any TLS-terminating proxy.
	PublicURL string

	// ResourceDocumentation is the RFC 9728 resource_documentation URL the
	// protected-resource metadata advertises. Empty means this project's
	// own OAuth setup guide. An operator running their own deployment
	// points it at a page describing their own OAuth application, which is
	// the only sanctioned way to lead a client to a client ID: RFC 9728
	// defines no field for one.
	ResourceDocumentation string

	// ResourcePolicyURI and ResourceTermsURI are the RFC 9728
	// resource_policy_uri and resource_tos_uri fields. Both are omitted from
	// the metadata document when empty, which is the default: they describe a
	// specific deployment's undertakings about the data reached with the
	// tokens it accepts, and publishing a link to a page that does not exist
	// would put a dead link on a consent screen.
	ResourcePolicyURI string
	ResourceTermsURI  string

	TrustedProxyHeader string   // HTTP header with real client IP (e.g. X-Forwarded-For, X-Real-IP)
	TrustedProxies     []string // Addresses, CIDR ranges and unix (the peer of a unix socket) TrustedProxyHeader is believed from; required with it
	// TrustedOrigins are absolute origins (scheme://host[:port]) allowed to
	// make cross-origin browser requests. Empty by default: the server
	// refuses every cross-origin browser POST, and only a listed origin (or
	// the PublicURL origin, seeded automatically) is exempted. A trusted
	// origin is validation, not a bypass — the DNS-rebinding MUST is still
	// met for every origin not on the list.
	TrustedOrigins []string
	ExcludeTools   []string // Tool names to exclude from registration (comma-separated via EXCLUDE_TOOLS)
	IgnoreScopes   bool     // When true, skip the scope filter and the read_api narrowing; the scopes are still read, for the read_api minimum

	RateLimitRPS   float64 // Per-server tools/call rate limit in requests/second (0 = disabled)
	RateLimitBurst int     // Token-bucket burst size when RateLimitRPS > 0

	// The two authentication budgets charged before a credential is read, in
	// HTTP mode. See the constant block above for what each asks and why the
	// escalation is derived from AuthFailureWindow rather than configured
	// separately. A limit or a window of zero turns its budget off.
	AuthFailureLimit       int
	AuthFailureWindow      time.Duration
	AuthDistinctTokenLimit int
	AuthDistinctWindow     time.Duration

	// DiscoveryRateLimitRPS and DiscoveryRateLimitBurst are the bucket each
	// client address draws on for the discovery documents, in HTTP mode; see
	// the constant block above. Zero for either turns it off.
	DiscoveryRateLimitRPS   float64
	DiscoveryRateLimitBurst int

	// MetaParamSchema controls how meta-tool input schemas advertise the
	// shape of the `params` object. Allowed values: "opaque" (default),
	// "compact", "full". See [DefaultMetaParamSchema] and constants.
	MetaParamSchema string
}

// InstanceURLs returns the GitLab instances this configuration publishes.
//
// GitLabURLs is the full list and GitLabURL its first entry, but only the
// flag layer fills both. Every other constructor — a test, a stdio load, any
// caller that predates the list — sets GitLabURL alone, and reading the slice
// directly there yields "no instance fixed", which resolves to the public
// GitLab and sends the request somewhere nobody asked for. Deriving one from
// the other here means the two cannot disagree.
func (c *Config) InstanceURLs() []string {
	if c == nil {
		return nil
	}
	if len(c.GitLabURLs) > 0 {
		return c.GitLabURLs
	}
	if c.GitLabURL == "" {
		return nil
	}
	return []string{c.GitLabURL}
}

// Enterprise reports whether the resolved tier is an Enterprise (Premium or
// Ultimate) tier. It derives the legacy binary "enterprise" notion from the
// 3-tier model so positional gating continues to behave identically.
func (c *Config) Enterprise() bool {
	if c == nil {
		return false
	}
	return c.Tier.IsEnterprise()
}

// ServerConfig is an immutable configuration snapshot used to build one MCP
// server instance for a specific GitLab URL and credential principal.
type ServerConfig struct {
	GitLabURL         string
	ToolSurface       string
	CapabilitySurface string
	// Tier is the resolved GitLab licensing tier for this pool entry. When the
	// owning Config did not set the tier explicitly, the pool detects it per
	// instance before building the server.
	Tier edition.Tier
	// TierExplicit mirrors Config.TierExplicit: when true the operator named
	// the tier and no license detection is performed.
	TierExplicit bool
	// Build is the build of the instance, as it was read from GitLab: no
	// setting names it, since a tier says nothing about it. At the Free tier
	// it decides whether what only an Enterprise Edition build has is served,
	// and a snapshot whose build nobody read withholds it (ADR-0028).
	Build edition.Build
	// ReadOnly is the operator's read-only switch and nothing else: every
	// action the catalog does not classify as a read is withheld, whatever
	// the credential carries.
	ReadOnly bool
	// ReadAPIOnly records that the credential's scopes are known, classic,
	// and carry read_api without api, so the surface is narrowed to the
	// actions GitLab accepts from read_api, derived per action from what it
	// sends (ADR-0026). It is the credential's narrowing, kept apart from
	// ReadOnly because the two need different words when a withheld action is
	// asked for, "reauthorize with a wider scope" versus "this deployment does
	// not write", and only the first is something the caller can act on, and
	// because read_api reaches some actions the catalog classifies as writes.
	ReadAPIOnly bool
	// OAuthCredential records that the credential is known to be an OAuth
	// access token, which GitLab refuses on the routes that act on the
	// calling token itself and on the model registry's package files
	// whatever scopes it carries, so the surface leaves out every action all
	// of whose ways send one (issue 1238, register row AUT-009). It is set
	// only in HTTP mode, from the OAuth verifier's admission, and a kind
	// nothing described leaves it unset: an unknown kind is served
	// everything.
	OAuthCredential bool
	// PersonalTokensRefused records that the deployment's door refuses every
	// personal access token: OAuth mode with OAuthClientUIDs pinned, since a
	// personal access token belongs to no application (register row
	// ADM-004). The actions OAuthCredential withholds are served only to a
	// personal access token, so where it is set the answer to one asks the
	// operator rather than send the caller to a token the door refuses with
	// 401. It is the deployment's, so every entry of one carries the same.
	PersonalTokensRefused bool
	SafeMode              bool
	ExcludeTools          []string
	TokenScopes           []string
	RateLimitRPS          float64
	RateLimitBurst        int
	MetaParamSchema       string
	// Stateless mirrors Config.Stateless. It reaches the server because a
	// sessionless transport cannot carry a server-initiated notification
	// outside an open request, which decides whether the legacy
	// resources/subscribe path can be honored at all.
	Stateless bool
	// Language mirrors Config.Language. Empty, as a snapshot built by hand
	// leaves it, means [i18n.Default] ([EffectiveLanguage]).
	Language i18n.Language
}

// ServerConfig returns the server-scoped subset of Config. Callers may enrich
// the returned snapshot with detected per-principal data before creating a
// concrete MCP server instance.
func (c *Config) ServerConfig() *ServerConfig {
	if c == nil {
		return &ServerConfig{}
	}
	return &ServerConfig{
		GitLabURL:         c.GitLabURL,
		ToolSurface:       c.ToolSurface,
		CapabilitySurface: c.CapabilitySurface,
		Tier:              c.Tier,
		TierExplicit:      c.TierExplicit,
		ReadOnly:          c.ReadOnly,
		// Only the OAuth verifier reads the pin, so on a legacy deployment,
		// whose door admits personal access tokens whatever it names, it
		// refuses nothing.
		PersonalTokensRefused: c.AuthMode == AuthModeOAuth && len(c.OAuthClientUIDs) > 0,
		SafeMode:              c.SafeMode,
		ExcludeTools:          slices.Clone(c.ExcludeTools),
		RateLimitRPS:          c.RateLimitRPS,
		RateLimitBurst:        c.RateLimitBurst,
		MetaParamSchema:       c.MetaParamSchema,
		Stateless:             c.Stateless,
		Language:              c.Language,
	}
}

// Served is what this server is built for, the tier, whether an operator
// pinned it and the build, which every refusal of something either withholds
// is worded with.
func (s *ServerConfig) Served() edition.Served {
	if s == nil {
		return edition.Served{}
	}
	return edition.Served{Tier: s.Tier, Pinned: s.TierExplicit, Build: s.Build}
}

// SetServed records the tier and the build a server is built for, as they
// were resolved for its instance. Whether the tier was pinned is the
// configuration's and is not changed.
func (s *ServerConfig) SetServed(served edition.Served) {
	s.Tier, s.Build = served.Tier, served.Build
}

// Enterprise reports whether this server's resolved tier is an Enterprise
// (Premium or Ultimate) tier, deriving the legacy binary notion from the tier.
func (s *ServerConfig) Enterprise() bool {
	if s == nil {
		return false
	}
	return s.Tier.IsEnterprise()
}

// DefaultGitLabURL is the GitLab instance used when GITLAB_URL is unset.
const DefaultGitLabURL = "https://gitlab.com"

// Load reads a stdio server's configuration from environment variables, after
// populating that environment from the dotenv files [LoadEnvFiles] accepts:
// the file [EnvFileVar] names and ~/.gitlab-mcp-server.env, in that order,
// neither of them overwriting a variable the client already passed.
//
// It reads only what a stdio server uses. The settings only HTTP mode has, the
// pool, the stateful session, the drain, the authentication gate and its
// budgets, the OAuth verifier and its metadata, are not read at all, and their
// fields stay zero ([HTTPOnlyEnvUses] names the ones the environment sets, so
// the caller can say it ignores them). It used to parse most of them and refuse
// to start on a value it would never have used, so a variable the same shell
// exported for an HTTP deployment beside it stopped the stdio process (issue
// 1171).
func Load() (*Config, error) {
	LoadEnvFiles()

	bools, err := loadBooleanEnv()
	if err != nil {
		return nil, err
	}

	tier, tierExplicit, err := parseTierEnv(Getenv("TIER"))
	if err != nil {
		return nil, err
	}

	toolSurface, err := ParseToolSurface(Getenv("TOOL_SURFACE"))
	if err != nil {
		return nil, err
	}

	capabilitySurface, err := parseCapabilitySurface(Getenv("CAPABILITY_SURFACE"), DefaultCapabilitySurface)
	if err != nil {
		return nil, fmt.Errorf("invalid CAPABILITY_SURFACE value: %w", err)
	}

	limits, err := loadLimitEnv()
	if err != nil {
		return nil, err
	}

	rateLimitRPS, err := parseFloatNonNegative(Getenv("RATE_LIMIT_RPS"), tenancy.ToolCallRateEnvDefault) // register row RTC-001
	if err != nil {
		return nil, fmt.Errorf("invalid RATE_LIMIT_RPS value: %w", err)
	}
	rateLimitBurst, err := parseIntNonNegative(Getenv("RATE_LIMIT_BURST"), DefaultRateLimitBurst)
	if err != nil {
		return nil, fmt.Errorf("invalid RATE_LIMIT_BURST value: %w", err)
	}

	metaParamSchema, err := parseMetaParamSchema(Getenv("META_PARAM_SCHEMA"), DefaultMetaParamSchema)
	if err != nil {
		return nil, fmt.Errorf("invalid META_PARAM_SCHEMA value: %w", err)
	}

	language, err := LanguageFromEnv()
	if err != nil {
		return nil, err
	}

	cfg := &Config{
		GitLabURL:          gitLabURLFromEnv(),
		GitLabToken:        os.Getenv("GITLAB_TOKEN"),
		SkipTLSVerify:      bools.skipTLS,
		ToolSurface:        toolSurface,
		CapabilitySurface:  capabilitySurface,
		Tier:               tier,
		TierExplicit:       tierExplicit,
		TierSpelledCE:      TierSpelledCE(Getenv("TIER")),
		ReadOnly:           bools.readOnly,
		SafeMode:           bools.safeMode,
		EmbeddedResources:  bools.embeddedResources,
		UploadMaxFileSize:  limits.maxFileSize,
		Language:           language,
		RevalidateInterval: limits.revalidateInterval,
		ActionTimeout:      limits.actionTimeout,
		ExcludeTools:       ParseCSV(Getenv("EXCLUDE_TOOLS")),
		IgnoreScopes:       bools.ignoreScopes,
		RateLimitRPS:       rateLimitRPS,
		RateLimitBurst:     rateLimitBurst,
		MetaParamSchema:    metaParamSchema,
	}

	if validateErr := cfg.validate(); validateErr != nil {
		return nil, validateErr
	}

	return cfg, nil
}

type booleanEnv struct {
	skipTLS           bool
	readOnly          bool
	safeMode          bool
	embeddedResources bool
	ignoreScopes      bool
}

// limitEnv is the limits a stdio server reads: the HTTP-only ones are not
// read at all ([httpOnlyNames]).
type limitEnv struct {
	maxFileSize        int64
	revalidateInterval time.Duration
	actionTimeout      time.Duration
}

func loadBooleanEnv() (booleanEnv, error) {
	values := booleanEnv{}
	var err error
	if values.skipTLS, err = parseEnvBool("SKIP_TLS_VERIFY", false); err != nil {
		return booleanEnv{}, err
	}
	if values.readOnly, err = parseEnvBool("READ_ONLY", false); err != nil {
		return booleanEnv{}, err
	}
	if values.safeMode, err = parseEnvBool("SAFE_MODE", false); err != nil {
		return booleanEnv{}, err
	}
	if values.embeddedResources, err = parseEnvBool("EMBEDDED_RESOURCES", true); err != nil {
		return booleanEnv{}, err
	}
	if values.ignoreScopes, err = parseEnvBool("IGNORE_SCOPES", false); err != nil {
		return booleanEnv{}, err
	}
	return values, nil
}

// parseTierEnv resolves the GITLAB_MCP_TIER value into a tier and an "explicit"
// flag. An empty value yields (edition.Free, false) so the caller knows to
// detect the tier from the instance license. A non-empty value must be one of
// free/ce/premium/ultimate (case-insensitive); it yields (tier, true), meaning
// no license check is performed. An unrecognized value is an error.
func parseTierEnv(value string) (tier edition.Tier, explicit bool, err error) {
	if strings.TrimSpace(value) == "" {
		return edition.Free, false, nil
	}
	parsed, ok := edition.ParseTier(value)
	if !ok {
		return edition.Free, false, fmt.Errorf(
			"invalid %sTIER value: expected free, ce, premium, or ultimate, got %s", EnvPrefix, NotShown,
		)
	}
	return parsed, true, nil
}

// ParseTierFlag resolves a CLI --tier flag value into a tier and an "explicit"
// flag, mirroring [parseTierEnv]. It is exported for cmd/server HTTP-mode flag
// handling.
func ParseTierFlag(value string) (tier edition.Tier, explicit bool, err error) {
	return parseTierEnv(value)
}

// TierSpelledCE reports whether a tier setting was written "ce", the older
// spelling of free. It names the tier and never the build, which is read from
// GitLab, and the server says so once when the instance turns out to be an
// Enterprise Edition build.
func TierSpelledCE(value string) bool {
	return strings.EqualFold(strings.TrimSpace(value), "ce")
}

// TierFromEnv resolves the tier the way [Load] does, from GITLAB_MCP_TIER, and
// reports whether it named one.
//
// Exported for the one caller that needs this setting without the rest of a
// configuration: --tool-search inspects the catalog offline, so it must not
// demand the GitLab URL and token [Load] validates.
func TierFromEnv() (tier edition.Tier, explicit bool, err error) {
	return parseTierEnv(Getenv("TIER"))
}

func parseEnvBool(name string, defaultValue bool) (bool, error) {
	value, err := parseBool(Getenv(name), defaultValue)
	if err != nil {
		return false, fmt.Errorf("invalid %s%s value: %w", EnvPrefix, name, err)
	}
	return value, nil
}

func loadLimitEnv() (limitEnv, error) {
	values := limitEnv{}
	var err error
	if values.maxFileSize, err = UploadMaxFileSizeFromEnv(); err != nil {
		return limitEnv{}, err
	}
	if values.revalidateInterval, err = parseDisableableDurationEnv("SESSION_REVALIDATE_INTERVAL", DefaultRevalidateInterval, MaxRevalidateInterval); err != nil {
		return limitEnv{}, err
	}
	if values.actionTimeout, err = parseDisableableDurationEnv("ACTION_TIMEOUT", DefaultActionTimeout, MaxActionTimeout); err != nil {
		return limitEnv{}, err
	}
	return values, nil
}

// parseDisableableDurationEnv parses a bounded duration whose zero turns its
// setting off, which is what a zero means to every duration variable this
// package reads but the OAuth cache TTL, whose zero is refused (register row
// ADM-005).
//
// Zero is read as a duration, so 0s, 0m and the bare digit mean the same
// thing, as they do to the flag of the same name (issue 958, and items 1 and 3
// of issue 1171). Only the bare digit used to: the shared [parseDuration]
// refuses anything that is not positive, so a zero written any other way
// refused the start, and the session timeout's refused even the digit its
// flag reads as off. Anything else, a negative duration included, goes on to
// that parser and its bound.
//
// The value is read trimmed once, so a blank one is unset and keeps the
// default, which is what HTTP mode's overlay makes of it before it calls this.
// Stdio's [Load] used to hand the parser the untrimmed value, which refused a
// blank one as a duration that did not parse, so the same exported line
// stopped a stdio server and started an HTTP one.
func parseDisableableDurationEnv(name string, defaultValue, maxValue time.Duration) (time.Duration, error) {
	raw := TrimmedGetenv(name)
	if d, err := time.ParseDuration(raw); err == nil && d == 0 {
		return 0, nil
	}
	value, err := parseDuration(raw, defaultValue)
	if err != nil {
		return 0, fmt.Errorf("invalid %s value: %w", name, err)
	}
	if value > maxValue {
		return 0, fmt.Errorf("%s %s exceeds maximum of %s", name, value, maxValue)
	}
	return value, nil
}

func gitLabURLFromEnv() string {
	gitLabURL := strings.TrimSpace(os.Getenv("GITLAB_URL"))
	if gitLabURL == "" {
		return DefaultGitLabURL
	}
	return gitLabURL
}

// validate checks that every setting [Load] reads is present and valid. HTTP
// mode builds its configuration from flags and validates it there, so nothing
// here judges a setting only HTTP mode has. The upload limit is not judged
// here either: its reader, [UploadMaxFileSizeFromEnv], refuses a value above
// the ceiling for both transports before a Config holds it.
func (c *Config) validate() error {
	if err := c.validateURLAndToken(); err != nil {
		return err
	}
	if err := c.validateSurfaces(); err != nil {
		return err
	}
	return c.validateRates()
}

func (c *Config) validateURLAndToken() error {
	if c.GitLabURL == "" {
		return errors.New("GITLAB_URL cannot be empty")
	}
	if err := CheckInstanceURL("GITLAB_URL", c.GitLabURL); err != nil {
		return err
	}
	if c.GitLabToken == "" {
		return errors.New("GITLAB_TOKEN is required")
	}
	return nil
}

func (c *Config) validateSurfaces() error {
	if err := validateToolSurface(c.ToolSurface); err != nil {
		return err
	}
	return validateCapabilitySurface(c.CapabilitySurface)
}

func validateToolSurface(toolSurface string) error {
	if toolSurface == "" {
		return nil
	}
	switch toolSurface {
	case ToolSurfaceMeta, ToolSurfaceIndividual, ToolSurfaceDynamic:
		return nil
	default:
		return fmt.Errorf("TOOL_SURFACE must be one of %s (got %s)", validToolSurfaceList(), NotShown)
	}
}

func validateCapabilitySurface(capabilitySurface string) error {
	if capabilitySurface == "" {
		return nil
	}
	switch capabilitySurface {
	case CapabilitySurfaceFull, CapabilitySurfaceMinimal:
		return nil
	default:
		return fmt.Errorf("CAPABILITY_SURFACE must be %q or %q (got %s)", CapabilitySurfaceFull, CapabilitySurfaceMinimal, NotShown)
	}
}

func (c *Config) validateRates() error {
	if c.RateLimitRPS < 0 {
		return fmt.Errorf("RATE_LIMIT_RPS must be >= 0 (got %g)", c.RateLimitRPS)
	}
	if c.RateLimitRPS > MaxRateLimitRPS {
		return fmt.Errorf("RATE_LIMIT_RPS exceeds maximum of %g (got %g)", float64(MaxRateLimitRPS), c.RateLimitRPS)
	}
	if c.RateLimitRPS > 0 && c.RateLimitBurst < 1 {
		return fmt.Errorf("RATE_LIMIT_BURST must be >= 1 when RATE_LIMIT_RPS > 0 (got %d)", c.RateLimitBurst)
	}
	if c.RateLimitBurst > MaxRateLimitBurst {
		return fmt.Errorf("RATE_LIMIT_BURST exceeds maximum of %d (got %d)", MaxRateLimitBurst, c.RateLimitBurst)
	}
	return nil
}

// parseBool parses a string as a boolean, returning defaultValue when s is empty.
// Returns an error if s is non-empty and not a valid boolean representation.
func parseBool(s string, defaultValue bool) (bool, error) {
	if s == "" {
		return defaultValue, nil
	}
	value, err := strconv.ParseBool(s)
	if err != nil {
		return false, RefusedValue("boolean", err)
	}
	return value, nil
}

// EffectiveToolSurface returns the canonical tool surface of a configuration
// snapshot: the surface it names, or the default when it names none.
func EffectiveToolSurface(toolSurface string) string {
	switch toolSurface {
	case ToolSurfaceMeta, ToolSurfaceIndividual, ToolSurfaceDynamic:
		return toolSurface
	default:
		return DefaultToolSurface
	}
}

// EffectiveCapabilitySurface returns the canonical capability surface.
func EffectiveCapabilitySurface(capabilitySurface string) string {
	switch capabilitySurface {
	case CapabilitySurfaceFull, CapabilitySurfaceMinimal:
		return capabilitySurface
	default:
		return DefaultCapabilitySurface
	}
}

// ParseToolSurface resolves a TOOL_SURFACE value into a canonical tool
// surface, answering the default when nothing was set.
func ParseToolSurface(toolSurfaceValue string) (string, error) {
	if strings.TrimSpace(toolSurfaceValue) == "" {
		return DefaultToolSurface, nil
	}
	return parseToolSurfaceValue(toolSurfaceValue, "TOOL_SURFACE")
}

func parseToolSurfaceValue(value, name string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	switch normalized {
	case ToolSurfaceMeta, "meta-tools", "metatools":
		return ToolSurfaceMeta, nil
	case ToolSurfaceIndividual, "individual-tools", "tools":
		return ToolSurfaceIndividual, nil
	case ToolSurfaceDynamic, "dynamic-tools", "low-token":
		return ToolSurfaceDynamic, nil
	default:
		return "", fmt.Errorf("invalid %s value: expected one of %s, got %s", name, validToolSurfaceList(), NotShown)
	}
}

func validToolSurfaceList() string {
	return fmt.Sprintf("%q, %q, or %q", ToolSurfaceMeta, ToolSurfaceIndividual, ToolSurfaceDynamic)
}

func parseCapabilitySurface(s, defaultValue string) (string, error) {
	if strings.TrimSpace(s) == "" {
		return defaultValue, nil
	}
	switch strings.ToLower(strings.TrimSpace(s)) {
	case CapabilitySurfaceFull, "default":
		return CapabilitySurfaceFull, nil
	case CapabilitySurfaceMinimal, "minimum", "low-token":
		return CapabilitySurfaceMinimal, nil
	default:
		return "", fmt.Errorf("expected %q or %q, got %s", CapabilitySurfaceFull, CapabilitySurfaceMinimal, NotShown)
	}
}

// parseMetaParamSchema validates the META_PARAM_SCHEMA setting. It accepts
// "opaque", "compact" or "full" (case-insensitive). Returns defaultValue when
// s is empty and an error when s is non-empty and unrecognized.
func parseMetaParamSchema(s, defaultValue string) (string, error) {
	if s == "" {
		return defaultValue, nil
	}
	switch strings.ToLower(strings.TrimSpace(s)) {
	case MetaParamSchemaOpaque:
		return MetaParamSchemaOpaque, nil
	case MetaParamSchemaCompact:
		return MetaParamSchemaCompact, nil
	case MetaParamSchemaFull:
		return MetaParamSchemaFull, nil
	default:
		return "", fmt.Errorf("expected one of %q, %q, %q, got %s",
			MetaParamSchemaOpaque, MetaParamSchemaCompact, MetaParamSchemaFull, NotShown)
	}
}

// parseSize parses a human-friendly size string (e.g. "50MB", "10mb", "2GB",
// "1024") into bytes. Supported suffixes: KB, MB, GB (case-insensitive).
// Returns defaultValue when s is empty.
//
// A count whose bytes do not fit in an int64 is refused rather than
// multiplied (issue 1170): the product wrapped, so 17179869185GB came back as
// 1 GiB, a limit nobody wrote that no ceiling had a reason to refuse, and
// 8589934592GB as the most negative int64, which toolutil reads as no limit.
func parseSize(s string, defaultValue int64) (int64, error) {
	if s == "" {
		return defaultValue, nil
	}

	upper := strings.TrimSpace(strings.ToUpper(s))

	multiplier := int64(1)
	numStr := upper

	switch {
	case strings.HasSuffix(upper, "GB"):
		multiplier = 1024 * 1024 * 1024
		numStr = strings.TrimSuffix(upper, "GB")
	case strings.HasSuffix(upper, "MB"):
		multiplier = 1024 * 1024
		numStr = strings.TrimSuffix(upper, "MB")
	case strings.HasSuffix(upper, "KB"):
		multiplier = 1024
		numStr = strings.TrimSuffix(upper, "KB")
	}

	numStr = strings.TrimSpace(numStr)
	n, err := strconv.ParseInt(numStr, 10, 64)
	if err != nil {
		return 0, RefusedValue("size", err)
	}
	if n <= 0 {
		return 0, fmt.Errorf("size must be positive, got %d", n)
	}
	if n > math.MaxInt64/multiplier {
		return 0, fmt.Errorf("a size of %d times %d bytes is a byte count that does not fit in 64 bits", n, multiplier)
	}

	return n * multiplier, nil
}

// parseInt parses a string as an integer, returning defaultValue when s is empty.
func parseInt(s string, defaultValue int) (int, error) {
	if s == "" {
		return defaultValue, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0, RefusedValue("integer", err)
	}
	if n <= 0 {
		return 0, fmt.Errorf("value must be positive, got %d", n)
	}
	return n, nil
}

// parseIntNonNegative parses an integer where 0 is permitted (useful for
// "disabled by default" knobs). Returns defaultValue when s is empty.
func parseIntNonNegative(s string, defaultValue int) (int, error) {
	if s == "" {
		return defaultValue, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0, RefusedValue("integer", err)
	}
	if n < 0 {
		return 0, fmt.Errorf("value must be >= 0, got %d", n)
	}
	return n, nil
}

// parseFloatNonNegative parses a non-negative float, returning defaultValue
// when s is empty. Used for rate-per-second knobs where 0 disables the
// feature.
func parseFloatNonNegative(s string, defaultValue float64) (float64, error) {
	if s == "" {
		return defaultValue, nil
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0, RefusedValue("float", err)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("value must be a finite number, got %g", f)
	}
	if f < 0 {
		return 0, fmt.Errorf("value must be >= 0, got %g", f)
	}
	return f, nil
}

// parseDuration parses a string as a [time.Duration], returning defaultValue when s is empty.
func parseDuration(s string, defaultValue time.Duration) (time.Duration, error) {
	if s == "" {
		return defaultValue, nil
	}
	d, err := time.ParseDuration(strings.TrimSpace(s))
	if err != nil {
		return 0, RefusedDuration()
	}
	if d <= 0 {
		return 0, fmt.Errorf("duration must be positive, got %s", d)
	}
	return d, nil
}

// ParseCSV splits a comma-separated string into trimmed, non-empty tokens.
func ParseCSV(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

// isLoopbackHost reports whether a hostname names this machine.
//
// Three separate rules draw an exemption here, and they must draw it in the
// same place: cleartext is tolerated for --gitlab-url and --public-url, and
// --skip-tls-verify is tolerated for --gitlab-url. All three are the same
// judgement, that a credential traveling without a verified peer does not
// leave the host.
func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// IsLoopbackGitLabURL reports whether a GitLab base URL names this machine.
func IsLoopbackGitLabURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	return isLoopbackHost(u.Hostname())
}

// ValidateOAuthGitLabURL requires the GitLab instance URL to use https in
// oauth mode. Bearer tokens are forwarded upstream on every call, so a
// cleartext instance URL would put a live credential on the wire
// (CWE-319). http is tolerated only for loopback hosts, matching the
// exemption ValidatePublicURL makes for local development.
func ValidateOAuthGitLabURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("--gitlab-url is not an absolute URL %s", NotShown)
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !isLoopbackHost(u.Hostname())) {
		return errors.New("--auth-mode=oauth requires an https --gitlab-url: bearer tokens are forwarded to the instance on every call, and http would transmit them in cleartext. http is allowed only for loopback development")
	}
	return nil
}

// ValidateMetadataURL checks a URL this deployment publishes in its
// protected-resource metadata.
//
// These are links a consent screen or a directory follows, so a value that is
// not an absolute https URL produces a document clients reject or render with a
// link nobody can use — and it fails at that point rather than at startup,
// where an operator would see it. The flags say https; this is what makes that
// true.
//
// http is allowed on a loopback host, matching --public-url, so a developer can
// point these at a local page while trying things out.
func ValidateMetadataURL(flag, raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	// Hostname rather than Host: "https://:443/x" has an authority and no host
	// in it, and publishing that is a link no client can follow.
	if err != nil || u.Hostname() == "" {
		return fmt.Errorf("%s is not an absolute URL %s", flag, NotShown)
	}
	if refused := refusePublishedCredential(flag, raw, u); refused != nil {
		return refused
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !isLoopbackHost(u.Hostname())) {
		return fmt.Errorf("%s must be an https URL (http is accepted only for loopback hosts)", flag)
	}
	return nil
}

// refusePublishedCredential refuses a URL that this deployment publishes and
// that carries a login, a GitLab token, another setting or a parameter named
// after a secret, whatever its value ([givesSecretParameter]). The server cards,
// in either authentication mode, and the metadata document are answered to
// anybody without authentication, and the refusal of an unauthenticated
// request repeats the resource identifier in its challenge, so the credential
// would be handed to every client that asked rather than to a log.
//
// A login whose password holds a slash is one as well ([hasMisplacedLogin]).
func refusePublishedCredential(flag, raw string, u *url.URL) error {
	if u.User != nil || hasMisplacedLogin(u) {
		return fmt.Errorf("%s must not carry a login, which an @ after its host is read as the end of: the URL is published to every client %s", flag, NotShown)
	}
	if urlHoldsCredential(u) {
		return fmt.Errorf("%s must not carry a credential, and holds a GitLab token or another setting: the URL is published to every client %s", flag, NotShown)
	}
	if HoldsMoreThanAURL(raw) {
		return notOneURL(flag)
	}
	if givesSecretParameter(u.RawQuery) || givesSecretParameter(u.EscapedFragment()) {
		return fmt.Errorf("%s must not carry a credential, and gives a value to a parameter named after a secret: the URL is published to every client %s", flag, NotShown)
	}
	return nil
}

// ValidatePublicURL enforces the RFC 9728 constraints on the advertised
// protected-resource identifier. Exported for the HTTP flag path, which
// assembles its Config directly instead of going through Load.
func ValidatePublicURL(raw string) error {
	return validatePublicURL(raw)
}

// validatePublicURL enforces the RFC 9728 constraints on the advertised
// protected-resource identifier: present, absolute, https (http only for
// loopback development hosts), no fragment, no trailing slash. A credential in
// it is refused too, since the identifier is public. Whether the server can
// mount its endpoints under the path is asked where they are mounted.
func validatePublicURL(raw string) error {
	if raw == "" {
		return errors.New("oauth mode requires --public-url: the RFC 9728 resource identifier must be the externally reachable https origin, which cannot be derived from the bind address")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("--public-url is not an absolute URL %s", NotShown)
	}
	if refused := refusePublishedCredential("--public-url", raw, u); refused != nil {
		return refused
	}
	if u.Fragment != "" {
		return errors.New("--public-url must not carry a fragment (RFC 9728 section 1.2)")
	}
	if strings.HasSuffix(u.Path, "/") {
		return errors.New("--public-url must not end in a slash")
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !isLoopbackHost(u.Hostname())) {
		return errors.New("--public-url must use https (RFC 9728 section 1.2; http is allowed only for loopback development)")
	}
	return nil
}

// UploadMaxFileSizeFromEnv resolves the upload limit from the environment, or
// returns the default when it is unset (register row RQB-007).
//
// It is the setting's one reader, which [Load] calls for stdio and
// [LoadHTTPEnvOverlay] for HTTP mode, and --upload-max-file-size works by
// writing the variable, so the flag is read here too. Without one function
// both paths call, the limit applied depended on the transport: raised on
// stdio, ignored on HTTP.
//
// It refuses a value that does not parse, one that is not positive and one
// above [MaxFileSize], naming the variable, and the ceiling is applied here
// rather than by Load's validation for the same reason: HTTP mode never runs
// that, and used to warn and use the default or the maximum where stdio
// refused (issue 1170). A blank value is read as unset, which is what the
// overlay makes of one before it calls this, so a stdio server no longer
// refuses the line an HTTP server starts under.
func UploadMaxFileSizeFromEnv() (int64, error) {
	size, err := parseSize(TrimmedGetenv("UPLOAD_MAX_FILE_SIZE"), DefaultMaxFileSize)
	if err != nil {
		return 0, fmt.Errorf("invalid %sUPLOAD_MAX_FILE_SIZE value: %w", EnvPrefix, err)
	}
	if size > MaxFileSize {
		return 0, fmt.Errorf("%sUPLOAD_MAX_FILE_SIZE exceeds maximum of 1 TB (got %d bytes)", EnvPrefix, size)
	}
	return size, nil
}

// LanguageFromEnv resolves the language the texts a client shows a person are
// rendered in, from GITLAB_MCP_LANGUAGE, or returns [i18n.Default] when it is
// unset or blank.
//
// It is the setting's one reader, the shape of [UploadMaxFileSizeFromEnv]:
// [Load] calls it for stdio and [LoadHTTPEnvOverlay] for HTTP mode, and
// --language writes the variable, so the flag is read here too and a value
// either transport cannot serve refuses both starts with the same words,
// naming the variable. The value is a language tag read by [i18n.Parse].
//
// Nothing else decides the language. The machine's locale (LANG, LC_ALL,
// LC_MESSAGES and gettext's bare LANGUAGE) is never read, so a deployment
// that sets nothing is served English wherever it runs, which is what it was
// served before the setting existed.
func LanguageFromEnv() (i18n.Language, error) {
	language, err := i18n.Parse(Getenv("LANGUAGE"))
	if err != nil {
		return "", fmt.Errorf("invalid %sLANGUAGE value %s: %w", EnvPrefix, NotShown, err)
	}
	return language, nil
}

// EffectiveLanguage returns the language a configuration snapshot is served
// in: [i18n.Default] for the empty language a snapshot built by hand carries
// (a generator's, a test's), and the language named otherwise, which
// [LanguageFromEnv] has already held to one a catalog answers. A server built
// from either of the two spellings of English is the same server.
func EffectiveLanguage(language i18n.Language) i18n.Language {
	if language == "" {
		return i18n.Default
	}
	return language
}
