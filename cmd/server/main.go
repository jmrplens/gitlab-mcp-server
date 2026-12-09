// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/cachehints"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/capguard"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/clientcompat"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/completions"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gatewaycompat"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/mcpotel"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/oauth"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/prompts"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/resources"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/serverpool"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/subscriptions"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/telemetry"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tenancy"
	gitlabtools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actiongrants"
	dynamictools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dynamic"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dynamiccatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/health"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/toolvisibility"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// version and commit are set at build time via -ldflags.
// The VERSION file at the repo root is the single source of truth for version.
//
// When neither is stamped — a plain `go build`, or `go install <module>@vX.Y.Z`
// — [resolveBuildVersion] recovers what it can from the embedded build info so
// the handshake never reports a bare "dev" to a client that has a real version
// to show.
var (
	version = "dev"
	commit  = "none"
)

func init() {
	version, commit = resolveBuildVersion(version, commit, debug.ReadBuildInfo)
}

// resolveBuildVersion fills in an unstamped version and commit from the module
// build info Go embeds in every binary. `go install module@version` records the
// module version, and any VCS build records the revision, so a source install
// still identifies itself. Values passed via -ldflags always win: release
// binaries are stamped from the VERSION file, which is the source of truth.
//
// readBuildInfo is injected so tests can exercise the paths where build info is
// unavailable or carries no usable values.
func resolveBuildVersion(ldflagsVersion, ldflagsCommit string, readBuildInfo func() (*debug.BuildInfo, bool)) (resolvedVersion, resolvedCommit string) {
	resolvedVersion, resolvedCommit = ldflagsVersion, ldflagsCommit
	info, ok := readBuildInfo()
	if !ok || info == nil {
		return resolvedVersion, resolvedCommit
	}

	// "(devel)" is what the toolchain records for a build from a working tree
	// rather than a module version; it is no more informative than "dev".
	if resolvedVersion == "dev" && info.Main.Version != "" && info.Main.Version != "(devel)" {
		resolvedVersion = strings.TrimPrefix(info.Main.Version, "v")
	}
	if resolvedCommit == "none" {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" && setting.Value != "" {
				resolvedCommit = setting.Value
				break
			}
		}
	}
	return resolvedVersion, resolvedCommit
}

// Project metadata.
const (
	projectAuthor     = "José M. Requena Plens"
	projectDepartment = ""
	projectRepository = "https://github.com/jmrplens/gitlab-mcp-server"

	// projectWebsite is the Implementation.WebsiteURL advertised at handshake.
	// It is the documentation site rather than the repository: a client
	// rendering serverInfo shows this to an end user, for whom the guides are
	// more useful than a source tree. It matches the homepage/documentation
	// fields in mcpb/manifest.json and .plugin/plugin.json, and the websiteUrl
	// of server.json. It ends with a slash because the site answers the bare
	// address with a 301 to this one, so a path is appended without one.
	projectWebsite = "https://docs.jmrp.io/gitlab-mcp-server/"

	// projectDescription is the server's self-description at handshake, shown
	// wherever a client or registry renders the MCP Implementation. It is kept
	// free of tool counts and tier names so it never drifts out of date; the
	// per-channel manifests (server.json, lhm.plugin.json, mcpb/manifest.json)
	// carry the marketing copy that does.
	projectDescription = "Model Context Protocol server for GitLab: projects, issues, merge requests, " +
		"pipelines, repositories, releases, groups, and admin workflows over the " +
		"GitLab REST and GraphQL APIs."

	// serverDisplayTitle is the human-readable name a client or registry
	// renders instead of the identifier. One constant because two documents
	// state it, the handshake's Implementation and the SEP-2127 server card,
	// and a display name that differs between them is a display name nobody
	// can rely on.
	serverDisplayTitle = "GitLab MCP Server"
)

// httpConfig holds CLI-flag configuration for HTTP server mode.
// When non-nil is passed to [runWithContext], the server starts in HTTP mode
// without requiring a GITLAB_TOKEN — each client must provide its own token
// via PRIVATE-TOKEN header or Authorization: Bearer.
type httpConfig struct {
	addr string
	// gitlabURL is the deployment's default instance: the first entry of
	// gitlabURLs, kept as its own field because every consumer that only
	// ever handled one instance still reads exactly that.
	gitlabURL string
	// gitlabURLs is every instance --gitlab-url published, in order. More
	// than one turns the GITLAB-URL header into a choice among them.
	gitlabURLs repeatedFlag
	// allowAnyGitLabURL lets a deployment publish no instance at all and let
	// the GITLAB-URL header choose freely. It is the escape hatch for a
	// single-user local deployment and nothing else — see
	// [requireInstanceAllowList].
	allowAnyGitLabURL bool
	skipTLSVerify     bool
	// setFlags names the flags the operator passed explicitly, which is what
	// separates "chose the default" from "did not choose", and therefore
	// whether the environment may supply the value instead.
	setFlags              map[string]bool
	toolSurface           string
	capabilitySurface     string
	tier                  string
	tierSet               bool
	readOnly              bool
	safeMode              bool
	embeddedResources     bool
	excludeTools          string
	ignoreScopes          bool
	maxHTTPClients        int
	sessionTimeout        time.Duration
	revalidateInterval    time.Duration
	poolIdleTimeout       time.Duration
	actionTimeout         time.Duration
	drainDelay            time.Duration
	authMode              string
	publicURL             string
	resourceDocumentation string
	resourcePolicyURI     string
	resourceTermsURI      string
	oauthCacheTTL         time.Duration
	oauthClientUID        string
	trustedProxyHeader    string
	trustedProxies        string
	trustedOrigins        string
	rateLimitRPS          float64
	rateLimitBurst        int
	authFailureLimit      int
	authFailureWindow     time.Duration
	authDistinctLimit     int
	authDistinctWindow    time.Duration
	metaParamSchema       string
	httpIdleTimeout       time.Duration
	stateless             bool
	jsonResponse          bool
	maxRequestBodyBytes   int64
	// uploadMaxFileSize is the largest local file a tool accepts, which no
	// flag of this struct holds: --upload-max-file-size writes its variable,
	// and [applyOverlayUploadLimit] fills this from the overlay.
	uploadMaxFileSize int64
	// language is what the texts a person reads are rendered in, which no
	// flag of this struct holds either: --language writes its variable, and
	// [applyOverlayLanguage] fills this from the overlay.
	language i18n.Language
	tlsCert  string
	tlsKey   string
	// plaintextHTTP is what the operator said about a plain HTTP listener
	// off loopback: nothing (served, with a warning), true (served, said at
	// INFO) or false (the hardened mode, which refuses it). See
	// [checkPlaintextListener].
	plaintextHTTP plaintextHTTP
	// discoveryRateLimitRPS and discoveryRateLimitBurst are the bucket each
	// client address draws on for the discovery documents (RTC-008).
	discoveryRateLimitRPS   float64
	discoveryRateLimitBurst int
	// socketMode is the raw --http-socket-mode text; socketModeParsed is
	// what runHTTP resolved it to, so the octal is rejected at startup with
	// the flag's name rather than deep inside the listener.
	socketMode       string
	socketModeParsed os.FileMode
}

// HTTP server timeout defaults. These bound the standard library [http.Server]
// in HTTP mode. ReadHeaderTimeout/ReadTimeout guard request reads (slowloris)
// and do not affect already-established streaming responses.
const (
	// defaultHTTPIdleTimeout is the default for --http-idle-timeout. 0 means idle
	// connection closure is disabled at the HTTP layer, so the MCP --session-timeout
	// governs idle session lifetime. This prevents the HTTP server from severing
	// long-lived Streamable HTTP (SSE) connections that carry server-initiated
	// notifications and keep-alive pings. Operators can set a positive value to
	// recycle idle connections sooner.
	defaultHTTPIdleTimeout time.Duration = 0

	// baseHTTPReadHeaderTimeout bounds reading request headers.
	baseHTTPReadHeaderTimeout = 10 * time.Second

	// baseHTTPMaxHeaderBytes bounds the headers of one request.
	//
	// Go's own ceiling is 1 MiB, and a header is the cheapest thing an
	// unauthenticated caller can make this server write down: the Host of a
	// refused request and the method of a cross-origin one are both logged
	// before anybody is authenticated. Twenty requests at the standard
	// ceiling produced 18 MB of stderr. 64 KiB is well above what a real MCP
	// client sends (the largest header this deployment reads is a bearer
	// token) and below the point where one request is worth writing home
	// about.
	baseHTTPMaxHeaderBytes = 64 << 10

	// idleTimeoutDisabled is the sentinel used when idle closure is disabled (input 0).
	// Go falls back to ReadTimeout when IdleTimeout == 0; this large value instead
	// keeps idle keep-alive connections effectively unrestricted.
	idleTimeoutDisabled = 10 * 365 * 24 * time.Hour
)

// The two deadlines the MCP endpoint holds while the server verifies a
// request's credential and builds its pool entry, and starts again at the
// request's first read or write, the read deadline only for a request with a
// body ([holdRequestDeadlines]). Vars, not consts, only so tests can shorten
// them; nothing at runtime writes either.
var (
	// baseHTTPReadTimeout bounds reading the full request, counted from when
	// the request starts being read. Streamable HTTP request bodies (JSON-RPC)
	// are small, so this does not affect established SSE streams.
	baseHTTPReadTimeout = 30 * time.Second

	// baseHTTPWriteTimeout is the fixed global response write timeout, counted
	// from when the request's headers were read. It is kept at a safe default
	// to protect standard endpoints (e.g. /health,
	// /.well-known/mcp/server-card.json) from slow-write resource exhaustion
	// (Slowloris). Long-lived SSE streams instead disable their write deadline
	// dynamically (see sseWriteDeadlineMiddleware), because the MCP go-sdk SSE
	// writer never resets it and WriteTimeout would otherwise sever the stream
	// prematurely.
	baseHTTPWriteTimeout = 60 * time.Second
)

// main parses CLI flags, handles one-shot commands such as --help and
// --tool-search, and dispatches into stdio or HTTP server mode.
func main() {
	var showHelp bool
	var showVersion bool
	var shutdownPeers bool
	var probeHealth bool
	var checkStdio bool
	var envFile string
	var useHTTP bool
	var transport string
	var toolSearch string
	var hcfg httpConfig

	flag.BoolVar(&showHelp, "h", false, "Show full help with flags, env vars, and examples")
	flag.BoolVar(&shutdownPeers, "shutdown", false, "Terminate all running instances and exit")
	flag.BoolVar(&probeHealth, "probe", false, "Ask the running instance's /health and exit 0 when it answers (the container HEALTHCHECK); reads the listener off that instance's flags, or probes the URL, unix:<path> or host:port given after the flag, an https one pinned to --tls-cert when that is given too")
	flag.BoolVar(&showVersion, "version", false, "Print version and exit")
	flag.BoolVar(&checkStdio, "check", false, "Make the first call a stdio client would make and exit: load the stdio configuration, ask the instance whether it accepts GITLAB_TOKEN, build the catalog and list its tools, then print the instance, version, user, tier, surface and tool count, or exit 1 naming why the call would fail")
	flag.StringVar(&envFile, "env-file", "", "Dotenv file to load besides ~/.gitlab-mcp-server.env; the same setting as GITLAB_MCP_ENV_FILE, and wins over it")
	flag.StringVar(&toolSearch, "tool-search", "", "Search the action catalog by name, alias, tag or description and exit; prints each canonical action ID beside the tool the configured surface names it")
	flag.BoolVar(&useHTTP, "http", false, "Run MCP server in HTTP mode")
	flag.StringVar(&transport, "transport", "", "Transport to serve: stdio, http, or auto. Empty defers to --http. auto serves HTTP only when stdin is "+os.DevNull+", which is what a container started without -i gives, and stdio for the pipe every MCP client provides")
	flag.StringVar(&hcfg.addr, "http-addr", ":8080", "HTTP listen address")
	flag.Var(&hcfg.gitlabURLs, "gitlab-url", "GitLab instance URL, required in HTTP mode unless --allow-any-gitlab-url is passed. Repeat (or comma-separate) to publish several instances; the GITLAB-URL header then selects among them and is required, since choosing on the caller's behalf would send their token to an instance they never named")
	flag.BoolVar(&hcfg.allowAnyGitLabURL, "allow-any-gitlab-url", false, "Let the GITLAB-URL header name any instance when --gitlab-url publishes none. Every request is then served against a host the caller chose, with a token only that host can judge, so it is accepted only on a listener nobody else can reach: --http-addr must bind a loopback address or a unix socket")
	flag.BoolVar(&hcfg.skipTLSVerify, "skip-tls-verify", false, "Skip TLS certificate verification")
	flag.StringVar(&hcfg.toolSurface, "tool-surface", "", "Tool surface: dynamic (default), meta, individual")
	flag.StringVar(&hcfg.capabilitySurface, "capability-surface", config.DefaultCapabilitySurface, "Capability surface: full (default) or minimal")
	flag.StringVar(&hcfg.tier, "tier", "", "Force licensing tier (free, ce, premium, ultimate); omit to detect per server entry")
	flag.BoolVar(&hcfg.readOnly, "read-only", false, "Expose only read-only tools (no create/update/delete)")
	flag.BoolVar(&hcfg.safeMode, "safe-mode", false, "Intercept mutating tools and return a preview instead of executing")
	flag.BoolVar(&hcfg.embeddedResources, "embedded-resources", true, "Embed canonical MCP resource URIs in get_* tool results")
	flag.StringVar(&hcfg.excludeTools, "exclude-tools", "", "Comma-separated tool names, group names or canonical action IDs to exclude, on every surface")
	flag.BoolVar(&hcfg.ignoreScopes, "ignore-scopes", false, "Skip the scope filter and the read_api narrowing; the read_api minimum still applies")
	flag.IntVar(&hcfg.maxHTTPClients, "max-http-clients", config.DefaultMaxHTTPClients, "Maximum unique (token, GitLab URL) server entries kept in the pool; bounds pooled entries, not sessions or the requests they hold, which the process bounds on its own")
	flag.DurationVar(&hcfg.sessionTimeout, "session-timeout", config.DefaultSessionTimeout, "Idle MCP session timeout; applies to --stateless=false only (under the default stateless transport each POST's session ends with its response). A session no client deletes keeps one of the process's session slots until it expires, and with 0 until its credential's pool entry is evicted")
	flag.DurationVar(&hcfg.revalidateInterval, "revalidate-interval", config.DefaultRevalidateInterval, "Token re-validation interval; 0 stops the periodic check, but an entry whose credential is older than "+serverpool.DefaultMaxCredentialAge.String()+" is still rebuilt")
	flag.DurationVar(&hcfg.poolIdleTimeout, "pool-idle-timeout", config.DefaultPoolIdleTimeout, "Reclaim a pooled per-token-and-URL credential entry after this long unused, except one with a live subscription (0 to disable)")
	flag.DurationVar(&hcfg.actionTimeout, "action-timeout", config.DefaultActionTimeout, "Cancel an action still running after this long (0 to disable)")
	flag.DurationVar(&hcfg.drainDelay, "drain-delay", config.DefaultDrainDelay, "After SIGTERM, keep the listener open and answer /health with 503 draining for this long before closing it, so a balancer takes the instance out of rotation first (0 closes at once)")
	flag.StringVar(&hcfg.authMode, "auth-mode", "legacy", "Authentication mode: legacy (default) or oauth")
	flag.StringVar(&hcfg.publicURL, "public-url", "", "Externally reachable origin of this deployment (https). Required with --auth-mode=oauth: it is the RFC 9728 protected-resource identifier")
	flag.StringVar(&hcfg.resourceDocumentation, "resource-documentation", "", "https URL published as RFC 9728 resource_documentation; point it at a page describing your own OAuth application (its client ID and registered redirect URIs). Empty publishes this project's OAuth application page")
	flag.StringVar(&hcfg.resourcePolicyURI, "resource-policy-uri", "", "https URL published as RFC 9728 resource_policy_uri; point it at your own page describing what this deployment does with the data reached through it. Empty publishes no policy link")
	flag.StringVar(&hcfg.resourceTermsURI, "resource-tos-uri", "", "https URL published as RFC 9728 resource_tos_uri; point it at your own terms of service. Empty publishes no terms link")
	flag.DurationVar(&hcfg.oauthCacheTTL, "oauth-cache-ttl", config.DefaultOAuthCacheTTL, "OAuth token cache TTL")
	flag.StringVar(&hcfg.oauthClientUID, "oauth-client-uid", "", "Comma-separated GitLab OAuth application uids whose tokens this deployment admits. Empty (default) admits any credential the instance accepts; setting it also refuses personal access tokens, which belong to no application")
	flag.StringVar(&hcfg.trustedProxyHeader, "trusted-proxy-header", "", "HTTP header containing the real client IP (e.g. X-Forwarded-For, X-Real-IP); believed only from the peers named in --trusted-proxies, which it requires")
	flag.StringVar(&hcfg.trustedProxies, "trusted-proxies", "", "Comma-separated addresses or CIDR ranges of the reverse proxies whose --trusted-proxy-header is believed (e.g. 127.0.0.1,10.0.0.0/8), and unix for the proxy on a unix-socket --http-addr, where a list without it refuses startup; required with --trusted-proxy-header. Without the two flags every caller on a socket shares one authentication budget. The budgets key an IPv6 caller on its /64")
	flag.StringVar(&hcfg.trustedOrigins, "trusted-origins", "", "Comma-separated absolute origins (scheme://host[:port], e.g. an IP for local deploys) allowed to make cross-origin browser requests; '*' accepts any origin (disables the protection); empty rejects all. The --public-url origin is trusted automatically")
	flag.Float64Var(&hcfg.rateLimitRPS, "rate-limit-rps", config.DefaultHTTPRateLimitRPS, "Per-credential rate limit, in requests/second, on every call that reaches GitLab, plus tools/list on a bucket of its own refilled a tenth as fast; each pooled token and URL pair draws on its own buckets, and a listing is also charged, in tools, to one bucket the whole process shares (0 disables all of them)")
	flag.IntVar(&hcfg.rateLimitBurst, "rate-limit-burst", config.DefaultRateLimitBurst, "Token-bucket burst size when --rate-limit-rps > 0")
	flag.IntVar(&hcfg.authFailureLimit, "auth-failure-limit", config.DefaultAuthFailureLimit,
		"Failed authentications one address, an IPv6 one by its /64, may produce inside --auth-failure-window before it is blocked for the rest of it (0 disables this budget)")
	flag.DurationVar(&hcfg.authFailureWindow, "auth-failure-window", config.DefaultAuthFailureWindow,
		"Window the failure budget counts in, and the step the distinct-token escalation is built from: one window, then ten, then sixty (0 disables the failure budget alone; the escalation then steps by the default)")
	flag.IntVar(&hcfg.authDistinctLimit, "auth-distinct-token-limit", config.DefaultAuthDistinctTokenLimit,
		"Distinct credentials one address, an IPv6 one by its /64, may have refused inside --auth-distinct-token-window before it is blocked, for longer each time (0 disables this budget)")
	flag.DurationVar(&hcfg.authDistinctWindow, "auth-distinct-token-window", config.DefaultAuthDistinctWindow,
		"Window the distinct-credential budget counts in")
	flag.Float64Var(&hcfg.discoveryRateLimitRPS, "discovery-rate-limit-rps", config.DefaultDiscoveryRateLimitRPS,
		"Requests a second one client address, an IPv6 one by its /64, may make for the documents served without a credential: the two server cards and the RFC 9728 metadata, one bucket for the three (0 disables it, for a reverse proxy that limits these paths already)")
	flag.IntVar(&hcfg.discoveryRateLimitBurst, "discovery-rate-limit-burst", config.DefaultDiscoveryRateLimitBurst,
		"Requests the discovery documents' bucket holds at once (0 disables it)")
	flag.StringVar(&hcfg.metaParamSchema, "meta-param-schema", config.DefaultMetaParamSchema, "Meta-tool input schema mode: opaque (default), compact, full")
	flag.DurationVar(&hcfg.httpIdleTimeout, "http-idle-timeout", defaultHTTPIdleTimeout, "HTTP server idle connection timeout; 0 (default) disables idle closure so nothing above the transport closes idle connections; set a positive duration to recycle idle connections sooner")
	flag.BoolVar(&hcfg.stateless, "stateless", true, "Stateless streamable HTTP (default; required for MCP protocol 2026-07-28 over HTTP): no Mcp-Session-Id tracking, each POST is self-contained, GET/DELETE return 405. Use -stateless=false to restore legacy stateful sessions")
	flag.BoolVar(&hcfg.jsonResponse, "json-response", false, "Return application/json responses instead of text/event-stream (SSE)")
	flag.StringVar(&hcfg.tlsCert, "tls-cert", "", "PEM certificate file; serves HTTPS on the listener itself (requires --tls-key)")
	flag.StringVar(&hcfg.tlsKey, "tls-key", "", "PEM private key file matching --tls-cert")
	flag.Var(&hcfg.plaintextHTTP, "allow-plaintext-http", "Serve plain HTTP on a TCP listener off loopback without TLS (default true): unset, startup warns that tokens cross the network in the clear; true declares that something in front of the listener, such as a reverse proxy that terminates TLS, encrypts the hop, and startup says so at INFO; false is the hardened mode, which refuses to start such a listener. Also read from GITLAB_MCP_ALLOW_PLAINTEXT_HTTP")
	flag.StringVar(&hcfg.socketMode, "http-socket-mode", "", "Permission mode for a unix socket named by --http-addr, in octal (default 0660)")
	// Both transports, not just HTTP: a stdio deployment is exactly the case an
	// operator monitoring their own machine cares about. Off by default for
	// privacy, and the endpoint, headers, sampling and resource attributes come
	// from the standard OTEL_* environment the exporters read themselves.
	telemetryFlag = flag.Bool("telemetry", false, "Export OpenTelemetry traces, metrics and logs over OTLP. Off by default. Endpoint and credentials come from the standard OTEL_EXPORTER_OTLP_* environment variables; see the documentation for a worked example")
	telemetryToolNameFlag = flag.String("telemetry-tool-name", string(telemetry.ToolNameAuto),
		"Whether the tool name is a metric dimension: auto (default; on for the dynamic and meta surfaces, off for individual, where ~1000 tools would exhaust the cardinality limit), on, or off")
	telemetryIdentityFlag = flag.String("telemetry-identity", string(telemetry.DefaultIdentityPolicy),
		"How much telemetry records about who made a call: none (default, records nobody), pseudonymous (a per-process digest that correlates one caller's calls without naming them), or full (the GitLab instance, user id and username)")
	telemetryIdentityRotationFlag = flag.String("telemetry-identity-rotation", "",
		"how long a generated pseudonymisation key lives, e.g. 24h; empty or 0 keeps it for the life of the process")
	flag.Int64Var(&hcfg.maxRequestBodyBytes, "max-request-body-bytes", 0, "Maximum streamable HTTP request body size in bytes; 0 uses the SDK default (4 MiB)")

	// Settings that used to be reachable only through the environment. See
	// env_flags.go for why the flag writes the variable rather than being read
	// directly, and for the one setting deliberately left without a flag.
	registerEnvBackedFlags()

	// --help as well as -h. Go's flag package treats an unregistered --help as
	// a parse error and prints its own flat alphabetical dump of every flag,
	// which is both the longer output and the one nobody curated. Registering
	// it means the two spellings give the same curated help, and --help is the
	// one people actually type.
	flag.BoolVar(&showHelp, "help", false, "Show full help with flags, env vars, and examples")

	flag.Parse()
	if envFile != "" {
		// The flag is the same setting as GITLAB_MCP_ENV_FILE and wins over
		// it, the way every flag typed on the command line wins over its
		// variable. Set before anything resolves the variable: the loader
		// reads it once per process, on its first use.
		_ = os.Setenv(config.EnvFileVar, envFile)
	}
	applyEnvBackedFlags()

	// Before applyLocalFilesystemPolicy, which asks what transport this
	// process is serving: a caller reached over HTTP has no files here, so an
	// inferred transport has to be settled before the answer is used.
	transportChoice, transportErr := resolveTransport(transport, useHTTP, flagWasSet("http"))
	if transportErr != nil {
		fmt.Fprintln(os.Stderr, transportErr)
		exitProcess(2)
		return
	}
	useHTTP = transportChoice.HTTP

	applyLocalFilesystemPolicy(useHTTP)
	hcfg.setFlags = make(map[string]bool)
	flag.Visit(func(f *flag.Flag) {
		hcfg.setFlags[f.Name] = true
		if f.Name == "tier" {
			hcfg.tierSet = true
		}
	})

	if showHelp {
		printHelp()
		return
	}

	if showVersion {
		fmt.Printf("gitlab-mcp-server %s (commit: %s)\n", version, commit)
		return
	}

	if shutdownPeers {
		exitProcess(runShutdown())
		return
	}

	if probeHealth {
		deps := probeDeps{peers: livePeers, stdinIsNull: peerStdinIsNull, workingDir: peerWorkingDir}
		exitProcess(runProbe(context.Background(), flag.Args(), hcfg.tlsCert, deps, os.Stderr))
		return
	}

	if toolSearch != "" {
		toolSurface, searchTier, searchErr := toolSearchSettings(&hcfg)
		if searchErr != nil {
			fmt.Fprintf(os.Stderr, "%v\n", searchErr)
			exitProcess(1)
			return
		}
		runToolSearch(toolSearch, toolSurface, searchTier)
		return
	}

	// Started by hand without the credentials stdio mode needs: say what this
	// is and wait, so a double-clicked window does not close before it can be
	// read. An MCP client never reaches this, because it connects pipes rather
	// than a terminal.
	//
	// The dotenv files are loaded first, and that ordering is the whole
	// correctness of the check. config.Load reads a CWD .env and
	// ~/.gitlab-mcp-server.env, so a deployment that keeps its token out of the
	// client configuration is configured; asking os.Getenv before those files
	// are read would tell this person their server needs setting up and then
	// refuse to start it, in the arrangement the documentation recommends.
	//
	// Either value missing is enough, not both. Supplying one and not the other
	// fails inside config.Load with a JSON error line on stderr, which on a
	// double-clicked Windows console is a window that flashes and closes: the
	// exact outcome this screen exists to prevent, reached by a path that used
	// to bypass it.
	config.LoadEnvFiles()
	// After the dotenv files, which configure a stdio server as much as its
	// environment does, and before the first-run screen: a person who runs
	// --check without a token is told that by the check. See check.go.
	if checkStdio {
		exitProcess(runCheckCommand(transportChoice, &hcfg, os.Stdout, os.Stderr))
		return
	}
	if needsFirstRunGuidance(useHTTP, isInteractiveTerminal, os.Getenv) {
		firstRunGuidance(os.Stderr, os.Stdin, version)
		return
	}

	baseLogHandler = slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
		Level: parseLogLevel(config.Getenv("LOG_LEVEL")),
	})
	slog.SetDefault(slog.New(baseLogHandler))

	if !reportStartupConfiguration(transportChoice, &hcfg) {
		exitProcess(1)
		return
	}

	health.SetServerInfo(health.ServerInfo{
		Version:    version,
		Author:     projectAuthor,
		Department: projectDepartment,
		Repository: projectRepository,
	})

	var hcfgPtr *httpConfig
	if useHTTP {
		hcfgPtr = &hcfg
	}

	if err := run(hcfgPtr); err != nil {
		slog.Error("server exited with error", "error", err)
		exitProcess(1)
		return
	}
}

