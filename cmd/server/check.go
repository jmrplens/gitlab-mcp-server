// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/mcpotel"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/telemetry"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The exit statuses of --check. A script tells a configuration that does not
// work (1) from a command line that asked for something --check cannot do (2).
const (
	checkExitPassed   = 0
	checkExitFailed   = 1
	checkExitMisusage = 2
)

// checkFailedPrefix opens every cause an exit 1 of --check names on stderr,
// the prefix the documentation tells a script to match.
const checkFailedPrefix = "gitlab-mcp-server --check failed: "

// checkStartupRefusal is the cause --check names when a stdio start refuses
// the command line or the environment before it reads the configuration: a
// flag only HTTP mode reads that withholds part of what the server serves, or
// a retired variable that did. The ERROR line written just before it names the
// flag or the variable, which the cause does not repeat.
const checkStartupRefusal = "a stdio start refuses this command line or environment: the ERROR line above names the flag or variable"

// checkHTTPRefusal is what --check answers when the transport resolves to
// HTTP. An HTTP deployment takes each caller's token with the request, so it
// has no configured credential for a first call to be made with, and its
// listener is checked from outside with --probe.
//
// The advice names what made the command line HTTP: --http or
// --transport=http, or --transport=auto reading the null device on stdin, in
// which case the observation it decided on is given, so a script that runs
// --check that way is not told to drop a flag it never passed.
func checkHTTPRefusal(choice transportDecision) string {
	const refusal = "--check verifies the configuration a stdio server runs with, and this command line resolves to HTTP mode, " +
		"which takes each caller's token with the request and so has no configured credential to check: "
	const probe = ", and use --probe to ask a running HTTP server's /health"
	if choice.Inference != "" {
		return refusal + "--transport=auto chose HTTP because " + choice.Inference +
			", so run --check with --transport=stdio or with a stdin" + probe
	}
	return refusal + "run --check without --http or --transport=http" + probe
}

// The two steps of the check a test cannot make fail through GitLab, made
// replaceable so the branches reporting their failure run. The shell is built
// from a client the check has just made, which is never nil, and an in-memory
// session does not fail on its own.
//
// The session is a client's rather than an inspection's, so it is not opened
// through connectInspectionServer: an inspection is never narrowed to the
// token's grant, and the count is of what a client is served.
var (
	newCheckShell      = newServerShell
	newCheckTransports = func() (server, client mcp.Transport) {
		serverEnd, clientEnd := mcp.NewInMemoryTransports()
		return serverEnd, clientEnd
	}
)

// checkReport is what a passed --check prints: the instance the stdio
// configuration reaches, who the token is there, and what the server would
// list to a client.
type checkReport struct {
	// instance is GITLAB_URL as the configuration resolved it.
	instance string
	// version is the GitLab version the instance reported, or empty when the
	// token may not read it (a fine-grained grant without Metadata: Read).
	version string
	// user names the token's user as "username (id N)", or is empty when the
	// token may not read its own user (a fine-grained grant without
	// User: Read).
	user string
	// tier is the licensing tier the catalog was built for, and tierPinned
	// whether GITLAB_MCP_TIER named it rather than the instance being asked.
	tier       edition.Tier
	tierPinned bool
	// pinned is the tier GITLAB_MCP_TIER named, which a Community Edition
	// instance is not served.
	pinned edition.Tier
	// build is the build of the instance, unknown when nothing said it.
	build edition.Build
	// surface is the tool surface the configuration serves.
	surface string
	// tools is how many tools a client's tools/list is answered with.
	tools int
}

// write prints the report, one fact per line, so a person reads it and a
// script can match a line.
func (r *checkReport) write(out io.Writer) {
	tierSource := "detected from the instance"
	if r.tierPinned {
		tierSource = "pinned by GITLAB_MCP_TIER"
		if r.tier != r.pinned {
			tierSource = fmt.Sprintf("since GitLab Community Edition takes no license; GITLAB_MCP_TIER named %s", r.pinned)
		}
	}
	fmt.Fprintf(out, "gitlab-mcp-server %s: the stdio configuration reaches GitLab and serves tools\n\n", version)
	fmt.Fprintf(out, "  instance  %s\n", r.instance)
	fmt.Fprintf(out, "  version   %s\n", orUnreadable(r.version, "not readable with this token"))
	fmt.Fprintf(out, "  build     %s\n", checkBuildLine(r.build))
	fmt.Fprintf(out, "  user      %s\n", orUnreadable(r.user, "not readable with this token"))
	fmt.Fprintf(out, "  tier      %s, %s\n", r.tier, tierSource)
	fmt.Fprintf(out, "  surface   %s\n", r.surface)
	fmt.Fprintf(out, "  tools     %d\n", r.tools)
}