// printHelp displays comprehensive usage information including version, author,
// all flags, environment variables, and JSON configuration examples.
func printHelp() {
	fmt.Printf(`gitlab-mcp-server — GitLab MCP Server
==================================

Version:      %s (commit: %s)
Author:       %s
Department:   %s
Repository:   %s

DESCRIPTION
  A Model Context Protocol (MCP) server that exposes GitLab operations
  as MCP tools, resources, and prompts for AI assistants.
  Supports stdio (default) and HTTP transport modes.

FLAGS

  Grouped by what they configure. A flag with an environment variable below
  reads its value from it when the flag is not passed; the transport and
  listener flags have none, -session-timeout and -allow-plaintext-http
  aside. See ENVIRONMENT VARIABLES below.

  A stdio server takes its configuration from the environment. Of these flags
  it reads the General ones, -transport, -http, the ones that set a variable
  (-upload-max-file-size, -allow-private-instances, -client-compat,
  -description-substitutions, -language, -max-listen-streams, -yolo-mode) and
  the Telemetry group. Every other flag is read in HTTP mode only, and a stdio
  run given one names it at startup with the variable to set instead. Where
  ignoring it would cost more than a setting, the run refuses to start:
  -read-only, -safe-mode or -exclude-tools asking to withhold what stdio would
  then serve, and -gitlab-url naming an instance other than the one GITLAB_URL
  sends the token to.

 General
  -h, -help                 Show this help message
  -version                  Print version and exit
  -check                    Make the first call a stdio client would make and exit: load the stdio
                            configuration, ask the instance whether it accepts GITLAB_TOKEN, build the
                            catalog and list its tools, then print the instance, version, user, tier,
                            surface and tool count. Exits 1 naming why the call would fail, and 2 when
                            the command line resolves to HTTP mode
  -shutdown                 Terminate all running instances and exit
  -env-file path            Dotenv file to load besides ~/.gitlab-mcp-server.env; the same setting as
                            GITLAB_MCP_ENV_FILE, and wins over it
  -probe [target]           Ask the running instance's /health and exit 0 when it answers (the container
                            HEALTHCHECK). The listener is read off that instance's own flags, a TLS one
                            pinned to its -tls-cert; a URL, unix:<path> or host:port after the flag
                            probes that instead, an https one pinned to -tls-cert when given before it
  -tool-search string       Search the action catalog by name, alias, tag or description and exit. Prints
                            each canonical action ID, which is what gitlab_execute_action takes, beside the
                            tool the configured surface names it. The surface and the tier come from
                            -tool-surface and -tier when passed, and otherwise from GITLAB_MCP_TOOL_SURFACE
                            and GITLAB_MCP_TIER, so a stdio deployment searches what it serves
  -log-level string         Logging verbosity: debug|info|warn|error (default info)
  -pprof-addr string        Serve Go's profiling handlers (net/http/pprof) on this loopback address, e.g.
                            127.0.0.1:6060, on a listener of their own, started before the transport.
                            Empty (default) serves nothing; an address that is not loopback is refused

 Transport
  -transport string         Transport to serve: stdio|http|auto. Empty defers to -http; given both, -transport
                            wins. auto reads file descriptor 0: HTTP only when stdin is the null device, which
                            is what a container started without -i gives, and stdio for the pipe an MCP client
                            connects
  -http                     Run in HTTP transport mode (default: stdio)
  -http-addr string         Listen address: host:port, or a path to bind a unix socket (default ":8080")
  -http-socket-mode str     Octal permission mode for a unix socket (default "0660")
  -tls-cert string          PEM certificate; serves HTTPS on the listener (requires -tls-key)
  -tls-key string           PEM private key matching -tls-cert
  -allow-plaintext-http     A TCP listener off loopback without -tls-cert serves plain HTTP (default true).
                            Unset, startup warns that tokens cross the network in the clear; true
                            declares that something in front of it, such as a proxy terminating TLS,
                            encrypts the hop, so the line is written at INFO instead; false is the
                            hardened mode, which refuses to start such a listener. The environment
                            sets it with GITLAB_MCP_ALLOW_PLAINTEXT_HTTP
  -stateless                Stateless streamable HTTP (default true; required for protocol 2026-07-28)
  -json-response            Return application/json responses instead of SSE (default false)
  -max-request-body-bytes n Maximum streamable HTTP request body bytes (0 = SDK default 4 MiB)
  -session-timeout duration Idle MCP session timeout; -stateless=false only (default %s). A session no client
                            deletes keeps one of the process's session slots until it expires, and with 0
                            until its credential's pool entry is evicted
  -http-idle-timeout dur    HTTP server idle connection timeout; 0 (default) disables idle closure

 GitLab connection
  -gitlab-url string        GitLab URL, required in HTTP mode. Repeatable to publish several instances, which a
                            GITLAB-URL header then selects among
  -allow-any-gitlab-url     Let the GITLAB-URL header name any host when -gitlab-url publishes none. Every request
                            is then served against a host the caller chose, so -http-addr must bind a loopback
                            address or a unix socket
  -skip-tls-verify          Skip TLS certificate verification when calling GitLab (default false)
  -allow-private-instances true|false
                            Permit a destination the operator did not choose (a GITLAB-URL header under
                            -allow-any-gitlab-url, or a redirect hop that left the instance) to resolve to a
                            private, loopback or CGNAT address (default false). Cloud metadata addresses stay
                            refused
  -tier string              Force licensing tier: free|ce|premium|ultimate; omit to detect per server entry
  -ignore-scopes            Skip the scope filter and read_api narrowing; read_api is still the minimum (default false)
  -upload-max-file-size s   Largest local file the upload and file-read tools accept, an import archive
                            included: a byte count, or one with a KB, MB or GB suffix (default 2GB, at most
                            1024GB)

  The GitLab token has no flag, on purpose: a token on a command line is
  visible to every user on the machine through ps and lands in shell history.
  Set GITLAB_TOKEN in the environment, or send it per request in HTTP mode.

 Tool surface
  -tool-surface string      Tool surface: dynamic|meta|individual (default dynamic)
  -capability-surface str   Capability surface: full|minimal (default full)
  -max-listen-streams int   Concurrent subscriptions/listen streams one credential may hold open (default
                            64; 0 removes this ceiling, and the process-wide one of 512 stays). Both
                            transports; a value that is not a whole number of 0 or more warns and keeps
                            the default
  -meta-param-schema str    Meta-tool input schema mode: opaque|compact|full (default opaque)
  -embedded-resources       Embed canonical MCP resource links in get_* tool results (default true)
  -exclude-tools string     Comma-separated tool names, group names or canonical action IDs
                            to exclude, on every surface
  -client-compat string     Per-client response compatibility: auto|off (default auto)
  -language string          Language of the texts the client shows a person (elicitation questions, form
                            field titles, progress messages): en|es (default en). What the model reads,
                            the tool, prompt and resource listings and the logs stay English. Both
                            transports
  -description-substitutions string
                            Rewrite listed descriptions and titles for strict gateway validators:
                            comma-separated old=new pairs, backslash escapes \, \= \\ (default empty)

 Protective modes
  -read-only                Expose only read-only tools (default false)
  -safe-mode                Intercept mutating tools and return a preview instead of executing
  -yolo-mode true|false     Skip the confirmation prompt on destructive actions (default false; overrides AUTOPILOT)

 Authentication (HTTP mode)
  -auth-mode string         Authentication mode: legacy|oauth (default "legacy")
  -public-url string        Externally reachable https origin; required with -auth-mode=oauth
  -oauth-cache-ttl duration OAuth token cache TTL (default %s, min %s, max %s)
  -oauth-client-uid string  Comma-separated GitLab OAuth application uids whose tokens are admitted (default: any)
  -revalidate-interval dur  How often pooled tokens are re-validated against GitLab (default %s; 0 stops the
                            periodic check, but an entry whose credential is older than %s is still rebuilt,
                            which ends any stateful session on it)
  -resource-documentation string
                            https URL published as RFC 9728 resource_documentation (default: this project's OAuth application page)
  -resource-policy-uri string
                            https URL published as RFC 9728 resource_policy_uri (default: omitted)
  -resource-tos-uri string  https URL published as RFC 9728 resource_tos_uri (default: omitted)

 Limits and pooling (HTTP mode)
  -max-http-clients int     Maximum unique (token, GitLab URL) pool entries, not sessions (default %d). The
                            calls held open at once are bounded across the process by its descriptor limit,
                            at %d here, and with -stateless=false the sessions kept at half of that, %d
                            here; no flag moves either
  -pool-idle-timeout dur    Reclaim a pooled credential entry after this long unused, except one with a live subscription (default %s, 0 to disable)
  -action-timeout dur       Cancel an action still running after this long (default 65m, 0 to disable)
  -drain-delay dur          After SIGTERM, answer /health with 503 draining for this long before closing the
                            listener, so a balancer takes the instance out first (default 0: close at once)
  -rate-limit-rps float     Per-credential rate limit on every call that reaches GitLab, plus tools/list on
                            a bucket of its own refilled a tenth as fast. A listing is also charged, in the
                            tools it carries, to one bucket the whole process shares: %d tools a second
                            with %d in hand, not configurable (default 10; 0 disables all of them)
  -rate-limit-burst int     Token-bucket burst size when -rate-limit-rps > 0 (default %d)
  -discovery-rate-limit-rps float
                            Requests a second one client address, an IPv6 one by its /64, may make for the
                            documents served without a credential: both server cards and the RFC 9728
                            metadata, one bucket for the three. A refusal is 429 with Retry-After (default
                            %d; 0 disables it, for a reverse proxy that limits these paths already)
  -discovery-rate-limit-burst int
                            Requests that bucket holds at once, which a hosted client's shared egress
                            address spends first (default %d; 0 disables it)
  -auth-failure-limit int   Failed authentications one address, an IPv6 one by its /64, may produce inside
                            -auth-failure-window before it is blocked for the rest of it (default %d; 0
                            disables this budget). Separately, %d /64s of one IPv6 /48 with a credential
                            refused inside -auth-distinct-token-window block the /48, not configurable
  -auth-failure-window dur  Window the failure budget counts in, and the step the distinct-credential
                            escalation below is built from: one window, then ten, then sixty (default %s;
                            0 disables the failure budget alone, and the escalation steps by the default)
  -auth-distinct-token-limit int
                            Distinct credentials one address, an IPv6 one by its /64, may have refused
                            inside -auth-distinct-token-window before it is blocked, for longer each
                            time (default %d; 0 disables this budget). A person has one token and a
                            fleet behind a NAT has one each, so only a spray produces this count
  -auth-distinct-token-window dur
                            Window the distinct-credential budget counts in (default %s)
  -trusted-origins string   Origins allowed to make cross-origin browser requests ('*' accepts any; empty rejects all)
  -trusted-proxy-header str HTTP header with real client IP (e.g. X-Forwarded-For, X-Real-IP); requires -trusted-proxies
  -trusted-proxies str      Addresses or CIDR ranges of the proxies that header is believed from (e.g. 127.0.0.1,10.0.0.0/8),
                            and unix for the proxy on a unix-socket -http-addr, where a list without it
                            refuses startup; without the two flags every caller on a socket shares one
                            authentication budget

 Telemetry
  -telemetry                Export OpenTelemetry traces, metrics and logs over OTLP (default false)
  -telemetry-identity str   What telemetry records about the caller: none|pseudonymous|full (default none)
  -telemetry-identity-rotation str
                            How long a generated pseudonymisation key lives, e.g. 24h (empty keeps it for the process)
  -telemetry-tool-name str  Whether the tool name and the action are metric dimensions, the two
                            together: auto|on|off (default auto: on for dynamic and meta, off for
                            individual, where ~1000 tools would exhaust the cardinality limit and
                            collapse the long tail; the domain is kept either way)

  Off by default, and it goes to a collector you configure through the
  standard OTEL_EXPORTER_OTLP_* environment; nothing is ever sent anywhere
  else. OTEL_SDK_DISABLED=true vetoes it regardless of the flag. See
  https://docs.jmrp.io/gitlab-mcp-server/operations/telemetry/.

ENVIRONMENT VARIABLES (stdio mode)
  Settings this project defines are read as GITLAB_MCP_<NAME> and under no
  other spelling. The unprefixed spellings were removed in 3.1.0 and are no
  longer read: one still set is named at startup with the variable to rename
  it to, and GITLAB_READ_ONLY, GITLAB_SAFE_MODE or EXCLUDE_TOOLS refuses the
  start, since ignoring it would serve what it withholds.
  GITLAB_URL and GITLAB_TOKEN keep their bare names, and so does every OTEL_*
  variable, which the OpenTelemetry exporters read themselves.

  GITLAB_URL                        GitLab instance URL (default: %s; set for self-managed instances)
  GITLAB_TOKEN                      Personal Access Token (glpat-...)
  GITLAB_MCP_SKIP_TLS_VERIFY        Skip TLS verification: true/false (default false)
  GITLAB_MCP_TOOL_SURFACE           Canonical tool surface: dynamic|meta|individual (default dynamic)
  GITLAB_MCP_CAPABILITY_SURFACE     Resource/prompt surface: full|minimal (default full)
  GITLAB_MCP_META_PARAM_SCHEMA      Meta-tool input schema: opaque|compact|full (default opaque)
  GITLAB_MCP_TIER                   Force licensing tier: free|ce|premium|ultimate; omit to detect it
                                    from the license, then the plans of the namespaces the token
                                    administers, then, on GitLab.com, of the groups it is a member of
  GITLAB_MCP_READ_ONLY              Expose only read-only tools: true/false (default false)
  GITLAB_MCP_SAFE_MODE              Intercept mutating tools and return a preview (default false)
  GITLAB_MCP_EMBEDDED_RESOURCES     Embed canonical MCP resource links in get_* results (default true)
  GITLAB_MCP_EXCLUDE_TOOLS          Comma-separated tool names, group names or canonical action IDs
                                    to exclude, on every surface (default empty)
  GITLAB_MCP_IGNORE_SCOPES          Skip the scope filter and read_api narrowing; read_api is still
                                    the minimum (default false)
  GITLAB_MCP_UPLOAD_MAX_FILE_SIZE   Largest local file the upload and file-read tools accept, an import
                                    archive included: a byte count, or one with a KB, MB or GB suffix
                                    (default 2GB, at most 1024GB)
  GITLAB_MCP_RATE_LIMIT_RPS         Per-credential rate limit on every call that reaches GitLab, plus
                                    tools/list on a bucket refilled a tenth as fast and on the one the
                                    whole process shares (default 0, disabled)
  GITLAB_MCP_RATE_LIMIT_BURST       Token-bucket burst size when the rate limit is on (default 40)
  GITLAB_MCP_STDIO_MAX_LINE_BYTES   Longest stdio message accepted, in bytes (default 4 MiB). Raise it
                                    only for a client that inlines large base64 payloads; a longer line
                                    is refused, not buffered
  GITLAB_MCP_MAX_LISTEN_STREAMS     Concurrent subscriptions/listen streams one credential may hold open
                                    (default 64; 0 disables the per-credential ceiling). Both transports
  GITLAB_MCP_ACTION_TIMEOUT         Cancel an action still running after this long (default 65m, 0
                                    disables). Both transports
  GITLAB_MCP_SESSION_REVALIDATE_INTERVAL
                                    How often a token is read again (default %s; 0 stops the periodic
                                    read). Both transports: a stdio process re-reads its fine-grained
                                    token's grant and the instance version at it, and HTTP mode
                                    re-validates each pooled token at it, where an entry whose
                                    credential is older than %s is still rebuilt at 0
  GITLAB_MCP_ALLOW_PRIVATE_INSTANCES
                                    Permit a private, loopback or CGNAT address as a destination this
                                    server's operator did not choose: an instance a caller named in
                                    GITLAB-URL under --allow-any-gitlab-url, or a redirect hop that left
                                    the configured instance (default false). An address GITLAB_URL named
                                    is never checked; cloud metadata addresses are always refused
  GITLAB_MCP_YOLO_MODE              Skip destructive action confirmation prompts (default false)
  GITLAB_MCP_DESCRIPTION_SUBSTITUTIONS
                                    Rewrite listed descriptions and titles for strict gateway validators:
                                    comma-separated old=new pairs, backslash escapes \, \= \\ (default empty)
  GITLAB_MCP_TELEMETRY              Export OpenTelemetry traces, metrics and logs over OTLP (default false)
  GITLAB_MCP_TELEMETRY_IDENTITY     What telemetry records about the caller: none|pseudonymous|full
                                    (default none)
  GITLAB_MCP_TELEMETRY_IDENTITY_KEY
                                    Secret the pseudonymous policy derives its keys from; environment
                                    only, no flag
  GITLAB_MCP_TELEMETRY_IDENTITY_ROTATION
                                    How long a generated pseudonymisation key lives, e.g. 24h
                                    (default: process lifetime)
  GITLAB_MCP_TELEMETRY_TOOL_NAME    Whether gen_ai.tool.name and gitlab_mcp.action are metric
                                    dimensions, the two together: auto|on|off (default auto)
  GITLAB_MCP_LANGUAGE               Language of the texts the client shows a person (elicitation
                                    questions, form field titles, progress messages): en|es
                                    (default en). Never read from LANG, LC_* or gettext's LANGUAGE.
                                    Both transports
  GITLAB_MCP_LOG_LEVEL              Logging: debug/info/warn/error (default info)
  GITLAB_MCP_PPROF_ADDR             Loopback address for Go's profiling handlers, e.g. 127.0.0.1:6060
                                    (default empty: nothing served). Both transports

ENVIRONMENT VARIABLES (HTTP mode)
  Every HTTP flag that has a variable, above or below, reads it when the flag
  is not passed. Precedence: an explicitly passed flag, then the environment,
  then the built-in default. The variables below have no stdio equivalent:

  GITLAB_MCP_ALLOW_PLAINTEXT_HTTP   Serve plain HTTP on a TCP listener off loopback without TLS (default
                                    true, with a warning): true declares that a proxy terminating TLS
                                    encrypts the hop, so startup says so at INFO; false refuses to start
                                    such a listener (the hardened mode)
  GITLAB_MCP_AUTH_MODE              Authentication mode: legacy|oauth (default legacy)
  GITLAB_MCP_PUBLIC_URL             Externally reachable https origin; required with oauth auth mode
  GITLAB_MCP_TRUSTED_ORIGINS        Origins allowed to make cross-origin browser requests
  GITLAB_MCP_OAUTH_CACHE_TTL        OAuth token cache TTL (default 15m, min 1m, max 2h)
  GITLAB_MCP_OAUTH_CLIENT_UID       Comma-separated GitLab OAuth application uids whose tokens are
                                    admitted (default: any)
  GITLAB_MCP_MAX_HTTP_CLIENTS       Maximum unique (token, GitLab URL) pool entries; not sessions
                                    (default 100)
  GITLAB_MCP_SESSION_TIMEOUT        Idle MCP session timeout; --stateless=false only (default 30m). A session
                                    no client deletes keeps one of the process's session slots until it expires,
                                    and with 0 until its credential's pool entry is evicted
  GITLAB_MCP_POOL_IDLE_TIMEOUT      Reclaim an unused pooled server after this long (default 1h, 0 disables)
  GITLAB_MCP_DRAIN_DELAY            After SIGTERM, answer /health with 503 draining this long before closing
                                    the listener (default 0)
  GITLAB_MCP_AUTH_FAILURE_LIMIT     Failed authentications one address, an IPv6 one by its /64, may
                                    produce inside the failure window before it is blocked (default
                                    %d; 0 disables this budget)
  GITLAB_MCP_AUTH_FAILURE_WINDOW    Window the failure budget counts in, and the step the
                                    distinct-credential escalation is built from (default %s; 0
                                    disables the failure budget alone, and the escalation steps by
                                    the default)
  GITLAB_MCP_AUTH_DISTINCT_TOKEN_LIMIT
                                    Distinct credentials one address, an IPv6 one by its /64, may have
                                    refused inside the distinct-credential window before it is
                                    blocked, for longer each time (default %d; 0 disables this budget)
  GITLAB_MCP_AUTH_DISTINCT_TOKEN_WINDOW
                                    Window the distinct-credential budget counts in (default %s)
  GITLAB_MCP_DISCOVERY_RATE_LIMIT_RPS
                                    Requests a second one client address, an IPv6 one by its /64, may
                                    make for both server cards and the RFC 9728 metadata, one bucket for
                                    the three (default %d; 0 disables it)
  GITLAB_MCP_DISCOVERY_RATE_LIMIT_BURST
                                    Requests that bucket holds at once (default %d; 0 disables it)

JSON CONFIGURATION EXAMPLES

  VS Code / GitHub Copilot (.vscode/mcp.json):
  {
    "servers": {
      "gitlab": {
        "type": "stdio",
        "command": "/usr/local/bin/gitlab-mcp-server",
        "env": {
          "GITLAB_URL": "https://gitlab.example.com",
          "GITLAB_TOKEN": "glpat-your-token",
          "GITLAB_MCP_SKIP_TLS_VERIFY": "true",
          "GITLAB_MCP_TOOL_SURFACE": "dynamic"
        }
      }
    }
  }

  OpenCode (opencode.json):
  {
    "mcp": {
      "gitlab": {
        "type": "local",
        "command": ["/usr/local/bin/gitlab-mcp-server"],
        "enabled": true,
        "environment": {
          "GITLAB_URL": "https://gitlab.example.com",
          "GITLAB_TOKEN": "glpat-your-token"
        }
      }
    }
  }

  Every other client: https://docs.jmrp.io/gitlab-mcp-server/install/clients/

  HTTP mode behind a reverse proxy on this machine (single GitLab instance):
  gitlab-mcp-server --http --gitlab-url=https://gitlab.example.com --http-addr=127.0.0.1:8080

  HTTP mode with no instance published (loopback only; clients send GITLAB-URL per request):
  gitlab-mcp-server --http --allow-any-gitlab-url --http-addr=127.0.0.1:8080
`, version, commit,
		projectAuthor, projectDepartment, projectRepository,
		// In the order the grouped FLAGS block prints them: Transport, then
		// Authentication, then Limits and pooling. Reordering a group above
		// means reordering these, which the vet check catches when the types
		// stop lining up and a reader catches when they do not.
		config.DefaultSessionTimeout,
		config.DefaultOAuthCacheTTL, config.MinOAuthCacheTTL, config.MaxOAuthCacheTTL,
		config.DefaultRevalidateInterval, serverpool.DefaultMaxCredentialAge,
		config.DefaultMaxHTTPClients, processHeldRequests.limit, processStatefulSessions.limit,
		config.DefaultPoolIdleTimeout,
		tenancy.CatalogProcessRate, tenancy.CatalogProcessBurst,
		config.DefaultRateLimitBurst,
		config.DefaultDiscoveryRateLimitRPS, config.DefaultDiscoveryRateLimitBurst,
		config.DefaultAuthFailureLimit, networkFailingPrefixes, config.DefaultAuthFailureWindow,
		config.DefaultAuthDistinctTokenLimit, config.DefaultAuthDistinctWindow,
		config.DefaultGitLabURL,
		// The revalidation interval's default and the pool's credential
		// ceiling, in the stdio block since stdio reads the setting (issue
		// 1171).
		config.DefaultRevalidateInterval, serverpool.DefaultMaxCredentialAge,
		// The ENVIRONMENT block names the same four budgets and the discovery
		// documents' bucket again, because a reader who arrived at a variable
		// rather than at its flag is owed the default there too.
		config.DefaultAuthFailureLimit, config.DefaultAuthFailureWindow,
		config.DefaultAuthDistinctTokenLimit, config.DefaultAuthDistinctWindow,
		config.DefaultDiscoveryRateLimitRPS, config.DefaultDiscoveryRateLimitBurst)
}

// run starts the MCP server with OS signal handling for graceful shutdown.
// Pass a non-nil [httpConfig] for HTTP mode; nil selects stdio mode.
func run(hcfg *httpConfig) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runWithContext(ctx, hcfg)
}

// resolveToolSurfaceForTelemetry answers which surface this process will serve,
// early enough for telemetry to size its metric label space by it.
//
// An unparseable value falls back to the default surface rather than failing:
// the mode's own startup validates the same input a moment later and reports it
// properly, and telemetry sized for the wrong surface is a worse failure than a
// duplicate error message is a cost.
func resolveToolSurfaceForTelemetry(hcfg *httpConfig) string {
	surfaceInput := config.Getenv("TOOL_SURFACE")
	// The flag wins and the environment fills in behind it, which is the same
	// precedence the HTTP env overlay applies later. Reading the flag alone
	// made TOOL_SURFACE exported into an HTTP deployment's environment
	// invisible here while the overlay honored it.
	if hcfg != nil && hcfg.toolSurface != "" {
		surfaceInput = hcfg.toolSurface
	}
	surface, err := config.ParseToolSurface(surfaceInput)
	if err != nil {
		return config.ToolSurfaceDynamic
	}
	return config.EffectiveToolSurface(surface)
}

// hostsOf extracts the hostnames a set of instance URLs names, dropping
// whatever does not parse: an unparseable URL fails elsewhere with a message,
// and this list only bounds a metric label.
func hostsOf(urls []string) []string {
	hosts := make([]string, 0, len(urls))
	for _, raw := range urls {
		if parsed, err := url.Parse(strings.TrimSpace(raw)); err == nil && parsed.Hostname() != "" {
			hosts = append(hosts, parsed.Hostname())
		}
	}
	return hosts
}

// metricHostsFor decides which GitLab hosts the http.client metric may name.
//
// Declared per mode, because the modes disagree about who chooses the instance:
// stdio and a pinned HTTP deployment serve a known list, while the
// free-selection mode serves whatever a caller names, which is exactly what
// must not become a metric label. See [mcpotel.SetMetricServerAddresses].
//
// It is a function of its two inputs rather than a switch inside startup for
// one reason: a decision taken in the middle of starting a server is asserted
// by nothing, and five mutants of that switch survived the whole suite. Free
// selection returns no host at all, which the setter stores as an empty set and
// reads back exactly like the unset one it used to leave behind.
//
// Written as a chain of returns rather than a tagless switch, whose case
// expressions carry no statement counter for the mutation gate to see.
func metricHostsFor(hcfg *httpConfig, envURL string) []string {
	if hcfg != nil && len(hcfg.gitlabURLs) > 0 {
		return hostsOf(hcfg.gitlabURLs)
	}
	if envURL != "" {
		// The instance stdio was configured with, and in HTTP mode the one the
		// env overlay pins the deployment to the way the flag does, so it
		// declares the metric's host the same way too.
		return hostsOf([]string{envURL})
	}
	if hcfg != nil {
		// Free selection: callers choose the instance, so no host is declared
		// and every one lands on the metric as the other bucket.
		return nil
	}
	return hostsOf([]string{config.DefaultGitLabURL})
}

// runWithContext dispatches to HTTP or stdio mode depending on hcfg.
// A non-nil hcfg starts the HTTP server using CLI-flag configuration
// (no GITLAB_TOKEN required). A nil hcfg starts stdio mode using
// environment-variable configuration (GITLAB_TOKEN required).
func runWithContext(ctx context.Context, hcfg *httpConfig) error {
	// First of all, before telemetry and before either transport, so that a
	// profile of startup can be taken while startup is happening; and refused
	// here, at startup, when the address is not loopback, because the failure
	// mode of a profile listener on the network is a copy of the process's
	// memory handed to whoever asks. See pprof.go.
	profiles, pprofErr := startPprofListener(ctx, pprofListenAddr())
	if pprofErr != nil {
		return pprofErr
	}
	defer profiles.stop()

	// One place for both transports, because telemetry is a property of the
	// process rather than of how it is spoken to, and because a second copy of
	// this would eventually disagree with the first about shutdown ordering.
	//
	// Shutdown runs on context.WithoutCancel: by the time it fires, ctx is
	// usually already cancelled by the signal that started the shutdown, and
	// passing a cancelled context to the exporters would discard the very
	// batch describing why the process is stopping.
	// The provider itself is not needed here: the server card reads the
	// snapshot the package publishes, so what this call site keeps is only the
	// stop function.
	// The surface the process will serve, resolved from the inputs the mode
	// really uses: HTTP takes it from its flags, stdio from the environment.
	// The auto tool-name policy decides per surface, and reading TOOL_SURFACE
	// here regardless of mode gave an HTTP deployment started with
	// --tool-surface=individual the dynamic default's decision.
	// A refusal is an identity setting telemetry cannot use, and ends the
	// start on either transport before it reads anything else (register row
	// IDN-009, issue 957); nothing was started, so there is nothing to stop.
	_, stopTelemetry, telemetryRefusal := startTelemetry(ctx, version, resolveToolSurfaceForTelemetry(hcfg))
	if telemetryRefusal != nil {
		return telemetryRefusal
	}

	mcpotel.SetMetricServerAddresses(metricHostsFor(hcfg, os.Getenv("GITLAB_URL")))
	// After the declaration above, which decides the addresses the upstream
	// count is kept and published under: no request has been sent before it.
	observeUpstreamRequests()
	// The routes a GitLab call's span may name are the ones the binary's own
	// table carries, each a template with no identifier in it, so the span
	// says which endpoint was called without saying which project or file.
	mcpotel.SetRouteTemplates(actiongrants.Table().RouteTemplate)

	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), telemetryShutdownTimeout)
		defer cancel()
		stopTelemetry(shutdownCtx)
	}()

	if hcfg != nil {
		return runHTTP(ctx, hcfg)
	}
	return runStdio(ctx)
}

// telemetryShutdownTimeout bounds the final flush.
//
// It is the caller's context that bounds Shutdown at the provider level (the
// SDK's own 30s default applies per export, not to the whole drain), so without
// a deadline here a collector that accepts a connection and then stalls would
// hold the process open. Five seconds is long enough for a local collector to
// take a last batch and short enough that a person pressing Ctrl-C sees the
// process exit.
const telemetryShutdownTimeout = 5 * time.Second

// runHTTP validates HTTP flags, builds a [config.Config] from them, and
// starts the HTTP server. No GITLAB_TOKEN is needed; each client provides
// its own token per-request via PRIVATE-TOKEN or Authorization: Bearer headers.
// The GitLab URL can be fixed globally via --gitlab-url, or selected per
// request via the GITLAB-URL header when no global URL is configured. At least
// one URL source must be available for each request.
func runHTTP(ctx context.Context, hcfg *httpConfig) error {
	// Environment sits between the explicitly passed flags and the built-in
	// defaults. It runs before URL normalization and surface/tier resolution so
	// those see the final values, and it never touches a flag the operator
	// passed.
	overlay, overlayErr := config.LoadHTTPEnvOverlay()
	if overlayErr != nil {
		return fmt.Errorf("loading environment configuration: %w", overlayErr)
	}
	applyHTTPEnvOverlay(hcfg, overlay)

	if err := normalizeFixedGitLabURL(hcfg); err != nil {
		return err
	}
	if err := requireInstanceAllowList(hcfg); err != nil {
		return err
	}
	if hcfg.httpIdleTimeout < 0 {
		return fmt.Errorf("invalid --http-idle-timeout %s: must be non-negative", hcfg.httpIdleTimeout)
	}
	if err := parseSocketMode(hcfg); err != nil {
		return err
	}

	toolSurface, err := config.ParseToolSurface(hcfg.toolSurface)
	if err != nil {
		return fmt.Errorf("parse tool surface: %w", err)
	}
	tier, tierExplicit, err := resolveHTTPTier(hcfg)
	if err != nil {
		return err
	}
	cfg := configFromHTTPFlags(hcfg, toolSurface, tier, tierExplicit)
	if validationErr := validateHTTPRuntimeConfig(cfg); validationErr != nil {
		return validationErr
	}
	if listenerErr := validateTrustedProxyListener(hcfg.addr, cfg); listenerErr != nil {
		return listenerErr
	}
	// After the TLS pair was validated, so a certificate named here is one
	// the listener will serve, and before the bind, so a listener that fails
	// to come up is still described as the one the operator asked for, and a
	// refused one is never bound.
	if plaintextErr := checkPlaintextListener(ctx, hcfg.addr, cfg.TLSCertFile, hcfg.plaintextHTTP); plaintextErr != nil {
		return plaintextErr
	}
	// The description-substitution knob is parsed here so a typo in it fails
	// startup with a clear message; createServer parses it again per pool
	// entry, but that build happens hours later, on somebody's request.
	if _, substErr := gatewaycompat.FromEnv(); substErr != nil {
		return substErr
	}

	toolutil.SetUploadConfig(cfg.UploadMaxFileSize)
	toolutil.SetActionTimeout(cfg.ActionTimeout)
	toolutil.EnableEmbeddedResources(cfg.EmbeddedResources)

	return serveHTTP(ctx, cfg, hcfg.addr, hcfg.httpIdleTimeout)
}

// normalizeFixedGitLabURL canonicalizes every published instance and elects
// the first as the deployment default.
//
// One instance is the shape this has always had; the list is what lets a
// single oauth deployment serve gitlab.com and a self-managed instance at
// once without reopening the hole a free-form GITLAB-URL header would be —
// see [serverpool.ResolveRequestOptionsFor].
func normalizeFixedGitLabURL(hcfg *httpConfig) error {
	// Both fields are inputs, not just outputs. The flag parser fills the
	// list, but a caller that predates it — a test, anything constructing
	// httpConfig directly — sets the singular field, and reading only the
	// list there silently DISCARDS the URL along with its validation: an
	// unusable --gitlab-url stopped being rejected and the server started
	// anyway, serving nothing anyone configured.
	configured := hcfg.gitlabURLs
	if len(configured) == 0 && strings.TrimSpace(hcfg.gitlabURL) != "" {
		configured = []string{hcfg.gitlabURL}
	}
	// Validated here rather than by NormalizeGitLabURLs alone, whose errors
	// name the GITLAB-URL *header*: the operator is looking at a flag, and
	// being told a header is wrong sends them to the wrong file.
	for _, candidate := range configured {
		if err := validateFixedGitLabURL(candidate); err != nil {
			return err
		}
	}
	normalized, err := serverpool.NormalizeGitLabURLs(configured)
	if err != nil {
		return fmt.Errorf("--gitlab-url is not a valid URL: %w", err)
	}
	hcfg.gitlabURLs = normalized
	if len(normalized) == 0 {
		hcfg.gitlabURL = ""
		return nil
	}
	hcfg.gitlabURL = normalized[0]
	return nil
}

// requireInstanceAllowList refuses to start an HTTP deployment that names no
// GitLab instance.
//
// # Why this is a startup failure rather than a default
//
// With no --gitlab-url, [serverpool.ResolveRequestOptionsFor] treated the
// GITLAB-URL header as a free choice, and admission did not compensate: the
// credential probe runs against the host the CALLER named, and reports a
// rejection only on an explicit 401 or 403, failing open on everything else.
// So a caller pointing the header at a host of their own was admitted with any
// string as a token, and every tool then executed against that host — which
// makes an unauthenticated request-forgery pivot out of a server nobody
// misconfigured, since this was the shipped default and the container CMD
// names no instance either. The reflection is not blind: a read returns the
// upstream body to the caller in both content and structuredContent.
//
// The shape of the refusal is the one --auth-mode=oauth already uses for a
// missing --public-url. A deployment that has not said which GitLab it serves
// has not been configured, and guessing on its behalf is what produced the
// hole.
//
// The escape hatch exists for the single-user local deployment where the
// operator IS the caller, so it is admitted only on a listener nobody else can
// reach — see [listenerIsHostLocal]. Anywhere else it reproduces the whole
// vulnerability above, on purpose and reachably, which is what the sentence it
// used to print said and did not enforce.
func requireInstanceAllowList(hcfg *httpConfig) error {
	if len(hcfg.gitlabURLs) > 0 || strings.TrimSpace(hcfg.gitlabURL) != "" {
		return nil
	}
	if !hcfg.allowAnyGitLabURL {
		return errors.New(
			"--gitlab-url is required in HTTP mode: name the instance (or instances) this deployment serves. " +
				"Without one, a GITLAB-URL header selects any host, the token is verified against that same host, " +
				"and every tool call is made from this server to wherever the caller pointed it. " +
				"Pass --allow-any-gitlab-url to accept that for a single-user local deployment",
		)
	}
	if !listenerIsHostLocal(hcfg.addr) {
		return fmt.Errorf(
			"--allow-any-gitlab-url names no instance and --http-addr %q is reachable from the network: "+
				"every caller could then name any host in the GITLAB-URL header, this server would make requests to it "+
				"with whatever token that caller supplied, and the responses would be returned to them. "+
				"Bind a loopback address or a unix socket to keep the hatch, or name the instance with --gitlab-url",
			hcfg.addr,
		)
	}
	slog.Warn("--allow-any-gitlab-url is set and no instance is published: any caller may name any host in the GITLAB-URL header, " +
		"this server will make requests to it with whatever token the caller supplies, and the responses are returned to the caller. " +
		"The listener is host-local, so that caller is somebody with an account on this machine")
	return nil
}

// listenerIsHostLocal reports whether an address binds a listener no other
// machine can open a connection to.
//
// A loopback address is the plain case. A unix socket qualifies too, and for a
// stronger reason than a port does: it resolves to a file rather than a name,
// so no remote peer can reach it at all, and --http-socket-mode decides which
// local principals may. A wildcard bind is the one that matters here, because
// it is what the container CMD does and what the flag's own warning was about.
//
// A name is judged by what it resolves to and never by the name itself.
// `localhost` is loopback by convention rather than by rule: a host whose
// /etc/hosts maps it elsewhere binds elsewhere, and the hatch would then be
// open to the network under a name that reads local. Resolving is what
// net.Listen does with the same string a moment later, so this asks the
// question the bind will answer. Every address it resolves to must be
// loopback, and a name that resolves to none is refused: this decides whether
// to open a request-forgery proxy, so not knowing is a no.
//
// It cannot see a port publication. A container binding 0.0.0.0 and published
// with `-p 127.0.0.1:8080:8080` is host-local in fact and is refused anyway,
// since nothing inside the process distinguishes it from the same container
// published on every interface. Such a deployment names its instance with
// --gitlab-url, which is what every other container deployment does.
func listenerIsHostLocal(addr string) bool {
	if isUnixSocketAddr(addr) {
		return true
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return false
	}
	if parsed, parseErr := netip.ParseAddr(host); parseErr == nil {
		return parsed.IsLoopback()
	}
	resolved, lookupErr := lookupHost(host)
	if lookupErr != nil || len(resolved) == 0 {
		return false
	}
	for _, address := range resolved {
		if !address.IsLoopback() {
			return false
		}
	}
	return true
}

// lookupHost is the resolver [listenerIsHostLocal] asks, as a variable so a
// test can answer for a name without depending on the machine's /etc/hosts.
var lookupHost = net.LookupIP

// validateFixedGitLabURL rejects a --gitlab-url value with a message naming
// the flag the operator actually typed.
func validateFixedGitLabURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("--gitlab-url is not a valid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("--gitlab-url must use http:// or https:// scheme, got %q", u.Scheme)
	}
	if u.Host == "" {
		return errors.New("--gitlab-url must include a host")
	}
	return nil
}

// resolveHTTPTier resolves the --tier flag into a tier and an explicit flag.
// When --tier is unset the tier is detected per pool entry (explicit=false).
func resolveHTTPTier(hcfg *httpConfig) (edition.Tier, bool, error) {
	if !hcfg.tierSet || strings.TrimSpace(hcfg.tier) == "" {
		return edition.Free, false, nil
	}
	tier, explicit, err := config.ParseTierFlag(hcfg.tier)
	if err != nil {
		return edition.Free, false, fmt.Errorf("invalid --tier: %w", err)
	}
	return tier, explicit, nil
}

func configFromHTTPFlags(hcfg *httpConfig, toolSurface string, tier edition.Tier, tierExplicit bool) *config.Config {
	return &config.Config{
		GitLabURL:              hcfg.gitlabURL,
		GitLabURLs:             hcfg.gitlabURLs,
		SkipTLSVerify:          hcfg.skipTLSVerify,
		ToolSurface:            toolSurface,
		CapabilitySurface:      hcfg.capabilitySurface,
		Tier:                   tier,
		TierExplicit:           tierExplicit,
		ReadOnly:               hcfg.readOnly,
		SafeMode:               hcfg.safeMode,
		EmbeddedResources:      hcfg.embeddedResources,
		ExcludeTools:           config.ParseCSV(hcfg.excludeTools),
		IgnoreScopes:           hcfg.ignoreScopes,
		MaxHTTPClients:         hcfg.maxHTTPClients,
		SessionTimeout:         hcfg.sessionTimeout,
		RevalidateInterval:     hcfg.revalidateInterval,
		PoolIdleTimeout:        hcfg.poolIdleTimeout,
		ActionTimeout:          hcfg.actionTimeout,
		DrainDelay:             hcfg.drainDelay,
		Stateless:              hcfg.stateless,
		JSONResponse:           hcfg.jsonResponse,
		MaxRequestBodyBytes:    hcfg.maxRequestBodyBytes,
		UploadMaxFileSize:      hcfg.uploadMaxFileSize,
		Language:               hcfg.language,
		AuthMode:               hcfg.authMode,
		PublicURL:              hcfg.publicURL,
		ResourceDocumentation:  hcfg.resourceDocumentation,
		ResourcePolicyURI:      hcfg.resourcePolicyURI,
		ResourceTermsURI:       hcfg.resourceTermsURI,
		OAuthCacheTTL:          hcfg.oauthCacheTTL,
		OAuthClientUIDs:        config.ParseCSV(hcfg.oauthClientUID),
		TrustedProxyHeader:     hcfg.trustedProxyHeader,
		TrustedProxies:         commaSeparated(hcfg.trustedProxies),
		TrustedOrigins:         buildTrustedOrigins(hcfg.trustedOrigins, hcfg.publicURL),
		RateLimitRPS:           hcfg.rateLimitRPS,
		AuthFailureLimit:       hcfg.authFailureLimit,
		AuthFailureWindow:      hcfg.authFailureWindow,
		AuthDistinctTokenLimit: hcfg.authDistinctLimit,
		AuthDistinctWindow:     hcfg.authDistinctWindow,
		RateLimitBurst:         hcfg.rateLimitBurst,
		MetaParamSchema:        hcfg.metaParamSchema,
		TLSCertFile:            hcfg.tlsCert,
		TLSKeyFile:             hcfg.tlsKey,
		SocketMode:             hcfg.socketModeParsed,
		// The discovery documents' bucket (RTC-008), which only this mode has.
		DiscoveryRateLimitRPS:   hcfg.discoveryRateLimitRPS,
		DiscoveryRateLimitBurst: hcfg.discoveryRateLimitBurst,
	}
}

func validateHTTPRuntimeConfig(cfg *config.Config) error {
	if err := validateHTTPAuthConfig(cfg); err != nil {
		return err
	}
	if err := validateHTTPSurfaceConfig(cfg); err != nil {
		return err
	}
	if err := validateHTTPDurationConfig(cfg); err != nil {
		return err
	}
	if err := validateTLSFiles(cfg); err != nil {
		return err
	}
	if rateErr := toolutil.ValidateRateLimit(cfg.RateLimitRPS, cfg.RateLimitBurst); rateErr != nil {
		return fmt.Errorf("--rate-limit-rps/--rate-limit-burst: %w", rateErr)
	}
	if err := validateHTTPPoolAndRateBounds(cfg); err != nil {
		return err
	}
	// A malformed trusted origin must fail startup, not be silently dropped:
	// a deployment believing an origin is trusted when it is not is worse
	// than one that rejects it loudly. AddTrustedOrigin is the same check the
	// middleware applies later, so acceptance here guarantees it there.
	probe := http.NewCrossOriginProtection()
	for _, origin := range cfg.TrustedOrigins {
		if origin == "*" {
			continue // the accept-any wildcard, handled in the middleware
		}
		if err := probe.AddTrustedOrigin(origin); err != nil {
			return fmt.Errorf("--trusted-origins entry %q: %w", origin, err)
		}
	}
	if cfg.MaxRequestBodyBytes < 0 {
		return fmt.Errorf("--max-request-body-bytes must be >= 0, got %d", cfg.MaxRequestBodyBytes)
	}
	return validateTrustedProxyConfig(cfg)
}

// validateHTTPPoolAndRateBounds applies the documented ceilings on the flags
// that size a deployment.
//
// Stdio reaches them through (*config.Config).validate, which HTTP mode does
// not run: it builds its configuration from flags and validates what it knows
// about. The bounds were therefore published and unenforced on the transport
// they were written for, and the two ways that showed were both silent.
// `--max-http-clients=0` did not fail, it fell back to the pool's own default
// of 100, so an operator who meant "no limit" got a limit and no message
// saying so. And a value above the ceiling was taken literally, which is the
// one direction where the number decides how much memory the process may
// hold. The environment spelling of the same setting already refused a
// non-positive value, so this is also what makes the two spellings agree.
func validateHTTPPoolAndRateBounds(cfg *config.Config) error {
	if cfg.MaxHTTPClients <= 0 {
		return fmt.Errorf("--max-http-clients must be positive, got %d", cfg.MaxHTTPClients)
	}
	if cfg.MaxHTTPClients > config.MaxHTTPClients {
		return fmt.Errorf("--max-http-clients %d exceeds maximum of %d", cfg.MaxHTTPClients, config.MaxHTTPClients)
	}
	if cfg.RateLimitRPS > config.MaxRateLimitRPS {
		return fmt.Errorf("--rate-limit-rps %g exceeds maximum of %g", cfg.RateLimitRPS, float64(config.MaxRateLimitRPS))
	}
	if err := validateAuthBudgetBounds(cfg); err != nil {
		return err
	}
	if cfg.RateLimitBurst > config.MaxRateLimitBurst {
		return fmt.Errorf("--rate-limit-burst %d exceeds maximum of %d", cfg.RateLimitBurst, config.MaxRateLimitBurst)
	}
	return validateDiscoveryRateBounds(cfg)
}

// validateTrustedProxyConfig holds the two proxy flags to each other.
//
// A header without a list of who may set it is a header anybody may set, and
// with it the address a caller's failures are charged to: that is the whole
// key of the per-address budget, handed to the caller. A list without a header
// names proxies whose word is never asked for. Both are refused at startup
// rather than left to mean something the operator did not write, and a list
// entry that is not an address, a range or unix is refused for the same
// reason. The first refusal's remedy names unix beside addresses, because on
// a unix-socket listener a list of addresses alone is the pairing
// [validateTrustedProxyListener] refuses next.
func validateTrustedProxyConfig(cfg *config.Config) error {
	header := strings.TrimSpace(cfg.TrustedProxyHeader)
	if header != "" && len(cfg.TrustedProxies) == 0 {
		return errors.New("--trusted-proxy-header names a header nobody is trusted to set: pass --trusted-proxies with the addresses or CIDR ranges of the proxies that reach this listener (unix for the proxy on a unix-socket --http-addr), or drop the header")
	}
	if header == "" && len(cfg.TrustedProxies) > 0 {
		return errors.New("--trusted-proxies names proxies whose header is never read: pass --trusted-proxy-header with the header they set, or drop the list")
	}
	if _, err := parseTrustedProxies(cfg.TrustedProxies); err != nil {
		return fmt.Errorf("--trusted-proxies: %w", err)
	}
	return nil
}

func validateHTTPAuthConfig(cfg *config.Config) error {
	if cfg.AuthMode == "" {
		cfg.AuthMode = "legacy"
	}
	if cfg.AuthMode != "legacy" && cfg.AuthMode != "oauth" {
		return fmt.Errorf("--auth-mode must be 'legacy' or 'oauth', got %q", cfg.AuthMode)
	}
	// Checked in both modes: these are published the moment oauth is enabled,
	// and an operator who sets them while running legacy should hear about a
	// bad value now rather than the first time they switch.
	for _, link := range []struct{ flag, value string }{
		{"--resource-documentation", cfg.ResourceDocumentation},
		{"--resource-policy-uri", cfg.ResourcePolicyURI},
		{"--resource-tos-uri", cfg.ResourceTermsURI},
	} {
		if err := config.ValidateMetadataURL(link.flag, link.value); err != nil {
			return err
		}
	}
	if err := refuseNonPositiveOAuthCacheTTL(cfg.OAuthCacheTTL); err != nil {
		return err
	}
	if cfg.AuthMode != "oauth" {
		// In legacy mode --public-url is optional, but when set it now has
		// an effect (its origin seeds the trusted-origins list), so a
		// malformed value must still be rejected rather than silently
		// producing no trusted origin.
		if cfg.PublicURL != "" {
			return config.ValidatePublicURL(cfg.PublicURL)
		}
		return nil
	}
	instances := cfg.InstanceURLs()
	if len(instances) == 0 {
		return errors.New("--auth-mode=oauth requires --gitlab-url")
	}
	// EVERY published instance, not just the first. The bearer token is
	// forwarded to whichever instance the request selected, so checking only
	// cfg.GitLabURL would let `--gitlab-url=https://a --gitlab-url=http://b`
	// start and then put a live credential on the wire in cleartext for every
	// request that names b (CWE-319). One cleartext instance in the list is
	// exactly as bad as a cleartext deployment.
	// Skipping certificate verification defeats the same protection https is
	// required for. OAuth 2.1 section 7.1.3.2 states that "the client MUST
	// validate the TLS certificate chain when making requests to protected
	// resources", and in the upstream leg this server is that client, carrying
	// the end user's bearer on every call: with verification off, any host that
	// can answer for the address is handed a live credential. Refusing an http
	// instance while allowing an unverified https one would be a distinction
	// without a difference.
	//
	// A private or self-signed certificate does not need this flag. Install the
	// CA in the OS trust store, or point SSL_CERT_FILE at a bundle, which is
	// the container answer. Note that SSL_CERT_FILE replaces the default root
	// pool process-wide, so give it a bundle rather than a bare leaf
	// certificate.
	if cfg.SkipTLSVerify {
		for _, instance := range instances {
			if !config.IsLoopbackGitLabURL(instance) {
				return fmt.Errorf(
					"--auth-mode=oauth refuses --skip-tls-verify for %q: bearer tokens are forwarded to the instance on every call, and an unverified certificate lets any host answering that address collect them. Install the CA in the system trust store, or set SSL_CERT_FILE to a CA bundle. --skip-tls-verify remains available for loopback instances and in legacy mode",
					instance,
				)
			}
		}
	}
	for _, instance := range instances {
		if err := config.ValidateOAuthGitLabURL(instance); err != nil {
			return err
		}
	}
	if err := config.ValidatePublicURL(cfg.PublicURL); err != nil {
		return err
	}
	return validateOAuthCacheTTL(cfg.OAuthCacheTTL)
}

// refuseNonPositiveOAuthCacheTTL refuses a TTL of zero or less, in either
// authentication mode, as its variable is refused (register row ADM-005,
// issue 958).
//
// A zero is not a TTL an operator could mean: the verifier stamps the TTL into
// every token's expiration, so a token cached for no time expires as it is
// verified and every request carrying it is refused. This used to let a zero
// or a negative value through, and [oauthCacheTTL] replaced it with the
// default and a warning, so the deployment ran at 15 minutes that no page
// described (D7 of the 2026-09 documentation audit). That replacement stays
// for a Config no validation saw.
//
// Legacy mode verifies no OAuth token and is refused the zero all the same,
// because the HTTP overlay refuses GITLAB_MCP_OAUTH_CACHE_TTL=0 whatever the
// mode: a flag that let it through there would read the zero apart from its
// variable, which is what F-34 recorded. The range is a property of the TTL
// in use, and only oauth mode checks it ([validateOAuthCacheTTL]), for the
// flag and the variable alike.
func refuseNonPositiveOAuthCacheTTL(ttl time.Duration) error {
	if ttl > 0 {
		return nil
	}
	return fmt.Errorf("--oauth-cache-ttl must be positive, got %s: it is the lifetime the verifier stamps into every token, from %s to %s",
		ttl, config.MinOAuthCacheTTL, config.MaxOAuthCacheTTL)
}

// validateOAuthCacheTTL bounds the TTL oauth mode uses. A zero or a negative
// one never reaches it from validateHTTPAuthConfig, which
// [refuseNonPositiveOAuthCacheTTL] refused first, and is below the minimum
// here too.
func validateOAuthCacheTTL(ttl time.Duration) error {
	if ttl < config.MinOAuthCacheTTL {
		return fmt.Errorf("--oauth-cache-ttl %s is below minimum of %s", ttl, config.MinOAuthCacheTTL)
	}
	if ttl > config.MaxOAuthCacheTTL {
		return fmt.Errorf("--oauth-cache-ttl %s exceeds maximum of %s", ttl, config.MaxOAuthCacheTTL)
	}
	return nil
}

func validateHTTPSurfaceConfig(cfg *config.Config) error {
	switch cfg.MetaParamSchema {
	case "":
		cfg.MetaParamSchema = config.DefaultMetaParamSchema
	case config.MetaParamSchemaOpaque, config.MetaParamSchemaCompact, config.MetaParamSchemaFull:
	default:
		return fmt.Errorf("--meta-param-schema must be one of %q, %q, %q, got %q",
			config.MetaParamSchemaOpaque, config.MetaParamSchemaCompact, config.MetaParamSchemaFull, cfg.MetaParamSchema)
	}
	switch cfg.CapabilitySurface {
	case "":
		cfg.CapabilitySurface = config.DefaultCapabilitySurface
	case config.CapabilitySurfaceFull, config.CapabilitySurfaceMinimal:
	default:
		return fmt.Errorf("--capability-surface must be %q or %q, got %q",
			config.CapabilitySurfaceFull, config.CapabilitySurfaceMinimal, cfg.CapabilitySurface)
	}
	return nil
}

// validateHTTPDurationConfig holds the duration flags to the range their
// variables accept: from 0, which turns each setting off, to its maximum.
//
// A negative --session-timeout, --revalidate-interval or --pool-idle-timeout is
// refused rather than read as off, since zero already says that and a minus
// sign is a typo, and because the variable of each refuses one: the three used
// to let it through to readers that take anything not positive as off, the
// session timeout's without the warning its zero writes (issue 1171, Q16 of its
// triage). The action timeout and the drain delay refused one already.
func validateHTTPDurationConfig(cfg *config.Config) error {
	for _, d := range []struct {
		flag  string
		value time.Duration
		max   time.Duration
	}{
		{"--session-timeout", cfg.SessionTimeout, config.MaxSessionTimeout},
		{"--revalidate-interval", cfg.RevalidateInterval, config.MaxRevalidateInterval},
		{"--pool-idle-timeout", cfg.PoolIdleTimeout, config.MaxPoolIdleTimeout},
	} {
		if d.value < 0 {
			return fmt.Errorf("%s must not be negative, got %s (0 turns it off)", d.flag, d.value)
		}
		if d.value > d.max {
			return fmt.Errorf("%s %s exceeds maximum of %s", d.flag, d.value, d.max)
		}
	}
	if cfg.ActionTimeout < 0 || cfg.ActionTimeout > config.MaxActionTimeout {
		return fmt.Errorf("--action-timeout %s is outside 0 (disabled) to %s", cfg.ActionTimeout, config.MaxActionTimeout)
	}
	if cfg.DrainDelay < 0 || cfg.DrainDelay > config.MaxDrainDelay {
		return fmt.Errorf("--drain-delay %s is outside 0 to %s", cfg.DrainDelay, config.MaxDrainDelay)
	}
	return nil
}

type serverSurfaceRegistration struct {
	metaSchemaRoutes map[string]toolutil.ActionMap
	surfaceCatalog   *actioncatalog.Catalog
	// excludedActions are the canonical action IDs --exclude-tools removed,
	// resolved against the unfiltered catalog. Carried out of here because the
	// resource and subscription surfaces must apply the same narrowing, and
	// surfaceCatalog cannot answer the question: on the individual surface it
	// is already the filtered catalog, so asking it would return nothing.
	excludedActions []string
	// metaActionKeys and withheld are, on the meta surface, every action
	// argument the tier's meta tools answer to, mapped to its canonical ID,
	// and what the session's configuration withheld from their groups, which
	// together answer a call naming a withheld action with its cause rather
	// than as a value outside the tool's enum (issue 1282). Nil on the other
	// two surfaces: the dynamic registry holds its own record, and an
	// individual tool withheld is a tool never registered.
	metaActionKeys map[string]map[string]string
	withheld       *actioncatalog.Withheld
}

// runStdio loads configuration from environment variables (GITLAB_TOKEN
// required) and serves the stdio transport, with everything that needs GitLab
// running alongside a server that is already answering.
//
// The order is the whole point. A stdio client has no way to observe that the
// process is not reading its pipe yet, so it writes initialize the instant it
// has spawned the binary and writes it again when nothing comes back; the
// second one is refused as a duplicate and the connection dies. Loading
// configuration and building the GitLab client are local and cost microseconds,
// and the server shell needs nothing else, so the transport is connected next.
// The connectivity probe, the tier detection, the scope detection and the
// catalog registration then run on their own goroutine behind the readiness
// gate. See readiness.go.
func runStdio(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}

	toolutil.SetUploadConfig(cfg.UploadMaxFileSize)
	toolutil.SetActionTimeout(cfg.ActionTimeout)
	toolutil.EnableEmbeddedResources(cfg.EmbeddedResources)

	client, err := newGitLabClient(cfg)
	if err != nil {
		return fmt.Errorf("creating gitlab client: %w", err)
	}

	// Serving gets its own cancellable context so a catalog that cannot be
	// built stops the server, rather than leaving it answering the handshake
	// and holding every other method forever.
	serveCtx, stopServing := context.WithCancel(ctx)
	defer stopServing()

	serverCfg := cfg.ServerConfig()
	identity := &deferredIdentity{}
	shell, err := newServerShell(serveCtx, client, serverCfg,
		withTransport(mcpotel.TransportPipe), withDeferredIdentity(identity))
	if err != nil {
		return fmt.Errorf("creating MCP server: %w", err)
	}

	var startupErr error
	startupDone := make(chan struct{})
	go func() {
		stdioStartupGate(serveCtx)
		startupErr = prepareStdioCatalog(serveCtx, client, cfg, serverCfg, shell, identity)
		// Closed BEFORE serving is cancelled, so the main goroutine always
		// finds the outcome recorded when serveStdio returns because of it.
		close(startupDone)
		if startupErr != nil {
			slog.ErrorContext(serveCtx, "the tool catalog could not be built", "error", startupErr)
			stopServing()
		}
	}()

	serveErr := serveStdio(serveCtx, shell.server)

	// Serving has ended, so the startup work has nobody left to serve. Cancel
	// it and wait for it to notice, rather than returning while it runs: a
	// goroutine that outlives this call keeps making requests to GitLab and
	// writing to the default logger while the caller is already shutting
	// telemetry down, and in a test binary it writes into whichever logger the
	// next test installed. The wait is bounded so a request that never returns
	// cannot hold the process open, and canceling first is what makes the
	// common case instant: the remaining work is a catalog build that has
	// either finished long ago or is a few hundred milliseconds from finishing.
	stopServing()
	select {
	case <-startupDone:
		// A signal cancels the startup work too, and the error that produces
		// describes the shutdown rather than anything wrong with this build.
		if startupErr != nil && ctx.Err() == nil {
			return startupErr
		}
	case <-time.After(stdioStartupDrainTimeout):
		// startupErr is deliberately not read here: the goroutine may still be
		// writing it, and nothing downstream acts on a startup outcome that
		// arrives after the server has already stopped serving.
		slog.DebugContext(ctx, "startup work had not finished when serving ended",
			"waited", stdioStartupDrainTimeout)
	}
	return serveErr
}

// stdioStartupDrainTimeout bounds how long a stdio shutdown waits for startup
// work that is still in flight. It is a backstop against a request that never
// returns, not a budget: the wait begins by canceling that work, so anything
// honoring its context is already on its way out.
//
// A var only so a test can shorten it below the time a catalog takes to
// build, which is the one piece of startup work no cancellation cuts short;
// nothing at runtime writes it.
var stdioStartupDrainTimeout = 5 * time.Second

// stdioStartupGate runs first on the stdio startup goroutine and does nothing
// at runtime. A test replaces it to hold the catalog build until serving has
// ended: the catalog is shared per process, so the second build in one test
// binary is a cache hit and finishes before a closed pipe has even been
// noticed, and a test that relied on the build being slow had nothing left to
// outlive.
var stdioStartupGate = func(context.Context) {
	// Nothing to hold at runtime: the build starts at once. A test that needs
	// it to outlive serving swaps in a function that waits.
}

// Catalog construction hooks, replaceable in tests.
//
// None of these can be made to fail from any input the server takes: the
// action specs are compiled in and validated by their own tests, the scope
// filter has no failing path, and the GitLab client refuses only a URL the
// configuration already refused. The branches that report their failure
// exist for the day one of those facts changes, and would otherwise never
// run.
var (
	newGitLabClient         = gitlabclient.NewClient
	buildDynamicCatalog     = dynamiccatalog.Build
	buildActionCatalog      = gitlabtools.BuildActionCatalog
	sharedMetaCatalog       = gitlabtools.SharedMetaCatalog
	sharedIndividualCatalog = gitlabtools.SharedIndividualCatalog
	addStandaloneCatalog    = dynamictools.AddStandaloneCatalog
	metaActionKeys          = gitlabtools.MetaActionKeys
)

// detectStdioTier is how the stdio start detects the licensing tier,
// [gitlabclient.Client.DetectTier]. It is a variable so a test can see which
// context the start hands it as the membership base: the membership step is
// asked of GitLab.com alone, whose host a test server cannot have, so nothing
// a test instance answers shows whether the detection bound reached it.
var detectStdioTier = (*gitlabclient.Client).DetectTier

// prepareStdioCatalog runs everything stdio startup needs GitLab for, registers
// the tool catalog, and opens the readiness gate.
//
// It runs while the server is already answering the handshake, which is why the
// identity it resolves is published through a holder instead of being put in
// the context handed to mcp.Server.Run: that context was taken before any of
// this had an answer.
func prepareStdioCatalog(
	ctx context.Context,
	client *gitlabclient.Client,
	cfg *config.Config,
	serverCfg *config.ServerConfig,
	shell *serverShell,
	identity *deferredIdentity,
) error {
	slog.InfoContext(ctx, "connecting to gitlab", "url", cfg.GitLabURL, "tls_skip", cfg.SkipTLSVerify)
	// Closed once a degraded start recovers, so what the start could not ask
	// GitLab, the token's kind, is asked then rather than at the next timer
	// round. Registered before anything below can recover the client, and
	// closed rather than sent on, under a once, so the recovering request
	// never waits on it.
	recovered := make(chan struct{})
	gitlabVersion, err := client.Initialize(ctx)
	// A version refused for want of a scope is GitLab's answer to a token it
	// found and whose scopes do not reach the endpoint, so the instance is up
	// and only the token is short, which the detection below says in full.
	scopeRefused := gitlabclient.VersionRefusedForScope(err)
	// Ifs rather than a tagless switch here and below, whose case expressions
	// carry no statement counter for the mutation gate to see.
	if scopeRefused {
		// Nothing is degraded and nothing will recover: the refusal below
		// stands, and the client is never asked to initialize again.
		slog.WarnContext(ctx, "gitlab refused the token the instance version for want of a scope", "url", cfg.GitLabURL)
	} else if err != nil {
		// Said once the token is known not to be refused below: a start
		// that refuses it serves nothing, degraded or not.
		var once sync.Once
		client.SetOnRecovered(func() { once.Do(func() { close(recovered) }) })
		client.EnableLazyInit()
	}

	// Detect what the token is before anything else is asked of GitLab: its
	// scopes decide whether the process serves anything at all, and its kind
	// what a fine-grained token is withheld. The token is asked about under
	// --ignore-scopes too, which skips the scope filter and the narrowing and
	// has nothing to say about the token's kind or the admission minimum,
	// unless the start could not reach GitLab: then the request would spend the
	// lazy re-initialization's first attempt, and both questions are asked
	// once the client recovers, or on the next round of re-reads at
	// GITLAB_MCP_SESSION_REVALIDATE_INTERVAL (there is none at 0), instead.
	// A version refused for want of a scope reached it, and is what GitLab
	// answers a token carrying self_rotate or read_repository alone, so the
	// question is asked then too: a start that waited for a recovery that
	// never comes would serve such a token the catalog until the next round,
	// or for good at 0.
	//
	// What the start asks GitLab about the token, its user, the tier and a
	// fine-grained token's grant is bounded together by stdioDetectTimeout,
	// as an HTTP pool entry's build is bounded by its own (issue 1592). An
	// instance that accepts the connection and never answers held tools/list
	// for 133 seconds here, each SDK request waiting out its response-header
	// timeout and its retries. The bound ends the questions rather than
	// skipping them: what one of them could not learn in time is what an
	// unanswered request leaves, and the re-reads below ask the token's kind
	// again. The catalog registration and the re-reads keep ctx, and so does
	// the tier's membership step, whose own eight seconds are measured from
	// ctx as a pool entry's are from the pool's lifetime, so the bound does
	// not take them away.
	detectCtx, cancelDetect := context.WithTimeout(ctx, stdioDetectTimeout)
	defer cancelDetect()
	facts := gitlabclient.TokenFacts{KindUnknown: true}
	if scopeRefused {
		// Asked only to name the token's scopes in the verdict, which an
		// unanswered description does not change, so it warns of nothing.
		facts = gitlabclient.DescribeToken(detectCtx, client.GL())
	} else if !cfg.IgnoreScopes || client.IsInitialized() {
		facts = gitlabclient.DetectToken(detectCtx, client.GL())
	}
	// A token GitLab accepted below the admission minimum, carrying neither
	// read_api nor api, reaches no tool, so the process keeps answering the
	// handshake and refuses every catalog method with what to do (issue 952,
	// register row ADM-001) rather than exiting, which a client would read as
	// a crash with the reason only on stderr. Neither the tier nor the user is
	// asked for it, and nothing is registered. A version refused for want of a
	// scope says so on its own: the endpoint takes read_user, ai_features,
	// ai_workflows, api and read_api, so a token it refuses carries neither of
	// the two, and the refusal stands even when the token's description went
	// unanswered, rather than serving the catalog until a round asks again.
	if scopeRefused || gitlabclient.BelowMinimum(facts) {
		refuseStdioBelowMinimum(ctx, shell.gate, facts.Scopes)
		return nil
	}
	if err != nil {
		args := []any{"url", cfg.GitLabURL, "error", err}
		if _, untrusted := errors.AsType[x509.UnknownAuthorityError](err); untrusted {
			args = append(args, "hint", untrustedAuthorityHint)
		}
		slog.WarnContext(ctx, "gitlab connectivity check failed. Server will start in degraded mode", args...)
	}

	if err == nil {
		if sentence, refused := client.VersionRefusal(); refused {
			warnVersionRefused(ctx, sentence)
		}
		userInfo, userErr := client.CurrentUser(detectCtx)
		if userErr != nil {
			slog.WarnContext(ctx, "could not resolve user identity at startup", "error", userErr)
			slog.InfoContext(ctx, "gitlab connection verified", "url", cfg.GitLabURL, "version", gitlabVersion)
		} else {
			resolved := toolutil.UserIdentity{
				UserID:   strconv.Itoa(userInfo.UserID),
				Username: userInfo.Username,
			}
			identity.set(resolved)
			ctx = toolutil.IdentityToContext(ctx, resolved)
			detectCtx = toolutil.IdentityToContext(detectCtx, resolved)
			slog.InfoContext(ctx,
				"gitlab connection verified",
				"url", cfg.GitLabURL,
				"user", userInfo.Username,
				"user_id", userInfo.UserID,
				"version", gitlabVersion,
			)
		}
	}

	// Resolve the licensing tier. When the operator pinned it explicitly via
	// GITLAB_MCP_TIER, use it verbatim (no license check) and pin it on the
	// client, so the lazy re-initialization of a degraded start cannot replace
	// it with the edition /api/v4/version reports (issue 1016). Otherwise
	// detect it from the instance, falling back to Free. The license and
	// namespace steps share the detection bound; the membership step runs on
	// its own clock measured from the process context, so neither a slow
	// license or namespace step nor the bound can spend it.
	var tierResolution gitlabclient.TierResolution
	switch {
	case cfg.TierExplicit:
		client.PinTier(cfg.Tier)
		serverCfg.Tier = cfg.Tier
	case !client.IsInitialized():
		client.SetTier(cfg.Tier)
		serverCfg.Tier = cfg.Tier
	default:
		tierResolution = detectStdioTier(client, detectCtx, ctx)
		warnStdioProvisionalTier(ctx, tierResolution)
		serverCfg.Tier = tierResolution.Tier
	}

	// Narrow the surface by the scopes detected above the way the HTTP pool
	// does per entry (ADR-0018, ADR-0026): a token carrying read_api and not
	// api is served the actions GitLab accepts from read_api, which withholds
	// the rest and says why, instead of listing actions GitLab would refuse
	// one by one with its own 403. --ignore-scopes skips this and the scope
	// filter.
	if !cfg.IgnoreScopes {
		serverCfg.TokenScopes = facts.Scopes
		if serverCfg.TokenScopes == nil {
			slog.DebugContext(ctx, "PAT scope detection unavailable. All tools will be registered")
		}
		gitlabclient.NarrowToTokenScope(serverCfg)
	}

	// The grant is read now, the last of the questions the detection bound
	// covers, so the registration below, which asks GitLab nothing, does not
	// spend that bound. A classic token gets nil.
	authority := stdioAuthority(detectCtx, client, facts)
	cancelDetect()

	// serverCfg is only read again from here: the shell copied everything it
	// needed into its middleware and its server options before this goroutine
	// started, and nothing else can reach the catalog while the gate is shut.
	if registerErr := shell.register(ctx); registerErr != nil {
		return fmt.Errorf("registering the tool catalog: %w", registerErr)
	}
	// Attached after registration, whose own listings must see the whole
	// surface, and before the gate opens, because the handshake is already
	// answered and a tools/list parked in the gate would otherwise be served
	// unfiltered and kept by the client for the listing's cache lifetime
	// (register rows AUT-007 and AUT-008). Nil changes nothing.
	client.SetAuthority(authority)
	shell.gate.markReady()
	slog.InfoContext(ctx, "tool catalog ready", "transport", "stdio")
	// Re-read at the interval an HTTP pool entry is revalidated at
	// (GITLAB_MCP_SESSION_REVALIDATE_INTERVAL, register row ADM-009), so the
	// two transports follow an instance upgraded under a running session
	// alike, and a zero stops the re-reads in both. Stdio used to parse the
	// setting and then re-read at its default whatever it said (issue 1171).
	go refreshStdioAuthority(ctx, client, facts, cfg.RevalidateInterval, recovered, stdioBelowMinimumRefuser(ctx, shell.gate))
	// Ask a provisional tier again on the pool's schedule and move the catalog
	// in place when a probe resolves another (issue 1822, register row
	// AUT-010). Under GITLAB_MCP_TIER nothing is asked, and a tier GitLab
	// answered whole is not provisional, so the loop starts only where the start
	// detected the tier and a step went unread. It keeps ctx, the process
	// context, so the tier's membership step runs on its own clock measured from
	// it, as the start's did.
	if !cfg.TierExplicit && tierResolution.Provisional {
		go refreshStdioTier(ctx, client, shell, serverCfg, tierResolution.Unresolved)
	}
	return nil
}