// checkBuildLine words the build of the instance for the report.
func checkBuildLine(build edition.Build) string {
	switch build {
	case edition.BuildCommunity:
		return "Community Edition"
	case edition.BuildEnterprise:
		return "Enterprise Edition"
	case edition.BuildGitLabDotCom:
		return "GitLab.com, which runs Enterprise Edition"
	default:
		return "not readable with this token, so what only Enterprise Edition has is withheld at Free"
	}
}

// orUnreadable returns value, or fallback when value is empty.
func orUnreadable(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// runCheckCommand is --check from the command line: it refuses a command
// line that resolves to HTTP, writes the startup lines a stdio server writes
// (the HTTP-only flags and variables it ignores, and the refusals among them),
// runs the check and returns the exit status.
//
// The log is written at WARN unless GITLAB_MCP_LOG_LEVEL asks for another
// level, so what a person reads on stderr is what went wrong, or what the
// configuration carries that a stdio server would not act on, and not the
// startup's progress, which the report on stdout replaces.
func runCheckCommand(choice transportDecision, hcfg *httpConfig, stdout, stderr io.Writer) int {
	if choice.HTTP {
		fmt.Fprintln(stderr, checkHTTPRefusal(choice))
		return checkExitMisusage
	}

	level := slog.LevelWarn
	if configured := config.Getenv("LOG_LEVEL"); configured != "" {
		level = parseLogLevel(configured)
	}
	baseLogHandler = slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: level})
	slog.SetDefault(slog.New(baseLogHandler))

	if !reportStartupConfiguration(choice, hcfg) {
		fmt.Fprintln(stderr, checkFailedPrefix+checkStartupRefusal)
		return checkExitFailed
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	report, err := runCheck(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "%s%v\n", checkFailedPrefix, err)
		return checkExitFailed
	}
	report.write(stdout)
	return checkExitPassed
}

// refuseProcessSettings returns the refusal [runWithContext] makes over a
// setting of the process rather than of either transport, or nil, without
// starting what the setting configures: a profile listener address that is
// not loopback ([validatePprofAddr], which [startPprofListener] asks before it
// listens), and an identity setting telemetry cannot use
// ([validateTelemetryIdentity], which telemetry.Start asks through
// [startTelemetry] only when telemetry is on and OTEL_SDK_DISABLED does not
// veto it, the condition repeated here).
//
// --check asks it before it loads the configuration, as a start judges these
// before it reads anything else, so the check refuses what the start does.
// TestRefuseProcessSettings_RefusesWhatAStartRefuses holds it to the answer
// [runWithContext] gives for each setting either one refuses.
func refuseProcessSettings() error {
	if addr := pprofListenAddr(); addr != "" {
		if err := validatePprofAddr(addr); err != nil {
			return err
		}
	}
	if telemetryEnabled() && !telemetry.SDKDisabledByEnv() {
		return validateTelemetryIdentity()
	}
	return nil
}