// warnStdioProvisionalTier tells the operator what a provisional tier means on
// stdio, beside the warning [gitlabclient.Client.DetectTier] writes for it on
// either transport: the process serves the tier detected so far and asks it
// again on the pool's schedule ([refreshStdioTier], register row AUT-010),
// moving the catalog in place when a probe resolves a higher one, so the
// operator need not restart the client. GITLAB_MCP_TIER settles it for good and
// asks nothing (issue 1782, issue 1822). A tier GitLab answered whole is not
// warned about here.
func warnStdioProvisionalTier(ctx context.Context, resolution gitlabclient.TierResolution) {
	if !resolution.Provisional {
		return
	}
	slog.WarnContext(ctx, "the stdio process serves this provisional licensing tier and asks it again until a probe "+
		"resolves it, moving the catalog in place; GITLAB_MCP_TIER pins it",
		"tier", resolution.Tier.String(), "unresolved", resolution.Unresolved)
}

// stdioAuthority is what the process's fine-grained token may be shown, judged
// from its grant and the version [gitlabclient.Client.Initialize] or the tier
// probe already read ([gitlabclient.Client.ReadFineGrainedOnce]), and nil for
// any other token. A start that could not reach GitLab asks the version again,
// since nothing read one.
//
// It writes one line at INFO about a fine-grained token in either phase, with
// the authority's [finegrained.Authority.LogArgs]: in phase A that the grant
// was not evaluated, and in phase B that it was read and what it decides, so
// an operator can tell a session judged by its grant from a classic one, and
// one on the prerelease past the table, judged for the listing alone, from
// one judged for the calls too (issue 1417).
func stdioAuthority(ctx context.Context, client *gitlabclient.Client, facts gitlabclient.TokenFacts) *finegrained.Authority {
	if !facts.FineGrained {
		return nil
	}
	authority := actiongrants.Build(true, client.ReadFineGrainedOnce(ctx, facts))
	if authority.Phase() == finegrained.PhaseUnknown {
		slog.InfoContext(ctx, "the fine-grained token's grant was not evaluated; withholding what no grant reaches",
			authority.LogArgs()...)
		return authority
	}
	slog.InfoContext(ctx, "the fine-grained token's grant was read; it decides "+authority.GrantDecides(), authority.LogArgs()...)
	return authority
}

// refreshStdioAuthority re-reads, every interval until ctx ends, the grant of
// the process's fine-grained token and the instance version, and replaces the
// authority its client carries when the reads answered
// ([gitlabclient.Client.RefreshAuthority]). A token whose kind is not known
// yet is asked its kind on those rounds instead, and also as soon as recovered
// is closed, which a degraded start's client does once it recovers
// ([redetectStdioToken]). A token that may not read its grant, or that is
// learned to be a classic one, is not asked anything more, so the goroutine
// returns. A re-read that moved the token to another verdict is logged with
// the arguments the start logs its authority with, one that found the verdict
// it had writes nothing, and one that kept the authority is logged once, with
// its reason.
//
// An interval of zero, which GITLAB_MCP_SESSION_REVALIDATE_INTERVAL=0 asks
// for, starts no timer, as it stops the HTTP pool's revalidation: the token is
// then asked again only once a degraded start recovers, and otherwise keeps
// what the start judged until ctx ends.
//
// A token whose scopes the answer names below the admission minimum is handed
// to onBelowMinimum, which makes the process refuse every catalog method as a
// start that learned it would have, and the goroutine returns: a token's
// scopes cannot change, so there is nothing more to ask. A nil onBelowMinimum
// only returns.
func refreshStdioAuthority(ctx context.Context, client *gitlabclient.Client, facts gitlabclient.TokenFacts, interval time.Duration, recovered <-chan struct{}, onBelowMinimum func(scopes []string)) {
	// A nil channel is never ready, which is the timer a zero interval asks
	// for: time.NewTicker refuses one.
	var rounds <-chan time.Time
	if interval > 0 {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		rounds = ticker.C
	}
	logged := false
	for facts.GrantReadable || facts.KindUnknown {
		select {
		case <-ctx.Done():
			return
		case <-recovered:
			// Asked once: a nil channel is never ready again.
			recovered = nil
		case <-rounds:
		}
		readCtx, cancel := context.WithTimeout(ctx, stdioRereadTimeout)
		if facts.KindUnknown {
			facts = redetectStdioToken(readCtx, client)
			cancel()
			if gitlabclient.BelowMinimum(facts) {
				if onBelowMinimum != nil {
					onBelowMinimum(facts.Scopes)
				}
				return
			}
			continue
		}
		moved, reason := client.RefreshAuthority(readCtx, facts, actiongrants.Table())
		cancel()
		if moved != nil {
			slog.InfoContext(ctx, "the fine-grained token's re-read moved what it is shown", moved.LogArgs()...)
		}
		if reason != "" && !logged {
			logged = true
			slog.InfoContext(ctx, "the fine-grained token's re-read could not be used; keeping what it was shown", "reason", reason)
		}
	}
}

// redetectStdioToken asks the self endpoint again what the process's token is,
// when nothing has said yet ([gitlabclient.RedetectToken]), and returns what it
// learned, the kind still unknown when GitLab did not answer. A token it learns
// is a fine-grained one is given its authority at once, judged from its grant
// and the version as the start judges it ([stdioAuthority]), so the calls after
// it are decided as a fine-grained session's are; the catalog the start
// registered, and its scope narrowing, stay what the start decided, since they
// were registered before the gate opened. Besides the line [stdioAuthority]
// writes about the authority, the line written then says the kind was learned,
// with the same arguments, and neither names the token's id.
func redetectStdioToken(ctx context.Context, client *gitlabclient.Client) gitlabclient.TokenFacts {
	facts := gitlabclient.RedetectToken(ctx, client.GL())
	if facts.FineGrained {
		authority := stdioAuthority(ctx, client, facts)
		// Written before the authority is attached, so whatever waits on the
		// authority finds the line already written.
		slog.InfoContext(ctx, "the token whose kind was not known is a fine-grained one; serving it what it may be shown",
			authority.LogArgs()...)
		client.SetAuthority(authority)
	}
	return facts
}

// stdioRereadTimeout bounds one stdio re-read of a fine-grained token's grant
// and the instance version, as an HTTP pool entry's revalidation is bounded.
const stdioRereadTimeout = 10 * time.Second

// untrustedAuthorityHint is what the degraded-mode warning adds when the
// connectivity check failed on a certificate signed by an authority this host
// does not trust (issue 1592). A host with no CA store at all, a minimal
// container image for one, fails that way on every certificate, a public
// CA's included, since Go then verifies against an empty pool, and turning
// verification off is the wrong fix there. SSL_CERT_FILE is what Go reads on
// Linux and the BSDs in place of the system bundle.
const untrustedAuthorityHint = "install ca-certificates or set SSL_CERT_FILE to a PEM bundle that holds the instance's CA"

// stdioDetectTimeout bounds what the stdio start asks GitLab after its
// connectivity check, taken together: the token's description, the user, the
// tier's license and namespace steps and a fine-grained token's grant, as an
// HTTP pool entry's build is bounded by the same ten seconds (issue 1592). The
// tier's membership step is outside it, on the clock its register row,
// AUT-003, gives it, measured from the process context.
const stdioDetectTimeout = 10 * time.Second

// sharedSchemaCache caches resolved tool schemas across every MCP server
// created by this process (stdio startup and the per-token-and-URL servers of the
// HTTP pool). See mcp.ServerOptions.SchemaCache.
var sharedSchemaCache = mcp.NewSchemaCache()

// createServer builds a fully configured [*mcp.Server] with all tools,
// resources, and prompts registered for the given GitLab client.
// Used both by stdio mode (single call) and by the HTTP server pool factory.
// If updater is non-nil, server update MCP tools are registered.
// keepAliveFor returns the server keepalive interval, which is zero on every
// transport: this server never sends the SDK's periodic ping.
//
// It used to return 30s outside stateless HTTP, justified as keeping the ping
// "where it is protocol-legal". That reasoning was per-transport and the
// legality is per-protocol-version, so it was wrong wherever a client speaks
// 2026-07-28: that revision removes ping, and restricts a server-sent
// notifications/cancelled to subscriptions/listen requests. Observed on stdio
// at that revision: an unprompted ping at +30s, notifications/cancelled with
// requestId 1 at +45s, and then, because KeepAliveFailureThreshold is 1 and a
// conformant client cannot answer a method its revision does not define, the
// process exited. The server advertised a revision under which it killed itself
// after 45 idle seconds.
//
// None of that was the SDK acting on its own. ServerOptions.KeepAlive defaults
// to zero and the SDK starts a keepalive only when it is set; this function set
// it. Worth stating plainly, because the failure looks like library behavior
// from inside a debugger and was briefly filed as such.
//
// Gating it on the version is not available: the SDK starts the keepalive when
// the session is created, before any request has revealed which revision the
// client speaks. So the choice is per-transport or nothing, and the transport
// that would keep it is the one where it is least needed — a stdio client that
// goes away closes the pipe, which the server notices without asking anything.
//
// HTTP pool entries already passed zero explicitly ([withKeepAlive] at the pool
// factory); that override is now redundant rather than load-bearing, and is
// left in place because it states the intent at the layer that has the reason.
func keepAliveFor(*config.ServerConfig) time.Duration {
	return 0
}

// keepAliveInterval resolves the keepalive an individual server runs with: the
// explicit override when one was given, otherwise the transport default.
func keepAliveInterval(settings serverSettings, cfg *config.ServerConfig) time.Duration {
	if settings.keepAlive != nil {
		return *settings.keepAlive
	}
	return keepAliveFor(cfg)
}

// The context bounds the server's lifetime rather than any one request: it is
// what tells the subscription runtime to end its open listen streams, which
// otherwise keep the process alive through shutdown, and what releases a
// request parked behind the readiness gate when the server stops before its
// catalog is ready.
func createServer(
	ctx context.Context,
	client *gitlabclient.Client,
	cfg *config.ServerConfig,
	opts ...serverOption,
) (*mcp.Server, error) {
	shell, err := newServerShell(ctx, client, cfg, opts...)
	if err != nil {
		return nil, err
	}
	if registerErr := shell.register(ctx); registerErr != nil {
		return nil, registerErr
	}
	// Everything reaching this function wants a finished server: the HTTP pool
	// builds one per credential before any request can be routed to it, and so
	// does every test. Only runStdio drives the two halves apart, and only
	// there does the gate ever have anything to hold back.
	shell.gate.markReady()
	return shell.server, nil
}

// serverShell is a server that can answer the handshake and nothing else yet.
//
// Everything the handshake reports comes from configuration: the
// implementation, the instructions and the capabilities are all decided by the
// tool surface and the capability surface, so mcp.NewServer needs no network
// and this half costs microseconds. Everything that needs the instance's tier
// or the token's scopes is registration, and lives in [serverShell.register].
//
// The whole receiving-middleware chain belongs to this half rather than to
// registration, and that is not a matter of taste. The SDK reads the chain once
// per request, so a request that arrived before a middleware was added never
// sees it, and on stdio a request arrives during registration by construction.
// A tools/list parked in the readiness gate and released into a half-built
// chain would answer without the input-schema lockdown and without the
// pagination bounds, both of which shape that very response.
type serverShell struct {
	server *mcp.Server
	client *gitlabclient.Client
	cfg    *config.ServerConfig

	toolSurface       string
	capabilitySurface string

	// subs is nil on the minimal capability surface, which registers no
	// subscribable resource.
	subs *subscriptionShape
	// streams holds the open subscriptions/listen requests of every credential
	// this server serves, so that shutdown and eviction can end them. It is
	// never nil: a surface with no subscriptions still has listen streams
	// carrying list-changed notifications, which the SDK holds open just the
	// same. See [subscriptionShape.streamRegistry].
	streams *listenStreams
	// gate holds every catalog-dependent method back until register returns.
	gate *readinessGate
	// identifier is what telemetry resolves a tools/call against; register
	// fills it in from the catalog it builds.
	identifier *deferredCallIdentifier

	// state is the credential a request that bound none runs under.
	//
	// On stdio it is the process's one credential, with its watchers, its
	// bucket and its listen ceiling, and every request finds it. On a server
	// shared by a configuration shape it is nil: a request that bound none is a
	// request this server could not attribute to anybody, and it runs under no
	// credential's state and draws on no budget (issue 953, register row
	// IDN-007).
	state *credentialState
	// shared records that this server answers for many credentials, which is
	// what makes an unattributed request an error rather than the normal case.
	shared bool
	// sessions records which credential each session belongs to. Nil on stdio,
	// where there is one credential and nothing to tell apart.
	sessions *sessionOwners
	// completions answers completion/complete. It is held so register can tell
	// it which prompts this server ended up serving: the handler travels in the
	// options mcp.NewServer is given, and the prompts are registered on the
	// server that call returns, so the names cannot be known when it is built.
	completions *completions.Handler
	// toolActions is which catalog actions each registered tool runs, which
	// the fine-grained call check and listing filter read (register row
	// AUT-007). register publishes it; until then it is nil and both pass
	// every request through.
	toolActions atomic.Pointer[toolvisibility.ToolActions]
}

// stateFor returns the credential a request runs under: the one bound to its
// context, or this server's default, which only a server serving one
// credential has. On a shared server a request nothing bound resolves to nil,
// so each resolver below answers nil for it: no watchers, no bucket and no
// listen counter of anybody's.
func (sh *serverShell) stateFor(ctx context.Context) *credentialState {
	if state := credentialStateFrom(ctx); state != nil {
		return state
	}
	return sh.state
}

// subscriptionRuntimeFor returns the watchers a request's credential owns, or
// nil when this server could not attribute the request to one.
func (sh *serverShell) subscriptionRuntimeFor(ctx context.Context) *subscriptionRuntime {
	state := sh.stateFor(ctx)
	if state == nil {
		return nil
	}
	return state.subs
}

// rateLimiterFor returns the token bucket a request's credential owns, or nil
// when this server could not attribute the request to one.
func (sh *serverShell) rateLimiterFor(ctx context.Context) *toolutil.RateLimiter {
	state := sh.stateFor(ctx)
	if state == nil {
		return nil
	}
	return state.limiter
}

// listenCounterFor returns the open-stream counter a request's credential owns,
// or nil when this server could not attribute the request to one.
func (sh *serverShell) listenCounterFor(ctx context.Context) *listenCounter {
	state := sh.stateFor(ctx)
	if state == nil {
		return nil
	}
	return state.listen
}

// catalogTextRewriter is the middleware that applies the operator's catalog
// text substitutions, or nil when there are none. Installing it with nothing
// to substitute would change no text and still clone every listing it
// passes, which on the individual surface is about a thousand tools per
// tools/list, so the absence of a rewriter is the answer rather than an empty
// one.
func catalogTextRewriter(subs []gatewaycompat.Substitution) mcp.Middleware {
	if len(subs) == 0 {
		return nil
	}
	return gatewaycompat.Middleware(subs)
}

// newServerShell builds the half of the server that needs nothing from GitLab.
func newServerShell(
	ctx context.Context,
	client *gitlabclient.Client,
	cfg *config.ServerConfig,
	opts ...serverOption,
) (*serverShell, error) {
	if client == nil {
		return nil, errors.New("createServer: client must not be nil")
	}

	settings := newServerSettings(opts)
	completionHandler := completions.NewHandler(client)
	capabilitySurface := config.EffectiveCapabilitySurface(cfg.CapabilitySurface)
	toolSurface := config.EffectiveToolSurface(cfg.ToolSurface)

	// Resource subscriptions. The machinery has to exist before the server,
	// because its handlers travel in ServerOptions; each credential's notifier
	// is attached to the server once there is one. The SDK turns the
	// resources.subscribe capability on by itself when a SubscribeHandler
	// is set, so leaving these nil is what withholds the capability on a
	// surface that registers no subscribable resources.
	//
	// The shell is declared before the server it holds so the handlers can
	// resolve the request's credential through it; nothing reads any of its
	// fields until a request arrives, by which point they are all set.
	shell := &serverShell{}
	subs := newSubscriptionShape(client, cfg, settings.subscriptions)
	subscribeHandler, unsubscribeHandler := subs.handlers(shell.subscriptionRuntimeFor)
	serverCapabilities := &mcp.ServerCapabilities{
		Tools:     &mcp.ToolCapabilities{ListChanged: true},
		Resources: &mcp.ResourceCapabilities{ListChanged: true},
	}
	if capabilitySurface == config.CapabilitySurfaceFull {
		serverCapabilities.Prompts = &mcp.PromptCapabilities{ListChanged: true}
	}
	if subscribeHandler != nil {
		// Stated here rather than left to the SDK, which sets the same bit but
		// only once a resource has been registered: Server.capabilities
		// augments from the registry, and the handshake is now answered while
		// registration is still in flight. A client told resources cannot be
		// subscribed to does not ask again.
		serverCapabilities.Resources.Subscribe = true
	}

	server := mcp.NewServer(&mcp.Implementation{
		Name:        "gitlab-mcp-server",
		Title:       serverDisplayTitle,
		Description: projectDescription,
		Version:     version,
		WebsiteURL:  projectWebsite,
		// The brand mark, not a domain glyph: this identifies the server
		// itself, and IconServer is already the icon of gitlab_execute_action.
		Icons: toolutil.IconBrand,
	}, &mcp.ServerOptions{
		// Named tools differ per surface, so the guidance is built for the
		// surface this server actually registers: a dynamic-mode model can
		// only see gitlab_find_action and gitlab_execute_action.
		Instructions: buildInstructions(toolSurface, capabilitySurface, settings.transport, cfg.Stateless, cfg.ReadOnly || cfg.ReadAPIOnly),
		Logger:       sdkLogger(),
		Capabilities: serverCapabilities,
		// Session IDs are the SDK's own random ones. They used to carry a tag
		// naming the pooled server that minted them, which cmd/server/auth_gate.go
		// checked on every later request: without some such check, the SDK
		// serves any request carrying a known session ID from the session's own
		// server, discarding the per-credential resolution entirely (go-sdk
		// streamable.go serveStatefulPOST returns before getServer is ever
		// called). A tag can no longer say that. GetSessionID takes no request,
		// so a server shared by a configuration shape mints under one tag for
		// every credential it serves. The same check is now made against
		// [sessionOwners], which records the owner where it is actually known.
		CompletionHandler: func(ctx context.Context, req *mcp.CompleteRequest) (*mcp.CompleteResult, error) {
			return completionHandler.Complete(ctx, req)
		},
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationServerRequest) {
			slog.Debug(
				"received progress notification from client",
				"token", req.Params.ProgressToken,
				"progress", req.Params.Progress,
			)
		},
		// Resource subscriptions. Setting these is what makes the SDK
		// advertise resources.subscribe; both are nil together on a
		// surface that registers no subscribable resources.
		SubscribeHandler:   subscribeHandler,
		UnsubscribeHandler: unsubscribeHandler,
		// Keepalive is a server-initiated ping request — a session-era
		// mechanism the 2026-07-28 streamable-HTTP transport forbids on a
		// stateless stream ("the server MUST NOT send independent JSON-RPC
		// requests on this stream"). The SDK enforces that by failing the
		// write and closing the session on the first failed ping, so a 30s
		// keepalive on a stateless server kills every long-lived stream —
		// including subscriptions/listen — at the 30-second mark. Stateless
		// servers therefore run with keepalive off; stdio and legacy
		// stateful HTTP keep the ping, where it is protocol-legal.
		KeepAlive: keepAliveInterval(settings, cfg),
		// One page must fit the whole catalog: OpenAI Codex ignores
		// tools/list nextCursor in its default protocol mode, so any second
		// page would be silently lost. The largest surface (individual mode,
		// Ultimate tier) registers ~1071 tools, above the SDK default of
		// 1000.
		//
		// It is also a rate-limit invariant now. The catalog bucket charges
		// one token per JSON-RPC request, so a page size below the registered
		// tool count would make one discovery cost several tokens instead of
		// one, and a client would be refused partway through rather than
		// merely slowed. See toolutil's catalogDivisor.
		PageSize: 2000,
		// Shared across every server this process creates: in HTTP mode one
		// MCP server is built per configuration shape, and with the compiled
		// schema pointers from toolutil.CompileToolSchemas this cache skips
		// schema resolution on every registration after the first.
		SchemaCache: sharedSchemaCache,
	})

	streams := subs.attach(ctx, server, shell.subscriptionRuntimeFor)

	// First, therefore innermost: the SDK wraps the current handler on each
	// call, so the last middleware added is the one that runs first. See
	// [readinessGate.middleware] for why the gate wants to act last.
	gate := newReadinessGate(ctx)
	server.AddReceivingMiddleware(gate.middleware())

	// The language the texts a person reads are rendered in, for every method.
	// Added right after the gate, so it is the second innermost: it runs just
	// outside the gate and inside every middleware added below, and the
	// handler, with the elicitation and progress it sends, runs under it. No
	// middleware outside it writes a text a person reads.
	server.AddReceivingMiddleware(languageMiddleware(config.EffectiveLanguage(cfg.Language)))

	// SEP-2549 cache hints: catalogs and resource reads are token- and
	// tier-dependent, so almost every cacheable result is stamped "private".
	// The prompt catalog is the exception and is stamped "public": it is
	// compiled in and identical for every caller. A configured tier cannot
	// change while the server runs, which earns the tool catalog the same
	// freshness window as the compiled-in catalogs.
	server.AddReceivingMiddleware(cachehints.Middleware(cachehints.Options{
		TierPinned: cfg.TierExplicit,
	}))

	// Per-client response compatibility (Codex float-priority workaround and
	// structuredContent shadowing); CLIENT_COMPAT=off disables it.
	if clientcompat.Enabled() {
		server.AddReceivingMiddleware(clientcompat.Middleware())
	}

	// Capability/method consistency: the SDK dispatches logging/setLevel
	// unconditionally although this server never declares the logging
	// capability, and on the minimal capability surface prompts/list would
	// answer a successful empty page while the handshake declares no
	// prompts capability. Refusing with -32601 keeps the wire surface in
	// step with the handshake (the same line the sibling libgen-mcp's
	// capguard draws for its resource methods).
	gatedMethods := []string{"logging/setLevel"}
	if capabilitySurface != config.CapabilitySurfaceFull {
		gatedMethods = append(gatedMethods, "prompts/list", "prompts/get")
	}
	server.AddReceivingMiddleware(capguard.Undeclared(gatedMethods...))

	// Force `additionalProperties: false` on tool input schemas so unknown
	// properties produce actionable validation errors LLMs can self-correct
	// rather than silent acceptance with empty values. It rewrites the schemas
	// carried by the first tools/list result, and those are the registered
	// tools themselves — the SDK hands out the same *mcp.Tool pointers it
	// holds — so installing it before registration still lands on the final
	// schema set.
	toolutil.LockdownInputSchemas(server)

	// Inject JSON Schema numeric bounds on the standard pagination
	// parameters so LLM clients see `page >= 1` and `1 <= per_page <= 100`
	// directly in tools/list. Installed after the lockdown, so it wraps it:
	// the lockdown sees the first listing first and this pass then rewrites
	// the same registered tools.
	toolutil.EnrichPaginationConstraints(server)

	// Operator-defined catalog text substitutions, for MCP gateways whose
	// validators reject characters this server's descriptions carry
	// (GITLAB_MCP_DESCRIPTION_SUBSTITUTIONS). In stdio mode this runs before
	// the transport is connected, so a parse error here is still a startup
	// failure; in HTTP mode runHTTP already validated the value before the
	// listener came up.
	//
	// Installed after both one-time schema passes, so it wraps them and sees a
	// listing only once they have finalized the registered tools. The rewriter
	// answers with copies, and installed inside them it handed the passes its
	// copies instead: the registered tools were never finalized, and setting any
	// substitution changed the schemas every tool served (issue 1330). A pass of
	// that kind added later belongs above this line for the same reason.
	gatewaySubs, substErr := gatewaycompat.FromEnv()
	if substErr != nil {
		return nil, substErr
	}
	if rewrite := catalogTextRewriter(gatewaySubs); rewrite != nil {
		server.AddReceivingMiddleware(rewrite)
	}

	// Ceiling on concurrent open subscriptions/listen streams. Installed for
	// every server rather than beside the subscription runtime, because that
	// runtime is nil on the minimal capability surface while the SDK still
	// acknowledges and holds a list-changed listen there.
	server.AddReceivingMiddleware(listenLimitsFromEnv().middleware(shell.listenCounterFor))

	// Shape limit on tool-call arguments, on every transport and independent
	// of the rate limit below. The two answer different questions: the
	// limiter counts requests, and this bounds what one request can cost. A
	// 40 KB arguments value nested 20000 deep burned 12 to 16 CPU-seconds in
	// the SDK's schema decode before any handler ran, which no per-second
	// budget notices.
	toolutil.AttachArgumentLimits(server, toolutil.DefaultMaxArgumentDepth)

	// A call a fine-grained session may not run, and a call the session's
	// narrowing explains, are answered with the reason before the argument
	// limit and the SDK's validation, inside the rate limiter and the
	// held-call count. See [attachCallChecks].
	attachCallChecks(server, gate, shell.toolActions.Load)

	// Per-credential rate limit on every call that reaches GitLab, and on
	// tools/list, which reaches none but spends the processor every tenant of
	// the process shares. In HTTP mode each pooled per-token-and-URL entry gets
	// its own buckets, resolved per request now that one server answers for
	// many of them. In stdio mode they are global to the process. Disabled when
	// RateLimitRPS is 0, which is the stdio default; HTTP mode defaults to 10
	// rps with a burst of 40.
	if cfg.RateLimitRPS > 0 {
		toolutil.AttachRateLimitFunc(server, shell.rateLimiterFor)
		// The listing rates are announced beside the tool-call one because they
		// are the other figures an operator can meet in a refusal, and until
		// they are printed here the only place to learn them is the refusal
		// itself. The process bucket is counted in tools and no setting moves
		// it, so its figures are named for their unit, as its refusal names
		// them (register row RTC-007).
		slog.Info(
			"rate limit enabled",
			"rps", cfg.RateLimitRPS,
			"burst", cfg.RateLimitBurst,
			"catalog_rps", toolutil.CatalogListingRPS(cfg.RateLimitRPS),
			"catalog_process_tools_per_second", tenancy.CatalogProcessRate,
			"catalog_process_burst_tools", tenancy.CatalogProcessBurst,
		)
	}

	// A fine-grained session's tools/list is narrowed to what it may run
	// (register row AUT-007). Added right after the rate limit, so it runs
	// outside it: the listing record RTC-007 charges in advance is one per
	// server, and a filter inside the limiter would let one narrow grant's
	// listing lower what other credentials' wide ones are charged. Its place
	// relative to the schema lockdown and the pagination bounds does not
	// matter: they finalize the tools on the first listing they see, which is
	// the server's own at registration, before any client lists, and the
	// filter never narrows that one. Inside the credential binding, which is
	// what tells it whose listing this is.
	server.AddReceivingMiddleware(toolvisibility.ListingMiddleware(shell.toolActions.Load))

	// Ceiling on the calls the process holds open across every credential
	// (register row HLD-011). Added after the rate limit so it runs before it:
	// a call it refuses spends none of its credential's bucket. It counts only
	// calls that arrived on an HTTP POST, so a stdio server carries it and
	// counts nothing.
	server.AddReceivingMiddleware(heldRequestsMiddleware(processHeldRequests))

	// The stateful session a POST opened keeps the slot the gate took for it
	// from the first request dispatched on it until it ends (register row
	// HLD-010). Only a POST the gate reserved a slot for carries one, so a
	// stateless or stdio server carries it and claims nothing.
	server.AddReceivingMiddleware(statefulSessionsMiddleware)

	identifier := attachIdentityMiddlewares(server, settings, toolSurface, client)

	shell.server = server
	shell.client = client
	shell.cfg = cfg
	shell.toolSurface = toolSurface
	shell.capabilitySurface = capabilitySurface
	shell.subs = subs
	shell.streams = streams
	shell.gate = gate
	shell.identifier = identifier
	shell.shared = settings.credentials != nil
	shell.sessions = settings.sessions
	shell.completions = completionHandler
	shell.state = shell.defaultCredentialState()
	return shell, nil
}

// attachIdentityMiddlewares installs the outermost half of the receiving chain,
// the half that decides who a request is, plus the sending filter that decides
// who a notification is for. It returns the call identifier telemetry resolves
// a tools/call against, which registration fills in later.
//
// It is a function of its own because the ordering rules are the whole content
// of it, and because they are read far more often than they are changed. The
// SDK wraps the current handler on each addition, so the LAST middleware added
// is the FIRST to run, and every comment below is about that inversion.
func attachIdentityMiddlewares(server *mcp.Server, settings serverSettings, toolSurface string, client *gitlabclient.Client) *deferredCallIdentifier {
	// Near the end, so the span covers every middleware above it, and so a
	// panic reaches this middleware's deferred span.End before recoverPanics
	// swallows it. That ordering is what lets the SDK record the panic as an
	// exception event: it recovers inside End, records it, and re-panics. A
	// recovery running first would leave the span with no explanation.
	identifier := &deferredCallIdentifier{}
	telemetryOptions := mcpotel.Options{
		Identifier: identifier,
		Users:      telemetryUsers(),
		Resources:  telemetryResources(),
		Surface:    toolSurface,
		Transport:  settings.transport,
		// The full supported list rather than the narrowed one: this bounds
		// which caller-supplied version strings may become a metric dimension,
		// and a revision this build admits at all is a safe label whether or
		// not this particular transport serves it.
		ProtocolVersions: supportedProtocolVersions,
	}
	server.AddReceivingMiddleware(mcpotel.Middleware(telemetryOptions))

	// The other direction. The MCP convention splits client and server spans by
	// initiator rather than by role, so the same process produces both: SERVER
	// for a tools/call it receives, CLIENT for the elicitation, sampling,
	// roots/list and notifications it sends. Without this the interactive flows
	// and every resource-updated notification are invisible, which is exactly
	// the work an operator most wants to see, since it happens without anybody
	// asking for it.
	server.AddSendingMiddleware(mcpotel.SendingMiddleware(telemetryOptions))

	// stdio only, and outside the telemetry middleware on purpose: that
	// middleware resolves the caller from the context it is handed, so an
	// overlay applied inside it would leave a span recording nobody for a call
	// whose own log line names someone. See [deferredIdentity].
	if settings.identity != nil {
		server.AddReceivingMiddleware(settings.identity.middleware())
	}

	// Records which credential each session belongs to. Added before the
	// binding below, so it runs after it and reads what it installed.
	if settings.sessions != nil {
		server.AddReceivingMiddleware(settings.sessions.recordingMiddleware)
	}

	// The request's own credential, resolved from the POST that carries it.
	// Outside the telemetry, rate-limit, listen-ceiling and subscription
	// middlewares, all of which ask which credential this is and would
	// otherwise answer for the wrong one, or for none.
	//
	// A server that serves one credential binds that one, so whatever reads
	// the request's client through the context rather than through a handler's
	// captured one reads it on stdio too: the layers that decide what a
	// fine-grained session is shown hold no client of their own.
	//
	// On a shared server, the unattributed requests that no handler refuses
	// are refused next, before anything below counts them: added just before
	// the binding, the refusal runs just after it. See [refuseUnattributed].
	if settings.credentials != nil {
		server.AddReceivingMiddleware(refuseUnattributed)
		server.AddReceivingMiddleware(settings.credentials.bindCredential)
	} else {
		server.AddReceivingMiddleware(bindProcessClient(client))
	}

	// Near the end so the context it installs is the one every middleware
	// below it and the handler itself run under: a call whose HTTP carrier
	// goes away has to stop where the work is, which is the GitLab request
	// inside the handler, not only where the result is assembled.
	server.AddReceivingMiddleware(mcpCarriers.bind)

	// Added last so it wraps every middleware above it as well as the handler.
	server.AddReceivingMiddleware(recoverPanics)

	// Delivery of a resource-updated notification is filtered by owner, but
	// only on a server that has more than one. On stdio every notification
	// belongs to the one credential there is, and a filter there would drop
	// every one of them for want of a tag nothing needs to write.
	if settings.sessions != nil {
		server.AddSendingMiddleware(settings.sessions.sendingMiddleware)
	}
	return identifier
}

// defaultCredentialState builds the credential a request that bound none runs
// under, which only a server serving one credential has.
//
// On stdio that is the process's one credential, and it owns the watchers, the
// bucket and the ceiling exactly as the server used to. A shared server has
// none (issue 953, register row IDN-007). The default it used to build there
// failed closed towards GitLab, with the unbound client and no watchers, but it
// held a bucket and a listen counter of its own, so every request the server
// could not attribute drew on one budget, and a tools/list or a list-changed
// listen, which no handler refuses, was charged and held there. Now such a
// request resolves no state: a subscription is refused by its handler, a
// tools/list and a listen by [refuseUnattributed], and a call that does reach
// a handler is refused there by the unbound client, charged to nobody.
func (sh *serverShell) defaultCredentialState() *credentialState {
	if sh.shared {
		return nil
	}
	state := &credentialState{
		client:  sh.client,
		limiter: toolutil.NewRateLimiter(sh.cfg.RateLimitRPS, sh.cfg.RateLimitBurst),
		listen:  &listenCounter{},
	}
	state.subs = sh.subs.newRuntime("", sh.client)
	if state.subs != nil {
		state.subs.notifier.attach(sh.server)
	}
	return state
}

// register builds the tool catalog and everything derived from it: the tool
// surface, the resources and prompts, the gitlab://tools manifest, and the
// identifier telemetry resolves a call against.
//
// This is the slow half, around 1.5 seconds for the dynamic surface, and the
// reason the shell exists. It does not open the readiness gate: [createServer]
// does that for every caller that wants a finished server, and runStdio does it
// once the probes running alongside this have finished too.
//
// It is split into the tier-dependent surface and the tier-independent
// capabilities so that the stdio tier re-ask can re-register the first in place
// without touching the second ([serverShell.reregister], register row AUT-010).
func (sh *serverShell) register(ctx context.Context) error {
	excludedActions, err := sh.registerToolSurface(ctx)
	if err != nil {
		return err
	}
	sh.registerCapabilities(excludedActions)
	return nil
}

// registerToolSurface registers the parts that vary with the licensing tier: the
// tool surface, the fine-grained tool-actions record, the gitlab://tools
// manifest and the call identifier. It returns the actions --exclude-tools
// removed, which the capabilities take the same narrowing from.
//
// [serverShell.reregister] calls it a second time, after removing the tools the
// previous tier registered, so a tier a stdio re-ask resolved re-registers in
// place with no stale tool left in the manifest or the tool-actions record.
func (sh *serverShell) registerToolSurface(ctx context.Context) ([]string, error) {
	server, client, cfg := sh.server, sh.client, sh.cfg

	if sh.toolSurface != config.ToolSurfaceIndividual {
		gitlabtools.SetMetaParamSchema(cfg.MetaParamSchema)
	}
	surfaceRegistration, err := registerConfiguredToolSurface(server, client, cfg, sh.toolSurface)
	if err != nil {
		return nil, err
	}
	metaSchemaRoutes := surfaceRegistration.metaSchemaRoutes
	surfaceCatalog := surfaceRegistration.surfaceCatalog

	// A test seam, nil in production: it runs after the raw tool surface is
	// registered and before the read-only and safe-mode filters remove or wrap
	// its write handlers, which is the window a stdio tier re-registration's swap
	// lock closes ([readinessGate.beginSwap]). A test sets it to hold that window
	// open and prove no tools/call resolves a raw write handler, and no tools/list
	// reads the half-built surface, while it is open (issue 1822).
	if beforeToolVisibilityApply != nil {
		beforeToolVisibilityApply()
	}
	// The pass over the tools registered outside the catalog, shared with the
	// surface evaluator so a narrowed session there is what a client of this
	// binary sees.
	toolvisibility.Apply(ctx, server, cfg, sh.toolSurface, surfaceCatalog)

	// One listing serves the index built next, the count logged here and the
	// gitlab://tools manifest built below, and nothing between them registers
	// or removes a tool. A listing marshals every registered tool's schemas,
	// which is about a quarter of a second on the individual surface and ten
	// times that under the race detector, so a second listing made only to
	// count them was the largest avoidable cost of a registration.
	registeredTools, listErr := listRegisteredToolsForInspection(server, "registration")
	if listErr != nil {
		slog.Warn("failed to list registered tools; gitlab://tools is not served", "error", listErr)
	}

	// Which actions each registered tool runs, read by the fine-grained call
	// check and listing filter (register row AUT-007) and by the manifest
	// below, so the three can never disagree about a tool, and on meta what
	// was withheld from each tool's group, which the narrowed call check
	// answers from (issue 1282), with the tier the server was built for,
	// which it words a tier-pruned param's refusal with (issue 1239). It is
	// narrowed to the tools the listing holds, since the catalog it is built
	// from still carries what Apply removed above, the writes of a read-only
	// individual surface among them; a listing that failed leaves it whole.
	toolActions := toolvisibility.NewToolActions(sh.toolSurface, surfaceCatalog).
		Withhold(surfaceRegistration.metaActionKeys, surfaceRegistration.withheld).
		ServedAt(cfg.Tier, cfg.TierExplicit)
	if listErr == nil {
		toolActions = toolActions.KeepRegistered(registeredTools)
	}
	sh.toolActions.Store(toolActions)
	logRegisteredToolSurface(sh.toolSurface, len(registeredTools), metaSchemaRoutes)

	if listErr == nil {
		manifestOpts := resources.ToolSurfaceResourceOptions{
			Surface:           sh.toolSurface,
			Tools:             registeredTools,
			Catalog:           surfaceCatalog,
			MetaRoutes:        metaSchemaRoutes,
			ShareKey:          manifestShareKey(sh.toolSurface, sh.capabilitySurface, cfg, surfaceCatalog),
			StandaloneActions: gitlabtools.StandaloneActionIDs(),
			ToolActions:       toolActions.ActionIDs(),
		}
		if sh.subs != nil {
			manifestOpts.SubscribableURITemplates = subscriptions.Templates()
		}
		resources.RegisterToolSurfaceResources(server, manifestOpts)
	}

	// Last of the surface, because until it is set a tools/call is unidentified
	// in a trace, and until the gate opens no tools/call can reach the
	// middleware that reads it. The served variant, because on meta and
	// individual the standalone tools are registered beside a catalog that does
	// not carry them, and a resolver of that catalog alone names none of their
	// calls.
	sh.identifier.set(gitlabtools.NewServedCallIdentifier(surfaceCatalog, sh.toolSurface))
	return surfaceRegistration.excludedActions, nil
}

// registerCapabilities registers the parts that do not vary with the licensing
// tier: the resources, the prompts, the completion surface and the subscription
// index, each narrowed by the same --exclude-tools list the tool surface
// applied. The stdio tier re-ask does not re-run it, since none of it changes
// with the tier (register row AUT-010).
func (sh *serverShell) registerCapabilities(excludedActions []string) {
	server, client := sh.server, sh.client
	// The meta routes are not filtered against the tools left registered:
	// every filter that can remove a meta dispatcher (read-only, token scope,
	// tier, --exclude-tools) removes its group from the catalog before
	// registration, and every group left is registered, so such a pass found
	// nothing to drop on any configuration. What it protected is held by
	// TestCreateServer_MetaManifest_NamesOnlyRegisteredTools instead.
	servedPrompts := registerConfiguredCapabilities(server, client, sh.capabilitySurface, excludedActions)
	// Published unconditionally, the empty list included: a completion naming
	// a prompt this server does not serve is refused, and on the minimal
	// surface that is every prompt, which is the honest answer where
	// prompts/list and prompts/get already say the same.
	sh.completions.PublishPrompts(servedPrompts)
	// The same list resources and prompts take, for the same reason: a
	// completion is a fourth request path to the same GitLab data with the
	// same credential, and it was the last one an operator could not narrow.
	sh.completions.PublishExcludedActions(excludedActions)
	publishSubscriptionIndex(sh.subs, client, excludedActions)
}

// manifestShareKey names the gitlab://tools manifest one configuration
// serves, so every pool entry of that configuration registers one snapshot
// instead of building its own, or "" when the catalog was not shared and the
// manifest must stay private to this server.
//
// The key is the shared catalog's identity plus everything else the manifest
// reads: the surface (which decides the entry shape), the narrowing that
// decides which registered tools are visible after [toolvisibility.Apply]
// (the same key the catalogs use), the meta parameter-schema mode (the meta
// dispatchers' own input schemas are in the manifest), and the capability
// surface (the subscriptions section). The tier is implied by the catalog.
func manifestShareKey(toolSurface, capabilitySurface string, cfg *config.ServerConfig, surfaceCatalog *actioncatalog.Catalog) string {
	origin := surfaceCatalog.SharedOrigin()
	if origin == nil {
		return ""
	}
	return fmt.Sprintf("%s|%p|%s|schema=%s|capability=%s",
		toolSurface, origin, gitlabtools.CatalogFilterKey(cfg), cfg.MetaParamSchema, capabilitySurface)
}

func logRegisteredToolSurface(toolSurface string, toolCount int, metaSchemaRoutes map[string]toolutil.ActionMap) {
	switch toolSurface {
	case config.ToolSurfaceDynamic:
		slog.Info("registered dynamic toolset", "tools", toolCount, "catalog_groups", len(metaSchemaRoutes), "catalog_actions", countCatalogActions(metaSchemaRoutes))
	case config.ToolSurfaceMeta:
		slog.Info("registered meta-tools", "tools", toolCount)
	default:
		slog.Info("registered individual tools", "tools", toolCount)
	}
}

// registerConfiguredCapabilities registers the resource and prompt surfaces,
// narrowed by the same exclusions the tool surface applied.
//
// The narrowing is the point rather than a detail. A resource template returns
// the same GitLab object through the same credential as the tool it mirrors, so
// an operator who removes an action with --exclude-tools and finds it still
// readable through resources/read has been given a guard that does not guard.
// A subscription would go on polling for it too, which is why
// [publishSubscriptionIndex] takes the same list.
//
// It returns the prompt names it registered, which is none on the minimal
// surface. That empty answer is as meaningful as a full one and is published
// just the same: it is what lets a completion naming a prompt be refused on a
// surface that serves no prompts at all.
func registerConfiguredCapabilities(
	server *mcp.Server,
	client *gitlabclient.Client,
	capabilitySurface string,
	excludedActions []string,
) []string {
	if capabilitySurface != config.CapabilitySurfaceFull {
		return nil
	}
	resources.Register(server, client, resources.RegisterOptions{ExcludedActions: excludedActions})
	resources.RegisterWorkflowGuides(server)
	// Prompts take the same exclusions as resources, and for the same
	// reason: a prompt is a third request path carrying the same
	// credential, so a prompt that serves data from an excluded action
	// would be a way around --exclude-tools rather than a separate
	// feature. The mechanism arrived with the prompt surface's own
	// change; this is the line that makes it take effect in the binary.
	return prompts.Register(server, client, prompts.RegisterOptions{ExcludedActions: excludedActions})
}

// publishSubscriptionIndex hands the subscription runtime the same narrowed
// view of the resources that resources/read was given.
//
// Without it an excluded resource stays subscribable: resources/list would not
// offer it, but a client that knows the URI could subscribe anyway and the
// server would poll GitLab for it on a schedule. The index is published here
// rather than built with the runtime because the runtime is created by the
// shell, before the catalog exists. Nothing can read it too early: the
// readiness gate holds resources/subscribe until registration has finished.
//
// One index per shape, shared by every credential's watchers: the handlers it
// names are the shared server's own, and they read whichever client the polling
// context carries.
//
// A nil shape is the whole of the capability check. [newSubscriptionShape]
// returns nil exactly off the full capability surface, so asking the surface
// again here said the same thing twice.
func publishSubscriptionIndex(subs *subscriptionShape, client *gitlabclient.Client, excludedActions []string) {
	if subs == nil {
		return
	}
	subs.setIndex(resources.NewHandlerIndex(client, resources.RegisterOptions{ExcludedActions: excludedActions}))
}

func registerConfiguredToolSurface(server *mcp.Server, client *gitlabclient.Client, cfg *config.ServerConfig, toolSurface string) (serverSurfaceRegistration, error) {
	return registerConfiguredToolSurfaceWithCatalog(server, client, cfg, toolSurface, nil)
}

func registerConfiguredToolSurfaceWithCatalog(server *mcp.Server, client *gitlabclient.Client, cfg *config.ServerConfig, toolSurface string, prebuiltCatalog *actioncatalog.Catalog) (serverSurfaceRegistration, error) {
	switch toolSurface {
	case config.ToolSurfaceDynamic:
		actionCatalog := prebuiltCatalog
		var withheld gitlabtools.WithheldActions
		if actionCatalog == nil {
			var catalogErr error
			actionCatalog, withheld, catalogErr = buildDynamicCatalog(client, cfg)
			if catalogErr != nil {
				return serverSurfaceRegistration{}, fmt.Errorf("build dynamic action catalog: %w", catalogErr)
			}
		}
		dynamictools.RegisterCatalogFindExecuteTools(server, actionCatalog,
			dynamictools.WithWithheldActions(withheld.ByTokenScope, withheld.ByOperator),
			dynamictools.WithTierWithheld(withheld.ByTier, cfg.Tier, cfg.TierExplicit),
			dynamictools.WithCredentialKindWithheld(withheld.ByCredentialKind, cfg.PersonalTokensRefused))
		return serverSurfaceRegistration{
			metaSchemaRoutes: actionCatalog.ActionMaps(),
			surfaceCatalog:   actionCatalog,
			excludedActions:  withheld.ExcludedByName,
		}, nil
	case config.ToolSurfaceMeta:
		var metaWithheld gitlabtools.WithheldActions
		filteredCatalog := prebuiltCatalog
		if filteredCatalog == nil {
			// Built and filtered once per configuration and shared, then
			// bound to this entry's client: the catalog is the whole cost of a
			// pool entry, and every entry of one configuration needs the same
			// one. A catalog that cannot be built is an error for the entry,
			// not a server with no meta-tools.
			var catalogErr error
			filteredCatalog, metaWithheld, catalogErr = sharedMetaCatalog(client, cfg)
			if catalogErr != nil {
				return serverSurfaceRegistration{}, catalogErr
			}
		}
		// What a call naming a withheld action is answered from: the names
		// the tier's meta tools carry before any narrowing, and the record of
		// what this configuration's narrowing removed, in the shape the
		// dynamic registry is given it.
		keys, keysErr := metaActionKeys(client.IsGitLabDotCom(), cfg.Tier)
		if keysErr != nil {
			return serverSurfaceRegistration{}, keysErr
		}
		withheld := &actioncatalog.Withheld{}
		withheld.RecordActions(metaWithheld.ByTokenScope, metaWithheld.ByOperator)
		withheld.RecordTier(metaWithheld.ByTier, cfg.Tier, cfg.TierExplicit)
		withheld.RecordCredentialKind(metaWithheld.ByCredentialKind, cfg.PersonalTokensRefused)
		gitlabtools.RegisterMetaCatalog(server, filteredCatalog)
		gitlabtools.RegisterMetaStandaloneToolsFor(server, client, gitlabtools.MetaActionCalls(filteredCatalog))
		return serverSurfaceRegistration{
			metaSchemaRoutes: filteredCatalog.ActionMaps(),
			surfaceCatalog:   filteredCatalog,
			excludedActions:  metaWithheld.ExcludedByName,
			metaActionKeys:   keys,
			withheld:         withheld,
		}, nil
	default:
		// The catalog is carried out rather than discarded. On this surface a
		// tool name is declared per ActionSpec rather than derived, so nothing
		// downstream can map one back to its action without it, and telemetry
		// recorded no action here at all until this returned something.
		individualCatalog := prebuiltCatalog
		// Resolved before the exclusion is applied, since afterwards the
		// catalog can no longer map the operator's entries to anything.
		var individualExcluded []string
		if individualCatalog == nil {
			// Excluded in the catalog, as on the other two surfaces, rather
			// than by name after registration. Removing by registered name
			// worked for exactly one of the three spellings an operator
			// writes: the two others, the meta group name that the
			// documented example carries and the canonical action ID,
			// removed nothing and warned about nothing.
			// [toolvisibility.Apply] still runs afterwards, for the
			// standalone tools registered outside the catalog.
			// Built once per configuration and shared, then bound to this
			// entry's client, like the other two surfaces.
			var catalogErr error
			individualCatalog, individualExcluded, catalogErr = sharedIndividualCatalog(client, cfg)
			if catalogErr != nil {
				return serverSurfaceRegistration{}, catalogErr
			}
		} else {
			// A caller-supplied catalog is whatever it was given, so this is
			// the best available answer; the only caller that supplies one is
			// a test.
			individualExcluded = individualCatalog.ExcludedActionIDs(cfg.ExcludeTools)
		}
		gitlabtools.RegisterIndividualCatalogTools(server, individualCatalog, gitlabtools.IndividualCatalogRegisterOptions{
			IncludeStandaloneUtilities: true,
			// Safe across an exclusion: the key is qualified per tool name,
			// and excluding actions makes the catalog a subset rather than
			// changing any surviving tool's schema.
			SchemaCacheKey: gitlabtools.IndividualSchemaCacheKey(cfg.Tier),
		})
		gitlabtools.RegisterMetaStandaloneToolsFor(server, client, gitlabtools.IndividualActionCalls(individualCatalog))
		return serverSurfaceRegistration{
			surfaceCatalog:  individualCatalog,
			excludedActions: individualExcluded,
		}, nil
	}
}

// httpShutdownTimeout is the default budget for draining in-flight requests
// after the process context is cancelled.
//
// It is a liveness backstop, not a service-level objective, and mistaking it
// for one is what sent this number up and down twice. [http.Server.Shutdown]
// returns the moment every connection is idle, so a clean drain costs
// milliseconds on the quickest Linux runner and on the slowest Windows one
// alike: no value here is "safe under load", because load is not what makes
// the drain block. What blocks it is a request still executing, a stream still
// open, or a peer holding a connection it never finishes.
//
// So the value is bracketed rather than picked:
//
//   - It has to outlast the work a request can legitimately be doing when the
//     signal lands. The expensive one is a pool entry's first request, which
//     builds a catalog: milliseconds on the dynamic surface, a second or two
//     on the individual one, tens of seconds under the race detector, which is
//     why the transport tests pin the dynamic surface.
//   - It has to stay above the grace period test/e2e/http gives the real
//     binary to exit after SIGTERM (10 seconds). Below that, a drain hung on a
//     stream nothing can close becomes indistinguishable from a prompt exit,
//     and the regression test guarding that bug stops testing anything.
//   - There is nothing to buy above the supervisor's own grace, which ends the
//     process whatever this says: docker stop waits 10 seconds, Kubernetes 30,
//     systemd 90. Past that we are killed mid-drain and the orderly exit which
//     follows, [telemetryShutdownTimeout] included, never runs at all.
//
// Fifteen seconds sits inside that bracket. What stops its exact value from
// mattering is [shutdownHTTPServer]: an exhausted budget is no longer reported
// as a process failure, so a drain that runs long costs a warning and a forced
// close instead of exit 1 and a red build.
const httpShutdownTimeout = 15 * time.Second

// shutdownHTTPServer drains httpServer's in-flight requests, and closes
// whatever has not finished when the budget runs out.
//
// The budget is [httpShutdownTimeout] or what the caller's deadline leaves,
// whichever is smaller, which is the rule [telemetry.Provider.Shutdown]
// follows and for the same reason: an internal bound that silently overrides a
// tighter one the caller stated makes the caller's bound dead code. The
// caller's cancellation is detached, since the drain runs precisely because
// the serve context is done.
//
// Where this differs from the telemetry provider is that the context is
// already done when the budget is computed, so a deadline in the past leaves
// no budget at all. That is honored literally rather than clamped: a caller
// whose time is up gets the forced close and nothing else. Which is only a
// sane answer because the forced close exists.
//
// An exhausted budget is not an error, and that single line is the whole
// history of this flake. One connection that had not gone idle turned an
// ordinary stop into "http server shutdown: context deadline exceeded" and
// exit 1, which is a failed unit to a supervisor and a broken build to CI. It
// was answered twice by raising the number and once by widening a test's outer
// wait, none of which touched the classification. The connections that did not
// drain are about to be dropped by process exit anyway, so this drops them
// itself and logs what it did. Anything else Shutdown reports is still an
// error.
func shutdownHTTPServer(ctx context.Context, httpServer *http.Server) error {
	budget := httpShutdownBudget(ctx)
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), budget)
	defer cancel()

	// Two returns rather than a tagless switch, whose case expressions carry
	// no statement counter for the mutation gate to see.
	err := httpServer.Shutdown(shutdownCtx)
	if err == nil {
		return nil
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("http server shutdown: %w", err)
	}

	slog.WarnContext(ctx,
		"HTTP drain budget exhausted, closing the connections that did not finish",
		"budget", budget)
	// Close has no error left to report: its only error source is closing
	// the tracked listeners, and Shutdown waited for every Serve loop to
	// return before it came back, which is where each loop untracks its
	// listener. What remains is the connections, and closing those reports
	// nothing.
	_ = httpServer.Close()
	return nil
}

// httpShutdownBudget returns how long the drain may take: the default, or what
// the caller's deadline leaves, whichever is smaller.
//
// A non-positive result is a caller with no time left and means the drain is
// skipped, not that it is given a default; see [shutdownHTTPServer].
func httpShutdownBudget(ctx context.Context) time.Duration {
	budget := httpShutdownTimeout
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(deadline))
	}
	return budget
}

// effectiveIdleTimeout maps a user-supplied value to the duration passed to
// [http.Server.IdleTimeout]. When the caller passes 0 (meaning "disable idle
// closure"), Go would normally fall back to ReadTimeout (30s) instead of
// disabling idle connection closure. We return idleTimeoutDisabled (a ~10-year
// sentinel) to prevent that fallback. The write deadline for long-lived SSE
// streams is handled separately (see sseWriteDeadlineMiddleware) so the global
// WriteTimeout can stay at a safe value.
func effectiveIdleTimeout(d time.Duration) time.Duration {
	if d == 0 {
		return idleTimeoutDisabled
	}
	return d
}

// sseWriteDeadlineMiddleware disables the per-connection write deadline for any
// response the server actually answers as Server-Sent Events. In Streamable HTTP
// these are long-lived: the standalone GET stream that carries server-initiated
// notifications and keep-alive pings, and the streamed POST responses to client
// requests (which can stay open for the duration of a tool call, e.g. while
// awaiting an elicitation/sampling round-trip). The MCP go-sdk SSE writer never
// resets the write deadline, so without this the server's WriteTimeout would
// sever those streams. Responses that are not SSE (e.g. /health, the
// unauthenticated server-card endpoint) keep WriteTimeout as a slow-write
// (Slowloris) guard, so disabling it globally is unnecessary and unsafe.
//
// The decision is taken from the response, not from the request's Accept header.
// The SDK treats `*/*` and `text/*` as accepting a stream and then answers
// text/event-stream, so matching the literal "text/event-stream" in Accept
// missed exactly the clients that send curl's and several HTTP libraries'
// default: they received a real SSE stream with no anti-buffering header and
// with the 60-second write deadline still armed, which severed any stream that
// outlived it. Widening the Accept test instead would strip the deadline from
// every ordinary route for those same clients, which is the guard this
// middleware exists to keep.
func sseWriteDeadlineMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writer := &sseAwareWriter{ResponseWriter: w, disconnected: r.Context().Done(), sdkKeepsAlive: r.Method == http.MethodPost}
		defer writer.stopKeepAlive()
		next.ServeHTTP(writer, r)
	})
}

// sseKeepAliveInterval is how long an SSE stream may stay silent before the
// server emits a comment frame.
//
// Clearing the write deadline keeps this end of the connection from timing out;
// it does nothing about the hops in between. nginx closes an idle upstream
// response at proxy_read_timeout, 60 seconds by default, and load balancers and
// mobile carrier NATs are less generous still. A standalone GET stream is silent
// by design until something happens, and a streamed POST is silent for as long
// as GitLab takes, so the streams this transport depends on are exactly the ones
// an idle timer collects. go-sdk keeps a streamed POST alive itself since
// v1.9.0 (StreamableHTTPOptions.StreamKeepAlive), committing it with a comment
// after an interval of silence even before its first event, which a heartbeat
// that starts at the commit cannot do; [streamableHTTPOptions] hands it this
// interval, and [sseAwareWriter] heartbeats the streams the SDK leaves alone,
// the standalone GET among them. 25 seconds leaves room for two frames inside
// the tightest of those windows.
//
// A var, not a const, only so tests can shorten it; nothing at runtime writes it.
var sseKeepAliveInterval = 25 * time.Second

// sseKeepAliveFrame is a comment: a line beginning with ':' carries no field, so
// a conforming SSE reader — the MCP go-sdk client's included — discards it
// without producing an event. It exists to put bytes on the wire.
var sseKeepAliveFrame = []byte(": keep-alive\n\n")

// sseAwareWriter clears the write deadline, sets X-Accel-Buffering, and starts a
// keep-alive the moment a response commits to text/event-stream, unless go-sdk
// keeps that stream alive itself.
type sseAwareWriter struct {
	http.ResponseWriter
	// disconnected is the request context's Done channel rather than the
	// context itself: the heartbeat needs only the cancellation signal, and a
	// Context stored in a struct outlives the call it belongs to.
	disconnected <-chan struct{}
	wroteHeader  bool
	// sdkKeepsAlive is set on the response to a POST, whose event stream
	// go-sdk keeps alive at the interval [streamableHTTPOptions] gives it. A
	// heartbeat of this writer's own there would not reset the SDK's timer,
	// which never sees it, so the stream would carry two.
	sdkKeepsAlive bool

	// mu serializes the handler's writes with the keep-alive goroutine's. An
	// http.ResponseWriter is not safe for concurrent use, and the SDK emits one
	// event per Write, so holding this around each write is what keeps a
	// keep-alive from landing inside an event.
	mu        sync.Mutex
	lastWrite time.Time
	stopped   bool
	stop      chan struct{}
	done      chan struct{}
}

// Unwrap exposes the underlying writer so [http.NewResponseController] — which
// the SDK uses to set deadlines — reaches the real connection rather than
// stopping at this wrapper.
//
// Flush deliberately does not unwrap: this type implements it, so the
// controller finds it here and the flush takes the same lock the writes do.
func (w *sseAwareWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Flush pushes buffered bytes under the write lock.
func (w *sseAwareWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// WriteHeader applies the SSE treatment once, when the status is committed.
func (w *sseAwareWriter) WriteHeader(code int) {
	streaming := false
	if !w.wroteHeader {
		w.wroteHeader = true
		if isEventStream(w.Header().Get("Content-Type")) {
			streaming = true
			// Zero time clears the deadline. Best-effort: ignore on transports
			// that do not support it (e.g. HTTP/2 manages deadlines itself).
			_ = http.NewResponseController(w.ResponseWriter).SetWriteDeadline(time.Time{})
			// The transport spec says SSE responses SHOULD carry
			// X-Accel-Buffering: no, or nginx-class proxies may buffer events
			// instead of streaming them.
			w.Header().Set("X-Accel-Buffering", "no")
		}
	}
	w.ResponseWriter.WriteHeader(code)
	if streaming && !w.sdkKeepsAlive {
		w.startKeepAlive()
	}
}

// Write commits a response nothing has committed yet, which is how go-sdk
// commits a stream: it never calls WriteHeader, and its first Write is its
// first event or keep-alive comment. On a streamed POST that first Write is
// go-sdk's own keep-alive when the call is silent for an interval
// (https://github.com/modelcontextprotocol/go-sdk/pull/1477, in v1.9.0), so a
// tool call that sends nothing before its result still puts bytes on the wire
// for a proxy's idle timer.
func (w *sseAwareWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lastWrite = time.Now()
	return w.ResponseWriter.Write(b)
}

// startKeepAlive runs the idle-stream heartbeat until the handler returns or
// the client goes away. It is called from the handler goroutine, once, after
// the header is on the wire.
//
// A timer re-armed from the stream's last write, rather than a ticker laid
// down at the commit: a ticker that skips a tick finding the stream written
// less than an interval before waits for the next one, so an event between
// two ticks left the stream silent for up to two intervals, 50 seconds, and
// with the ticks' jitter even a stream the heartbeat alone kept alive skipped
// every other frame.
func (w *sseAwareWriter) startKeepAlive() {
	w.stop = make(chan struct{})
	w.done = make(chan struct{})
	stop, done := w.stop, w.done
	go func() {
		defer close(done)
		timer := time.NewTimer(sseKeepAliveInterval)
		defer timer.Stop()
		for {
			select {
			case <-stop:
				return
			case <-w.disconnected:
				return
			case now := <-timer.C:
				wait, alive := w.writeKeepAlive(now)
				if !alive {
					return
				}
				timer.Reset(wait)
			}
		}
	}()
}

// writeKeepAlive emits one comment frame at now, the instant the timer fired,
// unless the stream wrote less than an interval before now, and reports how
// long the heartbeat waits before it asks again and whether it continues. A
// stream that has written recently is not idle, so it is not padded, and the
// wait is what is left of its interval, so the next frame comes one interval
// after its last byte; after a frame the wait is a whole interval. The instant
// is a parameter so the boundary between the two can be tested exactly,
// without a clock shared by concurrent tests.
func (w *sseAwareWriter) writeKeepAlive(now time.Time) (wait time.Duration, alive bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return 0, false
	}
	if !w.lastWrite.IsZero() {
		if silence := now.Sub(w.lastWrite); silence < sseKeepAliveInterval {
			return sseKeepAliveInterval - silence, true
		}
	}
	if _, err := w.ResponseWriter.Write(sseKeepAliveFrame); err != nil {
		return 0, false
	}
	w.lastWrite = now
	_ = http.NewResponseController(w.ResponseWriter).Flush()
	return sseKeepAliveInterval, true
}

// stopKeepAlive ends the heartbeat and waits for it, so no write reaches a
// ResponseWriter the handler has already finished with.
func (w *sseAwareWriter) stopKeepAlive() {
	w.mu.Lock()
	if w.stopped || w.stop == nil {
		w.stopped = true
		w.mu.Unlock()
		return
	}
	w.stopped = true
	close(w.stop)
	done := w.done
	w.mu.Unlock()
	<-done
}

// isEventStream reports whether a Content-Type names the SSE media type,
// ignoring any parameters and case.
func isEventStream(contentType string) bool {
	base, _, _ := strings.Cut(contentType, ";")
	return strings.EqualFold(strings.TrimSpace(base), "text/event-stream")
}

// newHTTPServer builds the HTTP-mode [http.Server] with the timeout policy.
// httpIdleTimeout is the raw --http-idle-timeout value (0 disables idle closure).
// WriteTimeout is a fixed slow-write guard for standard endpoints; the long-lived
// SSE stream disables its own write deadline via sseWriteDeadlineMiddleware.
// ReadHeaderTimeout/ReadTimeout are fixed request-read guards.
func newHTTPServer(addr string, handler http.Handler, httpIdleTimeout time.Duration) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           sseWriteDeadlineMiddleware(handler),
		ReadHeaderTimeout: baseHTTPReadHeaderTimeout,
		ReadTimeout:       baseHTTPReadTimeout,
		WriteTimeout:      baseHTTPWriteTimeout,
		IdleTimeout:       effectiveIdleTimeout(httpIdleTimeout),
		MaxHeaderBytes:    baseHTTPMaxHeaderBytes,
	}
}

// serveHTTP starts the MCP server in HTTP mode using a [serverpool.ServerPool].
// Each unique token in incoming requests gets its own [*mcp.Server] instance
// backed by a dedicated GitLab client. Requests without a valid authentication
// token are rejected. Sessions expire after cfg.SessionTimeout of inactivity.
// The pool is bounded by cfg.MaxHTTPClients entries with LRU eviction.
func serveHTTP(ctx context.Context, cfg *config.Config, httpAddr string, httpIdleTimeout time.Duration) error {
	return serveHTTPOn(ctx, cfg, httpAddr, nil, httpIdleTimeout)
}