// runCheck makes the first call a stdio client would make, in process: it
// loads the stdio configuration, asks the instance whether it accepts the
// token, prepares the catalog exactly as a stdio start does, and lists the
// tools over an in-memory session subject to the readiness gate a client's
// connection is, so a token the start refuses is refused here too.
//
// The credential is asked about first, through the probe that is asked once
// and never retried ([gitlabclient.Client.CheckCredentialDetail]), because a
// stdio start that cannot reach its instance does not fail: it serves in
// degraded mode and says so on a stderr nobody reads, which is the outcome
// this command exists to turn into a sentence. The probe is bounded by the
// start's own detection bound, so an instance that never answers ends the
// check rather than holding it.
func runCheck(ctx context.Context) (*checkReport, error) {
	// Before the configuration, as a start refuses these before it reads it.
	if err := refuseProcessSettings(); err != nil {
		return nil, fmt.Errorf("a stdio start refuses this configuration: %w", err)
	}
	cfg, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("the configuration does not load: %w", err)
	}
	toolutil.SetUploadConfig(cfg.UploadMaxFileSize)
	toolutil.SetActionTimeout(cfg.ActionTimeout)
	toolutil.EnableEmbeddedResources(cfg.EmbeddedResources)

	client, err := newGitLabClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("the GitLab client could not be built: %w", err)
	}
	instance := client.InstanceURL()
	if credErr := checkCredential(ctx, client, instance); credErr != nil {
		return nil, credErr
	}

	// Ends the re-read rounds the catalog preparation starts, which outlive
	// it in a server and have nothing to do once the check has answered.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	serverCfg := cfg.ServerConfig()
	identity := &deferredIdentity{}
	shell, err := newCheckShell(ctx, client, serverCfg,
		withTransport(mcpotel.TransportPipe), withDeferredIdentity(identity))
	if err != nil {
		return nil, fmt.Errorf("the MCP server could not be built: %w", err)
	}
	if prepareErr := prepareStdioCatalog(ctx, client, cfg, serverCfg, shell, identity); prepareErr != nil {
		return nil, fmt.Errorf("the tool catalog could not be built: %w", prepareErr)
	}
	if !client.IsInitialized() {
		return nil, fmt.Errorf("%s accepted the token and did not answer GET /api/v4/version, so a stdio server would start "+
			"in degraded mode: the warning above says what it answered", instance)
	}

	tools, err := countServedTools(ctx, shell.server)
	if err != nil {
		return nil, fmt.Errorf("the server refuses to list its tools: %w", err)
	}

	report := &checkReport{
		instance:   instance,
		version:    client.Version(),
		tier:       serverCfg.Tier,
		tierPinned: cfg.TierExplicit,
		pinned:     cfg.Tier,
		build:      serverCfg.Build,
		surface:    config.EffectiveToolSurface(serverCfg.ToolSurface),
		tools:      tools,
	}
	if user := identity.resolved.Load(); user != nil {
		report.user = user.Username + " (id " + user.UserID + ")"
	}
	return report, nil
}

// checkCredential asks the instance whether it accepts the configured token
// and returns nil when it does, or the sentence naming why the first call
// would fail: the instance was not reached, it refused the token, the token
// is below the read_api minimum, or something answered that is not GitLab's
// API.
//
// A fine-grained token whose grant may not read its own user is accepted
// here: GitLab authenticated it before judging the grant, and the catalog the
// start builds for it is what decides what it is served.
func checkCredential(ctx context.Context, client *gitlabclient.Client, instance string) error {
	probeCtx, cancel := context.WithTimeout(ctx, stdioDetectTimeout)
	defer cancel()
	check := client.CheckCredentialDetail(probeCtx)

	switch check.Verdict {
	case gitlabclient.CredentialAccepted, gitlabclient.CredentialAcceptedPermissionMissing:
		return nil
	case gitlabclient.CredentialRefused:
		return fmt.Errorf("%s refused GITLAB_TOKEN with HTTP %d: the token is not valid there (wrong, expired or revoked, "+
			"or created on another instance), or its account is blocked", instance, check.Status)
	case gitlabclient.CredentialAcceptedBelowMinimum:
		return fmt.Errorf("%s accepted GITLAB_TOKEN, which carries none of the api, read_api and read_user scopes, so this "+
			"server serves nothing with it: create a token with read_api, or with api to write as well", instance)
	}
	if check.Status != 0 {
		return fmt.Errorf("%s answered GET /api/v4/user with HTTP %d, which is neither an acceptance nor a refusal: "+
			"check that GITLAB_URL is the address of the instance and not of a page in front of it", instance, check.Status)
	}
	if _, untrusted := errors.AsType[x509.UnknownAuthorityError](check.Err); untrusted {
		return fmt.Errorf("%s could not be reached: %w (%s)", instance, check.Err, untrustedAuthorityHint)
	}
	return fmt.Errorf("%s could not be reached: %w", instance, check.Err)
}

// countServedTools lists the tools a client connected to server is served,
// over a connection the readiness gate applies to as it does to a stdio
// client's, and returns how many there are. A gate that refuses the catalog,
// as it does for a token below the minimum, answers the listing with that
// refusal, which is returned.
func countServedTools(ctx context.Context, server *mcp.Server) (int, error) {
	serverTransport, clientTransport := newCheckTransports()
	serverSession, err := server.Connect(withReadinessGate(ctx), serverTransport, nil)
	if err != nil {
		return 0, fmt.Errorf("server connect: %w", err)
	}
	defer serverSession.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "gitlab-mcp-server-check", Version: version}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		return 0, fmt.Errorf("client connect: %w", err)
	}
	defer session.Close()

	count := 0
	for _, listErr := range session.Tools(ctx, nil) {
		if listErr != nil {
			return 0, listErr
		}
		count++
	}
	return count, nil
}