// httpStartupAttrs is what the HTTP mode's startup line announces: the
// address, the settings an operator comparing two instances reads first, and
// the process-wide figures no flag moves.
func httpStartupAttrs(cfg *config.Config, httpAddr string) []any {
	attrs := []any{
		"addr", httpAddr,
		"auth_mode", cfg.AuthMode,
		"max_clients", cfg.MaxHTTPClients,
		// Announced beside the pool's bound because the flag help says the
		// pool bounds entries and not what they hold: this is the figure that
		// bounds that, derived from the descriptor limit this process runs
		// under, and no flag moves it (HLD-011).
		"held_requests_per_process", processHeldRequests.limit,
	}
	// Half of the figure above, and counted only on --stateless=false, the one
	// transport that keeps sessions (HLD-010), so only a deployment that keeps
	// them is told a figure that bounds them.
	if !cfg.Stateless {
		attrs = append(attrs, "stateful_sessions_per_process", processStatefulSessions.limit)
	}
	return append(attrs,
		"session_timeout", cfg.SessionTimeout,
		"stateless", cfg.Stateless,
		"json_response", cfg.JSONResponse,
		"trusted_proxy_header", cfg.TrustedProxyHeader,
		"trusted_proxies", cfg.TrustedProxies,
		// Announced whatever they are, zero included, so an operator who
		// turned the bucket off reads that it is off (RTC-008).
		"discovery_rate_limit_rps", cfg.DiscoveryRateLimitRPS,
		"discovery_rate_limit_burst", cfg.DiscoveryRateLimitBurst,
		"drain_delay", cfg.DrainDelay,
		"version", version,
		"commit", commit,
		"build", buildIdentifier(version, commit),
		"config_digest", configDigest(cfg),
	)
}

// warnStatefulSessions tells the operator of a deployment that keeps sessions
// what that costs.
//
// The transport itself is a legacy mode. And with a session timeout of zero
// the SDK never closes an idle session, so one no client deletes keeps its
// slot of the session ceiling (HLD-010) until the pool evicts its credential's
// entry: after --pool-idle-timeout without a request (never with 0), or to make
// room at --max-http-clients. A client that opens sessions, deletes none and
// keeps its credential in use then takes the slots one by one until no tenant
// can open another. Zero still means off (END-005), through the flag and the
// variable alike since issue 958, so the line names both: it is what tells the
// operator who chose it.
func warnStatefulSessions(ctx context.Context, cfg *config.Config) {
	if cfg.Stateless {
		return
	}
	slog.WarnContext(ctx, "stateful HTTP sessions are a legacy compatibility mode; protocol 2026-07-28 requires stateless (clients will negotiate 2025-11-25)")
	if cfg.SessionTimeout == 0 {
		slog.WarnContext(ctx, "--session-timeout=0 (or GITLAB_MCP_SESSION_TIMEOUT=0): a stateful session no client deletes "+
			"never expires, and keeps one of the process's session slots until its credential's pool entry is evicted",
			"stateful_sessions_per_process", processStatefulSessions.limit)
	}
}

// serveHTTPOn is serveHTTP with an optional pre-bound listener. When
// listener is non-nil it is served directly and httpAddr is used only for
// logging and host validation; when nil, the server binds httpAddr itself.
func serveHTTPOn(ctx context.Context, cfg *config.Config, httpAddr string, listener net.Listener, httpIdleTimeout time.Duration) error {
	slog.InfoContext(ctx, "starting MCP server in HTTP mode", httpStartupAttrs(cfg, httpAddr)...)
	warnStatefulSessions(ctx, cfg)
	// A JSON body carries one response and nothing else, so a notification
	// raised while a call is running has no frame to travel in: the SDK routes
	// it to the standalone SSE stream, which a stateless deployment never
	// connects because it answers GET with 405. Progress is then silently
	// inert. The flag is a reasonable choice for a client that cannot read
	// SSE, so this is a warning rather than a refusal, but an operator turning
	// off a declared capability should be told they did.
	if cfg.JSONResponse {
		slog.WarnContext(ctx, "--json-response: progress notifications cannot be delivered, "+
			"since a JSON response body carries no out-of-band frames; tools still work and report nothing while they run")
	}

	binding, pool := newShapedServerPool(ctx, cfg)
	defer pool.Close()

	// Deferred after the pool's own close and therefore run before it, which is
	// the order that matters: the callback reads the pool on the SDK's
	// collection goroutine, so it has to stop before the pool it reads does.
	stopPoolMetrics := observePoolMetrics(pool)
	defer stopPoolMetrics()

	pool.StartRevalidation(ctx)
	pool.StartIdleEviction(ctx)
	// Started whatever --revalidate-interval says: an entry built on a tier
	// GitLab did not finish answering is asked again on a clock of its own
	// (register row AUT-010), which an open subscription and a revalidation
	// switched off cannot hold back.
	pool.StartTierRedetection(ctx)

	// The server card is built on first request, not at startup. Building
	// it means standing up an ephemeral MCP server with the full catalog —
	// tens of seconds under instrumented builds — and doing that inline
	// held /health hostage: a deployment's readiness probe (and every HTTP
	// test) was gated on an endpoint almost nobody fetches. sync.OnceValues
	// keeps the once-per-process semantics; only the first card request
	// pays.
	// The card build is bounded by the server's lifecycle context, not by
	// any single request's: a canceled first request must not poison the
	// once-cached card for everyone after it, while a server shutdown
	// should cancel the build rather than wait behind it. One background
	// goroutine does the building, started by the first request; handlers
	// only select on its completion channel. Per-request waiter goroutines
	// would let anyone hammering this public route accumulate goroutines
	// for the whole duration of the first build.
	var (
		serverCardOnce sync.Once
		serverCardDone = make(chan struct{})
		serverCardJSON []byte
		serverCardETag string
	)
	startServerCardBuild := func() {
		serverCardOnce.Do(func() {
			go func() {
				defer close(serverCardDone)
				cardJSON, err := buildServerCardFn(ctx, cfg)
				if err != nil {
					slog.WarnContext(ctx, "failed to build server-card.json, endpoint returns 503", "error", err)
					return
				}
				serverCardJSON = cardJSON
				// Hashed here, once, rather than per request: this document
				// is the largest thing the server publishes, and a validator
				// recomputed on every fetch would spend more on the requests
				// it saves nothing on than it saves on the ones it does.
				serverCardETag = entityTagFor(cardJSON)
			}()
		})
	}

	mux := http.NewServeMux()
	// The health check and both card documents are mounted under the
	// --public-url path prefix too (publicPaths), for the reverse proxy that
	// forwards its prefix instead of stripping it. Mounting only the MCP
	// endpoint there left such a deployment answering 404 for its own health
	// check and server card, the things an operator and a scanner reach for
	// first. The RFC 9728 document is the one public route with a single
	// path: RFC 9728 puts the resource's own path after the well-known
	// segment, so oauth.MetadataPathFor already carries the prefix there.

	// Set once shutdown is requested, so /health answers 503 draining while
	// the listener is still open. Per listener, not per process: see
	// announceDraining.
	var draining atomic.Bool
	healthEndpoint := healthHandler(configDigest(cfg), &draining)
	for _, path := range publicPaths(cfg, "/health") {
		mux.HandleFunc("GET "+path, healthEndpoint)
	}
	cardPreflight := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(headerAllowOrigin, "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		// A plain fetch of the card is a simple request and never
		// preflights; this branch exists for the caller that adds a header
		// of its own (a scanner stamping a request id, say), whose request
		// the browser refuses unless the preflight names that header back.
		// Echoing allows exactly what was asked for and nothing else.
		if want := r.Header.Get(headerRequestHeaders); want != "" {
			w.Header().Set("Access-Control-Allow-Headers", want)
			w.Header().Set(headerVary, headerRequestHeaders)
		}
		// Without a lifetime the browser preflights again on every fetch,
		// which for a document that only changes with a release is two
		// round-trips where one would do.
		w.Header().Set("Access-Control-Max-Age", "3600")
		w.WriteHeader(http.StatusNoContent)
	}
	mountDiscoveryCard(ctx, cfg, mux, cardPreflight)
	legacyCardHandler := func(w http.ResponseWriter, r *http.Request) {
		// The card's audience is browser-based registry scanners; without
		// CORS they cannot fetch it cross-origin (the SDK's OAuth metadata
		// handler on this same server already sends the header).
		w.Header().Set(headerAllowOrigin, "*")
		// The build runs detached and the handler only waits on it: the
		// catalog registration inside is CPU work no context can
		// interrupt, so a handler that called the builder inline would
		// hold graceful shutdown hostage for however long the build took.
		// This way a request caught by shutdown returns 503 immediately,
		// Shutdown drains, and a build that does finish stays cached for
		// the next request. serverCardJSON and serverCardETag are safe to
		// read after the channel closes: both writes happen before
		// close(serverCardDone).
		startServerCardBuild()
		select {
		case <-serverCardDone:
		case <-r.Context().Done():
			writeCardUnavailable(w)
			return
		case <-ctx.Done():
			writeCardUnavailable(w)
			return
		}
		if serverCardJSON == nil {
			writeCardUnavailable(w)
			return
		}
		writeServerCard(w, r, serverCardETag, serverCardJSON)
	}
	// The .well-known path the earlier draft recommended keeps the
	// enumerating SEP-1649 document, and the SEP-2127 card mounted just above
	// is a different document; see [mountDiscoveryCard] for why both exist.
	for _, path := range legacyCardPaths(cfg) {
		mux.HandleFunc("OPTIONS "+path, cardPreflight)
		mux.HandleFunc("GET "+path, legacyCardHandler)
	}

	registerHTTPMCPHandlers(ctx, cfg, httpAddr, pool, binding, mux)

	var rootHandler http.Handler = mux
	rootHandler = crossOriginProtectionMiddleware(cfg.TrustedOrigins, rootHandler)
	rootHandler = corsMiddleware(cfg, rootHandler)
	// Outside the CORS layer, which answers a trusted origin's preflight
	// itself, so a preflight on a document path is charged like the request
	// it precedes; inside host validation, so a request refused for its Host
	// reaches no document and is charged nothing (RTC-008).
	rootHandler = discoveryRateFor(ctx, cfg).middleware(rootHandler)
	// Always installed, because the policy it applies is not always a set of
	// declared hosts: a wildcard bind declares none and still has to refuse a
	// name nobody declared on a connection that arrived over loopback, which
	// is the rule the SDK used to apply for the MCP endpoint alone.
	rootHandler = hostValidationMiddleware(
		newHostGuard(httpAddr, cfg.PublicURL, trustedProxiesOf(cfg.TrustedProxies)),
		rootHandler,
	)
	// Second outermost, so the span covers host validation, CORS and the
	// credential check as well as the handler. That placement is the whole
	// point: the MCP span starts after authentication, so it never exists for
	// a refused request, which leaves an operator of a published endpoint
	// unable to see how much traffic is being rejected or how long a rejection
	// takes. Here a refusal is a status code on a span.
	rootHandler = mcpotel.ServerMiddleware(rootHandler)

	// Outermost, so that EVERY response carries the security headers —
	// including the ones written by a middleware that answers instead of
	// forwarding. Host validation used to sit outside this and its 403 went
	// out bare: no nosniff, no CSP, no X-Frame-Options, no Referrer-Policy.
	// A header policy with a hole in it is not a policy, and the hole was in
	// a rejection, which is exactly the response an attacker gets to see.
	rootHandler = securityHeadersMiddleware(inboundLimitsFor(cfg), rootHandler)

	httpServer := newHTTPServer(httpAddr, rootHandler, httpIdleTimeout)
	tlsConfig, tlsErr := tlsConfigFor(cfg.TLSCertFile, cfg.TLSKeyFile)
	if tlsErr != nil {
		return tlsErr
	}
	httpServer.TLSConfig = tlsConfig

	serverErr, startErr := startServing(ctx, cfg, httpServer, httpAddr, listener)
	if startErr != nil {
		return startErr
	}

	select {
	case <-ctx.Done():
		announceDraining(ctx, &draining, cfg.DrainDelay)
		return shutdownHTTPServer(ctx, httpServer)
	case err := <-serverErr:
		return fmt.Errorf("mcp server error (http): %w", err)
	}
}

// startServing binds the listener if the caller did not supply one and serves
// on it in the background, returning the channel that reports a serve failure.
//
// A pre-bound listener wins over the address. This is what lets a caller — the
// tests, above all — reserve the port and hand over the live socket, instead
// of closing a probe listener and racing everything else on the machine to
// re-bind the same address.
//
// Binding here rather than inside the goroutine means a bind failure (a port
// already in use, a socket path that is not writable) is returned as a startup
// error rather than raced against the shutdown select.
func startServing(
	ctx context.Context,
	cfg *config.Config,
	httpServer *http.Server,
	httpAddr string,
	listener net.Listener,
) (<-chan error, error) {
	if listener == nil {
		bound, err := listenHTTP(ctx, httpAddr, cfg.SocketMode)
		if err != nil {
			return nil, fmt.Errorf("binding %q: %w", httpAddr, err)
		}
		listener = bound
	}

	serverErr := make(chan error, 1)
	go func() {
		// ServeTLS is given no filenames on purpose. The pair is already in
		// TLSConfig behind a GetCertificate that re-reads it when it changes,
		// and net/http replaces TLSConfig.Certificates with one load of the
		// named files whenever either name is non-empty: passing them here
		// would pin the certificate to what was on disk at startup, which is
		// the rotation this indirection exists to allow.
		//
		// Both always return an error, so a stop is either the shutdown this
		// process asked for or a failure the caller is handed.
		var err error
		if cfg.TLSCertFile != "" {
			err = httpServer.ServeTLS(listener, "", "")
		} else {
			err = httpServer.Serve(listener)
		}
		if !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
		close(serverErr)
	}()
	return serverErr, nil
}

// poolBinding carries the two registries that make one server serve many
// credentials from the place they are created down to the gate that fills them.
//
// They travel together because they answer the same question from two sides:
// which pooled credential a request belongs to, and which one a session was
// opened by.
type poolBinding struct {
	credentials *credentialStates
	sessions    *sessionOwners
}

func registerHTTPMCPHandlers(ctx context.Context, cfg *config.Config, httpAddr string, pool *serverpool.ServerPool, binding poolBinding, mux *http.ServeMux) {
	if cfg.AuthMode == config.AuthModeOAuth {
		registerOAuthMCPHandlers(ctx, cfg, httpAddr, pool, binding, mux)
		return
	}
	registerLegacyMCPHandlers(ctx, cfg, pool, binding, mux)
}

// mountMCPEndpoint routes the MCP handler to the paths that are the MCP
// endpoint, and answers every other path 404 — unauthenticated.
//
// The endpoint used to be a catch-all: any path, known or not, went through
// the authentication layer, so a probe for a document this server does not
// serve came back 401. That is a lie a scanner believes. Directories that
// sweep /.well-known/oauth-authorization-server and /.well-known/mcp were
// recording those as protected metadata documents when they simply are not
// there, and nothing could tell "exists but needs a token" apart from "does
// not exist". Routing before authenticating is what makes 404 possible.
//
// Which paths count as the endpoint: the root, /mcp, and — when --public-url
// carries a path — that path and its /mcp form. The last two exist for a
// reverse proxy that forwards its prefix instead of stripping it: such a
// deployment already tells the server its public path, so it does not need a
// second flag to say the same thing.
//
// The deadlines are held from the handler on ([holdRequestDeadlines]), so the
// oauth verification and the gate's entry build are not charged to the body
// read or the response, while the Origin and protocol version refusals in
// front, which answer at once, keep the deadlines the listener set.
func mountMCPEndpoint(cfg *config.Config, mux *http.ServeMux, handler http.Handler) {
	guarded := mcpOriginMiddleware(cfg, protocolVersionMiddleware(cfg.Stateless, holdRequestDeadlines(handler)))
	for _, pattern := range mcpEndpointPatterns(cfg) {
		mux.Handle(pattern, guarded)
	}
	mux.HandleFunc("/", notFoundHandler)
}

// isCORSPreflightRequest reports whether a request is a browser's preflight,
// which carries no credential and must be answered rather than authenticated or
// refused on its Origin.
func isCORSPreflightRequest(r *http.Request) bool {
	return r.Method == http.MethodOptions && r.Header.Get(headerRequestMethod) != ""
}

// mcpOriginMiddleware refuses a request to the MCP endpoint whose Origin names a
// host this deployment does not trust, on every method.
//
// The transport specification requires a server to validate Origin on all
// incoming connections and answer 403 when one is present and invalid. The
// process-wide guard in front of every route delegates to the standard library,
// which deliberately exempts GET, HEAD and OPTIONS as safe methods — correct for
// /health and the server card, which are meant to be publicly fetchable, but not
// for the MCP endpoint: with stateful sessions a cross-origin GET opened a real
// SSE stream on someone else's session instead of being refused. Scoping this
// check to the endpoint keeps both intents, rather than trading one for the
// other.
//
// The preflight carve-out is deliberate and matches the CORS middleware in
// front: a browser strips credentials from a preflight, and refusing it here
// would answer the routine permission question with a 403 the client cannot
// interpret.
func mcpOriginMiddleware(cfg *config.Config, next http.Handler) http.Handler {
	trustAll := slices.Contains(cfg.TrustedOrigins, "*")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get(headerOrigin)
		if origin == "" || trustAll || isCORSPreflightRequest(r) {
			next.ServeHTTP(w, r)
			return
		}
		// An origin the operator named is allowed even when the browser calls
		// it cross-site — being deliberately cross-origin is the entire point
		// of --trusted-origins, so this is checked before the fetch metadata.
		if slices.Contains(cfg.TrustedOrigins, origin) {
			next.ServeHTTP(w, r)
			return
		}
		// Fetch metadata then outranks the Origin comparison, exactly as the
		// standard library's own protection treats it. A browser that says the
		// request is same-origin, or that there was no initiating site at all,
		// is authoritative; a desktop client sending an app:// Origin with
		// Sec-Fetch-Site: none is the case that matters, since comparing that
		// Origin against the listen host would refuse it forever.
		switch r.Header.Get(headerSecFetchSite) {
		case "same-origin", "none":
			next.ServeHTTP(w, r)
			return
		case "":
			// No fetch metadata: fall through to the Origin comparison, which
			// is the only signal left.
		default:
			// cross-site or cross-origin, stated by the browser itself.
			writeUntrustedOrigin(w, r)
			return
		}
		if sameOriginAsHost(origin, r.Host) {
			next.ServeHTTP(w, r)
			return
		}
		writeUntrustedOrigin(w, r)
	})
}

// writeUntrustedOrigin refuses a cross-origin request to the MCP endpoint.
func writeUntrustedOrigin(w http.ResponseWriter, r *http.Request) {
	slog.WarnContext(r.Context(), "request refused: untrusted Origin on the MCP endpoint", "method", r.Method)
	(&gateFailure{
		status:  http.StatusForbidden,
		code:    errCodeForbidden,
		message: "Cross-origin request refused: the Origin header names an origin this deployment does not trust.",
	}).write(w, r)
}

// sameOriginAsHost reports whether an Origin names the host the request was sent
// to. It compares the host only, exactly as the standard library's own
// cross-origin protection does — comparing schemes as well would refuse
// same-origin browser traffic to a deployment behind TLS termination.
func sameOriginAsHost(origin, host string) bool {
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return parsed.Host == host
}

// supportedProtocolVersions mirrors the SDK's own list, which is unexported.
// TestProtocolVersions_MatchTheSDK drives the SDK with an unknown version and
// compares this against the list it names, so an SDK bump that adds or drops a
// revision fails loudly instead of silently making this stale.
var supportedProtocolVersions = []string{
	protocolVersionStatelessOnly,
	"2025-11-25",
	"2025-06-18",
	"2025-03-26",
	"2024-11-05",
}

// protocolVersionMiddleware answers an unsupported MCP-Protocol-Version with the
// error the transport specification requires.
//
// The spec says a server that does not implement the requested version MUST
// respond 400 with an UnsupportedProtocolVersionError listing what it does
// support. The SDK produces that only for versions sorting at or above
// 2026-07-28; anything older gets a plain-text 400. That matters because the
// spec's own backward-compatibility rule tells a client that a 400 whose body is
// not a recognizable JSON-RPC error means it is talking to an initialization-era
// server, so it falls back to the withdrawn HTTP+SSE transport — issuing a GET,
// which a stateless deployment answers 405. The client ends with no transport at
// all instead of the single retry the supported list would have told it to make.
func protocolVersionMiddleware(stateless bool, next http.Handler) http.Handler {
	supported := supportedProtocolVersionsFor(stateless)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested := r.Header.Get("MCP-Protocol-Version")
		if requested == "" || slices.Contains(supported, requested) {
			next.ServeHTTP(w, r)
			return
		}
		writeUnsupportedProtocolVersion(w, r, supported, requested)
	})
}

// supportedProtocolVersionsFor narrows the advertised list to what this
// deployment can actually negotiate.
//
// The SDK's StreamableServerTransport.SupportsProtocolVersion refuses every
// revision at or above 2026-07-28 unless the transport is stateless, because
// SEP-2575 has no session concept to fall back on. A stateful deployment that
// listed 2026-07-28 among its supported versions would be handing a client the
// one answer that cannot work: the error body exists to say what to retry with.
func supportedProtocolVersionsFor(stateless bool) []string {
	if stateless {
		return supportedProtocolVersions
	}
	narrowed := make([]string, 0, len(supportedProtocolVersions))
	for _, version := range supportedProtocolVersions {
		if version < protocolVersionStatelessOnly {
			narrowed = append(narrowed, version)
		}
	}
	return narrowed
}

// protocolVersionStatelessOnly is the first revision the streamable transport
// serves only in stateless mode.
const protocolVersionStatelessOnly = "2026-07-28"

// unsupportedVersionError is the wire shape of the error the transport
// specification names for a protocol version the server does not implement. It
// is a typed struct rather than a map so the JSON encoding cannot fail, which
// is what lets the write below be total.
//
// The id is recovered from the request and omitted when there is none, for the
// reasons on [jsonRPCError]. The spec's own example of this error carries an
// id, and the SDK's equivalent errors do too, so before this the same server
// answered the same client with two different correlation behaviors depending
// on which layer refused.
type unsupportedVersionError struct {
	JSONRPC string                    `json:"jsonrpc"`
	ID      json.RawMessage           `json:"id,omitempty"`
	Error   unsupportedVersionErrBody `json:"error"`
}

// unsupportedVersionErrBody is the JSON-RPC error object of that response.
type unsupportedVersionErrBody struct {
	Code    int                       `json:"code"`
	Message string                    `json:"message"`
	Data    unsupportedVersionErrData `json:"data"`
}

// unsupportedVersionErrData carries what the client needs to retry: the
// revisions this deployment negotiates, and the one it asked for.
type unsupportedVersionErrData struct {
	Supported []string `json:"supported"`
	Requested string   `json:"requested"`
}

// writeUnsupportedProtocolVersion emits the JSON-RPC error body the spec names,
// carrying the versions this server does support so the client can retry once
// with one of them rather than guessing or downgrading its transport.
func writeUnsupportedProtocolVersion(w http.ResponseWriter, r *http.Request, supported []string, requested string) {
	var body unsupportedVersionError
	body.JSONRPC = "2.0"
	body.ID = requestIDFromBody(r)
	body.Error.Code = codeUnsupportedProtocolVersion
	body.Error.Message = "unsupported protocol version"
	body.Error.Data.Supported = supported
	body.Error.Data.Requested = requested

	w.Header().Set(hdrContentType, mimeJSON)
	w.WriteHeader(http.StatusBadRequest)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.ErrorContext(r.Context(), "failed to write unsupported-protocol-version response", "error", err)
	}
}

// mountDiscoveryCard builds the SEP-2127 server card and mounts it, with its
// preflight, at every path the card is published at.
//
// The card paths serve two different documents, which is the whole point.
// The extension reserves `<streamable-http-url>/server-card`, and every form of
// that URL this server answers gets the SEP-2127 card: identity and how to
// connect, and no primitives, because that extension omits them on purpose (see
// cmd/server/discovery_card.go). The MCP endpoint answers at the root and at
// /mcp, so the card is at /server-card and at /mcp/server-card, and each again
// under --public-url's path prefix. The /mcp form is the one a client derives
// from an endpoint published as https://host/mcp, which is the example the
// extension itself gives; it used to answer 404, because a --public-url whose
// path is exactly /mcp names no prefix (see [publicURLPath]) and the card was
// mounted at /server-card alone. A path that only ends in /mcp, such as
// /gitlab/mcp, is a prefix like any other, so its card is at
// /gitlab/mcp/server-card either way. A card is application-level metadata
// about one server rather than the site-wide metadata /.well-known is reserved
// for, and the extension has said so in writing since commit 10e958fa
// (2026-06-08).
//
// The .well-known path the earlier draft recommended keeps the enumerating
// SEP-1649 document, mounted by the caller. Scanners written against that
// draft are already fetching it, and it is the only unauthenticated answer this
// project publishes to what the server can do, so breaking it would cost
// something and gain nothing. Both used to answer the enumerating document,
// differing only in Content-Type. That put the older shape at the location
// reserved for the newer one, and a deployment that wanted to be conformant had
// to shadow this route with a static file in its reverse proxy.
//
// What is not mounted is the AI Catalog at /.well-known/ai-catalog.json, which
// answers the catch-all's unauthenticated 404. A catalog lists what a whole
// host publishes, and only whoever runs the host knows that: this process is
// one entry in it at most, often behind a prefix on a host serving other
// things. The HTTP server mode guide shows the entry that points at this card.
//
// The card is identity and connection metadata, so it is built here, once,
// rather than through the build-once-in-the-background dance the enumerating
// document needs: it registers no catalog and opens no session. A failure can
// only be a marshaling bug, and the routes answer 503 rather than serving a
// card this process could not render. The warning names every path it
// disables, because an operator reading it is about to check the one their
// proxy or their AI Catalog points at.
func mountDiscoveryCard(ctx context.Context, cfg *config.Config, mux *http.ServeMux, preflight http.HandlerFunc) {
	paths := discoveryCardPaths(cfg)
	cardJSON, err := buildDiscoveryCardFn(cfg)
	if err != nil {
		slog.WarnContext(ctx, "failed to build the server card, these paths answer 503: "+
			strings.Join(paths, ", "), "error", err)
	}
	tag := entityTagFor(cardJSON)
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(headerAllowOrigin, "*")
		if cardJSON == nil {
			writeCardUnavailable(w)
			return
		}
		writeServerCard(w, r, tag, cardJSON)
	}
	for _, path := range paths {
		mux.HandleFunc("OPTIONS "+path, preflight)
		mux.HandleFunc("GET "+path, handler)
	}
}

// mcpEndpointPatterns lists the ServeMux patterns the MCP handler is mounted
// on. "/{$}" is the exact root: the bare "/" pattern would be the catch-all
// this routing exists to remove.
func mcpEndpointPatterns(cfg *config.Config) []string {
	// The trailing-slash forms are mounted explicitly. The catch-all this
	// routing replaced served them, so a client or proxy configured with
	// ".../mcp/" kept working; exact patterns alone would 404 it, which is a
	// regression dressed up as strictness. ServeMux would redirect "/mcp/" to
	// "/mcp" on its own only if "/mcp/" were a registered subtree, and that
	// would swallow every path beneath it — the opposite of what this routing
	// is for.
	patterns := []string{"/{$}", mcpEndpointPath, mcpEndpointPath + "/{$}"}
	prefix := publicURLPath(cfg.PublicURL)
	if prefix == "" {
		return patterns
	}
	return append(patterns,
		prefix,
		prefix+"/{$}",
		prefix+mcpEndpointPath,
		prefix+mcpEndpointPath+"/{$}",
	)
}

// serverCardMediaType picks the media type for the path the card was fetched
// from, matching on the suffix so a deployment mounting the card under
// --public-url's path prefix is classified the same way.
func serverCardMediaType(requestPath string) string {
	if strings.HasSuffix(requestPath, serverCardLegacyPath) {
		return mimeJSON
	}
	return mimeServerCard
}

// publicPaths returns each given path, plus its form under the --public-url
// path prefix when the deployment publishes one.
//
// A proxy that forwards its prefix rather than stripping it reaches this
// server at /prefix/health, not /health. The prefix is not new configuration:
// --public-url already tells the server the path it is published under.
func publicPaths(cfg *config.Config, paths ...string) []string {
	prefix := publicURLPath(cfg.PublicURL)
	if prefix == "" {
		return paths
	}
	// No capacity hint: these are a handful of routes registered once at
	// startup, and a hint is a number no test can tell from another.
	var out []string
	for _, path := range paths {
		out = append(out, path, prefix+path)
	}
	return out
}

// publicURLPath extracts the path component of --public-url, normalized to
// have no trailing slash. It returns "" for a path-less origin, whose
// requests already arrive at the root.
//
// It returns "" for a URL whose path is exactly /mcp too, because that names
// the endpoint rather than a prefix in front of it: the MCP endpoint, and the
// server card at /mcp/server-card, are mounted there whatever --public-url
// says. Treating it as a prefix would mount /mcp/server-card a second time,
// which ServeMux refuses with a panic at startup.
func publicURLPath(publicURL string) string {
	if publicURL == "" {
		return ""
	}
	u, err := url.Parse(publicURL)
	if err != nil {
		return ""
	}
	path := strings.TrimSuffix(u.Path, "/")
	if path == "" || path == mcpEndpointPath {
		return ""
	}
	return path
}

// notFoundHandler answers a path this server does not serve, without asking
// who is calling: whether a document exists is not a secret, and pretending
// otherwise is what made the 401 catch-all misleading.
func notFoundHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set(hdrContentType, mimeJSON)
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`{"error":"not found"}` + "\n"))
}

// streamableHTTPOptions builds the StreamableHTTPOptions shared by the legacy
// and OAuth handler paths. In stateless mode the SDK ignores SessionTimeout
// because no session outlives its request.
func streamableHTTPOptions(cfg *config.Config) *mcp.StreamableHTTPOptions {
	return &mcp.StreamableHTTPOptions{
		SessionTimeout:      cfg.SessionTimeout,
		Stateless:           cfg.Stateless,
		JSONResponse:        cfg.JSONResponse,
		MaxRequestBodyBytes: cfg.MaxRequestBodyBytes,
		// The SDK refuses a non-loopback Host on a connection accepted over
		// loopback, which is every reverse proxy in the deployment guide:
		// they preserve the client's Host and connect to 127.0.0.1. The check
		// is worth keeping and is kept, in [hostGuard], which is the only
		// layer that can see --public-url and --trusted-proxies and so can
		// tell a declared host from a rebinding attempt. Leaving both on
		// would refuse here what the guard admitted, and the SDK's refusal is
		// plain text besides, which is the one body shape a Streamable HTTP
		// client must not be handed.
		DisableLocalhostProtection: true,
		// Always propagate client aborts into handler contexts so in-flight
		// GitLab API calls are cancelled when the POST is abandoned. The SDK
		// applies this to new-protocol (2026-07-28) requests only, and only
		// in stateless mode; [requestCarriers] covers everything else, which
		// is every client that has no notifications/cancelled to send.
		PropagateRequestCancellation: true,
		// The SDK keeps a streamed POST alive with a comment after this much
		// silence, committing it before its first event if it must, so a slow
		// tool call outlives a proxy's idle timeout. The interval is the one
		// [sseAwareWriter] keeps the other streams alive at; the SDK's own
		// default is 30 seconds.
		StreamKeepAlive: sseKeepAliveInterval,
	}
}

// tokenCacheSweepInterval derives the expired-entry sweep cadence from the
// cache TTL: often enough that a dead entry does not outlive its usefulness by
// much, rarely enough that the sweep's write lock is not a recurring cost on a
// map that is read on every authenticated request.
func tokenCacheSweepInterval(ttl time.Duration) time.Duration {
	return max(ttl/tokenCacheSweepDivisor, tokenCacheSweepMinInterval)
}

func registerOAuthMCPHandlers(ctx context.Context, cfg *config.Config, _ string, pool *serverpool.ServerPool, binding poolBinding, mux *http.ServeMux) {
	// The protected-resource identifier is the advertised public origin
	// (validated at config load: https, no fragment, no trailing slash) —
	// RFC 9728 §1.2. Deriving it from the bind address produced host-less
	// http:// identifiers, and behind any TLS-terminating proxy the wrong
	// origin. The metadata URL is derived per RFC 9728 §3: the well-known
	// segment is inserted between host and path, so a resource with a path
	// (https://mcp.example.com/gitlab) serves metadata at
	// /.well-known/oauth-protected-resource/gitlab.
	resourceID := cfg.PublicURL
	resourceMetadataURL := oauth.MetadataURLFor(resourceID)
	mcpHandler := mcp.NewStreamableHTTPHandler(serverFromRequestContext, streamableHTTPOptions(cfg))

	// The scope demanded is the least privilege this deployment can work
	// with, not a constant: the verifier reports a token's real scopes, and
	// the SDK requires every listed scope to be present, so a hardcoded
	// "api" would 403 a read_api token on a server that cannot write.
	requiredScope := oauth.RequiredScope(cfg.ReadOnly, cfg.SafeMode)

	// The limiter is shared with the guard in front: both charge failures to
	// the same per-address budget, so a caller cannot get a fresh allowance
	// by failing at a different layer. The gate reaches it only for the pool
	// rejections the guard cannot see.
	authLimiter := authFailureLimiter(cfg)
	sourceBudget := transportFailureBudget(cfg)
	sprayBudget := authSprayBudget(cfg)
	networkBudget := authNetworkBudget(cfg)
	blockCounts := &authBlockCounters{}
	observeAuthBlocks(blockCounts)
	// One structure for the rejections of both layers: the guard records what
	// its verification learned, and the gate reads it back for the one verdict
	// it can reach too, a credential GitLab accepted and refused the
	// permission to read its own user.
	rejectedTokens := oauth.NewRejectedTokens(rejectedTokenMaxSize, rejectedTokenTTL)
	// The pool records here too, when it learns of a credential it already
	// serves that it carries neither read_api nor api, so the guard answers
	// the next request with it from memory.
	pool.RememberBelowMinimum(rejectedTokens.RecordBelowMinimum)
	gate := &mcpServerGate{
		pool:               pool,
		gitlabURLs:         cfg.InstanceURLs(),
		limiter:            authLimiter,
		sourceBudget:       sourceBudget,
		spray:              sprayBudget,
		network:            networkBudget,
		blocks:             blockCounts,
		trustedProxyHeader: cfg.TrustedProxyHeader,
		trustedProxies:     trustedProxiesOf(cfg.TrustedProxies),
		sessions:           binding.sessions,
		credentials:        binding.credentials,
		// The same challenge the guard in front emits, minus its error
		// parameters: a gate rejection is a pool failure, not a verdict on
		// the credential, but a client reaching it must still be told the
		// scope and where the metadata lives.
		challenge:        oauthChallenge(requiredScope, resourceMetadataURL),
		bearerOnly:       true,
		oauthMode:        true,
		rejected:         rejectedTokens,
		held:             processHeldRequests,
		statefulSessions: processStatefulSessions,
		stateless:        cfg.Stateless,
	}

	tokenCache := oauth.NewTokenCache()
	cacheTTL := oauthCacheTTL(cfg.OAuthCacheTTL)
	// A token that never returns is never read, so lazy eviction never reaches
	// it. The cache's capacity bounds how many such entries there can be;
	// sweeping on a fraction of the TTL is what gives their memory back once
	// the traffic that stored them has stopped.
	go tokenCache.RunCleanup(ctx, tokenCacheSweepInterval(cacheTTL))
	// The token is verified against the instance the request selected, not
	// against a single instance fixed at startup: a token is only ever valid
	// for the GitLab that issued it. The resolver is the operator's
	// allow-list, so a caller cannot name an instance of their own and be
	// handed the bearer token — which is what made a free-form GITLAB-URL
	// header unacceptable in oauth mode in the first place.
	resolveInstance := func(r *http.Request) (string, error) {
		// Ahead of the resolver for the message, not for the decision: the
		// resolver refuses an absent header on a multi-instance deployment
		// too, and this gate turns the same refusal into the wording each
		// auth mode may use. See requireExplicitInstance.
		if err := requireExplicitInstance(r, cfg.InstanceURLs()); err != nil {
			return "", err
		}
		options, err := serverpool.ResolveRequestOptionsFor(r, cfg.InstanceURLs())
		if err != nil {
			return "", err
		}
		return options.GitLabURL, nil
	}
	verifier := oauth.NewGitLabVerifierFor(resolveInstance, cfg.SkipTLSVerify, cacheTTL, tokenCache, cfg.OAuthClientUIDs...)
	if len(cfg.OAuthClientUIDs) > 0 {
		slog.InfoContext(ctx, "admitting only tokens issued to the pinned OAuth applications; personal access tokens are refused",
			"applications", len(cfg.OAuthClientUIDs))
	}
	// Resolved once and handed to both the metadata document and the guard, so
	// the page the document publishes as resource_documentation and the page
	// the recipient refusal names as error_uri cannot be two different pages.
	links := oauth.ResourceLinks{
		Documentation:  cfg.ResourceDocumentation,
		Policy:         cfg.ResourcePolicyURI,
		TermsOfService: cfg.ResourceTermsURI,
	}
	guard := &bearerGuard{
		verify: verifier,
		// The cache the verifier writes to, read back by the guard for one
		// question only: whether this deployment is already serving the
		// presented credential. That is what keeps an address block from
		// refusing a caller whose token was verified before the address was
		// spent, and it asks nothing the verifier would not have asked.
		verified:           tokenCache.Get,
		resolveInstance:    resolveInstance,
		instances:          cfg.InstanceURLs(),
		rejected:           rejectedTokens,
		limiter:            authLimiter,
		sourceBudget:       sourceBudget,
		spray:              sprayBudget,
		network:            networkBudget,
		blocks:             blockCounts,
		trustedProxyHeader: cfg.TrustedProxyHeader,
		trustedProxies:     trustedProxiesOf(cfg.TrustedProxies),
		metadataURL:        resourceMetadataURL,
		documentationURL:   links.DocumentationURL(),
		// The door asks only for what every action needs. Whether a
		// particular action may write is settled per action, against the
		// surface the pool built for this token's real authority.
		minimumScope:    oauth.MinimumScope,
		advertisedScope: requiredScope,
	}
	// The gate answers a credential it finds below the minimum in the guard's
	// words and with its challenge, which the guard repeats from memory.
	gate.guard = guard
	// No Scopes: the guard in front owns the minimum (ADM-002), and the SDK
	// would require every listed scope literally, refusing behind the guard's
	// back a fine-grained token the guard admitted as unknown authority, whose
	// one scope is granular and never read_api.
	authMiddleware := auth.RequireBearerToken(verifier, &auth.RequireBearerTokenOptions{ResourceMetadataURL: resourceMetadataURL})
	prm := oauth.NewProtectedResourceHandler(resourceID, cfg.InstanceURLs(), oauth.SupportedScopes(cfg.ReadOnly, cfg.SafeMode), links)
	// One path, the one RFC 9728 §3 derives from this deployment's resource
	// identifier and the one the challenge above advertises, so the document
	// answers where a client looks for it and nowhere else. What was here
	// before also mounted a "/{rest...}" wildcard, which made a host running
	// several MCP servers answer for its neighbors: see oauth.MetadataPathFor
	// for why the path-less form is not mounted alongside it. An exact pattern
	// is exact in Go only while it does not end in a slash, which is why the
	// derivation trims one.
	//
	// Mounted without a method restriction so the SDK handler answers the CORS
	// preflight itself (OPTIONS → 204 with Access-Control-Allow-Origin: *); a
	// "GET "-restricted pattern would send the preflight to the catch-all gate
	// and 401 it, locking out browser-based clients that fetch PRM
	// cross-origin (claude.ai).
	mux.Handle(oauth.MetadataPathFor(resourceID), metadataDocument(prm))
	// Bearer only: oauth mode advertises the RFC 6750 scheme, so the legacy
	// PRIVATE-TOKEN header alias is not silently rewritten into it here —
	// what the challenge advertises is exactly what is accepted.
	//
	// The guard wraps the SDK middleware rather than replacing it: only the
	// SDK can publish the token info its streamable handler reads back, so
	// it stays, and its verification is a cache hit on what the guard has
	// already resolved.
	mountMCPEndpoint(cfg, mux, guard.middleware(authMiddleware(gate.middleware(carriedMCPHandler(mcpHandler)))))
	startPeriodicCleanup(ctx, tokenCache.Cleanup)
	startPeriodicCleanup(ctx, rejectedTokens.Cleanup)
	if authLimiter != nil {
		startPeriodicCleanup(ctx, authLimiter.Cleanup)
	}
	if sourceBudget != nil {
		startPeriodicCleanup(ctx, sourceBudget.cleanup)
	}
	if sprayBudget != nil {
		startPeriodicCleanup(ctx, sprayBudget.Cleanup)
	}
	startPeriodicCleanup(ctx, networkBudget.Cleanup)
	slog.InfoContext(ctx, "oauth mode enabled", "cache_ttl", cacheTTL, "resource", resourceID, "metadata_url", resourceMetadataURL)
}

// oauthCacheTTL returns a TTL the verifier can actually work with.
//
// The value is not only a cache lifetime: the verifier stamps it into
// auth.TokenInfo.Expiration, and the SDK's bearer middleware refuses a token
// whose expiration has passed. A zero or negative TTL therefore expires every
// token the instant it is verified, and the server answers 401 to every
// request carrying a perfectly valid credential.
//
// The flag and the variable both refuse such a value at startup, in either
// authentication mode ([refuseNonPositiveOAuthCacheTTL]). Normalizing here as
// well keeps the invariant at the point that depends on it: a Config built by
// a path that skipped that validation, a test constructing a zero value among
// them, cannot produce that server either.
func oauthCacheTTL(configured time.Duration) time.Duration {
	if configured > 0 {
		return configured
	}
	slog.Warn("oauth cache ttl is not positive; using the default",
		"configured", configured, "using", config.DefaultOAuthCacheTTL)
	return config.DefaultOAuthCacheTTL
}

func registerLegacyMCPHandlers(ctx context.Context, cfg *config.Config, pool *serverpool.ServerPool, binding poolBinding, mux *http.ServeMux) {
	authLimiter := authFailureLimiter(cfg)
	if authLimiter != nil {
		startPeriodicCleanup(ctx, authLimiter.Cleanup)
	}
	sourceBudget := transportFailureBudget(cfg)
	if sourceBudget != nil {
		startPeriodicCleanup(ctx, sourceBudget.cleanup)
	}
	sprayBudget := authSprayBudget(cfg)
	if sprayBudget != nil {
		startPeriodicCleanup(ctx, sprayBudget.Cleanup)
	}
	networkBudget := authNetworkBudget(cfg)
	startPeriodicCleanup(ctx, networkBudget.Cleanup)
	blockCounts := &authBlockCounters{}
	observeAuthBlocks(blockCounts)
	// Legacy mode keeps no negative cache of invalid tokens (the failure
	// budgets bound those), but it does remember a token GitLab accepted and
	// refused the permission to read its own user, and one that carries
	// neither read_api nor api: both refusals are uncharged, so nothing else
	// stops the same token costing a probe on every request. Same structure
	// and sizes as the OAuth one (ADM-006). The pool records the second kind
	// here too, when it learns it of a credential it already serves.
	rejectedTokens := oauth.NewRejectedTokens(rejectedTokenMaxSize, rejectedTokenTTL)
	startPeriodicCleanup(ctx, rejectedTokens.Cleanup)
	pool.RememberBelowMinimum(rejectedTokens.RecordBelowMinimum)
	gate := &mcpServerGate{
		pool:               pool,
		gitlabURLs:         cfg.InstanceURLs(),
		limiter:            authLimiter,
		sourceBudget:       sourceBudget,
		spray:              sprayBudget,
		network:            networkBudget,
		blocks:             blockCounts,
		trustedProxyHeader: cfg.TrustedProxyHeader,
		trustedProxies:     trustedProxiesOf(cfg.TrustedProxies),
		sessions:           binding.sessions,
		credentials:        binding.credentials,
		challenge:          legacyAuthChallenge,
		rejected:           rejectedTokens,
		held:               processHeldRequests,
		statefulSessions:   processStatefulSessions,
		stateless:          cfg.Stateless,
	}
	mcpHandler := mcp.NewStreamableHTTPHandler(serverFromRequestContext, streamableHTTPOptions(cfg))
	mountMCPEndpoint(cfg, mux, gate.middleware(carriedMCPHandler(mcpHandler)))
}

// periodicCleanupInterval is how often the expiring caches (token identities,
// rejected tokens, failure budgets) are swept. A var only so a test can make
// the tick arrive; nothing at runtime writes it.
var periodicCleanupInterval = tenancy.AuthSweepInterval // register row AUB-005

// startPeriodicCleanup runs cleanup on every tick until ctx ends.
//
// The interval is read before the loop starts rather than by the loop, which
// changes nothing at runtime, since nothing writes it. In a test binary it
// keeps the read on the goroutine that set the server up, which the test
// waits for, so a later test that shortens the interval does not race a loop
// an earlier test's server started and the scheduler ran late.
func startPeriodicCleanup(ctx context.Context, cleanup func()) {
	interval := periodicCleanupInterval
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cleanup()
			}
		}
	}()
}

// processStartTime marks when this process began serving.
//
// Package-level initialization runs before main, so this is the earliest
// instant the program can observe about itself. Tests do not override it:
// newHealthResponse takes both instants as parameters instead, so uptime is
// deterministic without a mutable package-level clock.
var processStartTime = time.Now()

// logIgnoredRequestOptions reports request-scoped configuration headers that
// were intentionally ignored because the server was started with fixed CLI
// configuration. The token is named by its keyed per-process digest
// ([serverpool.CredentialHash]) and by none of its characters.
func logIgnoredRequestOptions(token string, options serverpool.RequestOptions) {
	if !options.HasIgnoredOptions() {
		return
	}
	slog.Warn( //#nosec G706 -- structured log uses constant option names and a keyed digest of the token only
		"request options ignored due to MCP configuration",
		"ignored_options", options.IgnoredOptionsCopy(),
		telemetry.LogFieldCredentialHash, serverpool.CredentialHash(token),
	)
}

// reportStartupConfiguration writes what startup has to say about how this
// process was configured, once the logger the operator asked for is in place,
// and reports whether startup may continue.
//
// The order is the log's: the retired variable names first, since a refusal
// there ends the run before anything else is worth saying; then the transport,
// whose choice could not be logged before this handler existed; then the
// variables and the flags a stdio run ignores, after the transport because the
// lines written under --transport=auto refer to that choice, and the flags
// last, since a refusal of one ends the run. See http_only_flags.go.
//
// One function rather than four statements in main, whose body is at the
// limit of what the maintainability check accepts.
func reportStartupConfiguration(choice transportDecision, hcfg *httpConfig) bool {
	if !reportRetiredEnvNames() {
		return false
	}
	choice.explain()
	reportStdioIgnoredVariables(choice)
	return reportStdioIgnoredFlags(choice, hcfg)
}

// reportRetiredEnvNames says what this environment still sets under a name
// 3.1.0 removed, and reports whether startup may continue.
//
// It runs once, early, from main alone (through [reportStartupConfiguration]).
// Its predecessor warned about what had been read and so had to run as late as
// startup allowed, when the last configuration read was done. Nothing reads
// these names now, so the answer is the same at any moment and the earliest
// one is the useful one: a deployment that is about to be refused should be
// refused before it builds a catalog.
//
// It runs after the dotenv files are loaded, which is the other half of being
// correct here: a name set in ~/.gitlab-mcp-server.env configures a deployment
// exactly as much as one exported in the shell, and a check placed above that
// load would see neither.
//
// Refusing is reserved for the three that withhold part of what the server
// serves: GITLAB_READ_ONLY, GITLAB_SAFE_MODE and EXCLUDE_TOOLS. A deployment
// carrying GITLAB_READ_ONLY=true, or EXCLUDE_TOOLS=project.delete, and nothing
// else asked not to be served writes, or that action, and starting anyway
// would serve them on the strength of a variable this version stopped reading.
// The rest are reported and start, because being configured with a tier or a
// log level nobody chose is worth a line and not an outage.
func reportRetiredEnvNames() bool {
	refuse, warn := config.RetiredEnvUses()
	for _, line := range warn {
		slog.Warn(line) //#nosec G706 -- the text is built by config from its own compile-time name list
	}
	for _, line := range refuse {
		//#nosec G706 -- as above: the variable name is one of this package's own constants
		slog.Error(line + ", and this deployment will not be started under a capability it did not ask for")
	}
	return len(refuse) == 0
}

// transportFailureBudget builds the secondary authentication budget, or nil
// when there is nothing for it to catch.
//
// It exists only when a proxy header is trusted, because that is the only
// configuration in which the primary budget's key is chosen by the caller.
// Without one, [clientIP] already returns RemoteAddr and a second limiter over
// the same string would just halve the budget.
func transportFailureBudget(cfg *config.Config) *transportBudget {
	if !tenancy.TransportSourceBudgetOn(cfg.TrustedProxyHeader) { // register row AUB-002
		return nil
	}
	// A zero fast window switches the fast budget off, and not this one: it
	// catches header rotation, which is a different question, so it keeps the
	// default window rather than inheriting a zero that would make every
	// record lapse instantly. The limiter and the accounting share the window
	// resolved here.
	window := windowOrDefault(cfg.AuthFailureWindow, config.DefaultAuthFailureWindow)
	return newTransportBudget(serverpool.NewAuthRateLimiter(transportFailureLimit, window), window)
}

// applyLocalFilesystemPolicy settles whether tool handlers may name paths on
// the machine this process runs on, from the parsed flag.
//
// [toolutil] infers the same answer at init time by scanning os.Args, which is
// the right default for a deployment that never heard of the policy and the
// wrong one whenever the two parsers disagree. They disagree on a repeated
// flag: the scanner stops at the first --http token, Go's flag package calls
// Set for every occurrence and keeps the last, so `--http=false --http` served
// HTTP with every caller-supplied path still honored. Settling it here from
// the value the server actually runs on removes the second parser's vote.
func applyLocalFilesystemPolicy(useHTTP bool) {
	toolutil.SetLocalFilesystemAccess(!useHTTP)
}

// parseLogLevel converts a LOG_LEVEL string to slog.Level.
// Accepts: debug, info, warn, error (case-insensitive). Defaults to info.
func parseLogLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// maxInboundJSONDepth is how deeply a request body may nest JSON containers.
//
// It is a coarse backstop rather than the precise argument bound
// ([toolutil.DefaultMaxArgumentDepth]), and it exists because the precise one
// cannot reach far enough: the SDK unmarshals params._meta into a
// map[string]any for EVERY method before any receiving middleware runs, with a
// decoder that has no depth guard and is quadratic in nesting depth. A deeply
// nested _meta on a bare ping therefore costs what MP-01's tools/call payload
// costs, and nothing downstream is in a position to refuse it. Set above the
// argument bound so a legitimate call refused anywhere is refused by the check
// that can explain itself.
const maxInboundJSONDepth = 100

// inboundLimits are the ceilings the front door puts on a request body before
// any handler, decoder or route reads it.
type inboundLimits struct {
	// maxBytes is the largest body that will be read. Zero means the SDK's
	// own default, which is what the streamable handler would apply anyway.
	maxBytes int64
	// maxDepth is the deepest JSON nesting the body may contain. Zero
	// disables the check.
	maxDepth int
}

// inboundLimitsFor derives the front door's ceilings from the deployment's
// configuration.
//
// The byte cap is the CONFIGURED one, not a constant. It used to be a
// hardcoded 10 MiB here, and since the SDK then wrapped this already-wrapped
// body with its own limiter, the tighter of the two bound: above 10 MiB that
// was always the constant, so `--max-request-body-bytes=52428800` really
// served 10485760 and said so in a 413 naming a number the operator never
// typed. That mattered for the documented inline-upload workflow
// (content_base64), which the raised cap exists for.
func inboundLimitsFor(cfg *config.Config) inboundLimits {
	return inboundLimits{maxBytes: cfg.MaxRequestBodyBytes, maxDepth: maxInboundJSONDepth}
}

// securityHeadersMiddleware adds standard security headers to every HTTP response
// and enforces the inbound body limits.
func securityHeadersMiddleware(limits inboundLimits, next http.Handler) http.Handler {
	maxBytes := limits.maxBytes
	if maxBytes <= 0 {
		maxBytes = mcp.DefaultMaxRequestBodyBytes
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		w.Header().Set(hdrCacheControl, cacheControlNoStore)
		w.Header().Set("Referrer-Policy", "no-referrer")
		// A server request's body is never nil (net/http hands an empty one
		// http.NoBody), so every request is wrapped.
		r.Body = http.MaxBytesReader(w, newDepthLimitedBody(r.Body, limits.maxDepth), maxBytes)
		next.ServeHTTP(w, r)
	})
}

// depthLimitedBody fails a read once the JSON streaming through it nests past
// the ceiling.
//
// Streaming rather than buffering is the point: judging the shape of a body by
// reading it whole would introduce the memory amplification the byte cap
// exists to prevent, and would do it on every request rather than on the
// pathological ones. The scan carries no more state than a depth counter and
// two flags, so it costs a pass over bytes the server was going to read
// anyway.
type depthLimitedBody struct {
	body    io.ReadCloser
	scanner *toolutil.JSONDepthScanner
	limit   int
}

// newDepthLimitedBody wraps body, or returns it unchanged when the check is
// disabled.
func newDepthLimitedBody(body io.ReadCloser, limit int) io.ReadCloser {
	if limit <= 0 {
		return body
	}
	return &depthLimitedBody{body: body, scanner: toolutil.NewJSONDepthScanner(limit), limit: limit}
}

func (b *depthLimitedBody) Read(p []byte) (int, error) {
	if b.scanner.Exceeded() {
		return 0, b.tooDeep()
	}
	n, err := b.body.Read(p)
	// An empty read scans nothing: the scanner answers false for no bytes once
	// the check above has said it was not already past the limit.
	if b.scanner.Scan(p[:n]) {
		// The bytes read so far are dropped along with the error: the request
		// is being refused, and handing back a prefix would leave the decoder
		// behind us to fail on a truncated document with a message about
		// syntax rather than about the ceiling.
		return 0, b.tooDeep()
	}
	return n, err
}

// tooDeep is the refusal the SDK renders as a 400 naming the ceiling, since
// its streamable handler answers a body error with the error's own text.
func (b *depthLimitedBody) tooDeep() error {
	return fmt.Errorf("request body nests JSON deeper than %d levels", b.limit)
}

func (b *depthLimitedBody) Close() error { return b.body.Close() }

// buildTrustedOrigins merges the explicit --trusted-origins list with the
// origin of --public-url (deduplicated). Seeding the public-url origin makes
// the deployment self-consistent: a browser client on the deployment's own
// declared origin is exactly the same-domain case, and in oauth mode
// public-url is mandatory, so the origin RFC 9728 discovery points at is
// trusted without extra configuration. A public-url with no parseable
// origin is skipped here; config validation rejects a malformed one.
func buildTrustedOrigins(csv, publicURL string) []string {
	seen := map[string]bool{}
	var origins []string
	add := func(o string) {
		o = strings.TrimSpace(o)
		if o == "" || seen[o] {
			return
		}
		seen[o] = true
		origins = append(origins, o)
	}
	for o := range strings.SplitSeq(csv, ",") {
		add(o)
	}
	if publicURL != "" {
		if u, err := url.Parse(publicURL); err == nil && u.Host != "" {
			add(u.Scheme + "://" + u.Host)
		}
	}
	return origins
}

// CORS values for the MCP endpoint. The header list is the union of what the
// transport defines and what this server reads: a browser sends only the
// headers it was told it may send, so anything omitted here becomes a header
// a browser client silently cannot use.
const (
	corsAllowMethods = "GET, POST, DELETE, OPTIONS"
	// corsBaseAllowHeaders is what every mode accepts. The credential
	// headers a given mode honors are appended by corsAllowHeadersFor:
	// advertising one a mode ignores tells a browser client to send
	// something that cannot work.
	// Mcp-Method and Mcp-Name are REQUIRED by the SDK from protocol 2026-07-28
	// onwards — a POST without Mcp-Method is rejected before any handler runs.
	// Omitting them here meant the preflight refused the very headers the
	// server then demanded, so no browser client could speak the current
	// protocol at all, whatever its origin was allowed to do.
	//
	// Mcp-Param-* is not a fixed family: each name is derived from an
	// x-mcp-header annotation on a tool parameter, so this list is built from
	// the annotation this server actually declares. Naming ones it does not
	// declare authorizes nothing, and omitting the one it does reintroduces
	// the same failure for every call on the default surface — a browser drops
	// the unauthorized header, and the server rejects the call for its
	// absence.
	//
	// If-None-Match is here because this middleware answers the preflight for
	// every trusted origin, on every path, before the route's own handler is
	// reached: a card route's preflight echoes whatever the browser asks for,
	// and a trusted origin never gets that far. Leaving it out therefore
	// disabled conditional requests for exactly the origins the operator
	// trusts most, while an unlisted origin kept them, which is backwards.
	corsBaseAllowHeaders = "Authorization, Content-Type, Accept, If-None-Match, " +
		"Mcp-Session-Id, Mcp-Protocol-Version, Last-Event-ID, " +
		"Mcp-Method, Mcp-Name, " + dynamictools.ExecuteActionHeaderName
	// The session and protocol headers are unsafelisted response headers, so
	// a browser cannot read them unless they are exposed by name.
	//
	// WWW-Authenticate is in that same category, and leaving it out defeated
	// the discovery the challenge exists for: a cross-origin browser client
	// got the 401 but could not read the header, so it could not learn the
	// resource_metadata URL and could not start the OAuth flow. The one
	// audience CORS serves was the one audience automatic discovery did not
	// reach.
	//
	// Retry-After is the same shape of omission one status code over. The
	// server answers 429 and 503 with it — an auth-failure lockout, the
	// tool-call limiter, and GitLab's own throttle passed through — and a
	// browser client that cannot read it has to guess a backoff, which is how
	// a rate limit turns into a retry storm against the limit that caused it.
	//
	// ETag joins them for the same reason If-None-Match is in the allow-list
	// above: a validator a script cannot read is a validator it cannot send
	// back. This list is what a trusted origin gets, since the middleware sets
	// it on the way in and the route's own value would replace it rather than
	// add to it.
	corsExposeHeaders = "Mcp-Session-Id, Mcp-Protocol-Version, WWW-Authenticate, Retry-After, ETag"
	corsMaxAge        = "86400"
)

// corsAllowHeadersFor lists the request headers a browser may send to this
// deployment: the base set plus only the credential headers this mode
// actually honors.
//
// PRIVATE-TOKEN is a legacy-mode credential; in oauth mode the request gate
// reads Authorization: Bearer and nothing else, so a browser told it may send
// PRIVATE-TOKEN would send a header that produces a 401. GITLAB-URL is
// honored only when the deployment did not fix an instance with --gitlab-url,
// which is what makes the header meaningful in the first place.
func corsAllowHeadersFor(cfg *config.Config) string {
	allowed := corsBaseAllowHeaders
	if cfg.AuthMode != config.AuthModeOAuth {
		allowed += ", " + serverpool.RequestOptionPrivateToken
	}
	if gitLabURLHeaderHonored(cfg) {
		allowed += ", " + serverpool.RequestOptionGitLabURL
	}
	return allowed
}

// gitLabURLHeaderHonored reports whether a per-request GITLAB-URL header can
// change which instance a request reaches.
//
// It cannot when the deployment pinned exactly one instance: the header is
// logged as ignored, so advertising it would be a standing invitation to send
// something that silently does nothing. It can with none (the caller chooses
// freely) and with several (the caller selects among the published ones).
func gitLabURLHeaderHonored(cfg *config.Config) bool {
	return len(cfg.InstanceURLs()) != 1
}

// mcpEndpointPath is the named path the MCP endpoint answers on, alongside
// the root. Clients configured with a bare origin reach the root; the named
// form is what the guides and the debugging recipes use.
const mcpEndpointPath = "/mcp"

// Paths the server card is published at.
const (
	// serverCardPath is the suffix the server-card extension reserves: it is
	// appended to the streamable-HTTP URL, not to the host, so it is mounted
	// after every path the MCP endpoint answers on, the root and
	// [mcpEndpointPath] alike, and again under --public-url's prefix.
	serverCardPath = "/server-card"
	// serverCardLegacyPath is the location its earlier draft recommended,
	// kept mounted for scanners already fetching it.
	serverCardLegacyPath = "/.well-known/mcp/server-card.json"
)

// CORS response and request header names, each used on more than one path.
const (
	headerAllowOrigin    = "Access-Control-Allow-Origin"
	headerRequestMethod  = "Access-Control-Request-Method"
	headerRequestHeaders = "Access-Control-Request-Headers"
	// headerExposeHeaders names the response headers a cross-origin script is
	// allowed to read. Without it a browser hands the script the body and a
	// handful of safelisted headers and nothing else, so an ETag it was never
	// told about cannot be sent back on the next fetch. The card's stated
	// audience is browser-based registry scanners, which makes this the
	// difference between publishing a validator and publishing one nobody in
	// that audience can use.
	headerExposeHeaders = "Access-Control-Expose-Headers"
	headerOrigin        = "Origin"
	// headerSecFetchSite carries the browser's own statement about where the
	// request came from. It outranks an Origin comparison because only the
	// browser knows whether a navigation was same-origin.
	headerSecFetchSite = "Sec-Fetch-Site"
	headerVary         = "Vary"
)

// The content type every hand-written response in this package sends. They
// live here rather than in the test file that used to hold them: a constant
// only the tests can see does nothing for the production paths that repeat
// the literal, which is what SonarCloud flags.
const (
	hdrContentType = "Content-Type"
	// hdrCacheControl and the two policies this package sets under it. The
	// card is public and changes only with a release, so an hour of shared
	// caching is free; everything credential-shaped is no-store.
	hdrCacheControl      = "Cache-Control"
	cacheControlPublic1h = "public, max-age=3600"
	cacheControlNoStore  = "no-store"
	mimeJSON             = "application/json"
	// mimeServerCard is the media type the MCP server-card extension registers.
	// Only the recommended path serves it: the legacy .well-known location ends
	// in .json and is fetched by scanners written against the earlier draft,
	// which expect application/json there.
	mimeServerCard = "application/mcp-server-card+json"
)

// corsMiddleware makes trusted origins usable from an actual browser.
//
// Allowing an origin past the cross-origin protection is only half of it. A
// browser will not even send the POST until a preflight OPTIONS comes back
// with permission, and in oauth mode that preflight — which carries no
// Authorization header, by definition — was answered 401 by the bearer
// middleware. The effect was that --trusted-origins worked for anything
// except the browser clients it exists for, unless a reverse proxy in front
// answered the preflight on the server's behalf.
//
// Only origins the operator has trusted get PERMISSION. An untrusted origin's
// ordinary request is passed through unchanged and reaches the protection
// below, which is what refuses it; no header here weakens that decision.
//
// An untrusted origin's preflight is NOT answered here: some routes serve
// their own (the RFC 9728 metadata document and the server card are public
// and answer any origin), and swallowing those would make them undiscoverable
// from a browser. What must not happen is the preflight reaching the
// authentication layer and being charged there as a failed authentication —
// that is fixed in the guard and the gate, which let a preflight past
// untouched.
func corsMiddleware(cfg *config.Config, next http.Handler) http.Handler {
	trustedOrigins := cfg.TrustedOrigins
	allowHeaders := corsAllowHeadersFor(cfg)
	allowAll := slices.Contains(trustedOrigins, "*")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get(headerOrigin)
		preflight := r.Method == http.MethodOptions && r.Header.Get(headerRequestMethod) != ""
		trusted := origin != "" && (allowAll || slices.Contains(trustedOrigins, origin))

		if !trusted {
			if preflight {
				// Vary even when granting nothing: the answer downstream
				// depends on Origin, and a cache that does not know that
				// would serve it to a trusted origin.
				w.Header().Add(headerVary, headerOrigin)
			}
			next.ServeHTTP(w, r)
			return
		}
		// Vary regardless of the outcome: the response body for a given URL
		// does not depend on Origin, but these headers do, and a cache that
		// does not know that would serve one origin's permission to another.
		w.Header().Add(headerVary, headerOrigin)
		// The origin is echoed rather than answered with "*" because these
		// requests carry an Authorization header; "*" is invalid for a
		// credentialed request and browsers reject it.
		w.Header().Set(headerAllowOrigin, origin)
		w.Header().Set("Access-Control-Expose-Headers", corsExposeHeaders)

		if r.Method == http.MethodOptions && r.Header.Get(headerRequestMethod) != "" {
			w.Header().Add(headerVary, headerRequestMethod)
			w.Header().Add(headerVary, headerRequestHeaders)
			w.Header().Set("Access-Control-Allow-Methods", corsAllowMethods)
			w.Header().Set("Access-Control-Allow-Headers", allowHeaders)
			w.Header().Set("Access-Control-Max-Age", corsMaxAge)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// crossOriginProtectionMiddleware applies explicit CSRF-oriented checks for
// browser-originated HTTP requests. The MCP SDK no longer enables this by
// default when StreamableHTTPOptions.CrossOriginProtection is nil. Origins
// in cfg.TrustedOrigins are allowed to make cross-origin requests; a
// malformed origin is fatal, since silently dropping it would leave the
// deployment believing an origin is trusted when it is not.
func crossOriginProtectionMiddleware(trustedOrigins []string, next http.Handler) http.Handler {
	// "*" is an explicit opt-out: accept every origin, which disables the
	// DNS-rebinding protection entirely. It is the right choice for a
	// deployment reachable only over a trusted network (local dev, a stack
	// behind a same-origin proxy that is the sole ingress), and it mirrors
	// an Access-Control-Allow-Origin: * the operator has decided to honor.
	if slices.Contains(trustedOrigins, "*") {
		slog.Warn("cross-origin protection disabled: --trusted-origins contains '*' (every origin accepted)")
		return next
	}
	protection := http.NewCrossOriginProtection()
	for _, origin := range trustedOrigins {
		// Errors are unreachable: validateHTTPRuntimeConfig has already
		// accepted every origin with the same AddTrustedOrigin call before
		// the server was built. The check stays so a future caller that
		// skips validation still cannot silently trust nothing.
		_ = protection.AddTrustedOrigin(origin)
	}
	// The standard library's own refusal is plain text, which is the one body
	// shape a Streamable HTTP client must not be handed: a client that gets a
	// 4xx whose body is not a recognized JSON-RPC error is told to conclude the
	// server predates version negotiation. Every other rejection this binary
	// emits is a JSON-RPC error, so this one is too.
	protection.SetDenyHandler(http.HandlerFunc(writeUntrustedOrigin))
	return protection.Handler(next)
}

// loggedHeaderPrefixBytes is how much of a caller-supplied header value a
// pre-authentication log line may carry. Enough to recognize a rebinding
// attempt by the name it asked for, far short of what a header can hold.
const loggedHeaderPrefixBytes = 128

// loggedHeaderPrefix bounds a header value on its way to the log, so a refusal
// that costs an unauthenticated caller one request cannot cost the operator a
// kilobyte of disk. The length is reported alongside it rather than lost, since
// an implausible one is itself the diagnosis.
func loggedHeaderPrefix(value string) string {
	if len(value) <= loggedHeaderPrefixBytes {
		return value
	}
	return value[:loggedHeaderPrefixBytes] + "..."
}

// serverCardSubscriptions describes the subscription surface, or nil when this
// deployment does not offer one.
//
// Machine-readable on purpose: the same whitelist the gitlab://tools manifest
// advertises and the SubscribeHandler enforces, plus per-method availability a
// consumer can branch on without parsing prose.
//
// Both methods are always listed, because the block describes the binary's
// capability surface, but "available" states what THIS deployment answers. The
// legacy resources/subscribe verb is refused on stateless HTTP, where each
// POST's session closes with its response so an accepted subscription could
// never notify, and subscriptions/listen is the working form there.
func serverCardSubscriptions(cfg *config.Config) map[string]any {
	if config.EffectiveCapabilitySurface(cfg.CapabilitySurface) != config.CapabilitySurfaceFull {
		return nil
	}
	return map[string]any{
		"supported": true,
		"methods": map[string]any{
			// The two are exactly complementary on HTTP, and this card is
			// built for HTTP alone. A stateful deployment strips 2026-07-28
			// from the versions it advertises, because listing it would hand a
			// client the one answer that cannot work, and the SDK's streamable
			// transport then answers 400 to any request carrying it. So a
			// listen is unreachable there, and saying "available" of it was
			// the card contradicting the same binary's own handshake.
			"subscriptions/listen": map[string]any{
				"available":      cfg.Stateless,
				"requires":       "stateless sessions (--stateless, the default)",
				"since_protocol": protocolVersionStatelessOnly,
			},
			"resources/subscribe": map[string]any{
				"available": !cfg.Stateless,
				"requires":  "stateful sessions (--stateless=false)",
			},
		},
		"subscribable_uri_templates": subscriptions.Templates(),
		"notification":               "notifications/resources/updated, sent when the watched content changes (server polls GitLab)",
		// The vocabulary a client may meet in the result of a
		// subscriptions/listen this server ended, so it can be branched on
		// without connecting first and without a client having to discover it
		// one ending at a time. Built from [watchEndReasons] rather than
		// written out again, so the card and the constants cannot drift; cloned
		// rather than aliased, so the card the caller now owns cannot be edited
		// into the vocabulary the server answers with, which is how
		// [subscriptions.Templates] hands over the list beside it.
		"end_reasons":         slices.Clone(watchEndReasons),
		"end_reason_meta_key": watchEndMetaKey,
	}
}

// serverCardTelemetry describes the instrumentation this deployment is running,
// or nil when it is running none.
//
// Announced rather than assumed. The switch is off by default for privacy, and
// a privacy default nobody can observe is worth less than one they can:
// somebody connecting to a published endpoint should be able to see that their
// calls are instrumented without having to ask the operator.
//
// Absent rather than "enabled": false, because a consumer should not have to
// parse a negation to learn that nothing is recorded, and a block that is
// always present invites one written by hand that says the wrong thing.
//
// The collector endpoint is deliberately NOT published, and that is the one
// line here worth defending. It names the operator's own infrastructure, and a
// server card is fetched by every client that asks. What a caller needs is that
// their calls are recorded and in what form; where the records land is not
// theirs to know.
func serverCardTelemetry() map[string]any {
	snapshot := telemetry.CurrentSnapshot()
	if !snapshot.Enabled {
		return nil
	}
	return map[string]any{
		"enabled":     true,
		"signals":     snapshot.Signals,
		"protocol":    snapshot.Protocol,
		"conventions": "OpenTelemetry, following the MCP semantic convention",
		"recorded":    "the method called, the tool and catalog action, the outcome and the duration",
		"not_recorded": "tool arguments, tool results, resource contents, " +
			"queries, tokens, and GitLab response bodies",
	}
}

// buildServerCardFn is the card builder serveHTTPOn uses; a variable so a
// test can substitute a builder it controls and drive the
// shutdown-during-build path deterministically instead of racing a sleep
// against the real build.
var buildServerCardFn = buildServerCard

// buildDiscoveryCardFn is the SEP-2127 card builder serveHTTPOn uses; a
// variable for the reason its sibling above is one, and a sharper one.
//
// [buildDiscoveryCard] marshals identity constants, this binary's version and
// the deployment's own flags, so the only error it can return is a marshaling
// failure that no input to this process produces. The route it feeds still has
// to answer something when a card cannot be rendered, and this is the only way
// to drive that answer and see that it is a 503 rather than a card-shaped
// nothing.
var buildDiscoveryCardFn = buildDiscoveryCard

// writeServerCard answers a card request with the document, the policy for
// reusing it and the validator that makes reuse checkable. It is what every
// card route does once it has decided which of the two documents it serves.
//
// The expose header is set only when nothing published a list already:
// corsMiddleware sets a longer one for a trusted origin, ETag included, and
// replacing it here would take Mcp-Session-Id and WWW-Authenticate away from
// the origins the operator named. For every other origin the card answers
// Access-Control-Allow-Origin: * on its own and this is the only place the
// validator is named, without which a cross-origin script is handed the
// safelisted headers and cannot read the tag at all. The request half is
// cardPreflight, which echoes whatever the browser asks for, since
// If-None-Match is not CORS-safelisted and sending it preflights.
func writeServerCard(w http.ResponseWriter, r *http.Request, etag string, body []byte) {
	w.Header().Set(hdrContentType, serverCardMediaType(r.URL.Path))
	w.Header().Set(hdrCacheControl, cacheControlPublic1h)
	if w.Header().Get(headerExposeHeaders) == "" {
		w.Header().Set(headerExposeHeaders, hdrETag)
	}
	serveCachedDocument(w, r, etag, body)
}

// writeCardUnavailable answers a card request that could not be served.
//
// http.Error would label this JSON body text/plain, and every response here
// also carries X-Content-Type-Options: nosniff, so a browser would be told
// not to sniff, and then told the wrong type. The body has always been JSON;
// only the header was wrong.
func writeCardUnavailable(w http.ResponseWriter) {
	w.Header().Set(hdrContentType, mimeJSON)
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte(`{"error":"server card unavailable"}` + "\n"))
}

// serverCardAuthentication describes how a client authenticates against THIS
// deployment, which is not a property of the binary: the same build serves
// static tokens in legacy mode and Bearer-only OAuth in oauth mode.
//
// The card used to state header-token unconditionally. A deployment running
// --auth-mode=oauth therefore published a card contradicting its own 401
// challenge, and a directory rendering the card told users to send a header
// the endpoint refuses. Deriving it from the mode is the whole fix.
//
// In oauth mode the card also points at the RFC 9728 document rather than
// restating what it contains: that document is the authority on the
// authorization servers and scopes, and a copy here would be a second place
// to keep in sync.
func serverCardAuthentication(cfg *config.Config) map[string]any {
	if cfg.AuthMode == config.AuthModeOAuth {
		authInfo := map[string]any{
			"required": true,
			"schemes":  []string{"oauth2"},
			// Named as the RFC 9728 field a client already knows, so a
			// consumer that understands protected-resource metadata can
			// follow it without a card-specific convention.
			"scopes": []string{oauth.RequiredScope(cfg.ReadOnly, cfg.SafeMode)},
		}
		if cfg.PublicURL != "" {
			authInfo["resourceMetadata"] = oauth.MetadataURLFor(cfg.PublicURL)
		}
		return authInfo
	}
	return map[string]any{
		"required": true,
		"schemes":  []string{"header-token"},
	}
}

// buildServerCard creates the enumerating server-card JSON served at
// /.well-known/mcp/server-card.json (SEP-1649) by spinning up an ephemeral MCP
// server with a dummy GitLab client, listing all registered tools, resources,
// resource templates, and prompts via an in-memory MCP session, and marshaling
// the result. The dummy client is never used for API calls: it only satisfies
// createServer's non-nil requirement so that registration can proceed.
//
// The card includes per-tool OutputSchema, Annotations, and Title so external
// scanners (Glama, MCP Hive) get the full metadata without needing to
// authenticate against the live MCP endpoint.
func buildServerCard(ctx context.Context, cfg *config.Config) ([]byte, error) {
	// Use configured URL or a placeholder — the dummy client only needs a
	// parseable URL to register tools; it never makes real API calls.
	gitlabURL := cfg.GitLabURL
	if gitlabURL == "" {
		gitlabURL = config.DefaultGitLabURL
	}

	dummyClient, err := gitlabclient.NewClientWithToken(gitlabURL, "dummy-token-for-tool-discovery", cfg.SkipTLSVerify)
	if err != nil {
		return nil, fmt.Errorf("creating dummy client: %w", err)
	}

	// createServer's internal tool-exclusion pass runs an ephemeral
	// in-memory session of its own; the caller's context governs the card
	// session below, not that registration detail.
	srv, err := createServer(ctx, dummyClient, cfg.ServerConfig())
	if err != nil {
		return nil, fmt.Errorf("creating server-card MCP server: %w", err)
	}

	st, ct := newInspectionTransports()
	// The 30-second ceiling derives from the server's lifecycle context, so
	// a shutdown that begins while the card is still being built cancels
	// the build instead of waiting behind it.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	serverSession, err := connectInspectionServer(srv, ctx, st)
	if err != nil {
		return nil, fmt.Errorf("server connect: %w", err)
	}
	defer serverSession.Close()

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "server-card-builder", Version: "0"}, nil)
	session, err := connectInspectionClient(mcpClient, ctx, ct)
	if err != nil {
		return nil, fmt.Errorf("client connect: %w", err)
	}
	defer session.Close()

	toolsResult, err := listInspectionTools(session, ctx)
	if err != nil {
		return nil, fmt.Errorf("list tools: %w", err)
	}

	type serverCardTool struct {
		Name         string               `json:"name"`
		Title        string               `json:"title,omitempty"`
		Description  string               `json:"description,omitempty"`
		InputSchema  any                  `json:"inputSchema,omitempty"`
		OutputSchema any                  `json:"outputSchema,omitempty"`
		Annotations  *mcp.ToolAnnotations `json:"annotations,omitempty"`
		// Icons travel in the card exactly as tools/list publishes them
		// (SVG plus light/dark WebP): a directory renders from the card
		// alone, and a card without them shows less than the live surface.
		Icons []mcp.Icon `json:"icons,omitempty"`
	}

	cardTools := make([]serverCardTool, 0, len(toolsResult.Tools))
	for _, t := range toolsResult.Tools {
		cardTools = append(cardTools, serverCardTool{
			Name:         t.Name,
			Title:        t.Title,
			Description:  t.Description,
			InputSchema:  t.InputSchema,
			OutputSchema: t.OutputSchema,
			Annotations:  t.Annotations,
			Icons:        t.Icons,
		})
	}

	type serverCardResource struct {
		URI         string           `json:"uri"`
		Name        string           `json:"name,omitempty"`
		Title       string           `json:"title,omitempty"`
		Description string           `json:"description,omitempty"`
		MIMEType    string           `json:"mimeType,omitempty"`
		Size        int64            `json:"size,omitempty"`
		Annotations *mcp.Annotations `json:"annotations,omitempty"`
		Icons       []mcp.Icon       `json:"icons,omitempty"`
	}

	resourcesResult, err := listInspectionResources(session, ctx)
	if err != nil {
		return nil, fmt.Errorf("list resources: %w", err)
	}
	cardResources := make([]serverCardResource, 0, len(resourcesResult.Resources))
	for _, r := range resourcesResult.Resources {
		cardResources = append(cardResources, serverCardResource{
			URI:         r.URI,
			Name:        r.Name,
			Title:       r.Title,
			Description: r.Description,
			MIMEType:    r.MIMEType,
			Size:        r.Size,
			Annotations: r.Annotations,
			Icons:       r.Icons,
		})
	}

	type serverCardResourceTemplate struct {
		URITemplate string           `json:"uriTemplate"`
		Name        string           `json:"name,omitempty"`
		Title       string           `json:"title,omitempty"`
		Description string           `json:"description,omitempty"`
		MIMEType    string           `json:"mimeType,omitempty"`
		Annotations *mcp.Annotations `json:"annotations,omitempty"`
		Icons       []mcp.Icon       `json:"icons,omitempty"`
		// Carries the vendor-namespaced subscribable key, so a card
		// consumer can filter subscribable templates per object as well
		// as read the aggregate subscriptions block.
		Meta mcp.Meta `json:"_meta,omitempty"`
	}

	templatesResult, err := listInspectionResourceTemplates(session, ctx)
	if err != nil {
		return nil, fmt.Errorf("list resource templates: %w", err)
	}
	cardTemplates := make([]serverCardResourceTemplate, 0, len(templatesResult.ResourceTemplates))
	for _, rt := range templatesResult.ResourceTemplates {
		cardTemplates = append(cardTemplates, serverCardResourceTemplate{
			URITemplate: rt.URITemplate,
			Name:        rt.Name,
			Title:       rt.Title,
			Description: rt.Description,
			MIMEType:    rt.MIMEType,
			Annotations: rt.Annotations,
			Icons:       rt.Icons,
			Meta:        rt.Meta,
		})
	}

	type serverCardPromptArgument struct {
		Name        string `json:"name"`
		Title       string `json:"title,omitempty"`
		Description string `json:"description,omitempty"`
		Required    bool   `json:"required,omitempty"`
	}
	type serverCardPrompt struct {
		Name        string                     `json:"name"`
		Title       string                     `json:"title,omitempty"`
		Description string                     `json:"description,omitempty"`
		Arguments   []serverCardPromptArgument `json:"arguments,omitempty"`
		Icons       []mcp.Icon                 `json:"icons,omitempty"`
	}

	cardPrompts := []serverCardPrompt{}
	if config.EffectiveCapabilitySurface(cfg.CapabilitySurface) == config.CapabilitySurfaceFull {
		promptsResult, promptsErr := listInspectionPrompts(session, ctx)
		if promptsErr != nil {
			return nil, fmt.Errorf("list prompts: %w", promptsErr)
		}
		cardPrompts = make([]serverCardPrompt, 0, len(promptsResult.Prompts))
		for _, p := range promptsResult.Prompts {
			args := make([]serverCardPromptArgument, 0, len(p.Arguments))
			for _, a := range p.Arguments {
				args = append(args, serverCardPromptArgument{
					Name:        a.Name,
					Title:       a.Title,
					Description: a.Description,
					Required:    a.Required,
				})
			}
			cardPrompts = append(cardPrompts, serverCardPrompt{
				Name:        p.Name,
				Title:       p.Title,
				Description: p.Description,
				Arguments:   args,
				Icons:       p.Icons,
			})
		}
	}

	// Take serverInfo from the handshake rather than restating it, so the card
	// cannot advertise less than the server does: it previously hardcoded name
	// and version and silently dropped Title, Description, WebsiteURL and
	// Icons — exactly the fields a registry listing renders.
	//
	// capabilities comes from the same handshake, for the same reason: a
	// directory reading the card could not learn that this server supports
	// resource subscriptions except by grepping English prose. The card
	// follows the original SEP-1649 shape (which required this key); its
	// successor SEP-2127 deliberately carries no capabilities and no
	// primitives, but this card already enumerates tools and resources, so
	// it is a SEP-1649-lineage document and states capabilities structurally.
	card := map[string]any{
		"serverInfo":        session.InitializeResult().ServerInfo,
		"capabilities":      session.InitializeResult().Capabilities,
		"authentication":    serverCardAuthentication(cfg),
		"tools":             cardTools,
		"resources":         cardResources,
		"resourceTemplates": cardTemplates,
		"prompts":           cardPrompts,
	}

	if block := serverCardSubscriptions(cfg); block != nil {
		card["subscriptions"] = block
	}
	if block := serverCardTelemetry(); block != nil {
		card["telemetry"] = block
	}

	return json.Marshal(card)
}

// serveStdio starts the MCP server using stdio transport.
// It blocks until the context is canceled or an error occurs.
func serveStdio(ctx context.Context, server *mcp.Server) error {
	slog.InfoContext(ctx, "starting MCP server", "transport", "stdio", "version", version, "commit", commit, "build", buildIdentifier(version, commit))
	// An IOTransport over filtered stdin rather than mcp.StdioTransport, which
	// wraps os.Stdin directly: the SDK's read loop treats a message it cannot
	// parse like a closed pipe and ends the session, so one malformed line
	// would take the process and the client's whole context with it. See
	// [resilientStdio].
	reader, writer := resilientStdio(os.Stdin, os.Stdout)
	// This connection, and only this connection, is subject to the readiness
	// gate: it is the one a client speaks over, and the one that can arrive
	// before the catalog exists. Everything else this process connects to the
	// same server is registration inspecting itself. See readiness.go.
	err := runStdioServer(server, withReadinessGate(ctx), &mcp.IOTransport{Reader: reader, Writer: writer})
	if err == nil {
		return nil
	}

	// The two shutdowns the stdio binding prescribes are not failures, and
	// saying they are has consequences beyond the log line: a nonzero status is
	// what systemd's Restart=on-failure acts on, what fails a CI wrapper, and
	// what a launcher passes outward as its own.
	//
	// Both used to arrive here as errors. A client closing its pipe returns
	// cleanly only when nothing is in flight: the SDK cancels the open calls
	// and still writes their responses, which fails against the now-closed
	// stream and is reported as the session's outcome. A signal returns
	// ctx.Err() whether or not anything was open. So the only stop that exited
	// zero was EOF on a completely idle server, and the everyday case of a
	// client exiting mid-call did not.
	switch {
	case reader.clientClosed():
		slog.InfoContext(ctx, "client closed stdin, shutting down", "transport", "stdio")
		return nil
	case errors.Is(err, context.Canceled):
		slog.InfoContext(ctx, "signal received, shutting down", "transport", "stdio")
		return nil
	}
	return fmt.Errorf("mcp server error: %w", err)
}

// runStdioServer runs the stdio session; it is [mcp.Server.Run] everywhere
// but in a test of [serveStdio].
//
// It is replaceable because the hang-up that serveStdio recognizes from its
// reader is reached only by timing: the SDK reports a client closing its pipe
// as an error only when a response was still being written as the pipe went
// away, and as a clean return otherwise. A test that closed the pipe under a
// real session took that branch on some runs and not on others, so whether it
// ran said nothing about the code.
var runStdioServer = (*mcp.Server).Run

// beforeToolVisibilityApply, when non-nil, runs inside [serverShell.registerToolSurface]
// after the raw tool surface is registered and before [toolvisibility.Apply]
// removes the write handlers under read-only or wraps them under safe mode. It is
// nil in production. A test sets it to hold that window open and prove the stdio
// tier re-registration's swap lock ([readinessGate.beginSwap]) keeps a tools/call
// from resolving a raw write handler, and a tools/list from reading the half-built
// surface, while it is open (issue 1822).
var beforeToolVisibilityApply func()

// MCP inspection hooks are replaceable in tests so error paths from in-memory
// server/client setup can be exercised without mutating production behavior.
var (
	listRegisteredToolsForInspection = listRegisteredTools
	newInspectionTransports          = mcp.NewInMemoryTransports
	// Every inspection session the server opens against itself passes through
	// here, which is why the mark that keeps its listings off the rate
	// limiter's catalog bucket is applied here rather than at each call site:
	// a new inspection cannot forget it.
	connectInspectionServer = func(server *mcp.Server, ctx context.Context, transport mcp.Transport) (*mcp.ServerSession, error) {
		return server.Connect(toolutil.WithInternalInspection(ctx), transport, nil)
	}
	connectInspectionClient = func(client *mcp.Client, ctx context.Context, transport mcp.Transport) (*mcp.ClientSession, error) {
		return client.Connect(ctx, transport, nil)
	}
	listInspectionTools = func(session *mcp.ClientSession, ctx context.Context) (*mcp.ListToolsResult, error) {
		return session.ListTools(ctx, nil)
	}
	// The three listings the server card reads after the tools, hooked the
	// same way and for the same reason: an in-memory session does not fail
	// on its own, so the branches reporting one that did are otherwise
	// never run.
	listInspectionResources = func(session *mcp.ClientSession, ctx context.Context) (*mcp.ListResourcesResult, error) {
		return session.ListResources(ctx, nil)
	}
	listInspectionResourceTemplates = func(session *mcp.ClientSession, ctx context.Context) (*mcp.ListResourceTemplatesResult, error) {
		return session.ListResourceTemplates(ctx, nil)
	}
	listInspectionPrompts = func(session *mcp.ClientSession, ctx context.Context) (*mcp.ListPromptsResult, error) {
		return session.ListPrompts(ctx, nil)
	}
)

// listRegisteredTools connects an in-memory MCP client to server and returns
// the tool catalog advertised through tools/list.
func listRegisteredTools(server *mcp.Server, clientName string) ([]*mcp.Tool, error) {
	st, ct := newInspectionTransports()
	ctx := context.Background()

	serverSession, err := connectInspectionServer(server, ctx, st)
	if err != nil {
		return nil, fmt.Errorf("server connect: %w", err)
	}
	defer serverSession.Close()

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: clientName, Version: "0"}, nil)
	session, err := connectInspectionClient(mcpClient, ctx, ct)
	if err != nil {
		return nil, fmt.Errorf("client connect: %w", err)
	}
	defer session.Close()

	result, err := listInspectionTools(session, ctx)
	if err != nil {
		return nil, fmt.Errorf("list tools: %w", err)
	}
	return result.Tools, nil
}

// countCatalogActions sums actions across catalog route maps for startup logs.
func countCatalogActions(routes map[string]toolutil.ActionMap) int {
	total := 0
	for _, actions := range routes {
		total += len(actions)
	}
	return total
}

// runToolSearch creates an in-memory MCP server, lists all tools, and
// prints those matching every space-separated search term (AND logic,
// case-insensitive match on name + description). Then it exits.
func runToolSearch(query, toolSurface string, tier edition.Tier) {
	if err := toolSearchRunner(query, toolSurface, tier); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		exitProcess(1)
	}
}

// exitProcess is every exit main takes, so a test can drive main through
// each of its process-level modes and read the status code back instead of
// having the test binary end. main returns after calling it for the same
// reason: os.Exit never returns, and a test's replacement does.
// toolSearchRunner lets the same tests run --tool-search without building
// a catalog.
var (
	toolSearchRunner = doToolSearch
	exitProcess      = os.Exit
)

// toolSearchMatch is one catalog action a search matched, in the shape it is
// printed.
type toolSearchMatch struct {
	// action is the canonical ID, which is what gitlab_execute_action takes
	// and the one name every surface shares.
	action string
	// tool is how the configured surface names this action: the individual
	// tool, the meta group tool with its action argument, or "-" for an
	// action the individual surface does not project.
	tool string
	// description is the one-line summary, trimmed for the table.
	description string
}

// toolSearchNoTool is printed for an action the configured surface names no
// tool for, which on the individual surface means it is not reachable there
// and on the dynamic surface only means there is no second name to give.
const toolSearchNoTool = "-"

// doToolSearch prints the canonical catalog actions matching every search
// term, case-insensitively.
//
// It searches the CATALOG rather than the registered tools, which is what it
// used to do. On the default dynamic surface a server registers exactly two
// tools, so every search but one for "find" or "execute" answered "No tools
// found" on the surface most deployments run. The catalog is the same whatever
// the surface, so the answer is now too, and the surface decides only how each
// row says to call the action.
func doToolSearch(query, toolSurface string, tier edition.Tier) error {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return nil
	}

	catalog, err := buildToolSearchCatalog(tier)
	if err != nil {
		return err
	}

	// EffectiveToolSurface answers one of exactly these three, so there is no
	// fourth case to refuse.
	surface := config.EffectiveToolSurface(toolSurface)
	matches := matchCatalogActions(catalog.Actions(), terms, surface, standaloneToolGroups(catalog))
	if len(matches) == 0 {
		fmt.Printf("No actions found matching %q (tier %s, %s surface)\n", query, tier, surface)
		return nil
	}

	fmt.Printf("Found %d action(s) matching %q (tier %s, %s surface):\n", len(matches), query, tier, surface)
	fmt.Printf("%s\n\n", toolSearchCallHint(surface))
	fmt.Printf("%-42s %-45s %s\n", "ACTION", "TOOL", "DESCRIPTION")
	fmt.Println(strings.Repeat("-", 120))
	for _, match := range matches {
		fmt.Printf("%-42s %-45s %s\n", match.action, match.tool, match.description)
	}
	return nil
}

// matchCatalogActions returns the actions whose searchable text contains every
// term, ordered by canonical ID so two runs of one query agree. standalone
// names the catalog groups whose actions are tools of their own rather than
// arguments of a dispatcher ([standaloneToolGroups]).
func matchCatalogActions(actions []actioncatalog.Action, terms []string, surface string, standalone map[string]bool) []toolSearchMatch {
	matches := make([]toolSearchMatch, 0, len(actions))
	for _, action := range actions {
		if !matchesAllTerms(actionSearchText(action), terms) {
			continue
		}
		matches = append(matches, toolSearchMatch{
			action:      string(action.ID),
			tool:        toolSearchCallForm(surface, action, standalone[action.ToolName]),
			description: truncateDescription(actionSearchDescription(action)),
		})
	}
	slices.SortFunc(matches, func(a, b toolSearchMatch) int { return strings.Compare(a.action, b.action) })
	return matches
}

// matchesAllTerms reports whether haystack contains every term. AND rather
// than ranked relevance: this is a person grepping their own surface, and a
// query that names two things should narrow rather than widen.
func matchesAllTerms(haystack string, terms []string) bool {
	for _, term := range terms {
		if !strings.Contains(haystack, term) {
			return false
		}
	}
	return true
}

// actionSearchText is what one action is searched by: every name it answers
// to, plus its description. The individual tool name is in here because a
// person searching for one usually types the name they saw in a client, and
// the canonical ID because that is what they will pass to
// gitlab_execute_action.
//
// The domain and the action name are not listed apart: the catalog refuses an
// action whose ID is anything but the two joined by a dot, and a term never
// spans a space, so a term found in either half is found in the ID.
func actionSearchText(action actioncatalog.Action) string {
	parts := []string{
		string(action.ID),
		action.IndividualTool.Name,
		action.ToolName,
		actionSearchDescription(action),
	}
	parts = append(parts, action.Aliases...)
	parts = append(parts, action.Tags...)
	return strings.ToLower(strings.Join(parts, " "))
}

// actionSearchDescription is the summary shown and searched, preferring the
// individual tool's description because it is the one written per action.
func actionSearchDescription(action actioncatalog.Action) string {
	if description := strings.TrimSpace(action.IndividualTool.Description); description != "" {
		return description
	}
	return strings.TrimSpace(action.Usage)
}

// standaloneToolGroups names the catalog groups whose actions the meta surface
// registers as tools of their own rather than as values of a dispatcher's
// action argument: the standalone utilities, project discovery and the guided
// flows, which join the search catalog from their surface specs and keep the
// kind those specs declare. Every group built from domain ActionSpecs is a
// meta dispatcher.
func standaloneToolGroups(catalog *actioncatalog.Catalog) map[string]bool {
	groups := make(map[string]bool)
	for _, group := range catalog.Groups() {
		if group.SurfaceKind == actioncatalog.SurfaceKindRuntimeUtility || group.SurfaceKind == actioncatalog.SurfaceKindInteractiveUtility {
			groups[group.ToolName] = true
		}
	}
	return groups
}

// toolSearchCallForm is how the configured surface names one action.
// standalone says the action's group is a standalone utility, which the meta
// surface serves as one tool per action under the action's own tool name,
// taking no action argument: `gitlab_interactive action=issue_create` named a
// tool meta does not list, and `gitlab_discover_project action=resolve` an
// argument its schema refuses.
func toolSearchCallForm(surface string, action actioncatalog.Action, standalone bool) string {
	if surface == config.ToolSurfaceMeta && !standalone {
		return action.ToolName + " action=" + action.Name
	}
	// Individual and dynamic both show the individual tool name: on one it is
	// the call, and on the other it is the cross-reference a reader coming
	// from another client's tool list needs. A standalone utility on meta is
	// registered under that same name.
	if name := strings.TrimSpace(action.IndividualTool.Name); name != "" {
		return name
	}
	return toolSearchNoTool
}

// toolSearchCallHint says how to call a listed action on the configured
// surface, since the canonical ID alone is the call on only one of the three.
func toolSearchCallHint(surface string) string {
	switch surface {
	case config.ToolSurfaceIndividual:
		return `Call the tool named under TOOL. An action shown as "-" is not registered on this surface.`
	case config.ToolSurfaceMeta:
		return "Call the tool named under TOOL, with the action argument it shows when it shows one."
	default:
		return `Call gitlab_execute_action with {"action": "<ACTION>", "params": {...}}. TOOL is the name the individual surface would register.`
	}
}

// truncateDescription keeps the table one line per action.
func truncateDescription(description string) string {
	const maxWidth = 80
	runes := []rune(description)
	if len(runes) <= maxWidth {
		return description
	}
	return string(runes[:maxWidth-3]) + "..."
}

// toolSearchSettings resolves the surface and the tier a --tool-search runs
// under: an explicitly passed flag first, then the environment, then the
// default. That is the precedence every other setting follows, and the
// environment half was missing.
//
// The flags are HTTP mode's spelling. A stdio deployment configures its
// surface and tier through GITLAB_MCP_TOOL_SURFACE and GITLAB_MCP_TIER, so a
// search reading only the flags searched the default surface at the Free tier
// whatever the operator had configured, and answered nothing for an
// Ultimate-only action they could see in their own client.
//
// config.Load is not used, though it resolves the same two settings: it also
// demands GITLAB_URL and GITLAB_TOKEN, and a search that inspects the catalog
// offline must not require credentials.
func toolSearchSettings(hcfg *httpConfig) (surface string, tier edition.Tier, err error) {
	// The same files the server reads, so a surface set in
	// ~/.gitlab-mcp-server.env is the surface searched.
	config.LoadEnvFiles()

	surface, err = config.ParseToolSurface(config.Getenv("TOOL_SURFACE"))
	if err != nil {
		return "", edition.Free, err
	}
	if strings.TrimSpace(hcfg.toolSurface) != "" {
		surface, err = config.ParseToolSurface(hcfg.toolSurface)
		if err != nil {
			return "", edition.Free, err
		}
	}

	tier, _, err = config.TierFromEnv()
	if err != nil {
		return "", edition.Free, err
	}
	if hcfg.tierSet {
		tier, _, err = resolveHTTPTier(hcfg)
		if err != nil {
			return "", edition.Free, err
		}
	}
	return surface, tier, nil
}

func buildToolSearchCatalog(tier edition.Tier) (*actioncatalog.Catalog, error) {
	catalog, err := buildActionCatalog(nil, gitlabtools.ActionCatalogOptions{
		Tier:       tier,
		IncludeMCP: true,
	})
	if err != nil {
		return nil, fmt.Errorf("build action catalog: %w", err)
	}
	withStandalone, standaloneErr := addStandaloneCatalog(catalog, nil, dynamictools.StandaloneOptions{})
	if standaloneErr != nil {
		return nil, fmt.Errorf("add standalone dynamic actions: %w", standaloneErr)
	}
	return withStandalone, nil
}
