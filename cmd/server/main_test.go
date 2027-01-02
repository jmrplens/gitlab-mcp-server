// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// main_test.go contains unit and integration-style tests for the server entry
// point. Tests cover CLI flag handling, configuration validation, GitLab client
// setup, HTTP and stdio transport modes, MCP protocol handshakes, tool catalog
// filtering, OAuth middleware, and server-card generation.
//
// The tests use httptest servers for GitLab API responses and HTTP transport
// requests, plus in-memory MCP transports for direct tools/list inspection.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	nooplog "go.opentelemetry.io/otel/log/noop"
	noopmetric "go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	nooptrace "go.opentelemetry.io/otel/trace/noop"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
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
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/netfixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	dynamictools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dynamic"
	healthtool "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/health"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// HTTP header names, MIME types, and test values reused across tests.
const (
	testToken       = "test-token"
	serverName      = "gitlab-mcp-server"
	mimeJSONSSE     = "application/json, text/event-stream"
	hdrMCPSessionID = "Mcp-Session-Id"
)

// testHTTPClient avoids http.DefaultClient in tests so that stalled mock
// servers cannot hang the entire test suite indefinitely.
// The timeout is a registration's: a healthy server answers in milliseconds,
// and the budget only matters on the first request of a process under the
// race detector, where building the pool entry's full catalog alone can
// exceed ten seconds. A passing test is never slowed by the larger value.
var testHTTPClient = &http.Client{Timeout: testCatalogBuildTimeout}

// TestMain spends, before any test runs, the one delegation each OpenTelemetry
// global allows. The first provider a process installs becomes the permanent
// delegate of the default provider, and the default is what otel.Get*Provider
// returns until then, so a test that installs a provider and restores the one
// it found hands every later test a default still forwarding to its own. When
// that first test is one whose meter refuses instruments, every test after it
// that reads the global meter is refused as well, and which test is first is
// the shuffle's choice. With a no-op installed here, the provider each test
// finds and restores is that no-op, whatever order the tests run in.
func TestMain(m *testing.M) {
	otel.SetTracerProvider(nooptrace.NewTracerProvider())
	otel.SetMeterProvider(noopmetric.NewMeterProvider())
	otel.SetLoggerProvider(nooplog.NewLoggerProvider())
	os.Exit(m.Run())
}

// closeMCPSession sends an HTTP DELETE to properly terminate an MCP session
// on the server side, preventing goroutine leaks from StreamableHTTPHandler.
// Without this, the server's readIncoming goroutine blocks indefinitely on
// streamableServerConn.Read waiting for c.done to close.
func closeMCPSession(t *testing.T, serverURL, sessionID string) {
	t.Helper()
	if sessionID == "" {
		return
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodDelete, serverURL, nil)
	if err != nil {
		return
	}
	req.Header.Set(hdrMCPSessionID, sessionID)
	resp, err := testHTTPClient.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
}

// writeJSON encodes v as a mock GitLab's answer. It runs on the handler's
// goroutine, so a failed write is reported with t.Errorf rather than ending
// the test there.
func writeJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Errorf("writing the mock's JSON answer: %v", err)
	}
}

// newMockGitLabClient creates a [gitlabclient.Client] backed by an httptest
// GitLab server that responds to /api/v4/version. It gives server-construction
// tests a valid client without requiring real GitLab credentials.
func newMockGitLabClient(t *testing.T) *gitlabclient.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/version" {
			w.Header().Set(hdrContentType, mimeJSON)
			writeJSON(t, w, map[string]string{"version": "16.0.0", "revision": "test"})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	client, err := gitlabclient.NewClient(&config.Config{
		GitLabURL:   srv.URL,
		GitLabToken: testToken,
	})
	if err != nil {
		t.Fatalf("failed to create mock gitlab client: %v", err)
	}
	return client
}

// createdServerKey identifies one cacheable createServer configuration by its
// scalar fields.
type createdServerKey struct {
	toolSurface       string
	capabilitySurface string
	tier              edition.Tier
	tierExplicit      bool
	// build belongs in the key for the reason the tier does: the two builds
	// of GitLab are served different schemas and actions at Free.
	build    edition.Build
	readOnly bool
	// readAPIOnly belongs in the key because it changes which actions are
	// registered and what the surface says about the ones it withheld, so a
	// cache that ignored it handed one test the other's surface.
	readAPIOnly bool
	// oauthCredential and personalTokensRefused belong in it for the same
	// reason: the first withholds what GitLab refuses an OAuth access token,
	// and the second words the answer to a call for one (AUT-009), so a cache
	// that ignored either handed a test another configuration's answer.
	oauthCredential       bool
	personalTokensRefused bool
	safeMode              bool
	metaParamSchema       string
	rateLimitRPS          float64
	rateLimitBurst        int
	// descriptionSubs keeps the cache honest for tests that set the
	// substitution env var: createServer reads it at build time, so two
	// builds under different values are different servers.
	descriptionSubs string
	// language is the one the shell installs, so a test served in one
	// language is never handed a server built for another.
	language i18n.Language
}

var (
	createdServersMu     sync.Mutex
	createdServers       = map[createdServerKey]*mcp.Server{}
	sharedServerClient   *gitlabclient.Client
	sharedServerClientMu sync.Mutex
)

// sharedCreateServerClient returns a mock GitLab client whose httptest
// backend lives for the whole test binary, so cached servers never point at
// a backend torn down by the test that first built them.
func sharedCreateServerClient(t *testing.T) *gitlabclient.Client {
	t.Helper()
	sharedServerClientMu.Lock()
	defer sharedServerClientMu.Unlock()
	if sharedServerClient != nil {
		return sharedServerClient
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/version" {
			w.Header().Set(hdrContentType, mimeJSON)
			writeJSON(t, w, map[string]string{"version": "16.0.0", "revision": "test"})
			return
		}
		http.NotFound(w, r)
	}))
	// Process teardown reclaims the server; it must outlive every test.
	client, err := gitlabclient.NewClient(&config.Config{GitLabURL: srv.URL, GitLabToken: testToken})
	if err != nil {
		t.Fatalf("shared createServer client: %v", err)
	}
	sharedServerClient = client
	return client
}

// mustCreateServer builds a fully registered MCP server for cfg. Registration
// resolves the whole action catalog (~2s), and for configs without slices or
// per-test state the result depends only on the config (plus the
// environment the key records), so those builds are shared per key against a
// binary-lifetime mock client; sessions attach per test. Callers that mutate
// the server or need their own backend must pass a cfg with
// ExcludeTools/TokenScopes set (never cached) or call createServer directly.
func mustCreateServer(t *testing.T, client *gitlabclient.Client, cfg *config.ServerConfig) *mcp.Server {
	t.Helper()
	cacheable := cfg.ExcludeTools == nil && cfg.TokenScopes == nil && cfg.GitLabURL == ""
	if !cacheable {
		return createServerWithin(t, client, cfg)
	}
	key := createdServerKey{
		toolSurface:           cfg.ToolSurface,
		capabilitySurface:     cfg.CapabilitySurface,
		tier:                  cfg.Tier,
		tierExplicit:          cfg.TierExplicit,
		build:                 cfg.Build,
		readOnly:              cfg.ReadOnly,
		readAPIOnly:           cfg.ReadAPIOnly,
		oauthCredential:       cfg.OAuthCredential,
		personalTokensRefused: cfg.PersonalTokensRefused,
		safeMode:              cfg.SafeMode,
		metaParamSchema:       cfg.MetaParamSchema,
		rateLimitRPS:          cfg.RateLimitRPS,
		rateLimitBurst:        cfg.RateLimitBurst,
		descriptionSubs:       os.Getenv(gatewaycompat.EnvVar),
		language:              config.EffectiveLanguage(cfg.Language),
	}
	createdServersMu.Lock()
	defer createdServersMu.Unlock()
	if server, ok := createdServers[key]; ok {
		return server
	}
	server := createServerWithin(t, sharedCreateServerClient(t), cfg)
	createdServers[key] = server
	return server
}

// serverBuildBound is how long a test waits for createServer before calling
// the build deadlocked. An honest build takes seconds, race detector included.
const serverBuildBound = 3 * time.Minute

// createServerWithin is createServer failing the test, rather than hanging
// it, when the build does not return within serverBuildBound.
//
// Registration speaks MCP to the server it is building, on contexts with no
// deadline, so a fault in the readiness gate deadlocks the build rather than
// failing it, and the test waits for the binary's own timeout. That hides every
// assertion after it: a mutation run, which stops at the first failure, reads
// the timeout as TIMED OUT, and the readiness tests that name the fault within
// ten seconds never run because a test sorted before them never returns.
func createServerWithin(t *testing.T, client *gitlabclient.Client, cfg *config.ServerConfig) *mcp.Server {
	t.Helper()
	type built struct {
		server *mcp.Server
		err    error
	}
	ctx := t.Context()
	done := make(chan built, 1)
	go func() {
		server, err := createServer(ctx, client, cfg)
		done <- built{server: server, err: err}
	}()
	select {
	case result := <-done:
		if result.err != nil {
			t.Fatalf("createServer() error: %v", result.err)
		}
		return result.server
	case <-time.After(serverBuildBound):
		t.Fatalf("createServer() did not return within %s: registration is deadlocked", serverBuildBound)
		return nil
	}
}

// newTestMCPServer returns a shared MCP server with the full individual tool
// catalog, resources, and prompts registered. HTTP protocol tests use it as a
// stable handler target for initialize and tools/list requests; none of them
// vary registration-time state, and the mock GitLab backend only answers
// /api/v4/version, so one registration (which resolves ~1,000 tool schemas in
// the MCP SDK) safely serves every caller. The backing httptest server lives
// for the whole test binary.
var (
	testMCPServerOnce   sync.Once
	testMCPServerShared *mcp.Server
	errTestMCPServer    error
)

func newTestMCPServer(t *testing.T) *mcp.Server {
	t.Helper()
	testMCPServerOnce.Do(func() {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v4/version" {
				w.Header().Set(hdrContentType, mimeJSON)
				writeJSON(t, w, map[string]string{"version": "16.0.0", "revision": "test"})
				return
			}
			http.NotFound(w, r)
		}))
		client, err := gitlabclient.NewClient(&config.Config{
			GitLabURL:   srv.URL,
			GitLabToken: testToken,
		})
		if err != nil {
			errTestMCPServer = err
			return
		}
		server := mcp.NewServer(&mcp.Implementation{
			Name:    serverName,
			Version: "test",
		}, nil)
		tools.RegisterAll(server, client, edition.Ultimate, edition.BuildEnterprise)
		resources.Register(server, client)
		prompts.Register(server, client)
		testMCPServerShared = server
	})
	if errTestMCPServer != nil {
		t.Fatalf("failed to create mock gitlab client: %v", errTestMCPServer)
	}
	return testMCPServerShared
}

// newInMemorySession connects an in-memory MCP client to server and registers
// cleanup for both sessions. It is used by tests that need to inspect the
// finalized server catalog without opening an HTTP listener.
func newInMemorySession(t *testing.T, server *mcp.Server) *mcp.ClientSession {
	t.Helper()
	return newInMemorySessionWith(t, server, mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil), nil)
}

// newInMemorySessionWith is newInMemorySession for a client of the caller's
// own, one built with an elicitation handler or a middleware, connected with
// sessionOptions; nil sessionOptions ask for the SDK's latest revision.
func newInMemorySessionWith(t *testing.T, server *mcp.Server, client *mcp.Client, sessionOptions *mcp.ClientSessionOptions) *mcp.ClientSession {
	t.Helper()

	st, ct := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { serverSession.Close() })

	session, err := client.Connect(t.Context(), ct, sessionOptions)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

// parseJSONRPCResponse reads the HTTP response body and parses the JSON-RPC result.
// It handles both plain JSON and SSE (text/event-stream) response formats.
func parseJSONRPCResponse(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("failed to read response body: %v", err)
	}

	var result map[string]any
	if err = json.Unmarshal(body, &result); err == nil {
		return result
	}

	// Parse SSE format: extract JSON from "data: " lines
	for line := range strings.SplitSeq(string(body), "\n") {
		if after, ok := strings.CutPrefix(line, "data: "); ok {
			jsonData := after
			if err = json.Unmarshal([]byte(jsonData), &result); err == nil {
				return result
			}
		}
	}

	t.Fatalf("could not parse response as JSON or SSE:\n%s", string(body))
	return nil
}

// TestRun_InvalidConfig_ReturnsError verifies that [run] returns an error when
// required environment variables are missing.
func TestRun_InvalidConfig_ReturnsError(t *testing.T) {
	t.Setenv("GITLAB_URL", "")
	t.Setenv("GITLAB_TOKEN", "")

	err := run(nil)
	if err == nil {
		t.Fatal("run() expected error when config is invalid, got nil")
	}

	msg := err.Error()
	if !strings.Contains(msg, "GITLAB_TOKEN") {
		t.Errorf("error should mention GITLAB_TOKEN, got: %s", msg)
	}
}

// TestHTTPHandler_Initialize_ReturnsServerInfo verifies that the HTTP handler
// responds to an MCP initialize request with the correct server name and
// protocol version.
func TestHTTPHandler_Initialize_ReturnsServerInfo(t *testing.T) {
	server := newTestMCPServer(t)
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return server
	}, nil)
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test-client","version":"1.0.0"}}}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL, strings.NewReader(body))
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)

	resp, err := testHTTPClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	sessionID := resp.Header.Get(hdrMCPSessionID)
	t.Cleanup(func() { closeMCPSession(t, ts.URL, sessionID) })

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200 OK, got %d: %s", resp.StatusCode, string(respBody))
	}

	result := parseJSONRPCResponse(t, resp)

	res, ok := result["result"].(map[string]any)
	if !ok {
		t.Fatalf("response missing 'result' field: %v", result)
	}

	serverInfo, ok := res["serverInfo"].(map[string]any)
	if !ok {
		t.Fatalf("response missing 'serverInfo': %v", res)
	}
	if name := serverInfo["name"]; name != serverName {
		t.Errorf("serverInfo.name = %q, want %q", name, serverName)
	}
}

// TestHTTPHandler_ParameterizedContentType_ReturnsServerInfo verifies that the
// streamable HTTP transport accepts JSON content types with parameters.
func TestHTTPHandler_ParameterizedContentType_ReturnsServerInfo(t *testing.T) {
	server := newTestMCPServer(t)
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return server
	}, nil)
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test-client","version":"1.0.0"}}}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL, strings.NewReader(body))
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	req.Header.Set(hdrContentType, "application/json; charset=utf-8")
	req.Header.Set("Accept", mimeJSONSSE)

	resp, err := testHTTPClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	sessionID := resp.Header.Get(hdrMCPSessionID)
	t.Cleanup(func() { closeMCPSession(t, ts.URL, sessionID) })

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200 OK, got %d: %s", resp.StatusCode, string(respBody))
	}

	result := parseJSONRPCResponse(t, resp)
	res, ok := result["result"].(map[string]any)
	if !ok {
		t.Fatalf("response missing 'result' field: %v", result)
	}
	serverInfo, ok := res["serverInfo"].(map[string]any)
	if !ok {
		t.Fatalf("response missing 'serverInfo': %v", res)
	}
	if name := serverInfo["name"]; name != serverName {
		t.Errorf("serverInfo.name = %q, want %q", name, serverName)
	}
}

// TestHTTPHandler_Initialize_AdvertisesListChangedCapabilities verifies that
// the initialize handshake reports listChanged: true for tools, resources,
// and prompts so that MCP clients know they will receive
// notifications/{tools,resources,prompts}/list_changed when the catalog
// changes (e.g. dynamic registration).
func TestHTTPHandler_Initialize_AdvertisesListChangedCapabilities(t *testing.T) {
	server := newTestMCPServer(t)
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return server
	}, nil)
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test-client","version":"1.0.0"}}}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL, strings.NewReader(body))
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)

	resp, err := testHTTPClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	sessionID := resp.Header.Get(hdrMCPSessionID)
	t.Cleanup(func() { closeMCPSession(t, ts.URL, sessionID) })

	result := parseJSONRPCResponse(t, resp)
	res, ok := result["result"].(map[string]any)
	if !ok {
		t.Fatalf("response missing 'result' field: %v", result)
	}
	caps, ok := res["capabilities"].(map[string]any)
	if !ok {
		t.Fatalf("response missing 'capabilities' field: %v", res)
	}

	for _, key := range []string{"tools", "resources", "prompts"} {
		t.Run(key, func(t *testing.T) {
			group, gok := caps[key].(map[string]any)
			if !gok {
				t.Errorf("capabilities.%s missing or not an object: %v", key, caps[key])
				return
			}
			if got := group["listChanged"]; got != true {
				t.Errorf("capabilities.%s.listChanged = %v, want true", key, got)
			}
		})
	}
}

// TestHTTPHandler_Initialize_CapabilitySurfaceControlsPromptsCapability verifies
// that the initialize handshake mirrors the selected resource and prompt surface.
func TestHTTPHandler_Initialize_CapabilitySurfaceControlsPromptsCapability(t *testing.T) {
	client := newMockGitLabClient(t)
	testCases := []initializeCapabilityCase{
		{name: "full", capabilitySurface: config.CapabilitySurfaceFull, wantPromptsCapability: true},
		{name: "minimal", capabilitySurface: config.CapabilitySurfaceMinimal, wantPromptsCapability: false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			server := mustCreateServer(t, client, &config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic, CapabilitySurface: tc.capabilitySurface})
			caps := initializeCapabilities(t, server)
			assertListChangedCapabilities(t, caps, "tools", "resources")
			assertPromptsCapability(t, caps, tc.wantPromptsCapability)
		})
	}
}

type initializeCapabilityCase struct {
	name                  string
	capabilitySurface     string
	wantPromptsCapability bool
}

func initializeCapabilities(t *testing.T, server *mcp.Server) map[string]any {
	t.Helper()
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server { return server }, nil)
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test-client","version":"1.0.0"}}}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL, strings.NewReader(body))
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)

	resp, err := testHTTPClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	t.Cleanup(func() { closeMCPSession(t, ts.URL, resp.Header.Get(hdrMCPSessionID)) })
	return responseCapabilities(t, parseJSONRPCResponse(t, resp))
}

func responseCapabilities(t *testing.T, result map[string]any) map[string]any {
	t.Helper()
	res, ok := result["result"].(map[string]any)
	if !ok {
		t.Fatalf("response missing 'result' field: %v", result)
	}
	caps, ok := res["capabilities"].(map[string]any)
	if !ok {
		t.Fatalf("response missing 'capabilities' field: %v", res)
	}
	return caps
}

func assertListChangedCapabilities(t *testing.T, caps map[string]any, keys ...string) {
	t.Helper()
	for _, key := range keys {
		group, ok := caps[key].(map[string]any)
		if !ok {
			t.Fatalf("capabilities.%s missing or not an object: %v", key, caps[key])
		}
		if got := group["listChanged"]; got != true {
			t.Fatalf("capabilities.%s.listChanged = %v, want true", key, got)
		}
	}
}

func assertPromptsCapability(t *testing.T, caps map[string]any, wantPrompts bool) {
	t.Helper()
	promptsCapabilityValue, hasPromptsCapability := caps["prompts"]
	if !wantPrompts {
		if hasPromptsCapability {
			t.Fatalf("minimal capability surface advertised prompts: %v", promptsCapabilityValue)
		}
		return
	}
	if !hasPromptsCapability {
		t.Fatal("full capability surface should advertise prompts")
	}
	promptsCapability, ok := promptsCapabilityValue.(map[string]any)
	if !ok {
		t.Fatalf("capabilities.prompts is not an object: %v", promptsCapabilityValue)
	}
	if got := promptsCapability["listChanged"]; got != true {
		t.Fatalf("capabilities.prompts.listChanged = %v, want true", got)
	}
}

// TestHTTPHandler_ToolsList_ReturnsAllTools verifies the full MCP handshake
// (initialize → initialized notification → tools/list) and asserts that all
// registered tools are returned.
func TestHTTPHandler_ToolsList_ReturnsAllTools(t *testing.T) {
	server := newTestMCPServer(t)
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return server
	}, nil)
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)

	// Step 1: Initialize session
	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
	initReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL, strings.NewReader(initBody))
	initReq.Header.Set(hdrContentType, mimeJSON)
	initReq.Header.Set("Accept", mimeJSONSSE)

	initResp, err := testHTTPClient.Do(initReq)
	if err != nil {
		t.Fatalf("initialize request failed: %v", err)
	}
	sessionID := initResp.Header.Get(hdrMCPSessionID)
	t.Cleanup(func() { closeMCPSession(t, ts.URL, sessionID) })
	initResp.Body.Close()

	// Step 2: Send initialized notification
	notifBody := `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	notifReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL, strings.NewReader(notifBody))
	notifReq.Header.Set(hdrContentType, mimeJSON)
	notifReq.Header.Set("Accept", mimeJSONSSE)
	if sessionID != "" {
		notifReq.Header.Set(hdrMCPSessionID, sessionID)
	}
	notifResp, err := testHTTPClient.Do(notifReq)
	if err != nil {
		t.Fatalf("notification request failed: %v", err)
	}
	notifResp.Body.Close()

	// Step 3: List tools
	listBody := `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`
	listReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL, strings.NewReader(listBody))
	listReq.Header.Set(hdrContentType, mimeJSON)
	listReq.Header.Set("Accept", mimeJSONSSE)
	if sessionID != "" {
		listReq.Header.Set(hdrMCPSessionID, sessionID)
	}

	listResp, err := testHTTPClient.Do(listReq)
	if err != nil {
		t.Fatalf("tools/list request failed: %v", err)
	}
	defer listResp.Body.Close()

	if listResp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(listResp.Body)
		t.Fatalf("expected 200 OK, got %d: %s", listResp.StatusCode, string(respBody))
	}

	result := parseJSONRPCResponse(t, listResp)

	res, ok := result["result"].(map[string]any)
	if !ok {
		t.Fatalf("response missing 'result': %v", result)
	}
	toolsList, ok := res["tools"].([]any)
	if !ok {
		t.Fatalf("response missing 'tools': %v", res)
	}

	// RegisterAll registers all individual tools (~724 as of v1.0.0)
	const minExpectedTools = 700
	if len(toolsList) < minExpectedTools {
		t.Errorf("tools count = %d, want at least %d", len(toolsList), minExpectedTools)
	}
}

// TestServeHTTP_GracefulShutdown verifies that [serveHTTP] in HTTP mode shuts down
// cleanly when the context is canceled.
func TestServeHTTP_GracefulShutdown(t *testing.T) {
	srv := newMockGitLabServer(t)
	cfg := &config.Config{
		GitLabURL:      srv.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		// The dynamic surface, explicitly: these are transport, auth and
		// routing tests, and none of them needs the pool's first request
		// to build the full individual catalog — which, under the race
		// detector, costs longer than any sane client timeout.
		ToolSurface: config.ToolSurfaceDynamic,
	}
	ctx, cancel := context.WithCancel(context.Background())

	errCh := make(chan error, 1)
	go func() {
		errCh <- serveHTTP(ctx, cfg, ":0", defaultHTTPIdleTimeout)
	}()
	// Allow HTTP server to start listening
	time.Sleep(100 * time.Millisecond)

	// Cancel context to trigger graceful shutdown
	cancel()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("serveHTTP() unexpected error on graceful shutdown: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("serveHTTP() did not return within timeout after context cancellation")
	}
}

// TestServeStdio_ContextCancelled verifies that [serveStdio] returns
// promptly when given an already-canceled context.
//
// The pipe is what makes that claim about the cancellation: run against the
// test runner's own stdin this returned because that descriptor happened to be
// at EOF, and it left a read parked on the runner's stdin for the life of the
// binary.
func TestServeStdio_ContextCancelled(t *testing.T) {
	heldOpenStdin(t)
	server := newTestMCPServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	err := serveStdio(ctx, server)
	// stdio mode with canceled context should return an error or nil
	// (either is acceptable — we just verify it doesn't hang)
	_ = err
}

// acceptFailingListener is a bound listener whose accept loop fails outright,
// standing in for a socket the kernel stopped serving under the process.
type acceptFailingListener struct {
	net.Listener
	err error
}

func (l *acceptFailingListener) Accept() (net.Conn, error) { return nil, l.err }

// TestServeHTTPOn_TheServeLoopFails_IsReportedAsAServerError covers the other
// way serving ends: not a shutdown but the accept loop returning an error of
// its own, which is a failure the process must exit non-zero over rather than
// a stop it should describe as clean.
func TestServeHTTPOn_TheServeLoopFails_IsReportedAsAServerError(t *testing.T) {
	gitlab := newMockGitLabServer(t)
	bound, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	listener := &acceptFailingListener{Listener: bound, err: errors.New("accept: socket is not connected")}

	serveErr := serveHTTPOn(t.Context(), statelessTestConfig(gitlab.URL, false), bound.Addr().String(), listener, defaultHTTPIdleTimeout)

	if serveErr == nil || !errors.Is(serveErr, listener.err) || !strings.Contains(serveErr.Error(), "mcp server error (http)") {
		t.Errorf("serveHTTPOn() = %v, want the accept failure wrapped as a server error", serveErr)
	}
}

// TestServeHTTPOn_AnUnloadableCertificatePair_RefusesToStart covers the load
// of the pair --tls-cert and --tls-key name. A pair that cannot be loaded
// stops the server before it binds, saying why, rather than leaving it to the
// accept loop, which would serve TLS with no certificate and report the
// missing file only as a server error once serving had begun.
func TestServeHTTPOn_AnUnloadableCertificatePair_RefusesToStart(t *testing.T) {
	gitlab := newMockGitLabServer(t)
	dir := t.TempDir()
	cfg := statelessTestConfig(gitlab.URL, false)
	cfg.TLSCertFile = filepath.Join(dir, "missing.pem")
	cfg.TLSKeyFile = filepath.Join(dir, "missing.key")
	ctx, cancel := context.WithTimeout(t.Context(), testHTTPLivenessTimeout)
	defer cancel()

	serveErr := serveHTTPOn(ctx, cfg, "127.0.0.1:0", nil, defaultHTTPIdleTimeout)

	if !errors.Is(serveErr, os.ErrNotExist) || !strings.Contains(serveErr.Error(), "loading the TLS certificate and key") {
		t.Errorf("serveHTTPOn() = %v, want the missing pair reported as a startup failure", serveErr)
	}
	if serveErr != nil && strings.Contains(serveErr.Error(), "mcp server error") {
		t.Errorf("serveHTTPOn() = %v; the missing pair was found only after serving began", serveErr)
	}
}

// selfSignedTLSPair mints a certificate for the loopback address and writes
// it and its key as the PEM pair --tls-cert and --tls-key expect, returning
// both paths and the parsed certificate so a client can trust exactly it.
func selfSignedTLSPair(t *testing.T) (certPath, keyPath string, cert *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "gitlab-mcp-server test"},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err = x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath = filepath.Join(dir, "cert.pem")
	keyPath = filepath.Join(dir, "key.pem")
	if writeErr := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if writeErr := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	return certPath, keyPath, cert
}

// TestServeHTTPOn_WithATLSPair_ServesHTTPS covers the listener terminating
// TLS itself: the pair the operator configured is what the server presents,
// under the floor the code states, and the plain-HTTP path is not taken.
func TestServeHTTPOn_WithATLSPair_ServesHTTPS(t *testing.T) {
	gitlab := newMockGitLabServer(t)
	certPath, keyPath, cert := selfSignedTLSPair(t)
	cfg := statelessTestConfig(gitlab.URL, false)
	cfg.TLSCertFile, cfg.TLSKeyFile = certPath, keyPath

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()
	errCh := serveHTTPInBackground(t, ctx, cfg, listener)

	roots := x509.NewCertPool()
	roots.AddCert(cert)
	client := &http.Client{
		Timeout:   testHTTPLivenessTimeout,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}},
	}
	t.Cleanup(client.CloseIdleConnections)

	var resp *http.Response
	deadline := time.Now().Add(testHTTPLivenessTimeout)
	for {
		select {
		case serveErr := <-errCh:
			t.Fatalf("serveHTTPOn exited before answering: %v", serveErr)
		default:
		}
		req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+addr+"/health", nil)
		if reqErr != nil {
			t.Fatalf("build request: %v", reqErr)
		}
		resp, err = client.Do(req)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the TLS listener never answered: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	readAndCloseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("/health over TLS = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	if resp.TLS == nil || resp.TLS.Version < tls.VersionTLS12 {
		t.Errorf("response TLS state = %+v, want a handshake at TLS 1.2 or above", resp.TLS)
	}

	cancel()
	select {
	case serveErr := <-errCh:
		if serveErr != nil {
			t.Fatalf("serveHTTPOn() = %v, want a clean stop", serveErr)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("the TLS server did not shut down in time")
	}
}

// TestServeHTTP_PortConflict verifies that [serveHTTP] returns an error
// when the requested port is already occupied.
func TestServeHTTP_PortConflict(t *testing.T) {
	// Occupy a port first
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to create listener: %v", err)
	}
	addr := listener.Addr().String()
	defer listener.Close()

	srv := newMockGitLabServer(t)
	cfg := &config.Config{
		GitLabURL:      srv.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		// The dynamic surface, explicitly: these are transport, auth and
		// routing tests, and none of them needs the pool's first request
		// to build the full individual catalog — which, under the race
		// detector, costs longer than any sane client timeout.
		ToolSurface: config.ToolSurfaceDynamic,
	}

	ctx := t.Context()

	errCh := make(chan error, 1)
	go func() {
		errCh <- serveHTTP(ctx, cfg, addr, defaultHTTPIdleTimeout)
	}()

	select {
	case err = <-errCh:
		if err == nil {
			t.Fatal("serveHTTP() expected error for port conflict, got nil")
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("serveHTTP() did not return within timeout for port conflict")
	}
}

// TestRun_GitLabPingFailure_StartsDegraded verifies that a failing GitLab
// connectivity ping does not abort startup: [run] continues in degraded mode
// (the server must stay usable so self-diagnostics can
// run). run then serves stdio until the test binary's stdin reports EOF, so
// the assertion accepts a clean exit or a transport-closed error but rejects
// a connectivity error and a hang. The old expectation (run returns an error
// on ping failure) predates degraded-mode startup and only passed through a
// test-order accident.
func TestRun_GitLabPingFailure_StartsDegraded(t *testing.T) {
	srv := newFailingGitLabServer(t, http.StatusForbidden)
	t.Setenv("GITLAB_URL", srv.URL)
	t.Setenv("GITLAB_TOKEN", testToken)
	t.Setenv("GITLAB_MCP_SKIP_TLS_VERIFY", "true")
	awaitStdioStartup(t)

	done := make(chan error, 1)
	go func() { done <- run(nil) }()
	select {
	case err := <-done:
		if err != nil && strings.Contains(err.Error(), "ping") {
			t.Fatalf("run() aborted on ping failure instead of starting degraded: %v", err)
		}
	case <-time.After(testCatalogBuildTimeout):
		t.Fatal("run() did not return; expected stdio serve to end on closed stdin")
	}
}

// newMockGitLabServer creates a test HTTP server that responds to GitLab API
// endpoints needed by run() (version ping).
func newMockGitLabServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/version" {
			w.Header().Set(hdrContentType, mimeJSON)
			writeJSON(t, w, map[string]string{"version": "16.0.0", "revision": "test"})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newFailingGitLabServer(t *testing.T, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/version" {
			w.Header().Set(hdrContentType, mimeJSON)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"message":"error"}`))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestRunWithContext_SuccessHTTPIndividualTools verifies that [runWithContext]
// starts successfully in HTTP mode on the individual surface and shuts down
// cleanly on context cancellation.
func TestRunWithContext_SuccessHTTPIndividualTools(t *testing.T) {
	srv := newMockGitLabServer(t)

	ctx, cancel := context.WithCancel(context.Background())

	errCh := make(chan error, 1)
	go func() {
		errCh <- runWithContext(ctx, &httpConfig{
			addr:           ":0",
			gitlabURL:      srv.URL,
			toolSurface:    config.ToolSurfaceIndividual,
			maxHTTPClients: config.DefaultMaxHTTPClients,
			sessionTimeout: config.DefaultSessionTimeout,
			oauthCacheTTL:  config.DefaultOAuthCacheTTL,
		})
	}()

	time.Sleep(200 * time.Millisecond)
	cancel()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("runWithContext() unexpected error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("runWithContext() did not return within timeout")
	}
}

// TestRunWithContext_SuccessHTTPMetaTools verifies that [runWithContext] starts
// successfully in HTTP mode on the meta surface and shuts down cleanly on
// context cancellation.
func TestRunWithContext_SuccessHTTPMetaTools(t *testing.T) {
	srv := newMockGitLabServer(t)

	ctx, cancel := context.WithCancel(context.Background())

	errCh := make(chan error, 1)
	go func() {
		errCh <- runWithContext(ctx, &httpConfig{
			addr:           ":0",
			gitlabURL:      srv.URL,
			toolSurface:    config.ToolSurfaceMeta,
			maxHTTPClients: config.DefaultMaxHTTPClients,
			sessionTimeout: config.DefaultSessionTimeout,
			oauthCacheTTL:  config.DefaultOAuthCacheTTL,
		})
	}()

	time.Sleep(200 * time.Millisecond)
	cancel()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("runWithContext() unexpected error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("runWithContext() did not return within timeout")
	}
}

// TestRunWithContext_SuccessStdio verifies that [runWithContext] in stdio mode
// returns promptly, and reports no error, when the context is already canceled.
//
// Both halves are the assertion. A cancelled context is how a signal reaches
// this call, and [serveStdio] maps it to a clean return precisely so a
// shutdown the operator asked for does not exit nonzero; returning at all is
// the other half, because the startup goroutine outlives the transport and a
// stdio shutdown that waited on it would hang the process a client has
// already let go of.
func TestRunWithContext_SuccessStdio(t *testing.T) {
	srv := newMockGitLabServer(t)
	t.Setenv("GITLAB_URL", srv.URL)
	t.Setenv("GITLAB_TOKEN", testToken)
	t.Setenv("GITLAB_MCP_TOOL_SURFACE", config.ToolSurfaceIndividual)
	awaitStdioStartup(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately so serving ends at once

	errCh := make(chan error, 1)
	go func() { errCh <- runWithContext(ctx, nil) }()

	select {
	case err := <-errCh:
		if err != nil {
			t.Errorf("runWithContext() = %v, want nil: a cancelled context is an ordinary shutdown", err)
		}
	case <-time.After(testCatalogBuildTimeout):
		t.Fatal("runWithContext() did not return after its context was cancelled")
	}
}

// TestRunWithContext_InvalidConfig verifies that [runWithContext] returns an
// error when configuration is invalid.
func TestRunWithContext_InvalidConfig(t *testing.T) {
	t.Setenv("GITLAB_URL", "")
	t.Setenv("GITLAB_TOKEN", "")

	err := runWithContext(context.Background(), nil)
	if err == nil {
		t.Fatal("expected error when config is invalid")
	}
	if !strings.Contains(err.Error(), "GITLAB_TOKEN") {
		t.Fatalf("error = %q, want GITLAB_TOKEN", err.Error())
	}
}

// TestRunWithContext_AnUnusableTelemetryIdentity_RefusesEitherTransport pins
// where the refusal of register row IDN-009 happens (issue 957): in the one
// place both transports start telemetry, before either reads its own
// configuration. The rest of each start is left unconfigured on purpose, so a
// start that went on past telemetry would fail on something else, a stdio run
// on its missing token and an HTTP one on the instance it names none of, and
// the refusal is seen to come first because it names the identity variable.
func TestRunWithContext_AnUnusableTelemetryIdentity_RefusesEitherTransport(t *testing.T) {
	restore := telemetryFlag
	t.Cleanup(func() { telemetryFlag = restore })
	telemetryFlag = nil
	t.Setenv("GITLAB_URL", "")
	t.Setenv("GITLAB_TOKEN", "")
	t.Setenv(telemetry.EnvSwitchName, "true")
	t.Setenv("OTEL_SDK_DISABLED", "")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
	t.Setenv("OTEL_EXPORTER_OTLP_TIMEOUT", "200")
	t.Setenv(telemetry.EnvIdentityKeyName, "")
	t.Setenv(telemetry.EnvIdentityRotationName, "24")

	for name, hcfg := range map[string]*httpConfig{"stdio": nil, "http": {}} {
		t.Run(name, func(t *testing.T) {
			err := runWithContext(t.Context(), hcfg)
			if err == nil || !strings.Contains(err.Error(), telemetry.EnvIdentityRotationName) {
				t.Errorf("runWithContext() = %v, want the refusal naming %s", err, telemetry.EnvIdentityRotationName)
			}
		})
	}
}

// TestRunWithContext_PingFailure_StartsInDegradedMode verifies that an
// unreachable or refusing GitLab does not stop the server from starting.
//
// That is deliberate: a server that refused to start because its instance was
// briefly down would be harder to work with than one that starts and reports
// the failure per call, so runWithContext logs the failed check and enables
// lazy initialization instead.
//
// This test used to assert the opposite, and passed for a reason that had
// nothing to do with the ping. Nothing here fails, so the run reached
// serveStdio, whose transport returned an error when the test's own stdin hit
// EOF — that error was what the assertion caught. The transport now treats EOF
// as the ordinary end of a session (a client closing its pipe is not a
// failure), which is what exposed it. Ending cleanly is asserted alongside the
// startup, so the same false positive cannot come back.
func TestRunWithContext_PingFailure_StartsInDegradedMode(t *testing.T) {
	srv := newFailingGitLabServer(t, http.StatusForbidden)
	t.Setenv("GITLAB_URL", srv.URL)
	t.Setenv("GITLAB_TOKEN", testToken)
	t.Setenv("GITLAB_MCP_SKIP_TLS_VERIFY", "true")
	awaitStdioStartup(t)

	ctx, cancel := context.WithTimeout(context.Background(), testCatalogBuildTimeout)
	defer cancel()

	// stdin is already at EOF here, so the session ends as soon as it starts.
	// Reaching that point at all is the assertion: the refused ping did not
	// stop the server from coming up.
	if err := runWithContext(ctx, nil); err != nil {
		t.Fatalf("a refused connectivity check stopped the server from starting: %v", err)
	}
	if ctx.Err() != nil {
		t.Error("the run did not return on its own; it was cut short by the timeout")
	}
}

// TestRunWithContext_ClientCreationError verifies that [runWithContext] returns
// a descriptive error when the GitLab URL is malformed and fails validation.
func TestRunWithContext_ClientCreationError(t *testing.T) {
	t.Setenv("GITLAB_URL", "://bad")
	t.Setenv("GITLAB_TOKEN", testToken)

	err := runWithContext(context.Background(), nil)
	if err == nil {
		t.Fatal("expected error when gitlab URL is malformed")
	}
	if !strings.Contains(err.Error(), "GITLAB_URL is not a valid URL") {
		t.Errorf("expected 'GITLAB_URL is not a valid URL' in error, got: %v", err)
	}
}

// TestRunWithContext_HTTPMissingURL verifies that HTTP mode starts only when
// the caller's free choice of instance was asked for explicitly.
//
// This used to assert the opposite, and the behavior it pinned is the finding:
// with no --gitlab-url the GITLAB-URL header selected any host, the credential
// was verified against that same host, and every tool call went wherever the
// caller pointed it.
func TestRunWithContext_HTTPMissingURL(t *testing.T) {
	for _, tc := range []struct {
		name       string
		allowAny   bool
		wantsStart bool
	}{
		{"without_the_escape_hatch", false, false},
		{"with_the_escape_hatch", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			go func() {
				// Give the HTTP server a brief moment to start, then stop it
				// to avoid waiting on the global test timeout.
				time.Sleep(50 * time.Millisecond)
				cancel()
			}()

			err := runWithContext(ctx, &httpConfig{
				addr:              "127.0.0.1:0",
				gitlabURL:         "",
				allowAnyGitLabURL: tc.allowAny,
				maxHTTPClients:    config.DefaultMaxHTTPClients,
				sessionTimeout:    config.DefaultSessionTimeout,
				oauthCacheTTL:     config.DefaultOAuthCacheTTL,
			})
			if tc.wantsStart {
				if err != nil {
					t.Fatalf("runWithContext with --allow-any-gitlab-url: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("HTTP mode started with no instance and no escape hatch")
			}
			if !strings.Contains(err.Error(), "--gitlab-url") {
				t.Errorf("error = %q, want it to name the missing flag", err)
			}
		})
	}
}

// TestRunWithContext_HTTPInvalidURL verifies that HTTP mode returns an error
// when --gitlab-url has an invalid scheme or missing host.
func TestRunWithContext_HTTPInvalidURL(t *testing.T) {
	tests := []struct {
		name, url, wantSubstr string
	}{
		{"bad_scheme", "ftp://gitlab.example.com", "http:// or https://"},
		{"no_host", "https://", "must include a host"},
		{"malformed", "://bad", "not a valid URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := runWithContext(context.Background(), &httpConfig{
				addr:           ":0",
				gitlabURL:      tt.url,
				maxHTTPClients: config.DefaultMaxHTTPClients,
				sessionTimeout: config.DefaultSessionTimeout,
			})
			if err == nil {
				t.Fatal("expected error for invalid --gitlab-url")
			}
			if !strings.Contains(err.Error(), tt.wantSubstr) {
				t.Errorf("error = %q, want substring %q", err.Error(), tt.wantSubstr)
			}
		})
	}
}

// TestNormalizeFixedGitLabURL_ReadsBothFields pins the invariant that the two
// instance fields are both INPUTS.
//
// The flag parser fills the list; a caller constructing httpConfig directly
// fills the singular field. Reading only the list discards that URL along with
// its validation — an unusable --gitlab-url stopped being rejected and the
// server started anyway, serving an instance nobody configured. That is not
// hypothetical: it hung TestRunWithContext_HTTPInvalidURL for the full test
// timeout, because the run it was supposed to reject went on serving.
func TestNormalizeFixedGitLabURL_ReadsBothFields(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		hcfg      httpConfig
		wantURL   string
		wantList  []string
		wantErrIn string
	}{
		{
			name:     "the singular field alone is honored",
			hcfg:     httpConfig{gitlabURL: "https://gitlab.example.com/"},
			wantURL:  "https://gitlab.example.com",
			wantList: []string{"https://gitlab.example.com"},
		},
		{
			name:     "the list alone is honored",
			hcfg:     httpConfig{gitlabURLs: repeatedFlag{"https://gitlab.com", "https://gitlab.example.com"}},
			wantURL:  "https://gitlab.com",
			wantList: []string{"https://gitlab.com", "https://gitlab.example.com"},
		},
		{
			name:     "the list wins when both are set",
			hcfg:     httpConfig{gitlabURL: "https://ignored.example.com", gitlabURLs: repeatedFlag{"https://gitlab.com"}},
			wantURL:  "https://gitlab.com",
			wantList: []string{"https://gitlab.com"},
		},
		{
			name: "neither leaves both empty",
			hcfg: httpConfig{},
		},
		{
			// The validation that stopped running, and its message must
			// name the flag rather than the GITLAB-URL header.
			name:      "an unusable singular value is still rejected",
			hcfg:      httpConfig{gitlabURL: "ftp://gitlab.example.com"},
			wantErrIn: "--gitlab-url must use http:// or https://",
		},
		{
			name:      "an unusable entry in the list is rejected",
			hcfg:      httpConfig{gitlabURLs: repeatedFlag{"https://gitlab.com", "https://"}},
			wantErrIn: "--gitlab-url must include a host",
		},
		{
			// The parser's error quotes the value, login included.
			name:      "a value that does not parse is rejected without being quoted",
			hcfg:      httpConfig{gitlabURL: "https://user:secret%zz@gitlab.example.com"},
			wantErrIn: "--gitlab-url is not a valid URL (value not shown",
		},
		{
			// Without its https://, the login is what parses as the scheme.
			name:      "a login standing for the scheme is rejected without being quoted",
			hcfg:      httpConfig{gitlabURL: "glpat-FAKEfakeFAKEfake0001:x@gitlab.example.com"},
			wantErrIn: "--gitlab-url must use http:// or https:// scheme (value not shown",
		},
		{
			// net/http dials this instance as xn--gitlab-qyd.com. Folding it
			// to gitlab.com published, and served, an instance the operator
			// never named.
			name:     "an instance written with a dotted capital I is published as written",
			hcfg:     httpConfig{gitlabURLs: repeatedFlag{"https://GİTLAB.com/"}},
			wantURL:  "https://g%C4%B0tlab.com",
			wantList: []string{"https://g%C4%B0tlab.com"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hcfg := tt.hcfg
			err := normalizeFixedGitLabURL(&hcfg)

			if tt.wantErrIn != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErrIn) {
					t.Fatalf("error = %v, want one containing %q", err, tt.wantErrIn)
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeFixedGitLabURL() error = %v", err)
			}
			if hcfg.gitlabURL != tt.wantURL {
				t.Errorf("gitlabURL = %q, want %q", hcfg.gitlabURL, tt.wantURL)
			}
			if !slices.Equal([]string(hcfg.gitlabURLs), tt.wantList) {
				t.Errorf("gitlabURLs = %v, want %v", hcfg.gitlabURLs, tt.wantList)
			}
		})
	}
}

// TestCreateServer_ReturnsConfiguredServer verifies that [createServer]
// produces a valid MCP server with tools, resources, and prompts registered.
func TestCreateServer_ReturnsConfiguredServer(t *testing.T) {
	serverInfo := initializeTestServer(t, &config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual})
	if name := serverInfo["name"]; name != serverName {
		t.Errorf("serverInfo.name = %q, want %q", name, serverName)
	}
}

func initializeTestServer(t *testing.T, cfg *config.ServerConfig) map[string]any {
	t.Helper()
	server := mustCreateServer(t, newMockGitLabClient(t), cfg)
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server { return server }, nil)
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL, strings.NewReader(body))
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)

	resp, err := testHTTPClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	sessionID := resp.Header.Get(hdrMCPSessionID)
	t.Cleanup(func() { closeMCPSession(t, ts.URL, sessionID) })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	result := parseJSONRPCResponse(t, resp)
	res, ok := result["result"].(map[string]any)
	if !ok {
		t.Fatalf("response missing 'result': %v", result)
	}
	serverInfo, ok := res["serverInfo"].(map[string]any)
	if !ok {
		t.Fatalf("response missing 'serverInfo': %v", res)
	}
	return serverInfo
}

// TestPrintHelp_ContainsExpectedSections verifies that printHelp outputs
// all expected sections: version, author, flags, env vars, and JSON examples.
func TestPrintHelp_ContainsExpectedSections(t *testing.T) {
	stdout := captureStdout(t)

	printHelp()

	output := stdout()

	checks := []struct {
		name, want string
	}{
		{"title", "gitlab-mcp-server"},
		{"version label", "Version:"},
		{"author", "José M. Requena Plens"},
		{"repository", "https://github.com/jmrplens/gitlab-mcp-server"},
		{"flags section", "FLAGS"},
		{"http flag", "-http"},
		{"gitlab-url flag", "-gitlab-url"},
		{"skip-tls flag", "-skip-tls-verify"},
		{"meta-param-schema flag", "-meta-param-schema"},
		{"safe-mode flag", "-safe-mode"},
		{"embedded-resources flag", "-embedded-resources"},
		{"rate-limit-rps flag", "-rate-limit-rps"},
		{"rate-limit-burst flag", "-rate-limit-burst"},
		{"max-http-clients flag", "-max-http-clients"},
		{"session-timeout flag", "-session-timeout"},
		{"http-idle-timeout flag", "-http-idle-timeout"},
		{"stateless flag", "-stateless"},
		{"stateless default", "-stateless=false"},
		{"json-response flag", "-json-response"},
		{"max-request-body-bytes flag", "-max-request-body-bytes"},
		{"pprof-addr flag", "-pprof-addr"},
		{"language flag", "-language string"},
		{"language values", "en|es (default en)"},
		{"GITLAB_MCP_LANGUAGE env", "GITLAB_MCP_LANGUAGE"},
		{"env section", "ENVIRONMENT VARIABLES"},
		{"GITLAB_MCP_PPROF_ADDR env", "GITLAB_MCP_PPROF_ADDR"},
		{"GITLAB_URL env", "GITLAB_URL"},
		{"GITLAB_TOKEN env", "GITLAB_TOKEN"},
		{"GITLAB_MCP_TOOL_SURFACE env", "GITLAB_MCP_TOOL_SURFACE"},
		{"META_PARAM_SCHEMA env", "META_PARAM_SCHEMA"},
		{"GITLAB_MCP_SAFE_MODE env", "GITLAB_MCP_SAFE_MODE"},
		{"EMBEDDED_RESOURCES env", "EMBEDDED_RESOURCES"},
		{"UPLOAD_MAX_FILE_SIZE env", "UPLOAD_MAX_FILE_SIZE"},
		{"RATE_LIMIT_RPS env", "RATE_LIMIT_RPS"},
		{"RATE_LIMIT_BURST env", "RATE_LIMIT_BURST"},
		{"GITLAB_MCP_YOLO_MODE env", "GITLAB_MCP_YOLO_MODE"},
		{"json example", "mcp.json"},
		{"opencode example", "OpenCode"},
	}
	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			if !strings.Contains(output, c.want) {
				t.Errorf("printHelp missing %s: want substring %q", c.name, c.want)
			}
		})
	}
}

// TestPrintHelp_ListsEverySetting holds the curated -h text to the settings
// table, which it is the one hand-written copy of: every row's flag opens an
// entry of FLAGS (a short form such as "-h, " may come first), and every row's
// variable opens an entry of one of the ENVIRONMENT VARIABLES sections. A
// setting added to the table without a line in the help fails here, so the
// help cannot fall behind the two generated references.
func TestPrintHelp_ListsEverySetting(t *testing.T) {
	stdout := captureStdout(t)
	printHelp()
	output := stdout()

	for _, row := range config.Settings() {
		if row.Flag != "" {
			t.Run("flag "+row.Flag, func(t *testing.T) {
				entry := regexp.MustCompile(`(?m)^ {2}(-\S+, )?-` + regexp.QuoteMeta(row.Flag) + `(\s|$)`)
				if !entry.MatchString(output) {
					t.Errorf("printHelp lists no entry for -%s; add one to FLAGS", row.Flag)
				}
			})
		}
		if row.Variable != "" {
			t.Run("variable "+row.Variable, func(t *testing.T) {
				entry := regexp.MustCompile(`(?m)^ {2}` + regexp.QuoteMeta(row.Variable) + `(\s|$)`)
				if !entry.MatchString(output) {
					t.Errorf("printHelp lists no entry for %s; add one to ENVIRONMENT VARIABLES", row.Variable)
				}
			})
		}
	}
}

// TestPrintHelp_Transport_NamesEverySelectorAndThePrecedence verifies that
// -transport is documented in the curated help, with all three values it
// accepts and the rule that settles a run passing both selectors.
//
// The flag is discoverable through the flag package's own output, but nobody
// reads that: -h prints printHelp, and a transport flag missing from it is a
// flag an operator has to already know about to find. The precedence is worth
// stating there too, because -http is in every existing deployment and the
// answer to "what happens if I keep it" is the first question this flag raises.
func TestPrintHelp_Transport_NamesEverySelectorAndThePrecedence(t *testing.T) {
	stdout := captureStdout(t)

	printHelp()

	// The entry is its own line plus its indented continuation lines: the
	// description is long enough to wrap, and a value named on a wrapped line
	// is still documented.
	entry := helpEntry(stdout(), "-transport string")
	if entry == "" {
		t.Fatal("the help does not document -transport at all")
	}

	for _, tc := range []struct {
		name string
		want string
	}{
		{name: "stdio is named", want: transportStdio},
		{name: "http is named", want: transportHTTP},
		{name: "auto is named", want: transportAuto},
		{name: "the precedence over -http is stated", want: "defers to -http"},
		{name: "and which of the two wins when both are given", want: "given both, -transport wins"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(entry, tc.want) {
				t.Errorf("the -transport help entry does not mention %q: %q", tc.want, entry)
			}
		})
	}
}

// helpEntry returns one flag's help entry joined into a single line: the line
// naming the flag plus every continuation line under it indented deeper than
// that line, stopping at the first line that is not.
//
// The depth is what ends an entry, for flag rows and environment rows alike.
// It used to stop only at a blank line or a line starting with "-", which ends
// a flag row but not an environment row, since the rows of the environment
// block carry neither between them: handed GITLAB_MCP_EXCLUDE_TOOLS it
// returned that row and every row after it down to the end of the block, so an
// assertion about the one row could be satisfied by another.
//
// An entry is a line that starts with the name, not one that mentions it: the
// paragraph above the flag groups names the flags a stdio run refuses to start
// with, and a match anywhere in a line returned that paragraph as the entry of
// -exclude-tools.
func helpEntry(help, flagName string) string {
	lines := strings.Split(help, "\n")
	for i, candidate := range lines {
		if !strings.HasPrefix(strings.TrimSpace(candidate), flagName) {
			continue
		}
		depth := helpIndent(candidate)
		entry := []string{strings.TrimSpace(candidate)}
		for _, next := range lines[i+1:] {
			trimmed := strings.TrimSpace(next)
			if trimmed == "" || helpIndent(next) <= depth {
				break
			}
			entry = append(entry, trimmed)
		}
		return strings.Join(entry, " ")
	}
	return ""
}

// helpIndent returns how many leading spaces and tabs line carries.
func helpIndent(line string) int {
	return len(line) - len(strings.TrimLeft(line, " \t"))
}

// TestHelpEntry_SiblingRows_EndTheEntry verifies that [helpEntry] returns one
// row and its own continuation lines, and stops at the next row of the same
// depth, for a flag row and for an environment row.
//
// The environment rows are the case that matters: nothing but their indent
// separates one from the next, and the helper used to run on past them. The
// prose line above the rows names two of them, and is not their entry.
func TestHelpEntry_SiblingRows_EndTheEntry(t *testing.T) {
	help := strings.Join([]string{
		"  Prose that names -second and SECOND_VAR in passing, above both rows.",
		" Section",
		"  -first string    first flag",
		"                   continues here",
		"  -second string   second flag",
		"",
		"  FIRST_VAR        first variable",
		"                   continues here",
		"  SECOND_VAR       second variable",
		"                   also continues",
		"  THIRD_VAR        third variable",
	}, "\n")
	for _, tc := range []struct {
		name, flagName, want string
	}{
		{name: "flag row", flagName: "-first", want: "-first string    first flag continues here"},
		{name: "last flag row before a blank line", flagName: "-second", want: "-second string   second flag"},
		{name: "environment row", flagName: "FIRST_VAR", want: "FIRST_VAR        first variable continues here"},
		{name: "environment row between two others", flagName: "SECOND_VAR", want: "SECOND_VAR       second variable also continues"},
		{name: "last row of the text", flagName: "THIRD_VAR", want: "THIRD_VAR        third variable"},
		{name: "name the text does not carry", flagName: "ABSENT", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := helpEntry(help, tc.flagName); got != tc.want {
				t.Errorf("helpEntry(%q) = %q, want %q", tc.flagName, got, tc.want)
			}
		})
	}
}

// TestPrintHelp_ExcludeTools_NamesEverySpellingItAccepts verifies that the
// curated help describes an exclusion entry the way the server reads one: a
// tool name, a group name or a canonical action ID, on every surface.
//
// It said "tool names" alone, which hid the other two spellings the server
// accepts: the group name and the canonical action ID. The canonical ID is
// the one spelling that means the same thing on every surface, since the
// default surface reaches every action by it, and issue 911 made it work for
// the standalone utilities too, so an operator reading the help had no way
// to learn the spelling that works everywhere.
func TestPrintHelp_ExcludeTools_NamesEverySpellingItAccepts(t *testing.T) {
	stdout := captureStdout(t)

	printHelp()

	help := stdout()
	for _, name := range []string{"-exclude-tools", "GITLAB_MCP_EXCLUDE_TOOLS"} {
		t.Run(name, func(t *testing.T) {
			entry := helpEntry(help, name)
			for _, spelling := range []string{"tool names", "group names", "canonical action IDs", "every surface"} {
				t.Run(spelling, func(t *testing.T) {
					if !strings.Contains(entry, spelling) {
						t.Errorf("help for %s = %q, want it to say %q", name, entry, spelling)
					}
				})
			}
		})
	}
}

// TestPrintHelp_AllowPlaintextHTTP_SaysWhatItDeclaresAndWhereItIsRead holds
// the help of the plaintext listener opt-in to what an operator deciding
// whether to set it has to know: that a TCP listener off loopback without TLS
// is served by default and warns at startup, that the opt-in at true is a
// statement that something in front of the listener encrypts the hop, that at
// false it is the hardened mode, which refuses such a listener, and that it is
// read from the environment too, which is the one way a container that keeps
// the image's command can set it.
// Both entries are checked, the flag's and the variable's, since an operator
// reads whichever they arrived at.
func TestPrintHelp_AllowPlaintextHTTP_SaysWhatItDeclaresAndWhereItIsRead(t *testing.T) {
	stdout := captureStdout(t)

	printHelp()

	help := stdout()
	for _, tc := range []struct {
		entry string
		says  []string
	}{
		{entry: "-allow-plaintext-http", says: []string{"plain HTTP", "loopback", "warns", "TLS", "GITLAB_MCP_ALLOW_PLAINTEXT_HTTP", "default true", "false", "hardened mode", "refuses"}},
		{entry: "GITLAB_MCP_ALLOW_PLAINTEXT_HTTP", says: []string{"plain HTTP", "loopback", "TLS", "default", "true", "false", "hardened mode", "refuses"}},
	} {
		t.Run(tc.entry, func(t *testing.T) {
			entry := helpEntry(help, tc.entry)
			if entry == "" {
				t.Fatalf("the help has no entry for %s", tc.entry)
			}
			for _, want := range tc.says {
				if !strings.Contains(entry, want) {
					t.Errorf("help for %s = %q, want it to say %q", tc.entry, entry, want)
				}
			}
		})
	}
}

// TestPrintHelp_FlagIntro_NamesEachTransportFlagTheEnvironmentSets holds the
// paragraph above the flag groups to the environment overlay. It says the
// transport and listener flags read no variable and names the exceptions, and
// an operator who believes it never looks for the variable that sets a flag
// they did not pass. The exceptions are derived rather than listed: every flag
// of the Transport group that [overlaySettings] carries, a table
// [TestOverlaySettings_CoverEveryOverlayField] keeps complete, and no other.
func TestPrintHelp_FlagIntro_NamesEachTransportFlagTheEnvironmentSets(t *testing.T) {
	stdout := captureStdout(t)

	printHelp()

	help := stdout()
	transport := helpGroupFlags(help, "Transport")
	if len(transport) == 0 {
		t.Fatal("the help has no Transport group, or the group lists no flag")
	}
	var want []string
	for _, setting := range overlaySettings() {
		if slices.Contains(transport, "-"+setting.flag) {
			want = append(want, "-"+setting.flag)
		}
	}
	got := helpFlagIntroExceptions(help)
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("the paragraph above the flag groups names %q as the transport and listener flags a variable sets, want %q", got, want)
	}
}

// helpGroupFlags returns the flags the help lists under one group heading,
// each spelled as its row spells it ("-http-addr"). A heading is indented one
// space and its rows two, so the group ends at the next line indented one.
func helpGroupFlags(help, group string) []string {
	var flags []string
	inGroup := false
	for line := range strings.SplitSeq(help, "\n") {
		switch {
		case line == " "+group:
			inGroup = true
		case !inGroup:
		case helpIndent(line) == 1:
			return flags
		case helpIndent(line) == 2 && strings.HasPrefix(strings.TrimSpace(line), "-"):
			flags = append(flags, strings.Fields(line)[0])
		}
	}
	return flags
}

// helpFlagIntroExceptions returns the flags the paragraph above the flag
// groups names as the exceptions to "the transport and listener flags have
// none": every flag spelled between that clause and the end of its sentence.
func helpFlagIntroExceptions(help string) []string {
	_, rest, found := strings.Cut(strings.Join(strings.Fields(help), " "), "listener flags have none")
	if !found {
		return nil
	}
	sentence, _, _ := strings.Cut(rest, ".")
	var flags []string
	for word := range strings.FieldsSeq(sentence) {
		if name := strings.TrimRight(word, ","); strings.HasPrefix(name, "-") {
			flags = append(flags, name)
		}
	}
	return flags
}

// TestPrintHelp_RevalidateInterval_DoesNotPromiseThatZeroStopsReverification
// verifies that the help says what the pool now does.
//
// The pool rebuilds any entry whose credential was last checked more than
// [serverpool.DefaultMaxCredentialAge] ago, and that ceiling cannot be turned
// off. "0 to disable" was true before the ceiling existed; leaving it there
// tells an operator who needs re-verification stopped, for a long-lived
// stateful session that a rebuild answers 404, that a flag they set achieved
// it.
func TestPrintHelp_RevalidateInterval_DoesNotPromiseThatZeroStopsReverification(t *testing.T) {
	stdout := captureStdout(t)

	printHelp()

	// The entry is its own line plus any indented continuation lines, since a
	// flag long enough to need this correction is long enough to wrap.
	line := helpEntry(stdout(), "-revalidate-interval")
	if line == "" {
		t.Fatal("the help does not document -revalidate-interval at all")
	}
	if strings.Contains(line, "0 to disable") {
		t.Errorf("the help still promises that 0 disables re-validation: %q", line)
	}
	if !strings.Contains(line, serverpool.DefaultMaxCredentialAge.String()) {
		t.Errorf("the help does not name the credential ceiling that keeps running at 0: %q", line)
	}
}

// The headers of the help's two environment blocks, and the heading after the
// second, which [helpBlock] cuts the help at.
const (
	helpStdioEnvironmentHeader = "ENVIRONMENT VARIABLES (stdio mode)\n"
	helpHTTPEnvironmentHeader  = "ENVIRONMENT VARIABLES (HTTP mode)\n"
	helpExamplesHeader         = "JSON CONFIGURATION EXAMPLES\n"
)

// helpBlock returns the part of help between the line start and the line end,
// or the empty string when either is missing.
func helpBlock(help, start, end string) string {
	_, rest, found := strings.Cut(help, start)
	if !found {
		return ""
	}
	block, _, found := strings.Cut(rest, end)
	if !found {
		return ""
	}
	return block
}

// TestPrintHelp_StdioParagraph_NamesEveryFlagThatSetsAVariable holds the
// paragraph that tells a stdio user which flags their server reads to the
// table of the flags that write a variable, which every transport reads. The
// paragraph names them outside the General group, which it counts whole, so
// every such flag must sit in that group or be named in its list: one in
// neither is a flag a stdio user is told nothing about, or worse, is left to
// assume is HTTP-only.
func TestPrintHelp_StdioParagraph_NamesEveryFlagThatSetsAVariable(t *testing.T) {
	stdout := captureStdout(t)
	printHelp()
	help := stdout()

	general := helpBlock(help, " General\n", " Transport\n")
	_, rest, found := strings.Cut(help, "the ones that set a variable")
	if !found {
		t.Fatal("the help has no paragraph naming the flags that set a variable")
	}
	list, _, _ := strings.Cut(rest, ")")
	listed := strings.Fields(strings.ReplaceAll(strings.Trim(list, " \n("), ",", " "))
	for _, entry := range envBackedFlags {
		t.Run(entry.flagName, func(t *testing.T) {
			inGeneral := strings.Contains(general, "  -"+entry.flagName+" ")
			named := slices.Contains(listed, "-"+entry.flagName)
			if inGeneral == named {
				t.Errorf("-%s is in the General group %v and in the list of flags that set a variable %v; want exactly one of the two (list: %v)",
					entry.flagName, inGeneral, named, listed)
			}
		})
	}
}

// TestPrintHelp_HTTPEnvironmentBlock_ListsTheSettingsStdioDoesNotRead holds
// the split of the help's two environment blocks to the code: the HTTP block,
// whose variables it says have no stdio equivalent, documents exactly the
// settings only HTTP mode has ([config.HTTPOnlyEnvUses] with every setting
// this project defines set), and the stdio block documents none of them.
//
// Nothing held the split, so a setting stdio began reading kept its entry
// under "no stdio equivalent": GITLAB_MCP_ACTION_TIMEOUT, which bounds an
// action on both transports, sat there marked as both transports', and
// GITLAB_MCP_SESSION_REVALIDATE_INTERVAL stayed there after issue 1171 gave
// stdio the setting. A setting HTTP mode gains fails here until it has an
// entry in the HTTP block.
//
// Not parallel: it sets environment variables.
func TestPrintHelp_HTTPEnvironmentBlock_ListsTheSettingsStdioDoesNotRead(t *testing.T) {
	stdout := captureStdout(t)
	printHelp()
	help := stdout()

	for _, name := range config.PrefixedEnvNames() {
		t.Setenv(config.EnvPrefix+name, "set")
	}
	httpOnly := config.HTTPOnlyEnvUses()

	httpBlock := helpVariableNames(helpBlock(help, helpHTTPEnvironmentHeader, helpExamplesHeader))
	if got := slices.Sorted(slices.Values(httpBlock)); !slices.Equal(got, httpOnly) {
		t.Errorf("the HTTP environment block documents %v, want the settings only HTTP mode has, %v", got, httpOnly)
	}
	for _, name := range helpVariableNames(helpBlock(help, helpStdioEnvironmentHeader, helpHTTPEnvironmentHeader)) {
		if slices.Contains(httpOnly, name) {
			t.Errorf("the stdio environment block documents %s, a setting only HTTP mode has", name)
		}
	}
}

// helpVariableNames returns the variables block documents, the first word of
// each row that names one of this project's settings.
func helpVariableNames(block string) []string {
	var names []string
	for line := range strings.SplitSeq(block, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && strings.HasPrefix(fields[0], config.EnvPrefix) && helpIndent(line) == 2 {
			names = append(names, fields[0])
		}
	}
	return names
}

// TestPrintHelp_RevalidateIntervalVariable_SaysWhatStdioReadsItFor holds the
// help's entry of GITLAB_MCP_SESSION_REVALIDATE_INTERVAL to both of its
// readers since issue 1171 gave stdio the setting: it sits in the stdio block
// marked as both transports' and names the stdio re-read, and the default and
// the pool's credential ceiling it prints are the constants the two readers
// use.
//
// It stayed in the HTTP block, under "The variables below have no stdio
// equivalent", after stdio began re-reading a fine-grained token's grant at it,
// so -h told a stdio operator the variable did nothing there.
func TestPrintHelp_RevalidateIntervalVariable_SaysWhatStdioReadsItFor(t *testing.T) {
	stdout := captureStdout(t)
	printHelp()
	help := stdout()

	const name = "GITLAB_MCP_SESSION_REVALIDATE_INTERVAL"
	if entry := helpEntry(helpBlock(help, helpHTTPEnvironmentHeader, helpExamplesHeader), name); entry != "" {
		t.Errorf("the HTTP block, whose variables have no stdio equivalent, documents %s: %q", name, entry)
	}
	entry := helpEntry(helpBlock(help, helpStdioEnvironmentHeader, helpHTTPEnvironmentHeader), name)
	if entry == "" {
		t.Fatalf("the stdio environment block does not document %s", name)
	}
	for _, want := range []string{
		"Both transports",
		"a stdio process re-reads its fine-grained token's grant",
		fmt.Sprintf("(default %s; 0 stops the periodic", config.DefaultRevalidateInterval),
		fmt.Sprintf("older than %s is still rebuilt", serverpool.DefaultMaxCredentialAge),
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(entry, want) {
				t.Errorf("help entry %s = %q, want it to carry %q", name, entry, want)
			}
		})
	}
}

// TestPrintHelp_LanguageFlag_NamesTheListingsThatStayEnglish holds the
// -language entry to what the setting leaves English. The package that holds
// the translated texts is a message catalog, so an entry saying the catalog
// stays English reads as the opposite of what es does; the entry names the
// listings a gateway validates instead.
func TestPrintHelp_LanguageFlag_NamesTheListingsThatStayEnglish(t *testing.T) {
	stdout := captureStdout(t)
	printHelp()
	entry := helpEntry(stdout(), "-language")

	const want = "What the model reads, the tool, prompt and resource listings and the logs stay English."
	if !strings.Contains(entry, want) {
		t.Errorf("the -language entry = %q, want it to carry %q", entry, want)
	}
	if strings.Contains(entry, "catalog") {
		t.Errorf("the -language entry = %q, which says the catalog stays English", entry)
	}
}

// TestPrintHelp_EachDefaultIsPrintedInItsOwnEntry holds every value the help
// formats from a constant to the entry that describes it. They reach one
// format string as a long list of arguments in which two of the same type can
// trade places with nothing to notice, and the help would then document one
// flag's default under another flag's name. The build's version and commit are
// given values of their own for the same reason.
func TestPrintHelp_EachDefaultIsPrintedInItsOwnEntry(t *testing.T) {
	withBuildIdentity(t, "9.8.7-help", "c0mm1t-help")
	stdout := captureStdout(t)
	printHelp()
	help := stdout()

	for _, tc := range []struct{ entry, want string }{
		{entry: "Version:", want: "Version:      9.8.7-help (commit: c0mm1t-help)"},
		{entry: "Author:", want: "Author:       " + projectAuthor},
		{entry: "Department:", want: strings.TrimSpace("Department:   " + projectDepartment)},
		{entry: "Repository:", want: "Repository:   " + projectRepository},
		{entry: "-session-timeout duration", want: fmt.Sprintf("(default %s)", config.DefaultSessionTimeout)},
		{entry: "-session-timeout duration", want: "keeps one of the process's session slots until it expires, and with 0 until"},
		{entry: "-max-http-clients int", want: fmt.Sprintf("at %d here, and with -stateless=false", processHeldRequests.limit)},
		{entry: "-max-http-clients int", want: fmt.Sprintf("sessions kept at half of that, %d here", processStatefulSessions.limit)},
		{entry: "GITLAB_MCP_SESSION_TIMEOUT", want: "keeps one of the process's session slots until it expires"},
		{entry: "-oauth-cache-ttl duration", want: fmt.Sprintf("(default %s, min %s, max %s)", config.DefaultOAuthCacheTTL, config.MinOAuthCacheTTL, config.MaxOAuthCacheTTL)},
		{entry: "-revalidate-interval dur", want: fmt.Sprintf("(default %s; 0 stops", config.DefaultRevalidateInterval)},
		{entry: "-revalidate-interval dur", want: fmt.Sprintf("older than %s is still rebuilt", serverpool.DefaultMaxCredentialAge)},
		{entry: "-max-http-clients int", want: fmt.Sprintf("(default %d)", config.DefaultMaxHTTPClients)},
		{entry: "-pool-idle-timeout dur", want: fmt.Sprintf("(default %s, 0 to disable)", config.DefaultPoolIdleTimeout)},
		{entry: "-rate-limit-burst int", want: fmt.Sprintf("(default %d)", config.DefaultRateLimitBurst)},
		{entry: "-auth-failure-limit int", want: fmt.Sprintf("(default %d;", config.DefaultAuthFailureLimit)},
		{entry: "-auth-failure-window dur", want: fmt.Sprintf("(default %s;", config.DefaultAuthFailureWindow)},
		// A zero failure window switches the failure budget off and nothing
		// else (issue 958), in both blocks.
		{entry: "-auth-failure-window dur", want: "0 disables the failure budget alone, and the escalation steps by the default"},
		{entry: "GITLAB_MCP_AUTH_FAILURE_WINDOW", want: "0 disables the failure budget alone, and the escalation steps by the default"},
		{entry: "GITLAB_MCP_SESSION_TIMEOUT", want: "and with 0 until its credential's pool entry is evicted"},
		{entry: "-auth-distinct-token-limit int", want: fmt.Sprintf("(default %d;", config.DefaultAuthDistinctTokenLimit)},
		{entry: "-auth-distinct-token-window dur", want: fmt.Sprintf("(default %s)", config.DefaultAuthDistinctWindow)},
		{entry: "GITLAB_MCP_AUTH_FAILURE_LIMIT", want: fmt.Sprintf("(default %d;", config.DefaultAuthFailureLimit)},
		{entry: "GITLAB_MCP_AUTH_FAILURE_WINDOW", want: fmt.Sprintf("(default %s;", config.DefaultAuthFailureWindow)},
		{entry: "GITLAB_MCP_AUTH_DISTINCT_TOKEN_LIMIT", want: fmt.Sprintf("(default %d;", config.DefaultAuthDistinctTokenLimit)},
		{entry: "GITLAB_MCP_AUTH_DISTINCT_TOKEN_WINDOW", want: fmt.Sprintf("(default %s)", config.DefaultAuthDistinctWindow)},
		// The discovery documents' bucket (RTC-008), in both blocks.
		{entry: "-discovery-rate-limit-rps float", want: fmt.Sprintf("(default %d; 0 disables it", config.DefaultDiscoveryRateLimitRPS)},
		{entry: "-discovery-rate-limit-burst int", want: fmt.Sprintf("(default %d; 0 disables it)", config.DefaultDiscoveryRateLimitBurst)},
		{entry: "GITLAB_MCP_DISCOVERY_RATE_LIMIT_RPS", want: fmt.Sprintf("(default %d; 0 disables it)", config.DefaultDiscoveryRateLimitRPS)},
		{entry: "GITLAB_MCP_DISCOVERY_RATE_LIMIT_BURST", want: fmt.Sprintf("(default %d; 0 disables it)", config.DefaultDiscoveryRateLimitBurst)},
		// The upload limit is written as a size with a suffix, which the
		// entry used to describe as bytes alone, and its two bounds are held
		// to the constants config enforces.
		{entry: "-upload-max-file-size s", want: "a byte count, or one with a KB, MB or GB suffix"},
		{entry: "-upload-max-file-size s", want: fmt.Sprintf("(default %dGB, at most %dGB)", config.DefaultMaxFileSize>>30, config.MaxFileSize>>30)},
		{entry: "GITLAB_MCP_UPLOAD_MAX_FILE_SIZE", want: "a byte count, or one with a KB, MB or GB suffix"},
		{entry: "GITLAB_MCP_UPLOAD_MAX_FILE_SIZE", want: fmt.Sprintf("(default %dGB, at most %dGB)", config.DefaultMaxFileSize>>30, config.MaxFileSize>>30)},
		// The same ceiling holds an import archive (issue 2001), which the
		// entries used to leave out by naming the upload and file-read tools
		// alone.
		{entry: "-upload-max-file-size s", want: "the upload and file-read tools accept, an import archive included"},
		{entry: "GITLAB_MCP_UPLOAD_MAX_FILE_SIZE", want: "the upload and file-read tools accept, an import archive included"},
		{entry: "-resource-documentation string", want: "(default: this project's OAuth application page)"},
		// The listen ceiling's flag, which issue 957 added, and its variable
		// state the register's two ceilings, the configurable one and the
		// process's beside it.
		{entry: "-max-listen-streams int", want: fmt.Sprintf("(default %d; 0 removes this ceiling", maxListenStreamsPerCredential)},
		{entry: "-max-listen-streams int", want: fmt.Sprintf("the process-wide one of %d stays", maxListenStreamsPerProcess)},
		{entry: "GITLAB_MCP_MAX_LISTEN_STREAMS", want: fmt.Sprintf("(default %d; 0 disables the per-credential ceiling)", maxListenStreamsPerCredential)},
		// The tier entry said "omit to detect from license", the one step
		// that answers nobody on GitLab.com, and named neither the namespace
		// plans nor the groups a member of a paid group is detected by.
		{entry: "GITLAB_MCP_TIER", want: "omit to detect it from the license, then the plans of the namespaces the token administers, then, on GitLab.com, of the groups it is a member of"},
	} {
		t.Run(tc.entry+" "+tc.want, func(t *testing.T) {
			got := helpEntry(help, tc.entry)
			if strings.HasSuffix(tc.entry, ":") {
				if got != tc.want {
					t.Errorf("help line %q = %q, want %q", tc.entry, got, tc.want)
				}
				return
			}
			if !strings.Contains(got, tc.want) {
				t.Errorf("help entry %q = %q, want it to carry %q", tc.entry, got, tc.want)
			}
		})
	}
	if want := fmt.Sprintf("GitLab instance URL (default: %s;", config.DefaultGitLabURL); !strings.Contains(help, want) {
		t.Errorf("the GITLAB_URL entry does not carry %q", want)
	}
}

// TestPrintHelp_RetiredNames_SayWhatStartupDoesWithThem holds the paragraph
// opening the environment block to what this version does with a retired
// spelling. It used to say the unprefixed spelling still worked and would be
// removed in 3.1.0, which stopped being true in 3.1.0 itself: nothing reads
// one now, and the three that withhold part of what the server serves refuse
// the start. The names it calls refusals are the ones [config.RetiredEnvUses]
// refuses on, read by setting every retired spelling, so a fourth protection
// added there fails here until the help names it.
//
// Not parallel: it sets environment variables.
func TestPrintHelp_RetiredNames_SayWhatStartupDoesWithThem(t *testing.T) {
	stdout := captureStdout(t)
	printHelp()
	help := stdout()

	_, rest, found := strings.Cut(help, "ENVIRONMENT VARIABLES (stdio mode)\n")
	if !found {
		t.Fatal("the help has no stdio environment block")
	}
	paragraph, _, _ := strings.Cut(rest, "\n\n")
	paragraph = strings.Join(strings.Fields(paragraph), " ")

	for _, stale := range []string{"still works", "still work", "is removed in"} {
		t.Run("not "+stale, func(t *testing.T) {
			if strings.Contains(paragraph, stale) {
				t.Errorf("the paragraph says %q of names 3.1.0 removed: %s", stale, paragraph)
			}
		})
	}
	if !strings.Contains(paragraph, "removed in 3.1.0 and are no longer read") {
		t.Errorf("the paragraph does not say the old spellings are no longer read: %s", paragraph)
	}

	for _, name := range config.PrefixedEnvNames() {
		t.Setenv(config.RetiredEnvName(name), "1")
	}
	refuse, _ := config.RetiredEnvUses()
	if len(refuse) == 0 {
		t.Fatal("config.RetiredEnvUses() refuses on no retired name, so there is nothing to hold the help to")
	}
	for _, line := range refuse {
		retired, _, _ := strings.Cut(line, " ")
		t.Run(retired, func(t *testing.T) {
			if !regexp.MustCompile(`\b` + regexp.QuoteMeta(retired) + `\b`).MatchString(paragraph) {
				t.Errorf("startup refuses on %s, but the paragraph never names it: %s", retired, paragraph)
			}
		})
	}
}

// TestPrintHelp_LinksTheDocumentationSite verifies that the help sends a reader
// to the documentation site rather than to a path in the repository. The help
// is read where the binary runs, which is seldom a checkout, so the telemetry
// guide's path in the repository, which it used to name, was nothing a reader
// could open, and the pages under docs/ that held the user documentation have
// moved to the site.
func TestPrintHelp_LinksTheDocumentationSite(t *testing.T) {
	stdout := captureStdout(t)
	printHelp()
	help := stdout()

	if found := regexp.MustCompile(`docs/(guides|reference|concepts)/|getting-started\.md`).FindString(help); found != "" {
		t.Errorf("the help names %q, a path in the repository rather than a page of the site", found)
	}
	for _, want := range []string{
		"See\n  https://docs.jmrp.io/gitlab-mcp-server/operations/telemetry/.",
		"Every other client: https://docs.jmrp.io/gitlab-mcp-server/install/clients/",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(help, want) {
				t.Errorf("the help does not carry %q", want)
			}
		})
	}
	requireSitePages(t, help)
}

// siteAddress matches an address of the documentation site in printed text,
// the route after the site root captured; a sentence's closing period is not
// part of it.
var siteAddress = regexp.MustCompile(`https://docs\.jmrp\.io/gitlab-mcp-server(/[A-Za-z0-9_./#-]*[A-Za-z0-9_/#-])?`)

// requireSitePages fails for every documentation site address text names that
// no page of site/src/content/docs answers, or whose anchor no heading of that
// page carries. check-doc-links resolves the addresses the Markdown and MDX
// files spell, and nothing reads the ones a Go string prints, so a renamed
// page left the help linking to a 404 with every gate green.
func requireSitePages(t *testing.T, text string) {
	t.Helper()
	matches := siteAddress.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		t.Fatal("the text names no address of the documentation site")
	}
	docs := filepath.Join("..", "..", "site", "src", "content", "docs")
	for _, match := range matches {
		t.Run(match[0], func(t *testing.T) {
			route, anchor, _ := strings.Cut(strings.Trim(match[1], "/"), "#")
			route = strings.TrimSuffix(route, "/")
			base := filepath.Join(docs, filepath.FromSlash(route))
			candidates := []string{base + ".mdx", filepath.Join(base, "index.mdx")}
			if route == "" {
				candidates = []string{filepath.Join(docs, "index.mdx")}
			}
			var page []byte
			for _, candidate := range candidates {
				if data, err := os.ReadFile(candidate); err == nil { //#nosec G304 -- a page path under the repository's site tree
					page = data
					break
				}
			}
			if page == nil {
				t.Fatalf("%s names no page under site/src/content/docs", match[0])
			}
			if anchor != "" && !pageHasHeading(string(page), anchor) {
				t.Errorf("%s names no heading %q on its page", match[0], anchor)
			}
		})
	}
}

// pageHasHeading reports whether a Markdown page carries a heading whose
// Starlight anchor is anchor: github-slugger's rule, lower case with every
// character but a letter, a digit, a hyphen or an underscore dropped and each
// space made a hyphen.
func pageHasHeading(page, anchor string) bool {
	for line := range strings.SplitSeq(page, "\n") {
		heading := strings.TrimLeft(line, "#")
		if heading == line || !strings.HasPrefix(heading, " ") {
			continue
		}
		slug := strings.Map(func(r rune) rune {
			switch {
			case unicode.IsLetter(r), unicode.IsDigit(r), r == '-', r == '_':
				return unicode.ToLower(r)
			case r == ' ':
				return '-'
			default:
				return -1
			}
		}, strings.TrimSpace(heading))
		if slug == anchor {
			return true
		}
	}
	return false
}

// TestRequireSitePages_Addresses_ResolvedToPagesAndHeadings pins the reading
// the help and first-run checks rely on, since the text they read is right
// today and so shows none of it: a route resolves to its page or its folder's
// index, the root to the home page, a closing period is left off, and an
// anchor is held to a heading of the page.
func TestRequireSitePages_Addresses_ResolvedToPagesAndHeadings(t *testing.T) {
	text := "See https://docs.jmrp.io/gitlab-mcp-server/install/docker/#configure-your-client. " +
		"Home: https://docs.jmrp.io/gitlab-mcp-server and https://docs.jmrp.io/gitlab-mcp-server/operations/telemetry/."
	got := siteAddress.FindAllStringSubmatch(text, -1)
	want := []string{"/install/docker/#configure-your-client", "", "/operations/telemetry/"}
	if len(got) != len(want) {
		t.Fatalf("siteAddress found %d addresses, want %d: %q", len(got), len(want), got)
	}
	for i, match := range got {
		if match[1] != want[i] {
			t.Errorf("address %d route = %q, want %q", i, match[1], want[i])
		}
	}
	requireSitePages(t, text)

	if !pageHasHeading("# Title\n\n## Configure your client\n", "configure-your-client") {
		t.Error("a heading's Starlight anchor was not recognized")
	}
	if pageHasHeading("Configure your client\n#nospace\n", "configure-your-client") {
		t.Error("a line that is not a heading was read as one")
	}
}

// TestPrintHelp_OpenCodeExample_UsesOpenCodesOwnKeys pins the OpenCode example
// to the configuration OpenCode reads: servers under mcp in opencode.json,
// each with a type, the command as an array and its variables under
// environment. The example used to write an mcpServers block, which OpenCode
// ignores, so a reader who copied it configured nothing.
func TestPrintHelp_OpenCodeExample_UsesOpenCodesOwnKeys(t *testing.T) {
	stdout := captureStdout(t)
	printHelp()
	help := stdout()

	_, rest, found := strings.Cut(help, "OpenCode (opencode.json):\n")
	if !found {
		t.Fatal("the help has no OpenCode example headed by its file name")
	}
	example, _, _ := strings.Cut(rest, "\n\n")
	if strings.Contains(example, "mcpServers") {
		t.Errorf("the OpenCode example uses mcpServers, which OpenCode does not read:\n%s", example)
	}
	for _, want := range []string{
		`"mcp": {`,
		`"type": "local"`,
		`"command": ["/usr/local/bin/gitlab-mcp-server"]`,
		`"environment": {`,
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(example, want) {
				t.Errorf("the OpenCode example lacks %s:\n%s", want, example)
			}
		})
	}
}

// TestPrintHelp_NoPanic verifies that printHelp can be called without panicking.
//
// This one had no reader at all, only a write end nothing ever emptied, which
// is the shape from [captureStdout]'s comment at its most direct: discarding
// output still means writing it. The capture is what makes the discard work.
func TestPrintHelp_NoPanic(t *testing.T) {
	captureStdout(t)

	// Should not panic.
	printHelp()
}

// TestStaticConfigurationExamplesPreferToolSurface verifies static setup
// examples do not reintroduce META_TOOLS, which v3 removed.
func TestStaticConfigurationExamplesPreferToolSurface(t *testing.T) {
	repoRoot := filepath.Clean("../..")
	files := []string{"mcp.json", "docker-compose.yml", "server.json"}
	for _, name := range files {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(repoRoot, name))
			if err != nil {
				t.Fatalf("reading %s: %v", name, err)
			}
			content := string(data)
			if strings.Contains(content, "META_TOOLS") {
				t.Fatalf("%s still recommends deprecated META_TOOLS", name)
			}
			if !strings.Contains(content, "TOOL_SURFACE") {
				t.Fatalf("%s does not mention TOOL_SURFACE", name)
			}
		})
	}
}

// TestMain_HelpParsesTierFlag verifies the CLI registers and visits the
// --tier flag before returning through the help path.
func TestMain_HelpParsesTierFlag(t *testing.T) {
	oldArgs := os.Args
	oldCommandLine := flag.CommandLine

	os.Args = []string{"gitlab-mcp-server", "-h", "-tier", "ultimate"}
	flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ContinueOnError)
	flag.CommandLine.SetOutput(io.Discard)
	t.Cleanup(func() {
		os.Args = oldArgs
		flag.CommandLine = oldCommandLine
	})
	stdout := captureStdout(t)

	main()

	if out := stdout(); !strings.Contains(out, "gitlab-mcp-server") {
		t.Fatalf("help output missing project name: %s", out)
	}
}

// TestProjectMetadata_Constants verifies that project metadata constants
// are set to the expected values.
func TestProjectMetadata_Constants(t *testing.T) {
	if projectAuthor != "José M. Requena Plens" {
		t.Errorf("projectAuthor = %q, want %q", projectAuthor, "José M. Requena Plens")
	}
	if projectDepartment != "" {
		t.Errorf("projectDepartment = %q, want empty", projectDepartment)
	}
	if projectRepository == "" {
		t.Error("projectRepository should not be empty")
	}
	// The site answers its bare root with a 301 to the address with a
	// trailing slash, so the advertised website is that final address.
	if !strings.HasSuffix(projectWebsite, "/") {
		t.Errorf("projectWebsite = %q, want the site root with its trailing slash", projectWebsite)
	}
}

// TestResolveBuildVersion_Fallbacks verifies that an unstamped binary recovers
// its identity from the embedded module build info, and that -ldflags values
// always win. Release binaries are stamped from the VERSION file, so a build
// info value must never override one.
func TestResolveBuildVersion_Fallbacks(t *testing.T) {
	buildInfo := func(mainVersion, revision string) func() (*debug.BuildInfo, bool) {
		return func() (*debug.BuildInfo, bool) {
			info := &debug.BuildInfo{}
			info.Main.Version = mainVersion
			if revision != "" {
				info.Settings = []debug.BuildSetting{{Key: "vcs.revision", Value: revision}}
			}
			return info, true
		}
	}

	tests := []struct {
		name        string
		version     string
		commit      string
		readInfo    func() (*debug.BuildInfo, bool)
		wantVersion string
		wantCommit  string
	}{
		{
			name:        "go install records the module version",
			version:     "dev",
			commit:      "none",
			readInfo:    buildInfo("v2.6.6", "cafe1234"),
			wantVersion: "2.6.6",
			wantCommit:  "cafe1234",
		},
		{
			name:        "ldflags values are never overridden",
			version:     "2.6.6",
			commit:      "abc1234",
			readInfo:    buildInfo("v9.9.9", "deadbeef"),
			wantVersion: "2.6.6",
			wantCommit:  "abc1234",
		},
		{
			name:        "a working-tree build reports no module version",
			version:     "dev",
			commit:      "none",
			readInfo:    buildInfo("(devel)", "beef5678"),
			wantVersion: "dev",
			wantCommit:  "beef5678",
		},
		{
			name:        "build info without a revision leaves the commit alone",
			version:     "dev",
			commit:      "none",
			readInfo:    buildInfo("v2.6.6", ""),
			wantVersion: "2.6.6",
			wantCommit:  "none",
		},
		{
			name:        "unavailable build info changes nothing",
			version:     "dev",
			commit:      "none",
			readInfo:    func() (*debug.BuildInfo, bool) { return nil, false },
			wantVersion: "dev",
			wantCommit:  "none",
		},
		{
			name:        "nil build info with ok=true changes nothing",
			version:     "dev",
			commit:      "none",
			readInfo:    func() (*debug.BuildInfo, bool) { return nil, true },
			wantVersion: "dev",
			wantCommit:  "none",
		},
		{
			// A VCS build records several settings, and the revision is
			// rarely the first: the commit is the revision's value, never
			// whichever setting happens to carry one.
			name:    "the revision is read from among the other VCS settings",
			version: "dev",
			commit:  "none",
			readInfo: func() (*debug.BuildInfo, bool) {
				info := &debug.BuildInfo{}
				info.Settings = []debug.BuildSetting{
					{Key: "vcs", Value: "git"},
					{Key: "vcs.time", Value: "2026-09-27T01:00:00Z"},
					{Key: "vcs.revision", Value: "c0ffee42"},
					{Key: "vcs.modified", Value: "true"},
				}
				return info, true
			},
			wantVersion: "dev",
			wantCommit:  "c0ffee42",
		},
		{
			name:    "an empty revision is not a commit",
			version: "dev",
			commit:  "none",
			readInfo: func() (*debug.BuildInfo, bool) {
				info := &debug.BuildInfo{}
				info.Settings = []debug.BuildSetting{{Key: "vcs.revision", Value: ""}}
				return info, true
			},
			wantVersion: "dev",
			wantCommit:  "none",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotVersion, gotCommit := resolveBuildVersion(tt.version, tt.commit, tt.readInfo)
			if gotVersion != tt.wantVersion {
				t.Errorf("version = %q, want %q", gotVersion, tt.wantVersion)
			}
			if gotCommit != tt.wantCommit {
				t.Errorf("commit = %q, want %q", gotCommit, tt.wantCommit)
			}
		})
	}
}

// TestCreateServer_MetaToolsEnabled verifies that createServer registers
// meta-tools on the meta surface and returns an operational MCP server.
func TestCreateServer_MetaToolsEnabled(t *testing.T) {
	serverInfo := initializeTestServer(t, &config.ServerConfig{ToolSurface: config.ToolSurfaceMeta})
	if name := serverInfo["name"]; name != serverName {
		t.Errorf("serverInfo.name = %q, want %q", name, serverName)
	}
}

// TestCreateServer_TheHandshakeCarriesEachIdentityFieldInItsPlace covers the
// Implementation a client renders in place of the identifier. The title, the
// description, the website and the version are all strings, and a client or a
// registry shows each where it belongs, so every one is compared with its own
// constant.
func TestCreateServer_TheHandshakeCarriesEachIdentityFieldInItsPlace(t *testing.T) {
	session := newInMemorySession(t, mustCreateServer(t, newMockGitLabClient(t), &config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic}))
	info := session.InitializeResult().ServerInfo

	for _, field := range []struct{ name, got, want string }{
		{"name", info.Name, serverName},
		{"title", info.Title, serverDisplayTitle},
		{"description", info.Description, projectDescription},
		{"websiteUrl", info.WebsiteURL, projectWebsite},
		{"version", info.Version, version},
	} {
		t.Run(field.name, func(t *testing.T) {
			if field.got != field.want {
				t.Errorf("serverInfo.%s = %q, want %q", field.name, field.got, field.want)
			}
		})
	}
}

// TestCreateServer_InstructionsFollowTheStatelessAndReadOnlySettings covers
// the two switches the server shell hands the instructions builder side by
// side: whether the HTTP transport is stateless and whether the surface is
// read-only. Each case turns exactly one of them on, so the instructions a
// client receives are that setting's and not its neighbor's.
//
// A surface is read-only for the instructions in two ways: the operator's
// switch, and a token carrying read_api and not api, whose surface has lost
// every call the write sections teach (ADR-0026). The third case holds the
// second reading, which a configuration with only the operator's switch could
// not tell apart from either operand alone.
func TestCreateServer_InstructionsFollowTheStatelessAndReadOnlySettings(t *testing.T) {
	for _, tc := range []struct {
		name                             string
		stateless, readOnly, readAPIOnly bool
	}{
		{name: "stateless", stateless: true},
		{name: "read-only", readOnly: true},
		{name: "read_api token", readAPIOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			readOnly := tc.readOnly || tc.readAPIOnly
			want := buildInstructions(config.ToolSurfaceDynamic, config.CapabilitySurfaceFull, mcpotel.TransportTCP, tc.stateless, readOnly)
			if buildInstructions(config.ToolSurfaceDynamic, config.CapabilitySurfaceFull, mcpotel.TransportTCP, readOnly, tc.stateless) == want {
				t.Fatal("both readings of the two settings build the same instructions, so this case cannot tell them apart")
			}
			server, err := createServer(t.Context(), newMockGitLabClient(t), &config.ServerConfig{
				ToolSurface:       config.ToolSurfaceDynamic,
				CapabilitySurface: config.CapabilitySurfaceFull,
				Stateless:         tc.stateless,
				ReadOnly:          tc.readOnly,
				ReadAPIOnly:       tc.readAPIOnly,
			}, withTransport(mcpotel.TransportTCP))
			if err != nil {
				t.Fatalf("createServer() error: %v", err)
			}

			if got := newInMemorySession(t, server).InitializeResult().Instructions; got != want {
				t.Errorf("instructions = %q, want %q", got, want)
			}
		})
	}
}

// TestCreateServer_Individual_EachTierKeepsItsOwnInputSchemas covers the key
// the individual surface caches its compiled schemas under. Schemas are pruned
// by tier and the cache is shared by every server in the process, so two
// tiers filed under one key would hand a Premium server the Free schema of
// the same tool, one that refuses the Premium fields a caller sends. The
// issue weight is one such field: offered at Premium, pruned at Free.
func TestCreateServer_Individual_EachTierKeepsItsOwnInputSchemas(t *testing.T) {
	const tool, field = "gitlab_issue_create", "weight"
	for _, tc := range []struct {
		tier      edition.Tier
		wantField bool
	}{
		{tier: edition.Free, wantField: false},
		{tier: edition.Premium, wantField: true},
	} {
		t.Run(tc.tier.String(), func(t *testing.T) {
			server := mustCreateServer(t, newMockGitLabClient(t), &config.ServerConfig{
				ToolSurface:  config.ToolSurfaceIndividual,
				Tier:         tc.tier,
				TierExplicit: true,
			})
			listed, err := newInMemorySession(t, server).ListTools(t.Context(), nil)
			if err != nil {
				t.Fatalf("ListTools: %v", err)
			}
			index := slices.IndexFunc(listed.Tools, func(candidate *mcp.Tool) bool { return candidate.Name == tool })
			if index < 0 {
				t.Fatalf("%s is not registered on the individual surface", tool)
			}
			schema, _ := listed.Tools[index].InputSchema.(map[string]any)
			properties, _ := schema["properties"].(map[string]any)
			if _, present := properties[field]; present != tc.wantField {
				t.Errorf("%s input schema offers %q = %t at %s, want %t", tool, field, present, tc.tier, tc.wantField)
			}
		})
	}
}

// TestCreateServer_SpansNameTheSurfaceAndTheTransportApart covers the two
// constant attributes every MCP span carries: which tool surface served the
// call and which transport it came over. Both are short strings set side by
// side, so the test serves the meta surface over a pipe, where neither value
// could be mistaken for the other. A listing's span also names the protocol
// revision the session negotiated, which the server admits by handing the
// middleware the revisions it supports.
func TestCreateServer_SpansNameTheSurfaceAndTheTransportApart(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		otel.SetTracerProvider(previous)
		_ = provider.Shutdown(context.Background())
	})

	server, err := createServer(t.Context(), newMockGitLabClient(t), &config.ServerConfig{ToolSurface: config.ToolSurfaceMeta},
		withTransport(mcpotel.TransportPipe))
	if err != nil {
		t.Fatalf("createServer: %v", err)
	}
	session := newInMemorySession(t, server)
	if _, listErr := session.ListTools(t.Context(), nil); listErr != nil {
		t.Fatalf("ListTools: %v", listErr)
	}

	checked, listings := 0, 0
	for _, span := range recorder.Ended() {
		attrs := map[attribute.Key]string{}
		for _, kv := range span.Attributes() {
			attrs[kv.Key] = kv.Value.String()
		}
		surface, ok := attrs[mcpotel.AttrToolSurface]
		if !ok {
			continue
		}
		checked++
		if surface != config.ToolSurfaceMeta || attrs[mcpotel.AttrNetworkTransport] != mcpotel.TransportPipe {
			t.Errorf("span %q: surface %q, transport %q; want %q over %q",
				span.Name(), surface, attrs[mcpotel.AttrNetworkTransport], config.ToolSurfaceMeta, mcpotel.TransportPipe)
		}
		// The negotiated revision is recorded only when it is one this build
		// admits, which is the list the server hands the middleware; a server
		// that handed it none would record the revision on no span at all.
		if strings.HasPrefix(span.Name(), "tools/list") {
			listings++
			if got, want := attrs[mcpotel.AttrMCPProtocolVersion], session.InitializeResult().ProtocolVersion; got != want {
				t.Errorf("span %q: protocol version %q, want the negotiated %q", span.Name(), got, want)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no span carried the tool surface; the telemetry middleware recorded nothing")
	}
	if listings == 0 {
		t.Error("no tools/list span was recorded")
	}
}

// TestCreateServer_MetaParameterSchema_IsAppliedOnlyWhereMetaToolsAreBuilt
// covers which surfaces set the meta-tool input-schema mode. It is process
// state the meta dispatchers read as they register, so a meta server has to
// set it to its own configuration first, and an individual server, which
// registers no dispatcher, must leave whatever another server set alone.
func TestCreateServer_MetaParameterSchema_IsAppliedOnlyWhereMetaToolsAreBuilt(t *testing.T) {
	cases := []struct {
		name    string
		surface string
		before  string
		want    string
	}{
		{name: "meta sets its mode", surface: config.ToolSurfaceMeta, before: config.MetaParamSchemaOpaque, want: config.MetaParamSchemaFull},
		{name: "individual leaves it", surface: config.ToolSurfaceIndividual, before: config.MetaParamSchemaCompact, want: config.MetaParamSchemaCompact},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(tools.SetMetaParamSchemaScoped(tc.before))

			mustCreateServer(t, newMockGitLabClient(t), &config.ServerConfig{
				ToolSurface:     tc.surface,
				MetaParamSchema: config.MetaParamSchemaFull,
			})

			if got := tools.MetaParamSchema(); got != tc.want {
				t.Errorf("meta parameter schema after a %s server = %q, want %q", tc.surface, got, tc.want)
			}
		})
	}
}

// TestRegister_AnExcludedResource_CannotBeSubscribedTo covers the handler index
// registration publishes to the subscription runtime. Until it does, the
// watchers read through an index seeded with every resource, so an operator
// who removed pipeline.get with --exclude-tools would still find the pipeline
// watchable, and polled on a schedule, by any client that knows the URI. The
// served case beside it proves the backend answers that URI, so the refusal
// is the exclusion's and not the fixture's.
//
// It subscribes through the credential's own manager rather than through a
// client, as the tests in subscriptions_test.go do: on the protocol the SDK
// negotiates a client's Subscribe never waits for the answer, so a refusal
// would be invisible there.
func TestRegister_AnExcludedResource_CannotBeSubscribedTo(t *testing.T) {
	cases := []struct {
		name        string
		exclude     []string
		wantRefused bool
	}{
		{name: "served"},
		{name: "excluded", exclude: []string{"pipeline.get"}, wantRefused: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			backend, gitlab := newPipelineBackend(t, "running")
			client := subscriptionGitLabClient(t, gitlab.URL)
			shell, err := newServerShell(t.Context(), client, &config.ServerConfig{
				ToolSurface:       config.ToolSurfaceDynamic,
				CapabilitySurface: config.CapabilitySurfaceFull,
				GitLabURL:         gitlab.URL,
				ExcludeTools:      tc.exclude,
			})
			if err != nil {
				t.Fatalf("newServerShell: %v", err)
			}
			if regErr := shell.register(t.Context()); regErr != nil {
				t.Fatalf("register: %v", regErr)
			}
			manager := shell.state.subs.manager
			t.Cleanup(manager.Close)

			subErr := manager.Subscribe(t.Context(), testSession, "gitlab://project/42/pipeline/99")

			if refused := subErr != nil; refused != tc.wantRefused {
				t.Errorf("subscribe refused = %t (%v), want %t", refused, subErr, tc.wantRefused)
			}
			if polled := backend.hits.Load() > 0; polled == tc.wantRefused {
				t.Errorf("GitLab read the pipeline = %t, want %t", polled, !tc.wantRefused)
			}
		})
	}
}

// TestCreateServer_TheToolManifestAdvertisesSubscriptionsOnlyWhereServed covers
// the subscriptions block of gitlab://tools, the one resource both capability
// surfaces serve and so the one place a client can learn the watchable set.
// The full surface publishes the enforcement whitelist itself; the minimal
// surface serves no subscribable resource and must not claim any.
func TestCreateServer_TheToolManifestAdvertisesSubscriptionsOnlyWhereServed(t *testing.T) {
	cases := []struct {
		name    string
		surface string
		want    []string
	}{
		{name: "full", surface: config.CapabilitySurfaceFull, want: subscriptions.Templates()},
		{name: "minimal", surface: config.CapabilitySurfaceMinimal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := mustCreateServer(t, newMockGitLabClient(t), &config.ServerConfig{
				ToolSurface:       config.ToolSurfaceDynamic,
				CapabilitySurface: tc.surface,
			})
			session := newInMemorySession(t, server)
			result, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "gitlab://tools"})
			if err != nil || len(result.Contents) == 0 {
				t.Fatalf("read gitlab://tools: %v", err)
			}
			var manifest resources.ToolSurfaceManifest
			if decodeErr := json.Unmarshal([]byte(result.Contents[0].Text), &manifest); decodeErr != nil {
				t.Fatalf("decode gitlab://tools: %v", decodeErr)
			}

			var got []string
			if manifest.Subscriptions != nil {
				got = manifest.Subscriptions.SubscribableURITemplates
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("subscribable templates = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestCreateServer_MetaManifest_NamesOnlyRegisteredTools holds the property
// the meta route filter in register used to be the guard for: the
// gitlab://tools manifest of a narrowed meta server names no tool the server
// does not register, so a model reading it is never sent to a dispatcher that
// is not there. Read-only, an exclusion by group name and the Free tier each
// remove dispatchers, and all three are applied to the catalog before
// registration, which is why that filter found nothing and was removed; this
// is what fails if a future pass removes one after registration instead.
func TestCreateServer_MetaManifest_NamesOnlyRegisteredTools(t *testing.T) {
	server := mustCreateServer(t, newMockGitLabClient(t), &config.ServerConfig{
		ToolSurface:  config.ToolSurfaceMeta,
		Tier:         edition.Free,
		ReadOnly:     true,
		ExcludeTools: []string{"gitlab_issue"},
	})
	session := newInMemorySession(t, server)
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	registered := make(map[string]bool, len(listed.Tools))
	for _, tool := range listed.Tools {
		registered[tool.Name] = true
	}
	result, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "gitlab://tools"})
	if err != nil || len(result.Contents) == 0 {
		t.Fatalf("read gitlab://tools: %v", err)
	}
	var manifest resources.ToolSurfaceManifest
	if decodeErr := json.Unmarshal([]byte(result.Contents[0].Text), &manifest); decodeErr != nil {
		t.Fatalf("decode gitlab://tools: %v", decodeErr)
	}

	if registered["gitlab_issue"] || len(manifest.Entries) == 0 {
		t.Fatalf("the fixture is not narrowed as intended: gitlab_issue registered = %t, %d entries",
			registered["gitlab_issue"], len(manifest.Entries))
	}
	for _, entry := range manifest.Entries {
		if !registered[entry.Tool] {
			t.Errorf("manifest entry %s names tool %q, which this server does not register", entry.ID, entry.Tool)
		}
	}
}

// TestCreateServer_AnnouncesTheRateLimitOnlyWhenItIsOn covers the startup line
// an operator reads to learn whether calls are limited. A rate of zero means
// no limit, which is the stdio default, and announcing "rate limit enabled"
// there would describe a deployment that is not running.
func TestCreateServer_AnnouncesTheRateLimitOnlyWhenItIsOn(t *testing.T) {
	cases := []struct {
		name string
		rps  float64
		want bool
	}{
		{name: "no rate", rps: 0},
		{name: "a rate", rps: 2.5, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logged := captureLogMessages(t)

			mustCreateServer(t, newMockGitLabClient(t), &config.ServerConfig{
				ToolSurface:    config.ToolSurfaceDynamic,
				RateLimitRPS:   tc.rps,
				RateLimitBurst: 5,
			})

			if got := logged("rate limit enabled"); got != tc.want {
				t.Errorf("rate limit announced = %t, want %t", got, tc.want)
			}
		})
	}
}

// TestCreateServer_DynamicToolSurface verifies that the default low-token
// dynamic surface exposes find and execute plus surface-aware catalog resources.
func TestCreateServer_DynamicToolSurface(t *testing.T) {
	client := newMockGitLabClient(t)
	server := mustCreateServer(t, client, &config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic})
	session := newInMemorySession(t, server)

	toolsResult, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	wantTools := map[string]bool{
		"gitlab_find_action":    false,
		"gitlab_execute_action": false,
	}
	for _, tool := range toolsResult.Tools {
		if _, ok := wantTools[tool.Name]; !ok {
			t.Fatalf("unexpected dynamic tool %q", tool.Name)
		}
		wantTools[tool.Name] = true
	}
	for name, found := range wantTools {
		t.Run(name, func(t *testing.T) {
			if !found {
				t.Fatalf("dynamic tool %q was not registered", name)
			}
		})
	}

	_, err = session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "gitlab://tools/project.get"})
	if err != nil {
		t.Fatalf("dynamic surface should expose tool manifest detail resources: %v", err)
	}
}

// TestCreateServer_DynamicSurface_ReportsWhatTheExclusionRemoved verifies that
// a working exclusion says so at startup.
//
// The dynamic surface registers two tools, neither of which is ever an
// exclusion target, so the only line an operator saw counted registered names
// and read "excluded=0" beside an exclusion that had just removed an action
// from the catalog. That is the same line a typo produces, which makes the
// startup log useless for the one question it is read for.
func TestCreateServer_DynamicSurface_ReportsWhatTheExclusionRemoved(t *testing.T) {
	var logged bytes.Buffer
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, nil)))

	client := newMockGitLabClient(t)
	// The catalog is shared per configuration and the exclusion is logged when
	// the catalog is built, so a second build of this exact key in one test
	// binary is a cache hit that logs nothing. A pattern no tool matches, unique
	// to this run, keeps the key fresh without changing what the exclusion
	// removes.
	fresh := fmt.Sprintf("zz_never_registered_%d", time.Now().UnixNano())
	mustCreateServer(t, client, &config.ServerConfig{
		ToolSurface:  config.ToolSurfaceDynamic,
		ExcludeTools: []string{"gitlab_issue_delete", fresh},
	})

	if !strings.Contains(logged.String(), `"msg":"excluded catalog actions by configuration","excluded":1`) {
		t.Errorf("the startup log does not report the catalog action the exclusion removed: %s", logged.String())
	}
}

// TestCreateServer_IndividualSurface_ExcludesByEveryNameAnOperatorMayUse
// verifies that EXCLUDE_TOOLS means the same thing here as on the dynamic and
// meta surfaces.
//
// Exclusion used to run against the registered tool names alone, and on this
// surface those are the per-action names declared in the ActionSpec, so the two
// other spellings an operator legitimately uses, the meta group name (which is
// what the documented example carries) and the canonical action ID, removed
// nothing and reported nothing. A configuration reused across surfaces was
// therefore half applied on one of them, with no warning either way.
func TestCreateServer_IndividualSurface_ExcludesByEveryNameAnOperatorMayUse(t *testing.T) {
	const (
		excluded = "gitlab_issue_delete"
		control  = "gitlab_issue_list"
	)
	for _, tc := range []struct {
		name    string
		exclude []string
	}{
		{name: "the meta group name", exclude: []string{"gitlab_issue"}},
		{name: "the canonical action ID", exclude: []string{"issue.delete"}},
		{name: "the individual tool name", exclude: []string{excluded}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newMockGitLabClient(t)
			server := mustCreateServer(t, client, &config.ServerConfig{
				ToolSurface:  config.ToolSurfaceIndividual,
				ExcludeTools: tc.exclude,
			})
			session := newInMemorySession(t, server)

			listed, err := session.ListTools(t.Context(), nil)
			if err != nil {
				t.Fatalf("ListTools() error = %v", err)
			}
			var sawExcluded, sawControl bool
			for _, tool := range listed.Tools {
				switch tool.Name {
				case excluded:
					sawExcluded = true
				case control:
					sawControl = true
				}
			}
			if sawExcluded {
				t.Errorf("%q is still registered after excluding %v", excluded, tc.exclude)
			}
			// A group-name exclusion removes the whole group, so the control
			// only has to survive the two narrower spellings.
			if !sawControl && tc.exclude[0] != "gitlab_issue" {
				t.Errorf("%q disappeared as well; the exclusion removed more than it was given", control)
			}
		})
	}
}

// TestCreateServer_StandaloneUtilities_ExcludedByEveryNameOnEverySurface
// verifies, through the whole registration the binary makes, that the three
// spellings an operator may write for a guided flow remove it on each of the
// three surfaces, and that the narrow ones remove nothing else.
//
// The standalone utilities are the part of each surface the catalog does not
// hold, so the catalog's exclusion never reached them and each surface kept a
// rule of its own (issue 911). The meta and individual surfaces removed a
// flow by its registered name alone, so the group name and the canonical ID
// left it listed; the dynamic surface honored the tool and the group name and
// not the canonical ID, so interactive.issue_create stayed executable through
// gitlab_execute_action. On meta and individual a flow that is gone is absent
// from tools/list; on dynamic it is an unknown action, since an exclusion is
// deliberately not reported back as withheld.
func TestCreateServer_StandaloneUtilities_ExcludedByEveryNameOnEverySurface(t *testing.T) {
	spellings := []struct {
		name    string
		exclude string
		// removesSibling is true for the group name, which takes every
		// guided flow with it, interactive.mr_create among them.
		removesSibling bool
	}{
		{name: "the tool name", exclude: "gitlab_interactive_issue_create"},
		{name: "the canonical action ID", exclude: "interactive.issue_create"},
		{name: "the group name", exclude: "gitlab_interactive", removesSibling: true},
	}
	for _, surface := range []string{config.ToolSurfaceDynamic, config.ToolSurfaceMeta, config.ToolSurfaceIndividual} {
		t.Run(surface, func(t *testing.T) {
			for _, spelling := range spellings {
				t.Run(spelling.name, func(t *testing.T) {
					cfg := &config.ServerConfig{ToolSurface: surface, ExcludeTools: []string{spelling.exclude}}
					served := standaloneServed(t, cfg)
					if served["interactive.issue_create"] {
						t.Errorf("%s still serves interactive.issue_create after excluding %q", surface, spelling.exclude)
					}
					if served["interactive.mr_create"] == spelling.removesSibling {
						t.Errorf("%s serves interactive.mr_create = %t after excluding %q, want %t",
							surface, served["interactive.mr_create"], spelling.exclude, !spelling.removesSibling)
					}
					if !served["discover_project.resolve"] {
						t.Errorf("%s dropped discover_project.resolve after excluding %q, which does not name it", surface, spelling.exclude)
					}
				})
			}
		})
	}
}

// standaloneServed reports, for three standalone actions, whether a server
// built for cfg serves each: by tools/list on the meta and individual
// surfaces, which register each utility as a tool of its own, and by what
// gitlab_execute_action answers on the dynamic one, which registers none.
func standaloneServed(t *testing.T, cfg *config.ServerConfig) map[string]bool {
	t.Helper()
	tools := map[string]string{
		"interactive.issue_create": "gitlab_interactive_issue_create",
		"interactive.mr_create":    "gitlab_interactive_mr_create",
		"discover_project.resolve": "gitlab_discover_project",
	}
	served := make(map[string]bool, len(tools))
	if cfg.ToolSurface == config.ToolSurfaceDynamic {
		session := modeTestSession(t, cfg)
		for id := range tools {
			answer := callModeTool(t, session, "gitlab_execute_action", map[string]any{"action": id, "params": map[string]any{}})
			served[id] = !strings.Contains(strings.ToLower(answer), "unknown action")
		}
		return served
	}
	listed, err := listRegisteredTools(mustCreateServer(t, newMockGitLabClient(t), cfg), "standalone-exclusion")
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	for id, tool := range tools {
		served[id] = slices.ContainsFunc(listed, func(registered *mcp.Tool) bool { return registered.Name == tool })
	}
	return served
}

// TestServerShellRegister_StandaloneToolCalls_AreNamedOnMetaAndIndividual
// holds the shipped registration to the identifier telemetry reads.
//
// On these two surfaces the standalone tools are registered beside a catalog
// that carries none of them, so the identifier built from that catalog alone
// named no action for a call to one, and a span on meta or individual could
// not say that gitlab_discover_project or a guided flow had run while the same
// call on the dynamic surface said so. The identifier is read through the
// shell, which is the wrapper the middleware holds, so a registration that
// wired the catalog-only resolver would fail here.
func TestServerShellRegister_StandaloneToolCalls_AreNamedOnMetaAndIndividual(t *testing.T) {
	client := newMockGitLabClient(t)
	want := map[string]string{
		"gitlab_interactive_issue_create": "interactive.issue_create",
		"gitlab_discover_project":         "discover_project.resolve",
	}

	for _, surface := range []string{config.ToolSurfaceMeta, config.ToolSurfaceIndividual} {
		t.Run(surface, func(t *testing.T) {
			shell, err := newServerShell(t.Context(), client, &config.ServerConfig{ToolSurface: surface})
			if err != nil {
				t.Fatalf("newServerShell: %v", err)
			}
			if registerErr := shell.register(t.Context()); registerErr != nil {
				t.Fatalf("register: %v", registerErr)
			}
			for tool, action := range want {
				t.Run(tool, func(t *testing.T) {
					identity, ok := shell.identifier.Identify(tool, json.RawMessage(`{}`))
					if !ok || identity.ActionID != action {
						t.Errorf("Identify(%q) on %s = %+v, %t; want %s", tool, surface, identity, ok, action)
					}
				})
			}
		})
	}
}

// TestCreateServer_MetaToolSurfaceIncludesStandaloneUtilities verifies the
// catalog-backed meta surface keeps standalone helper tools available.
func TestCreateServer_MetaToolSurfaceIncludesStandaloneUtilities(t *testing.T) {
	client := newMockGitLabClient(t)
	server := mustCreateServer(t, client, &config.ServerConfig{ToolSurface: config.ToolSurfaceMeta})
	session := newInMemorySession(t, server)

	toolsResult, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	wantTools := map[string]bool{
		"gitlab_discover_project":           false,
		"gitlab_interactive_issue_create":   false,
		"gitlab_interactive_mr_create":      false,
		"gitlab_interactive_project_create": false,
		"gitlab_interactive_release_create": false,
	}
	for _, tool := range toolsResult.Tools {
		if _, ok := wantTools[tool.Name]; ok {
			wantTools[tool.Name] = true
		}
		if tool.Name == "gitlab_interactive_project_create" {
			schema, ok := tool.InputSchema.(map[string]any)
			if !ok {
				t.Fatalf("gitlab_interactive_project_create input schema = %T, want map[string]any", tool.InputSchema)
			}
			properties, ok := schema["properties"].(map[string]any)
			if !ok || properties == nil {
				t.Fatalf("gitlab_interactive_project_create properties = %T, want map[string]any in %#v", schema["properties"], schema)
			}
			if len(properties) != 0 {
				t.Fatalf("gitlab_interactive_project_create properties = %#v, want empty map", properties)
			}
			if v, boolOK := schema["additionalProperties"].(bool); !boolOK || v {
				t.Fatalf("gitlab_interactive_project_create additionalProperties = %v, want false", schema["additionalProperties"])
			}
		}
	}
	for name, found := range wantTools {
		t.Run(name, func(t *testing.T) {
			if !found {
				t.Fatalf("meta standalone tool %q was not registered", name)
			}
		})
	}
}

// TestCreateServer_ServedInputSchemas_CarryNoRootCombinator verifies that no
// tool the server lists, on any surface, tier or meta parameter-schema mode,
// on a self-managed instance and on GitLab.com, and with safe mode wrapping
// the individual tools, carries a combinator or a conditional at the root of
// its input schema.
//
// The Anthropic Messages API refuses a tool whose input_schema has oneOf,
// allOf or anyOf at the top level and fails the whole request with it, so
// every request carrying one such tool failed, from a client passing its
// schemas to that API as they are. The individual surface served the root
// anyOf and oneOf of seventeen actions' overrides, and the meta surface's
// compact and full modes held each action's params under a root allOf of
// if/then conditionals, the Orbit tool's GitLab.com actions among them.
// This lists what a client receives, through the chain the binary installs,
// so any later tool that brings one back fails here whichever registration
// it came through. A compact or full listing is also held to the $defs those
// modes serve, and a GitLab.com meta listing to the Orbit tool, so a case
// cannot pass on a listing made in another mode or for the other instance
// class.
func TestCreateServer_ServedInputSchemas_CarryNoRootCombinator(t *testing.T) {
	forEachServedListing(t, assertServedInputSchemas)
}

// TestCreateServer_ServedInputSchemas_CarryOnlyStringEnums verifies that no
// tool the server lists, over the same surfaces, tiers, modes and instance
// classes as the root-combinator case, serves an enum anywhere in its input
// schema that is not a list of non-empty strings.
//
// Gemini's function declarations take a schema mapped onto their own
// OpenAPI-style parameters, whose enum holds strings only, and refuse the
// whole request for an enum of integers ("only allowed for STRING type") or
// an empty string in one ("cannot be empty"), so a client making that mapping
// could make no call while one tool it listed carried such an enum. The
// individual snapshot carried 56 of them on 42 tools, the meta full
// definitions the same and the compact ones 38 (issue 1508).
//
// The values move into the description of the subschema that carried the
// enum, which is held here where that description did not already name them,
// so only the move can make it: the items of a broadcast message's
// target_access_levels on the individual surface, which carry no description
// of their own, and a project access token's access_level in the meta
// compact definitions, which serve no description from the input type. A
// listing in which the witness tool is missing fails, rather than passing
// with nothing checked.
func TestCreateServer_ServedInputSchemas_CarryOnlyStringEnums(t *testing.T) {
	type witness struct {
		tool, want string
		path       []string
	}
	forEachServedListing(t, func(t *testing.T, cfg *config.ServerConfig, dotcom bool, listed []*mcp.Tool) {
		t.Helper()
		var want *witness
		switch {
		case dotcom:
		case cfg.ToolSurface == config.ToolSurfaceIndividual:
			want = &witness{tool: "gitlab_create_broadcast_message", want: "One of: 10, 15, 20, 30, 40, 50.", path: []string{"properties", "target_access_levels", "items"}}
		case cfg.ToolSurface == config.ToolSurfaceMeta && cfg.MetaParamSchema == config.MetaParamSchemaCompact:
			want = &witness{tool: "gitlab_access", want: "One of: 10, 15, 20, 25, 30, 40, 50.", path: []string{"$defs", "token_project_create", "properties", "access_level"}}
		}
		seen := false
		for _, tool := range listed {
			if found := toolutil.UnservableEnums(tool.InputSchema); len(found) > 0 {
				t.Errorf("%s serves an enum that is not a list of non-empty strings at %v", tool.Name, found)
			}
			if want == nil || tool.Name != want.tool {
				continue
			}
			seen = true
			node, _ := tool.InputSchema.(map[string]any)
			for _, key := range want.path {
				node, _ = node[key].(map[string]any)
			}
			if description, _ := node["description"].(string); description != want.want {
				t.Errorf("%s %s description = %q, want %q", want.tool, strings.Join(want.path, "/"), description, want.want)
			}
		}
		if want != nil && !seen {
			t.Errorf("%s was not listed, so the values its enum states were not looked for", want.tool)
		}
	})
}

// TestCreateServer_ClosedInputs_ServeTheirValuesOnEverySurface verifies that
// the values GitLab closes a parameter to reach a client through the schema
// each surface serves: the tool's own on the individual surface, the action's
// under $defs in the compact and full modes of the meta surface, and what
// gitlab_find_action answers on the dynamic one. It reads a parameter that
// takes one value and one that takes a list, whose values sit on its elements,
// which the compact mode dropped. The links that say what blocks what are
// Premium, so a Free instance is served the one it has. Where the surface holds
// a call to its schema, a value outside the set is refused there with the set,
// before anything is asked of GitLab: the mock answers every request with a
// 404, so a call that got through would say so instead.
func TestCreateServer_ClosedInputs_ServeTheirValuesOnEverySurface(t *testing.T) {
	client := newMockGitLabClient(t)
	links := []any{"relates_to", "blocks", "is_blocked_by"}
	statuses := []any{
		"created", "waiting_for_resource", "preparing", "waiting_for_callback", "pending", "running",
		"success", "failed", "canceling", "canceled", "skipped", "manual", "scheduled",
	}
	wrongLink := map[string]any{"project_id": "1", "issue_iid": 1, "target_project_id": "2", "target_issue_iid": "3", "link_type": "duplicates"}
	individual := func(tool string) func(*testing.T, *mcp.ClientSession) map[string]any {
		return func(t *testing.T, session *mcp.ClientSession) map[string]any {
			t.Helper()
			return listedInputSchema(t, session, tool)
		}
	}
	defined := func(tool, action string) func(*testing.T, *mcp.ClientSession) map[string]any {
		return func(t *testing.T, session *mcp.ClientSession) map[string]any {
			t.Helper()
			definitions, _ := listedInputSchema(t, session, tool)["$defs"].(map[string]any)
			definition, _ := definitions[action].(map[string]any)
			return definition
		}
	}
	found := func(action string) func(*testing.T, *mcp.ClientSession) map[string]any {
		return func(t *testing.T, session *mcp.ClientSession) map[string]any {
			t.Helper()
			return foundInputSchema(t, session, action)
		}
	}
	metaLink := &mcp.CallToolParams{Name: "gitlab_issue", Arguments: map[string]any{"action": "link_create", "params": wrongLink}}
	for _, tc := range []struct {
		name       string
		cfg        config.ServerConfig
		link, jobs func(*testing.T, *mcp.ClientSession) map[string]any
		wrong      *mcp.CallToolParams
	}{
		{
			name: "individual", cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual},
			link: individual("gitlab_issue_link_create"), jobs: individual("gitlab_job_list"),
			wrong: &mcp.CallToolParams{Name: "gitlab_issue_link_create", Arguments: wrongLink},
		},
		{
			name: "meta compact", cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceMeta, MetaParamSchema: config.MetaParamSchemaCompact},
			link: defined("gitlab_issue", "link_create"), jobs: defined("gitlab_job", "list"), wrong: metaLink,
		},
		{
			name: "meta full", cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceMeta, MetaParamSchema: config.MetaParamSchemaFull},
			link: defined("gitlab_issue", "link_create"), jobs: defined("gitlab_job", "list"), wrong: metaLink,
		},
		{
			name: "dynamic", cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic},
			link: found("issue.link_create"), jobs: found("job.list"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			free := newInMemorySession(t, mustCreateServer(t, client, &tc.cfg))
			if got := servedEnum(tc.link(t, free), "link_type"); !reflect.DeepEqual(got, links[:1]) {
				t.Errorf("link_type is served at Free with %v, want %v", got, links[:1])
			}
			tc.cfg.Tier = edition.Premium
			session := newInMemorySession(t, mustCreateServer(t, client, &tc.cfg))
			if got := servedEnum(tc.link(t, session), "link_type"); !reflect.DeepEqual(got, links) {
				t.Errorf("link_type is served with %v, want %v", got, links)
			}
			if got := servedEnum(tc.jobs(t, session), "scope"); !reflect.DeepEqual(got, statuses) {
				t.Errorf("the elements of scope are served with %v, want %v", got, statuses)
			}
			if tc.wrong == nil {
				return
			}
			result, err := session.CallTool(t.Context(), tc.wrong)
			if refusal := answeredText(result, err); !strings.Contains(refusal, "duplicates does not equal any of") {
				t.Errorf("link_type duplicates was answered %q, want the schema's refusal", refusal)
			}
		})
	}
}

// TestCreateServer_ClosedInputs_LeftBlank_AreLeftOut verifies that an empty
// string, or a null where the parameter reads one, given for an optional
// parameter with a closed set of values is a parameter left out on every
// surface, as it was before the set was published: the handler decodes it to
// the same input, and a client that fills every field of a form sends one. It
// is so for a parameter of an object in a list, and in safe mode as well. The
// mock answers every request with a 404, so a call that reached GitLab says
// so. A required parameter left blank, and a value outside the set, are still
// refused with the values it takes wherever a surface holds a call to its
// schema.
func TestCreateServer_ClosedInputs_LeftBlank_AreLeftOut(t *testing.T) {
	client := newMockGitLabClient(t)
	calls := []struct {
		name, individual, meta, action string
		params                         map[string]any
		refused                        string
	}{
		{
			name: "an empty string", individual: "gitlab_issue_link_create", meta: "gitlab_issue", action: "link_create",
			params: map[string]any{"project_id": "1", "issue_iid": 1, "target_project_id": "2", "target_issue_iid": "3", "link_type": ""},
		},
		{
			name: "an empty string in a list's object", individual: "gitlab_release_create", meta: "gitlab_release", action: "create",
			params: map[string]any{"project_id": "1", "tag_name": "v1", "assets": map[string]any{
				"links": []any{map[string]any{"name": "a", "url": "https://example.com/a", "link_type": ""}},
			}},
		},
		{
			name: "a null", individual: "gitlab_compliance_policy_store_group_update", meta: "gitlab_compliance_policy", action: "store_group_update",
			params: map[string]any{"group_id": "1", "policy_id": 1, "name": "n", "trigger_type": nil},
		},
		{
			name: "a required one", individual: "gitlab_compliance_policy_store_group_create", meta: "gitlab_compliance_policy", action: "store_group_create",
			params:  map[string]any{"group_id": "1", "name": "n", "trigger_type": ""},
			refused: "does not equal any of",
		},
		{
			name: "a value outside the set", individual: "gitlab_commit_list", meta: "gitlab_repository", action: "commit_list",
			params: map[string]any{"project_id": "1", "pagination": "cursor"}, refused: "does not equal any of",
		},
	}
	surfaces := []struct {
		name string
		cfg  config.ServerConfig
	}{
		{name: "individual", cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual}},
		{name: "individual in safe mode", cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual, SafeMode: true}},
		{name: "meta compact", cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceMeta, MetaParamSchema: config.MetaParamSchemaCompact}},
		{name: "meta full", cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceMeta, MetaParamSchema: config.MetaParamSchemaFull}},
		{name: "meta opaque", cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceMeta}},
		{name: "dynamic", cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic}},
	}
	for _, surface := range surfaces {
		surface.cfg.Tier = edition.Ultimate
		held := surface.cfg.ToolSurface == config.ToolSurfaceIndividual && !surface.cfg.SafeMode ||
			surface.cfg.MetaParamSchema == config.MetaParamSchemaCompact || surface.cfg.MetaParamSchema == config.MetaParamSchemaFull
		session := newInMemorySession(t, mustCreateServer(t, client, &surface.cfg))
		for _, call := range calls {
			t.Run(surface.name+"/"+call.name, func(t *testing.T) {
				if call.refused != "" && !held {
					t.Skip("this surface holds no call to a schema before the handler runs")
				}
				params := &mcp.CallToolParams{Name: call.individual, Arguments: call.params}
				switch surface.cfg.ToolSurface {
				case config.ToolSurfaceMeta:
					params = &mcp.CallToolParams{Name: call.meta, Arguments: map[string]any{"action": call.action, "params": call.params}}
				case config.ToolSurfaceDynamic:
					id := strings.TrimPrefix(call.meta, "gitlab_") + "." + call.action
					params = &mcp.CallToolParams{Name: "gitlab_execute_action", Arguments: map[string]any{"action": id, "params": call.params}}
				}
				want := call.refused
				switch {
				case want != "":
				case surface.cfg.SafeMode:
					want = "Safe mode blocked"
				default:
					want = "404"
				}
				result, err := session.CallTool(t.Context(), params)
				if answer := answeredText(result, err); !strings.Contains(answer, want) {
					t.Errorf("answered %q, want it to say %q", answer, want)
				}
			})
		}
	}
}

// TestCreateServer_ClosedInputs_EarlierNames_ReachGitLabAsItsOwn verifies that
// a value release 3.10.1 documented under a name GitLab does not have is still
// taken by every surface once the parameter publishes GitLab's values, the
// surfaces that hold a call to its schema among them, and reaches GitLab under
// the name it has there.
func TestCreateServer_ClosedInputs_EarlierNames_ReachGitLabAsItsOwn(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	var last atomic.Value
	// Built by hand, as this package's clients are: testutil.NewTestClient
	// records every request for the request inventory, which holds none under
	// cmd/server.
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		last.Store(r.Method + " " + r.URL.Path + " " + r.URL.Query().Get("pagination"))
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	t.Cleanup(gitlab.Close)
	client, err := gitlabclient.NewClient(&config.Config{GitLabURL: gitlab.URL, GitLabToken: testToken, DisableRetries: true})
	if err != nil {
		t.Fatalf("create the GitLab client: %v", err)
	}
	calls := []struct {
		name, individual, meta, action string
		params                         map[string]any
		want                           string
	}{
		{
			name: "slack-application", individual: "gitlab_delete_integration", meta: "gitlab_project", action: "integration_delete",
			params: map[string]any{"project_id": "1", "slug": "slack-application"},
			want:   "DELETE /api/v4/projects/1/integrations/gitlab-slack-application ",
		},
		{
			name: "offset on a commit list", individual: "gitlab_commit_list", meta: "gitlab_repository", action: "commit_list",
			params: map[string]any{"project_id": "1", "pagination": "offset"},
			want:   "GET /api/v4/projects/1/repository/commits legacy",
		},
		{
			name: "offset on a tree", individual: "gitlab_repository_tree", meta: "gitlab_repository", action: "tree",
			params: map[string]any{"project_id": "1", "pagination": "offset"},
			want:   "GET /api/v4/projects/1/repository/tree legacy",
		},
	}
	for _, surface := range []struct {
		name string
		cfg  config.ServerConfig
	}{
		{name: "individual", cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual}},
		{name: "meta compact", cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceMeta, MetaParamSchema: config.MetaParamSchemaCompact}},
		{name: "meta full", cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceMeta, MetaParamSchema: config.MetaParamSchemaFull}},
		{name: "meta opaque", cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceMeta}},
		{name: "dynamic", cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic}},
	} {
		// Not mustCreateServer, whose servers are shared between tests and ask
		// the client the first of them was built with.
		session := newInMemorySession(t, createServerWithin(t, client, &surface.cfg))
		for _, call := range calls {
			t.Run(surface.name+"/"+call.name, func(t *testing.T) {
				last.Store("")
				params := &mcp.CallToolParams{Name: call.individual, Arguments: call.params}
				switch surface.cfg.ToolSurface {
				case config.ToolSurfaceMeta:
					params = &mcp.CallToolParams{Name: call.meta, Arguments: map[string]any{"action": call.action, "params": call.params}}
				case config.ToolSurfaceDynamic:
					id := strings.TrimPrefix(call.meta, "gitlab_") + "." + call.action
					params = &mcp.CallToolParams{Name: "gitlab_execute_action", Arguments: map[string]any{"action": id, "params": call.params}}
				}
				result, callErr := session.CallTool(t.Context(), params)
				if callErr != nil || result.IsError {
					t.Fatalf("answered %q, want the call served", answeredText(result, callErr))
				}
				if got := last.Load(); got != call.want {
					t.Errorf("GitLab was asked %q, want %q", got, call.want)
				}
			})
		}
	}
}

// listedInputSchema returns the input schema a session lists for one tool.
func listedInputSchema(t *testing.T, session *mcp.ClientSession, name string) map[string]any {
	t.Helper()
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	for _, tool := range listed.Tools {
		if tool.Name == name {
			schema, _ := tool.InputSchema.(map[string]any)
			return schema
		}
	}
	t.Fatalf("%s is not listed", name)
	return nil
}

// foundInputSchema returns the input schema gitlab_find_action answers for an
// action asked for by its ID.
func foundInputSchema(t *testing.T, session *mcp.ClientSession, action string) map[string]any {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "gitlab_find_action", Arguments: map[string]any{"query": action}})
	if err != nil {
		t.Fatalf("gitlab_find_action %s: %v", action, err)
	}
	output, _ := result.StructuredContent.(map[string]any)
	results, _ := output["results"].([]any)
	for _, entry := range results {
		match, _ := entry.(map[string]any)
		if match["id"] == action {
			schema, _ := match["input_schema"].(map[string]any)
			return schema
		}
	}
	t.Fatalf("gitlab_find_action did not answer %s", action)
	return nil
}

// servedEnum returns the values a served schema closes a parameter to, read
// from its elements when it takes a list.
func servedEnum(schema map[string]any, name string) []any {
	properties, _ := schema["properties"].(map[string]any)
	property, _ := properties[name].(map[string]any)
	if items, isList := property["items"].(map[string]any); isList {
		property = items
	}
	values, _ := property["enum"].([]any)
	return values
}

// answeredText returns what a call answered, whether the refusal came back as
// a protocol error or as an error result.
func answeredText(result *mcp.CallToolResult, err error) string {
	if err != nil {
		return err.Error()
	}
	var text strings.Builder
	for _, content := range result.Content {
		if block, isText := content.(*mcp.TextContent); isText {
			text.WriteString(block.Text)
		}
	}
	return text.String()
}

// TestCreateServer_ServedInputSchemas_DescribeTheElementsOfEveryArray
// verifies that no tool the server lists, over the surfaces, tiers and modes
// of [forEachServedListing], carries at any depth of its input schema an
// array with no items: the function calling of OpenAI and of Gemini refuses
// the whole request for one. The members of the application settings, which
// are written by hand rather than reflected from a type, are where one was
// served. The meta compact mode is not read: its definitions keep the type of
// each property and say what a list holds only where its elements have an
// enum.
func TestCreateServer_ServedInputSchemas_DescribeTheElementsOfEveryArray(t *testing.T) {
	forEachServedListing(t, func(t *testing.T, cfg *config.ServerConfig, _ bool, listed []*mcp.Tool) {
		t.Helper()
		if cfg.ToolSurface == config.ToolSurfaceMeta && cfg.MetaParamSchema == config.MetaParamSchemaCompact {
			return
		}
		for _, tool := range listed {
			if found := toolutil.ItemlessArrays(tool.InputSchema); len(found) > 0 {
				t.Errorf("%s serves an array with no items at %v", tool.Name, found)
			}
		}
	})
}

// TestCreateServer_SettingsUpdateWithNull_AnswersTheSameOnEverySurface drives
// the settings update through a session of every surface and meta
// parameter-schema mode with settings the served schema names set to null, and
// holds what GitLab is sent to be the same on each. A schema that named one
// strict type refused, on the individual surface alone, a null the handler
// takes, and one that took null everywhere let through the ones GitLab was
// never sent: a null that clears a setting is in the body whether client-go
// models the setting or not, and any other is refused with the whole patch.
func TestCreateServer_SettingsUpdateWithNull_AnswersTheSameOnEverySurface(t *testing.T) {
	calls := []struct {
		name  string
		patch map[string]any
		// sent is the body GitLab is sent, and nil when the call is refused.
		sent map[string]any
	}{
		{
			name:  "null that clears",
			patch: map[string]any{"granular_tokens_enforced_after": nil, "enforce_granular_tokens": false},
			sent:  map[string]any{"granular_tokens_enforced_after": nil, "enforce_granular_tokens": false},
		},
		{
			name:  "null that puts the default back",
			patch: map[string]any{"security_scan_stale_after_days": nil},
			sent:  map[string]any{"security_scan_stale_after_days": nil},
		},
		{
			name:  "null that lifts a limit client-go models",
			patch: map[string]any{"max_personal_access_token_lifetime": nil},
			sent:  map[string]any{"max_personal_access_token_lifetime": nil},
		},
		{
			name:  "nulls beside another setting",
			patch: map[string]any{"signup_enabled": false, "max_personal_access_token_lifetime": nil, "max_ssh_key_lifetime": nil},
			sent:  map[string]any{"signup_enabled": false, "max_personal_access_token_lifetime": nil, "max_ssh_key_lifetime": nil},
		},
		{name: "null a setting does not take", patch: map[string]any{"enforce_granular_tokens": nil}},
		{name: "null a flag client-go models does not take", patch: map[string]any{"signup_enabled": false, "admin_mode": nil}},
		{name: "null a number client-go models does not take", patch: map[string]any{"signup_enabled": false, "two_factor_grace_period": nil}},
		{name: "null a list client-go models does not take", patch: map[string]any{"signup_enabled": false, "disabled_oauth_sign_in_sources": nil}},
	}
	for _, cfg := range settingsUpdateSurfaces() {
		t.Run(strings.TrimSpace(cfg.ToolSurface+" "+cfg.MetaParamSchema), func(t *testing.T) {
			client, bodies := newSettingsRecorder(t, len(calls))
			cfg.CapabilitySurface, cfg.Tier, cfg.TierExplicit = config.CapabilitySurfaceMinimal, edition.Ultimate, true
			session := newInMemorySession(t, createServerWithin(t, client, &cfg))
			for _, call := range calls {
				t.Run(call.name, func(t *testing.T) {
					result, sent := updateSettings(t, session, cfg.ToolSurface, call.patch, bodies)
					if result.IsError != (call.sent == nil) || !reflect.DeepEqual(sent, call.sent) {
						t.Errorf("GitLab was sent %v with isError %t (%v), want %v", sent, result.IsError, result.Content, call.sent)
					}
				})
			}
		})
	}
}

// updateSettings sends patch as a settings update through surface, and returns
// the answer and the body GitLab was sent, nil when it was sent none.
func updateSettings(t *testing.T, session *mcp.ClientSession, surface string, patch map[string]any, bodies <-chan map[string]any) (*mcp.CallToolResult, map[string]any) {
	t.Helper()
	tool, args := confirmedCall{
		action: "admin.settings_update", metaTool: "gitlab_admin", metaAction: "settings_update",
		individual: "gitlab_update_settings", params: map[string]any{"settings": patch},
	}.arguments(surface, false)
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool() error = %v", err)
	}
	select {
	case sent := <-bodies:
		return result, sent
	default:
		return result, nil
	}
}

// settingsUpdateSurfaces are the surfaces and meta parameter-schema modes a
// settings update is called through.
func settingsUpdateSurfaces() []config.ServerConfig {
	return []config.ServerConfig{
		{ToolSurface: config.ToolSurfaceIndividual},
		{ToolSurface: config.ToolSurfaceDynamic},
		{ToolSurface: config.ToolSurfaceMeta, MetaParamSchema: config.MetaParamSchemaOpaque},
		{ToolSurface: config.ToolSurfaceMeta, MetaParamSchema: config.MetaParamSchemaCompact},
		{ToolSurface: config.ToolSurfaceMeta, MetaParamSchema: config.MetaParamSchemaFull},
	}
}

// TestCreateServer_SettingsUpdateOfASettingTheInstanceDoesNotHave_IsRefusedOnEverySurface
// sends a settings update to an instance of each build at Free, through every
// surface: one that names a setting that build or tier does not have is refused
// with what it needs and nothing is sent, the rest of the patch included,
// whether the served schema described the setting or not and whatever it is set
// to, and one the instance has is sent.
func TestCreateServer_SettingsUpdateOfASettingTheInstanceDoesNotHave_IsRefusedOnEverySurface(t *testing.T) {
	const (
		noBuild        = "needs GitLab Enterprise Edition, and"
		noLicense      = "needs GitLab Premium or Ultimate, and"
		noRegistration = "needs GitLab Premium or Ultimate, or a self-managed Enterprise Edition with registration features turned on, and"
	)
	calls := []struct {
		name  string
		patch map[string]any
		// What the answer says on each build, and empty where the patch is
		// sent.
		refused map[edition.Build]string
	}{
		{name: "one every instance has", patch: map[string]any{"signup_enabled": false}},
		{name: "one the schema describes", patch: map[string]any{"signup_enabled": false, "duo_availability": "never_on"}, refused: map[edition.Build]string{edition.BuildCommunity: noBuild}},
		{name: "one the schema does not", patch: map[string]any{"elasticsearch_search": true}, refused: map[edition.Build]string{edition.BuildCommunity: noBuild}},
		{name: "a null", patch: map[string]any{"maintenance_mode_message": nil}, refused: map[edition.Build]string{edition.BuildCommunity: noRegistration}},
		{name: "one GitLab drops without a license", patch: map[string]any{"npm_package_requests_forwarding": true}, refused: map[edition.Build]string{edition.BuildCommunity: noLicense, edition.BuildEnterprise: noLicense}},
	}
	for _, build := range []edition.Build{edition.BuildCommunity, edition.BuildEnterprise} {
		for _, cfg := range settingsUpdateSurfaces() {
			t.Run(strings.TrimSpace(build.String()+" "+cfg.ToolSurface+" "+cfg.MetaParamSchema), func(t *testing.T) {
				client, bodies := newSettingsRecorder(t, len(calls))
				cfg.CapabilitySurface, cfg.TierExplicit, cfg.Build = config.CapabilitySurfaceMinimal, true, build
				session := newInMemorySession(t, createServerWithin(t, client, &cfg))
				for _, call := range calls {
					t.Run(call.name, func(t *testing.T) {
						refusal := call.refused[build]
						result, sent := updateSettings(t, session, cfg.ToolSurface, call.patch, bodies)
						if (sent == nil) != (refusal != "") {
							t.Errorf("GitLab was sent %v, want it sent = %t", sent, refusal == "")
						}
						if text := answeredText(result, nil); refusal != "" && (!result.IsError || !strings.Contains(text, refusal)) {
							t.Errorf("answered %q with isError %t, want a refusal saying %q", text, result.IsError, refusal)
						}
					})
				}
			})
		}
	}
}

// TestCreateServer_ProtectWithAnEntryTheInstanceLacks_NamesTheRoleParamOnEverySurface
// protects a branch and a tag, through every surface, with an entry an
// instance without a license does not take, on Community Edition and on one
// whose build is not known: nothing is sent, and the answer names the param
// that gives the role on any instance and does not advise the call without
// the entry, which lets Maintainers in.
func TestCreateServer_ProtectWithAnEntryTheInstanceLacks_NamesTheRoleParamOnEverySurface(t *testing.T) {
	nobody := []any{map[string]any{"access_level": 0}}
	protectBranch := confirmedCall{action: "branch.protect", metaTool: "gitlab_branch", metaAction: "protect", individual: "gitlab_branch_protect"}
	protectTag := confirmedCall{action: "tag.protect", metaTool: "gitlab_tag", metaAction: "protect", individual: "gitlab_tag_protect"}
	calls := []struct {
		name string
		call confirmedCall
		with map[string]any
		want string
	}{
		{"who may push", protectBranch, map[string]any{"branch_name": "main", "allowed_to_push": nobody}, "push_access_level"},
		{"who may merge", protectBranch, map[string]any{"branch_name": "main", "allowed_to_merge": nobody}, "merge_access_level"},
		{"who may create", protectTag, map[string]any{"tag_name": "v*", "allowed_to_create": nobody}, "create_access_level"},
	}
	for _, build := range []edition.Build{edition.BuildCommunity, edition.BuildUnknown} {
		for _, cfg := range settingsUpdateSurfaces() {
			t.Run(strings.TrimSpace(build.String()+" "+cfg.ToolSurface+" "+cfg.MetaParamSchema), func(t *testing.T) {
				client, writes := newWriteCounter(t)
				cfg.CapabilitySurface, cfg.TierExplicit, cfg.Build = config.CapabilitySurfaceMinimal, true, build
				session := newInMemorySession(t, createServerWithin(t, client, &cfg))
				for _, tc := range calls {
					t.Run(tc.name, func(t *testing.T) {
						tc.call.params = maps.Clone(tc.with)
						tc.call.params["project_id"] = "42"
						tool, args := tc.call.arguments(cfg.ToolSurface, false)
						result, callErr := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
						if callErr != nil {
							t.Fatalf("CallTool() error = %v", callErr)
						}
						assertNamesTheRoleParam(t, result, tc.want)
						if sent := writes.Load(); sent != 0 {
							t.Errorf("GitLab was sent %d write(s), want none", sent)
						}
					})
				}
			})
		}
	}
}

// assertNamesTheRoleParam holds a refusal to naming param, which gives the role
// on any instance, and to not advising the call without the entry.
func assertNamesTheRoleParam(t *testing.T, result *mcp.CallToolResult, param string) {
	t.Helper()
	text := answeredText(result, nil)
	if !result.IsError || !strings.Contains(text, "nothing was sent") || !strings.Contains(text, "with "+param) || strings.Contains(text, "Send the call without") {
		t.Errorf("answered %q with isError %t, want a refusal naming %s", text, result.IsError, param)
	}
}

// newWriteCounter returns a client of a stand-in GitLab that answers every
// request with an object holding nothing but an ID, and the count of the POST
// requests it is sent.
func newWriteCounter(t *testing.T) (*gitlabclient.Client, *atomic.Int64) {
	t.Helper()
	writes := new(atomic.Int64)
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			writes.Add(1)
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":1}`)
	}))
	t.Cleanup(gitlab.Close)
	client, err := gitlabclient.NewClient(&config.Config{GitLabURL: gitlab.URL, GitLabToken: testToken, DisableRetries: true})
	if err != nil {
		t.Fatalf("create the GitLab client: %v", err)
	}
	return client, writes
}

// newSettingsRecorder returns a client of a stand-in GitLab that answers every
// request with settings holding nothing but an ID, and the channel, with room
// for updates of them, that receives the body of each update.
func newSettingsRecorder(t *testing.T, updates int) (*gitlabclient.Client, <-chan map[string]any) {
	t.Helper()
	bodies := make(chan map[string]any, updates)
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode the settings GitLab was sent: %v", err)
			}
			bodies <- body
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":1}`)
	}))
	t.Cleanup(gitlab.Close)
	client, err := gitlabclient.NewClient(&config.Config{GitLabURL: gitlab.URL, GitLabToken: testToken, DisableRetries: true})
	if err != nil {
		t.Fatalf("create the GitLab client: %v", err)
	}
	return client, bodies
}

// forEachServedListing lists the tools of a server built for every surface,
// tier and meta parameter-schema mode, on a self-managed instance and on
// GitLab.com, and with safe mode wrapping the individual tools, and hands each
// listing to check under a subtest named for the configuration.
func forEachServedListing(t *testing.T, check func(t *testing.T, cfg *config.ServerConfig, dotcom bool, listed []*mcp.Tool)) {
	t.Helper()
	client := newMockGitLabClient(t)
	type surfaceCase struct {
		name   string
		dotcom bool
		cfg    config.ServerConfig
	}
	var cases []surfaceCase
	for _, tier := range []edition.Tier{edition.Free, edition.Premium, edition.Ultimate} {
		cases = append(cases,
			surfaceCase{name: "dynamic " + tier.String(), cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic, Tier: tier}},
			surfaceCase{name: "individual " + tier.String(), cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual, Tier: tier}},
		)
		for _, mode := range []string{config.MetaParamSchemaOpaque, config.MetaParamSchemaCompact, config.MetaParamSchemaFull} {
			cases = append(cases, surfaceCase{name: "meta " + mode + " " + tier.String(), cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceMeta, Tier: tier, MetaParamSchema: mode}})
		}
	}
	cases = append(cases, surfaceCase{name: "individual safe mode", cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual, Tier: edition.Ultimate, SafeMode: true}})
	for _, mode := range []string{config.MetaParamSchemaOpaque, config.MetaParamSchemaCompact, config.MetaParamSchemaFull} {
		cases = append(cases, surfaceCase{name: "meta " + mode + " gitlab.com", dotcom: true, cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceMeta, Tier: edition.Ultimate, MetaParamSchema: mode}})
	}
	cases = append(cases, surfaceCase{name: "individual gitlab.com", dotcom: true, cfg: config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual, Tier: edition.Ultimate}})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var server *mcp.Server
			if tc.dotcom {
				// mustCreateServer's cache key does not tell GitLab.com apart.
				server = createServerWithin(t, shapeClient(true), &tc.cfg)
			} else {
				server = mustCreateServer(t, client, &tc.cfg)
			}
			listed, err := newInMemorySession(t, server).ListTools(t.Context(), nil)
			if err != nil {
				t.Fatalf("ListTools() error = %v", err)
			}
			if len(listed.Tools) == 0 {
				t.Fatal("ListTools() listed no tool, so nothing was checked")
			}
			check(t, &tc.cfg, tc.dotcom, listed.Tools)
		})
	}
}

// assertServedInputSchemas fails on every tool of listed that serves a
// combinator or a conditional at the root of its input schema, and on a
// listing that cannot be the one cfg asks for: a compact or full meta listing
// that serves no $defs, or a GitLab.com meta listing without gitlab_orbit,
// which holds the Orbit actions only that instance class serves.
func assertServedInputSchemas(t *testing.T, cfg *config.ServerConfig, dotcom bool, listed []*mcp.Tool) {
	t.Helper()
	defined := false
	for _, tool := range listed {
		if found := toolutil.RootCombinators(tool.InputSchema); len(found) > 0 {
			t.Errorf("%s serves %v at the root of its input schema", tool.Name, found)
		}
		schema, _ := tool.InputSchema.(map[string]any)
		_, hasDefs := schema["$defs"]
		defined = defined || hasDefs
	}
	if (cfg.MetaParamSchema == config.MetaParamSchemaCompact || cfg.MetaParamSchema == config.MetaParamSchemaFull) && !defined {
		t.Errorf("no tool serves $defs under %s, so the listing was not made in that mode", cfg.MetaParamSchema)
	}
	orbit := slices.ContainsFunc(listed, func(tool *mcp.Tool) bool { return tool.Name == "gitlab_orbit" })
	if dotcom && cfg.ToolSurface == config.ToolSurfaceMeta && !orbit {
		t.Error("the GitLab.com meta listing serves no gitlab_orbit, so the tool holding the Orbit actions only it serves was not read")
	}
}

// TestCreateServer_CapabilitySurfaceParity verifies that resource and prompt
// exposure follows CAPABILITY_SURFACE consistently across catalog-backed tool
// surfaces while action schemas are served through gitlab://tools.
func TestCreateServer_CapabilitySurfaceParity(t *testing.T) {
	client := newMockGitLabClient(t)
	testCases := []capabilitySurfaceParityCase{
		{name: "meta full", toolSurface: config.ToolSurfaceMeta, capabilitySurface: config.CapabilitySurfaceFull, wantFullCatalog: true},
		{name: "meta minimal", toolSurface: config.ToolSurfaceMeta, capabilitySurface: config.CapabilitySurfaceMinimal},
		{name: "dynamic full", toolSurface: config.ToolSurfaceDynamic, capabilitySurface: config.CapabilitySurfaceFull, wantFullCatalog: true},
		{name: "dynamic minimal", toolSurface: config.ToolSurfaceDynamic, capabilitySurface: config.CapabilitySurfaceMinimal},
		{name: "individual full", toolSurface: config.ToolSurfaceIndividual, capabilitySurface: config.CapabilitySurfaceFull, wantFullCatalog: true},
		{name: "individual minimal", toolSurface: config.ToolSurfaceIndividual, capabilitySurface: config.CapabilitySurfaceMinimal},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			server := mustCreateServer(t, client, &config.ServerConfig{ToolSurface: tc.toolSurface, CapabilitySurface: tc.capabilitySurface})
			assertCapabilitySurfaceParity(t, newInMemorySession(t, server), tc)
		})
	}
}

type capabilitySurfaceParityCase struct {
	name              string
	toolSurface       string
	capabilitySurface string
	wantFullCatalog   bool
}

func assertCapabilitySurfaceParity(t *testing.T, session *mcp.ClientSession, tc capabilitySurfaceParityCase) {
	t.Helper()
	assertCapabilityResources(t, session, tc.wantFullCatalog)
	assertCapabilityResourceTemplates(t, session, tc.wantFullCatalog)
	assertLegacySchemaResourcesOmitted(t, session)
	assertManifestDetailReadable(t, session, tc.toolSurface)
	assertPromptSurface(t, session, tc.wantFullCatalog)
	assertCompletionHandlerAvailable(t, session, tc.wantFullCatalog)
}

func assertCapabilityResources(t *testing.T, session *mcp.ClientSession, wantFullCatalog bool) {
	t.Helper()
	resourcesResult, err := session.ListResources(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListResources() error = %v", err)
	}
	resources := resourcesResult.Resources
	for _, uri := range []string{"gitlab://tools"} {
		if !resourceListHasURI(resources, uri) {
			t.Fatalf("resources = %+v, want %s", resources, uri)
		}
	}
	if wantFullCatalog {
		assertFullCatalogResources(t, resources)
		return
	}
	if len(resources) != 1 {
		t.Fatalf("minimal resources = %+v, want 1 resource", resources)
	}
}

func assertFullCatalogResources(t *testing.T, resources []*mcp.Resource) {
	t.Helper()
	for _, uri := range []string{"gitlab://user/current", "gitlab://guides/git-workflow"} {
		if !resourceListHasURI(resources, uri) {
			t.Fatalf("full resources missing %q: %+v", uri, resources)
		}
	}
}

func assertCapabilityResourceTemplates(t *testing.T, session *mcp.ClientSession, wantFullCatalog bool) {
	t.Helper()
	templatesResult, err := session.ListResourceTemplates(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListResourceTemplates() error = %v", err)
	}
	templates := templatesResult.ResourceTemplates
	if !resourceTemplateListHasURI(templates, "gitlab://tools/{id}") {
		t.Fatalf("resource templates missing tool manifest template: %+v", templates)
	}
	if resourceTemplateListHasURI(templates, "gitlab://schema/meta/{tool}/{action}") || resourceTemplateListHasURI(templates, "gitlab://schema/dynamic/{action}") {
		t.Fatalf("resource templates should expose gitlab://tools/{id} instead of legacy schema templates: %+v", templates)
	}
	if !wantFullCatalog && len(templates) != 1 {
		t.Fatalf("minimal resource templates = %+v, want 1", templates)
	}
}

func assertLegacySchemaResourcesOmitted(t *testing.T, session *mcp.ClientSession) {
	t.Helper()
	for _, uri := range []string{"gitlab://schema/meta/gitlab_project/get", "gitlab://schema/dynamic/project.get"} {
		if _, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: uri}); err == nil {
			t.Fatalf("server should omit legacy schema resource %s", uri)
		}
	}
}

func assertManifestDetailReadable(t *testing.T, session *mcp.ClientSession, toolSurface string) {
	t.Helper()
	if _, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: manifestDetailURIForSurface(toolSurface)}); err != nil {
		t.Fatalf("tool manifest detail should be readable: %v", err)
	}
}

func resourceListHasURI(items []*mcp.Resource, uri string) bool {
	for _, item := range items {
		if item.URI == uri {
			return true
		}
	}
	return false
}

func resourceTemplateListHasURI(items []*mcp.ResourceTemplate, uri string) bool {
	for _, item := range items {
		if item.URITemplate == uri {
			return true
		}
	}
	return false
}

func manifestDetailURIForSurface(toolSurface string) string {
	switch toolSurface {
	case config.ToolSurfaceDynamic:
		return "gitlab://tools/project.get"
	case config.ToolSurfaceMeta:
		return "gitlab://tools/gitlab_project.get"
	default:
		return "gitlab://tools/gitlab_project_get"
	}
}

func assertPromptSurface(t *testing.T, session *mcp.ClientSession, wantPrompts bool) {
	t.Helper()
	promptsResult, err := session.ListPrompts(t.Context(), nil)
	if wantPrompts {
		if err != nil {
			t.Fatalf("ListPrompts() error = %v", err)
		}
		if len(promptsResult.Prompts) == 0 {
			t.Fatal("full capability surface registered no prompts")
		}
		return
	}
	if err != nil {
		if !strings.Contains(strings.ToLower(err.Error()), "not found") {
			t.Fatalf("ListPrompts() error = %v", err)
		}
		return
	}
	if len(promptsResult.Prompts) > 0 {
		t.Fatalf("minimal prompts = %+v, want none", promptsResult.Prompts)
	}
}

// assertCompletionHandlerAvailable checks that completion/complete is served
// and that what it answers agrees with the prompts the same surface serves.
//
// The two halves are the same rule seen from either side. On the full surface
// the prompt exists, so an argument it does not have is answered with an empty
// list: a completion never blocks the client. On the minimal surface no prompt
// exists at all, prompts/list and prompts/get already say so with -32601, and a
// completion naming one is refused with -32602 rather than served live GitLab
// data for a prompt the server has just denied twice over.
func assertCompletionHandlerAvailable(t *testing.T, session *mcp.ClientSession, servesPrompts bool) {
	t.Helper()
	result, err := session.Complete(t.Context(), &mcp.CompleteParams{
		Ref: &mcp.CompleteReference{
			Type: "ref/prompt",
			Name: "summarize_mr_changes",
		},
		Argument: mcp.CompleteParamsArgument{
			Name:  "unknown_argument",
			Value: "",
		},
	})
	if !servesPrompts {
		if err == nil {
			t.Fatalf("Complete() answered %+v for a prompt this surface does not serve, want a refusal", result)
		}
		if !strings.Contains(err.Error(), "unknown prompt") {
			t.Fatalf("Complete() error = %v, want it to name the unknown prompt", err)
		}
		return
	}
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if len(result.Completion.Values) != 0 {
		t.Fatalf("Complete() values = %v, want empty result for unknown argument", result.Completion.Values)
	}
}

// TestCreateServer_CompletionRefusesAPromptTheServerDoesNotServe checks the
// wiring the refusal depends on, which no test of the completion handler alone
// can see.
//
// The handler is built before the server exists and the prompts are registered
// on the server that building it returns, so the names have to be handed over
// afterwards. Forget that hand-over and the handler serves every reference,
// which is the behavior this replaced; publish the wrong list and it refuses
// prompts the server does serve. Both failures are invisible until a real
// server is stood up and asked.
//
// It runs on the full surface on purpose: the minimal one refuses every
// reference and so cannot tell a correct list from an empty one.
func TestCreateServer_CompletionRefusesAPromptTheServerDoesNotServe(t *testing.T) {
	client := newMockGitLabClient(t)
	server := mustCreateServer(t, client, &config.ServerConfig{
		ToolSurface:       config.ToolSurfaceDynamic,
		CapabilitySurface: config.CapabilitySurfaceFull,
	})
	session := newInMemorySession(t, server)

	complete := func(name string) error {
		_, err := session.Complete(t.Context(), &mcp.CompleteParams{
			Ref:      &mcp.CompleteReference{Type: "ref/prompt", Name: name},
			Argument: mcp.CompleteParamsArgument{Name: "unknown_argument", Value: ""},
		})
		return err
	}

	if err := complete("summarize_mr_changes"); err != nil {
		t.Errorf("a prompt this server serves was refused: %v", err)
	}
	err := complete("no_such_prompt")
	if err == nil {
		t.Fatal("a prompt this server does not serve was completed")
	}
	if !strings.Contains(err.Error(), "unknown prompt") {
		t.Errorf("the refusal is %q, want it to name the unknown prompt", err)
	}
}

// TestCreateServer_EveryAdvertisedEntryIsFullyDescribed verifies that every
// entry the server advertises over MCP — the handshake Implementation, tools,
// resources, resource templates, prompts, and prompt arguments — carries the
// display metadata the catalog is meant to expose: a human-readable Title
// alongside the programmatic Name, and client Annotations on every resource
// and resource template.
//
// Both fields are optional in the MCP spec, so nothing in the SDK enforces
// them; external consumers that render the catalog (the server card at
// /.well-known/mcp/server-card.json, registry scanners, documentation
// generators) silently fall back to the machine name when Title is absent.
// This test walks the finalized catalog for all three tool surfaces and
// reports every incomplete entry at once, so a registration path that forgets
// to propagate the metadata cannot reach a release unnoticed.
//
// Resource Size is deliberately not asserted: it is only knowable ahead of a
// read for static content, and the API-backed resources correctly omit it.
func TestCreateServer_EveryAdvertisedEntryIsFullyDescribed(t *testing.T) {
	client := newMockGitLabClient(t)
	for _, toolSurface := range []string{config.ToolSurfaceIndividual, config.ToolSurfaceMeta, config.ToolSurfaceDynamic} {
		t.Run(toolSurface, func(t *testing.T) {
			server := mustCreateServer(t, client, &config.ServerConfig{
				ToolSurface:       toolSurface,
				CapabilitySurface: config.CapabilitySurfaceFull,
			})
			assertEveryEntryIsFullyDescribed(t, newInMemorySession(t, server))
		})
	}
}

// assertEveryEntryIsFullyDescribed enumerates the full advertised catalog of
// session and fails with the complete list of entries missing display
// metadata. The paginating iterators are used rather than the single-page
// List* calls so that a catalog larger than one page is still covered end to
// end.
func assertEveryEntryIsFullyDescribed(t *testing.T, session *mcp.ClientSession) {
	t.Helper()

	gaps := &metadataGaps{t: t}
	collectServerInfoMetadataGaps(t, session, gaps)
	collectToolMetadataGaps(t, session, gaps)
	collectResourceMetadataGaps(t, session, gaps)
	collectResourceTemplateMetadataGaps(t, session, gaps)
	collectPromptMetadataGaps(t, session, gaps)

	if len(gaps.entries) > 0 {
		slices.Sort(gaps.entries)
		t.Errorf("%d advertised entries are missing display metadata:\n%s",
			len(gaps.entries), strings.Join(gaps.entries, "\n"))
	}
}

// metadataGaps accumulates the display-metadata omissions found while walking
// an advertised catalog so that a single failure can name all of them.
type metadataGaps struct {
	t       *testing.T
	entries []string
}

// require records a gap for kind/id when present is false.
func (g *metadataGaps) require(present bool, kind, id, field string) {
	g.t.Helper()
	if !present {
		g.entries = append(g.entries, kind+" "+id+": missing "+field)
	}
}

// collectServerInfoMetadataGaps checks the Implementation returned by the
// handshake. It is the first thing a client or registry renders, and unlike
// the catalog entries there is only one of it, so an omission here is easy to
// miss and expensive when it lands in a listing.
func collectServerInfoMetadataGaps(t *testing.T, session *mcp.ClientSession, gaps *metadataGaps) {
	t.Helper()
	info := session.InitializeResult().ServerInfo
	if info == nil {
		t.Fatal("handshake returned no ServerInfo")
	}
	gaps.require(info.Name != "", "server", "info", "Name")
	gaps.require(info.Title != "", "server", "info", "Title")
	gaps.require(info.Description != "", "server", "info", "Description")
	gaps.require(info.Version != "", "server", "info", "Version")
	gaps.require(info.WebsiteURL != "", "server", "info", "WebsiteURL")
	gaps.require(len(info.Icons) > 0, "server", "info", "Icons")
}

func collectToolMetadataGaps(t *testing.T, session *mcp.ClientSession, gaps *metadataGaps) {
	t.Helper()
	for tool, err := range session.Tools(t.Context(), nil) {
		if err != nil {
			t.Fatalf("list tools: %v", err)
		}
		gaps.require(tool.Title != "", "tool", tool.Name, "Title")
		// Annotations.Title is the pre-2025-06-18 display name and is
		// superseded by the top-level Title asserted above. The meta surface
		// used to set both; keeping it unset holds all three tool surfaces on
		// the same rule instead of duplicating the string per tools/list entry.
		if tool.Annotations != nil && tool.Annotations.Title != "" {
			gaps.entries = append(gaps.entries,
				"tool "+tool.Name+": redundant Annotations.Title (top-level Title supersedes it)")
		}
	}
}

func collectResourceMetadataGaps(t *testing.T, session *mcp.ClientSession, gaps *metadataGaps) {
	t.Helper()
	for resource, err := range session.Resources(t.Context(), nil) {
		if err != nil {
			t.Fatalf("list resources: %v", err)
		}
		gaps.require(resource.Title != "", "resource", resource.URI, "Title")
		gaps.require(resource.Annotations != nil, "resource", resource.URI, "Annotations")
	}
}

func collectResourceTemplateMetadataGaps(t *testing.T, session *mcp.ClientSession, gaps *metadataGaps) {
	t.Helper()
	for template, err := range session.ResourceTemplates(t.Context(), nil) {
		if err != nil {
			t.Fatalf("list resource templates: %v", err)
		}
		gaps.require(template.Title != "", "resource template", template.URITemplate, "Title")
		gaps.require(template.Annotations != nil, "resource template", template.URITemplate, "Annotations")
	}
}

func collectPromptMetadataGaps(t *testing.T, session *mcp.ClientSession, gaps *metadataGaps) {
	t.Helper()
	for prompt, err := range session.Prompts(t.Context(), nil) {
		if err != nil {
			t.Fatalf("list prompts: %v", err)
		}
		gaps.require(prompt.Title != "", "prompt", prompt.Name, "Title")
		for _, arg := range prompt.Arguments {
			gaps.require(arg.Title != "", "prompt argument", prompt.Name+"."+arg.Name, "Title")
		}
	}
}

// TestCreateServer_ToolManifestEntriesCoverEveryVisibleTool verifies the
// gitlab://tools promise that it lists "every executable entry": a client
// enumerating entries must be able to reach every tool the server exposes.
//
// A tool is reachable either through an entry of its own or as the tool an
// entry dispatches to — gitlab_execute_action and the meta dispatchers are
// named by the entries they route. Standalone utilities belong to no
// dispatcher, so they need their own entry; on the meta surface the five of
// them were advertised in visible_tools while missing from entries.
func TestCreateServer_ToolManifestEntriesCoverEveryVisibleTool(t *testing.T) {
	client := newMockGitLabClient(t)
	for _, toolSurface := range []string{config.ToolSurfaceIndividual, config.ToolSurfaceMeta, config.ToolSurfaceDynamic} {
		t.Run(toolSurface, func(t *testing.T) {
			server := mustCreateServer(t, client, &config.ServerConfig{
				ToolSurface:       toolSurface,
				CapabilitySurface: config.CapabilitySurfaceFull,
			})
			assertManifestCoversVisibleTools(t, newInMemorySession(t, server))
		})
	}
}

func assertManifestCoversVisibleTools(t *testing.T, session *mcp.ClientSession) {
	t.Helper()

	result, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "gitlab://tools"})
	if err != nil {
		t.Fatalf("read gitlab://tools: %v", err)
	}
	if len(result.Contents) == 0 {
		t.Fatal("gitlab://tools returned no contents")
	}

	var manifest struct {
		VisibleTools []struct {
			Name string `json:"name"`
		} `json:"visible_tools"`
		Entries []struct {
			ID   string `json:"id"`
			Tool string `json:"tool"`
		} `json:"entries"`
	}
	if unmarshalErr := json.Unmarshal([]byte(result.Contents[0].Text), &manifest); unmarshalErr != nil {
		t.Fatalf("unmarshal tool manifest: %v", unmarshalErr)
	}
	if len(manifest.VisibleTools) == 0 {
		t.Fatal("manifest advertises no visible tools")
	}

	reachable := make(map[string]struct{}, len(manifest.Entries))
	for _, entry := range manifest.Entries {
		reachable[entry.Tool] = struct{}{}
		reachable[entry.ID] = struct{}{}
	}

	var unreachable []string
	for _, tool := range manifest.VisibleTools {
		if _, ok := reachable[tool.Name]; !ok {
			unreachable = append(unreachable, tool.Name)
		}
	}
	if len(unreachable) > 0 {
		slices.Sort(unreachable)
		t.Errorf("%d visible tools are absent from the manifest entries:\n%s",
			len(unreachable), strings.Join(unreachable, "\n"))
	}
}

// TestCreateServer_DynamicReadOnlyKeepsExecuteForReadActions verifies that
// read-only mode keeps both dynamic tools: gitlab_execute_action is how read
// actions are reached on this surface, so it stays, advertised as read-only
// and not destructive, and the write actions are withheld behind it instead.
func TestCreateServer_DynamicReadOnlyKeepsExecuteForReadActions(t *testing.T) {
	client := newMockGitLabClient(t)
	server := mustCreateServer(t, client, &config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic, ReadOnly: true})
	toolsResult, err := listRegisteredTools(server, "dynamic-readonly")
	if err != nil {
		t.Fatalf("list dynamic read-only tools: %v", err)
	}
	byName := make(map[string]*mcp.Tool, len(toolsResult))
	for _, tool := range toolsResult {
		byName[tool.Name] = tool
	}
	if _, found := byName["gitlab_find_action"]; !found {
		t.Fatal("read-only dynamic surface missing gitlab_find_action")
	}
	execute, found := byName["gitlab_execute_action"]
	if !found {
		t.Fatal("read-only dynamic surface dropped gitlab_execute_action: read actions would be unreachable")
	}
	if execute.Annotations == nil || !execute.Annotations.ReadOnlyHint {
		t.Error("gitlab_execute_action must advertise ReadOnlyHint in read-only mode so read-only pruning keeps it")
	}
	if execute.Annotations != nil && execute.Annotations.DestructiveHint != nil && *execute.Annotations.DestructiveHint {
		t.Error("gitlab_execute_action must not advertise DestructiveHint in read-only mode")
	}
	if len(byName) != 2 {
		t.Errorf("read-only dynamic surface registered %d tools, want exactly find+execute", len(byName))
	}
}

// TestCreateServer_ToolManifestResourcesFollowToolMode verifies that the
// unified tool manifest is advertised for every tool surface while legacy
// schema templates are not exposed.
func TestCreateServer_ToolManifestResourcesFollowToolMode(t *testing.T) {
	client := newMockGitLabClient(t)

	individual := mustCreateServer(t, client, &config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual})
	individualSession := newInMemorySession(t, individual)
	individualTemplates, err := individualSession.ListResourceTemplates(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListResourceTemplates individual: %v", err)
	}
	for _, tpl := range individualTemplates.ResourceTemplates {
		if tpl.URITemplate == "gitlab://schema/meta/{tool}/{action}" {
			t.Fatal("individual mode should not advertise meta-tool schema resources")
		}
	}
	if !resourceTemplateListHasURI(individualTemplates.ResourceTemplates, "gitlab://tools/{id}") {
		t.Fatal("individual mode should advertise tool manifest detail resources")
	}

	meta := mustCreateServer(t, client, &config.ServerConfig{ToolSurface: config.ToolSurfaceMeta})
	metaSession := newInMemorySession(t, meta)
	metaTemplates, err := metaSession.ListResourceTemplates(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListResourceTemplates meta: %v", err)
	}
	for _, tpl := range metaTemplates.ResourceTemplates {
		if tpl.URITemplate == "gitlab://schema/meta/{tool}/{action}" {
			t.Fatal("meta mode should not advertise legacy meta-tool schema resources")
		}
	}
	if !resourceTemplateListHasURI(metaTemplates.ResourceTemplates, "gitlab://tools/{id}") {
		t.Fatal("meta mode should advertise tool manifest detail resources")
	}
}

// TestCreateServer_ToolManifestRoutesFollowVisibleTools verifies that manifest
// entries mirror the post-filter tool catalog instead of the global route
// registry populated during registration.
func TestCreateServer_ToolManifestRoutesFollowVisibleTools(t *testing.T) {
	client := newMockGitLabClient(t)
	cfg := &config.ServerConfig{
		ToolSurface:  config.ToolSurfaceMeta,
		ExcludeTools: []string{"gitlab_runner"},
	}
	server := mustCreateServer(t, client, cfg)
	session := newInMemorySession(t, server)

	result, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "gitlab://tools"})
	if err != nil {
		t.Fatalf("ReadResource tool manifest: %v", err)
	}
	var manifest resources.ToolSurfaceManifest
	if unmarshalErr := json.Unmarshal([]byte(result.Contents[0].Text), &manifest); unmarshalErr != nil {
		t.Fatalf("unmarshal manifest: %v", unmarshalErr)
	}
	for _, entry := range manifest.Entries {
		if entry.Tool == "gitlab_runner" {
			t.Fatal("excluded meta-tool should not appear in tool manifest")
		}
	}

	_, err = session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "gitlab://tools/gitlab_runner.list"})
	if err == nil {
		t.Fatal("excluded meta-tool manifest detail should not be readable")
	}
	_, err = session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "gitlab://tools/gitlab_merge_request.create"})
	if err != nil {
		t.Fatalf("visible meta-tool manifest detail should be readable: %v", err)
	}
}

// TestCreateServer_ToolManifestRoutesAreServerScoped verifies that manifest
// entries keep the route set captured for their own server even if another
// server registers a different CE/Enterprise catalog later in the same process.
func TestCreateServer_ToolManifestRoutesAreServerScoped(t *testing.T) {
	client := newMockGitLabClient(t)
	ceServer := mustCreateServer(t, client, &config.ServerConfig{ToolSurface: config.ToolSurfaceMeta, Tier: edition.Free})
	ceSession := newInMemorySession(t, ceServer)

	_ = mustCreateServer(t, client, &config.ServerConfig{ToolSurface: config.ToolSurfaceMeta, Tier: edition.Ultimate})

	_, err := ceSession.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "gitlab://tools/gitlab_project.push_rule_get"})
	if err == nil {
		t.Fatal("CE server should not expose enterprise-only project action detail")
	}
	_, err = ceSession.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "gitlab://tools/gitlab_project.get"})
	if err != nil {
		t.Fatalf("CE server should still expose common project action detail: %v", err)
	}
}

// TestCreateServer_FilteringModes verifies that createServer exercises the
// request-scoped scope filtering and safe-mode wrapping branches used by HTTP
// server-pool entries.
//
// The read_api half asserts what a read_api token is actually served, built
// the way both transports build it: the scopes are narrowed into the
// configuration first, by gitlabclient.NarrowToTokenScope, which the HTTP pool
// applies per entry and stdio once at startup, and createServer then builds
// the catalog of what read_api reaches that configuration names (ADR-0018,
// ADR-0026): the project read and the package download, which writes only a
// local file, and neither the project creation nor the CI lint, a read GitLab
// refuses read_api, nor a guided creation flow. createServer narrows nothing
// on its own, so a configuration handed to it with read_api and no narrowing
// keeps every write tool, and that is the control below.
//
// This test used to look for gitlab_create_project on an unnarrowed server, a
// name nothing registers, so the loop matched nothing and the test passed
// whatever the server did. Both halves of the premise were wrong, and the
// never-registered name is what kept either from being noticed.
func TestCreateServer_FilteringModes(t *testing.T) {
	client := newMockGitLabClient(t)

	readAPICfg := &config.ServerConfig{
		ToolSurface: config.ToolSurfaceIndividual,
		TokenScopes: []string{"read_api"},
	}
	if !gitlabclient.NarrowToTokenScope(readAPICfg) {
		t.Fatal("NarrowToTokenScope did not narrow a read_api token, so the assertions below would be about the wrong configuration")
	}
	readAPINames := listedToolNames(t, client, readAPICfg)
	served := map[string]bool{
		"gitlab_project_create": false, "gitlab_ci_lint": false, "gitlab_interactive_issue_create": false,
		"gitlab_project_get": true, "gitlab_package_download": true,
	}
	for name, want := range served {
		t.Run(name, func(t *testing.T) {
			if _, listed := readAPINames[name]; listed != want {
				t.Errorf("a narrowed read_api configuration lists %s: %t, want %t", name, listed, want)
			}
		})
	}

	// The control: the same scopes with no narrowing keep the write tool,
	// which is what says the removal above came from the narrowing and not
	// from a name that was never registered.
	unnarrowed := listedToolNames(t, client, &config.ServerConfig{
		ToolSurface: config.ToolSurfaceIndividual,
		TokenScopes: []string{"read_api"},
	})
	if _, listed := unnarrowed["gitlab_project_create"]; !listed {
		t.Error("an unnarrowed read_api configuration does not list gitlab_project_create either, so the removal proves nothing")
	}

	safeModeServer := mustCreateServer(t, client, &config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual, SafeMode: true})
	safeModeTools, err := listRegisteredTools(safeModeServer, "safe-mode-test")
	if err != nil {
		t.Fatalf("list safe-mode tools: %v", err)
	}
	if len(safeModeTools) == 0 {
		t.Fatal("safe-mode server should still expose tools")
	}
}

// TestCreateServer_TokenScopeFilter_AppliesOnEverySurface is the binary-level
// half of the scope-filter fix: the tools a real server lists for a token with
// no admin_mode.
//
// The filter's keys are meta-tool group names, and until 3.0.0 they were
// matched against registered tool names after registration. On the meta surface
// that works, because gitlab_admin is a registered name there. On the
// individual surface nothing is ever called gitlab_admin, so the pass matched
// nothing and every admin tool stayed listed for a credential that cannot use
// one. The filter is applied to the catalog now, before registration, which is
// why this test asserts through createServer rather than through the filter:
// what was wrong was never the filter but where it was called from, and only a
// server built the way the binary builds one can show that.
func TestCreateServer_TokenScopeFilter_AppliesOnEverySurface(t *testing.T) {
	client := newMockGitLabClient(t)
	cases := []struct {
		name    string
		surface string
		// gated is a tool the credential must not be offered, and ungated one
		// it must keep, both named on that surface.
		gated   string
		ungated string
	}{
		{
			name:    "individual",
			surface: config.ToolSurfaceIndividual,
			gated:   "gitlab_get_license",
			ungated: "gitlab_project_get",
		},
		{
			name:    "meta",
			surface: config.ToolSurfaceMeta,
			gated:   "gitlab_admin",
			ungated: "gitlab_project",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			narrow := listedToolNames(t, client, &config.ServerConfig{ToolSurface: tc.surface, Build: edition.BuildEnterprise, TokenScopes: []string{"read_api"}})
			if _, listed := narrow[tc.gated]; listed {
				t.Errorf("%s is listed for a token with no admin_mode", tc.gated)
			}
			if _, listed := narrow[tc.ungated]; !listed {
				t.Errorf("%s is not listed, and no scope gates it", tc.ungated)
			}

			// The control that makes the removal mean something: the same
			// server with admin_mode still offers the tool, so the row above
			// cannot pass because of a name that was never registered.
			admin := listedToolNames(t, client, &config.ServerConfig{ToolSurface: tc.surface, Build: edition.BuildEnterprise, TokenScopes: []string{"api", "admin_mode"}})
			if _, listed := admin[tc.gated]; !listed {
				t.Errorf("%s is not listed for a token with admin_mode either, so the removal proves nothing", tc.gated)
			}
		})
	}
}

// listedToolNames builds a server for cfg and returns the set of tool names it
// registers.
func listedToolNames(t *testing.T, client *gitlabclient.Client, cfg *config.ServerConfig) map[string]struct{} {
	t.Helper()
	server := mustCreateServer(t, client, cfg)
	tools, err := listRegisteredTools(server, "scope-filter-"+t.Name())
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	names := make(map[string]struct{}, len(tools))
	for _, tool := range tools {
		names[tool.Name] = struct{}{}
	}
	return names
}

// TestCreateServer_GuidedFlows_ListWhatTheirInstanceSends verifies that a
// server hands the guided flows its own tier and build on both surfaces that
// register them as tools. They join a surface outside the catalog, so nothing
// else there prunes them, and a server that passed another tier would tell a
// Free instance that the issue a flow creates carries an epic.
func TestCreateServer_GuidedFlows_ListWhatTheirInstanceSends(t *testing.T) {
	client := newMockGitLabClient(t)
	flows := []struct{ tool, key string }{
		{"gitlab_interactive_project_create", "compliance_frameworks"},
		{"gitlab_interactive_issue_create", "epic"},
	}
	instances := []struct {
		name  string
		tier  edition.Tier
		build edition.Build
		// lists says which of flows lists its key on this instance.
		lists []bool
	}{
		{"Community Edition", edition.Free, edition.BuildCommunity, []bool{false, false}},
		{"Enterprise Edition without a license", edition.Free, edition.BuildEnterprise, []bool{true, false}},
		{"Premium", edition.Premium, edition.BuildEnterprise, []bool{true, true}},
	}
	for _, surface := range []string{config.ToolSurfaceMeta, config.ToolSurfaceIndividual} {
		for _, instance := range instances {
			server := mustCreateServer(t, client, &config.ServerConfig{ToolSurface: surface, Tier: instance.tier, Build: instance.build})
			listed, err := listRegisteredTools(server, "guided-flows")
			if err != nil {
				t.Fatalf("list tools: %v", err)
			}
			for i, flow := range flows {
				t.Run(surface+"/"+instance.name+"/"+flow.tool, func(t *testing.T) {
					at := slices.IndexFunc(listed, func(tool *mcp.Tool) bool { return tool.Name == flow.tool })
					if at < 0 {
						t.Fatalf("%s is not listed", flow.tool)
					}
					schema, _ := listed[at].OutputSchema.(map[string]any)
					properties, _ := schema["properties"].(map[string]any)
					if _, described := properties["web_url"]; !described {
						t.Fatalf("the output schema of %s lists no web_url, which every instance sends", flow.tool)
					}
					if _, lists := properties[flow.key]; lists != instance.lists[i] {
						t.Errorf("the output schema of %s lists %s = %t, want %t", flow.tool, flow.key, lists, instance.lists[i])
					}
				})
			}
		}
	}
}

// TestCreateServer_ToolManifestInspectionError verifies what a registration
// does when the one listing of its own tools fails: it says so in one warning
// naming the manifest it cannot serve, leaves gitlab://tools out, and serves
// everything else, since the listing only ever read the tools that registration
// had already put in place.
func TestCreateServer_ToolManifestInspectionError(t *testing.T) {
	logged := captureLogMessages(t)
	client := newMockGitLabClient(t)
	replaceRegistrationHook(t, &listRegisteredToolsForInspection, func(_ *mcp.Server, _ string) ([]*mcp.Tool, error) {
		return nil, errors.New("forced inspection failure")
	})

	// Build directly: the stubbed inspection hook must not be captured into
	// (or satisfied from) the shared mustCreateServer cache.
	server, err := createServer(t.Context(), client, &config.ServerConfig{
		ToolSurface:       config.ToolSurfaceMeta,
		CapabilitySurface: config.CapabilitySurfaceFull,
	})
	if err != nil {
		t.Fatalf("createServer() error: %v", err)
	}
	if want := "failed to list registered tools; gitlab://tools is not served"; !logged(want) {
		t.Errorf("registration did not warn %q when its listing failed", want)
	}

	session := newInMemorySession(t, server)
	if _, readErr := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "gitlab://tools"}); readErr == nil {
		t.Error("tool manifest should be omitted when inspection fails")
	}
	if names, _ := listedNames(t, session); !slices.Contains(names, "gitlab_issue") {
		t.Errorf("tools/list = %v, want the meta tools registered before the listing failed", names)
	}
	if _, readErr := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "gitlab://guides/git-workflow"}); readErr != nil {
		t.Errorf("read gitlab://guides/git-workflow: %v; a failed listing should cost the manifest and nothing else", readErr)
	}
	if prompts, listErr := session.ListPrompts(t.Context(), nil); listErr != nil || len(prompts.Prompts) == 0 {
		t.Errorf("prompts/list = %v, %v; want the prompts served", prompts, listErr)
	}
}

// TestListRegisteredTools_ErrorPaths verifies defensive error wrapping for
// the in-memory MCP inspection helper a registration lists its own tools
// through, once, for the count it logs and the gitlab://tools manifest.
func TestListRegisteredTools_ErrorPaths(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "inspection-errors", Version: "0"}, nil)
	forcedErr := errors.New("forced failure")

	t.Run("server connect", func(t *testing.T) {
		replaceRegistrationHook(t, &connectInspectionServer, func(_ *mcp.Server, _ context.Context, _ mcp.Transport) (*mcp.ServerSession, error) {
			return nil, forcedErr
		})

		_, err := listRegisteredTools(server, "server-error")
		if err == nil || !strings.Contains(err.Error(), "server connect") {
			t.Fatalf("listRegisteredTools() error = %v, want server connect context", err)
		}
	})

	t.Run("client connect", func(t *testing.T) {
		replaceRegistrationHook(t, &connectInspectionClient, func(_ *mcp.Client, _ context.Context, _ mcp.Transport) (*mcp.ClientSession, error) {
			return nil, forcedErr
		})

		_, err := listRegisteredTools(server, "client-error")
		if err == nil || !strings.Contains(err.Error(), "client connect") {
			t.Fatalf("listRegisteredTools() error = %v, want client connect context", err)
		}
	})

	t.Run("list tools", func(t *testing.T) {
		replaceRegistrationHook(t, &listInspectionTools, func(_ *mcp.ClientSession, _ context.Context) (*mcp.ListToolsResult, error) {
			return nil, forcedErr
		})

		_, err := listRegisteredTools(server, "list-error")
		if err == nil || !strings.Contains(err.Error(), "list tools") {
			t.Fatalf("listRegisteredTools() error = %v, want list tools context", err)
		}
	})
}

// settleShapeRegistrations waits until no shape registration is running. The
// server never waits for the goroutine a registration runs on, so a test whose
// request is answered before the readiness gate (a refusal, a handshake) ends
// while the catalog is still being built. Left running, that registration
// races a later test that replaces a catalog hook it reads, and writes
// "registered dynamic toolset" into the default logger a later test has
// installed, which is how a test of the startup lines counted one too many.
//
// [serveHTTPInBackground] and [newTestShapedServerPool] therefore wait here
// before the test that started the server ends, and [replaceRegistrationHook]
// before it touches a hook. Loading the count is what orders a registration's
// reads before whatever the caller does next; waiting for its goroutine to
// vanish would not.
func settleShapeRegistrations(tb testing.TB) {
	tb.Helper()
	deadline := time.Now().Add(testCatalogBuildTimeout)
	for shapeRegistrationsRunning.Load() > 0 {
		if time.Now().After(deadline) {
			tb.Fatalf("a shape registration was still running after %s", testCatalogBuildTimeout)
		}
		time.Sleep(time.Millisecond)
	}
}

// serveHTTPInBackground runs [serveHTTPOn] over listener on a goroutine and
// returns the channel its result arrives on. The caller still stops the server
// through ctx and reads the channel; what this adds is the wait for the
// catalog registrations the server started, which outlive its shutdown. It
// runs after every cleanup the caller registers later, so a server stopped in
// a cleanup of its own is down by then.
func serveHTTPInBackground(tb testing.TB, ctx context.Context, cfg *config.Config, listener net.Listener) <-chan error {
	tb.Helper()
	tb.Cleanup(func() { settleShapeRegistrations(tb) })
	errCh := make(chan error, 1)
	go func() {
		errCh <- serveHTTPOn(ctx, cfg, listener.Addr().String(), listener, defaultHTTPIdleTimeout)
	}()
	return errCh
}

// awaitStdioStartup makes every stdio run the test starts wait for its whole
// startup before it returns. A client that leaves at once ends serving while
// the catalog is still being built, which no cancellation cuts short, and
// [runStdio] gives up on it after stdioStartupDrainTimeout. A cold individual
// surface takes longer than that under the race detector, and what is left
// running logs into whichever default logger the next test installs.
func awaitStdioStartup(t *testing.T) {
	t.Helper()
	original := stdioStartupDrainTimeout
	stdioStartupDrainTimeout = testCatalogBuildTimeout
	t.Cleanup(func() { stdioStartupDrainTimeout = original })
}

// replaceRegistrationHook sets *hook to replacement for the rest of the test
// and puts the original back when it ends, each only once no shape
// registration is running. Every hook a registration reads (the three catalog
// builds and the in-memory inspection the tool count and the manifest share) is
// replaced through it, so the replacement never races a registration an
// earlier test's server left running, nor the restore one this test's left.
func replaceRegistrationHook[T any](t *testing.T, hook *T, replacement T) {
	t.Helper()
	settleShapeRegistrations(t)
	original := *hook
	t.Cleanup(func() {
		settleShapeRegistrations(t)
		*hook = original
	})
	*hook = replacement
}

// failDynamicCatalog makes the dynamic catalog build fail for the test's
// duration and returns the error it fails with.
func failDynamicCatalog(t *testing.T, builds *atomic.Int64) error {
	t.Helper()
	forced := errors.New("forced catalog failure")
	replaceRegistrationHook(t, &buildDynamicCatalog, func(*gitlabclient.Client, *config.ServerConfig) (*actioncatalog.Catalog, tools.WithheldActions, error) {
		if builds != nil {
			builds.Add(1)
		}
		return nil, tools.WithheldActions{}, forced
	})
	return forced
}

// pipedStdin points os.Stdin at a pipe for the rest of the test and returns
// the write end, so a test can drive the stdio transport without reading the
// test runner's own stdin. The write end stays open unless the caller closes
// it, which is how a client hanging up is spelled here.
//
// The teardown order is the whole point of this helper, and it is not tidiness.
// [serveStdio] hands stdin to the SDK, which reads it on a goroutine of its own
// (mcp.newIOConn) and documents that goroutine as outliving the session,
// because a read already parked in the operating system cannot be interrupted
// portably: closing the session unblocks the SDK's own reader and leaves the
// operating-system read where it was. So when a test using stdin ends, there is
// a read parked on this pipe's read end.
//
// On Windows an os.Pipe is an anonymous pipe, which is synchronous and is not
// registered with the runtime poller, so os.(*File).Close ends in
// runtime_Semacquire (internal/poll.(*FD).Close) and waits for that read to let
// the descriptor go. The one thing meant to break it is the single CancelIoEx
// that Close issues, and a read which has taken the descriptor's read lock but
// has not yet reached ReadFile is not there to be cancelled: it then blocks on
// an empty pipe whose write end is still open, and the Close waiting for it
// never returns. That is issue 638, where the package timed out after thirty
// minutes with this test's cleanup in FD.Close and the SDK's reader in
// syscall.ReadFile on the same descriptor.
//
// Closing the write end first removes the precondition instead of racing it:
// with no write handle left, a read on the read end completes at once with
// ERROR_BROKEN_PIPE whether it was already parked or is issued afterwards, so
// the descriptor is free by the time the close that follows waits for it. Every
// site in this package that points os.Stdin at a pipe goes through here for
// that reason; one that closes the read end first is the same hang again.
func pipedStdin(t *testing.T) *os.File {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	original := os.Stdin
	os.Stdin = reader
	t.Cleanup(func() {
		os.Stdin = original
		releaseStdinPipe(writer, reader)
	})
	return writer
}

// releaseStdinPipe closes a stdin pipe in the one order that terminates on
// every platform: the write end first, so a read parked on the read end is
// ended by the hangup and lets the descriptor go, and only then the read end
// itself. See [pipedStdin] for what goes wrong when the two are swapped, and
// [TestReleaseStdinPipe_WithAReadParkedOnIt_Returns] for the property this
// holds.
func releaseStdinPipe(writer, reader *os.File) {
	_ = writer.Close()
	_ = reader.Close()
}

// heldOpenStdin points os.Stdin at a pipe whose write end stays open, so the
// SDK never reads EOF and only the server's own decisions can end a session.
func heldOpenStdin(t *testing.T) {
	t.Helper()
	pipedStdin(t)
}

// closedStdin points os.Stdin at a pipe whose write end is already closed, so
// the SDK reads EOF at once: a client that has exited, and also what keeps a
// test from reading the test runner's own stdin.
func closedStdin(t *testing.T) {
	t.Helper()
	_ = pipedStdin(t).Close()
}

// TestRunStdio_ClientAndShellFailures_AreReportedBeforeServing covers the two
// startup failures stdio mode reports before it ever answers a handshake: a
// GitLab client that cannot be built, and a server shell refused over a
// malformed description substitution. The first is forced through its seam,
// because the configuration already refuses every URL the client would; the
// second is the real parser refusing a real value.
func TestRunStdio_ClientAndShellFailures_AreReportedBeforeServing(t *testing.T) {
	gitlab := newMockGitLabServer(t)
	cases := []struct {
		name    string
		arrange func(t *testing.T)
		want    string
	}{
		{
			name: "the client cannot be built",
			arrange: func(t *testing.T) {
				t.Helper()
				original := newGitLabClient
				t.Cleanup(func() { newGitLabClient = original })
				newGitLabClient = func(*config.Config) (*gitlabclient.Client, error) {
					return nil, errors.New("forced client failure")
				}
			},
			want: "creating gitlab client: forced client failure",
		},
		{
			name:    "the shell refuses a malformed substitution",
			arrange: func(t *testing.T) { t.Helper(); t.Setenv(gatewaycompat.EnvVar, "=x") },
			want:    "creating MCP server",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GITLAB_URL", gitlab.URL)
			t.Setenv("GITLAB_TOKEN", testToken)
			t.Setenv("GITLAB_MCP_TOOL_SURFACE", config.ToolSurfaceDynamic)
			tc.arrange(t)

			err := runStdio(t.Context())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("runStdio() = %v, want an error carrying %q", err, tc.want)
			}
		})
	}
}

// TestRunStdio_ACatalogThatCannotBeBuilt_StopsTheServer covers what happens
// to a stdio session whose catalog fails to build while the handshake is
// already being answered: serving is cancelled rather than left holding every
// other method forever, and the startup error, not the shutdown it caused, is
// what runStdio returns. The client's pipe is held open so nothing but that
// decision can end the session.
func TestRunStdio_ACatalogThatCannotBeBuilt_StopsTheServer(t *testing.T) {
	gitlab := newMockGitLabServer(t)
	t.Setenv("GITLAB_URL", gitlab.URL)
	t.Setenv("GITLAB_TOKEN", testToken)
	t.Setenv("GITLAB_MCP_TOOL_SURFACE", config.ToolSurfaceDynamic)
	forced := failDynamicCatalog(t, nil)
	heldOpenStdin(t)

	done := make(chan error, 1)
	go func() { done <- runStdio(context.Background()) }()

	select {
	case err := <-done:
		if !errors.Is(err, forced) || !strings.Contains(err.Error(), "registering the tool catalog") {
			t.Errorf("runStdio() = %v, want the catalog failure wrapped as the startup error", err)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("runStdio kept serving after its catalog failed to build")
	}
}

// captureLogMessages installs a default logger that records every message at
// DEBUG and above, and returns a function reporting whether any recorded
// message contains the given text. The record is guarded by a mutex, so it
// is safe to consult while goroutines the test started are still logging,
// which a plain buffer is not.
func captureLogMessages(t *testing.T) func(substring string) bool {
	t.Helper()
	var mu sync.Mutex
	var messages []string
	capture := levelCapturingHandler{threshold: slog.LevelDebug, mu: &mu, messages: &messages}
	previous := slog.Default()
	slog.SetDefault(slog.New(capture))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return func(substring string) bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.ContainsFunc(messages, func(message string) bool { return strings.Contains(message, substring) })
	}
}

// TestRunStdio_StartupOutlivingTheClient_IsCutOffAtTheDrain covers the bound
// on the wait for startup work: a client that leaves while the catalog is
// still being built is not held for the whole build, only for the drain,
// which is shortened here below the build's own duration. The catalog build
// is the one piece of startup no cancellation cuts short, so the test then
// waits for that goroutine itself, so it cannot write into a later test's
// logger.
func TestRunStdio_StartupOutlivingTheClient_IsCutOffAtTheDrain(t *testing.T) {
	gitlab := newMockGitLabServer(t)
	t.Setenv("GITLAB_URL", gitlab.URL)
	t.Setenv("GITLAB_TOKEN", testToken)
	t.Setenv("GITLAB_MCP_TOOL_SURFACE", config.ToolSurfaceDynamic)
	restoreDrain := stdioStartupDrainTimeout
	stdioStartupDrainTimeout = time.Millisecond
	t.Cleanup(func() { stdioStartupDrainTimeout = restoreDrain })
	// Hold the startup work until serving has returned. The catalog is shared
	// per process, so a second build in this test binary is a cache hit that
	// finishes before the closed pipe is noticed; without the gate there is
	// nothing for the drain to find still running.
	release := make(chan struct{})
	restoreGate := stdioStartupGate
	stdioStartupGate = func(context.Context) { <-release }
	t.Cleanup(func() { stdioStartupGate = restoreGate })
	logged := captureLogMessages(t)

	// A closed pipe: EOF at once, so serving ends while the build is running.
	closedStdin(t)

	runErr := runStdio(context.Background())
	close(release)
	if runErr != nil {
		t.Fatalf("runStdio() = %v, want a clean stop when the client leaves", runErr)
	}
	if !logged("startup work had not finished when serving ended") {
		t.Error("runStdio returned without noting that startup was still running")
	}

	deadline := time.Now().Add(testCatalogBuildTimeout)
	for !logged("tool catalog ready") {
		if time.Now().After(deadline) {
			t.Fatal("the startup goroutine never finished its catalog build")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestRunStdio_AListingBeforeTheCatalogIsReady_WaitsForIt covers the gate on
// the connection a stdio client speaks over. The handshake is answered at
// once and the catalog is built behind it, so a tools/list the client sends
// meanwhile has to wait for the catalog rather than be answered with the
// tools registered so far, which is none. The build is held until the
// listing has been sent, so the only way it can list tools is by waiting.
func TestRunStdio_AListingBeforeTheCatalogIsReady_WaitsForIt(t *testing.T) {
	gitlab := newMockGitLabServer(t)
	t.Setenv("GITLAB_URL", gitlab.URL)
	t.Setenv("GITLAB_TOKEN", testToken)
	t.Setenv("GITLAB_MCP_TOOL_SURFACE", config.ToolSurfaceDynamic)
	release := make(chan struct{})
	restoreGate := stdioStartupGate
	stdioStartupGate = func(ctx context.Context) {
		select {
		case <-release:
		case <-ctx.Done():
		}
	}
	t.Cleanup(func() { stdioStartupGate = restoreGate })

	client := pipedStdin(t)
	responses, stopReading := stdoutLines(t)
	done := make(chan error, 1)
	go func() { done <- runStdio(t.Context()) }()

	// sequential: one session's handshake, written in the order the protocol requires
	for _, message := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
	} {
		if _, err := client.WriteString(message + "\n"); err != nil {
			t.Fatalf("writing to the server: %v", err)
		}
	}
	awaitResponse(t, responses, 1)
	close(release)
	listing := awaitResponse(t, responses, 2)

	var result struct {
		Result struct {
			Tools []json.RawMessage `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(listing), &result); err != nil {
		t.Fatalf("decode the listing %q: %v", listing, err)
	}
	if len(result.Result.Tools) == 0 {
		t.Errorf("tools/list sent during startup was answered with no tools: %s", listing)
	}

	_ = client.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("runStdio() = %v, want a clean stop when the client closes its pipe", err)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("runStdio did not return after the client closed its pipe")
	}
	stopReading()
}

// stdoutLines points os.Stdout at a pipe and delivers each line written to it,
// until the returned function restores os.Stdout and ends the reading.
func stdoutLines(t *testing.T) (lines <-chan string, stop func()) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	delivered := make(chan string, 64)
	go func() {
		defer close(delivered)
		scanner := bufio.NewScanner(reader)
		scanner.Buffer(make([]byte, 0, 64*1024), 16<<20)
		for scanner.Scan() {
			delivered <- scanner.Text()
		}
	}()
	original := os.Stdout
	os.Stdout = writer
	var once sync.Once
	stop = func() {
		once.Do(func() {
			os.Stdout = original
			// Closing the write end is what ends the reading, which then
			// closes the channel this drains.
			_ = writer.Close()
			for range delivered {
				// Discard what was still buffered: the reading goroutine
				// can only finish, and close the channel, once it is taken.
			}
			_ = reader.Close()
		})
	}
	t.Cleanup(stop)
	return delivered, stop
}

// awaitResponse returns the first JSON-RPC response carrying id, skipping
// anything else the server writes in between. Its bound is a registration's,
// because a listing sent during startup is held until the catalog is
// registered.
func awaitResponse(t *testing.T, lines <-chan string, id int) string {
	t.Helper()
	timeout := time.After(testCatalogBuildTimeout)
	for {
		select {
		case line := <-lines:
			var envelope struct {
				ID json.RawMessage `json:"id"`
			}
			if json.Unmarshal([]byte(line), &envelope) == nil && string(envelope.ID) == strconv.Itoa(id) {
				return line
			}
		case <-timeout:
			t.Fatalf("no response with id %d arrived", id)
		}
	}
}

// TestRunStdio_ASignalDuringStartup_IsAStopRatherThanAFailure covers the one
// outcome of the startup work that is deliberately not reported. A signal
// cancels the startup work along with serving, and the error that produces
// describes the shutdown rather than anything wrong with the build: a stop the
// operator asked for has to leave with a clean status, not as a failed unit.
// The startup is held until the signal and then fails, so the only thing
// separating the two answers is whether the signal is what ended serving.
//
// The failure is still logged, and by the time runStdio returns: its caller
// shuts telemetry down next, so a line the startup wrote afterwards would be
// lost there. The logger takes its time over that line, so a return that did
// not wait for it is seen.
func TestRunStdio_ASignalDuringStartup_IsAStopRatherThanAFailure(t *testing.T) {
	const failure = "the tool catalog could not be built"
	var mu sync.Mutex
	var messages []string
	previous := slog.Default()
	slog.SetDefault(slog.New(slowLineHandler{
		threshold: slog.LevelDebug, mu: &mu, messages: &messages, slow: failure,
	}))
	t.Cleanup(func() { slog.SetDefault(previous) })
	gitlab := newMockGitLabServer(t)
	t.Setenv("GITLAB_URL", gitlab.URL)
	t.Setenv("GITLAB_TOKEN", testToken)
	t.Setenv("GITLAB_MCP_TOOL_SURFACE", config.ToolSurfaceDynamic)
	failDynamicCatalog(t, nil)
	heldOpenStdin(t)
	restoreGate := stdioStartupGate
	stdioStartupGate = func(ctx context.Context) { <-ctx.Done() }
	t.Cleanup(func() { stdioStartupGate = restoreGate })

	ctx, sendSignal := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runStdio(ctx) }()
	sendSignal()

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("runStdio() = %v, want nil: the startup failed because the signal cancelled it", err)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("runStdio did not return after the signal")
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(messages, failure) {
		t.Errorf("runStdio returned before its startup logged %q; logged so far: %q", failure, messages)
	}
}

// slowLineHandler is a [levelCapturingHandler] that holds one message before
// recording it, so code that returns without waiting for the goroutine
// logging it is caught every time rather than when the scheduler allows.
type slowLineHandler struct {
	levelCapturingHandler
	slow string
}

// Handle records the message, after a pause when it is the slow one.
func (h slowLineHandler) Handle(ctx context.Context, record slog.Record) error {
	if record.Message == h.slow {
		time.Sleep(100 * time.Millisecond)
	}
	return h.levelCapturingHandler.Handle(ctx, record)
}

// TestServeHTTP_APooledCatalogThatCannotBeBuilt_IsEvicted covers the same
// failure on the wire: the request that triggered the build is answered with
// a retry-able refusal rather than an empty catalog, and the next request for
// the same credential builds again instead of finding the poisoned entry
// cached.
//
// Which of two refusals it is depends on whether the pool adopted the entry
// before the registration failed. Adopted, the request is bound and waits in
// the readiness gate, which tells it the catalog was not built. Not adopted,
// because the failed shape was already forgotten, the request reaches the
// server bound to no credential, and on a shared server an unattributed
// tools/list is refused as such before anything counts it (issue 953). Both
// ask for the retry this test exists to prove rebuilds.
func TestServeHTTP_APooledCatalogThatCannotBeBuilt_IsEvicted(t *testing.T) {
	var builds atomic.Int64
	failDynamicCatalog(t, &builds)
	gitlab := newMockGitLabServer(t)
	addr, shutdown := startStatelessServeHTTP(t, statelessTestConfig(gitlab.URL, true))
	defer shutdown()

	for attempt := range 2 {
		resp := postStatelessJSONRPC(t, addr, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		body := readAndCloseBody(t, resp)
		if !strings.Contains(body, "retry it") && !strings.Contains(body, toolutil.UnattributedRequestMessage) {
			t.Errorf("request %d = %d %q, want the catalog refusal or the unattributed one, each asking for a retry",
				attempt, resp.StatusCode, body)
		}
	}
	if builds.Load() != 2 {
		t.Errorf("the catalog was built %d time(s) for two requests, want 2: a failed entry must be evicted, not cached", builds.Load())
	}
}

// TestServeHTTP_AShellThatCannotBeBuilt_IsAnsweredUnavailable covers the
// pool factory refusing to build a shell at all, which a malformed
// description substitution does when the listener was brought up without
// runHTTP's startup validation in front of it. The request is answered as an
// upstream failure rather than served from nothing, and the reason stays
// out of the response.
func TestServeHTTP_AShellThatCannotBeBuilt_IsAnsweredUnavailable(t *testing.T) {
	t.Setenv(gatewaycompat.EnvVar, "=x")
	gitlab := newMockGitLabServer(t)
	addr, shutdown := startStatelessServeHTTP(t, statelessTestConfig(gitlab.URL, true))
	defer shutdown()

	resp := postStatelessJSONRPC(t, addr, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	body := readAndCloseBody(t, resp)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d: %s", resp.StatusCode, http.StatusServiceUnavailable, body)
	}
	if strings.Contains(body, gatewaycompat.EnvVar) {
		t.Errorf("body = %q leaks the deployment's configuration to the client", body)
	}
}

// TestCreateServer_ARegistrationFailure_IsReturned covers the two callers
// that want a finished server and get a failure instead: createServer itself,
// and the server card built on top of it.
func TestCreateServer_ARegistrationFailure_IsReturned(t *testing.T) {
	forced := failDynamicCatalog(t, nil)
	client := newMockGitLabClient(t)

	if _, err := createServer(t.Context(), client, &config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic}); !errors.Is(err, forced) {
		t.Errorf("createServer() error = %v, want the registration failure", err)
	}

	gitlab := newMockGitLabServer(t)
	_, cardErr := buildServerCard(t.Context(), &config.Config{GitLabURL: gitlab.URL, ToolSurface: config.ToolSurfaceDynamic})
	if !errors.Is(cardErr, forced) || !strings.Contains(cardErr.Error(), "creating server-card MCP server") {
		t.Errorf("buildServerCard() error = %v, want the registration failure named as the card server's", cardErr)
	}
}

// TestRegisterConfiguredToolSurfaceWithCatalog_BuildFailures_AreReported
// covers each surface's answer to a catalog it cannot build: all three
// refuse, naming the surface. The meta surface used to warn and register an
// empty catalog instead, which handed a client a server whose meta-tools were
// all missing and whose log said why only once; the shared catalog reports
// the failure to the entry that needs it.
func TestRegisterConfiguredToolSurfaceWithCatalog_BuildFailures_AreReported(t *testing.T) {
	client := newMockGitLabClient(t)
	cases := []struct {
		name    string
		surface string
		// arrange makes the surface's catalog fail and returns the failure.
		arrange func(t *testing.T) error
		wantErr string
	}{
		{
			name:    "dynamic refuses",
			surface: config.ToolSurfaceDynamic,
			arrange: func(t *testing.T) error { t.Helper(); return failDynamicCatalog(t, nil) },
			wantErr: "build dynamic action catalog",
		},
		{
			name:    "individual refuses",
			surface: config.ToolSurfaceIndividual,
			arrange: func(t *testing.T) error {
				t.Helper()
				forced := errors.New("forced catalog failure")
				replaceRegistrationHook(t, &sharedIndividualCatalog, func(*gitlabclient.Client, *config.ServerConfig) (*actioncatalog.Catalog, []string, error) {
					return nil, nil, fmt.Errorf("build individual action catalog: %w", forced)
				})
				return forced
			},
			wantErr: "build individual action catalog",
		},
		{
			name:    "meta refuses",
			surface: config.ToolSurfaceMeta,
			arrange: func(t *testing.T) error {
				t.Helper()
				forced := errors.New("forced catalog failure")
				replaceRegistrationHook(t, &sharedMetaCatalog, func(*gitlabclient.Client, *config.ServerConfig) (*actioncatalog.Catalog, tools.WithheldActions, error) {
					return nil, tools.WithheldActions{}, fmt.Errorf("filter meta action catalog: %w", forced)
				})
				return forced
			},
			wantErr: "filter meta action catalog",
		},
		{
			// The names a call naming a withheld action is matched by are
			// part of what a meta server answers from (issue 1282), so a
			// failure to index them fails the registration rather than leave
			// that call answered as a value outside the tool's enum.
			name:    "meta refuses without its action names",
			surface: config.ToolSurfaceMeta,
			arrange: func(t *testing.T) error {
				t.Helper()
				forced := errors.New("forced index failure")
				replaceRegistrationHook(t, &metaActionKeys, func(bool, edition.Tier, edition.Build) (map[string]map[string]string, error) {
					return nil, fmt.Errorf("index the meta action names: %w", forced)
				})
				return forced
			},
			wantErr: "index the meta action names",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			forced := tc.arrange(t)
			server := mcp.NewServer(&mcp.Implementation{Name: "surface", Version: "0"}, nil)
			cfg := &config.ServerConfig{ToolSurface: tc.surface}

			_, err := registerConfiguredToolSurfaceWithCatalog(server, client, cfg, tc.surface, nil)

			if !errors.Is(err, forced) || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %v, want the forced failure carrying %q", err, tc.wantErr)
			}
		})
	}
}

// TestDoToolSearch_ACatalogThatCannotBeBuilt_IsReported covers the search
// refusing over a catalog it cannot assemble, at either of the two steps that
// build one. The surface no longer changes which catalog is built, so both
// cases run on the default one.
func TestDoToolSearch_ACatalogThatCannotBeBuilt_IsReported(t *testing.T) {
	forced := errors.New("forced catalog failure")
	cases := []struct {
		name    string
		surface string
		arrange func(t *testing.T)
		want    string
	}{
		{
			name:    "the action catalog fails to build",
			surface: config.ToolSurfaceDynamic,
			arrange: func(t *testing.T) {
				t.Helper()
				original := buildActionCatalog
				t.Cleanup(func() { buildActionCatalog = original })
				buildActionCatalog = func(*gitlabclient.Client, tools.ActionCatalogOptions) (*actioncatalog.Catalog, error) {
					return nil, forced
				}
			},
			want: "build action catalog",
		},
		{
			name:    "the standalone actions fail to join it",
			surface: config.ToolSurfaceMeta,
			arrange: func(t *testing.T) {
				t.Helper()
				original := addStandaloneCatalog
				t.Cleanup(func() { addStandaloneCatalog = original })
				addStandaloneCatalog = func(*actioncatalog.Catalog, *gitlabclient.Client, dynamictools.StandaloneOptions) (*actioncatalog.Catalog, error) {
					return nil, forced
				}
			},
			want: "add standalone dynamic actions",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.arrange(t)
			err := doToolSearch("issue", tc.surface, edition.Free)
			if !errors.Is(err, forced) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("doToolSearch() = %v, want %q wrapping the forced failure", err, tc.want)
			}
		})
	}
}

// inspectionFailures are the three in-memory steps every catalog inspection
// takes, each made to fail through its seam, with the wording the caller
// under test must attach.
func inspectionFailures(t *testing.T, forced error) []struct {
	name    string
	arrange func(t *testing.T)
} {
	t.Helper()
	return []struct {
		name    string
		arrange func(t *testing.T)
	}{
		{name: "server connect", arrange: func(t *testing.T) {
			t.Helper()
			replaceRegistrationHook(t, &connectInspectionServer, func(*mcp.Server, context.Context, mcp.Transport) (*mcp.ServerSession, error) {
				return nil, forced
			})
		}},
		{name: "client connect", arrange: func(t *testing.T) {
			t.Helper()
			replaceRegistrationHook(t, &connectInspectionClient, func(*mcp.Client, context.Context, mcp.Transport) (*mcp.ClientSession, error) {
				return nil, forced
			})
		}},
		{name: "list tools", arrange: func(t *testing.T) {
			t.Helper()
			replaceRegistrationHook(t, &listInspectionTools, func(*mcp.ClientSession, context.Context) (*mcp.ListToolsResult, error) {
				return nil, forced
			})
		}},
	}
}

// TestBuildServerCard_InMemoryFailures_AreWrapped covers the card builder's
// session failing at each of its six steps, each named in the error so the
// 503 the endpoint answers with can be traced to the listing that failed.
func TestBuildServerCard_InMemoryFailures_AreWrapped(t *testing.T) {
	forced := errors.New("forced inspection failure")
	gitlab := newMockGitLabServer(t)
	cfg := &config.Config{GitLabURL: gitlab.URL, ToolSurface: config.ToolSurfaceDynamic, CapabilitySurface: config.CapabilitySurfaceFull}

	cases := inspectionFailures(t, forced)
	cases = append(cases,
		struct {
			name    string
			arrange func(t *testing.T)
		}{name: "list resources", arrange: func(t *testing.T) {
			t.Helper()
			original := listInspectionResources
			t.Cleanup(func() { listInspectionResources = original })
			listInspectionResources = func(*mcp.ClientSession, context.Context) (*mcp.ListResourcesResult, error) {
				return nil, forced
			}
		}},
		struct {
			name    string
			arrange func(t *testing.T)
		}{name: "list resource templates", arrange: func(t *testing.T) {
			t.Helper()
			original := listInspectionResourceTemplates
			t.Cleanup(func() { listInspectionResourceTemplates = original })
			listInspectionResourceTemplates = func(*mcp.ClientSession, context.Context) (*mcp.ListResourceTemplatesResult, error) {
				return nil, forced
			}
		}},
		struct {
			name    string
			arrange func(t *testing.T)
		}{name: "list prompts", arrange: func(t *testing.T) {
			t.Helper()
			original := listInspectionPrompts
			t.Cleanup(func() { listInspectionPrompts = original })
			listInspectionPrompts = func(*mcp.ClientSession, context.Context) (*mcp.ListPromptsResult, error) {
				return nil, forced
			}
		}},
	)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.arrange(t)
			// A registration's bound: buildServerCard registers a whole
			// server before it opens the session these failures are in.
			err := buildServerCardWithin(t, cfg, testCatalogBuildTimeout)
			if !errors.Is(err, forced) || !strings.Contains(err.Error(), tc.name) {
				t.Errorf("buildServerCard() = %v, want the %s failure named", err, tc.name)
			}
		})
	}
}

// buildServerCardWithin runs buildServerCard and fails the test if it has not
// returned within bound. A builder that carried on past a failed server
// connect would hand its client an in-memory pipe nobody reads, and a write
// to that pipe waits forever whatever its context says; unbounded, the test
// would sit there until the package timeout and report that instead of the
// step that was not stopped at.
func buildServerCardWithin(t *testing.T, cfg *config.Config, bound time.Duration) error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := buildServerCard(t.Context(), cfg)
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(bound):
		t.Fatalf("buildServerCard did not return within %s", bound)
		return nil
	}
}

// TestNewDepthLimitedBody_ADisabledLimit_PassesTheBodyThrough pins that a
// zero or negative ceiling means no wrapper at all rather than a wrapper that
// refuses everything, and that a body already refused keeps refusing on every
// later read instead of handing the decoder the rest of a document it was
// told not to have.
func TestNewDepthLimitedBody_ADisabledLimit_PassesTheBodyThrough(t *testing.T) {
	t.Parallel()

	body := io.NopCloser(strings.NewReader(`{"a":[[[1]]]}`))
	for _, limit := range []int{0, -1} {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			t.Parallel()
			if newDepthLimitedBody(body, limit) != body {
				t.Errorf("newDepthLimitedBody(limit=%d) wrapped the body, want it returned unchanged", limit)
			}
		})
	}

	limited := newDepthLimitedBody(io.NopCloser(strings.NewReader(`[[[[1]]]]`)), 2)
	buf := make([]byte, 64)
	if _, err := limited.Read(buf); err == nil {
		t.Fatal("a body nested past the ceiling was read without a refusal")
	}
	if _, err := limited.Read(buf); err == nil || !strings.Contains(err.Error(), "deeper than 2 levels") {
		t.Errorf("a second read after the refusal returned %v, want the same refusal", err)
	}
	if closeErr := limited.Close(); closeErr != nil {
		t.Errorf("Close() = %v, want nil", closeErr)
	}
}

// TestTransportFailureBudget_ExistsOnlyWithATrustedHeader pins the shape the
// gates rely on: without a trusted proxy header the primary key is already the
// transport source, so a second budget over the same string would only halve
// it, and nil is what "no second budget" looks like.
func TestTransportFailureBudget_ExistsOnlyWithATrustedHeader(t *testing.T) {
	t.Parallel()
	if budget := transportFailureBudget(&config.Config{TrustedProxyHeader: "  "}); budget != nil {
		t.Errorf("transportFailureBudget(blank) = %+v, want nil", budget)
	}
	budget := transportFailureBudget(&config.Config{
		TrustedProxyHeader: "X-Forwarded-For",
		AuthFailureWindow:  config.DefaultAuthFailureWindow,
	})
	if budget == nil || budget.rateLimiter() == nil {
		t.Fatal("transportFailureBudget(header) = nil, want a budget with a limiter behind it")
	}
}

// TestTransportFailureBudget_BlocksForItsOwnWindow covers the window the
// secondary budget's limiter is built with. The fast budget may be switched
// off with a zero window, and this one must not inherit that zero: a limiter
// whose window is zero forgets each failure the instant it is recorded, so it
// would never block the header rotation it exists to catch. A positive window
// is the operator's and is used as given.
func TestTransportFailureBudget_BlocksForItsOwnWindow(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		window     time.Duration
		wantAtMost time.Duration
		wantAbove  time.Duration
	}{
		{name: "a zero window takes the default", window: 0, wantAtMost: config.DefaultAuthFailureWindow, wantAbove: config.DefaultAuthFailureWindow - time.Minute/2},
		{name: "a negative window takes the default", window: -time.Second, wantAtMost: config.DefaultAuthFailureWindow, wantAbove: config.DefaultAuthFailureWindow - time.Minute/2},
		{name: "a configured window is kept", window: 3 * time.Minute, wantAtMost: 3 * time.Minute, wantAbove: 2 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			budget := transportFailureBudget(&config.Config{TrustedProxyHeader: "X-Forwarded-For", AuthFailureWindow: tc.window})
			limiter := budget.rateLimiter()
			for range transportFailureLimit {
				limiter.RecordFailure("203.0.113.9")
			}

			blocked, remaining := limiter.BlockedFor("203.0.113.9")

			if !blocked || remaining > tc.wantAtMost || remaining <= tc.wantAbove {
				t.Errorf("BlockedFor = %t, %s; want blocked for more than %s and at most %s", blocked, remaining, tc.wantAbove, tc.wantAtMost)
			}
		})
	}
}

// TestLoggedHeaderPrefix_KeepsAValueUpToTheBoundWhole covers the bound on a
// caller-supplied header written to the log before anybody is authenticated:
// a value of exactly the bound is logged as it is, and one byte more is cut
// to the bound and marked as cut.
func TestLoggedHeaderPrefix_KeepsAValueUpToTheBoundWhole(t *testing.T) {
	t.Parallel()
	atBound := strings.Repeat("a", loggedHeaderPrefixBytes)
	if got := loggedHeaderPrefix(atBound); got != atBound {
		t.Errorf("a %d-byte value logged as %q, want it whole", loggedHeaderPrefixBytes, got)
	}
	if got := loggedHeaderPrefix(atBound + "b"); got != atBound+"..." {
		t.Errorf("a %d-byte value logged as %q, want the first %d bytes and ...", loggedHeaderPrefixBytes+1, got, loggedHeaderPrefixBytes)
	}
}

// TestWriteUnsupportedProtocolVersion_LogsAResponseTheClientNeverReceived
// covers the write failing under the refusal, where the status is already on
// the wire and the log line is the only trace of what was lost.
func TestWriteUnsupportedProtocolVersion_LogsAResponseTheClientNeverReceived(t *testing.T) {
	logged := testutil.CaptureSlog(t)
	rec := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(`{"id":3}`))

	writeUnsupportedProtocolVersion(brokenResponseWriter{rec}, r, []string{"2025-11-25"}, "1999-01-01")

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d committed before the body failed", rec.Code, http.StatusBadRequest)
	}
	if !strings.Contains(logged.String(), "failed to write unsupported-protocol-version response") {
		t.Errorf("log = %q, want the lost response reported", logged.String())
	}
}

// TestStartPeriodicCleanup_RunsOnEveryTickUntilTheContextEnds covers the
// sweep loop itself, which at its production interval of five minutes no test
// would ever see tick: the cleanup runs on each tick and stops running once
// the context ends.
func TestStartPeriodicCleanup_RunsOnEveryTickUntilTheContextEnds(t *testing.T) {
	restore := periodicCleanupInterval
	periodicCleanupInterval = time.Millisecond
	t.Cleanup(func() { periodicCleanupInterval = restore })

	var ticks atomic.Int64
	ctx, cancel := context.WithCancel(t.Context())
	startPeriodicCleanup(ctx, func() { ticks.Add(1) })

	deadline := time.Now().Add(testHTTPLivenessTimeout)
	for ticks.Load() < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("cleanup ran %d time(s) at a 1ms interval, want at least 3", ticks.Load())
		}
		time.Sleep(time.Millisecond)
	}
	cancel()

	// Once the loop has noticed the cancellation the count stops moving.
	var settled int64
	for range 50 {
		settled = ticks.Load()
		time.Sleep(5 * time.Millisecond)
		if ticks.Load() == settled {
			return
		}
	}
	t.Error("cleanup kept running after its context ended")
}

// TestRegisterMCPHandlers_SweepEachExpiringTableTheyBuild covers which tables
// of recorded failures get a sweep. A table a caller never comes back to is
// never read again, so without its sweep it keeps every entry for good; a
// budget the operator turned off builds no table and must start no loop,
// since a loop over nothing is a goroutine for the life of the process. The
// oauth mode sweeps its token cache and its rejected-token cache whatever the
// budgets are, and says once at startup when it admits only pinned
// applications. The legacy mode sweeps its own rejected-token structure
// whatever the budgets are too: it remembers the credentials GitLab accepted
// and refused the permission to read their own user, which no budget charges
// and so no budget's table ever sees. Both modes sweep the /48 aggregate's
// table whatever the operator's budgets are, since its limit is the
// register's and turning another budget off does not turn it off (AUB-006).
func TestRegisterMCPHandlers_SweepEachExpiringTableTheyBuild(t *testing.T) {
	for _, tc := range []struct {
		name      string
		oauth     bool
		budgets   bool
		pinned    bool
		wantLoops int
	}{
		{name: "legacy with every budget off", wantLoops: 2},
		{name: "legacy with every budget on", budgets: true, wantLoops: 5},
		{name: "oauth with every budget off", oauth: true, wantLoops: 3},
		{name: "oauth with every budget on and applications pinned", oauth: true, budgets: true, pinned: true, wantLoops: 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := sweepTestConfig(tc.oauth, tc.budgets, tc.pinned)
			logged := captureLogMessages(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			self := currentGoroutineID()
			pool := newGateTestPool(t, okFactory, cfg.GitLabURL)
			binding := poolBinding{credentials: &credentialStates{}, sessions: newSessionOwners(false)}

			if tc.oauth {
				registerOAuthMCPHandlers(ctx, cfg, "", pool, binding, http.NewServeMux())
			} else {
				registerLegacyMCPHandlers(ctx, cfg, pool, binding, http.NewServeMux())
			}
			loops := cleanupLoopsStartedBy(self)
			cancel()

			if loops != tc.wantLoops {
				t.Errorf("sweep loops started = %d, want %d", loops, tc.wantLoops)
			}
			if noted := logged("admitting only tokens issued to the pinned OAuth applications"); noted != tc.pinned {
				t.Errorf("pinned-applications note logged = %t, want %t", noted, tc.pinned)
			}
			waitForCleanupLoopsToEnd(t, self)
		})
	}
}

// sweepTestConfig is the deployment the sweep test registers handlers for:
// legacy or oauth, with every authentication budget off or on, and with or
// without pinned OAuth applications.
func sweepTestConfig(oauthMode, budgets, pinned bool) *config.Config {
	cfg := &config.Config{
		GitLabURL:     "https://gitlab.example.com",
		Tier:          edition.Free,
		TierExplicit:  true,
		IgnoreScopes:  true,
		Stateless:     true,
		AuthMode:      config.AuthModeLegacy,
		PublicURL:     "https://mcp.example.com",
		OAuthCacheTTL: config.DefaultOAuthCacheTTL,
	}
	if oauthMode {
		cfg.AuthMode = config.AuthModeOAuth
	}
	if budgets {
		cfg.AuthFailureLimit, cfg.AuthFailureWindow = 10, time.Minute
		cfg.AuthDistinctTokenLimit, cfg.AuthDistinctWindow = 50, 10*time.Minute
		cfg.TrustedProxyHeader, cfg.TrustedProxies = "X-Forwarded-For", []string{"127.0.0.1"}
	}
	if pinned {
		cfg.OAuthClientUIDs = []string{"pinned-application-uid"}
	}
	return cfg
}

// waitForCleanupLoopsToEnd fails the test unless every sweep loop the given
// goroutine started ends once its context has.
func waitForCleanupLoopsToEnd(t *testing.T, goroutineID string) {
	t.Helper()
	deadline := time.Now().Add(testHTTPLivenessTimeout)
	for cleanupLoopsStartedBy(goroutineID) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("a sweep loop outlived its context")
		}
		time.Sleep(time.Millisecond)
	}
}

// currentGoroutineID returns the id the runtime prints for the calling
// goroutine, which is how a stack dump names the goroutine that started
// another.
func currentGoroutineID() string {
	buf := make([]byte, 64)
	fields := strings.Fields(string(buf[:runtime.Stack(buf, false)]))
	return fields[1]
}

// cleanupLoopsStartedBy counts the sweep loops startPeriodicCleanup started
// from the given goroutine that are still running. Naming the starting
// goroutine keeps loops another test left behind out of the count. The
// package is matched by the function's name alone, since a test binary names
// this package by its import path rather than as main.
func cleanupLoopsStartedBy(goroutineID string) int {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	return strings.Count(string(buf), ".startPeriodicCleanup in goroutine "+goroutineID+"\n")
}

// TestPrepareStdioCatalog_ResolvesWhatStartupNeedsBeforeOpeningTheGate covers
// the stdio startup work against a reachable GitLab, which the main-level test
// cannot see because its client closes the pipe before the first request
// returns: the identity is published, the tier is detected rather than
// pinned, and the gate opens only once the catalog is registered. The second
// case is an instance that answers the version and refuses the user lookup,
// which still verifies the connection and starts without an identity.
func TestPrepareStdioCatalog_ResolvesWhatStartupNeedsBeforeOpeningTheGate(t *testing.T) {
	cases := []struct {
		name         string
		userStatus   int
		wantIdentity bool
	}{
		{name: "the user is resolved", userStatus: http.StatusOK, wantIdentity: true},
		{name: "the user lookup fails", userStatus: http.StatusInternalServerError, wantIdentity: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gitlab := stdioStartupGitLab(t, tc.userStatus)
			cfg := &config.Config{
				GitLabURL:      gitlab.URL,
				GitLabToken:    testToken,
				ToolSurface:    config.ToolSurfaceDynamic,
				DisableRetries: true,
			}
			client, err := gitlabclient.NewClient(cfg)
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}
			serverCfg := cfg.ServerConfig()
			shell, err := newServerShell(t.Context(), client, serverCfg, withTransport(mcpotel.TransportPipe))
			if err != nil {
				t.Fatalf("newServerShell: %v", err)
			}
			identity := &deferredIdentity{}

			if prepErr := prepareStdioCatalog(t.Context(), client, cfg, serverCfg, shell, identity); prepErr != nil {
				t.Fatalf("prepareStdioCatalog: %v", prepErr)
			}

			if !shell.gate.isReady() {
				t.Error("the readiness gate is still shut after the catalog was registered")
			}
			if serverCfg.Tier != edition.Free {
				t.Errorf("tier = %s, want free detected from an instance with no license endpoint", serverCfg.Tier)
			}
			assertStartupIdentity(t, identity.resolved.Load(), tc.wantIdentity)
		})
	}
}

// TestPrepareStdioCatalog_APinnedTier_IsUsedWithoutAskingTheInstance covers
// the other side of the tier decision: a tier the operator pinned is used
// verbatim and the instance's license is never read, even on an instance that
// answers every request. The license names a third tier, so the detected case
// beside it proves the fixture's license is the one detection reads and the
// pinned case is not passing for want of one. The tier is held in the client
// as well as in the server configuration, since the handlers that choose an
// Enterprise document at call time read the client's copy.
//
// The version endpoint reports an enterprise instance, as a real Enterprise
// Edition does, because the connectivity check that reads it sets the
// client's tier from that flag to Premium. Without it the client would hold
// the pinned tier from its construction alone, and the fixture could not tell
// a startup that restores the pin after that check from one that leaves the
// flag's Premium in place.
func TestPrepareStdioCatalog_APinnedTier_IsUsedWithoutAskingTheInstance(t *testing.T) {
	cases := []struct {
		name       string
		pinned     bool
		want       edition.Tier
		wantAsking bool
	}{
		{name: "pinned", pinned: true, want: edition.Ultimate},
		{name: "detected", want: edition.Premium, wantAsking: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var licenseReads atomic.Int64
			gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v4/version":
					testutil.RespondJSON(w, http.StatusOK, `{"version":"17.0.0-ee","revision":"abc","enterprise":true}`)
				case "/api/v4/user":
					testutil.RespondJSON(w, http.StatusOK, `{"id":42,"username":"testuser"}`)
				case "/api/v4/license":
					licenseReads.Add(1)
					testutil.RespondJSON(w, http.StatusOK, `{"plan":"premium"}`)
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(gitlab.Close)
			cfg := &config.Config{
				GitLabURL:      gitlab.URL,
				GitLabToken:    testToken,
				ToolSurface:    config.ToolSurfaceDynamic,
				Tier:           edition.Ultimate,
				TierExplicit:   tc.pinned,
				IgnoreScopes:   true,
				DisableRetries: true,
			}
			client, err := gitlabclient.NewClient(cfg)
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}
			serverCfg := cfg.ServerConfig()
			shell, err := newServerShell(t.Context(), client, serverCfg, withTransport(mcpotel.TransportPipe))
			if err != nil {
				t.Fatalf("newServerShell: %v", err)
			}

			if prepErr := prepareStdioCatalog(t.Context(), client, cfg, serverCfg, shell, &deferredIdentity{}); prepErr != nil {
				t.Fatalf("prepareStdioCatalog: %v", prepErr)
			}

			if serverCfg.Tier != tc.want {
				t.Errorf("tier = %s, want %s", serverCfg.Tier, tc.want)
			}
			// The client carries the tier too, and it is the copy the
			// handlers that pick an Enterprise document at call time read.
			if got := client.Tier(); got != tc.want {
				t.Errorf("client tier = %s, want %s", got, tc.want)
			}
			if asked := licenseReads.Load() > 0; asked != tc.wantAsking {
				t.Errorf("license read = %t, want %t", asked, tc.wantAsking)
			}
		})
	}
}

// TestPrepareStdioCatalog_APinnedTier_SurvivesADegradedStart covers the path
// issue 1016 found. A stdio start that cannot reach GitLab registers the
// catalog for the pinned tier and arms a lazy re-initialization, and that
// re-initialization, once GitLab answers, probes the edition. The probe used to
// replace the pin with Premium, so the two handlers that pick an Enterprise
// document at call time answered for a tier the catalog was not built for.
func TestPrepareStdioCatalog_APinnedTier_SurvivesADegradedStart(t *testing.T) {
	var up atomic.Bool
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path != "/api/v4/version" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"version":"19.4.1-ee","revision":"abc","enterprise":true}`)
	}))
	t.Cleanup(gitlab.Close)
	cfg := &config.Config{
		GitLabURL:      gitlab.URL,
		GitLabToken:    testToken,
		ToolSurface:    config.ToolSurfaceDynamic,
		Tier:           edition.Ultimate,
		TierExplicit:   true,
		IgnoreScopes:   true,
		DisableRetries: true,
	}
	client, serverCfg, shell := newStdioStartupShell(t, cfg)

	if prepErr := prepareStdioCatalog(t.Context(), client, cfg, serverCfg, shell, &deferredIdentity{}); prepErr != nil {
		t.Fatalf("prepareStdioCatalog: %v", prepErr)
	}
	if client.IsInitialized() {
		t.Fatal("startup initialized against an unreachable GitLab, so the lazy path this test is about never ran")
	}

	up.Store(true)
	client.EnsureInitialized(t.Context())

	if !client.IsInitialized() {
		t.Fatal("the lazy re-initialization did not run once GitLab answered")
	}
	if got := client.Tier(); got != edition.Ultimate {
		t.Errorf("client tier after the lazy re-initialization = %s, want the pinned %s", got, edition.Ultimate)
	}
	if serverCfg.Tier != edition.Ultimate {
		t.Errorf("catalog tier = %s, want the pinned %s", serverCfg.Tier, edition.Ultimate)
	}
}

// stdioProvisionalTierMessage opens the line a stdio start writes when the
// tier it detected is provisional.
const stdioProvisionalTierMessage = "the stdio process serves this provisional licensing tier and asks it again"

// TestPrepareStdioCatalog_AProvisionalTier_IsServedAndWarnedAboutOnce covers
// what a stdio start does with the tier probe's verdict (issue 1782). A step
// GitLab did not answer, here the license read answering 502, leaves the tier
// provisional: the catalog is built for the best tier known so far, the
// namespaces' plan when they name one, and one WARN tells the operator the
// process asks the tier again until a probe resolves it, moving the catalog in
// place, and that GITLAB_MCP_TIER pins it, with the tier and the step left
// unread (issue 1822 removed the restart advice). A
// tier every step answered, refused or not, is served without that warning,
// so the warning is the probe's verdict and not the tier's value: the two
// Premium cases differ only in whether the license was answered.
func TestPrepareStdioCatalog_AProvisionalTier_IsServedAndWarnedAboutOnce(t *testing.T) {
	cases := []struct {
		name          string
		licenseStatus int
		namespaces    string
		wantTier      edition.Tier
		wantWarning   bool
	}{
		{
			name: "a license GitLab did not answer and no paid namespace", licenseStatus: http.StatusBadGateway,
			namespaces: `[]`, wantTier: edition.Free, wantWarning: true,
		},
		{
			name: "a license GitLab did not answer and a premium namespace", licenseStatus: http.StatusBadGateway,
			namespaces: `[{"id":1,"full_path":"paid-group","plan":"premium"}]`, wantTier: edition.Premium, wantWarning: true,
		},
		{
			name: "a license refused and a premium namespace", licenseStatus: http.StatusForbidden,
			namespaces: `[{"id":1,"full_path":"paid-group","plan":"premium"}]`, wantTier: edition.Premium,
		},
		{
			name: "no license endpoint and no paid namespace", licenseStatus: http.StatusNotFound,
			namespaces: `[]`, wantTier: edition.Free,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gitlab := tierProbeGitLab(t, tc.licenseStatus, tc.namespaces)
			cfg := &config.Config{
				GitLabURL:      gitlab.URL,
				GitLabToken:    testToken,
				ToolSurface:    config.ToolSurfaceDynamic,
				IgnoreScopes:   true,
				DisableRetries: true,
			}
			client, serverCfg, shell := newStdioStartupShell(t, cfg)
			logs := &lockedBuffer{}
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			t.Cleanup(func() { slog.SetDefault(previous) })

			if prepErr := prepareStdioCatalog(t.Context(), client, cfg, serverCfg, shell, &deferredIdentity{}); prepErr != nil {
				t.Fatalf("prepareStdioCatalog: %v", prepErr)
			}

			if serverCfg.Tier != tc.wantTier {
				t.Errorf("catalog tier = %s, want %s", serverCfg.Tier, tc.wantTier)
			}
			if got := client.Tier(); got != tc.wantTier {
				t.Errorf("client tier = %s, want %s", got, tc.wantTier)
			}
			warnings := jsonLogRecordsWithPrefix(t, logs.String(), stdioProvisionalTierMessage)
			if !tc.wantWarning {
				if len(warnings) != 0 {
					t.Errorf("a tier GitLab answered whole was warned about as provisional: %v", warnings)
				}
				return
			}
			if len(warnings) != 1 {
				t.Fatalf("the provisional tier was warned about %d times, want once:\n%s", len(warnings), logs.String())
			}
			assertStdioProvisionalTierWarning(t, warnings[0], tc.wantTier)
		})
	}
}

// TestPrepareStdioCatalog_AnInstanceThatNeverAnswers_IsAskedWithinTheDetectionBound
// covers a stdio start against an instance that accepts the connection and
// never answers (issue 1592). The token, the user, the tier and a grant were
// asked with the serving context and no deadline, so every SDK request waited
// out its response-header timeout, and tools/list waited 133 seconds on 3.1.0.
// They are bounded together by stdioDetectTimeout now, as an HTTP pool
// entry's build is bounded.
//
// Two instances are held. One never answers anything: the connectivity check
// waits out the health client's own timeout, the start goes degraded, and the
// token's description, still asked so it is not skipped, ends at the bound.
// The other answers the version and holds every other request until the
// client gives up: the start is not degraded, so the token's description is
// asked, which the instance records, and the questions after it share what is
// left of the one bound rather than getting one each. The bound ends the
// questions, it does not skip them. Either start registers the catalog and
// opens the gate.
func TestPrepareStdioCatalog_AnInstanceThatNeverAnswers_IsAskedWithinTheDetectionBound(t *testing.T) {
	t.Parallel()
	const slack = 10 * time.Second
	tests := []struct {
		name string
		// instance returns the base URL and whether the token's description
		// was asked of it, nil where nothing is recorded.
		instance func(t *testing.T) (string, *atomic.Bool)
		within   time.Duration
		degraded bool
	}{
		{
			name: "nothing answers",
			instance: func(t *testing.T) (string, *atomic.Bool) {
				t.Helper()
				return netfixture.SilentEndpoint(t), nil
			},
			within:   10*time.Second + stdioDetectTimeout + slack,
			degraded: true,
		},
		{
			name: "only the version answers",
			instance: func(t *testing.T) (string, *atomic.Bool) {
				t.Helper()
				var described atomic.Bool
				gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/api/v4/version" {
						testutil.RespondJSON(w, http.StatusOK, `{"version":"19.4.1-ee","revision":"abc","enterprise":true}`)
						return
					}
					if r.URL.Path == "/api/v4/personal_access_tokens/self" {
						described.Store(true)
					}
					// Held until the client gives up, which is what the
					// detection bound is for. The body is read first: the
					// server notices a client that gave up on a POST, the
					// membership query, only once the body was read.
					_, _ = io.Copy(io.Discard, r.Body)
					<-r.Context().Done()
				}))
				t.Cleanup(gitlab.Close)
				return gitlab.URL, &described
			},
			// An enterprise build from 18.11 is asked the membership step
			// (issue 1491), which runs on its own clock measured from the
			// process context rather than inside the detection bound
			// (issue 1592), so it adds its own bound to the start.
			within: stdioDetectTimeout + tenancy.TierMembershipTimeout + slack,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			url, described := tt.instance(t)
			cfg := &config.Config{
				GitLabURL:   url,
				GitLabToken: testToken,
				ToolSurface: config.ToolSurfaceDynamic,
				Tier:        edition.Free,
			}
			client, serverCfg, shell := newStdioStartupShell(t, cfg)

			started := time.Now()
			if prepErr := prepareStdioCatalog(t.Context(), client, cfg, serverCfg, shell, &deferredIdentity{}); prepErr != nil {
				t.Fatalf("prepareStdioCatalog: %v", prepErr)
			}
			if waited := time.Since(started); waited > tt.within {
				t.Errorf("the start took %v against an instance that never answers, want it within %v", waited, tt.within)
			}
			if !shell.gate.isReady() {
				t.Error("the start did not open the gate: the catalog must be served once the bound ends the questions")
			}
			if got := client.IsInitialized(); got == tt.degraded {
				t.Errorf("client initialized = %v, want %v", got, !tt.degraded)
			}
			if described != nil && !described.Load() {
				t.Error("the token's description was never asked: the bound must end the question, not skip it")
			}
		})
	}
}

// TestPrepareStdioCatalog_TheTierDetection_MeasuresTheMembershipStepFromTheProcessContext
// covers the two contexts the stdio start hands the tier detection (issue
// 1592). The license and namespace steps share the detection bound, so the
// first carries stdioDetectTimeout's deadline. The membership step keeps its
// own eight seconds measured from the membership base, so the second is the
// process context, which carries no deadline here. Handing the bounded
// context as both would let the bound and a slow license or namespace step
// spend the membership step's clock, and nothing a test instance answers
// shows it, since that step is asked of GitLab.com alone. The detection the
// seam forwards to still runs, and the start serves its answer.
func TestPrepareStdioCatalog_TheTierDetection_MeasuresTheMembershipStepFromTheProcessContext(t *testing.T) {
	gitlab := tierProbeGitLab(t, http.StatusNotFound, `[]`)
	cfg := &config.Config{
		GitLabURL:      gitlab.URL,
		GitLabToken:    testToken,
		ToolSurface:    config.ToolSurfaceDynamic,
		IgnoreScopes:   true,
		DisableRetries: true,
	}
	client, serverCfg, shell := newStdioStartupShell(t, cfg)
	// handed is what one detection was given: whether the context of the
	// license and namespace steps had a deadline and how long it had left,
	// and whether the membership base had one.
	type handed struct {
		bounded     bool
		left        time.Duration
		baseBounded bool
	}
	var calls []handed
	original := detectStdioTier
	detectStdioTier = func(c *gitlabclient.Client, ctx, membershipBase context.Context) gitlabclient.TierResolution {
		var got handed
		if deadline, bounded := ctx.Deadline(); bounded {
			got.bounded, got.left = true, time.Until(deadline)
		}
		_, got.baseBounded = membershipBase.Deadline()
		calls = append(calls, got)
		return original(c, ctx, membershipBase)
	}
	t.Cleanup(func() { detectStdioTier = original })

	if prepErr := prepareStdioCatalog(t.Context(), client, cfg, serverCfg, shell, &deferredIdentity{}); prepErr != nil {
		t.Fatalf("prepareStdioCatalog: %v", prepErr)
	}

	if len(calls) != 1 {
		t.Fatalf("the tier was detected %d times, want once", len(calls))
	}
	if got := calls[0]; !got.bounded {
		t.Error("the license and namespace steps were handed a context with no deadline: the detection bound must cover them")
	} else if got.left <= 0 || got.left > stdioDetectTimeout {
		t.Errorf("the license and namespace steps' context had %v left, want what is left of the detection bound, at most %v",
			got.left, stdioDetectTimeout)
	}
	if calls[0].baseBounded {
		t.Error("the membership base carries a deadline: the detection bound would spend the membership step's own clock")
	}
	if serverCfg.Tier != edition.Free {
		t.Errorf("catalog tier = %s, want %s, the answer of the detection the seam forwards to", serverCfg.Tier, edition.Free)
	}
}

// tierProbeGitLab answers what a stdio start asks a self-managed instance:
// the version, the user, the license with licenseStatus and the namespaces
// with the given page.
func tierProbeGitLab(t *testing.T, licenseStatus int, namespaces string) *httptest.Server {
	t.Helper()
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/version":
			testutil.RespondJSON(w, http.StatusOK, `{"version":"19.4.1","revision":"abc"}`)
		case "/api/v4/user":
			testutil.RespondJSON(w, http.StatusOK, `{"id":42,"username":"testuser"}`)
		case "/api/v4/license":
			testutil.RespondJSON(w, licenseStatus, `{"message":"license"}`)
		case "/api/v4/namespaces":
			testutil.RespondJSON(w, http.StatusOK, namespaces)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gitlab.Close)
	return gitlab
}

// jsonLogRecordsWithPrefix decodes the JSON log lines in logs and returns the
// records whose message starts with prefix.
func jsonLogRecordsWithPrefix(t *testing.T, logs, prefix string) []map[string]any {
	t.Helper()
	var records []map[string]any
	for line := range strings.Lines(logs) {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("log line %q is not JSON: %v", line, err)
		}
		if msg, _ := record["msg"].(string); strings.HasPrefix(msg, prefix) {
			records = append(records, record)
		}
	}
	return records
}

// assertStdioProvisionalTierWarning holds the stdio warning to what it must
// tell the operator: WARN, that the tier is asked again and GITLAB_MCP_TIER
// pins it, the tier served and the license as the step left unread. It no
// longer tells the operator to restart the client (issue 1822).
func assertStdioProvisionalTierWarning(t *testing.T, warning map[string]any, wantTier edition.Tier) {
	t.Helper()
	if warning["level"] != slog.LevelWarn.String() {
		t.Errorf("level = %v, want %s", warning["level"], slog.LevelWarn)
	}
	msg, _ := warning["msg"].(string)
	for _, want := range []string{"asks it again", "GITLAB_MCP_TIER"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the warning %q does not name %q", msg, want)
		}
	}
	if strings.Contains(msg, "restart") {
		t.Errorf("the warning %q still tells the operator to restart the client", msg)
	}
	if warning["tier"] != wantTier.String() {
		t.Errorf("tier = %v, want %s", warning["tier"], wantTier)
	}
	if got := fmt.Sprint(warning["unresolved"]); got != "[license]" {
		t.Errorf("unresolved = %s, want [license]", got)
	}
}

// TestPrepareStdioCatalog_AnUntrustedAuthority_WarnsWithTheCAStoreHint covers
// the degraded-mode warning of a start whose connectivity check failed on a
// certificate this host does not trust (issue 1592). A host with no CA store
// fails that way on every certificate, so the warning names the store and
// SSL_CERT_FILE; a check that failed for any other reason, an instance
// answering 503, carries no such hint, since installing certificates would
// not help it. The instance's certificate is httptest's own, which no store
// holds. Not parallel: the log capture replaces the default logger.
func TestPrepareStdioCatalog_AnUntrustedAuthority_WarnsWithTheCAStoreHint(t *testing.T) {
	tests := []struct {
		name     string
		start    func(http.Handler) *httptest.Server
		wantHint bool
	}{
		{name: "a certificate no store holds", start: httptest.NewTLSServer, wantHint: true},
		{name: "an instance answering 503", start: httptest.NewServer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gitlab := tt.start(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusServiceUnavailable)
			}))
			t.Cleanup(gitlab.Close)
			cfg := &config.Config{
				GitLabURL:      gitlab.URL,
				GitLabToken:    testToken,
				ToolSurface:    config.ToolSurfaceDynamic,
				IgnoreScopes:   true,
				DisableRetries: true,
			}
			client, serverCfg, shell := newStdioStartupShell(t, cfg)
			var logged bytes.Buffer
			previous := slog.Default()
			t.Cleanup(func() { slog.SetDefault(previous) })
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, nil)))

			if prepErr := prepareStdioCatalog(t.Context(), client, cfg, serverCfg, shell, &deferredIdentity{}); prepErr != nil {
				t.Fatalf("prepareStdioCatalog: %v", prepErr)
			}
			slog.SetDefault(previous)

			warning := degradedWarning(t, logged.String())
			if got, _ := warning["hint"].(string); (got == untrustedAuthorityHint) != tt.wantHint {
				t.Errorf("the degraded-mode warning carries hint %q, want it named: %v", got, tt.wantHint)
			}
			if tt.wantHint && !strings.Contains(untrustedAuthorityHint, "install ca-certificates or set SSL_CERT_FILE") {
				t.Errorf("the hint %q does not name the CA store and SSL_CERT_FILE", untrustedAuthorityHint)
			}
		})
	}
}

// degradedWarning returns the degraded-mode warning among the JSON log lines
// in logs, failing the test when there is none.
func degradedWarning(t *testing.T, logs string) map[string]any {
	t.Helper()
	warnings := jsonLogRecordsWithPrefix(t, logs, "gitlab connectivity check failed. Server will start in degraded mode")
	if len(warnings) == 0 {
		t.Fatalf("no degraded-mode warning was logged:\n%s", logs)
	}
	return warnings[0]
}

// TestPrepareStdioCatalog_VersionRefusedToAFineGrainedToken_StartsWhole covers
// a stdio start whose fine-grained token GitLab refuses the instance version
// (no Metadata: Read) and allows everything else startup asks. The start is
// not degraded: the client is initialized with no lazy re-initialization
// armed, the identity is resolved, the tier is detected from the namespace
// plan GitLab.com reports, the version endpoint is asked once, and the
// operator is told once, at WARN, which permission the refusal named. Before,
// the refusal was read as an unreachable instance: identity and tier were
// never resolved and every SDK request re-asked the version once per cooldown.
func TestPrepareStdioCatalog_VersionRefusedToAFineGrainedToken_StartsWhole(t *testing.T) {
	var versionReads atomic.Int64
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/version":
			versionReads.Add(1)
			testutil.RespondJSON(w, http.StatusForbidden, `{"error":"insufficient_granular_scope","error_description":"Access denied: This operation requires a fine-grained personal access token with the following instance permissions: [Metadata: Read]."}`)
		case "/api/v4/user":
			testutil.RespondJSON(w, http.StatusOK, `{"id":42,"username":"testuser"}`)
		case "/api/v4/license":
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
		case "/api/v4/namespaces":
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"full_path":"paid-group","plan":"ultimate"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gitlab.Close)
	cfg := &config.Config{
		GitLabURL:      gitlab.URL,
		GitLabToken:    testToken,
		ToolSurface:    config.ToolSurfaceDynamic,
		IgnoreScopes:   true,
		DisableRetries: true,
	}
	client, serverCfg, shell := newStdioStartupShell(t, cfg)
	logged := captureLogMessages(t)
	identity := &deferredIdentity{}

	if prepErr := prepareStdioCatalog(t.Context(), client, cfg, serverCfg, shell, identity); prepErr != nil {
		t.Fatalf("prepareStdioCatalog: %v", prepErr)
	}

	if !client.IsInitialized() {
		t.Error("the client is not initialized after GitLab authenticated the token")
	}
	assertStartupIdentity(t, identity.resolved.Load(), true)
	if serverCfg.Tier != edition.Ultimate {
		t.Errorf("tier = %s, want ultimate detected from the namespace plan", serverCfg.Tier)
	}
	if !logged(versionRefusedMessage) {
		t.Error("the start did not warn that the token may not read the instance version")
	}
	if logged("Server will start in degraded mode") {
		t.Error("the start called a reachable instance degraded")
	}
	client.EnsureInitialized(t.Context())
	if got := versionReads.Load(); got != 1 {
		t.Errorf("the version endpoint was asked %d times, want once", got)
	}
}

// TestPrepareStdioCatalog_TokenScopes_NarrowTheSurfaceOrSayWhyNot covers the
// scope step of stdio startup. A token GitLab reports as read_api is served
// what read_api reaches (ADR-0018, ADR-0026), which narrows the catalog
// without touching the operator's read-only switch; a token whose scopes
// cannot be read is served
// everything and the operator is told why at debug level; and a deployment
// that ignores scopes still asks what the token is, since its kind decides
// what a fine-grained token is withheld, and narrows nothing by its scopes.
func TestPrepareStdioCatalog_TokenScopes_NarrowTheSurfaceOrSayWhyNot(t *testing.T) {
	cases := []struct {
		name            string
		ignore          bool
		answers         bool
		wantScopes      []string
		wantReadAPIOnly bool
		wantAsked       bool
		wantNote        bool
	}{
		{name: "a read_api token", answers: true, wantScopes: []string{"read_api"}, wantReadAPIOnly: true, wantAsked: true},
		{name: "scopes that cannot be read", wantAsked: true, wantNote: true},
		{name: "scopes ignored", ignore: true, answers: true, wantAsked: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var scopeReads atomic.Int64
			gitlab := scopeReportingGitLab(t, tc.answers, &scopeReads)
			cfg := &config.Config{
				GitLabURL:      gitlab.URL,
				GitLabToken:    testToken,
				ToolSurface:    config.ToolSurfaceDynamic,
				TierExplicit:   true,
				IgnoreScopes:   tc.ignore,
				DisableRetries: true,
			}
			client, serverCfg, shell := newStdioStartupShell(t, cfg)
			logged := captureLogMessages(t)

			if prepErr := prepareStdioCatalog(t.Context(), client, cfg, serverCfg, shell, &deferredIdentity{}); prepErr != nil {
				t.Fatalf("prepareStdioCatalog: %v", prepErr)
			}

			if !slices.Equal(serverCfg.TokenScopes, tc.wantScopes) {
				t.Errorf("token scopes = %v, want %v", serverCfg.TokenScopes, tc.wantScopes)
			}
			if serverCfg.ReadAPIOnly != tc.wantReadAPIOnly || serverCfg.ReadOnly {
				t.Errorf("read_api only, read-only = %t, %t, want %t, false", serverCfg.ReadAPIOnly, serverCfg.ReadOnly, tc.wantReadAPIOnly)
			}
			if asked := scopeReads.Load() > 0; asked != tc.wantAsked {
				t.Errorf("scopes asked = %t, want %t", asked, tc.wantAsked)
			}
			if noted := logged("PAT scope detection unavailable"); noted != tc.wantNote {
				t.Errorf("unavailable-scopes note logged = %t, want %t", noted, tc.wantNote)
			}
		})
	}
}

// scopeReportingGitLab answers what stdio startup asks, counting each read of
// the token's own scopes into reads. When answers is false the scope lookup is
// answered 404, which is what an instance that cannot report them sends.
func scopeReportingGitLab(t *testing.T, answers bool, reads *atomic.Int64) *httptest.Server {
	t.Helper()
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v4/version":
			testutil.RespondJSON(w, http.StatusOK, `{"version":"17.0.0","revision":"abc"}`)
		case r.URL.Path == "/api/v4/user":
			testutil.RespondJSON(w, http.StatusOK, `{"id":42,"username":"testuser"}`)
		case r.URL.Path == "/api/v4/personal_access_tokens/self" && answers:
			reads.Add(1)
			testutil.RespondJSON(w, http.StatusOK, `{"id":7,"name":"reader","scopes":["read_api"]}`)
		case r.URL.Path == "/api/v4/personal_access_tokens/self":
			reads.Add(1)
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gitlab.Close)
	return gitlab
}

// newStdioStartupShell builds what prepareStdioCatalog is handed on the stdio
// path: the client for cfg, the server configuration taken from it, and the
// server shell over both.
func newStdioStartupShell(t *testing.T, cfg *config.Config) (*gitlabclient.Client, *config.ServerConfig, *serverShell) {
	t.Helper()
	client, err := gitlabclient.NewClient(cfg)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	serverCfg := cfg.ServerConfig()
	shell, err := newServerShell(t.Context(), client, serverCfg, withTransport(mcpotel.TransportPipe))
	if err != nil {
		t.Fatalf("newServerShell: %v", err)
	}
	return client, serverCfg, shell
}

// stdioStartupGitLab answers the two requests stdio startup makes, with the
// user lookup answering the given status.
func stdioStartupGitLab(t *testing.T, userStatus int) *httptest.Server {
	t.Helper()
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/version":
			testutil.RespondJSON(w, http.StatusOK, `{"version":"17.0.0","revision":"abc"}`)
		case "/api/v4/user":
			if userStatus != http.StatusOK {
				http.Error(w, `{"message":"boom"}`, userStatus)
				return
			}
			testutil.RespondJSON(w, http.StatusOK, `{"id":42,"username":"testuser"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gitlab.Close)
	return gitlab
}

// readUserGitLab is [belowMinimumGitLab] for a token carrying read_user alone.
func readUserGitLab(t *testing.T, users, licenses *atomic.Int64) *httptest.Server {
	t.Helper()
	return belowMinimumGitLab(t, "read_user", users, licenses)
}

// belowMinimumGitLab is an instance that knows the token and describes it as
// carrying scope alone, below the admission minimum, counting the user and
// license reads a start would make for a token it serves. It answers the
// version as GitLab 19.4.1 does: to a read_user token, and with a 403 carrying
// insufficient_scope to any other scope below the minimum.
func belowMinimumGitLab(t *testing.T, scope string, users, licenses *atomic.Int64) *httptest.Server {
	t.Helper()
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/version":
			if scope != "read_user" {
				testutil.RespondJSON(w, http.StatusForbidden, `{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token.","scope":"read_user ai_features ai_workflows api read_api"}`)
				return
			}
			testutil.RespondJSON(w, http.StatusOK, `{"version":"19.4.1","revision":"abc"}`)
		case "/api/v4/personal_access_tokens/self":
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"scopes":["`+scope+`"],"active":true}`)
		case "/api/v4/user":
			users.Add(1)
			testutil.RespondJSON(w, http.StatusOK, `{"id":42,"username":"testuser"}`)
		case "/api/v4/license":
			licenses.Add(1)
			w.WriteHeader(http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gitlab.Close)
	return gitlab
}

// TestPrepareStdioCatalog_ATokenBelowTheMinimum_RefusesEveryCatalogMethod
// covers a stdio start whose token GitLab describes as carrying one scope
// below the admission minimum (issue 952): the process keeps running and its
// gate refuses the catalog with the in-band answer, and neither the user nor
// the tier is asked for a token nothing will be served to. --ignore-scopes
// changes nothing: it skips the scope filter and the narrowing, never the
// minimum. self_rotate is the token GitLab refuses the version too, which the
// start reads as an instance that answered, so its scopes are asked under
// --ignore-scopes as well rather than on the first round, a quarter of an hour
// later.
func TestPrepareStdioCatalog_ATokenBelowTheMinimum_RefusesEveryCatalogMethod(t *testing.T) {
	for _, tc := range []struct {
		scope        string
		ignoreScopes bool
	}{
		{scope: "read_user"},
		{scope: "read_user", ignoreScopes: true},
		{scope: "self_rotate"},
		{scope: "self_rotate", ignoreScopes: true},
	} {
		t.Run(fmt.Sprintf("%s, ignore-scopes %v", tc.scope, tc.ignoreScopes), func(t *testing.T) {
			ignoreScopes := tc.ignoreScopes
			var users, licenses atomic.Int64
			gitlab := belowMinimumGitLab(t, tc.scope, &users, &licenses)
			cfg := &config.Config{
				GitLabURL:      gitlab.URL,
				GitLabToken:    testToken,
				ToolSurface:    config.ToolSurfaceDynamic,
				IgnoreScopes:   ignoreScopes,
				DisableRetries: true,
			}
			client, serverCfg, shell := newStdioStartupShell(t, cfg)
			identity := &deferredIdentity{}

			if prepErr := prepareStdioCatalog(t.Context(), client, cfg, serverCfg, shell, identity); prepErr != nil {
				t.Fatalf("prepareStdioCatalog: %v", prepErr)
			}

			assertBelowMinimumRefusal(t, runThroughGate(t.Context(), shell.gate, "tools/list"), "tools/list")
			if users.Load() != 0 || licenses.Load() != 0 || identity.resolved.Load() != nil {
				t.Errorf("user read %d times, license %d times, identity %v; want neither asked for a refused token",
					users.Load(), licenses.Load(), identity.resolved.Load())
			}
		})
	}
}

// TestPrepareStdioCatalog_AVersionRefusedForScope_RefusesWithTheTokenUndescribed
// covers a stdio start whose version GitLab refuses for want of a scope while
// the token's own description goes unanswered: the refusal already says the
// token carries neither read_api nor api, since the version endpoint takes
// both and read_user, so the process refuses the catalog at once, with or
// without --ignore-scopes, rather than serving it until a round asks again.
func TestPrepareStdioCatalog_AVersionRefusedForScope_RefusesWithTheTokenUndescribed(t *testing.T) {
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/version":
			testutil.RespondJSON(w, http.StatusForbidden, `{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token.","scope":"read_user ai_features ai_workflows api read_api"}`)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(gitlab.Close)
	for _, ignoreScopes := range []bool{false, true} {
		t.Run(fmt.Sprintf("ignore-scopes %v", ignoreScopes), func(t *testing.T) {
			cfg := &config.Config{
				GitLabURL:      gitlab.URL,
				GitLabToken:    testToken,
				ToolSurface:    config.ToolSurfaceDynamic,
				IgnoreScopes:   ignoreScopes,
				DisableRetries: true,
			}
			client, serverCfg, shell := newStdioStartupShell(t, cfg)
			logged := captureLogMessages(t)

			if prepErr := prepareStdioCatalog(t.Context(), client, cfg, serverCfg, shell, &deferredIdentity{}); prepErr != nil {
				t.Fatalf("prepareStdioCatalog: %v", prepErr)
			}

			assertBelowMinimumRefusal(t, runThroughGate(t.Context(), shell.gate, "tools/list"), "tools/list")
			// The log says what the process does: GitLab refused the version
			// and the token is refused, with nothing degraded to recover and
			// no promise that every tool will be registered.
			for _, line := range []string{
				"gitlab refused the token the instance version for want of a scope",
				"the token carries neither read_api nor api",
			} {
				if !logged(line) {
					t.Errorf("the start did not log %q", line)
				}
			}
			for _, line := range []string{"degraded mode", "failed to detect PAT scopes"} {
				if logged(line) {
					t.Errorf("the start logged %q for a token it refuses", line)
				}
			}
		})
	}
}

// TestPrepareStdioCatalog_AnUnansweredVersionAndATokenBelowTheMinimum_RefusesWithoutCallingItDegraded
// covers a start whose version probe got no answer while the token's own
// description did, naming read_user alone: the process refuses the catalog,
// and says nothing of a degraded start it is not making, since a start that
// refuses serves nothing whether GitLab answered its version or not.
func TestPrepareStdioCatalog_AnUnansweredVersionAndATokenBelowTheMinimum_RefusesWithoutCallingItDegraded(t *testing.T) {
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/version":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/api/v4/personal_access_tokens/self":
			testutil.RespondJSON(w, http.StatusOK, `{"id":5,"name":"t","scopes":["read_user"],"active":true}`)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(gitlab.Close)
	cfg := &config.Config{
		GitLabURL:      gitlab.URL,
		GitLabToken:    testToken,
		ToolSurface:    config.ToolSurfaceDynamic,
		DisableRetries: true,
	}
	client, serverCfg, shell := newStdioStartupShell(t, cfg)
	logged := captureLogMessages(t)

	if prepErr := prepareStdioCatalog(t.Context(), client, cfg, serverCfg, shell, &deferredIdentity{}); prepErr != nil {
		t.Fatalf("prepareStdioCatalog: %v", prepErr)
	}

	assertBelowMinimumRefusal(t, runThroughGate(t.Context(), shell.gate, "tools/list"), "tools/list")
	if !logged("the token carries neither read_api nor api") {
		t.Error("the start did not log the verdict")
	}
	if logged("degraded mode") {
		t.Error("the start called itself degraded while refusing every catalog method")
	}
}

// TestRefreshStdioAuthority_AKindLearnedBelowTheMinimum_RefusesFromThen covers
// a token a degraded start could not describe, whose description, once a
// round reads it, names read_user alone: the round hands its scopes to
// onBelowMinimum, which makes the process refuse as a start that learned it
// would have, and the goroutine returns, since a token's scopes cannot change.
// With no onBelowMinimum it only returns.
func TestRefreshStdioAuthority_AKindLearnedBelowTheMinimum_RefusesFromThen(t *testing.T) {
	var users, licenses atomic.Int64
	gitlab := readUserGitLab(t, &users, &licenses)
	client, err := gitlabclient.NewClientWithTokenRetries(gitlab.URL, testToken, false, true)
	if err != nil {
		t.Fatalf("NewClientWithTokenRetries: %v", err)
	}
	for _, name := range []string{"handed to onBelowMinimum", "with nothing to hand it to"} {
		t.Run(name, func(t *testing.T) {
			var handed atomic.Pointer[[]string]
			onBelowMinimum := func(scopes []string) { handed.Store(&scopes) }
			if name == "with nothing to hand it to" {
				onBelowMinimum = nil
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				refreshStdioAuthority(t.Context(), client, gitlabclient.TokenFacts{KindUnknown: true}, time.Millisecond, nil, onBelowMinimum)
			}()
			awaitChan(t, done, "the round that learned the scopes returning")
			got := handed.Load()
			if onBelowMinimum != nil && (got == nil || !slices.Equal(*got, []string{"read_user"})) {
				t.Errorf("onBelowMinimum was handed %v, want [read_user]", got)
			}
		})
	}
}

// assertStartupIdentity checks what stdio startup published about the caller.
func assertStartupIdentity(t *testing.T, resolved *toolutil.UserIdentity, want bool) {
	t.Helper()
	if want && (resolved == nil || resolved.UserID != "42" || resolved.Username != "testuser") {
		t.Errorf("identity = %+v, want user 42 testuser", resolved)
	}
	if !want && resolved != nil {
		t.Errorf("identity = %+v, want none when the user lookup failed", resolved)
	}
}

// TestNewServerShell_RateLimitAndProgressNotifications covers two pieces of
// the shell the ordinary tests leave alone: the tools/call rate limit, which
// is attached only when a positive rate is configured and says so, and the
// handler for a client's own progress notifications, which this server only
// logs, because nothing a client reports about its progress changes what the
// server does.
func TestNewServerShell_RateLimitAndProgressNotifications(t *testing.T) {
	logged := captureLogMessages(t)

	client := newMockGitLabClient(t)
	shell, err := newServerShell(t.Context(), client, &config.ServerConfig{
		ToolSurface:    config.ToolSurfaceDynamic,
		RateLimitRPS:   5,
		RateLimitBurst: 1,
	})
	if err != nil {
		t.Fatalf("newServerShell: %v", err)
	}
	if !logged("rate limit enabled") {
		t.Error("the rate limit was attached without being announced")
	}

	session := newInMemorySession(t, shell.server)
	if notifyErr := session.NotifyProgress(t.Context(), &mcp.ProgressNotificationParams{ProgressToken: "upload-1", Progress: 0.5, Message: "halfway"}); notifyErr != nil {
		t.Fatalf("NotifyProgress: %v", notifyErr)
	}
	deadline := time.Now().Add(testHTTPLivenessTimeout)
	for !logged("received progress notification from client") {
		if time.Now().After(deadline) {
			t.Fatal("the client's progress notification was never recorded")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestCreateServer_StartupInspectionIsNotChargedToTheCatalogBucket pins the
// mark on the hook every startup goes through.
//
// Registration speaks MCP to the server it is building: it lists the
// registered tools once, for the count it logs and the gitlab://tools manifest
// it builds, over an in-memory session that travels the same receiving
// middlewares a client's requests do.
// Once tools/list is metered, that listing is charged to the deployment's own
// bucket unless connectInspectionServer marks it, and on the tightest
// configuration an operator can pass the bucket holds one listing: startup
// would spend it before any client had connected, and the client's first
// tools/list would be refused. When registration listed twice the second was
// the one refused, and the manifest failed to build instead.
//
// The equivalent assertion in internal/toolutil covers ListRegisteredTools,
// which only a read-only or safe-mode startup reaches. This one covers the
// path every startup takes, so removing the mark from that hook fails here.
func TestCreateServer_StartupInspectionIsNotChargedToTheCatalogBucket(t *testing.T) {
	logged := captureLogMessages(t)
	client := newMockGitLabClient(t)

	// The tightest limit the flags allow: one token per bucket, refilled once
	// per thousand seconds. createServer rather than mustCreateServer, whose
	// cache key does not carry the rate limit and would hand back a server
	// built without one.
	server, err := createServer(t.Context(), client, &config.ServerConfig{
		ToolSurface:       config.ToolSurfaceDynamic,
		CapabilitySurface: config.CapabilitySurfaceFull,
		RateLimitRPS:      0.001,
		RateLimitBurst:    1,
	})
	if err != nil {
		t.Fatalf("createServer() error: %v", err)
	}
	if message := "failed to list registered tools"; logged(message) {
		t.Errorf("startup logged %q; its own listing is being charged to the catalog bucket", message)
	}

	session := newInMemorySession(t, server)
	// The client's listing first: the catalog bucket holds one, so this is
	// what fails if startup spent it.
	if _, listErr := session.ListTools(t.Context(), nil); listErr != nil {
		t.Errorf("the client's first tools/list was refused (%v); startup spent the catalog bucket's one listing", listErr)
	}
	result, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "gitlab://tools"})
	if err != nil {
		t.Fatalf("read gitlab://tools: %v", err)
	}
	if len(result.Contents) == 0 || !strings.Contains(result.Contents[0].Text, "entries") {
		t.Error("gitlab://tools came back empty, so the manifest was built from a refused listing")
	}
}

// TestCreateServer_StartupSelfInspection_ListsTheToolsOnce pins what a
// registration spends looking at its own surface: one tools/list, whose answer
// is both the count it logs and the tools the gitlab://tools manifest is built
// from.
//
// A listing marshals every registered tool's schemas, about a quarter of a
// second for the individual surface's thousand tools and some three seconds of
// an instrumented build, and registration used to make a second one only to
// log how many tools it had. That listing was the margin the individual
// surface's registration ran out of under the race detector on a slower CI
// runner. The count is held to the tools a client is listed afterwards, so it
// cannot be taken from anything but the listing either.
func TestCreateServer_StartupSelfInspection_ListsTheToolsOnce(t *testing.T) {
	logs := captureFineGrainedLogs(t)
	var listings atomic.Int64
	replaceRegistrationHook(t, &listInspectionTools, func(session *mcp.ClientSession, ctx context.Context) (*mcp.ListToolsResult, error) {
		listings.Add(1)
		return session.ListTools(ctx, nil)
	})

	// createServer rather than mustCreateServer, whose cache would hand back a
	// server registered before anything here counted.
	server, err := createServer(t.Context(), newMockGitLabClient(t), &config.ServerConfig{
		ToolSurface:       config.ToolSurfaceMeta,
		CapabilitySurface: config.CapabilitySurfaceFull,
	})
	if err != nil {
		t.Fatalf("createServer() error: %v", err)
	}
	if got := listings.Load(); got != 1 {
		t.Errorf("registration listed its own tools %d times, want 1: the count and the manifest share one listing", got)
	}

	_, listed := listedNames(t, newInMemorySession(t, server))
	if want := fmt.Sprintf(`msg="registered meta-tools" tools=%d`, len(listed)); !strings.Contains(logs.String(), want) {
		t.Errorf("registration did not log the %d tools a client is listed (want %q):\n%s", len(listed), want, logs.String())
	}
	session := newInMemorySession(t, server)
	if _, readErr := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "gitlab://tools"}); readErr != nil {
		t.Errorf("read gitlab://tools: %v; the manifest was not built from the one listing", readErr)
	}
}

// TestRegisterConfiguredToolSurfaceWithCatalog_IndividualPrebuilt_ReportsExclusions
// covers the individual surface handed a catalog it did not build, which is
// how the tests reach it: the exclusions are resolved against that catalog,
// since it is the only one available, and reported the same way the other
// two surfaces report theirs.
func TestRegisterConfiguredToolSurfaceWithCatalog_IndividualPrebuilt_ReportsExclusions(t *testing.T) {
	client := newMockGitLabClient(t)
	cfg := &config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual, ExcludeTools: []string{"issue.list"}}
	prebuilt, err := tools.BuildActionCatalog(client, tools.ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog: %v", err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "individual", Version: "0"}, nil)

	registration, err := registerConfiguredToolSurfaceWithCatalog(server, client, cfg, config.ToolSurfaceIndividual, prebuilt)
	if err != nil {
		t.Fatalf("registerConfiguredToolSurfaceWithCatalog: %v", err)
	}
	if registration.surfaceCatalog != prebuilt {
		t.Error("the registration did not keep the catalog it was handed")
	}
	if !slices.Contains(registration.excludedActions, "issue.list") {
		t.Errorf("excludedActions = %v, want issue.list resolved against the supplied catalog", registration.excludedActions)
	}
}

// TestRegisterConfiguredToolSurfaceWithCatalog_DynamicAndMetaPrebuilt_KeepTheCatalog
// covers the other two surfaces handed a catalog: each registers the one it
// was given rather than building its own, and reports no exclusion of its own,
// since the withheld actions are what building the catalog records and nothing
// was built here.
func TestRegisterConfiguredToolSurfaceWithCatalog_DynamicAndMetaPrebuilt_KeepTheCatalog(t *testing.T) {
	client := newMockGitLabClient(t)
	prebuilt, err := tools.BuildActionCatalog(client, tools.ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog: %v", err)
	}
	for _, surface := range []string{config.ToolSurfaceDynamic, config.ToolSurfaceMeta} {
		t.Run(surface, func(t *testing.T) {
			cfg := &config.ServerConfig{ToolSurface: surface, ExcludeTools: []string{"issue.list"}}
			server := mcp.NewServer(&mcp.Implementation{Name: surface, Version: "0"}, nil)

			registration, registerErr := registerConfiguredToolSurfaceWithCatalog(server, client, cfg, surface, prebuilt)
			if registerErr != nil {
				t.Fatalf("registerConfiguredToolSurfaceWithCatalog: %v", registerErr)
			}
			if registration.surfaceCatalog != prebuilt {
				t.Error("the registration did not keep the catalog it was handed")
			}
			if len(registration.metaSchemaRoutes) == 0 {
				t.Error("no routes were taken from the supplied catalog")
			}
			if len(registration.excludedActions) != 0 {
				t.Errorf("excludedActions = %v, want none: nothing was built, so nothing was withheld", registration.excludedActions)
			}
		})
	}
}

// TestDoToolSearch_NoMatches_SaysSo covers the search answering nothing: a
// script grepping the output has to be able to tell "no tool matches" from an
// empty listing, so the answer is a sentence naming the query rather than
// silence. It names the tier and the surface searched too, each in its place,
// so an empty answer can be told apart from a search of the wrong catalog.
func TestDoToolSearch_NoMatches_SaysSo(t *testing.T) {
	stdout := captureStdout(t)

	if err := doToolSearch("zzzz-nothing-is-called-this", config.ToolSurfaceMeta, edition.Premium); err != nil {
		t.Fatalf("doToolSearch: %v", err)
	}

	if out, want := stdout(), "No actions found matching \"zzzz-nothing-is-called-this\" (tier premium, meta surface)\n"; out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
}

// TestServeHTTP_RequestWithToken verifies that the HTTP handler processes
// requests that include a valid authentication token.
func TestServeHTTP_RequestWithToken(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	cfg := &config.Config{
		GitLabURL:      mockGL.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		// The dynamic surface, explicitly: these are transport, auth and
		// routing tests, and none of them needs the pool's first request
		// to build the full individual catalog — which, under the race
		// detector, costs longer than any sane client timeout.
		ToolSurface: config.ToolSurfaceDynamic,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Find a free port.
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()

	errCh := serveHTTPInBackground(t, ctx, cfg, listener)

	waitForHTTPServerReady(t, addr, errCh)

	// Send initialize request with token.
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr, strings.NewReader(body))
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	req.Header.Set("PRIVATE-TOKEN", testToken)

	resp, reqErr := testHTTPClient.Do(req)
	if reqErr != nil {
		cancel()
		t.Fatalf("request failed: %v", reqErr)
	}
	respBody := readAndCloseBody(t, resp)

	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK, got %d: %s", resp.StatusCode, respBody)
	}

	closeMCPSession(t, "http://"+addr, resp.Header.Get(hdrMCPSessionID))
	cancel()
	select {
	case err = <-errCh:
		if err != nil {
			t.Fatalf("serveHTTP error: %v", err)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("serveHTTP did not shut down in time")
	}
}

// TestServeHTTP_UnknownPath_Is404NotAChallenge verifies that routing now
// happens before authentication.
//
// Every unknown path used to answer 401, because the auth gate was the
// catch-all handler. That told every directory and scanner probing
// /.well-known/oauth-authorization-server that a protected metadata document
// lives there — it does not — and left nothing able to tell "exists but needs
// a token" apart from "is not here". The MCP endpoint keeps answering on the
// root and on /mcp; everything else is 404, and unauthenticated.
func TestServeHTTP_UnknownPath_Is404NotAChallenge(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	cfg := &config.Config{
		GitLabURL:      mockGL.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		ToolSurface:    config.ToolSurfaceDynamic,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()

	errCh := serveHTTPInBackground(t, ctx, cfg, listener)
	waitForHTTPServerReady(t, addr, errCh)

	tests := []struct {
		name   string
		method string
		path   string
		want   int
	}{
		{name: "a well-known document this server does not serve", path: "/.well-known/oauth-authorization-server", want: http.StatusNotFound},
		{name: "the retired well-known mcp path", path: "/.well-known/mcp", want: http.StatusNotFound},
		{name: "an invented path", path: "/nope", want: http.StatusNotFound},
		// The AI Catalog lists everything a host publishes, which only the
		// deployment knows, so the binary serves none; a catalog fetch is a
		// GET, and it gets the same unauthenticated 404 as any other path.
		{name: "the AI Catalog belongs to the deployment", method: http.MethodGet, path: "/.well-known/ai-catalog.json", want: http.StatusNotFound},
		// The endpoint itself still authenticates: 404 must not have
		// swallowed the routes that matter.
		{name: "the root is the MCP endpoint", path: "/", want: http.StatusUnauthorized},
		{name: "the named MCP endpoint", path: "/mcp", want: http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			method := http.MethodPost
			var body io.Reader = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
			if tt.method != "" {
				method, body = tt.method, http.NoBody
			}
			req, reqErr := http.NewRequestWithContext(t.Context(), method, "http://"+addr+tt.path, body)
			if reqErr != nil {
				t.Fatalf("new request: %v", reqErr)
			}
			req.Header.Set(hdrContentType, mimeJSON)
			req.Header.Set("Accept", mimeJSONSSE)

			resp, doErr := testHTTPClient.Do(req)
			if doErr != nil {
				t.Fatalf("request failed: %v", doErr)
			}
			respBody := readAndCloseBody(t, resp)
			if resp.StatusCode != tt.want {
				t.Errorf("status = %d, want %d: %s", resp.StatusCode, tt.want, respBody)
			}
			if tt.want == http.StatusNotFound && resp.Header.Get("WWW-Authenticate") != "" {
				t.Error("a 404 must not carry an authentication challenge")
			}
			// The security headers apply to a 404 like any other response.
			if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
			}
		})
	}

	cancel()
	select {
	case err = <-errCh:
		if err != nil {
			t.Fatalf("serveHTTP error: %v", err)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("serveHTTP did not shut down in time")
	}
}

// TestServeHTTP_CrossOriginProtection_RejectsCrossSitePost verifies HTTP mode
// rejects browser-originated cross-site POST requests before MCP dispatch.
func TestServeHTTP_CrossOriginProtection_RejectsCrossSitePost(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	cfg := &config.Config{
		GitLabURL:      mockGL.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		// The dynamic surface, explicitly: these are transport, auth and
		// routing tests, and none of them needs the pool's first request
		// to build the full individual catalog — which, under the race
		// detector, costs longer than any sane client timeout.
		ToolSurface: config.ToolSurfaceDynamic,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()

	errCh := serveHTTPInBackground(t, ctx, cfg, listener)

	waitForHTTPServerReady(t, addr, errCh)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr, strings.NewReader(body))
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	req.Header.Set("PRIVATE-TOKEN", testToken)
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")

	resp, reqErr := testHTTPClient.Do(req)
	if reqErr != nil {
		cancel()
		t.Fatalf("request failed: %v", reqErr)
	}
	respBody := readAndCloseBody(t, resp)

	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden, got %d: %s", resp.StatusCode, respBody)
	}

	cancel()
	select {
	case err = <-errCh:
		if err != nil {
			t.Fatalf("serveHTTP error: %v", err)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("serveHTTP did not shut down in time")
	}
}

// TestServeHTTP_RequestWithTokenAndGitLabURLHeader verifies that HTTP mode
// accepts request-level GitLab instance selection when --gitlab-url is omitted.
//
// The opt-out is set because the mock instance is on a loopback address and
// the header is what names it, which is exactly the combination the outbound
// destination guard refuses: an instance the operator did not choose may not
// be a private address (ADR-0022). Nothing about the routing under test
// changes with the flag, and a deployment that really points the header at a
// local GitLab passes the same one.
func TestServeHTTP_RequestWithTokenAndGitLabURLHeader(t *testing.T) {
	t.Setenv(gitlabclient.AllowPrivateInstancesEnv, "true")
	mockGL := newMockGitLabServer(t)
	cfg := &config.Config{
		GitLabURL:      "",
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		// The dynamic surface, explicitly: these are transport, auth and
		// routing tests, and none of them needs the pool's first request
		// to build the full individual catalog — which, under the race
		// detector, costs longer than any sane client timeout.
		ToolSurface: config.ToolSurfaceDynamic,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()

	errCh := serveHTTPInBackground(t, ctx, cfg, listener)

	waitForHTTPServerReady(t, addr, errCh)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr, strings.NewReader(body))
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	req.Header.Set("PRIVATE-TOKEN", testToken)
	req.Header.Set("GITLAB-URL", mockGL.URL)

	resp, reqErr := testHTTPClient.Do(req)
	if reqErr != nil {
		cancel()
		t.Fatalf("request failed: %v", reqErr)
	}
	respBody := readAndCloseBody(t, resp)

	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK, got %d: %s", resp.StatusCode, respBody)
	}

	closeMCPSession(t, "http://"+addr, resp.Header.Get(hdrMCPSessionID))
	cancel()
	select {
	case err = <-errCh:
		if err != nil {
			t.Fatalf("serveHTTP error: %v", err)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("serveHTTP did not shut down in time")
	}
}

// TestServeHTTP_NoInstanceAndNoHeader_IsRefused verifies that a deployment
// publishing no instance refuses a request that names none either, rather than
// resolving it to the public gitlab.com.
//
// The old contract, which this test asserted under its previous name, was that
// an absent header fell back to gitlab.com. That put the caller's token on the
// wire to a host they never named, which is the defect the multi-instance
// refusal already closes, so the fallback is gone (see
// serverpool.ErrMissingGitLabURL). Such a deployment can only exist at all with
// --allow-any-gitlab-url, where the operator has said the header chooses.
//
// The refusal must also name the header rather than blame the operator's
// configuration: with no header, an unresolvable instance used to mean only a
// mistyped --gitlab-url, and that message would now send the caller looking for
// someone else over an omission of their own.
func TestServeHTTP_NoInstanceAndNoHeader_IsRefused(t *testing.T) {
	cfg := &config.Config{
		GitLabURL:      "",
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		// The dynamic surface, explicitly: these are transport, auth and
		// routing tests, and none of them needs the pool's first request
		// to build the full individual catalog — which, under the race
		// detector, costs longer than any sane client timeout.
		ToolSurface:  config.ToolSurfaceDynamic,
		Tier:         edition.Free,
		TierExplicit: true,
		IgnoreScopes: true,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()

	errCh := serveHTTPInBackground(t, ctx, cfg, listener)

	waitForHTTPServerReady(t, addr, errCh)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr, strings.NewReader(body))
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	req.Header.Set("PRIVATE-TOKEN", testToken)

	resp, reqErr := testHTTPClient.Do(req)
	if reqErr != nil {
		cancel()
		t.Fatalf("request failed: %v", reqErr)
	}
	respBody := readAndCloseBody(t, resp)

	// Refused, and refused for the caller's own reason. The request never
	// reaches GitLab, so this stays hermetic without pinning the network
	// behavior the old fallback depended on.
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want %d: %s", resp.StatusCode, http.StatusBadRequest, respBody)
	}
	if !strings.Contains(respBody, serverpool.RequestOptionGitLabURL) {
		t.Errorf("the refusal must name the header the caller has to send: %s", respBody)
	}
	if strings.Contains(respBody, "contact the operator") {
		t.Errorf("a caller who omitted the header is not looking at a broken deployment: %s", respBody)
	}

	cancel()
	select {
	case err = <-errCh:
		if err != nil {
			t.Fatalf("serveHTTP error: %v", err)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("serveHTTP did not shut down in time")
	}
}

// TestServeHTTP_InvalidGitLabURLHeader verifies that requests are rejected
// when GITLAB-URL has an invalid scheme.
func TestServeHTTP_InvalidGitLabURLHeader(t *testing.T) {
	cfg := &config.Config{
		GitLabURL:      "",
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		// The dynamic surface, explicitly: these are transport, auth and
		// routing tests, and none of them needs the pool's first request
		// to build the full individual catalog — which, under the race
		// detector, costs longer than any sane client timeout.
		ToolSurface: config.ToolSurfaceDynamic,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()

	errCh := serveHTTPInBackground(t, ctx, cfg, listener)

	waitForHTTPServerReady(t, addr, errCh)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr, strings.NewReader(body))
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	req.Header.Set("PRIVATE-TOKEN", testToken)
	req.Header.Set("GITLAB-URL", "ftp://gitlab.example.com")

	resp, reqErr := testHTTPClient.Do(req)
	if reqErr != nil {
		cancel()
		t.Fatalf("request failed: %v", reqErr)
	}
	readAndCloseBody(t, resp)

	if resp.StatusCode == http.StatusOK {
		t.Error("expected non-200 for invalid GITLAB-URL header")
	}

	cancel()
	select {
	case err = <-errCh:
		if err != nil {
			t.Fatalf("serveHTTP error: %v", err)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("serveHTTP did not shut down in time")
	}
}

// TestServeHTTP_MissingToken verifies that the HTTP handler rejects requests
// without an authentication token by returning nil from the server factory.
func TestServeHTTP_MissingToken(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	cfg := &config.Config{
		GitLabURL:      mockGL.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		// The dynamic surface, explicitly: these are transport, auth and
		// routing tests, and none of them needs the pool's first request
		// to build the full individual catalog — which, under the race
		// detector, costs longer than any sane client timeout.
		ToolSurface: config.ToolSurfaceDynamic,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()

	errCh := serveHTTPInBackground(t, ctx, cfg, listener)

	waitForHTTPServerReady(t, addr, errCh)

	// Send request WITHOUT token.
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr, strings.NewReader(body))
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	// No PRIVATE-TOKEN header.

	resp, reqErr := testHTTPClient.Do(req)
	if reqErr != nil {
		cancel()
		t.Fatalf("request failed: %v", reqErr)
	}
	respBody := readAndCloseBody(t, resp)

	// The request gate rejects a credential-less POST before the MCP handler
	// runs, so the status is exactly 401 with an RFC 9110 challenge — not the
	// blanket 400 the SDK used to emit when the server factory returned nil.
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d: %s", resp.StatusCode, http.StatusUnauthorized, respBody)
	}
	if resp.Header.Get("WWW-Authenticate") == "" {
		t.Error("401 without WWW-Authenticate violates RFC 9110")
	}
	if !strings.Contains(respBody, "\"jsonrpc\"") {
		t.Errorf("body is not a JSON-RPC error: %s", respBody)
	}

	cancel()
	select {
	case err = <-errCh:
		if err != nil {
			t.Fatalf("serveHTTP error: %v", err)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("serveHTTP did not shut down in time")
	}
}

// TestHealthHandler_ReturnsOK verifies the /health endpoint returns 200 with
// JSON body containing status, version, and commit fields.
func TestHealthHandler_ReturnsOK(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/health", nil)
	healthHandler("", new(atomic.Bool))(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	if ct := rec.Header().Get(hdrContentType); ct != mimeJSON+"; charset=utf-8" && ct != mimeJSON {
		t.Fatalf("expected Content-Type %s, got %q", mimeJSON, ct)
	}

	var body healthResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if body.Status != "ok" {
		t.Errorf("expected status %q, got %q", "ok", body.Status)
	}
	if body.Version == "" {
		t.Error("expected non-empty version")
	}
	if body.Commit == "" {
		t.Error("expected non-empty commit")
	}
}

// TestNewHealthResponse_UptimeAndStartedAt verifies the two liveness fields
// against controlled instants: started_at must be RFC 3339 in UTC, and
// uptime_seconds must be whole seconds since that instant.
//
// Passing both instants in is what makes this deterministic — reading the
// package-level clock would make the expected value a moving target and would
// race with any parallel test that wrote to it.
func TestNewHealthResponse_UptimeAndStartedAt(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 8, 22, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name       string
		now        time.Time
		wantUptime int64
	}{
		{name: "same instant", now: start, wantUptime: 0},
		{name: "partial second truncates down", now: start.Add(1900 * time.Millisecond), wantUptime: 1},
		{name: "whole minute", now: start.Add(time.Minute), wantUptime: 60},
		{name: "two weeks", now: start.Add(14 * 24 * time.Hour), wantUptime: 1_209_600},
		{name: "observation before start is clamped", now: start.Add(-time.Hour), wantUptime: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := newHealthResponse(start, tc.now, "", false)
			if got.UptimeSeconds != tc.wantUptime {
				t.Errorf("uptime_seconds = %d, want %d", got.UptimeSeconds, tc.wantUptime)
			}
			if got.StartedAt != "2026-08-22T10:00:00Z" {
				t.Errorf("started_at = %q, want RFC 3339 UTC", got.StartedAt)
			}
		})
	}
}

// TestNewHealthResponse_StartedAtIsRFC3339InUTC pins the timestamp format and
// the UTC normalisation, so a non-UTC process clock cannot change the wire
// representation.
func TestNewHealthResponse_StartedAtIsRFC3339InUTC(t *testing.T) {
	t.Parallel()

	madrid, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Skipf("tzdata unavailable: %v", err)
	}
	start := time.Date(2026, 8, 22, 12, 0, 0, 0, madrid) // 10:00 UTC

	got := newHealthResponse(start, start, "", false)
	parsed, err := time.Parse(time.RFC3339, got.StartedAt)
	if err != nil {
		t.Fatalf("started_at %q does not parse as RFC 3339: %v", got.StartedAt, err)
	}
	if !parsed.Equal(start) {
		t.Errorf("started_at = %v, want the same instant as %v", parsed, start)
	}
	if !strings.HasSuffix(got.StartedAt, "Z") {
		t.Errorf("started_at = %q, want a UTC (Z) offset regardless of process timezone", got.StartedAt)
	}
}

// TestHealthHandler_ExposesLivenessFields checks the wired endpoint: the two
// fields reach the JSON body, and they agree with each other.
func TestHealthHandler_ExposesLivenessFields(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	healthHandler("", new(atomic.Bool))(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/health", nil))

	var body healthResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	startedAt, err := time.Parse(time.RFC3339, body.StartedAt)
	if err != nil {
		t.Fatalf("started_at %q does not parse as RFC 3339: %v", body.StartedAt, err)
	}
	if startedAt.After(time.Now()) {
		t.Errorf("started_at %v is in the future", startedAt)
	}
	if body.UptimeSeconds < 0 {
		t.Errorf("uptime_seconds = %d, want a non-negative value", body.UptimeSeconds)
	}
	// The two fields describe the same interval, so uptime cannot outrun the
	// gap since started_at. A unit slip (milliseconds, nanoseconds) trips this.
	if elapsed := int64(time.Since(startedAt).Seconds()) + 1; body.UptimeSeconds > elapsed {
		t.Errorf("uptime_seconds = %d exceeds %d seconds elapsed since started_at", body.UptimeSeconds, elapsed)
	}
}

// TestLogIgnoredRequestOptions verifies ignored per-request MCP options are
// logged without panicking and skipped when no options were ignored.
func TestLogIgnoredRequestOptions(t *testing.T) {
	logIgnoredRequestOptions("glpat-123456", serverpool.RequestOptions{})
	logIgnoredRequestOptions("glpat-123456", serverpool.RequestOptions{IgnoredOptions: []string{"GITLAB_URL"}})
}

// TestResolveHTTPTier verifies that the --tier flag resolves to the expected
// tier and explicit flag, including the unset (detect) and invalid cases.
func TestResolveHTTPTier(t *testing.T) {
	tests := []struct {
		name         string
		tier         string
		tierSet      bool
		wantTier     edition.Tier
		wantExplicit bool
		wantErr      bool
	}{
		{name: "unset detects", tierSet: false, wantTier: edition.Free, wantExplicit: false},
		{name: "free", tier: "free", tierSet: true, wantTier: edition.Free, wantExplicit: true},
		{name: "ce", tier: "ce", tierSet: true, wantTier: edition.Free, wantExplicit: true},
		{name: "premium", tier: "premium", tierSet: true, wantTier: edition.Premium, wantExplicit: true},
		{name: "ultimate", tier: "ultimate", tierSet: true, wantTier: edition.Ultimate, wantExplicit: true},
		{name: "invalid", tier: "platinum", tierSet: true, wantErr: true},
		// Each half of the guard decides alone: a value nobody marked as passed
		// pins nothing, and a flag passed blank asks for detection rather than
		// for a tier named by an empty string.
		{name: "a tier never marked as set is detected", tier: "premium", tierSet: false, wantTier: edition.Free, wantExplicit: false},
		{name: "a tier set blank is detected", tier: "  ", tierSet: true, wantTier: edition.Free, wantExplicit: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hcfg := &httpConfig{tier: tt.tier, tierSet: tt.tierSet}
			tier, explicit, err := resolveHTTPTier(hcfg)
			if tt.wantErr {
				if err == nil {
					t.Fatal("resolveHTTPTier() error = nil, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveHTTPTier() error = %v", err)
			}
			if tier != tt.wantTier {
				t.Errorf("tier = %v, want %v", tier, tt.wantTier)
			}
			if explicit != tt.wantExplicit {
				t.Errorf("explicit = %v, want %v", explicit, tt.wantExplicit)
			}
		})
	}
}

// TestDoToolSearch_AnswersTheSameOnEverySurface pins the fix for a search
// that answered nothing on the surface most deployments run.
//
// It used to list a server's REGISTERED tools, and the default dynamic surface
// registers two, so "issue list" found nothing at all unless the operator had
// configured the individual surface. The catalog is the same whatever the
// surface, so the actions found are now the same too, and the surface decides
// only how each row says to call one.
func TestDoToolSearch_AnswersTheSameOnEverySurface(t *testing.T) {
	tests := []struct {
		name        string
		toolSurface string
		wantCall    string
		// wantTool is what the row's TOOL column carries for issue.list.
		wantTool string
	}{
		{name: "dynamic", toolSurface: config.ToolSurfaceDynamic, wantCall: "gitlab_execute_action", wantTool: "gitlab_issue_list"},
		{name: "meta", toolSurface: config.ToolSurfaceMeta, wantCall: "gitlab_issue action=list", wantTool: "gitlab_issue action=list"},
		{name: "individual", toolSurface: config.ToolSurfaceIndividual, wantCall: "gitlab_issue_list", wantTool: "gitlab_issue_list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout := captureStdout(t)

			if searchErr := doToolSearch("issue list", tt.toolSurface, edition.Free); searchErr != nil {
				t.Fatalf("doToolSearch() error: %v", searchErr)
			}
			out := stdout()
			if !strings.Contains(out, "issue.list") {
				t.Errorf("stdout = %q, want the canonical action ID a caller passes to gitlab_execute_action", out)
			}
			if !strings.Contains(out, tt.wantCall) {
				t.Errorf("stdout = %q, want it to name %q, which is how this surface calls that action", out, tt.wantCall)
			}
			// The header names the tier and the surface each in its place, and
			// each row carries the action ID first and the call form after it.
			if want := fmt.Sprintf(`matching "issue list" (tier free, %s surface):`, tt.toolSurface); !strings.Contains(out, want) {
				t.Errorf("stdout = %q, want the header to carry %q", out, want)
			}
			if want := fmt.Sprintf("\n%-42s %s", "issue.list", tt.wantTool); !strings.Contains(out, want) {
				t.Errorf("stdout = %q, want a row %q", out, want)
			}
		})
	}
}

// TestDoToolSearch_TheServerSelfDiagnostics_AreFoundLikeAnyOtherAction covers
// the one group the search catalog has to ask for: the server's own
// self-diagnostics are not a domain's specs, so the catalog carries them only
// when it is built with the maintenance group, and every surface serves them.
// A search that could not find the action a person reaches for when a token
// stops working would be the search failing exactly when it is needed.
func TestDoToolSearch_TheServerSelfDiagnostics_AreFoundLikeAnyOtherAction(t *testing.T) {
	stdout := captureStdout(t)

	if searchErr := doToolSearch("server status", config.ToolSurfaceMeta, edition.Free); searchErr != nil {
		t.Fatalf("doToolSearch() error: %v", searchErr)
	}
	out := stdout()
	if want := fmt.Sprintf("\n%-42s %s", "server.status", "gitlab_server action=status"); !strings.Contains(out, want) {
		t.Errorf("stdout = %q, want a row %q", out, want)
	}
}

// TestToolSearchSettings_FlagsBeatTheEnvironmentAndTheEnvironmentIsRead pins
// the precedence of the two settings a search runs under.
//
// The dispatch used to read the HTTP flags alone, so a stdio deployment that
// had set GITLAB_MCP_TOOL_SURFACE or GITLAB_MCP_TIER searched the default
// surface at the Free tier whatever it was configured to serve, and an
// Ultimate-only action the operator could see in their own client was not
// found.
func TestToolSearchSettings_FlagsBeatTheEnvironmentAndTheEnvironmentIsRead(t *testing.T) {
	tests := []struct {
		name        string
		env         map[string]string
		hcfg        httpConfig
		wantSurface string
		wantTier    edition.Tier
	}{
		{
			name:        "nothing set at all",
			wantSurface: config.DefaultToolSurface,
			wantTier:    edition.Free,
		},
		{
			name:        "the environment alone",
			env:         map[string]string{"GITLAB_MCP_TOOL_SURFACE": "individual", "GITLAB_MCP_TIER": "ultimate"},
			wantSurface: config.ToolSurfaceIndividual,
			wantTier:    edition.Ultimate,
		},
		{
			name:        "the retired spellings decide nothing",
			env:         map[string]string{"GITLAB_MCP_META_TOOLS": "true", "GITLAB_ENTERPRISE": "true"},
			wantSurface: config.ToolSurfaceDynamic,
			wantTier:    edition.Free,
		},
		{
			name:        "a flag over the environment",
			env:         map[string]string{"GITLAB_MCP_TOOL_SURFACE": "individual", "GITLAB_MCP_TIER": "ultimate"},
			hcfg:        httpConfig{toolSurface: config.ToolSurfaceMeta, tier: "premium", tierSet: true},
			wantSurface: config.ToolSurfaceMeta,
			wantTier:    edition.Premium,
		},
		{
			name:        "the flag over the environment, the other way round",
			env:         map[string]string{"GITLAB_MCP_TOOL_SURFACE": "meta"},
			hcfg:        httpConfig{toolSurface: config.ToolSurfaceIndividual},
			wantSurface: config.ToolSurfaceIndividual,
			wantTier:    edition.Free,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearToolSearchEnv(t)
			for name, value := range tt.env {
				t.Setenv(name, value)
			}

			hcfg := tt.hcfg
			surface, tier, err := toolSearchSettings(&hcfg)
			if err != nil {
				t.Fatalf("toolSearchSettings() error = %v", err)
			}
			if surface != tt.wantSurface {
				t.Errorf("surface = %q, want %q", surface, tt.wantSurface)
			}
			if tier != tt.wantTier {
				t.Errorf("tier = %v, want %v", tier, tt.wantTier)
			}
		})
	}
}

// TestToolSearchSettings_RefusesAValueItCannotParse pins that a mistyped
// surface or tier is reported rather than silently replaced by the default,
// whichever layer it came from.
func TestToolSearchSettings_RefusesAValueItCannotParse(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		hcfg httpConfig
		want string
	}{
		{name: "an unknown surface in the environment", env: map[string]string{"GITLAB_MCP_TOOL_SURFACE": "sideways"}, want: "TOOL_SURFACE"},
		{name: "an unknown surface on the flag", hcfg: httpConfig{toolSurface: "sideways"}, want: "TOOL_SURFACE"},
		{name: "an unknown tier in the environment", env: map[string]string{"GITLAB_MCP_TIER": "platinum"}, want: "TIER"},
		{name: "an unknown tier on the flag", hcfg: httpConfig{tier: "platinum", tierSet: true}, want: "tier"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearToolSearchEnv(t)
			for name, value := range tt.env {
				t.Setenv(name, value)
			}

			hcfg := tt.hcfg
			_, _, err := toolSearchSettings(&hcfg)
			if err == nil {
				t.Fatal("toolSearchSettings() = nil error, want the value refused")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to name %q", err, tt.want)
			}
		})
	}
}

// clearToolSearchEnv removes every variable the search resolves its surface
// and tier from, so a developer's own shell cannot decide what a case
// observes.
func clearToolSearchEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"GITLAB_MCP_TOOL_SURFACE", "TOOL_SURFACE",
		"GITLAB_MCP_TIER", "TIER",
	} {
		t.Setenv(name, "")
	}
}

// TestToolSearchCallForm_NamesWhatEachSurfaceRegisters covers the one column
// that differs per surface, including the action no surface names a tool for.
func TestToolSearchCallForm_NamesWhatEachSurfaceRegisters(t *testing.T) {
	action := actioncatalog.Action{
		ID:             "issue.list",
		ToolName:       "gitlab_issue",
		Domain:         "issue",
		Name:           "list",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_issue_list"},
	}
	unprojected := actioncatalog.Action{ID: "issue.hidden", ToolName: "gitlab_issue", Domain: "issue", Name: "hidden"}
	guided := actioncatalog.Action{
		ID:             "interactive.issue_create",
		ToolName:       "gitlab_interactive",
		Domain:         "interactive",
		Name:           "issue_create",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_interactive_issue_create"},
	}

	tests := []struct {
		name       string
		surface    string
		action     actioncatalog.Action
		standalone bool
		want       string
	}{
		{name: "dynamic names the individual tool as a cross-reference", surface: config.ToolSurfaceDynamic, action: action, want: "gitlab_issue_list"},
		{name: "individual names the tool it registers", surface: config.ToolSurfaceIndividual, action: action, want: "gitlab_issue_list"},
		{name: "meta names the group tool and the action argument", surface: config.ToolSurfaceMeta, action: action, want: "gitlab_issue action=list"},
		{name: "an action with no individual tool", surface: config.ToolSurfaceIndividual, action: unprojected, want: toolSearchNoTool},
		// The guided flows and project discovery are tools of their own on
		// meta, one per action, and take no action argument.
		{name: "meta names a standalone action's own tool", surface: config.ToolSurfaceMeta, action: guided, standalone: true, want: "gitlab_interactive_issue_create"},
		{name: "meta, a standalone action with no tool of its own", surface: config.ToolSurfaceMeta, action: unprojected, standalone: true, want: toolSearchNoTool},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := toolSearchCallForm(tt.surface, tt.action, tt.standalone); got != tt.want {
				t.Errorf("toolSearchCallForm(%q) = %q, want %q", tt.surface, got, tt.want)
			}
		})
	}
}

// metaActionEnum reads the values a meta tool's action argument accepts out of
// its input schema, or nil for a tool that takes no action argument.
func metaActionEnum(t *testing.T, schema any) map[string]bool {
	t.Helper()
	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("marshaling an input schema: %v", err)
	}
	var shape struct {
		Properties map[string]struct {
			Enum []string `json:"enum"`
		} `json:"properties"`
	}
	if err = json.Unmarshal(raw, &shape); err != nil {
		t.Fatalf("reading an input schema: %v", err)
	}
	property, ok := shape.Properties["action"]
	if !ok {
		return nil
	}
	enum := make(map[string]bool, len(property.Enum))
	for _, value := range property.Enum {
		enum[value] = true
	}
	return enum
}

// TestToolSearchCallForm_MetaNamesOnlyWhatTheMetaSurfaceServes holds every
// meta call form the search prints, for every action at the tier carrying the
// most, to what a meta server at that tier lists: the tool has to be in
// tools/list, a dispatcher's action has to be in its action enum, and a tool
// called without an action has to take none. The five standalone actions were
// printed as `gitlab_interactive action=issue_create` and
// `gitlab_discover_project action=resolve`, and neither call exists on meta.
func TestToolSearchCallForm_MetaNamesOnlyWhatTheMetaSurfaceServes(t *testing.T) {
	t.Cleanup(tools.SetMetaParamSchemaScoped(tools.MetaParamSchema()))
	catalog, err := buildToolSearchCatalog(edition.Ultimate)
	if err != nil {
		t.Fatalf("buildToolSearchCatalog: %v", err)
	}
	server := createServerWithin(t, newMockGitLabClient(t), &config.ServerConfig{
		ToolSurface:  config.ToolSurfaceMeta,
		Tier:         edition.Ultimate,
		TierExplicit: true,
	})
	listed, err := connectSessionAs(t, server, &mcp.Implementation{Name: "test-client", Version: "1.0.0"}).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	served := make(map[string]map[string]bool, len(listed.Tools))
	for _, tool := range listed.Tools {
		served[tool.Name] = metaActionEnum(t, tool.InputSchema)
	}

	standalone := standaloneToolGroups(catalog)
	actions := catalog.Actions()
	if len(actions) == 0 {
		t.Fatal("the search catalog carries no actions")
	}
	for _, action := range actions {
		form := toolSearchCallForm(config.ToolSurfaceMeta, action, standalone[action.ToolName])
		tool, actionName, dispatched := strings.Cut(form, " action=")
		enum, listedTool := served[tool]
		switch {
		case !listedTool:
			t.Errorf("%s: meta call form %q names a tool the meta surface does not list", action.ID, form)
		case dispatched && !enum[actionName]:
			t.Errorf("%s: meta call form %q names an action %s does not accept", action.ID, form, tool)
		case !dispatched && enum != nil:
			t.Errorf("%s: meta call form %q calls the dispatcher %s with no action", action.ID, form, tool)
		}
	}
}

// TestMatchCatalogActions_MatchesEveryNameAnActionAnswersTo covers what the
// search reads: a person types the canonical ID, the tool name they saw in a
// client, an alias, a tag, or words from the description, and each has to
// find the action.
func TestMatchCatalogActions_MatchesEveryNameAnActionAnswersTo(t *testing.T) {
	actions := []actioncatalog.Action{
		{
			ID:             "issue.list",
			ToolName:       "gitlab_issue",
			Domain:         "issue",
			Name:           "list",
			Aliases:        []string{"issues.search"},
			Tags:           []string{"triage"},
			IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_issue_list", Description: "List issues in a project."},
		},
		{
			// A verb-first individual name, the legacy form, so that the meta
			// group tool's name is found through the group tool alone.
			ID:             "project.get",
			ToolName:       "gitlab_project",
			Domain:         "project",
			Name:           "get",
			IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_get_project", Description: "Get one project."},
		},
	}

	tests := []struct {
		name  string
		terms []string
		want  []string
	}{
		{name: "the canonical ID", terms: []string{"issue.list"}, want: []string{"issue.list"}},
		{name: "the individual tool name", terms: []string{"gitlab_issue_list"}, want: []string{"issue.list"}},
		{name: "the meta group tool", terms: []string{"gitlab_project"}, want: []string{"project.get"}},
		{name: "an alias", terms: []string{"issues.search"}, want: []string{"issue.list"}},
		{name: "a tag", terms: []string{"triage"}, want: []string{"issue.list"}},
		{name: "words from the description", terms: []string{"list", "project"}, want: []string{"issue.list"}},
		{name: "the domain alone, through the ID", terms: []string{"issue"}, want: []string{"issue.list"}},
		{name: "the action name alone, through the ID", terms: []string{"get"}, want: []string{"project.get"}},
		{name: "every term must match", terms: []string{"issue", "nothing-matches-this"}, want: nil},
		{name: "a term matching both", terms: []string{"gitlab_"}, want: []string{"issue.list", "project.get"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matches := matchCatalogActions(actions, tt.terms, config.ToolSurfaceDynamic, nil)
			got := make([]string, 0, len(matches))
			for _, match := range matches {
				got = append(got, match.action)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("matchCatalogActions(%v) = %v, want %v", tt.terms, got, tt.want)
			}
		})
	}
}

// TestBuildToolSearchCatalog_EveryIDJoinsItsDomainAndName holds the premise
// the search text rests on: the domain and the action name are searched only
// through the canonical ID, which is right only while every action the search
// reads carries an ID made of exactly those two halves. The catalog enforces
// that as it is built, and this reads the catalog a search actually builds, at
// the tier that carries the most actions, so a builder that stops enforcing it
// fails here rather than in a search that quietly stops finding a domain.
func TestBuildToolSearchCatalog_EveryIDJoinsItsDomainAndName(t *testing.T) {
	catalog, err := buildToolSearchCatalog(edition.Ultimate)
	if err != nil {
		t.Fatalf("buildToolSearchCatalog: %v", err)
	}
	actions := catalog.Actions()
	if len(actions) == 0 {
		t.Fatal("the search catalog carries no actions")
	}
	for _, action := range actions {
		if want := actioncatalog.ActionID(action.Domain + "." + action.Name); action.ID != want {
			t.Errorf("action ID %q, want %q from its domain %q and name %q", action.ID, want, action.Domain, action.Name)
		}
	}
}

// TestMatchCatalogActions_EachColumnCarriesItsOwnValue covers the row a match
// becomes rather than which actions match: the canonical ID, the way the
// surface names the call, and the summary each sit in their own column. The
// printed table carries all three on one line, so a test reading the output
// for a substring cannot tell a call form printed under DESCRIPTION from one
// printed under TOOL.
func TestMatchCatalogActions_EachColumnCarriesItsOwnValue(t *testing.T) {
	action := actioncatalog.Action{
		ID:             "issue.list",
		ToolName:       "gitlab_issue",
		Domain:         "issue",
		Name:           "list",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_issue_list", Description: "List issues in a project."},
	}

	matches := matchCatalogActions([]actioncatalog.Action{action}, []string{"issue"}, config.ToolSurfaceMeta, nil)

	if len(matches) != 1 {
		t.Fatalf("matchCatalogActions() = %v, want the one action", matches)
	}
	want := toolSearchMatch{
		action:      "issue.list",
		tool:        "gitlab_issue action=list",
		description: "List issues in a project.",
	}
	if matches[0] != want {
		t.Errorf("match = %+v, want %+v", matches[0], want)
	}
}

// TestToolSearchDescription_AnActionCommunityEditionLacks_SaysTheBuild covers
// the mark of the rows a search lists without knowing which build an instance
// runs, over the catalog a search reads and at a length the table cuts.
func TestToolSearchDescription_AnActionCommunityEditionLacks_SaysTheBuild(t *testing.T) {
	catalog, err := buildToolSearchCatalog(edition.Free)
	if err != nil {
		t.Fatalf("buildToolSearchCatalog: %v", err)
	}
	for id, mark := range map[actioncatalog.ActionID]string{
		"admin.license_get":       "[Enterprise Edition build only] ",
		"release.evidence_create": "[Enterprise Edition build only] ",
		"group.wiki_list":         "[Premium, or Enterprise Edition with registration features] ",
		"release.get":             "",
	} {
		t.Run(string(id), func(t *testing.T) {
			action, ok := catalog.Action(id)
			if !ok {
				t.Fatalf("a search at Free does not list %s", id)
			}
			if got, want := toolSearchDescription(action), mark+truncateDescription(actionSearchDescription(action)); got != want {
				t.Errorf("the row reads %q, want %q", got, want)
			}
		})
	}
}

// TestActionSearchDescription_FallsBackToUsage covers an action with no
// individual tool description, which the meta-only ones have.
func TestActionSearchDescription_FallsBackToUsage(t *testing.T) {
	action := actioncatalog.Action{ID: "issue.hidden", Usage: "  the usage line  "}
	if got := actionSearchDescription(action); got != "the usage line" {
		t.Errorf("actionSearchDescription() = %q, want the trimmed usage line", got)
	}
}

// TestTruncateDescription_KeepsTheTableOneLinePerAction pins the width the
// table is printed at, including the boundary where truncation starts.
func TestTruncateDescription_KeepsTheTableOneLinePerAction(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "short enough to print whole", input: "List issues.", want: "List issues."},
		{name: "exactly the width", input: strings.Repeat("a", 80), want: strings.Repeat("a", 80)},
		{name: "one over the width", input: strings.Repeat("a", 81), want: strings.Repeat("a", 77) + "..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := truncateDescription(tt.input); got != tt.want {
				t.Errorf("truncateDescription() = %q (%d chars), want %q", got, len([]rune(got)), tt.want)
			}
		})
	}
}

// TestDoToolSearch_AnEmptyQueryDoesNothing covers the guard on a query of
// only whitespace, which the flag can carry.
func TestDoToolSearch_AnEmptyQueryDoesNothing(t *testing.T) {
	stdout := captureStdout(t)
	if err := doToolSearch("   ", config.ToolSurfaceDynamic, edition.Free); err != nil {
		t.Fatalf("doToolSearch() error = %v", err)
	}
	if out := stdout(); out != "" {
		t.Errorf("stdout = %q, want nothing printed for a query with no terms", out)
	}
}

// TestRunToolSearch_ErrorExits verifies runToolSearch reports doToolSearch
// failures and exits with status 1 through the CLI wrapper path.
func TestRunToolSearch_ErrorExits(t *testing.T) {
	originalRunner := toolSearchRunner
	originalExit := exitProcess
	originalStderr := os.Stderr
	readPipe, writePipe, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}

	type exitCode int
	toolSearchRunner = func(_, _ string, _ edition.Tier) error {
		return errors.New("forced search failure")
	}
	exitProcess = func(code int) { panic(exitCode(code)) }
	os.Stderr = writePipe
	t.Cleanup(func() {
		toolSearchRunner = originalRunner
		exitProcess = originalExit
		os.Stderr = originalStderr
	})

	defer func() {
		panicValue := recover()
		if panicValue == nil {
			t.Fatal("runToolSearch() did not exit")
		}
		code, ok := panicValue.(exitCode)
		if !ok {
			panic(panicValue)
		}
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		_ = writePipe.Close()
		stderr, readErr := io.ReadAll(readPipe)
		if readErr != nil {
			t.Fatalf("ReadAll stderr: %v", readErr)
		}
		if !strings.Contains(string(stderr), "forced search failure") {
			t.Fatalf("stderr = %q, want forced error", string(stderr))
		}
	}()

	runToolSearch("project", config.ToolSurfaceMeta, edition.Free)
}

// TestParseLogLevel verifies that LOG_LEVEL values map to correct slog levels.
func TestParseLogLevel(t *testing.T) {
	tests := []struct {
		input string
		want  slog.Level
	}{
		{"debug", slog.LevelDebug},
		{"DEBUG", slog.LevelDebug},
		{"info", slog.LevelInfo},
		{"warn", slog.LevelWarn},
		{"warning", slog.LevelWarn},
		{"error", slog.LevelError},
		{"", slog.LevelInfo},
		{"unknown", slog.LevelInfo},
		{" debug ", slog.LevelDebug},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			if got := parseLogLevel(tt.input); got != tt.want {
				t.Errorf("parseLogLevel(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

// newMockGitLabServerWithUser creates a mock GitLab that handles both
// /api/v4/version and /api/v4/user (required by the OAuth verifier).
func newMockGitLabServerWithUser(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/version":
			w.Header().Set(hdrContentType, mimeJSON)
			writeJSON(t, w, map[string]string{"version": "16.0.0", "revision": "test"})
		case "/api/v4/user":
			token := r.Header.Get("PRIVATE-TOKEN")
			if token == "" {
				if after, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
					token = after
				}
			}
			if token == testToken {
				w.Header().Set(hdrContentType, mimeJSON)
				writeJSON(t, w, map[string]any{
					"id":       42,
					"username": "testuser",
					"name":     "Test User",
				})
			} else {
				http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// oauthAddr starts serveHTTP in OAuth mode and returns the listen address.
// Caller must cancel the context and drain errCh when done.
func oauthAddr(t *testing.T, ctx context.Context, cfg *config.Config) (string, <-chan error) {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()

	errCh := serveHTTPInBackground(t, ctx, cfg, listener)
	waitForHTTPServerReady(t, addr, errCh) //nolint:contextcheck // test helper: uses its own probe deadline
	return addr, errCh
}

// readinessConsecutiveSuccesses is the number of consecutive successful
// /health probes required before waitForHTTPServerReady considers the server
// ready. Two probes filter out a transient state where the listener is bound
// but the HTTP handler is not yet fully wired.
const readinessConsecutiveSuccesses = 2

// testHTTPLivenessTimeout bounds how long the HTTP-server tests wait for a
// liveness transition — readiness probing and graceful shutdown. It is
// deliberately generous: a healthy server reaches these states in
// milliseconds, so a larger budget never slows a passing test and only
// tolerates scheduling stalls under the race detector or on a loaded CI
// runner. Using a single shared value keeps these waits deterministic instead
// of flaking against a tight fixed 5s budget. A wait on a whole registration
// is not a liveness transition and takes testCatalogBuildTimeout instead,
// since under the race detector the largest surface takes tens of seconds to
// register.
const testHTTPLivenessTimeout = 30 * time.Second

// readAndCloseBody consumes the response body and closes it immediately,
// returning the contents for assertions.
//
// Callers that later cancel a serveHTTP context MUST use this instead of a
// deferred Close. http.Server.Shutdown waits for connections to return to
// idle, and a connection whose response body the client has not consumed is
// not idle: a deferred close still holds it open while Shutdown is running, so
// Shutdown burns its whole budget and returns "context deadline exceeded".
// Locally the client has usually drained a small body already and the race is
// invisible; on a loaded CI runner it is not.
func readAndCloseBody(t *testing.T, resp *http.Response) string {
	t.Helper()

	body, err := io.ReadAll(resp.Body)
	if closeErr := resp.Body.Close(); closeErr != nil {
		t.Errorf("closing response body: %v", closeErr)
	}
	if err != nil {
		t.Errorf("reading response body: %v", err)
	}
	return string(body)
}

// waitForHTTPServerReady polls /health until the HTTP server is reachable,
// or fails fast if serveHTTP exits early with an error.
//
// Requires readinessConsecutiveSuccesses consecutive successful probes to
// filter out transient startup states (e.g., the listener has been bound but
// the HTTP handler is not yet fully wired). After confirming readiness, idle
// connections are closed so the next request from the test opens a fresh TCP
// connection — this prevents flaky "connection refused" failures on slow CI
// runners caused by reusing a keep-alive socket whose peer has not yet
// finalized accept loop setup.
func waitForHTTPServerReady(t *testing.T, addr string, errCh <-chan error) {
	t.Helper()

	deadline := time.Now().Add(testHTTPLivenessTimeout)
	consecutiveOK := 0
	for time.Now().Before(deadline) {
		select {
		case err := <-errCh:
			if err != nil {
				t.Fatalf("serveHTTP exited before accepting requests: %v", err)
			}
			t.Fatal("serveHTTP exited before accepting requests")
		default:
		}

		req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/health", nil)
		if reqErr != nil {
			t.Fatalf("failed to build readiness request: %v", reqErr)
		}

		resp, doErr := testHTTPClient.Do(req)
		if doErr == nil {
			resp.Body.Close()
			consecutiveOK++
			if consecutiveOK >= readinessConsecutiveSuccesses {
				testHTTPClient.CloseIdleConnections()
				return
			}
		} else {
			consecutiveOK = 0
		}

		time.Sleep(20 * time.Millisecond)
	}

	t.Fatalf("HTTP server at %s was not ready within timeout", addr)
}

// TestServeHTTP_OAuthMode_MetadataEndpoint verifies that OAuth mode serves
// the RFC 9728 Protected Resource Metadata at /.well-known/oauth-protected-resource.
func TestServeHTTP_OAuthMode_MetadataEndpoint(t *testing.T) {
	mockGL := newMockGitLabServerWithUser(t)
	cfg := &config.Config{
		GitLabURL:      mockGL.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		// The dynamic surface, explicitly: these are transport, auth and
		// routing tests, and none of them needs the pool's first request
		// to build the full individual catalog — which, under the race
		// detector, costs longer than any sane client timeout.
		ToolSurface:   config.ToolSurfaceDynamic,
		AuthMode:      "oauth",
		PublicURL:     "http://localhost:8080",
		OAuthCacheTTL: config.DefaultOAuthCacheTTL,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addr, errCh := oauthAddr(t, ctx, cfg)

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet,
		"http://"+addr+"/.well-known/oauth-protected-resource", nil)
	resp, err := testHTTPClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("metadata request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200 OK, got %d: %s", resp.StatusCode, string(body))
	}

	var meta map[string]any
	if decErr := json.NewDecoder(resp.Body).Decode(&meta); decErr != nil {
		t.Fatalf("failed to decode metadata JSON: %v", decErr)
	}

	servers, ok := meta["authorization_servers"].([]any)
	if !ok || len(servers) == 0 {
		t.Fatalf("missing authorization_servers in metadata: %v", meta)
	}
	if servers[0] != mockGL.URL {
		t.Errorf("authorization_servers[0] = %q, want %q", servers[0], mockGL.URL)
	}

	cancel()
	select {
	case srvErr := <-errCh:
		if srvErr != nil {
			t.Fatalf("serveHTTP error: %v", srvErr)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("shutdown timeout")
	}
}

// TestServeHTTP_OAuthMode_SeveralInstances_TheHeaderChooses covers the
// resolver oauth mode verifies against when more than one instance is
// published: a request naming none is refused before the bearer goes
// anywhere, one naming an instance outside the list is refused as
// misaddressed, and one naming a published instance is verified against it
// and served.
func TestServeHTTP_OAuthMode_SeveralInstances_TheHeaderChooses(t *testing.T) {
	first := newMockGitLabServerWithUser(t)
	second := newMockGitLabServerWithUser(t)
	cfg := &config.Config{
		GitLabURL:      first.URL,
		GitLabURLs:     []string{first.URL, second.URL},
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		ToolSurface:    config.ToolSurfaceDynamic,
		AuthMode:       config.AuthModeOAuth,
		PublicURL:      "https://mcp.example.com",
		OAuthCacheTTL:  config.DefaultOAuthCacheTTL,
		Stateless:      true,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr, errCh := oauthAddr(t, ctx, cfg)

	cases := []struct {
		name       string
		instance   string
		wantStatus int
		wantBody   string
	}{
		{name: "no instance selected", instance: "", wantStatus: http.StatusBadRequest, wantBody: second.URL},
		{name: "an unpublished instance", instance: "https://unpublished.example.com", wantStatus: http.StatusForbidden, wantBody: "does not serve"},
		{name: "the second published instance", instance: second.URL, wantStatus: http.StatusOK, wantBody: "protocolVersion"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr+"/mcp", strings.NewReader(body))
			if err != nil {
				t.Fatalf("build request: %v", err)
			}
			req.Header.Set(hdrContentType, mimeJSON)
			req.Header.Set("Accept", mimeJSONSSE)
			req.Header.Set("Authorization", "Bearer "+testToken)
			if tc.instance != "" {
				req.Header.Set(serverpool.RequestOptionGitLabURL, tc.instance)
			}
			resp, err := testHTTPClient.Do(req)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			got := readAndCloseBody(t, resp)
			if resp.StatusCode != tc.wantStatus {
				t.Errorf("status = %d, want %d: %s", resp.StatusCode, tc.wantStatus, got)
			}
			if !strings.Contains(got, tc.wantBody) {
				t.Errorf("body = %q, want it to carry %q", got, tc.wantBody)
			}
		})
	}

	cancel()
	select {
	case srvErr := <-errCh:
		if srvErr != nil {
			t.Fatalf("serveHTTP error: %v", srvErr)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("shutdown timeout")
	}
}

// TestServeHTTP_PinnedApplicationsAndTrustedProxy_AreWiredInBothAuthModes
// covers the two registrations that depend on configuration nothing else in
// this file sets: a pinned OAuth application, which oauth mode announces at
// startup because it turns every personal access token away, and a trusted
// proxy header, which gives both auth modes a transport budget with its own
// periodic sweep. What is asserted is the startup line and that the server
// comes up and serves /health with the extra machinery in place.
func TestServeHTTP_PinnedApplicationsAndTrustedProxy_AreWiredInBothAuthModes(t *testing.T) {
	cases := []struct {
		name     string
		authMode string
		wantLog  string
	}{
		{name: "oauth mode", authMode: config.AuthModeOAuth, wantLog: "admitting only tokens issued to the pinned OAuth applications"},
		{name: "legacy mode", authMode: config.AuthModeLegacy, wantLog: "starting MCP server in HTTP mode"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logged := captureLogMessages(t)
			gitlab := newMockGitLabServerWithUser(t)
			cfg := &config.Config{
				GitLabURL:          gitlab.URL,
				MaxHTTPClients:     config.DefaultMaxHTTPClients,
				SessionTimeout:     config.DefaultSessionTimeout,
				ToolSurface:        config.ToolSurfaceDynamic,
				AuthMode:           tc.authMode,
				PublicURL:          "https://mcp.example.com",
				OAuthCacheTTL:      config.DefaultOAuthCacheTTL,
				OAuthClientUIDs:    []string{"0123456789abcdef"},
				TrustedProxyHeader: "X-Forwarded-For",
				TrustedProxies:     []string{"127.0.0.1"},
				Stateless:          true,
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			addr, errCh := oauthAddr(t, ctx, cfg)

			if !logged(tc.wantLog) {
				t.Errorf("startup log lacks %q", tc.wantLog)
			}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/health", nil)
			if err != nil {
				t.Fatalf("build request: %v", err)
			}
			resp, err := testHTTPClient.Do(req)
			if err != nil {
				t.Fatalf("health request: %v", err)
			}
			readAndCloseBody(t, resp)
			if resp.StatusCode != http.StatusOK {
				t.Errorf("/health = %d, want %d", resp.StatusCode, http.StatusOK)
			}

			cancel()
			select {
			case srvErr := <-errCh:
				if srvErr != nil {
					t.Fatalf("serveHTTP error: %v", srvErr)
				}
			case <-time.After(testHTTPLivenessTimeout):
				t.Fatal("shutdown timeout")
			}
		})
	}
}

// TestServeHTTP_OAuthMode_RejectsUnauthenticated verifies that OAuth mode
// rejects requests without a Bearer token with 401.
func TestServeHTTP_OAuthMode_RejectsUnauthenticated(t *testing.T) {
	mockGL := newMockGitLabServerWithUser(t)
	cfg := &config.Config{
		GitLabURL:      mockGL.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		// The dynamic surface, explicitly: these are transport, auth and
		// routing tests, and none of them needs the pool's first request
		// to build the full individual catalog — which, under the race
		// detector, costs longer than any sane client timeout.
		ToolSurface:   config.ToolSurfaceDynamic,
		AuthMode:      "oauth",
		PublicURL:     "http://localhost:8080",
		OAuthCacheTTL: config.DefaultOAuthCacheTTL,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addr, errCh := oauthAddr(t, ctx, cfg)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr, strings.NewReader(body))
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)

	resp, err := testHTTPClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", resp.StatusCode)
	}

	cancel()
	select {
	case srvErr := <-errCh:
		if srvErr != nil {
			t.Fatalf("serveHTTP error: %v", srvErr)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("shutdown timeout")
	}
}

// TestServeHTTP_OAuthMode_AcceptsValidBearer verifies that OAuth mode accepts
// a valid Bearer token and returns a successful MCP initialize response.
func TestServeHTTP_OAuthMode_AcceptsValidBearer(t *testing.T) {
	mockGL := newMockGitLabServerWithUser(t)
	cfg := &config.Config{
		GitLabURL:      mockGL.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		// The dynamic surface, explicitly: these are transport, auth and
		// routing tests, and none of them needs the pool's first request
		// to build the full individual catalog — which, under the race
		// detector, costs longer than any sane client timeout.
		ToolSurface:   config.ToolSurfaceDynamic,
		AuthMode:      "oauth",
		PublicURL:     "http://localhost:8080",
		OAuthCacheTTL: config.DefaultOAuthCacheTTL,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addr, errCh := oauthAddr(t, ctx, cfg)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr, strings.NewReader(body))
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	req.Header.Set("Authorization", "Bearer "+testToken)

	resp, err := testHTTPClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("request failed: %v", err)
	}
	// parseJSONRPCResponse consumes the body below, which is what returns the
	// connection to idle before the context is cancelled.
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200 OK, got %d: %s", resp.StatusCode, string(respBody))
	}

	result := parseJSONRPCResponse(t, resp)
	res, ok := result["result"].(map[string]any)
	if !ok {
		t.Fatalf("response missing 'result': %v", result)
	}
	serverInfo, ok := res["serverInfo"].(map[string]any)
	if !ok {
		t.Fatalf("response missing 'serverInfo': %v", res)
	}
	if name := serverInfo["name"]; name != serverName {
		t.Errorf("serverInfo.name = %q, want %q", name, serverName)
	}

	closeMCPSession(t, "http://"+addr, resp.Header.Get(hdrMCPSessionID))
	cancel()
	select {
	case srvErr := <-errCh:
		if srvErr != nil {
			t.Fatalf("serveHTTP error: %v", srvErr)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("shutdown timeout")
	}
}

// TestServeHTTP_OAuthMode_PrivateTokenRejected verifies oauth mode accepts
// only the RFC 6750 Bearer scheme its challenge advertises: the legacy
// PRIVATE-TOKEN alias is no longer silently rewritten into it, so a request
// carrying only that header is answered 401 with the Bearer challenge.
func TestServeHTTP_OAuthMode_PrivateTokenRejected(t *testing.T) {
	mockGL := newMockGitLabServerWithUser(t)
	cfg := &config.Config{
		GitLabURL:      mockGL.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		// The dynamic surface, explicitly: these are transport, auth and
		// routing tests, and none of them needs the pool's first request
		// to build the full individual catalog — which, under the race
		// detector, costs longer than any sane client timeout.
		ToolSurface:   config.ToolSurfaceDynamic,
		AuthMode:      "oauth",
		PublicURL:     "http://localhost:8080",
		OAuthCacheTTL: config.DefaultOAuthCacheTTL,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addr, errCh := oauthAddr(t, ctx, cfg)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr, strings.NewReader(body))
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	req.Header.Set("PRIVATE-TOKEN", testToken)

	resp, err := testHTTPClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("request failed: %v", err)
	}
	respBody := readAndCloseBody(t, resp)

	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 (PRIVATE-TOKEN is not the advertised Bearer scheme), got %d: %s", resp.StatusCode, respBody)
	}
	if challenge := resp.Header.Get("WWW-Authenticate"); !strings.Contains(challenge, "Bearer") {
		t.Errorf("WWW-Authenticate = %q, want a Bearer challenge", challenge)
	}
	cancel()
	select {
	case srvErr := <-errCh:
		if srvErr != nil {
			t.Fatalf("serveHTTP error: %v", srvErr)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("shutdown timeout")
	}
}

// TestServeHTTP_OAuthMode_InvalidTokenReturns401 verifies that OAuth mode
// returns 401 for an invalid Bearer token.
func TestServeHTTP_OAuthMode_InvalidTokenReturns401(t *testing.T) {
	mockGL := newMockGitLabServerWithUser(t)
	cfg := &config.Config{
		GitLabURL:      mockGL.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		// The dynamic surface, explicitly: these are transport, auth and
		// routing tests, and none of them needs the pool's first request
		// to build the full individual catalog — which, under the race
		// detector, costs longer than any sane client timeout.
		ToolSurface:   config.ToolSurfaceDynamic,
		AuthMode:      "oauth",
		PublicURL:     "http://localhost:8080",
		OAuthCacheTTL: config.DefaultOAuthCacheTTL,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addr, errCh := oauthAddr(t, ctx, cfg)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr, strings.NewReader(body))
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	req.Header.Set("Authorization", "Bearer invalid-token-xxx")

	resp, err := testHTTPClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("expected 401 for invalid token, got %d", resp.StatusCode)
	}

	cancel()
	select {
	case srvErr := <-errCh:
		if srvErr != nil {
			t.Fatalf("serveHTTP error: %v", srvErr)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("shutdown timeout")
	}
}

// newMockGitLabServerWithUsers is newMockGitLabServerWithUser for more than
// one credential: each token in ids is a user of its own, and any other token
// is refused the way GitLab refuses it.
func newMockGitLabServerWithUsers(t *testing.T, ids map[string]int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/version":
			w.Header().Set(hdrContentType, mimeJSON)
			writeJSON(t, w, map[string]string{"version": "16.0.0", "revision": "test"})
		case "/api/v4/user":
			token := r.Header.Get("PRIVATE-TOKEN")
			if token == "" {
				token, _ = strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			}
			id, ok := ids[token]
			if !ok {
				http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
				return
			}
			w.Header().Set(hdrContentType, mimeJSON)
			writeJSON(t, w, map[string]any{
				"id":       id,
				"username": fmt.Sprintf("user%d", id),
				"name":     fmt.Sprintf("User %d", id),
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// stopOAuthServer cancels an oauthAddr server and waits for it to return,
// for a test that registers it with defer so a failed assertion still stops
// the listener.
func stopOAuthServer(t *testing.T, cancel context.CancelFunc, errCh <-chan error) {
	t.Helper()
	cancel()
	select {
	case srvErr := <-errCh:
		if srvErr != nil {
			t.Errorf("serveHTTP error: %v", srvErr)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Error("shutdown timeout")
	}
}

// TestServeHTTP_OAuthMode_APoolRefusal_ChallengesLikeTheGuard covers the
// challenge the gate behind the bearer guard answers with, which is a second
// copy built from the same two values. The guard admits the token on the
// instance's first answer and the pool's own probe is refused on the second,
// which is the one path the gate's 401 is reached by; it has to recommend the
// same scope and point at the same metadata document as the guard does.
func TestServeHTTP_OAuthMode_APoolRefusal_ChallengesLikeTheGuard(t *testing.T) {
	var userLookups atomic.Int64
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/version":
			testutil.RespondJSON(w, http.StatusOK, `{"version":"17.0.0","revision":"abc"}`)
		case "/api/v4/user":
			if userLookups.Add(1) == 1 {
				testutil.RespondJSON(w, http.StatusOK, `{"id":42,"username":"testuser"}`)
				return
			}
			testutil.RespondJSON(w, http.StatusUnauthorized, `{"message":"401 Unauthorized"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gitlab.Close)
	cfg := &config.Config{
		GitLabURL:      gitlab.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		ToolSurface:    config.ToolSurfaceDynamic,
		AuthMode:       "oauth",
		PublicURL:      "http://localhost:8080",
		OAuthCacheTTL:  config.DefaultOAuthCacheTTL,
	}
	ctx, cancel := context.WithCancel(context.Background())
	addr, errCh := oauthAddr(t, ctx, cfg)
	defer stopOAuthServer(t, cancel, errCh)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := testHTTPClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	respBody := readAndCloseBody(t, resp)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d (%s), want 401 from the pool's refusal", resp.StatusCode, respBody)
	}
	challenge := resp.Header.Get("WWW-Authenticate")
	for _, want := range []string{
		`scope="` + oauth.RequiredScope(cfg.ReadOnly, cfg.SafeMode) + `"`,
		`resource_metadata="` + oauth.MetadataURLFor(cfg.PublicURL) + `"`,
		`error="invalid_token"`,
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(challenge, want) {
				t.Errorf("WWW-Authenticate = %q, want it to carry %s", challenge, want)
			}
		})
	}
}

// TestServeHTTP_OAuthMode_AReadAPIToken_IsAdmittedByAWritingDeployment covers
// the scope the door demands (ADR-0018): the minimum every action needs, not
// the scope a writing deployment recommends. A read_api token is admitted and
// served what read_api reaches; demanding api at the door would refuse it at
// initialize, before the per-action gating that exists for it could apply.
func TestServeHTTP_OAuthMode_AReadAPIToken_IsAdmittedByAWritingDeployment(t *testing.T) {
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/version":
			testutil.RespondJSON(w, http.StatusOK, `{"version":"17.0.0","revision":"abc"}`)
		case "/api/v4/user":
			testutil.RespondJSON(w, http.StatusOK, `{"id":42,"username":"testuser"}`)
		case "/api/v4/personal_access_tokens/self":
			testutil.RespondJSON(w, http.StatusOK, `{"id":7,"name":"reader","scopes":["read_api"],"active":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gitlab.Close)
	cfg := &config.Config{
		GitLabURL:      gitlab.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		ToolSurface:    config.ToolSurfaceDynamic,
		AuthMode:       "oauth",
		PublicURL:      "http://localhost:8080",
		OAuthCacheTTL:  config.DefaultOAuthCacheTTL,
	}
	if oauth.RequiredScope(cfg.ReadOnly, cfg.SafeMode) == oauth.MinimumScope {
		t.Fatal("the deployment recommends the minimum scope, so this case cannot tell the door's demand from the recommendation")
	}
	ctx, cancel := context.WithCancel(context.Background())
	addr, errCh := oauthAddr(t, ctx, cfg)
	defer stopOAuthServer(t, cancel, errCh)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := testHTTPClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if respBody := readAndCloseBody(t, resp); resp.StatusCode != http.StatusOK {
		t.Errorf("initialize with a read_api token = %d (%s, %s), want 200", resp.StatusCode, resp.Header.Get("WWW-Authenticate"), respBody)
	}
}

// TestServeHTTP_OAuthMode_TheChallengeAndTheMetadataNameEachLinkInItsPlace
// covers what an oauth deployment tells a client that has not authorized
// yet: the 401 challenge, and the RFC 9728 document the challenge points at.
// The challenge recommends the scope the whole surface needs rather than the
// minimum the door admits, and points at the metadata document rather than at
// the documentation page; the document publishes each page the operator named
// under its own field. Every value differs from the others, so one read from
// the wrong place is a mismatch.
func TestServeHTTP_OAuthMode_TheChallengeAndTheMetadataNameEachLinkInItsPlace(t *testing.T) {
	mockGL := newMockGitLabServerWithUser(t)
	cfg := &config.Config{
		GitLabURL:             mockGL.URL,
		MaxHTTPClients:        config.DefaultMaxHTTPClients,
		SessionTimeout:        config.DefaultSessionTimeout,
		ToolSurface:           config.ToolSurfaceDynamic,
		AuthMode:              "oauth",
		PublicURL:             "http://localhost:8080",
		OAuthCacheTTL:         config.DefaultOAuthCacheTTL,
		ResourceDocumentation: "https://docs.example.com/oauth-application",
		ResourcePolicyURI:     "https://example.com/data-policy",
		ResourceTermsURI:      "https://example.com/terms-of-service",
	}
	advertised := oauth.RequiredScope(cfg.ReadOnly, cfg.SafeMode)
	if advertised == oauth.MinimumScope {
		t.Fatalf("a writing deployment advertises %q, the scope the door demands; the case needs the two apart", advertised)
	}
	metadataURL := oauth.MetadataURLFor(cfg.PublicURL)

	ctx, cancel := context.WithCancel(context.Background())
	addr, errCh := oauthAddr(t, ctx, cfg)
	defer stopOAuthServer(t, cancel, errCh)

	t.Run("the challenge", func(t *testing.T) {
		body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr, strings.NewReader(body))
		req.Header.Set(hdrContentType, mimeJSON)
		req.Header.Set("Accept", mimeJSONSSE)
		resp, err := testHTTPClient.Do(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		respBody := readAndCloseBody(t, resp)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status = %d (%s), want 401", resp.StatusCode, respBody)
		}
		challenge := resp.Header.Get("WWW-Authenticate")
		for _, want := range []string{`scope="` + advertised + `"`, `resource_metadata="` + metadataURL + `"`} {
			t.Run(want, func(t *testing.T) {
				if !strings.Contains(challenge, want) {
					t.Errorf("WWW-Authenticate = %q, want it to carry %s", challenge, want)
				}
			})
		}
	})

	t.Run("the metadata document", func(t *testing.T) {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet,
			"http://"+addr+strings.TrimPrefix(metadataURL, cfg.PublicURL), nil)
		resp, err := testHTTPClient.Do(req)
		if err != nil {
			t.Fatalf("metadata request failed: %v", err)
		}
		payload := readAndCloseBody(t, resp)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d (%s), want 200", resp.StatusCode, payload)
		}
		var meta map[string]any
		if decodeErr := json.Unmarshal([]byte(payload), &meta); decodeErr != nil {
			t.Fatalf("decode metadata: %v", decodeErr)
		}
		for field, want := range map[string]string{
			"resource_documentation": cfg.ResourceDocumentation,
			"resource_policy_uri":    cfg.ResourcePolicyURI,
			"resource_tos_uri":       cfg.ResourceTermsURI,
		} {
			t.Run(field, func(t *testing.T) {
				if got := meta[field]; got != want {
					t.Errorf("%s = %v, want %q", field, got, want)
				}
			})
		}
	})
}

// TestServeHTTP_OAuthMode_Stateful_TheSessionAnswersOnlyTheBearerThatOpenedIt
// covers a stateful oauth deployment past the door, where the gate stands
// behind the bearer guard.
//
// The guard verifies the Bearer credential, so the gate must serve the
// request as that credential even when a PRIVATE-TOKEN header rides along:
// reading that header instead would build a pool entry for a token nobody
// verified. And a GET or DELETE naming a session is a live operation on it,
// reading its stream or ending it, so on a stateful deployment the gate holds
// both to the credential that opened the session, as it holds a POST. A
// second user, verified in its own right, is therefore refused the session,
// and the owner keeps it.
func TestServeHTTP_OAuthMode_Stateful_TheSessionAnswersOnlyTheBearerThatOpenedIt(t *testing.T) {
	const owner, stranger = "owner-oauth-token", "stranger-oauth-token"
	mockGL := newMockGitLabServerWithUsers(t, map[string]int{owner: 42, stranger: 43})
	cfg := &config.Config{
		GitLabURL:      mockGL.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		ToolSurface:    config.ToolSurfaceDynamic,
		AuthMode:       "oauth",
		PublicURL:      "http://localhost:8080",
		OAuthCacheTTL:  config.DefaultOAuthCacheTTL,
		Stateless:      false,
	}

	ctx, cancel := context.WithCancel(context.Background())
	addr, errCh := oauthAddr(t, ctx, cfg)
	defer stopOAuthServer(t, cancel, errCh)

	send := func(t *testing.T, method, token, sessionID, body string, extra http.Header) *http.Response {
		t.Helper()
		reqCtx, stop := context.WithTimeout(t.Context(), testHTTPLivenessTimeout)
		t.Cleanup(stop)
		var reader io.Reader = http.NoBody
		if body != "" {
			reader = strings.NewReader(body)
		}
		req, err := http.NewRequestWithContext(reqCtx, method, "http://"+addr, reader)
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		req.Header.Set(hdrContentType, mimeJSON)
		req.Header.Set("Accept", mimeJSONSSE)
		req.Header.Set("Authorization", "Bearer "+token)
		if sessionID != "" {
			req.Header.Set(hdrMCPSessionID, sessionID)
			req.Header.Set("MCP-Protocol-Version", "2025-11-25")
		}
		for key, values := range extra {
			for _, value := range values {
				req.Header.Add(key, value)
			}
		}
		resp, err := testHTTPClient.Do(req)
		if err != nil {
			t.Fatalf("%s as %s: %v", method, token, err)
		}
		return resp
	}

	initResp := send(t, http.MethodPost, owner, "",
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`,
		http.Header{"Private-Token": {"a-token-nobody-verified"}})
	initBody := readAndCloseBody(t, initResp)
	sessionID := initResp.Header.Get(hdrMCPSessionID)
	if initResp.StatusCode != http.StatusOK || sessionID == "" {
		t.Fatalf("initialize as the verified bearer, an unverified PRIVATE-TOKEN beside it: status = %d, session = %q (%s); want 200 and a session",
			initResp.StatusCode, sessionID, initBody)
	}
	defer func() {
		closeResp := send(t, http.MethodDelete, owner, sessionID, "", nil)
		_, _ = io.Copy(io.Discard, closeResp.Body)
		_ = closeResp.Body.Close()
	}()
	initializedResp := send(t, http.MethodPost, owner, sessionID, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil)
	_, _ = io.Copy(io.Discard, initializedResp.Body)
	_ = initializedResp.Body.Close()

	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		t.Run("a "+method+" by another user", func(t *testing.T) {
			resp := send(t, method, stranger, sessionID, "", nil)
			// Closed unread: a stream opened by mistake would never end.
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusNotFound {
				t.Errorf("status = %d, want 404: the session belongs to another credential", resp.StatusCode)
			}
		})
	}

	resp := send(t, http.MethodPost, owner, sessionID, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, nil)
	body := readAndCloseBody(t, resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "gitlab_find_action") {
		t.Errorf("tools/list by the owner afterwards: status = %d, body = %q; want 200 and the catalog", resp.StatusCode, body)
	}
}

// TestServeHTTP_LegacyMode_NoMetadataEndpoint verifies that legacy mode
// does NOT serve the /.well-known/oauth-protected-resource endpoint.
func TestServeHTTP_LegacyMode_NoMetadataEndpoint(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	cfg := &config.Config{
		GitLabURL:      mockGL.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		// The dynamic surface, explicitly: these are transport, auth and
		// routing tests, and none of them needs the pool's first request
		// to build the full individual catalog, which, under the race
		// detector, costs longer than any sane client timeout.
		ToolSurface: config.ToolSurfaceDynamic,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addr, errCh := oauthAddr(t, ctx, cfg)

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet,
		"http://"+addr+"/.well-known/oauth-protected-resource", nil)
	resp, err := testHTTPClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("metadata request failed: %v", err)
	}
	defer resp.Body.Close()

	// Legacy mode has no metadata endpoint, so the catch-all handler will respond
	// but not with a valid OAuth metadata JSON.
	if resp.StatusCode == http.StatusOK {
		var meta map[string]any
		if json.NewDecoder(resp.Body).Decode(&meta) == nil {
			if _, hasServers := meta["authorization_servers"]; hasServers {
				t.Error("legacy mode should NOT serve OAuth metadata, but found authorization_servers")
			}
		}
	}

	cancel()
	select {
	case srvErr := <-errCh:
		if srvErr != nil {
			t.Fatalf("serveHTTP error: %v", srvErr)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("shutdown timeout")
	}
}

// refusalBound is how long a test expecting runHTTP to refuse its
// configuration lets it run. A refusal returns before anything listens, so
// the bound is never reached on a correct tree; it exists for the tree where
// the refusal is gone.
const refusalBound = 5 * time.Second

// runHTTPExpectingRefusal runs runHTTP under a context that ends on its own,
// for a test asserting that a configuration is refused. With an unbounded
// context, a configuration accepted by mistake is served until the test
// binary's own deadline, so the test reports a timeout of the whole package
// rather than the acceptance it exists to catch, and every test after it goes
// unrun. Bounded, the same acceptance ends the serve and returns nil, which the
// caller's own `err == nil` check reports by name.
func runHTTPExpectingRefusal(t *testing.T, hcfg *httpConfig) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), refusalBound)
	defer cancel()
	return runHTTP(ctx, hcfg)
}

// TestRunHTTP_InvalidAuthMode verifies that runHTTP rejects an unsupported
// auth-mode value.
func TestRunHTTP_InvalidAuthMode(t *testing.T) {
	err := runHTTPExpectingRefusal(t, &httpConfig{
		gitlabURL:      "https://gitlab.example.com",
		authMode:       "saml",
		maxHTTPClients: config.DefaultMaxHTTPClients,
		sessionTimeout: config.DefaultSessionTimeout,
	})
	if err == nil {
		t.Fatal("expected error for invalid auth-mode")
	}
	if !strings.Contains(err.Error(), "auth-mode") {
		t.Errorf("error should mention auth-mode, got: %v", err)
	}
}

// TestRunHTTP_OAuthRequiresGitLabURL verifies that OAuth mode requires a
// fixed GitLab URL and cannot silently fall back to HTTP multi-instance mode.
//
// --allow-any-gitlab-url is passed so the general allow-list requirement is
// satisfied and this reaches the oauth-specific check: the escape hatch that
// makes free instance selection tolerable for a local single-user deployment
// does not open it for a deployment forwarding bearer tokens.
func TestRunHTTP_OAuthRequiresGitLabURL(t *testing.T) {
	err := runHTTPExpectingRefusal(t, &httpConfig{
		gitlabURL:         "",
		allowAnyGitLabURL: true,
		// The hatch is only admitted on a listener nobody else can reach, so
		// an address is part of satisfying the general requirement now.
		addr:           "127.0.0.1:0",
		maxHTTPClients: config.DefaultMaxHTTPClients,
		sessionTimeout: config.DefaultSessionTimeout,
		authMode:       "oauth",
		oauthCacheTTL:  config.DefaultOAuthCacheTTL,
	})
	if err == nil {
		t.Fatal("expected error when OAuth mode has no fixed GitLab URL")
	}
	if !strings.Contains(err.Error(), "--auth-mode=oauth requires --gitlab-url") {
		t.Errorf("error = %q, want OAuth GitLab URL requirement", err.Error())
	}
}

// TestRunHTTP_OAuthCacheTTL_BelowMin verifies that runHTTP rejects an
// oauth-cache-ttl below the minimum allowed value.
func TestRunHTTP_OAuthCacheTTL_BelowMin(t *testing.T) {
	err := runHTTPExpectingRefusal(t, &httpConfig{
		gitlabURL:      "https://gitlab.example.com",
		authMode:       "oauth",
		publicURL:      "http://localhost:8080",
		oauthCacheTTL:  10 * time.Second,
		maxHTTPClients: config.DefaultMaxHTTPClients,
		sessionTimeout: config.DefaultSessionTimeout,
	})
	if err == nil {
		t.Fatal("expected error for oauth-cache-ttl below minimum")
	}
	if !strings.Contains(err.Error(), "oauth-cache-ttl") {
		t.Errorf("error should mention oauth-cache-ttl, got: %v", err)
	}
}

// TestRunHTTP_OAuthCacheTTL_AboveMax verifies that runHTTP rejects an
// oauth-cache-ttl above the maximum allowed value.
func TestRunHTTP_OAuthCacheTTL_AboveMax(t *testing.T) {
	err := runHTTPExpectingRefusal(t, &httpConfig{
		gitlabURL:      "https://gitlab.example.com",
		authMode:       "oauth",
		publicURL:      "http://localhost:8080",
		oauthCacheTTL:  5 * time.Hour,
		maxHTTPClients: config.DefaultMaxHTTPClients,
		sessionTimeout: config.DefaultSessionTimeout,
	})
	if err == nil {
		t.Fatal("expected error for oauth-cache-ttl above maximum")
	}
	if !strings.Contains(err.Error(), "oauth-cache-ttl") {
		t.Errorf("error should mention oauth-cache-ttl, got: %v", err)
	}
}

// TestRunHTTP_SessionTimeoutExceedsMax verifies that runHTTP rejects a
// session-timeout that exceeds the maximum.
func TestRunHTTP_SessionTimeoutExceedsMax(t *testing.T) {
	err := runHTTPExpectingRefusal(t, &httpConfig{
		gitlabURL:      "https://gitlab.example.com",
		maxHTTPClients: config.DefaultMaxHTTPClients,
		sessionTimeout: 48 * time.Hour,
		oauthCacheTTL:  config.DefaultOAuthCacheTTL,
	})
	if err == nil {
		t.Fatal("expected error for session-timeout exceeding max")
	}
	if !strings.Contains(err.Error(), "session-timeout") {
		t.Errorf("error should mention session-timeout, got: %v", err)
	}
}

// TestRunHTTP_RevalidateIntervalExceedsMax verifies that runHTTP rejects a
// revalidate-interval that exceeds the maximum.
func TestRunHTTP_RevalidateIntervalExceedsMax(t *testing.T) {
	err := runHTTPExpectingRefusal(t, &httpConfig{
		gitlabURL:          "https://gitlab.example.com",
		maxHTTPClients:     config.DefaultMaxHTTPClients,
		sessionTimeout:     config.DefaultSessionTimeout,
		revalidateInterval: 48 * time.Hour,
		oauthCacheTTL:      config.DefaultOAuthCacheTTL,
	})
	if err == nil {
		t.Fatal("expected error for revalidate-interval exceeding max")
	}
	if !strings.Contains(err.Error(), "revalidate-interval") {
		t.Errorf("error should mention revalidate-interval, got: %v", err)
	}
}

// TestRunHTTP_InvalidGitLabURL verifies that runHTTP rejects a non-HTTP(S) URL.
func TestRunHTTP_InvalidGitLabURL(t *testing.T) {
	err := runHTTPExpectingRefusal(t, &httpConfig{
		gitlabURL:      "ftp://gitlab.example.com",
		maxHTTPClients: config.DefaultMaxHTTPClients,
		sessionTimeout: config.DefaultSessionTimeout,
	})
	if err == nil {
		t.Fatal("expected error for non-HTTP URL")
	}
	if !strings.Contains(err.Error(), "scheme") {
		t.Errorf("error should mention scheme, got: %v", err)
	}
}

// TestCorsAllowHeaders_FollowTheAuthMode pins what the preflight actually
// permits, per mode.
//
// Two failures live here. Advertising a credential header a mode ignores tells
// a browser client to send something that produces a 401 — PRIVATE-TOKEN is
// legacy-only, and GITLAB-URL means nothing when one instance is pinned.
// Omitting a header the SDK REQUIRES is worse: from protocol 2026-07-28 a POST
// without Mcp-Method is rejected before any handler runs, so leaving it out of
// the preflight made the server refuse the very headers it then demanded, and
// no browser client could speak the current protocol at all.
func TestCorsAllowHeaders_FollowTheAuthMode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		cfg     *config.Config
		want    []string
		notWant []string
	}{
		{
			name: "legacy with one pinned instance",
			cfg:  &config.Config{AuthMode: config.AuthModeLegacy, GitLabURL: "https://gitlab.com"},
			want: []string{"Authorization", "PRIVATE-TOKEN", "Mcp-Method", "Mcp-Protocol-Version"},
			// Pinned, so the header is logged as ignored: advertising it
			// invites a client to send something that silently does nothing.
			notWant: []string{"GITLAB-URL"},
		},
		{
			name:    "legacy with no instance pinned",
			cfg:     &config.Config{AuthMode: config.AuthModeLegacy},
			want:    []string{"PRIVATE-TOKEN", "GITLAB-URL", "Mcp-Method"},
			notWant: nil,
		},
		{
			name: "oauth pins one instance",
			cfg:  &config.Config{AuthMode: config.AuthModeOAuth, GitLabURL: "https://gitlab.com"},
			want: []string{"Authorization", "Mcp-Method", "Mcp-Name"},
			// OAuth mode reads Authorization: Bearer and nothing else.
			notWant: []string{"PRIVATE-TOKEN", "GITLAB-URL"},
		},
		{
			name: "oauth publishes several instances",
			cfg: &config.Config{
				AuthMode:   config.AuthModeOAuth,
				GitLabURL:  "https://gitlab.com",
				GitLabURLs: []string{"https://gitlab.com", "https://gitlab.example.com"},
			},
			// Several published instances make the header a real choice again.
			want:    []string{"Authorization", "GITLAB-URL", "Mcp-Method"},
			notWant: []string{"PRIVATE-TOKEN"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := corsAllowHeadersFor(tt.cfg)
			for _, header := range tt.want {
				if !strings.Contains(got, header) {
					t.Errorf("Allow-Headers = %q, want it to permit %s", got, header)
				}
			}
			for _, header := range tt.notWant {
				if strings.Contains(got, header) {
					t.Errorf("Allow-Headers = %q advertises %s, which this mode does not honor", got, header)
				}
			}
		})
	}
}

// TestSecurityHeaders_CoverRejectionsToo verifies that a response written by a
// middleware that answers instead of forwarding still carries the security
// headers.
//
// Host validation used to sit OUTSIDE securityHeadersMiddleware, so its 403
// went out bare: no nosniff, no CSP, no X-Frame-Options, no Referrer-Policy.
// A header policy with a hole in it is not a policy, and the hole was in a
// rejection — the response an unwanted caller is precisely the one to get.
func TestSecurityHeaders_CoverRejectionsToo(t *testing.T) {
	t.Parallel()

	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := securityHeadersMiddleware(
		inboundLimits{maxDepth: maxInboundJSONDepth},
		hostValidationMiddleware(newHostGuard("localhost:8080", "", trustedProxies{}), inner),
	)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://evil.example.com/", http.NoBody)
	req.Host = "evil.example.com"
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusForbidden)
	}
	want := map[string]string{
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
		"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
		"Referrer-Policy":         "no-referrer",
	}
	for name, value := range want {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := rr.Header().Get(name); got != value {
				t.Errorf("%s = %q, want %q", name, got, value)
			}
		})
	}
}

// TestCrossOriginProtectionMiddleware_AllowsNonBrowserPost verifies that MCP
// clients without browser origin headers are not rejected.
func TestCrossOriginProtectionMiddleware_AllowsNonBrowserPost(t *testing.T) {
	called := false
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	handler := crossOriginProtectionMiddleware(nil, inner)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "http://mcp.example/mcp", strings.NewReader(`{}`))
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected 200 for non-browser POST, got %d", rr.Code)
	}
	if !called {
		t.Fatal("inner handler was not called")
	}
}

// TestCrossOriginProtectionMiddleware_AllowsSameOriginPost verifies that
// same-origin browser POST requests are not rejected.
func TestCrossOriginProtectionMiddleware_AllowsSameOriginPost(t *testing.T) {
	called := false
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	handler := crossOriginProtectionMiddleware(nil, inner)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "http://mcp.example/mcp", strings.NewReader(`{}`))
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	req.Header.Set("Origin", "http://mcp.example")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected 200 for same-origin POST, got %d", rr.Code)
	}
	if !called {
		t.Fatal("inner handler was not called")
	}
}

// TestRemoveNonReadOnlyTools verifies that tools.RemoveNonReadOnlyTools strips
// tools that do not have ReadOnlyHint set to true.
func TestRemoveNonReadOnlyTools(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "test-readonly",
		Version: "0.1.0",
	}, nil)

	readOnlyAnnotations := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mutatingAnnotations := &mcp.ToolAnnotations{ReadOnlyHint: false}

	mcp.AddTool(server, &mcp.Tool{
		Name:        "readonly_tool",
		Description: "A read-only tool",
		Annotations: readOnlyAnnotations,
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{}, nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "mutating_tool",
		Description: "A mutating tool",
		Annotations: mutatingAnnotations,
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{}, nil, nil
	})

	removed := tools.RemoveNonReadOnlyTools(t.Context(), server)
	if removed != 1 {
		t.Errorf("RemoveNonReadOnlyTools removed %d tools, want 1", removed)
	}

	remaining, err := listRegisteredTools(server, "readonly-removal")
	if err != nil {
		t.Fatalf("listRegisteredTools: %v", err)
	}
	if len(remaining) != 1 {
		t.Errorf("after removal: %d tools, want 1", len(remaining))
	}
}

// TestBuildServerCard_ReturnsValidJSON verifies that [buildServerCard] produces
// valid JSON containing serverInfo, authentication, and a non-empty tools array
// with meta-tools when MetaTools=true.
func TestBuildServerCard_ReturnsValidJSON(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{
		GitLabURL:     "", // empty uses config.DefaultGitLabURL for dummy client registration
		SkipTLSVerify: true,
		ToolSurface:   config.ToolSurfaceMeta,
	}

	data, err := buildServerCard(context.Background(), cfg)
	if err != nil {
		t.Fatalf("buildServerCard() returned error: %v", err)
	}

	var card map[string]any
	if unmarshalErr := json.Unmarshal(data, &card); unmarshalErr != nil {
		t.Fatalf("buildServerCard() returned invalid JSON: %v", unmarshalErr)
	}
	toolsRaw := assertServerCardBasics(t, card)
	assertServerCardCatalogs(t, card)
	assertServerCardToolMetadata(t, toolsRaw)
}

func assertServerCardBasics(t *testing.T, card map[string]any) []any {
	t.Helper()
	serverInfo, siOK := card["serverInfo"].(map[string]any)
	if !siOK {
		t.Fatal("card missing 'serverInfo' object")
	}
	if name := serverInfo["name"]; name != "gitlab-mcp-server" {
		t.Errorf("serverInfo.name = %q, want %q", name, "gitlab-mcp-server")
	}

	// Verify authentication
	auth, authOK := card["authentication"].(map[string]any)
	if !authOK {
		t.Fatal("card missing 'authentication' object")
	}
	if required, reqOK := auth["required"].(bool); !reqOK || !required {
		t.Error("authentication.required should be true")
	}

	// Verify tools is a non-empty array
	toolsRaw, toolsOK := card["tools"].([]any)
	if !toolsOK {
		t.Fatal("card missing 'tools' array")
	}
	if len(toolsRaw) == 0 {
		t.Fatal("tools array is empty, expected registered tools")
	}
	firstRaw := toolsRaw[0]
	tool, toolOK := firstRaw.(map[string]any)
	if !toolOK {
		t.Fatal("tools[0] is not an object")
	}
	if name, nameOK := tool["name"].(string); !nameOK || name == "" {
		t.Error("tools[0] missing or empty 'name'")
	}
	if desc, descOK := tool["description"].(string); !descOK || desc == "" {
		t.Error("tools[0] missing or empty 'description'")
	}
	return toolsRaw
}

func assertServerCardCatalogs(t *testing.T, card map[string]any) {
	t.Helper()
	if resourcesRaw, ok := card["resources"].([]any); !ok || len(resourcesRaw) == 0 {
		t.Error("card 'resources' array missing or empty")
	}
	if templatesRaw, ok := card["resourceTemplates"].([]any); !ok || len(templatesRaw) == 0 {
		t.Error("card 'resourceTemplates' array missing or empty")
	}
	if promptsRaw, ok := card["prompts"].([]any); !ok || len(promptsRaw) == 0 {
		t.Error("card 'prompts' array missing or empty")
	}
}

func assertServerCardToolMetadata(t *testing.T, toolsRaw []any) {
	t.Helper()
	var withOutputSchema, withAnnotations int
	for _, raw := range toolsRaw {
		tEntry, _ := raw.(map[string]any)
		if _, ok := tEntry["outputSchema"]; ok {
			withOutputSchema++
		}
		if _, ok := tEntry["annotations"]; ok {
			withAnnotations++
		}
	}
	if withOutputSchema == 0 {
		t.Error("no tool exposes 'outputSchema' — scanner will not see typed outputs")
	}
	if withAnnotations == 0 {
		t.Error("no tool exposes 'annotations' — scanner will not see destructive/readOnly hints")
	}
}

// TestBuildServerCard_CarriesSubscriptionsOnlyWhereTheyAreServed covers the
// subscriptions block of the enumerating card, the one place a directory can
// learn without connecting that this deployment accepts subscriptions and
// for which URIs. The full surface carries the enforcement whitelist itself;
// the minimal surface serves no subscribable resource and must not carry the
// key at all, not even as null.
func TestBuildServerCard_CarriesSubscriptionsOnlyWhereTheyAreServed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		surface string
		want    []string
	}{
		{name: "full", surface: config.CapabilitySurfaceFull, want: subscriptions.Templates()},
		{name: "minimal", surface: config.CapabilitySurfaceMinimal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data, err := buildServerCard(t.Context(), &config.Config{
				ToolSurface:       config.ToolSurfaceDynamic,
				CapabilitySurface: tc.surface,
				Stateless:         true,
			})
			if err != nil {
				t.Fatalf("buildServerCard: %v", err)
			}
			var card struct {
				Subscriptions *struct {
					Templates []string `json:"subscribable_uri_templates"`
				} `json:"subscriptions"`
			}
			var keys map[string]json.RawMessage
			if decodeErr := json.Unmarshal(data, &keys); decodeErr != nil {
				t.Fatalf("decode card: %v", decodeErr)
			}
			if decodeErr := json.Unmarshal(data, &card); decodeErr != nil {
				t.Fatalf("decode card: %v", decodeErr)
			}

			_, present := keys["subscriptions"]
			if present != (tc.want != nil) {
				t.Errorf("subscriptions key present = %t, want %t", present, tc.want != nil)
			}
			var got []string
			if card.Subscriptions != nil {
				got = card.Subscriptions.Templates
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("subscribable templates = %v, want %v", got, tc.want)
			}
		})
	}
}

// cardTitled is the part of a server card entry this file compares with the
// live listing: the name it is keyed by, and the two texts a directory shows.
type cardTitled struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// Required is set for a prompt argument only: whether a caller has to
	// supply it, which a card consumer reads to build the form it shows.
	Required bool `json:"required"`
}

// assertCardTexts holds each card entry to the live entry of the same name,
// title and description each in its own place. The case is empty unless at
// least one live entry has a title that differs from its description, since
// otherwise exchanging the two would change nothing.
func assertCardTexts(t *testing.T, card []cardTitled, live map[string]cardTitled) {
	t.Helper()
	if len(card) != len(live) {
		t.Errorf("card lists %d entries, the server %d", len(card), len(live))
	}
	distinct := 0
	for _, entry := range live {
		if entry.Title != entry.Description {
			distinct++
		}
	}
	if distinct == 0 {
		t.Fatal("no live entry has a title that differs from its description; the case cannot tell them apart")
	}
	for _, entry := range card {
		want, ok := live[entry.Name]
		if !ok {
			t.Errorf("card entry %q is not in the live listing", entry.Name)
			continue
		}
		if entry != want {
			t.Errorf("card entry = %+v, live = %+v", entry, want)
		}
	}
}

// TestBuildServerCard_EachPrimitiveKeepsItsTitleAndDescription covers the
// copy the card makes of each listing. Tools, resources, resource templates,
// prompts and prompt arguments are each copied field by field into the card's
// own types, and a directory renders the title as a heading and the
// description as the text under it, so each entry is held to what the server
// itself lists under the same name. A prompt argument is held to whether it is
// required as well, which is what a directory builds the prompt's form from.
func TestBuildServerCard_EachPrimitiveKeepsItsTitleAndDescription(t *testing.T) {
	// A self-managed URL, as the live session's mock is: with none the card
	// is built for GitLab.com, whose catalog serves actions a self-managed
	// one does not, and the two listings would differ by design.
	cfg := &config.Config{
		GitLabURL:         "https://gitlab.example.com",
		ToolSurface:       config.ToolSurfaceMeta,
		CapabilitySurface: config.CapabilitySurfaceFull,
		SkipTLSVerify:     true,
	}
	data, err := buildServerCard(t.Context(), cfg)
	if err != nil {
		t.Fatalf("buildServerCard: %v", err)
	}
	var card struct {
		Tools             []cardTitled `json:"tools"`
		Resources         []cardTitled `json:"resources"`
		ResourceTemplates []cardTitled `json:"resourceTemplates"`
		Prompts           []cardPrompt `json:"prompts"`
	}
	if decodeErr := json.Unmarshal(data, &card); decodeErr != nil {
		t.Fatalf("decode card: %v", decodeErr)
	}

	session := newInMemorySession(t, mustCreateServer(t, newMockGitLabClient(t), cfg.ServerConfig()))
	ctx := t.Context()

	t.Run("tools", func(t *testing.T) {
		listed, listErr := session.ListTools(ctx, nil)
		if listErr != nil {
			t.Fatalf("ListTools: %v", listErr)
		}
		live := map[string]cardTitled{}
		for _, tool := range listed.Tools {
			live[tool.Name] = cardTitled{Name: tool.Name, Title: tool.Title, Description: tool.Description}
		}
		assertCardTexts(t, card.Tools, live)
	})
	t.Run("resources", func(t *testing.T) {
		listed, listErr := session.ListResources(ctx, nil)
		if listErr != nil {
			t.Fatalf("ListResources: %v", listErr)
		}
		live := map[string]cardTitled{}
		for _, resource := range listed.Resources {
			live[resource.Name] = cardTitled{Name: resource.Name, Title: resource.Title, Description: resource.Description}
		}
		assertCardTexts(t, card.Resources, live)
	})
	t.Run("resource templates", func(t *testing.T) {
		listed, listErr := session.ListResourceTemplates(ctx, nil)
		if listErr != nil {
			t.Fatalf("ListResourceTemplates: %v", listErr)
		}
		live := map[string]cardTitled{}
		for _, template := range listed.ResourceTemplates {
			live[template.Name] = cardTitled{Name: template.Name, Title: template.Title, Description: template.Description}
		}
		assertCardTexts(t, card.ResourceTemplates, live)
	})
	t.Run("prompts and their arguments", func(t *testing.T) {
		listed, listErr := session.ListPrompts(ctx, nil)
		if listErr != nil {
			t.Fatalf("ListPrompts: %v", listErr)
		}
		prompts, arguments := livePromptTexts(listed.Prompts)
		cardPrompts, cardArguments := cardPromptTexts(card.Prompts)
		assertCardTexts(t, cardPrompts, prompts)
		assertCardTexts(t, cardArguments, arguments)
	})
}

// cardPrompt is a prompt as the server card writes it, with its arguments.
type cardPrompt struct {
	cardTitled
	Arguments []cardTitled `json:"arguments"`
}

// livePromptTexts keys the listed prompts by name and their arguments by
// prompt and argument name together, since two prompts may share an argument
// name.
func livePromptTexts(listed []*mcp.Prompt) (prompts, arguments map[string]cardTitled) {
	prompts, arguments = map[string]cardTitled{}, map[string]cardTitled{}
	for _, prompt := range listed {
		prompts[prompt.Name] = cardTitled{Name: prompt.Name, Title: prompt.Title, Description: prompt.Description}
		for _, argument := range prompt.Arguments {
			key := prompt.Name + "/" + argument.Name
			arguments[key] = cardTitled{Name: key, Title: argument.Title, Description: argument.Description, Required: argument.Required}
		}
	}
	return prompts, arguments
}

// cardPromptTexts flattens the card's prompts the way livePromptTexts keys the
// listing, so the two can be compared entry by entry.
func cardPromptTexts(card []cardPrompt) (prompts, arguments []cardTitled) {
	prompts = make([]cardTitled, 0, len(card))
	for _, prompt := range card {
		prompts = append(prompts, prompt.cardTitled)
		for _, argument := range prompt.Arguments {
			argument.Name = prompt.Name + "/" + argument.Name
			arguments = append(arguments, argument)
		}
	}
	return prompts, arguments
}

// TestBuildServerCard_IndividualMode verifies that [buildServerCard] returns
// individual tools (not meta-tools) when MetaTools=false.
func TestBuildServerCard_IndividualMode(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{
		GitLabURL:     "",
		SkipTLSVerify: true,
		ToolSurface:   config.ToolSurfaceIndividual,
	}

	data, err := buildServerCard(context.Background(), cfg)
	if err != nil {
		t.Fatalf("buildServerCard() returned error: %v", err)
	}

	var card map[string]any
	if unmarshalErr := json.Unmarshal(data, &card); unmarshalErr != nil {
		t.Fatalf("invalid JSON: %v", unmarshalErr)
	}

	toolsRaw, toolsOK := card["tools"].([]any)
	if !toolsOK || len(toolsRaw) == 0 {
		t.Fatal("tools array missing or empty")
	}

	// Individual mode should have many more tools than meta-tool mode
	const minIndividualTools = 700
	if len(toolsRaw) < minIndividualTools {
		t.Errorf("individual mode tools count = %d, want at least %d", len(toolsRaw), minIndividualTools)
	}
}

// TestServeHTTP_ShutdownDuringServerCardBuild_DrainsCleanly verifies a
// shutdown that begins while the server card is still being built neither
// waits behind the build nor reports an error, and that the caught request
// is answered with 503 rather than left hanging.
//
// The card's catalog registration is CPU work no context can interrupt, so
// the guarantee has to come from the handler: the in-flight card request
// is released with a 503 the moment shutdown starts, letting Shutdown
// drain inside its budget while the detached build finishes on its own.
//
// The builder is substituted through the buildServerCardFn seam with one
// the test gates, so cancellation provably lands mid-build instead of
// racing a sleep against the real build. Deliberately not parallel: the
// seam is a package global, and the sequential pass runs alone.
func TestServeHTTP_ShutdownDuringServerCardBuild_DrainsCleanly(t *testing.T) {
	srv := newMockGitLabServer(t)
	cfg := &config.Config{
		GitLabURL:      srv.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		ToolSurface:    config.ToolSurfaceDynamic, // the gated fake builds the card; the surface no longer matters
	}

	buildStarted := make(chan struct{})
	releaseBuild := make(chan struct{})
	origBuild := buildServerCardFn
	buildServerCardFn = func(context.Context, *config.Config) ([]byte, error) {
		close(buildStarted)
		<-releaseBuild
		return []byte(`{}`), nil
	}
	t.Cleanup(func() { buildServerCardFn = origBuild })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()

	errCh := serveHTTPInBackground(t, ctx, cfg, listener)
	waitForHTTPServerReady(t, addr, errCh)

	// Fire the card request without waiting for it — it is the build we
	// want in flight when shutdown starts.
	cardDone := make(chan struct{})
	go func() {
		defer close(cardDone)
		req, reqErr := http.NewRequestWithContext(context.Background(), http.MethodGet,
			"http://"+addr+"/.well-known/mcp/server-card.json", nil)
		if reqErr != nil {
			t.Errorf("build card request: %v", reqErr)
			return
		}
		resp, doErr := testHTTPClient.Do(req)
		if doErr != nil {
			t.Errorf("card request during shutdown: %v, want a 503 response", doErr)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Errorf("card request during shutdown = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
		}
	}()

	// Only cancel once the builder is provably in flight.
	select {
	case <-buildStarted:
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("card build never started")
	}
	cancel()

	select {
	case shutdownErr := <-errCh:
		if shutdownErr != nil {
			t.Fatalf("serveHTTPOn() = %v during card build, want a clean shutdown", shutdownErr)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("shutdown did not complete while the server card was building")
	}
	<-cardDone
	// Release the gated builder only after the assertions: its goroutine
	// outlives serveHTTPOn by design, and must not touch the restored seam.
	close(releaseBuild)
}

// TestServeHTTP_ServerCardBuildFails_AnswersUnavailableAndStaysUp covers a
// card that cannot be built: the endpoint answers 503 rather than a broken
// document, the failure is cached the way a success would be so the build is
// not retried on every fetch, and the rest of the server is unaffected.
//
// It fetches the .well-known path because that is where the ENUMERATING card
// lives, and the build this exercises is the one that registers a catalog.
// /server-card answers the SEP-2127 document, which is rendered from constants
// and this deployment's own flags and needs no build to fail.
//
// Deliberately not parallel: the builder seam is a package global.
func TestServeHTTP_ServerCardBuildFails_AnswersUnavailableAndStaysUp(t *testing.T) {
	gitlab := newMockGitLabServer(t)
	var builds atomic.Int64
	origBuild := buildServerCardFn
	buildServerCardFn = func(context.Context, *config.Config) ([]byte, error) {
		builds.Add(1)
		return nil, errors.New("the catalog would not marshal")
	}
	t.Cleanup(func() { buildServerCardFn = origBuild })

	addr, shutdown := startStatelessServeHTTP(t, statelessTestConfig(gitlab.URL, false))
	defer shutdown()

	for attempt := range 2 {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+serverCardLegacyPath, nil)
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		resp, err := testHTTPClient.Do(req)
		if err != nil {
			t.Fatalf("card request %d: %v", attempt, err)
		}
		body := readAndCloseBody(t, resp)
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Errorf("card request %d = %d, want %d: %s", attempt, resp.StatusCode, http.StatusServiceUnavailable, body)
		}
	}
	if builds.Load() != 1 {
		t.Errorf("the card was built %d time(s), want once: a failed build is cached like a successful one", builds.Load())
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/health", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := testHTTPClient.Do(req)
	if err != nil {
		t.Fatalf("health request: %v", err)
	}
	readAndCloseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("/health = %d after a failed card build, want %d", resp.StatusCode, http.StatusOK)
	}
}

// TestServeHTTP_ServerCardRequestAbandonedMidBuild_DoesNotPoisonTheCard covers
// a fetcher that gives up while the first build is still running: its handler
// is released at once rather than left waiting for a build it will never read,
// and the build itself carries on, so the next fetcher gets the finished card.
//
// Deliberately not parallel: the builder seam is a package global.
func TestServeHTTP_ServerCardRequestAbandonedMidBuild_DoesNotPoisonTheCard(t *testing.T) {
	gitlab := newMockGitLabServer(t)
	buildStarted := make(chan struct{})
	releaseBuild := make(chan struct{})
	origBuild := buildServerCardFn
	buildServerCardFn = func(context.Context, *config.Config) ([]byte, error) {
		close(buildStarted)
		<-releaseBuild
		return []byte(`{"name":"card"}`), nil
	}
	t.Cleanup(func() { buildServerCardFn = origBuild })

	addr, shutdown := startStatelessServeHTTP(t, statelessTestConfig(gitlab.URL, false))
	defer shutdown()

	// The first fetcher, which abandons its request once the build is in
	// flight. Its own outcome is a transport error and is not asserted on:
	// what matters is what the next fetcher sees.
	abandonCtx, abandon := context.WithCancel(t.Context())
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		req, reqErr := http.NewRequestWithContext(abandonCtx, http.MethodGet, "http://"+addr+serverCardLegacyPath, nil)
		if reqErr != nil {
			t.Errorf("build card request: %v", reqErr)
			return
		}
		if resp, doErr := testHTTPClient.Do(req); doErr == nil {
			resp.Body.Close()
		}
	}()
	select {
	case <-buildStarted:
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("card build never started")
	}
	abandon()
	<-firstDone
	// The handler learns of the disconnect from the connection's background
	// read, which is asynchronous to the client returning; the build is held a
	// little longer so the release does not race that read, since a handler
	// that sees both the finished build and the gone client picks either.
	time.Sleep(100 * time.Millisecond)

	close(releaseBuild)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+serverCardLegacyPath, nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := testHTTPClient.Do(req)
	if err != nil {
		t.Fatalf("second card request: %v", err)
	}
	body := readAndCloseBody(t, resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"card"`) {
		t.Errorf("second card request = %d %q, want the finished card", resp.StatusCode, body)
	}
}

// TestBuildServerCard_MinimalCapabilitySurface verifies that server-card
// generation returns a reduced catalog instead of failing when prompts are not
// registered.
func TestBuildServerCard_MinimalCapabilitySurface(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{
		GitLabURL:         "",
		SkipTLSVerify:     true,
		ToolSurface:       config.ToolSurfaceDynamic,
		CapabilitySurface: config.CapabilitySurfaceMinimal,
	}

	data, err := buildServerCard(context.Background(), cfg)
	if err != nil {
		t.Fatalf("buildServerCard() returned error: %v", err)
	}

	var card map[string]any
	if unmarshalErr := json.Unmarshal(data, &card); unmarshalErr != nil {
		t.Fatalf("invalid JSON: %v", unmarshalErr)
	}
	toolsRaw, toolsOK := card["tools"].([]any)
	if !toolsOK || len(toolsRaw) != 2 {
		t.Fatalf("card tools = %d, want 2 dynamic tools", len(toolsRaw))
	}
	resourcesRaw, resourcesOK := card["resources"].([]any)
	if !resourcesOK || len(resourcesRaw) == 0 {
		t.Fatal("card resources array missing or empty")
	}
	promptsRaw, promptsOK := card["prompts"].([]any)
	if !promptsOK {
		t.Fatal("card prompts array missing")
	}
	if len(promptsRaw) != 0 {
		t.Fatalf("card prompts = %d, want 0 for minimal capability surface", len(promptsRaw))
	}
}

// TestServeHTTP_ServerCardEndpoint_ReturnsToolList verifies that the
// /.well-known/mcp/server-card.json endpoint returns a valid server card
// with tools, and is accessible without authentication.
func TestServeHTTP_ServerCardEndpoint_ReturnsToolList(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	cfg := &config.Config{
		GitLabURL:      mockGL.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		ToolSurface:    config.ToolSurfaceMeta,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()

	errCh := serveHTTPInBackground(t, ctx, cfg, listener)

	waitForHTTPServerReady(t, addr, errCh)

	// GET /.well-known/mcp/server-card.json — no auth headers
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet,
		"http://"+addr+"/.well-known/mcp/server-card.json", nil)

	resp, reqErr := testHTTPClient.Do(req)
	if reqErr != nil {
		cancel()
		t.Fatalf("request failed: %v", reqErr)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200 OK, got %d: %s", resp.StatusCode, string(body))
	}

	if ct := resp.Header.Get(hdrContentType); ct != mimeJSON {
		t.Errorf("Content-Type = %q, want %q", ct, mimeJSON)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "public") {
		t.Errorf("Cache-Control = %q, want to contain 'public'", cc)
	}

	var card map[string]any
	body, _ := io.ReadAll(resp.Body)
	if unmarshalErr := json.Unmarshal(body, &card); unmarshalErr != nil {
		t.Fatalf("invalid JSON response: %v\nbody: %s", unmarshalErr, string(body))
	}

	toolsRaw, toolsOK := card["tools"].([]any)
	if !toolsOK || len(toolsRaw) == 0 {
		t.Fatal("server card 'tools' array missing or empty")
	}
	// The live surface publishes three icons (SVG + light/dark WebP) on
	// every icon-bearing entry; the card must not show less on any of the
	// four collections that carry them.
	for _, collection := range []string{"tools", "prompts", "resources", "resourceTemplates"} {
		t.Run(collection, func(t *testing.T) {
			entries, _ := card[collection].([]any)
			if len(entries) == 0 {
				t.Errorf("card %s array missing or empty", collection)
				return
			}
			for i, raw := range entries {
				entry, _ := raw.(map[string]any)
				if icons, _ := entry["icons"].([]any); len(icons) != 3 {
					t.Errorf("card %s[%d] icons = %d entries, want 3", collection, i, len(icons))
				}
			}
		})
	}

	// Verify serverInfo presence
	if _, siOK := card["serverInfo"].(map[string]any); !siOK {
		t.Error("server card missing 'serverInfo'")
	}

	cancel()
	select {
	case err = <-errCh:
		if err != nil {
			t.Fatalf("serveHTTP error: %v", err)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("serveHTTP did not shut down in time")
	}
}

// TestServeHTTP_DiscoveryCard_IsServedFromTheReservedPath drives the route
// mounted at /server-card against a listening server, which nothing else here
// did: the other card tests fetch the .well-known document, and the validator
// tests call the writer directly, so the handler that chooses between the card
// and a 503 was never run at all.
//
// What it pins is the distinction the two routes exist for. /server-card
// answers the SEP-2127 document: identity and connection metadata, under that
// extension's own media type, with no primitives, because the extension omits
// them on purpose. A regression that pointed this route back at the
// enumerating document would show up here as a "tools" key and the wrong
// Content-Type, which is exactly what the split was made to prevent.
func TestServeHTTP_DiscoveryCard_IsServedFromTheReservedPath(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	cfg := &config.Config{
		GitLabURL:      mockGL.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		ToolSurface:    config.ToolSurfaceDynamic,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()

	errCh := serveHTTPInBackground(t, ctx, cfg, listener)
	waitForHTTPServerReady(t, addr, errCh)

	body, status, header := getDiscoveryCard(t, addr)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", status, body)
	}
	if got := header.Get(hdrContentType); got != mimeServerCard {
		t.Errorf("Content-Type = %q, want %q", got, mimeServerCard)
	}
	if got, want := header.Get(hdrETag), entityTagFor(body); got != want {
		t.Errorf("ETag = %q, want %q, the validator over the bytes that were served", got, want)
	}

	var card map[string]any
	if unmarshalErr := json.Unmarshal(body, &card); unmarshalErr != nil {
		t.Fatalf("invalid JSON: %v\nbody: %s", unmarshalErr, body)
	}
	if got := card["$schema"]; got != discoveryCardSchema {
		t.Errorf("$schema = %v, want %q", got, discoveryCardSchema)
	}
	if got := card["name"]; got != discoveryCardName {
		t.Errorf("name = %v, want %q", got, discoveryCardName)
	}
	if _, listed := card["tools"]; listed {
		t.Error("the card at " + serverCardPath + " lists tools; that extension omits primitives, " +
			"and the enumerating document is the one at the .well-known path")
	}

	cancel()
	select {
	case serveErr := <-errCh:
		if serveErr != nil {
			t.Fatalf("serveHTTPOn() = %v, want a clean stop", serveErr)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("serveHTTPOn did not shut down in time")
	}
}

// TestServeHTTP_DiscoveryCard_AnswersAtEveryFormOfTheEndpointURL drives each
// path the SEP-2127 card is mounted at, for each shape of --public-url, against
// a listening server.
//
// The table test of [publicPaths] says which paths are asked for; this one
// says the mux answers them, which is where a registration could still go
// wrong: a pattern shadowed by the MCP endpoint's own, a path mounted twice
// (ServeMux panics at startup, which the /mcp row exists to rule out), or a
// preflight left on the old path only. Every form answers the same document
// under the same validator, so a client revalidating at one form with a tag
// another form gave it is told 304, and every form carries what the extension
// asks of a card response wherever it is served: readable from any origin,
// with its validator exposed to a script, cacheable, and never behind a
// challenge.
//
// The oauth row is the deployment #533 was filed from: published under a
// prefix, in oauth mode, where the bearer guard wraps the MCP endpoint's own
// patterns. The card paths sit beside those patterns rather than under the
// guard, so none of them may answer 401, and the AI Catalog path answers the
// same unauthenticated 404 there as in legacy mode.
func TestServeHTTP_DiscoveryCard_AnswersAtEveryFormOfTheEndpointURL(t *testing.T) {
	mockGL := newMockGitLabServer(t)

	tests := []struct {
		name      string
		authMode  string
		publicURL string
		paths     []string
	}{
		{name: "no public url", paths: []string{"/server-card", "/mcp/server-card"}},
		{name: "an origin with no path", publicURL: "https://mcp.example.com", paths: []string{"/server-card", "/mcp/server-card"}},
		{name: "an endpoint published at /mcp", publicURL: "https://mcp.example.com/mcp", paths: []string{"/server-card", "/mcp/server-card"}},
		{
			name:      "an endpoint published under a prefix",
			publicURL: "https://mcp.example.com/gitlab",
			paths:     []string{"/server-card", "/gitlab/server-card", "/mcp/server-card", "/gitlab/mcp/server-card"},
		},
		{
			name:      "an endpoint published under a prefix that ends in /mcp",
			publicURL: "https://mcp.example.com/gitlab/mcp",
			paths:     []string{"/server-card", "/gitlab/mcp/server-card", "/mcp/server-card", "/gitlab/mcp/mcp/server-card"},
		},
		{
			name:      "oauth mode under a prefix",
			authMode:  "oauth",
			publicURL: "https://mcp.example.com/gitlab",
			paths:     []string{"/server-card", "/gitlab/server-card", "/mcp/server-card", "/gitlab/mcp/server-card"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := statelessTestConfig(mockGL.URL, false)
			cfg.PublicURL = tt.publicURL
			if tt.authMode != "" {
				cfg.AuthMode = tt.authMode
				cfg.OAuthCacheTTL = config.DefaultOAuthCacheTTL
			}
			addr, shutdown := startStatelessServeHTTP(t, cfg)
			defer shutdown()

			var document []byte
			for _, path := range tt.paths {
				t.Run(path, func(t *testing.T) {
					body := assertDiscoveryCardServed(t, addr, path)
					if document == nil {
						document = body
					} else if !bytes.Equal(body, document) {
						t.Errorf("GET %s answered a different document than %s", path, tt.paths[0])
					}
					assertCardNotModified(t, "http://"+addr+path, entityTagFor(document))
					assertCardPreflight(t, "http://"+addr+path)
				})
			}

			assertAICatalogNotServed(t, addr)
			if tt.authMode == "oauth" {
				// The guard is there, on the endpoint beside the card: a
				// row whose cards answered only because oauth mode never
				// engaged would prove nothing about the guard.
				assertBearerChallengeAt(t, addr, "/gitlab/mcp")
			}
		})
	}
}

// assertDiscoveryCardServed fetches the SEP-2127 card at path and holds the
// response to what the extension asks of a card wherever it is served: 200
// under the card's media type with a validator for exactly those bytes,
// readable from any origin, the validator exposed to a script, cacheable, and
// no challenge. It returns the body so the caller can compare the forms.
func assertDiscoveryCardServed(t *testing.T, addr, path string) []byte {
	t.Helper()
	body, status, header := getDiscoveryCardAt(t, addr, path)
	if status != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200: %s", path, status, body)
	}
	if got := header.Get(hdrContentType); got != mimeServerCard {
		t.Errorf("GET %s Content-Type = %q, want %q", path, got, mimeServerCard)
	}
	if got, want := header.Get(hdrETag), entityTagFor(body); got != want {
		t.Errorf("GET %s ETag = %q, want %q", path, got, want)
	}
	if got := header.Get(headerAllowOrigin); got != "*" {
		t.Errorf("GET %s %s = %q, want *", path, headerAllowOrigin, got)
	}
	if got := header.Get(headerExposeHeaders); got != hdrETag {
		t.Errorf("GET %s %s = %q, want %q so a script can read the validator", path, headerExposeHeaders, got, hdrETag)
	}
	if got := header.Get(hdrCacheControl); got != cacheControlPublic1h {
		t.Errorf("GET %s %s = %q, want %q", path, hdrCacheControl, got, cacheControlPublic1h)
	}
	if got := header.Get("WWW-Authenticate"); got != "" {
		t.Errorf("GET %s WWW-Authenticate = %q, want none: the card is public in every auth mode", path, got)
	}
	return body
}

// assertAICatalogNotServed holds /.well-known/ai-catalog.json to the
// catch-all's unauthenticated 404: the catalog lists what a whole host
// publishes, so it belongs to the deployment rather than this process.
func assertAICatalogNotServed(t *testing.T, addr string) {
	t.Helper()
	body, status, header := getDiscoveryCardAt(t, addr, "/.well-known/ai-catalog.json")
	if status != http.StatusNotFound {
		t.Errorf("GET /.well-known/ai-catalog.json = %d, want 404: the catalog belongs to the deployment: %s", status, body)
	}
	if got := header.Get("WWW-Authenticate"); got != "" {
		t.Errorf("the AI Catalog 404 carries WWW-Authenticate %q, want none", got)
	}
}

// assertBearerChallengeAt posts an unauthenticated MCP request to path and
// expects the bearer guard's 401 with its challenge.
func assertBearerChallengeAt(t *testing.T, addr, path string) {
	t.Helper()
	req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr+path,
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if reqErr != nil {
		t.Fatalf("build the endpoint request: %v", reqErr)
	}
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	resp, doErr := testHTTPClient.Do(req)
	if doErr != nil {
		t.Fatalf("POST %s: %v", path, doErr)
	}
	readAndCloseBody(t, resp)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("POST %s without a token = %d, want 401", path, resp.StatusCode)
	}
	if got := resp.Header.Get("WWW-Authenticate"); !strings.HasPrefix(got, "Bearer") {
		t.Errorf("POST %s WWW-Authenticate = %q, want a Bearer challenge", path, got)
	}
}

// assertCardNotModified revalidates a card URL with a tag and expects 304.
func assertCardNotModified(t *testing.T, cardURL, tag string) {
	t.Helper()
	req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodGet, cardURL, http.NoBody)
	if reqErr != nil {
		t.Fatalf("build the conditional request: %v", reqErr)
	}
	req.Header.Set("If-None-Match", tag)
	resp, doErr := testHTTPClient.Do(req)
	if doErr != nil {
		t.Fatalf("GET %s: %v", cardURL, doErr)
	}
	readAndCloseBody(t, resp)
	if resp.StatusCode != http.StatusNotModified {
		t.Errorf("GET %s with If-None-Match %s = %d, want %d", cardURL, tag, resp.StatusCode, http.StatusNotModified)
	}
}

// TestServeHTTP_DiscoveryCardCannotBeRendered_AnswersUnavailable covers the
// other half of that handler, the deployment whose card could not be rendered.
//
// buildDiscoveryCard marshals identity constants, this binary's version and
// the deployment's own flags, so no configuration reaches the failure and the
// builder is replaced through the package seam instead. The behavior being
// pinned is that the failure is silent in neither direction: startup names the
// route it has just disabled, and that route answers 503 with a JSON body
// rather than 200 and a card-shaped nothing, which is what a scanner would
// otherwise record as this server's identity.
func TestServeHTTP_DiscoveryCardCannotBeRendered_AnswersUnavailable(t *testing.T) {
	logged := captureLogMessages(t)

	originalBuild := buildDiscoveryCardFn
	buildDiscoveryCardFn = func(*config.Config) ([]byte, error) {
		return nil, errors.New("forced card failure")
	}
	t.Cleanup(func() { buildDiscoveryCardFn = originalBuild })

	mockGL := newMockGitLabServer(t)
	cfg := &config.Config{
		GitLabURL:      mockGL.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		ToolSurface:    config.ToolSurfaceDynamic,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()

	errCh := serveHTTPInBackground(t, ctx, cfg, listener)
	waitForHTTPServerReady(t, addr, errCh)

	body, status, header := getDiscoveryCard(t, addr)
	if status != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d: %s", status, http.StatusServiceUnavailable, body)
	}
	if got := header.Get(hdrContentType); got != mimeJSON {
		t.Errorf("Content-Type = %q, want %q: the body is JSON and the response also carries nosniff", got, mimeJSON)
	}
	if !strings.Contains(string(body), "server card unavailable") {
		t.Errorf("body = %s, want the JSON refusal naming the card as unavailable", body)
	}
	if !logged("failed to build the server card, these paths answer 503: /server-card, /mcp/server-card") {
		t.Error("startup logged no warning naming every route the failed build disabled")
	}
	for _, path := range []string{serverCardPath, mcpEndpointPath + serverCardPath} {
		t.Run(path, func(t *testing.T) {
			if _, got, _ := getDiscoveryCardAt(t, addr, path); got != http.StatusServiceUnavailable {
				t.Errorf("GET %s = %d, want %d: every form of the card shares one failed build", path, got, http.StatusServiceUnavailable)
			}
		})
	}

	cancel()
	select {
	case serveErr := <-errCh:
		if serveErr != nil {
			t.Fatalf("serveHTTPOn() = %v, want a clean stop", serveErr)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("serveHTTPOn did not shut down in time")
	}
}

// getDiscoveryCard fetches the SEP-2127 card from a running server, so the two
// tests above assert on the same fetch.
//
// It returns the parts of the answer rather than the [http.Response] itself:
// the body is read and the response closed here, and handing back a value
// whose body is already closed would invite a caller to read it again.
func getDiscoveryCard(t *testing.T, addr string) (body []byte, status int, header http.Header) {
	t.Helper()
	return getDiscoveryCardAt(t, addr, serverCardPath)
}

// getDiscoveryCardAt is [getDiscoveryCard] for any path the card may be
// mounted at, which is every form of the MCP endpoint's URL with the
// extension's suffix appended.
func getDiscoveryCardAt(t *testing.T, addr, path string) (body []byte, status int, header http.Header) {
	t.Helper()

	req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodGet,
		"http://"+addr+path, http.NoBody)
	if reqErr != nil {
		t.Fatalf("build the card request: %v", reqErr)
	}
	resp, doErr := testHTTPClient.Do(req)
	if doErr != nil {
		t.Fatalf("GET %s: %v", path, doErr)
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		t.Fatalf("read the card body: %v", readErr)
	}
	return body, resp.StatusCode, resp.Header
}

// TestServeHTTP_ServerCardEndpoint_CORSAndCapabilities pins the card
// behaviors added for the 2026-07-28 conformance pass: cross-origin reads
// (GET Allow-Origin, OPTIONS preflight with the Allow-Headers echo) and the
// capabilities key sourced from the live handshake, which must not carry
// the SEP-2577-deprecated logging capability. Deleting any of them must
// fail here, not only in a manual wire check.
func TestServeHTTP_ServerCardEndpoint_CORSAndCapabilities(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	cfg := &config.Config{
		GitLabURL:      mockGL.URL,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		ToolSurface:    config.ToolSurfaceMeta,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()

	errCh := serveHTTPInBackground(t, ctx, cfg, listener)
	waitForHTTPServerReady(t, addr, errCh)

	cardURL := "http://" + addr + "/.well-known/mcp/server-card.json"

	t.Run("GET carries Allow-Origin and handshake capabilities without logging", func(t *testing.T) {
		assertCardGETCORSAndCapabilities(t, cardURL)
	})
	t.Run("OPTIONS preflight answers CORS and echoes requested headers", func(t *testing.T) {
		assertCardPreflight(t, cardURL)
	})

	cancel()
	select {
	case err = <-errCh:
		if err != nil {
			t.Fatalf("serveHTTP error: %v", err)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("serveHTTP did not shut down in time")
	}
}

// assertCardGETCORSAndCapabilities fetches the card and checks the CORS
// header, the capabilities key sourced from the live handshake, and the
// absence of the SEP-2577-deprecated logging capability.
func assertCardGETCORSAndCapabilities(t *testing.T, cardURL string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, cardURL, nil)
	resp, reqErr := testHTTPClient.Do(req)
	if reqErr != nil {
		t.Fatalf("request failed: %v", reqErr)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("GET Access-Control-Allow-Origin = %q, want *", got)
	}
	var card map[string]any
	body, _ := io.ReadAll(resp.Body)
	if unmarshalErr := json.Unmarshal(body, &card); unmarshalErr != nil {
		t.Fatalf("invalid JSON response: %v", unmarshalErr)
	}
	caps, ok := card["capabilities"].(map[string]any)
	if !ok {
		t.Fatal("server card missing 'capabilities'")
	}
	if _, hasTools := caps["tools"]; !hasTools {
		t.Error("card capabilities missing 'tools' — not sourced from the live handshake?")
	}
	if _, hasLogging := caps["logging"]; hasLogging {
		t.Error("card capabilities carry 'logging', deprecated by SEP-2577 — the empty-capabilities pin regressed")
	}
}

// assertCardPreflight sends the one preflight the card route can receive —
// a fetch stamped with a custom header — and checks the response names the
// header back, without which the browser refuses the actual GET.
func assertCardPreflight(t *testing.T, cardURL string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodOptions, cardURL, nil)
	req.Header.Set("Origin", "https://scanner.example")
	req.Header.Set("Access-Control-Request-Method", http.MethodGet)
	req.Header.Set("Access-Control-Request-Headers", "x-scanner-id")
	resp, reqErr := testHTTPClient.Do(req)
	if reqErr != nil {
		t.Fatalf("request failed: %v", reqErr)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 No Content, got %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("OPTIONS Access-Control-Allow-Origin = %q, want *", got)
	}
	if got := resp.Header.Get("Access-Control-Allow-Methods"); !strings.Contains(got, http.MethodGet) {
		t.Errorf("OPTIONS Access-Control-Allow-Methods = %q, want to contain GET", got)
	}
	if got := resp.Header.Get("Access-Control-Allow-Headers"); got != "x-scanner-id" {
		t.Errorf("OPTIONS Access-Control-Allow-Headers = %q, want the echoed x-scanner-id", got)
	}
	if got := resp.Header.Get("Access-Control-Max-Age"); got != "3600" {
		t.Errorf("OPTIONS Access-Control-Max-Age = %q, want 3600 so the preflight is not repeated per fetch", got)
	}

	// A preflight that asks for no header is granted none: echoing allows
	// exactly what was asked for, and nothing was.
	bare, _ := http.NewRequestWithContext(t.Context(), http.MethodOptions, cardURL, nil)
	bare.Header.Set("Origin", "https://scanner.example")
	bare.Header.Set("Access-Control-Request-Method", http.MethodGet)
	bareResp, bareErr := testHTTPClient.Do(bare)
	if bareErr != nil {
		t.Fatalf("request failed: %v", bareErr)
	}
	defer bareResp.Body.Close()
	if bareResp.StatusCode != http.StatusNoContent {
		t.Fatalf("a preflight naming no header: expected 204 No Content, got %d", bareResp.StatusCode)
	}
	if got := bareResp.Header.Get("Access-Control-Allow-Headers"); got != "" {
		t.Errorf("a preflight naming no header was granted %q, want none", got)
	}
}

// TestEffectiveIdleTimeout verifies the mapping from the raw --http-idle-timeout
// value to the duration applied to http.Server.IdleTimeout. The key case is 0,
// which must map to the disabled sentinel (not Go's ReadTimeout fallback) so that
// long-lived Streamable HTTP (SSE) connections are not severed; any positive value
// must pass through unchanged.
func TestEffectiveIdleTimeout(t *testing.T) {
	tests := []struct {
		name  string
		input time.Duration
		want  time.Duration
	}{
		{"zero disables via sentinel", 0, idleTimeoutDisabled},
		{"positive passes through", 30 * time.Second, 30 * time.Second},
		{"large value passes through", 30 * time.Minute, 30 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := effectiveIdleTimeout(tt.input); got != tt.want {
				t.Errorf("effectiveIdleTimeout(%s) = %s, want %s", tt.input, got, tt.want)
			}
		})
	}
}

// TestNewHTTPServer_Timeouts verifies that newHTTPServer applies the timeout
// policy: fixed request-read guards, IdleTimeout from effectiveIdleTimeout, and a
// fixed global WriteTimeout (slow-write guard) regardless of the idle timeout. The
// long-lived SSE write deadline is disabled separately by sseWriteDeadlineMiddleware.
func TestNewHTTPServer_Timeouts(t *testing.T) {
	tests := []struct {
		name     string
		idle     time.Duration
		wantIdle time.Duration
	}{
		{"disabled (0)", 0, idleTimeoutDisabled},
		{"short idle", 30 * time.Second, 30 * time.Second},
		{"long idle", 30 * time.Minute, 30 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newHTTPServer(":0", http.NewServeMux(), tt.idle)
			if srv.IdleTimeout != tt.wantIdle {
				t.Errorf("IdleTimeout = %s, want %s", srv.IdleTimeout, tt.wantIdle)
			}
			if srv.WriteTimeout != baseHTTPWriteTimeout {
				t.Errorf("WriteTimeout = %s, want fixed %s", srv.WriteTimeout, baseHTTPWriteTimeout)
			}
			if srv.ReadHeaderTimeout != baseHTTPReadHeaderTimeout {
				t.Errorf("ReadHeaderTimeout = %s, want %s", srv.ReadHeaderTimeout, baseHTTPReadHeaderTimeout)
			}
			if srv.ReadTimeout != baseHTTPReadTimeout {
				t.Errorf("ReadTimeout = %s, want %s", srv.ReadTimeout, baseHTTPReadTimeout)
			}
		})
	}
}

// TestNewHTTPServer_HeaderCeiling_IsFarBelowTheStandardLibraryDefault verifies
// that a request's headers are bounded before anything reads them.
//
// Every header-borne carrier is written to the log before the caller is
// authenticated: the Host of a refused request, the method of a cross-origin
// one. Go's own ceiling is 1 MiB, so twenty requests were enough to write 18 MB
// of stderr and 2500 to write 157 MB, from a client that never presented a
// credential. The timeouts above bound how long a request may take; this bounds
// how much of one there can be.
func TestNewHTTPServer_HeaderCeiling_IsFarBelowTheStandardLibraryDefault(t *testing.T) {
	srv := newHTTPServer(":0", http.NewServeMux(), 0)
	if srv.MaxHeaderBytes != baseHTTPMaxHeaderBytes {
		t.Errorf("MaxHeaderBytes = %d, want %d", srv.MaxHeaderBytes, baseHTTPMaxHeaderBytes)
	}
	if srv.MaxHeaderBytes >= http.DefaultMaxHeaderBytes {
		t.Errorf("MaxHeaderBytes = %d, which is not below the standard library's %d default",
			srv.MaxHeaderBytes, http.DefaultMaxHeaderBytes)
	}
}

// TestHTTPServerTimeouts_AreDeadlinesRatherThanTheAbsenceOfOne asserts what the
// three base timeouts mean, which the tests that read them off the built server
// cannot.
//
// Those compare srv.ReadTimeout against baseHTTPReadTimeout and so on: the
// assertion and the thing asserted are the same constant, so one that collapsed
// would move both sides and fail nothing. And the direction it would collapse
// in is the dangerous one, because net/http reads a zero deadline as no
// deadline at all. A zero WriteTimeout is precisely the slow-write exposure the
// comment above it names, arrived at silently.
//
// The ordering is the part worth stating beyond "positive". Headers are a
// prefix of the request, and the response is written after the request has been
// read, so a read-header budget above the read budget, or a read budget above
// the write budget, describes a request that must finish before its own prefix
// does.
func TestHTTPServerTimeouts_AreDeadlinesRatherThanTheAbsenceOfOne(t *testing.T) {
	t.Parallel()

	if baseHTTPReadHeaderTimeout <= 0 {
		t.Errorf("baseHTTPReadHeaderTimeout = %s: net/http takes a zero deadline as none, "+
			"so a peer could hold a connection open sending headers forever", baseHTTPReadHeaderTimeout)
	}
	if baseHTTPReadTimeout < baseHTTPReadHeaderTimeout {
		t.Errorf("baseHTTPReadTimeout = %s is below baseHTTPReadHeaderTimeout = %s: "+
			"the headers are a prefix of the request, so the whole request cannot be given less time than its prefix",
			baseHTTPReadTimeout, baseHTTPReadHeaderTimeout)
	}
	if baseHTTPWriteTimeout < baseHTTPReadTimeout {
		t.Errorf("baseHTTPWriteTimeout = %s is below baseHTTPReadTimeout = %s: "+
			"the response is written after the request has been read, so the write budget cannot be the smaller of the two",
			baseHTTPWriteTimeout, baseHTTPReadTimeout)
	}
}

// TestIdleTimeoutDisabled_OutlastsEveryOtherDeadline pins the one property the
// sentinel exists for.
//
// The operator's way of saying "do not close idle connections" is 0, and
// net/http answers a zero IdleTimeout by falling back to ReadTimeout — thirty
// seconds, not never. The sentinel is what beats that fallback, so it has to
// be a duration nothing in a deployment's life reaches; a sentinel that shrank
// to zero would restore the very fallback it replaces, and one that shrank to
// a few days would close connections on a long-lived deployment while every
// test comparing it against itself stayed green.
func TestIdleTimeoutDisabled_OutlastsEveryOtherDeadline(t *testing.T) {
	t.Parallel()

	disabled := effectiveIdleTimeout(0)
	if disabled <= baseHTTPReadTimeout {
		t.Errorf("effectiveIdleTimeout(0) = %s, which does not beat the %s ReadTimeout net/http falls back to "+
			"when IdleTimeout is zero: idle closure is not disabled at all", disabled, baseHTTPReadTimeout)
	}
	if year := 365 * 24 * time.Hour; disabled < year {
		t.Errorf("effectiveIdleTimeout(0) = %s, want at least %s: the sentinel stands for "+
			"\"never\", and a deployment outlives anything shorter", disabled, year)
	}
}

// TestTokenCacheSweepInterval_FloorsTheCadenceAtTheShortestTTL asserts the
// shape of the cadence rather than either of the two numbers behind it.
//
// The sweep runs at a fraction of the cache's TTL so a dead entry does not
// outlive its usefulness by much, with a floor so the shortest TTL the flag
// accepts does not turn the sweep into a hot loop over a map every
// authenticated request reads. Nothing here names tokenCacheSweepMinInterval or
// tokenCacheSweepDivisor, so a floor that collapsed to zero would leave the
// function returning a quarter of a minute at the low end with no test the
// wiser — the floor would still exist and would floor nothing.
func TestTokenCacheSweepInterval_FloorsTheCadenceAtTheShortestTTL(t *testing.T) {
	t.Parallel()

	shortest := tokenCacheSweepInterval(config.MinOAuthCacheTTL)
	if fraction := config.MinOAuthCacheTTL / tokenCacheSweepDivisor; shortest <= fraction {
		t.Errorf("tokenCacheSweepInterval(%s) = %s, which is no longer than the %s the fraction alone gives: "+
			"the floor is not binding at the shortest TTL the flag accepts, so it bounds nothing",
			config.MinOAuthCacheTTL, shortest, fraction)
	}
	longest := tokenCacheSweepInterval(config.MaxOAuthCacheTTL)
	if want := config.MaxOAuthCacheTTL / tokenCacheSweepDivisor; longest != want {
		t.Errorf("tokenCacheSweepInterval(%s) = %s, want the %s fraction: past the floor the cadence follows the TTL",
			config.MaxOAuthCacheTTL, longest, want)
	}
}

// TestSSEWriteDeadlineMiddleware_PassesThrough verifies that the middleware
// forwards every request to the wrapped handler — the long-lived SSE streams
// whose write deadline it clears (the standalone GET and streamed POST responses,
// both of which negotiate text/event-stream) and ordinary requests that keep
// WriteTimeout.
func TestSSEWriteDeadlineMiddleware_PassesThrough(t *testing.T) {
	tests := []struct {
		name   string
		method string
		accept string
	}{
		{"sse get stream", http.MethodGet, "text/event-stream"},
		{"plain get", http.MethodGet, "application/json"},
		{"mcp post", http.MethodPost, "application/json, text/event-stream"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			h := sseWriteDeadlineMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				called = true
				w.WriteHeader(http.StatusOK)
			}))
			req := httptest.NewRequestWithContext(context.Background(), tt.method, "/mcp", nil)
			req.Header.Set("Accept", tt.accept)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if !called {
				t.Error("wrapped handler was not called")
			}
			if rec.Code != http.StatusOK {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
			}
		})
	}
}

// TestRunHTTP_NegativeIdleTimeout_Rejected verifies that runHTTP rejects a
// negative --http-idle-timeout with an actionable error.
func TestRunHTTP_NegativeIdleTimeout_Rejected(t *testing.T) {
	err := runHTTPExpectingRefusal(t, &httpConfig{
		gitlabURL:       "https://gitlab.example.com",
		maxHTTPClients:  config.DefaultMaxHTTPClients,
		sessionTimeout:  config.DefaultSessionTimeout,
		httpIdleTimeout: -1 * time.Second,
	})
	if err == nil {
		t.Fatal("expected error for negative http-idle-timeout")
	}
	if !strings.Contains(err.Error(), "http-idle-timeout") {
		t.Errorf("error should mention http-idle-timeout, got: %v", err)
	}
}

// TestDefaultHTTPIdleTimeout_DisabledByDefault documents that the default value
// disables HTTP-layer idle closure (0), so --session-timeout governs idle session
// lifetime out of the box.
func TestDefaultHTTPIdleTimeout_DisabledByDefault(t *testing.T) {
	if defaultHTTPIdleTimeout != 0 {
		t.Errorf("defaultHTTPIdleTimeout = %s, want 0 (disabled)", defaultHTTPIdleTimeout)
	}
	if got := effectiveIdleTimeout(defaultHTTPIdleTimeout); got != idleTimeoutDisabled {
		t.Errorf("effectiveIdleTimeout(default) = %s, want %s", got, idleTimeoutDisabled)
	}
}

// TestConfigFromHTTPFlags_StatelessJSONResponse_Propagated verifies that the
// --stateless and --json-response CLI flags are carried into config.Config so
// the streamable HTTP handler options can consume them.
//
// The zero-value httpConfig case asserts struct-to-struct mapping only: the
// flag layer defaults -stateless to true, while a zero httpConfig (as built
// directly in tests) still maps to Stateless=false.
func TestConfigFromHTTPFlags_StatelessJSONResponse_Propagated(t *testing.T) {
	hcfg := &httpConfig{stateless: true, jsonResponse: true, maxRequestBodyBytes: 2048}
	cfg := configFromHTTPFlags(hcfg, "", edition.Free, false)
	if !cfg.Stateless {
		t.Error("configFromHTTPFlags() Stateless = false, want true")
	}
	if !cfg.JSONResponse {
		t.Error("configFromHTTPFlags() JSONResponse = false, want true")
	}
	if cfg.MaxRequestBodyBytes != 2048 {
		t.Errorf("configFromHTTPFlags() MaxRequestBodyBytes = %d, want 2048", cfg.MaxRequestBodyBytes)
	}
	defaults := configFromHTTPFlags(&httpConfig{}, "", edition.Free, false)
	if defaults.Stateless || defaults.JSONResponse {
		t.Errorf("configFromHTTPFlags() defaults: Stateless=%v JSONResponse=%v, want false/false",
			defaults.Stateless, defaults.JSONResponse)
	}
}

// TestConfigFromHTTPFlags_EveryFlagLandsInItsOwnField holds the whole
// flag-to-configuration mapping, not a sample of it. Every value that is not a
// boolean differs from all of its siblings, so a field filled from the one
// beside it (the two authentication budgets, the three metadata links, the
// certificate and its key) is a mismatch here. The booleans cannot all
// differ, so each is driven on its own and the whole struct compared, which is
// what tells a swap between two of them from a correct mapping.
func TestConfigFromHTTPFlags_EveryFlagLandsInItsOwnField(t *testing.T) {
	base := httpConfig{
		gitlabURL:             "https://first.example.test",
		gitlabURLs:            repeatedFlag{"https://first.example.test", "https://second.example.test"},
		toolSurface:           "surface-flag-the-caller-already-parsed",
		capabilitySurface:     "capability-surface-value",
		tier:                  "ultimate",
		excludeTools:          "tool.one, tool.two",
		maxHTTPClients:        101,
		sessionTimeout:        31 * time.Minute,
		revalidateInterval:    16 * time.Minute,
		poolIdleTimeout:       61 * time.Minute,
		actionTimeout:         66 * time.Minute,
		drainDelay:            7 * time.Second,
		maxRequestBodyBytes:   4097,
		uploadMaxFileSize:     7340033,
		language:              "language-value",
		authMode:              "auth-mode-value",
		publicURL:             "https://public.example.test/prefix",
		resourceDocumentation: "https://docs.example.test/app",
		resourcePolicyURI:     "https://policy.example.test/data",
		resourceTermsURI:      "https://terms.example.test/tos",
		oauthCacheTTL:         17 * time.Minute,
		oauthClientUID:        "uid-one,uid-two",
		trustedProxyHeader:    "X-Proxy-Header-Value",
		trustedProxies:        "10.0.0.1, 10.0.0.0/8",
		trustedOrigins:        "https://origin.example.test",
		rateLimitRPS:          7.5,
		rateLimitBurst:        41,
		authFailureLimit:      11,
		authFailureWindow:     2 * time.Minute,
		authDistinctLimit:     51,
		authDistinctWindow:    11 * time.Minute,
		metaParamSchema:       "meta-param-schema-value",
		tlsCert:               "/etc/tls/cert.pem",
		tlsKey:                "/etc/tls/key.pem",
		socketModeParsed:      0o640,
	}
	want := config.Config{
		GitLabURL:              "https://first.example.test",
		GitLabURLs:             []string{"https://first.example.test", "https://second.example.test"},
		ToolSurface:            "surface-argument",
		CapabilitySurface:      "capability-surface-value",
		Tier:                   edition.Premium,
		ExcludeTools:           []string{"tool.one", "tool.two"},
		MaxHTTPClients:         101,
		SessionTimeout:         31 * time.Minute,
		RevalidateInterval:     16 * time.Minute,
		PoolIdleTimeout:        61 * time.Minute,
		ActionTimeout:          66 * time.Minute,
		DrainDelay:             7 * time.Second,
		MaxRequestBodyBytes:    4097,
		UploadMaxFileSize:      7340033,
		Language:               "language-value",
		AuthMode:               "auth-mode-value",
		PublicURL:              "https://public.example.test/prefix",
		ResourceDocumentation:  "https://docs.example.test/app",
		ResourcePolicyURI:      "https://policy.example.test/data",
		ResourceTermsURI:       "https://terms.example.test/tos",
		OAuthCacheTTL:          17 * time.Minute,
		OAuthClientUIDs:        []string{"uid-one", "uid-two"},
		TrustedProxyHeader:     "X-Proxy-Header-Value",
		TrustedProxies:         []string{"10.0.0.1", "10.0.0.0/8"},
		TrustedOrigins:         []string{"https://origin.example.test", "https://public.example.test"},
		RateLimitRPS:           7.5,
		RateLimitBurst:         41,
		AuthFailureLimit:       11,
		AuthFailureWindow:      2 * time.Minute,
		AuthDistinctTokenLimit: 51,
		AuthDistinctWindow:     11 * time.Minute,
		MetaParamSchema:        "meta-param-schema-value",
		TLSCertFile:            "/etc/tls/cert.pem",
		TLSKeyFile:             "/etc/tls/key.pem",
		SocketMode:             0o640,
	}

	cases := []struct {
		name         string
		set          func(*httpConfig)
		tierExplicit bool
		mark         func(*config.Config)
	}{
		{name: "no switch on", set: func(*httpConfig) {}, mark: func(*config.Config) {}},
		{name: "tier explicit", set: func(*httpConfig) {}, tierExplicit: true, mark: func(c *config.Config) { c.TierExplicit = true }},
		{name: "skip-tls-verify", set: func(h *httpConfig) { h.skipTLSVerify = true }, mark: func(c *config.Config) { c.SkipTLSVerify = true }},
		{name: "read-only", set: func(h *httpConfig) { h.readOnly = true }, mark: func(c *config.Config) { c.ReadOnly = true }},
		{name: "safe-mode", set: func(h *httpConfig) { h.safeMode = true }, mark: func(c *config.Config) { c.SafeMode = true }},
		{name: "embedded-resources", set: func(h *httpConfig) { h.embeddedResources = true }, mark: func(c *config.Config) { c.EmbeddedResources = true }},
		{name: "ignore-scopes", set: func(h *httpConfig) { h.ignoreScopes = true }, mark: func(c *config.Config) { c.IgnoreScopes = true }},
		{name: "stateless", set: func(h *httpConfig) { h.stateless = true }, mark: func(c *config.Config) { c.Stateless = true }},
		{name: "json-response", set: func(h *httpConfig) { h.jsonResponse = true }, mark: func(c *config.Config) { c.JSONResponse = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hcfg := base
			tc.set(&hcfg)
			expected := want
			tc.mark(&expected)

			got := configFromHTTPFlags(&hcfg, "surface-argument", edition.Premium, tc.tierExplicit)
			for _, field := range configFieldsThatDiffer(*got, expected) {
				t.Errorf("configFromHTTPFlags() %s differs from the flag it maps", field)
			}
		})
	}
}

// configFieldsThatDiffer names each field of two configurations that does not
// hold the same value, with both values, so a failed mapping says which flag
// went where instead of printing two structs of forty fields.
func configFieldsThatDiffer(got, want config.Config) []string {
	var differ []string
	gotValue, wantValue := reflect.ValueOf(got), reflect.ValueOf(want)
	for i := range gotValue.NumField() {
		g, w := gotValue.Field(i).Interface(), wantValue.Field(i).Interface()
		if !reflect.DeepEqual(g, w) {
			differ = append(differ, fmt.Sprintf("%s = %v, want %v", gotValue.Type().Field(i).Name, g, w))
		}
	}
	return differ
}

// TestStreamableHTTPOptions_MapsConfigFields verifies that the shared handler
// options builder copies session timeout, stateless mode, and JSON response
// mode from config so the legacy and OAuth paths cannot drift apart.
func TestStreamableHTTPOptions_MapsConfigFields(t *testing.T) {
	tests := []struct {
		name         string
		cfg          *config.Config
		stateless    bool
		jsonResponse bool
	}{
		{"defaults", &config.Config{SessionTimeout: config.DefaultSessionTimeout}, false, false},
		{"stateless", &config.Config{Stateless: true}, true, false},
		{"json_response", &config.Config{JSONResponse: true}, false, true},
		{"both", &config.Config{Stateless: true, JSONResponse: true}, true, true},
		{"body_limit", &config.Config{MaxRequestBodyBytes: 1024}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := streamableHTTPOptions(tt.cfg)
			if opts.SessionTimeout != tt.cfg.SessionTimeout {
				t.Errorf("SessionTimeout = %v, want %v", opts.SessionTimeout, tt.cfg.SessionTimeout)
			}
			if opts.Stateless != tt.stateless {
				t.Errorf("Stateless = %v, want %v", opts.Stateless, tt.stateless)
			}
			if opts.JSONResponse != tt.jsonResponse {
				t.Errorf("JSONResponse = %v, want %v", opts.JSONResponse, tt.jsonResponse)
			}
			if !opts.PropagateRequestCancellation {
				t.Error("PropagateRequestCancellation = false, want always true")
			}
			if opts.MaxRequestBodyBytes != tt.cfg.MaxRequestBodyBytes {
				t.Errorf("MaxRequestBodyBytes = %d, want %d", opts.MaxRequestBodyBytes, tt.cfg.MaxRequestBodyBytes)
			}
			if opts.StreamKeepAlive != sseKeepAliveInterval {
				t.Errorf("StreamKeepAlive = %v, want sseKeepAliveInterval (%v), the interval every other stream is kept alive at", opts.StreamKeepAlive, sseKeepAliveInterval)
			}
		})
	}
}

// startStatelessServeHTTP boots serveHTTP with the given config on a free
// port and returns the address plus a shutdown func that asserts clean exit.
func startStatelessServeHTTP(t *testing.T, cfg *config.Config) (string, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		cancel()
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()

	errCh := serveHTTPInBackground(t, ctx, cfg, listener)
	waitForHTTPServerReady(t, addr, errCh)

	return addr, func() {
		cancel()
		select {
		case serveErr := <-errCh:
			if serveErr != nil {
				t.Fatalf("serveHTTP error: %v", serveErr)
			}
		case <-time.After(testHTTPLivenessTimeout):
			t.Fatal("serveHTTP did not shut down in time")
		}
	}
}

// statelessTestConfig returns an HTTP-mode config in stateless mode with the
// dynamic tool surface, backed by the given mock GitLab server URL.
func statelessTestConfig(gitlabURL string, jsonResponse bool) *config.Config {
	return &config.Config{
		GitLabURL:      gitlabURL,
		ToolSurface:    config.ToolSurfaceDynamic,
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		SessionTimeout: config.DefaultSessionTimeout,
		Stateless:      true,
		JSONResponse:   jsonResponse,
	}
}

// postStatelessJSONRPC sends one self-contained JSON-RPC POST (no session
// header) and returns the response. Callers own resp.Body.
func postStatelessJSONRPC(t *testing.T, addr, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	req.Header.Set("PRIVATE-TOKEN", testToken)
	resp, err := testHTTPClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	return resp
}

// TestServeHTTP_Stateless_ToolsListWithoutSession verifies that in stateless
// mode a tools/list POST succeeds without any prior initialize call, the
// response carries no Mcp-Session-Id header, and the default response body is
// an SSE stream (text/event-stream).
func TestServeHTTP_Stateless_ToolsListWithoutSession(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	addr, shutdown := startStatelessServeHTTP(t, statelessTestConfig(mockGL.URL, false))
	defer shutdown()

	resp := postStatelessJSONRPC(t, addr, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200 OK, got %d: %s", resp.StatusCode, string(body))
	}
	if got := resp.Header.Get(hdrMCPSessionID); got != "" {
		t.Errorf("stateless response must not set %s, got %q", hdrMCPSessionID, got)
	}
	if ct := resp.Header.Get(hdrContentType); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("default stateless Content-Type = %q, want text/event-stream", ct)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "gitlab_find_action") {
		t.Errorf("tools/list body does not mention gitlab_find_action: %s", string(body))
	}
}

// TestServeHTTP_Stateless_GETMethodNotAllowed verifies that stateless mode
// rejects GET on the MCP endpoint with 405 and an Allow: POST header, per the
// sessionless streamable HTTP semantics of SEP-2567.
func TestServeHTTP_Stateless_GETMethodNotAllowed(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	addr, shutdown := startStatelessServeHTTP(t, statelessTestConfig(mockGL.URL, false))
	defer shutdown()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("PRIVATE-TOKEN", testToken)
	resp, err := testHTTPClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET status = %d, want 405", resp.StatusCode)
	}
	if allow := resp.Header.Get("Allow"); allow != http.MethodPost {
		t.Errorf("Allow header = %q, want POST", allow)
	}
}

// TestServeHTTP_Stateless_GETAndDELETE_AreAnsweredWithoutACredential covers
// the half of the stateless contract the test above cannot see, since it
// sends a valid credential: GET and DELETE address no session on a stateless
// deployment, so the gate lets them through unauthenticated and the answer is
// the transport's 405 whatever they carry. Gated, the same requests would be
// answered 401, telling a client to authenticate for a method that can never
// succeed.
func TestServeHTTP_Stateless_GETAndDELETE_AreAnsweredWithoutACredential(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	addr, shutdown := startStatelessServeHTTP(t, statelessTestConfig(mockGL.URL, false))
	defer shutdown()

	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), method, "http://"+addr+"/", nil)
			if err != nil {
				t.Fatalf("build request: %v", err)
			}
			resp, err := testHTTPClient.Do(req)
			if err != nil {
				t.Fatalf("request failed: %v", err)
			}
			body := readAndCloseBody(t, resp)
			if resp.StatusCode != http.StatusMethodNotAllowed {
				t.Errorf("%s without a credential: status = %d (%s), want 405", method, resp.StatusCode, body)
			}
			if challenge := resp.Header.Get("WWW-Authenticate"); challenge != "" {
				t.Errorf("%s without a credential carried a challenge %q; nothing here can be authorized", method, challenge)
			}
		})
	}
}

// TestServeHTTP_Stateless_JSONResponseContentType verifies that combining
// --stateless with --json-response yields plain application/json bodies with a
// parseable JSON-RPC result instead of an SSE stream.
func TestServeHTTP_Stateless_JSONResponseContentType(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	addr, shutdown := startStatelessServeHTTP(t, statelessTestConfig(mockGL.URL, true))
	defer shutdown()

	resp := postStatelessJSONRPC(t, addr, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200 OK, got %d: %s", resp.StatusCode, string(body))
	}
	if ct := resp.Header.Get(hdrContentType); !strings.HasPrefix(ct, mimeJSON) {
		t.Errorf("Content-Type = %q, want %s", ct, mimeJSON)
	}
	var rpc struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpc); err != nil {
		t.Fatalf("decode JSON-RPC response: %v", err)
	}
	names := make([]string, 0, len(rpc.Result.Tools))
	for _, tool := range rpc.Result.Tools {
		names = append(names, tool.Name)
	}
	if len(names) == 0 || !slices.Contains(names, "gitlab_find_action") {
		t.Errorf("tools/list names = %v, want gitlab_find_action present", names)
	}
}

// TestServeHTTP_Stateless_ToolCallSucceeds verifies an end-to-end tools/call
// in stateless JSON mode: gitlab_find_action resolves catalog matches without
// any session, proving the pooled server executes tools per request.
func TestServeHTTP_Stateless_ToolCallSucceeds(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	addr, shutdown := startStatelessServeHTTP(t, statelessTestConfig(mockGL.URL, true))
	defer shutdown()

	resp := postStatelessJSONRPC(t, addr,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"gitlab_find_action","arguments":{"query":"list projects"}}}`)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200 OK, got %d: %s", resp.StatusCode, string(body))
	}
	if got := resp.Header.Get(hdrMCPSessionID); got != "" {
		t.Errorf("stateless response must not set %s, got %q", hdrMCPSessionID, got)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "gitlab_execute_action") && !strings.Contains(string(body), "project") {
		t.Errorf("tools/call gitlab_find_action body has no catalog matches: %s", string(body))
	}
}

// TestServeHTTP_ToolsList_ExecuteActionCarriesXMCPHeader verifies that the
// SEP-2243 x-mcp-header annotation on gitlab_execute_action survives the full
// registration and serialization path: it must be visible in the raw tools/list
// payload, because that is where MCP-aware gateways read routing annotations.
func TestServeHTTP_ToolsList_ExecuteActionCarriesXMCPHeader(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	addr, shutdown := startStatelessServeHTTP(t, statelessTestConfig(mockGL.URL, true))
	defer shutdown()

	resp := postStatelessJSONRPC(t, addr, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200 OK, got %d: %s", resp.StatusCode, string(body))
	}
	var rpc struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				InputSchema struct {
					Properties map[string]struct {
						XMCPHeader string `json:"x-mcp-header"`
					} `json:"properties"`
				} `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpc); err != nil {
		t.Fatalf("decode JSON-RPC response: %v", err)
	}
	for _, tool := range rpc.Result.Tools {
		if tool.Name != "gitlab_execute_action" {
			continue
		}
		// The suffix, not the full header name: the SDK prepends
		// "Mcp-Param-" to this value, so the wire header a client sends is
		// Mcp-Param-Action. Asserting the full name here is what let
		// "Mcp-Param-Mcp-Param-Action" ship.
		if got := tool.InputSchema.Properties["action"].XMCPHeader; got != "Action" {
			t.Fatalf("gitlab_execute_action action x-mcp-header = %q, want Action", got)
		}
		return
	}
	t.Fatal("gitlab_execute_action not present in tools/list")
}

// TestValidateHTTPRuntimeConfig_NegativeBodyLimit_Rejected verifies the CLI
// refuses negative --max-request-body-bytes: the SDK would interpret it as
// "no limit", which must be unreachable from configuration.
func TestValidateHTTPRuntimeConfig_NegativeBodyLimit_Rejected(t *testing.T) {
	cfg := &config.Config{
		MaxRequestBodyBytes: -1,
		// Valid, so the refusal is the body limit's and not one of theirs.
		MaxHTTPClients: config.DefaultMaxHTTPClients,
		OAuthCacheTTL:  config.DefaultOAuthCacheTTL,
	}
	err := validateHTTPRuntimeConfig(cfg)
	if err == nil {
		t.Fatal("expected error for negative --max-request-body-bytes")
	}
	if !strings.Contains(err.Error(), "--max-request-body-bytes") {
		t.Errorf("error = %q, want it to name --max-request-body-bytes", err)
	}
}

// TestValidateHTTPAuthConfig_OAuthPublicURL verifies the flag path enforces
// the RFC 9728 constraints on --public-url: without it (or with an invalid
// value) an oauth server would advertise a broken protected-resource
// identifier, so startup must refuse instead.
func TestValidateHTTPAuthConfig_OAuthPublicURL(t *testing.T) {
	tests := []struct {
		name      string
		publicURL string
		wantErr   bool
	}{
		{"missing", "", true},
		{"relative", "gitlab", true},
		{"trailing slash", "https://mcp.example.com/gitlab/", true},
		{"http non-loopback", "http://mcp.example.com", true},
		{"valid https path", "https://mcp.example.com/gitlab", false},
		{"valid http loopback", "http://localhost:8080", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.Config{
				AuthMode:      "oauth",
				GitLabURL:     "https://gitlab.example.com",
				PublicURL:     tt.publicURL,
				OAuthCacheTTL: config.DefaultOAuthCacheTTL,
			}
			err := validateHTTPAuthConfig(cfg)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateHTTPAuthConfig(public-url=%q) error = %v, wantErr %v", tt.publicURL, err, tt.wantErr)
			}
		})
	}
}

// TestValidateHTTPAuthConfig_PublicURLPath_IsTakenWhenTheRoutesMount verifies
// that a --public-url whose path the mux would panic over is refused by name
// and without its path, which the panic quotes, and that the server does serve
// under every path that is taken, so that the routes tried are the ones
// mounted. Two wildcards overlap the metadata document, which only oauth mode
// serves.
func TestValidateHTTPAuthConfig_PublicURLPath_IsTakenWhenTheRoutesMount(t *testing.T) {
	const key = "FAKEfake0001"
	instance := newMockGitLabServer(t)

	for _, tt := range []struct {
		name, path    string
		legacy, oauth bool
	}{
		{"a path", "/gitlab", true, true},
		{"the endpoint itself", "/mcp", true, true},
		{"a path below the endpoint", "/mcp/gitlab", true, true},
		{"an at sign", "/@org/mcp", true, true},
		{"a wildcard", "/{" + key + "}", true, true},
		{"two wildcards", "/{a}/{" + key + "}", true, false},
		{"a wildcard that takes the rest", "/{" + key + "...}", false, false},
		{"a brace that does not pair", "/{" + key, false, false},
		{"an encoded space", "/" + key + "%20b", false, false},
		{"an empty segment", "/" + key + "//b", false, false},
		{"a path that goes up", "/../" + key, false, false},
		{"the health of the process", "/health", true, true},
	} {
		for mode, taken := range map[string]bool{"legacy": tt.legacy, config.AuthModeOAuth: tt.oauth} {
			t.Run(tt.name+"/"+mode, func(t *testing.T) {
				cfg := statelessTestConfig(instance.URL, false)
				cfg.AuthMode = mode
				cfg.PublicURL = "https://mcp.example.com" + tt.path
				cfg.OAuthCacheTTL = config.DefaultOAuthCacheTTL

				err := validateHTTPAuthConfig(cfg)
				if !taken {
					if err == nil || !strings.HasPrefix(err.Error(), "--public-url has a path that cannot be served") || strings.Contains(err.Error(), key) {
						t.Errorf("validateHTTPAuthConfig() = %v, want a refusal that names the flag and leaves the path out", err)
					}
					return
				}
				if err != nil {
					t.Fatalf("validateHTTPAuthConfig() = %v, want nil", err)
				}
				_, shutdown := startStatelessServeHTTP(t, cfg)
				shutdown()
			})
		}
	}
}

// TestValidateHTTPAuthConfig_ANonPositiveOAuthCacheTTL_IsRefused pins the zero
// issue 958 keeps refused for --oauth-cache-ttl, the flag now refusing at
// startup what its variable refuses (D7 of the 2026-09 documentation audit,
// issue 529). It used to pass a zero or a negative TTL through, and the point
// of use then replaced it with the default and a warning, so a deployment
// started at 15 minutes that no page described. A zero TTL means nothing an
// operator could want: the verifier stamps it into every token's expiration,
// so each token would expire the moment it is verified.
//
// Legacy mode is refused too. It verifies no OAuth token, but the HTTP
// overlay refuses GITLAB_MCP_OAUTH_CACHE_TTL=0 whatever the mode, so a flag
// that let the same zero through there would read it apart from its variable,
// the shape of F-34. The range is checked only where the TTL is used, which
// the last case holds: a legacy deployment is not refused a TTL below it.
func TestValidateHTTPAuthConfig_ANonPositiveOAuthCacheTTL_IsRefused(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"oauth", "legacy"} {
		for _, ttl := range []time.Duration{0, -5 * time.Minute} {
			t.Run(mode+"/"+ttl.String(), func(t *testing.T) {
				t.Parallel()
				cfg := &config.Config{
					AuthMode:      mode,
					GitLabURL:     "https://gitlab.example.com",
					PublicURL:     "https://mcp.example.com",
					OAuthCacheTTL: ttl,
				}
				err := validateHTTPAuthConfig(cfg)
				if err == nil || !strings.Contains(err.Error(), "--oauth-cache-ttl must be positive") {
					t.Errorf("validateHTTPAuthConfig(%s, oauth-cache-ttl=%v) error = %v, want the refusal of a TTL that is not positive", mode, ttl, err)
				}
			})
		}
	}
	t.Run("legacy/below the minimum", func(t *testing.T) {
		t.Parallel()
		cfg := &config.Config{AuthMode: "legacy", OAuthCacheTTL: config.MinOAuthCacheTTL - time.Second}
		if err := validateHTTPAuthConfig(cfg); err != nil {
			t.Errorf("validateHTTPAuthConfig(legacy, oauth-cache-ttl=%v) error = %v, want nil", cfg.OAuthCacheTTL, err)
		}
	})
}

// TestServeHTTP_Stateless_BodyLimitReturns413 verifies that
// --max-request-body-bytes is enforced by the streamable HTTP transport: a
// JSON-RPC POST larger than the configured limit is rejected with 413 instead
// of being parsed.
func TestServeHTTP_Stateless_BodyLimitReturns413(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	cfg := statelessTestConfig(mockGL.URL, true)
	cfg.MaxRequestBodyBytes = 512
	addr, shutdown := startStatelessServeHTTP(t, cfg)
	defer shutdown()

	oversized := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"gitlab_find_action","arguments":{"query":"` +
		strings.Repeat("x", 1024) + `"}}}`
	resp := postStatelessJSONRPC(t, addr, oversized)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		body, _ := io.ReadAll(resp.Body)
		t.Errorf("status = %d, want 413: %s", resp.StatusCode, string(body))
	}
}

// TestServeHTTP_CacheHints_ToolsListPrivate verifies that the SEP-2549 cache
// hints applied by the receiving middleware survive the full server-creation
// and serialization path: a stateless tools/list response carries
// cacheScope=private and the 5-minute list TTL.
func TestServeHTTP_CacheHints_ToolsListPrivate(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	scope, ttlMs := toolsListCacheHint(t, statelessTestConfig(mockGL.URL, true))

	if scope != "private" {
		t.Errorf("cacheScope = %q, want private", scope)
	}
	if ttlMs != 300000 {
		t.Errorf("ttlMs = %d, want 300000", ttlMs)
	}
}

// TestServeHTTP_StartsThePoolsRevalidationAndIdleEviction covers the three
// loops serveHTTPOn starts on the credential pool. Revalidation is what drops
// a pooled credential GitLab has since revoked, so it is held by what it
// does: with a short interval, the credential that was admitted is asked
// about again. Idle eviction sweeps no faster than once a minute, and the
// re-detection of a provisional tier first asks a minute after a build (issue
// 1782), so both are held by the line the pool writes when the loop starts;
// the re-detection's runs with no --tier, which is what this configuration is.
func TestServeHTTP_StartsThePoolsRevalidationAndIdleEviction(t *testing.T) {
	logged := captureLogMessages(t)
	var probes atomic.Int64
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/version":
			testutil.RespondJSON(w, http.StatusOK, `{"version":"17.0.0","revision":"abc"}`)
		case "/api/v4/user":
			probes.Add(1)
			testutil.RespondJSON(w, http.StatusOK, `{"id":42,"username":"testuser"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gitlab.Close)
	cfg := statelessTestConfig(gitlab.URL, true)
	cfg.RevalidateInterval = 50 * time.Millisecond
	cfg.PoolIdleTimeout = time.Hour
	addr, shutdown := startStatelessServeHTTP(t, cfg)
	defer shutdown()

	resp := postStatelessJSONRPC(t, addr, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tools/list status = %d, want 200 for an admitted credential", resp.StatusCode)
	}
	admitted := probes.Load()
	for deadline := time.Now().Add(5 * time.Second); probes.Load() <= admitted; {
		if time.Now().After(deadline) {
			t.Fatalf("the pooled credential was asked about %d times at admission and never again", admitted)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !logged("server pool: starting idle eviction") {
		t.Error("the pool's idle eviction was never started")
	}
	if !logged("server pool: starting tier re-detection") {
		t.Error("the pool's re-detection of provisional tiers was never started")
	}
}

// TestServeHTTP_HealthCarriesTheDeploymentsConfigDigest covers what /health
// reports about the configuration: the digest of this deployment's settings,
// which is how the instances behind one balancer are compared with each other.
func TestServeHTTP_HealthCarriesTheDeploymentsConfigDigest(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	cfg := statelessTestConfig(mockGL.URL, true)
	addr, shutdown := startStatelessServeHTTP(t, cfg)
	defer shutdown()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/health", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := testHTTPClient.Do(req)
	if err != nil {
		t.Fatalf("GET /health: %v", err)
	}
	defer resp.Body.Close()
	var body struct {
		ConfigDigest string `json:"config_digest"`
	}
	if decodeErr := json.NewDecoder(resp.Body).Decode(&body); decodeErr != nil {
		t.Fatalf("decode /health: %v", decodeErr)
	}
	if want := configDigest(cfg); want == "" || body.ConfigDigest != want {
		t.Errorf("config_digest = %q, want this deployment's %q", body.ConfigDigest, want)
	}
}

// TestServeHTTP_AnswersTheHostItsPublicURLNames covers the host guard
// serveHTTPOn installs: a Host the deployment advertised through --public-url
// is answered, and a name nobody declared is refused. The listen address and
// the public URL reach the guard side by side, and only the URL names this
// host.
func TestServeHTTP_AnswersTheHostItsPublicURLNames(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	cfg := statelessTestConfig(mockGL.URL, true)
	cfg.PublicURL = "https://mcp.example.test"
	addr, shutdown := startStatelessServeHTTP(t, cfg)
	defer shutdown()

	for _, tc := range []struct {
		host string
		want int
	}{
		{host: "mcp.example.test", want: http.StatusOK},
		{host: "elsewhere.example.test", want: http.StatusForbidden},
	} {
		t.Run(tc.host, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/health", nil)
			if err != nil {
				t.Fatalf("build request: %v", err)
			}
			req.Host = tc.host
			resp, err := testHTTPClient.Do(req)
			if err != nil {
				t.Fatalf("GET /health: %v", err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Errorf("Host %q answered %d, want %d", tc.host, resp.StatusCode, tc.want)
			}
		})
	}
}

// TestServeHTTP_DrainDelay_AnswersDrainingBeforeTheListenerCloses covers the
// delay serveHTTPOn hands the drain once shutdown is asked for: /health
// answers 503 draining for that long, which is what lets a balancer take the
// instance out before the close rather than one failed request later.
func TestServeHTTP_DrainDelay_AnswersDrainingBeforeTheListenerCloses(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	cfg := statelessTestConfig(mockGL.URL, true)
	cfg.DrainDelay = 3 * time.Second

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()
	errCh := serveHTTPInBackground(t, ctx, cfg, listener)
	waitForHTTPServerReady(t, addr, errCh)

	cancel()
	draining := false
	for deadline := time.Now().Add(2 * time.Second); !draining && time.Now().Before(deadline); {
		req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/health", nil)
		if reqErr != nil {
			t.Fatalf("build request: %v", reqErr)
		}
		if resp, doErr := testHTTPClient.Do(req); doErr == nil {
			draining = resp.StatusCode == http.StatusServiceUnavailable
			_ = resp.Body.Close()
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !draining {
		t.Error("/health never answered 503 draining inside the configured delay")
	}
	select {
	case serveErr := <-errCh:
		if serveErr != nil {
			t.Errorf("serveHTTPOn() = %v, want a clean stop after the drain", serveErr)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("serveHTTPOn did not stop after the drain")
	}
}

// TestServeHTTP_Stateful_AnUnsupportedVersionIsToldTheSessionRevisions covers
// which list a refused protocol version is answered with on a stateful
// deployment. The endpoint is built from the deployment's own statelessness,
// and a stateful one must not offer the revision it cannot serve, since the
// list exists to say what to retry with.
func TestServeHTTP_Stateful_AnUnsupportedVersionIsToldTheSessionRevisions(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	cfg := statelessTestConfig(mockGL.URL, true)
	cfg.Stateless = false
	addr, shutdown := startStatelessServeHTTP(t, cfg)
	defer shutdown()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr,
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	req.Header.Set("MCP-Protocol-Version", "1999-01-01")
	resp, err := testHTTPClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	var refusal unsupportedVersionError
	if decodeErr := json.NewDecoder(resp.Body).Decode(&refusal); decodeErr != nil {
		t.Fatalf("decode refusal: %v", decodeErr)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", resp.StatusCode)
	}
	if want := supportedProtocolVersionsFor(false); !slices.Equal(refusal.Error.Data.Supported, want) {
		t.Errorf("supported = %v, want the stateful list %v", refusal.Error.Data.Supported, want)
	}
}

// TestServeHTTP_RefusesABodyNestedPastTheInboundDepth covers the depth ceiling
// serveHTTPOn puts on every request body. The SDK decodes params._meta for
// every method before any receiving middleware runs, with no depth guard of
// its own, so a bare ping carrying a deeply nested _meta is refused here or
// nowhere; the ceiling sits above the tool argument bound, which is the one a
// legitimate call should meet first.
func TestServeHTTP_RefusesABodyNestedPastTheInboundDepth(t *testing.T) {
	if maxInboundJSONDepth <= toolutil.DefaultMaxArgumentDepth {
		t.Fatalf("maxInboundJSONDepth = %d, want it above the argument bound %d", maxInboundJSONDepth, toolutil.DefaultMaxArgumentDepth)
	}
	mockGL := newMockGitLabServer(t)
	addr, shutdown := startStatelessServeHTTP(t, statelessTestConfig(mockGL.URL, true))
	defer shutdown()

	nesting := maxInboundJSONDepth + 10
	body := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"_meta":{"deep":` +
		strings.Repeat("[", nesting) + strings.Repeat("]", nesting) + `}}}`
	resp := postStatelessJSONRPC(t, addr, body)
	respBody := readAndCloseBody(t, resp)

	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 for a body nested %d deep", resp.StatusCode, nesting)
	}
	if want := fmt.Sprintf("deeper than %d levels", maxInboundJSONDepth); !strings.Contains(respBody, want) {
		t.Errorf("body = %q, want the refusal to name the ceiling (%q)", respBody, want)
	}
}

// TestServeHTTP_CacheHints_APinnedTier_KeepsTheToolListForAnHour is the other
// side of the same hint: a tier the operator pinned cannot change while the
// server runs once the instance said its build, so the tool catalog earns the
// hour the compiled-in catalogs get, where a detected one is held to five
// minutes by the test above. While the build is unread the catalog may still
// move, a pinned tier's too, and it is held to those five minutes.
func TestServeHTTP_CacheHints_APinnedTier_KeepsTheToolListForAnHour(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		want    float64
	}{
		{name: "the build read", version: `{"version":"19.7.0-ee","enterprise":true}`, want: 3600000},
		{name: "the build unread", version: `{"version":"16.0.0"}`, want: 300000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockGL := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v4/version" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set(hdrContentType, mimeJSON)
				_, _ = w.Write([]byte(tc.version))
			}))
			t.Cleanup(mockGL.Close)
			cfg := statelessTestConfig(mockGL.URL, true)
			cfg.Tier, cfg.TierExplicit = edition.Free, true
			scope, ttlMs := toolsListCacheHint(t, cfg)

			if scope != "private" {
				t.Errorf("cacheScope = %q, want private", scope)
			}
			if float64(ttlMs) != tc.want {
				t.Errorf("ttlMs = %v, want %v", ttlMs, tc.want)
			}
		})
	}
}

// toolsListCacheHint serves cfg over stateless HTTP and returns the cache
// scope and lifetime its tools/list response carries.
func toolsListCacheHint(t *testing.T, cfg *config.Config) (scope string, ttlMs int) {
	t.Helper()
	addr, shutdown := startStatelessServeHTTP(t, cfg)
	defer shutdown()

	resp := postStatelessJSONRPC(t, addr, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200 OK, got %d: %s", resp.StatusCode, string(body))
	}
	var rpc struct {
		Result struct {
			TTLMs      int    `json:"ttlMs"`
			CacheScope string `json:"cacheScope"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpc); err != nil {
		t.Fatalf("decode JSON-RPC response: %v", err)
	}
	return rpc.Result.CacheScope, rpc.Result.TTLMs
}

// TestServeHTTP_StatefulOptOut_SessionHeaderPresent verifies that stateful
// mode (--stateless=false) still issues Mcp-Session-Id, so the legacy
// session-based transport remains fully functional as an opt-out.
func TestServeHTTP_StatefulOptOut_SessionHeaderPresent(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	cfg := statelessTestConfig(mockGL.URL, false)
	cfg.Stateless = false
	addr, shutdown := startStatelessServeHTTP(t, cfg)
	defer shutdown()

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`
	resp := postStatelessJSONRPC(t, addr, body)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		payload, _ := io.ReadAll(resp.Body)
		t.Fatalf("initialize status = %d: %s", resp.StatusCode, payload)
	}
	sessionID := resp.Header.Get(hdrMCPSessionID)
	if sessionID == "" {
		t.Fatal("stateful opt-out must set Mcp-Session-Id, got empty")
	}
	closeMCPSession(t, "http://"+addr, sessionID)
}

// TestServeHTTP_Stateful_TheSessionAnswersTheCredentialThatOpenedIt covers the
// request after initialize, which is the whole of a stateful session's use.
// The gate refuses a session ID whose owner it cannot name, so the server has
// to record the owner as the session is opened; a server that did not would
// issue a session ID and then answer 404 to every request carrying it.
func TestServeHTTP_Stateful_TheSessionAnswersTheCredentialThatOpenedIt(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	cfg := statelessTestConfig(mockGL.URL, false)
	cfg.Stateless = false
	addr, shutdown := startStatelessServeHTTP(t, cfg)
	defer shutdown()

	initResp := postStatelessJSONRPC(t, addr, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`)
	_ = readAndCloseBody(t, initResp)
	sessionID := initResp.Header.Get(hdrMCPSessionID)
	if initResp.StatusCode != http.StatusOK || sessionID == "" {
		t.Fatalf("initialize status = %d, session = %q, want 200 and a session ID", initResp.StatusCode, sessionID)
	}
	defer closeMCPSession(t, "http://"+addr, sessionID)

	inSession := func(body string) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr, strings.NewReader(body))
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		req.Header.Set(hdrContentType, mimeJSON)
		req.Header.Set("Accept", mimeJSONSSE)
		req.Header.Set("PRIVATE-TOKEN", testToken)
		req.Header.Set(hdrMCPSessionID, sessionID)
		req.Header.Set("MCP-Protocol-Version", "2025-11-25")
		resp, err := testHTTPClient.Do(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		return resp
	}
	initializedResp := inSession(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	_, _ = io.Copy(io.Discard, initializedResp.Body)
	_ = initializedResp.Body.Close()

	resp := inSession(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	body := readAndCloseBody(t, resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "gitlab_find_action") {
		t.Errorf("tools/list in the session: status = %d, body = %q, want 200 and the catalog", resp.StatusCode, body)
	}
}

// headerRoundTripper injects a static header set into every outgoing request.
type headerRoundTripper struct {
	base   http.RoundTripper
	header http.Header
}

func (h headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	for key, values := range h.header {
		for _, value := range values {
			clone.Header.Set(key, value)
		}
	}
	return h.base.RoundTrip(clone)
}

// TestServeHTTP_Stateless_SDKClientInterop verifies that a real MCP go-sdk
// client completes the full handshake and tool calls against a stateless
// server: Connect (initialize), ListTools, and CallTool all succeed even
// though the server never issues an Mcp-Session-Id. This guards real-client
// interop beyond the raw JSON-RPC POSTs used by the other stateless tests.
func TestServeHTTP_Stateless_SDKClientInterop(t *testing.T) {
	mockGL := newMockGitLabServer(t)
	addr, shutdown := startStatelessServeHTTP(t, statelessTestConfig(mockGL.URL, false))
	defer shutdown()

	transport := &mcp.StreamableClientTransport{
		Endpoint: "http://" + addr,
		HTTPClient: &http.Client{
			Timeout:   10 * time.Second,
			Transport: headerRoundTripper{base: http.DefaultTransport, header: http.Header{"Private-Token": {testToken}}},
		},
		// Stateless servers reject GET (405), so the optional standalone SSE
		// stream for server-initiated messages must stay off.
		DisableStandaloneSSE: true,
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "stateless-interop-test", Version: "0.0.1"}, nil)
	session, err := client.Connect(t.Context(), transport, nil)
	if err != nil {
		t.Fatalf("SDK client Connect over stateless HTTP: %v", err)
	}
	// Close sends DELETE, which stateless servers answer with 405; the error
	// is irrelevant to this test.
	defer func() { _ = session.Close() }()

	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	names := make([]string, 0, len(tools.Tools))
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	if !slices.Contains(names, "gitlab_find_action") {
		t.Fatalf("ListTools = %v, want gitlab_find_action", names)
	}

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "gitlab_find_action",
		Arguments: map[string]any{"query": "list projects"},
	})
	if err != nil {
		t.Fatalf("CallTool gitlab_find_action: %v", err)
	}
	if result.IsError {
		t.Fatalf("CallTool returned IsError: %+v", result.Content)
	}
}

// modeTestSession opens an in-memory MCP session against a server built with
// cfg, so mode tests exercise the real dispatch path instead of inspecting
// registration metadata.
func modeTestSession(t *testing.T, cfg *config.ServerConfig) *mcp.ClientSession {
	t.Helper()
	server := mustCreateServer(t, newMockGitLabClient(t), cfg)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatalf("connect mode test server: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "mode-test-client", Version: "0.0.1"}, nil)
	session, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatalf("connect mode test client: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// callModeTool calls one tool on session and returns its concatenated text
// content, failing the test only on transport errors: a blocked or rejected
// call is a result to assert on, not a failure.
func callModeTool(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%s): %v", name, err)
	}
	var text strings.Builder
	for _, content := range result.Content {
		if textContent, ok := content.(*mcp.TextContent); ok {
			text.WriteString(textContent.Text)
		}
	}
	return text.String()
}

// safeModeBlocked reports whether text is a safe-mode preview naming action.
func safeModeBlocked(t *testing.T, text, action string) bool {
	t.Helper()
	preview, isPreview := toolutil.ParseSafeModePreview(text)
	return isPreview && preview.Tool == action
}

// TestCreateServer_SafeMode_DynamicSurfacePreviewsWritesAndRunsReads verifies
// that safe mode on the dynamic surface intercepts per action: a mutating
// action returns a preview naming that action, while a read-only action
// executes and reaches GitLab (the mock answers 404, which only a real call
// can produce). Regression test for safe mode blocking every dynamic read
// because gitlab_execute_action itself is not read-only.
func TestCreateServer_SafeMode_DynamicSurfacePreviewsWritesAndRunsReads(t *testing.T) {
	session := modeTestSession(t, &config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic, SafeMode: true})

	write := callModeTool(t, session, "gitlab_execute_action", map[string]any{
		"action": "issue.create",
		"params": map[string]any{"project_id": "1", "title": "safe mode issue"},
	})
	if !safeModeBlocked(t, write, "issue.create") {
		t.Errorf("mutating dynamic action was not previewed as issue.create: %s", write)
	}

	read := callModeTool(t, session, "gitlab_execute_action", map[string]any{
		"action": "project.list",
		"params": map[string]any{},
	})
	if safeModeBlocked(t, read, "project.list") {
		t.Errorf("read-only dynamic action was blocked by safe mode: %s", read)
	}
	if !strings.Contains(read, "projectList") {
		t.Errorf("read-only dynamic action did not reach the GitLab client: %s", read)
	}
}

// TestCreateServer_SafeMode_MetaSurfacePreviewsWritesAndRunsReads verifies the
// same per-action interception through a meta-tool dispatcher, whose single
// tool covers both reads and writes of one domain.
func TestCreateServer_SafeMode_MetaSurfacePreviewsWritesAndRunsReads(t *testing.T) {
	session := modeTestSession(t, &config.ServerConfig{ToolSurface: config.ToolSurfaceMeta, SafeMode: true})

	write := callModeTool(t, session, "gitlab_issue", map[string]any{
		"action": "create",
		"params": map[string]any{"project_id": "1", "title": "safe mode issue"},
	})
	if !safeModeBlocked(t, write, "issue.create") {
		t.Errorf("mutating meta action was not previewed as issue.create: %s", write)
	}

	read := callModeTool(t, session, "gitlab_issue", map[string]any{
		"action": "list",
		"params": map[string]any{"project_id": "1"},
	})
	if safeModeBlocked(t, read, "issue.list") {
		t.Errorf("read-only meta action was blocked by safe mode: %s", read)
	}
	if !strings.Contains(read, "issueList") {
		t.Errorf("read-only meta action did not reach the GitLab client: %s", read)
	}
}

// TestCreateServer_SafeMode_IndividualSurfaceStillWrapsTools verifies that the
// individual surface keeps its tool-level interception: one tool is one action
// there, so wrapping is already action-granular.
func TestCreateServer_SafeMode_IndividualSurfaceStillWrapsTools(t *testing.T) {
	session := modeTestSession(t, &config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual, SafeMode: true})

	write := callModeTool(t, session, "gitlab_issue_create", map[string]any{
		"project_id": "1",
		"title":      "safe mode issue",
	})
	if !safeModeBlocked(t, write, "gitlab_issue_create") {
		t.Errorf("mutating individual tool was not previewed: %s", write)
	}

	read := callModeTool(t, session, "gitlab_issue_list", map[string]any{"project_id": "1"})
	if !strings.Contains(read, "issueList") {
		t.Errorf("read-only individual tool did not reach the GitLab client: %s", read)
	}
}

// TestCreateServer_SafeMode_MetaSurfaceStillWrapsStandaloneTools verifies that
// tools registered outside the action catalog — the gitlab_interactive_*
// utilities on the meta surface — are still intercepted. Exempting the
// catalog-backed dispatchers from tool-level wrapping must not exempt anything
// else, or safe mode would let those utilities mutate GitLab for real.
func TestCreateServer_SafeMode_MetaSurfaceStillWrapsStandaloneTools(t *testing.T) {
	session := modeTestSession(t, &config.ServerConfig{ToolSurface: config.ToolSurfaceMeta, SafeMode: true})

	text := callModeTool(t, session, "gitlab_interactive_project_create", map[string]any{})
	if !safeModeBlocked(t, text, "gitlab_interactive_project_create") {
		t.Errorf("standalone interactive tool was not intercepted by safe mode: %s", text)
	}
}

// TestCreateServer_SafeMode_PreviewCarriesCallArguments verifies the preview
// echoes the would-be arguments, which is what makes it reviewable, and that
// destructive actions are previewed without demanding confirmation first
// (nothing executes, so there is nothing to confirm).
func TestCreateServer_SafeMode_PreviewCarriesCallArguments(t *testing.T) {
	session := modeTestSession(t, &config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic, SafeMode: true})

	text := callModeTool(t, session, "gitlab_execute_action", map[string]any{
		"action": "project.delete",
		"params": map[string]any{"project_id": "42"},
	})
	preview, isPreview := toolutil.ParseSafeModePreview(text)
	if !isPreview {
		t.Fatalf("destructive action did not return a preview: %s", text)
	}
	if preview.Tool != "project.delete" {
		t.Errorf("preview tool = %q, want project.delete", preview.Tool)
	}
	if !strings.Contains(string(preview.Params), `"project_id":"42"`) {
		t.Errorf("preview params = %s, want the submitted arguments", preview.Params)
	}
	if preview.Hint == "" {
		t.Error("preview hint is empty; operators need to know how to disable safe mode")
	}
}

// TestCreateServer_ReadOnly_DynamicSurfaceRunsReadsAndRejectsWrites verifies
// that read-only mode on the dynamic surface keeps read actions executable
// through gitlab_execute_action while mutating action IDs are not routable at
// all. Regression test for read-only leaving only gitlab_find_action.
func TestCreateServer_ReadOnly_DynamicSurfaceRunsReadsAndRejectsWrites(t *testing.T) {
	session := modeTestSession(t, &config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic, ReadOnly: true})

	read := callModeTool(t, session, "gitlab_execute_action", map[string]any{
		"action": "project.list",
		"params": map[string]any{},
	})
	if !strings.Contains(read, "projectList") {
		t.Errorf("read-only dynamic surface could not run a read action: %s", read)
	}

	write := callModeTool(t, session, "gitlab_execute_action", map[string]any{
		"action": "issue.create",
		"params": map[string]any{"project_id": "1", "title": "should not exist"},
	})
	// Withheld, not unknown: the surface names the action and the decision
	// that removed it, so a caller is not told the capability is missing.
	if !strings.Contains(write, "exists but is not available") {
		t.Errorf("mutating action was routable in read-only mode: %s", write)
	}
}

// TestCreateServer_FreeTier_DynamicSurfaceNamesTheTierAPremiumActionNeeds
// verifies what issue 956 changed on the default surface: at a Free tier, a
// call for a Premium action used to be answered "unknown action" with near-miss
// suggestions, since the tier filter runs before the catalog is built and so
// never reached the withheld bookkeeping. Through the registration cmd/server
// performs it now names the tier the action needs, says whether the session's
// tier was pinned or detected, and asks the operator. An action the operator
// excluded by name is still never named back, whatever tier it needs (AUT-004).
func TestCreateServer_FreeTier_DynamicSurfaceNamesTheTierAPremiumActionNeeds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pinned bool
		want   string
	}{
		{name: "pinned", pinned: true, want: "this deployment is configured for GitLab Free"},
		{name: "detected", want: "this instance's tier was detected as GitLab Free"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := modeTestSession(t, &config.ServerConfig{
				ToolSurface: config.ToolSurfaceDynamic, Tier: edition.Free, TierExplicit: tc.pinned,
			})
			text := callModeTool(t, session, "gitlab_execute_action", map[string]any{
				"action": "merge_train.list_project",
				"params": map[string]any{"project_id": "1"},
			})
			for _, want := range []string{"exists but is not available", "it needs GitLab Premium or Ultimate", tc.want, "ask the operator"} {
				if !strings.Contains(text, want) {
					t.Errorf("execute merge_train.list_project at Free = %q, want it to contain %q", text, want)
				}
			}
			if strings.Contains(text, "unknown action") {
				t.Errorf("execute merge_train.list_project at Free = %q, must not call the action unknown", text)
			}
		})
	}
	t.Run("excluded by the operator", func(t *testing.T) {
		session := modeTestSession(t, &config.ServerConfig{
			ToolSurface: config.ToolSurfaceDynamic, Tier: edition.Free, ExcludeTools: []string{"gitlab_merge_train"},
		})
		text := callModeTool(t, session, "gitlab_execute_action", map[string]any{
			"action": "merge_train.list_project",
			"params": map[string]any{"project_id": "1"},
		})
		if strings.Contains(text, "exists but is not available") || strings.Contains(text, "needs GitLab") {
			t.Errorf("execute an excluded Premium action at Free = %q, must not name it back", text)
		}
	})
}

// TestCreateServer_TierRefusal_NamesTheSessionItWasBuiltFor holds the
// arguments cmd/server hands the tier's answer beyond the Free self-managed
// session the test above runs: the tier the session was built for, which a
// detected Premium session has to name when an Ultimate action is asked for,
// and the configuration the bookkeeping is recorded from, which a read-only
// Free deployment has to show by naming its read-only mode beside the tier a
// Premium write needs, so the model is not sent to pin a tier that would only
// uncover the next refusal.
func TestCreateServer_TierRefusal_NamesTheSessionItWasBuiltFor(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cfg    *config.ServerConfig
		action string
		want   []string
	}{
		{
			name:   "an Ultimate action on a detected Premium tier",
			cfg:    &config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic, Tier: edition.Premium},
			action: "attestation.list",
			want:   []string{"it needs GitLab Ultimate", "this instance's tier was detected as GitLab Premium"},
		},
		{
			name:   "a Premium write on a read-only Free deployment",
			cfg:    &config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic, Tier: edition.Free, ReadOnly: true},
			action: "merge_train.add",
			want: []string{
				"it needs GitLab Premium or Ultimate", "this instance's tier was detected as GitLab Free",
				"This deployment is also read-only, which withholds the action at any tier",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := callModeTool(t, modeTestSession(t, tc.cfg), "gitlab_execute_action", map[string]any{
				"action": tc.action,
				"params": map[string]any{"project_id": "1"},
			})
			for _, want := range tc.want {
				if !strings.Contains(text, want) {
					t.Errorf("execute %s = %q, want it to contain %q", tc.action, text, want)
				}
			}
		})
	}
}

// TestCreateServer_ReadOnly_MetaSurfaceKeepsMixedDomainReads verifies that a
// domain mixing reads and writes survives read-only mode with its read actions
// intact, instead of being dropped whole because the domain is not read-only.
func TestCreateServer_ReadOnly_MetaSurfaceKeepsMixedDomainReads(t *testing.T) {
	session := modeTestSession(t, &config.ServerConfig{ToolSurface: config.ToolSurfaceMeta, ReadOnly: true})

	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	var issueTool *mcp.Tool
	for _, tool := range listed.Tools {
		if tool.Name == "gitlab_issue" {
			issueTool = tool
		}
	}
	if issueTool == nil {
		t.Fatal("read-only meta surface dropped gitlab_issue: its read actions are unreachable")
	}
	if issueTool.Annotations == nil || !issueTool.Annotations.ReadOnlyHint {
		t.Error("surviving read-only group must advertise ReadOnlyHint")
	}

	read := callModeTool(t, session, "gitlab_issue", map[string]any{
		"action": "list",
		"params": map[string]any{"project_id": "1"},
	})
	if !strings.Contains(read, "issueList") {
		t.Errorf("read-only meta surface could not list issues: %s", read)
	}

	write := callModeTool(t, session, "gitlab_issue", map[string]any{
		"action": "create",
		"params": map[string]any{"project_id": "1", "title": "should not exist"},
	})
	if strings.Contains(write, "issueCreate") {
		t.Errorf("mutating meta action executed in read-only mode: %s", write)
	}
	// The action is not advertised in the tool's action enum, and the call is
	// answered with the operator's cause before schema validation, in the
	// dynamic surface's words (issue 1282). Older builds were refused by the
	// enum, which reads as a typo, and before that answered "unknown action"
	// from the dispatcher.
	const cause = `gitlab_issue: action "create" exists but is not available: this deployment is configured to withhold it`
	if !strings.HasPrefix(write, cause) {
		t.Errorf("mutating meta action was not answered with read-only mode as its cause: %s", write)
	}
}

// TestCreateServer_ReadOnly_IndividualSurfaceKeepsOnlyReadTools verifies the
// individual surface exposes read tools and no mutating ones.
func TestCreateServer_ReadOnly_IndividualSurfaceKeepsOnlyReadTools(t *testing.T) {
	server := mustCreateServer(t, newMockGitLabClient(t), &config.ServerConfig{ToolSurface: config.ToolSurfaceIndividual, ReadOnly: true})
	listed, err := listRegisteredTools(server, "individual-readonly")
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	var mutating []string
	readTools := 0
	for _, tool := range listed {
		if tool.Annotations != nil && tool.Annotations.ReadOnlyHint {
			readTools++
			continue
		}
		mutating = append(mutating, tool.Name)
	}
	if len(mutating) > 0 {
		t.Errorf("read-only individual surface exposes mutating tools: %v", mutating)
	}
	if readTools == 0 {
		t.Error("read-only individual surface exposes no read tools at all")
	}
}

// TestCreateServer_ReadOnly_TakesPrecedenceOverSafeMode verifies the documented
// precedence: with both modes enabled, read-only wins and mutating actions are
// absent rather than previewable.
func TestCreateServer_ReadOnly_TakesPrecedenceOverSafeMode(t *testing.T) {
	session := modeTestSession(t, &config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic, ReadOnly: true, SafeMode: true})

	write := callModeTool(t, session, "gitlab_execute_action", map[string]any{
		"action": "issue.create",
		"params": map[string]any{"project_id": "1", "title": "should not exist"},
	})
	if safeModeBlocked(t, write, "issue.create") {
		t.Errorf("read-only must remove mutating actions, not preview them: %s", write)
	}
	// Not "unknown action": the action is known, it was withheld. The old
	// wording came with read-only near misses, which reads as a capability the
	// server lacks rather than one this deployment turned off.
	if !strings.Contains(write, "exists but is not available") {
		t.Errorf("mutating action was routable with read-only + safe mode: %s", write)
	}
	if !strings.Contains(write, "Ask the operator") {
		t.Errorf("read-only imposed by the operator must name the operator as the remedy: %s", write)
	}

	read := callModeTool(t, session, "gitlab_execute_action", map[string]any{
		"action": "project.list",
		"params": map[string]any{},
	})
	if !strings.Contains(read, "projectList") {
		t.Errorf("reads must keep working with read-only + safe mode: %s", read)
	}
}

// TestValidateHTTPAuthConfig_OAuthRequiresHTTPSGitLabURL verifies oauth mode
// refuses a cleartext instance URL: bearer tokens are forwarded upstream on
// every call, so http would put a live credential on the wire (CWE-319).
// Loopback stays exempt for local development, matching --public-url.
func TestValidateHTTPAuthConfig_OAuthRequiresHTTPSGitLabURL(t *testing.T) {
	tests := []struct {
		name      string
		gitlabURL string
		wantErr   bool
	}{
		{"https accepted", "https://gitlab.com", false},
		{"https self-managed accepted", "https://gitlab.internal.example", false},
		{"http loopback accepted", "http://localhost:8929", false},
		{"http 127.0.0.1 accepted", "http://127.0.0.1:8929", false},
		{"http public host rejected", "http://gitlab.example.com", true},
		{"not a URL rejected", "gitlab.example.com", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.Config{
				AuthMode:      "oauth",
				GitLabURL:     tt.gitlabURL,
				PublicURL:     "https://mcp.example.com",
				OAuthCacheTTL: config.DefaultOAuthCacheTTL,
			}
			err := validateHTTPAuthConfig(cfg)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateHTTPAuthConfig(gitlab-url=%q) error = %v, wantErr %v", tt.gitlabURL, err, tt.wantErr)
			}
		})
	}
}

// TestCrossOriginProtectionMiddleware_TrustedOriginAndWildcard exercises the
// trusted-origins list end to end: a listed origin (including a bare IP for
// local deploys) passes a cross-site browser POST, an unlisted one is still
// rejected, and the "*" wildcard disables the protection for every origin.
func TestCrossOriginProtectionMiddleware_TrustedOriginAndWildcard(t *testing.T) {
	tests := []struct {
		name     string
		trusted  []string
		origin   string
		wantPass bool
	}{
		{"listed origin passes cross-site", []string{"https://ok.example"}, "https://ok.example", true},
		{"unlisted origin rejected", []string{"https://ok.example"}, "https://evil.example", false},
		{"IP origin passes for local deploy", []string{"http://192.168.1.50:8080"}, "http://192.168.1.50:8080", true},
		{"other IP rejected", []string{"http://192.168.1.50:8080"}, "http://192.168.1.99:8080", false},
		{"wildcard accepts any origin", []string{"*"}, "https://anything.example", true},
		{"empty list rejects cross-site", nil, "https://evil.example", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				called = true
				w.WriteHeader(http.StatusOK)
			})
			handler := crossOriginProtectionMiddleware(tt.trusted, inner)

			req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "http://mcp.example/mcp", strings.NewReader(`{}`))
			req.Header.Set(hdrContentType, mimeJSON)
			req.Header.Set("Origin", tt.origin)
			req.Header.Set("Sec-Fetch-Site", "cross-site")
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)

			if tt.wantPass && rr.Code != http.StatusOK {
				t.Errorf("origin %q: status = %d, want 200 (should pass the CORS check)", tt.origin, rr.Code)
			}
			if !tt.wantPass && rr.Code != http.StatusForbidden {
				t.Errorf("origin %q: status = %d, want 403 (should be rejected)", tt.origin, rr.Code)
			}
			if called != tt.wantPass {
				t.Errorf("origin %q: inner called = %v, want %v", tt.origin, called, tt.wantPass)
			}
		})
	}
}

// TestBuildTrustedOrigins_SeedsPublicURLOrigin verifies the public-url origin
// is merged into the trusted list (deduplicated), so a same-domain browser
// client on the deployment's declared origin is trusted without extra config.
func TestBuildTrustedOrigins_SeedsPublicURLOrigin(t *testing.T) {
	tests := []struct {
		name      string
		csv       string
		publicURL string
		want      []string
	}{
		{"public-url origin seeded", "", "https://mcp.jmrp.io/gitlab", []string{"https://mcp.jmrp.io"}},
		{"explicit plus public-url deduped", "https://mcp.jmrp.io", "https://mcp.jmrp.io/gitlab", []string{"https://mcp.jmrp.io"}},
		{"explicit list preserved", "https://a.example,https://b.example", "", []string{"https://a.example", "https://b.example"}},
		{"both combined", "https://a.example", "https://mcp.jmrp.io", []string{"https://a.example", "https://mcp.jmrp.io"}},
		{"empty yields nil", "", "", nil},
		{"wildcard passes through", "*", "", []string{"*"}},
		// A public URL that parses and names no host has no origin to
		// seed; a scheme and a separator alone are an origin nobody can be.
		{"a public url without a host seeds nothing", "", "/gitlab", nil},
		// One that does not parse at all seeds nothing either: configuration
		// validation refuses it, and this is not where that is said.
		{"a public url that does not parse seeds nothing", "https://a.example", "https://[::1", []string{"https://a.example"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildTrustedOrigins(tt.csv, tt.publicURL)
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("buildTrustedOrigins(%q, %q) = %v, want %v", tt.csv, tt.publicURL, got, tt.want)
			}
		})
	}
}

// TestCorsMiddleware_TrustedOriginPreflight_IsAnswered verifies the fix that
// makes --trusted-origins usable from an actual browser. Allowing an origin
// past the cross-origin protection is only half of it: a browser will not
// send the POST until a preflight comes back with permission, and in oauth
// mode that preflight carries no Authorization header by definition, so the
// bearer layer answered it 401 and the real request never happened.
func TestCorsMiddleware_TrustedOriginPreflight_IsAnswered(t *testing.T) {
	t.Parallel()

	var reached atomic.Bool
	handler := corsMiddleware(&config.Config{TrustedOrigins: []string{"https://claude.ai"}}, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		reached.Store(true)
	}))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodOptions, "/mcp", http.NoBody)
	req.Header.Set("Origin", "https://claude.ai")
	req.Header.Set("Access-Control-Request-Method", "POST")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if reached.Load() {
		t.Error("a preflight must be answered here, not forwarded to the authenticated handler")
	}
	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	want := map[string]string{
		"Access-Control-Allow-Origin":  "https://claude.ai",
		"Access-Control-Allow-Methods": corsAllowMethods,
		// A literal, not corsAllowHeadersFor(...): comparing the header
		// against the function that produced it would pass whatever the
		// function returned. What the list must CONTAIN per mode is pinned by
		// TestCorsAllowHeaders_FollowTheAuthMode.
		"Access-Control-Allow-Headers": "Authorization, Content-Type, Accept, If-None-Match, " +
			"Mcp-Session-Id, Mcp-Protocol-Version, Last-Event-ID, " +
			"Mcp-Method, Mcp-Name, Mcp-Param-Action, " +
			"PRIVATE-TOKEN, GITLAB-URL",
		"Access-Control-Max-Age": corsMaxAge,
	}
	for name, value := range want {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := rec.Header().Get(name); got != value {
				t.Errorf("%s = %q, want %q", name, got, value)
			}
		})
	}
	// The origin is echoed, never "*": these requests carry Authorization,
	// and a browser rejects the wildcard on a credentialed request.
	if rec.Header().Get("Access-Control-Allow-Origin") == "*" {
		t.Error("a credentialed endpoint must echo the origin, not answer with *")
	}
	if !slices.Contains(rec.Header().Values("Vary"), "Origin") {
		t.Error("the response varies by Origin and must say so")
	}
}

// TestCorsMiddleware_HalfAPreflight_IsAnOrdinaryRequest covers what counts as
// a preflight, on both branches. For a trusted origin a preflight is answered
// here and never reaches the endpoint, so a POST that merely carries the
// request-method header, or an OPTIONS that carries none, must still reach
// the handler rather than be answered 204 in its place. For an untrusted
// origin only a real preflight is marked as varying by Origin, since that
// mark is what keeps a cache from serving one origin's answer to another.
func TestCorsMiddleware_HalfAPreflight_IsAnOrdinaryRequest(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{TrustedOrigins: []string{"https://claude.ai"}}
	for _, tc := range []struct {
		name          string
		origin        string
		method        string
		requestMethod bool
		wantReached   bool
		wantVary      bool
	}{
		{name: "trusted POST naming a method", origin: "https://claude.ai", method: http.MethodPost, requestMethod: true, wantReached: true, wantVary: true},
		{name: "trusted OPTIONS naming none", origin: "https://claude.ai", method: http.MethodOptions, wantReached: true, wantVary: true},
		{name: "untrusted POST naming a method", origin: "https://evil.example.com", method: http.MethodPost, requestMethod: true, wantReached: true},
		{name: "untrusted OPTIONS naming none", origin: "https://evil.example.com", method: http.MethodOptions, wantReached: true},
		{name: "untrusted real preflight", origin: "https://evil.example.com", method: http.MethodOptions, requestMethod: true, wantReached: true, wantVary: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var reached atomic.Bool
			handler := corsMiddleware(cfg, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				reached.Store(true)
			}))
			req := httptest.NewRequestWithContext(t.Context(), tc.method, "/mcp", http.NoBody)
			req.Header.Set("Origin", tc.origin)
			if tc.requestMethod {
				req.Header.Set("Access-Control-Request-Method", http.MethodPost)
			}
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if reached.Load() != tc.wantReached {
				t.Errorf("handler reached = %t, want %t (status %d)", reached.Load(), tc.wantReached, rec.Code)
			}
			if got := rec.Header().Get("Access-Control-Allow-Methods"); got != "" {
				t.Errorf("Access-Control-Allow-Methods = %q on a request that is not a trusted preflight", got)
			}
			if vary := slices.Contains(rec.Header().Values("Vary"), "Origin"); vary != tc.wantVary {
				t.Errorf("Vary: Origin = %t, want %t", vary, tc.wantVary)
			}
		})
	}
}

// TestCorsMiddleware_UntrustedOrigin_IsLeftToTheProtection verifies that this
// middleware never widens the trust decision: an origin the operator did not
// list gets no permission headers, and its ordinary request is passed down to
// the cross-origin protection, which is what refuses it.
//
// Its PREFLIGHT is answered here, though, and that distinction matters. A
// preflight carries no credential by definition, so forwarding it let the
// authentication layer count it as a failed authentication: ten of them locked
// the client's IP out of the whole endpoint, and a browser emits them without
// the user doing anything wrong. An answer with no Access-Control-Allow-Origin
// is a refusal the browser already understands.
func TestCorsMiddleware_UntrustedOrigin_IsLeftToTheProtection(t *testing.T) {
	t.Parallel()

	newHandler := func(reached *atomic.Bool) http.Handler {
		return corsMiddleware(&config.Config{TrustedOrigins: []string{"https://claude.ai"}}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			reached.Store(true)
			w.WriteHeader(http.StatusOK)
		}))
	}

	// An untrusted origin's preflight is passed down rather than answered
	// here, because some routes serve their own — the RFC 9728 metadata
	// document and the server card are public and answer any origin, and
	// swallowing those would make them undiscoverable from a browser. What
	// must not happen is it being CHARGED as a failed authentication; that is
	// the bearer guard's job, pinned by
	// TestBearerGuard_PreflightIsNotAnAuthenticationFailure.
	t.Run("preflight is passed down, with no permission granted", func(t *testing.T) {
		t.Parallel()
		var reached atomic.Bool
		req := httptest.NewRequestWithContext(t.Context(), http.MethodOptions, "/mcp", http.NoBody)
		req.Header.Set("Origin", "https://evil.example")
		req.Header.Set("Access-Control-Request-Method", "POST")
		rec := httptest.NewRecorder()
		newHandler(&reached).ServeHTTP(rec, req)

		if !reached.Load() {
			t.Error("a preflight must reach the route, which may serve its own")
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("Access-Control-Allow-Origin = %q, want none for an untrusted origin", got)
		}
		// The answer downstream depends on Origin, so a cache must not serve
		// it to a trusted origin.
		if vary := rec.Header().Values("Vary"); !slices.Contains(vary, "Origin") {
			t.Errorf("Vary = %v, want it to include Origin", vary)
		}
	})

	t.Run("an ordinary request is passed to the protection", func(t *testing.T) {
		t.Parallel()
		var reached atomic.Bool
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
		req.Header.Set("Origin", "https://evil.example")
		rec := httptest.NewRecorder()
		newHandler(&reached).ServeHTTP(rec, req)

		if !reached.Load() {
			t.Error("an untrusted origin's real request must be passed through, not answered here")
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("Access-Control-Allow-Origin = %q, want none for an untrusted origin", got)
		}
	})
}

// TestCorsMiddleware_ActualRequest_ExposesTransportHeaders verifies the
// non-preflight half: a real cross-origin request from a trusted origin must
// carry the allow header, and must name the session and protocol headers,
// which a browser cannot read otherwise because neither is CORS-safelisted.
func TestCorsMiddleware_ActualRequest_ExposesTransportHeaders(t *testing.T) {
	t.Parallel()

	var reached atomic.Bool
	handler := corsMiddleware(&config.Config{TrustedOrigins: []string{"https://claude.ai"}}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Store(true)
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
	req.Header.Set("Origin", "https://claude.ai")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if !reached.Load() {
		t.Error("an actual request must reach the handler")
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://claude.ai" {
		t.Errorf("Access-Control-Allow-Origin = %q, want the request origin", got)
	}
	if got := rec.Header().Get("Access-Control-Expose-Headers"); got != corsExposeHeaders {
		t.Errorf("Access-Control-Expose-Headers = %q, want %q", got, corsExposeHeaders)
	}
	if rec.Header().Get("Access-Control-Allow-Methods") != "" {
		t.Error("Access-Control-Allow-Methods belongs to a preflight response only")
	}
}

// TestCorsMiddleware_WildcardAndNoOrigin_BehaveAsConfigured verifies the two
// edges: '*' answers any origin, and a request with no Origin header — every
// non-browser MCP client — is untouched.
func TestCorsMiddleware_WildcardAndNoOrigin_BehaveAsConfigured(t *testing.T) {
	t.Parallel()

	t.Run("wildcard trusts any origin", func(t *testing.T) {
		t.Parallel()
		handler := corsMiddleware(&config.Config{TrustedOrigins: []string{"*"}}, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		req := httptest.NewRequestWithContext(t.Context(), http.MethodOptions, "/mcp", http.NoBody)
		req.Header.Set("Origin", "https://anything.example")
		req.Header.Set("Access-Control-Request-Method", "POST")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Errorf("status = %d, want %d", rec.Code, http.StatusNoContent)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://anything.example" {
			t.Errorf("Access-Control-Allow-Origin = %q, want the echoed origin", got)
		}
	})

	t.Run("no origin passes through untouched", func(t *testing.T) {
		t.Parallel()
		var reached atomic.Bool
		handler := corsMiddleware(&config.Config{TrustedOrigins: []string{"https://claude.ai"}}, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			reached.Store(true)
		}))
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if !reached.Load() {
			t.Error("a request with no Origin must reach the handler")
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("Access-Control-Allow-Origin = %q, want none when there is no Origin", got)
		}
	})

	// With no trusted origins the middleware grants nothing and answers
	// nothing: the route below may serve its own preflight, and the
	// authentication layer is what must not charge it.
	t.Run("no trusted origins grants nothing and passes the preflight down", func(t *testing.T) {
		t.Parallel()
		var reached atomic.Bool
		handler := corsMiddleware(&config.Config{}, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			reached.Store(true)
		}))
		req := httptest.NewRequestWithContext(t.Context(), http.MethodOptions, "/mcp", http.NoBody)
		req.Header.Set("Origin", "https://claude.ai")
		req.Header.Set("Access-Control-Request-Method", "POST")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if !reached.Load() {
			t.Error("a preflight must reach the route, which may serve its own")
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("Access-Control-Allow-Origin = %q, want none when no origin is trusted", got)
		}
	})

	t.Run("no trusted origins passes an ordinary request through", func(t *testing.T) {
		t.Parallel()
		var reached atomic.Bool
		handler := corsMiddleware(&config.Config{}, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			reached.Store(true)
		}))
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
		req.Header.Set("Origin", "https://claude.ai")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if !reached.Load() {
			t.Error("with no trusted origins configured an ordinary request must pass through")
		}
	})
}

// TestCorsAllowHeaders_CoversEveryDeclaredParameterHeader pins the CORS
// allow-list against the x-mcp-header annotations the server actually declares,
// rather than against a copied list of names.
//
// The Mcp-Param-* names are not a fixed family: SEP-2243 derives each one from
// an annotation on a tool parameter, and this server declares exactly one, on
// the dynamic surface's `action` property. A hand-written list drifted from it
// and named three headers no tool declares while omitting the only real one.
// The consequence is invisible to a curl-based test, which never honors a
// preflight: a browser drops the unauthorized header, and the server then
// rejects the call with "header mismatch". Since dynamic is the default
// surface, that was every tool call from a browser.
//
// Asserting containment of the exported constant means the annotation and the
// allow-list can only be changed together.
func TestCorsAllowHeaders_CoversEveryDeclaredParameterHeader(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{config.AuthModeLegacy, config.AuthModeOAuth} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()

			got := corsAllowHeadersFor(&config.Config{AuthMode: mode})
			if !strings.Contains(got, dynamictools.ExecuteActionHeaderName) {
				t.Errorf("Access-Control-Allow-Headers = %q, missing %q — a browser would drop the header the server then demands",
					got, dynamictools.ExecuteActionHeaderName)
			}
		})
	}
}

// TestProtocolVersions_MatchTheSDK keeps our mirrored list honest.
//
// The SDK's supportedProtocolVersions is unexported, so this server restates it
// to answer an unsupported version with the error the spec requires. Restating
// it invites drift: an SDK bump that adds a revision would leave this server
// rejecting a version the SDK is happy to serve. The SDK names its own list in
// the plain-text rejection it emits for an old unknown version, so driving that
// path is a way to read it back without importing an unexported symbol.
func TestProtocolVersions_MatchTheSDK(t *testing.T) {
	t.Parallel()

	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return nil }, nil)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader("{}"))
	req.Header.Set("MCP-Protocol-Version", "1999-01-01")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	const marker = "supported versions: "
	idx := strings.Index(rec.Body.String(), marker)
	if idx < 0 {
		t.Skipf("the SDK no longer names its versions in that rejection: %q", rec.Body.String())
	}
	named := strings.TrimSpace(strings.TrimSuffix(rec.Body.String()[idx+len(marker):], ")\n"))
	named = strings.TrimSuffix(named, ")")

	want := strings.Join(supportedProtocolVersions, ",")
	if named != want {
		t.Errorf("the SDK supports %q but this server mirrors %q — update supportedProtocolVersions", named, want)
	}
}

// TestRateLimit_HTTPModeLimitsToolCallsByDefault pins that an HTTP deployment
// bounds tool invocations without being asked.
//
// The specification requires a server exposing tools to rate limit their
// invocation. The mechanism existed and was correct, but shipped disabled, so an
// out-of-the-box HTTP deployment registered no limiter at all — and an HTTP
// deployment is the shared one, where a looping client's volume is charged to
// the server's own egress address and lands on every other tenant.
func TestRateLimit_HTTPModeLimitsToolCallsByDefault(t *testing.T) {
	t.Parallel()

	if config.DefaultHTTPRateLimitRPS <= 0 {
		t.Fatalf("DefaultHTTPRateLimitRPS = %v; an HTTP deployment must bound tool calls",
			config.DefaultHTTPRateLimitRPS)
	}

	fs := flag.NewFlagSet("probe", flag.ContinueOnError)
	var rps float64
	fs.Float64Var(&rps, "rate-limit-rps", config.DefaultHTTPRateLimitRPS, "")
	if err := fs.Parse(nil); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if rps != config.DefaultHTTPRateLimitRPS {
		t.Errorf("flag default = %v, want %v", rps, config.DefaultHTTPRateLimitRPS)
	}
}

// TestRateLimit_StdioLeavesItOffUnlessAsked pins the other half of that
// decision. A single-user local process has no co-tenant to protect, so a
// limiter there would only refuse its one user's own calls (it refuses and
// never delays), while GitLab's own per-user limits still apply to every call
// it forwards; the env var stays at zero, and an explicit 0 remains the opt-out
// in both transports.
//
// Not parallel: it sets environment variables.
func TestRateLimit_StdioLeavesItOffUnlessAsked(t *testing.T) {
	t.Setenv("GITLAB_URL", "https://gitlab.example.com")
	t.Setenv("GITLAB_TOKEN", "glpat-whatever")
	t.Setenv("GITLAB_MCP_RATE_LIMIT_RPS", "")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.RateLimitRPS != 0 {
		t.Errorf("stdio RateLimitRPS = %v, want 0 — a local process has no co-tenant to protect", cfg.RateLimitRPS)
	}
}

// TestDynamicSurface_ScopeNarrowedWriteReportsTheCredential wires the whole
// path: a token that cannot write narrows the pool entry, the catalog filter
// records what that removed, and the dynamic surface says so when the action is
// asked for.
//
// The unit tests either side of this cover the filter's bookkeeping and the
// registry's wording; what only an assembled server can prove is that the two
// are actually connected — the registration call is a single line, and a
// catalog built without it produces a fluent, confident, wrong answer.
func TestDynamicSurface_ScopeNarrowedWriteReportsTheCredential(t *testing.T) {
	session := modeTestSession(t, &config.ServerConfig{
		ToolSurface: config.ToolSurfaceDynamic,
		ReadAPIOnly: true,
		TokenScopes: []string{"read_api"},
	})

	text := callModeTool(t, session, "gitlab_execute_action", map[string]any{
		"action": "issue.create",
		"params": map[string]any{"project_id": 1, "title": "irrelevant"},
	})

	if !strings.Contains(text, "exists but is not available") {
		t.Fatalf("gitlab_execute_action(issue.create) = %q, want it reported as withheld", text)
	}
	if !strings.Contains(text, "api scope") {
		t.Errorf("gitlab_execute_action(issue.create) = %q, want the remedy to name the scope to reauthorize with", text)
	}
	if strings.Contains(text, "Did you mean") {
		t.Errorf("gitlab_execute_action(issue.create) = %q, must not offer read-only near misses for an action the credential simply cannot reach", text)
	}
}

// TestCorsExposeHeaders_ARateLimitedBrowserClientCanReadRetryAfter pins that a
// header the server sets on a throttled response is one a cross-origin client
// can actually read.
//
// Retry-After is an unsafelisted response header: without naming it in
// Access-Control-Expose-Headers the browser strips it, so a client that is being
// asked to slow down cannot see for how long and falls back to its own guess.
// That turns a rate limit into a retry storm aimed at the limit that caused it.
// The 429 here is the auth-failure lockout, but the same header carries the
// tool-call limiter's backoff and GitLab's own throttle passed through as 503.
//
// The assertion runs against the real gate rather than the constant alone, so
// dropping Retry-After from either side fails.
func TestCorsExposeHeaders_ARateLimitedBrowserClientCanReadRetryAfter(t *testing.T) {
	gate := newGate(t, okFactory)
	handler := corsMiddleware(
		&config.Config{TrustedOrigins: []string{"https://claude.ai"}},
		gate.middleware(http.NotFoundHandler()),
	)

	newRequest := func() *http.Request {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader("{}"))
		req.Header.Set("Origin", "https://claude.ai")
		return req
	}
	for range authFailureLimit {
		handler.ServeHTTP(httptest.NewRecorder(), newRequest())
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, newRequest())

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d after %d failures", rec.Code, http.StatusTooManyRequests, authFailureLimit)
	}
	if rec.Header().Get(headerRetryAfter) == "" {
		t.Fatal("429 without Retry-After leaves the client guessing")
	}

	exposed := strings.Split(rec.Header().Get("Access-Control-Expose-Headers"), ",")
	for i, name := range exposed {
		exposed[i] = http.CanonicalHeaderKey(strings.TrimSpace(name))
	}
	if !slices.Contains(exposed, http.CanonicalHeaderKey(headerRetryAfter)) {
		t.Errorf("Access-Control-Expose-Headers = %v, want it to name %q so the browser does not strip the backoff",
			exposed, headerRetryAfter)
	}
}

// TestWriteServerCard_NamesTheValidatorWithoutReplacingALongerList covers the
// one CORS header the card sets itself. A cross-origin script can read only
// the response headers it is told about, so a card answering an origin the
// operator did not name has to expose its ETag or the validator is useless to
// the scanners it is published for; and a trusted origin already carries the
// longer list corsMiddleware set, which the card must leave in place rather
// than cut down to the ETag alone.
func TestWriteServerCard_NamesTheValidatorWithoutReplacingALongerList(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		given string
		want  string
	}{
		{name: "nothing exposed yet", want: hdrETag},
		{name: "a trusted origin's list", given: corsExposeHeaders, want: corsExposeHeaders},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			if tc.given != "" {
				rec.Header().Set(headerExposeHeaders, tc.given)
			}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, serverCardPath, http.NoBody)

			writeServerCard(rec, req, `"card-tag"`, []byte(`{"name":"card"}`))

			if got := rec.Header().Get(headerExposeHeaders); got != tc.want {
				t.Errorf("%s = %q, want %q", headerExposeHeaders, got, tc.want)
			}
		})
	}
}

// TestTransportRejections_AreJSONRPCErrorsNotPlainText pins that the two
// remaining transport-level refusals answer in the shape every other refusal in
// this binary uses.
//
// The Streamable HTTP specification tells a client that receives a 4xx whose
// body is not a recognized JSON-RPC error to conclude the server predates
// version negotiation and downgrade. Host validation used http.Error's plain
// "forbidden", and the standard library's cross-origin protection writes its own
// plain-text refusal, so a rebinding guard and an origin guard — both of which
// fire on perfectly ordinary misconfiguration — were reporting themselves as a
// protocol generation rather than as a policy decision.
func TestTransportRejections_AreJSONRPCErrorsNotPlainText(t *testing.T) {
	t.Parallel()

	reached := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }

	tests := []struct {
		name    string
		handler http.Handler
		request func(context.Context) *http.Request
	}{
		{
			name:    "host validation",
			handler: hostValidationMiddleware(newHostGuard("localhost:8080", "", trustedProxies{}), http.HandlerFunc(reached)),
			request: func(ctx context.Context) *http.Request {
				req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp", strings.NewReader("{}"))
				req.Host = "rebound.example"
				return req
			},
		},
		{
			name:    "cross-origin protection",
			handler: crossOriginProtectionMiddleware(nil, http.HandlerFunc(reached)),
			request: func(ctx context.Context) *http.Request {
				req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp", strings.NewReader("{}"))
				req.Header.Set("Sec-Fetch-Site", "cross-site")
				req.Header.Set("Origin", "https://evil.example")
				return req
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			tt.handler.ServeHTTP(rec, tt.request(t.Context()))

			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
			}
			if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
				t.Errorf("Content-Type = %q, want application/json", got)
			}
			decoded := decodeJSONRPCError(t, rec.Body.String())
			if decoded.Error.Code != errCodeForbidden {
				t.Errorf("error.code = %d, want %d", decoded.Error.Code, errCodeForbidden)
			}
			if decoded.Error.Message == "" {
				t.Error("a refusal with no message tells the operator nothing about which guard fired")
			}
		})
	}
}

// TestSSEKeepAlive_IdleStreamKeepsBytesOnTheWire pins the heartbeat on the
// SSE stream go-sdk commits as it opens it, driven through the SDK's own
// handler rather than one written for the test.
//
// Clearing the write deadline stops this end of the connection from timing out
// and does nothing about the hops in between: nginx closes an idle upstream
// response at proxy_read_timeout (60s by default), and carrier NATs are
// tighter. The standalone GET that carries server-initiated messages is silent
// by design between them, so it is precisely what an idle timer collects.
//
// The heartbeat starts when a response commits to text/event-stream, and this
// test used to commit it by calling WriteHeader itself, which go-sdk never
// does: the SDK commits the standalone GET as it opens it, writing ": ok". A
// streamed POST is the SDK's own to keep alive (see
// TestSSEKeepAlive_ASilentToolCall_IsKeptAliveByTheSDKAlone), and this one is
// not: go-sdk v1.9.0 keeps no GET stream alive.
//
// A comment frame is the cheapest legal thing to send: a line starting with ':'
// carries no field, so a conforming reader discards it without producing an
// event.
func TestSSEKeepAlive_IdleStreamKeepsBytesOnTheWire(t *testing.T) {
	restore := sseKeepAliveInterval
	sseKeepAliveInterval = 10 * time.Millisecond
	t.Cleanup(func() { sseKeepAliveInterval = restore })

	server := mcp.NewServer(&mcp.Implementation{Name: "keep-alive", Version: "1"}, nil)
	ts := httptest.NewServer(sseWriteDeadlineMiddleware(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server }, nil,
	)))
	t.Cleanup(ts.Close)
	session := openKeepAliveSession(t, ts.URL)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL, http.NoBody)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set(hdrMCPSessionID, session)
	req.Header.Set("Mcp-Protocol-Version", "2025-11-25")
	// A bounded request, so a stream that never commits fails the test
	// rather than stalling the suite.
	client := ts.Client()
	client.Timeout = 5 * time.Second
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET: %v: the standalone stream never flushed, so a proxy's read timeout would sever it", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if !isEventStream(resp.Header.Get(hdrContentType)) {
		t.Fatalf("GET answered %d %q, want the SDK's standalone event stream", resp.StatusCode, resp.Header.Get(hdrContentType))
	}

	// The SDK's ": ok" comes first, and the server may announce its lists on
	// the stream; the heartbeat's comment is what has to follow the silence.
	reader := bufio.NewReader(resp.Body)
	for {
		line, readErr := reader.ReadString('\n')
		if line == string(sseKeepAliveFrame[:len(sseKeepAliveFrame)-1]) {
			return
		}
		if readErr != nil {
			t.Fatalf("reading the idle stream: %v: the standalone stream went silent with no keep-alive comment", readErr)
		}
	}
}

// openKeepAliveSession initializes a stateful session on the handler at url
// and returns its id, closing the session when the test ends.
func openKeepAliveSession(t *testing.T, url string) string {
	t.Helper()
	// post sends body on session and answers the session id the response
	// names, beside its status.
	post := func(body, session string) (string, int) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(body))
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set(hdrContentType, mimeJSON)
		req.Header.Set("Accept", mimeJSONSSE)
		if session != "" {
			req.Header.Set(hdrMCPSessionID, session)
			req.Header.Set("Mcp-Protocol-Version", "2025-11-25")
		}
		resp, err := testHTTPClient.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", body, err)
		}
		defer func() { _ = resp.Body.Close() }()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.Header.Get(hdrMCPSessionID), resp.StatusCode
	}
	session, status := post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25",`+
		`"capabilities":{},"clientInfo":{"name":"keep-alive","version":"1"}}}`, "")
	if session == "" {
		t.Fatalf("initialize answered %d with no session id", status)
	}
	t.Cleanup(func() { closeMCPSession(t, url, session) })
	post(`{"jsonrpc":"2.0","method":"notifications/initialized"}`, session)
	return session
}

// TestSSEKeepAlive_ASilentToolCall_IsKeptAliveByTheSDKAlone holds the stream
// this writer's heartbeat cannot reach and go-sdk's can: a streamed POST whose
// tool call sends nothing before its result.
//
// The SDK writes nothing on such a response, its headers included, until its
// first event, and this writer's heartbeat starts when a response commits, so
// up to go-sdk v1.8.0 a tool call with no progress to report was silent on the
// wire for as long as it ran: behind nginx's default proxy_read_timeout, a
// call that outlived sixty seconds was cut. go-sdk v1.9.0 writes a comment of
// its own after StreamKeepAlive of silence, which commits the response, and
// the server hands it the interval every other stream is kept alive at. The
// response commits while the tool is still running, carries the SDK's comment
// and not this writer's, so a stream never carries two heartbeats, and then
// the result. The tool here stands in for one waiting on GitLab, and the
// request carries no progress token.
func TestSSEKeepAlive_ASilentToolCall_IsKeptAliveByTheSDKAlone(t *testing.T) {
	restore := sseKeepAliveInterval
	sseKeepAliveInterval = 10 * time.Millisecond
	t.Cleanup(func() { sseKeepAliveInterval = restore })

	release := make(chan struct{})
	server := mcp.NewServer(&mcp.Implementation{Name: "keep-alive", Version: "1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "wait"}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "done"}}}, nil, nil
	})
	ts := httptest.NewServer(sseWriteDeadlineMiddleware(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server }, streamableHTTPOptions(&config.Config{Stateless: true}),
	)))
	t.Cleanup(ts.Close)
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	// Before the cleanup that waits for the handler, so a failed assertion
	// reports itself instead of deadlocking Close.
	defer letGo()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL, strings.NewReader(
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"wait","arguments":{}}}`,
	))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	req.Header.Set("Mcp-Protocol-Version", "2025-11-25")

	// The call runs off the test goroutine, which only learns when its
	// headers arrived and, at the end, what its body held.
	type answer struct {
		body string
		err  error
	}
	committed := make(chan struct{})
	answered := make(chan answer, 1)
	go func() {
		resp, doErr := testHTTPClient.Do(req)
		close(committed)
		if doErr != nil {
			answered <- answer{err: doErr}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		body, readErr := io.ReadAll(resp.Body)
		answered <- answer{body: string(body), err: readErr}
	}()

	select {
	case <-committed:
	case <-time.After(5 * time.Second):
		t.Fatal("a tool call silent for 5 s had no byte on the wire, its headers included: nothing keeps a streamed POST alive before its first event")
	}
	letGo()

	got := <-answered
	if got.err != nil {
		t.Fatalf("POST: %v", got.err)
	}
	if !strings.HasPrefix(got.body, ":\n\n") || !strings.Contains(got.body, "event: message") || !strings.Contains(got.body, `"done"`) {
		t.Errorf("the tool call's stream is %q, want go-sdk's keep-alive comment first and then the result", got.body)
	}
	if strings.Contains(got.body, string(sseKeepAliveFrame)) {
		t.Errorf("the tool call's stream is %q, which carries this writer's heartbeat beside go-sdk's: a POST stream is the SDK's to keep alive", got.body)
	}
}

// TestSSEKeepAlive_ComesOneIntervalAfterTheLastWrite pins how long a stream
// stays silent after its last event: one interval, not up to two.
//
// The heartbeat used to tick on a grid laid down when the response committed
// and skip a tick that found the stream written less than an interval before,
// so an event between two ticks pushed the next frame to the tick after: the
// standalone GET, which go-sdk commits with ": ok" and then writes the
// server's list announcements to a second later, went 48 seconds without a
// byte against the binary, and a listen stream alternated gaps of 25 and 50
// seconds as the ticks' jitter fell. Against nginx's default sixty seconds that
// left ten, not the two frames the interval was chosen for. The handler writes
// as go-sdk does, without calling WriteHeader: its first Write commits the
// stream, and its event a fifth of an interval later is the last byte before
// the silence.
//
// The stream runs in a synctest bubble over a recorder, so the clock is the
// bubble's and every instant is exact at the production interval, with no
// wait: the event comes a fifth of an interval after the commit, and the
// heartbeat measured from the last write puts its frame exactly one interval
// after the event. The fixed grid would skip the tick at one interval and
// write at two, 1.8 intervals after the event, and the handler returns at 1.5,
// so that answer writes no frame at all. A real clock had to tell the two
// apart with a threshold and a margin for a loaded runner's scheduling, which
// a 400 ms interval left too thin (issue 1831) and a 2 s one paid for with a
// test of 2.4 s. That the frame reaches the wire through net/http is
// TestSSEKeepAlive_IdleStreamKeepsBytesOnTheWire's to hold.
func TestSSEKeepAlive_ComesOneIntervalAfterTheLastWrite(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		interval := sseKeepAliveInterval
		rec := &timedFrames{ResponseRecorder: httptest.NewRecorder()}
		var event time.Time
		handler := sseWriteDeadlineMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(hdrContentType, "text/event-stream")
			_, _ = w.Write([]byte(": ok\n\n"))
			_ = http.NewResponseController(w).Flush()
			time.Sleep(interval / 5)
			event = time.Now()
			_, _ = w.Write([]byte("event: message\ndata: {}\n\n"))
			_ = http.NewResponseController(w).Flush()
			time.Sleep(interval * 3 / 2)
		}))
		handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp", http.NoBody))

		// The handler has returned and the middleware has joined the
		// heartbeat, so nothing writes the frames any more.
		frames := rec.frames
		if len(frames) != 1 || !frames[0].Equal(event.Add(interval)) {
			gaps := make([]time.Duration, 0, len(frames))
			for _, frame := range frames {
				gaps = append(gaps, frame.Sub(event))
			}
			t.Errorf("keep-alive frames came %v after the last event, want one, one interval (%v) after it: "+
				"a proxy's idle timer sees the whole gap", gaps, interval)
		}
	})
}

// timedFrames is a recorder that notes the instant of each keep-alive frame
// written to it, which the heartbeat writes from a goroutine of its own.
type timedFrames struct {
	*httptest.ResponseRecorder
	mu     sync.Mutex
	frames []time.Time
}

// Write records the instant of a keep-alive frame and passes every write on.
func (w *timedFrames) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if bytes.Equal(b, sseKeepAliveFrame) {
		w.frames = append(w.frames, time.Now())
	}
	return w.ResponseRecorder.Write(b)
}

// TestSSEKeepAlive_LeavesNonStreamingResponsesAlone verifies the heartbeat is
// scoped to SSE. Injecting a comment into a JSON body would corrupt it, and
// --json-response is a supported mode, so the Content-Type check is what keeps
// the two apart.
func TestSSEKeepAlive_LeavesNonStreamingResponsesAlone(t *testing.T) {
	restore := sseKeepAliveInterval
	sseKeepAliveInterval = 5 * time.Millisecond
	t.Cleanup(func() { sseKeepAliveInterval = restore })

	handler := sseWriteDeadlineMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		time.Sleep(25 * time.Millisecond)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody))

	if got := rec.Body.String(); got != `{"jsonrpc":"2.0","id":1,"result":{}}` {
		t.Errorf("body = %q, want the JSON response untouched by a keep-alive", got)
	}
}

// TestSSEKeepAlive_StopsBeforeTheHandlerReturns verifies the heartbeat never
// touches a ResponseWriter the handler has finished with.
//
// net/http reuses and invalidates the writer once ServeHTTP returns, so a
// ticker goroutine outliving the handler is a use-after-free in all but name.
// Run under -race, this also covers the other half: the keep-alive and the
// handler write to the same writer from two goroutines, which is only safe
// because both take the same lock.
func TestSSEKeepAlive_StopsBeforeTheHandlerReturns(t *testing.T) {
	restore := sseKeepAliveInterval
	sseKeepAliveInterval = time.Millisecond
	t.Cleanup(func() { sseKeepAliveInterval = restore })

	var writer *sseAwareWriter
	handler := sseWriteDeadlineMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writer = w.(*sseAwareWriter)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for range 20 {
			_, _ = w.Write([]byte("data: {}\n\n"))
			time.Sleep(time.Millisecond)
		}
	}))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp", http.NoBody))

	if writer == nil {
		t.Fatal("handler did not receive the wrapping writer")
	}
	writer.mu.Lock()
	stopped := writer.stopped
	writer.mu.Unlock()
	if !stopped {
		t.Error("the keep-alive was still running after ServeHTTP returned")
	}
	select {
	case <-writer.done:
	default:
		t.Error("stopKeepAlive returned without waiting for the heartbeat goroutine")
	}
}

// TestKeepAliveInterval_HTTPPoolEntriesRunWithoutTheServerPing pins that the
// SDK's server-initiated keepalive is off for every HTTP pool entry, and still
// on for stdio.
//
// The keepalive is a JSON-RPC ping request, and the SDK closes the session the
// first time one goes unanswered. On a stateless stream the transport forbids
// the request outright, which is why stateless already disabled it — but a
// stateful HTTP client that is merely between requests, or whose transport does
// not deliver server-initiated messages to it, was losing its session at the
// 30-second mark for being idle, regardless of --session-timeout.
//
// Liveness on this transport is the SSE keep-alive comment instead: it puts
// bytes on the wire without asking the client for anything.
func TestKeepAliveInterval_HTTPPoolEntriesRunWithoutTheServerPing(t *testing.T) {
	t.Parallel()

	stateful := &config.ServerConfig{Stateless: false}

	// stdio used to keep the ping, justified as doing so "where it is
	// protocol-legal". The legality is per protocol version, not per transport:
	// 2026-07-28 removes ping and limits a server-sent notifications/cancelled
	// to subscriptions/listen, and the SDK pings regardless and then emits that
	// notification for its own timed-out ping. At KeepAliveFailureThreshold 1,
	// a conformant client of that revision cannot answer, and the session dies
	// — observed as the stdio process exiting 45 seconds into an idle session.
	// The SDK starts the keepalive at session creation, before any request
	// reveals the revision, so there is no version to gate on.
	if got := keepAliveInterval(newServerSettings(nil), stateful); got != 0 {
		t.Errorf("keepAliveInterval(stateful, no override) = %v, want 0 — a server-initiated ping is not ours to send at 2026-07-28, and the SDK starts it before the revision is known", got)
	}

	poolOptions := []serverOption{withSharedCredentials(&credentialStates{}, newSessionOwners(false)), withKeepAlive(0)}
	if got := keepAliveInterval(newServerSettings(poolOptions), stateful); got != 0 {
		t.Errorf("keepAliveInterval(stateful, pool options) = %v, want 0 — a stateful HTTP session must not be closed for not answering a ping", got)
	}

	stateless := &config.ServerConfig{Stateless: true}
	if got := keepAliveInterval(newServerSettings(nil), stateless); got != 0 {
		t.Errorf("keepAliveInterval(stateless, no override) = %v, want 0 — the transport forbids a server-initiated request on that stream", got)
	}
}

// TestSupportedProtocolVersionsFor_StatefulDropsTheStatelessOnlyRevision pins
// that the advertised list matches what the transport can actually negotiate.
//
// The SDK's StreamableServerTransport.SupportsProtocolVersion refuses every
// revision at or above 2026-07-28 unless the transport is stateless: SEP-2575
// has no session concept to fall back on. The whole purpose of the
// UnsupportedProtocolVersion error body is to tell a client what to retry with,
// so a stateful deployment listing 2026-07-28 there hands back the one answer
// that cannot work — and the client's single retry is spent on it.
func TestSupportedProtocolVersionsFor_StatefulDropsTheStatelessOnlyRevision(t *testing.T) {
	t.Parallel()

	stateless := supportedProtocolVersionsFor(true)
	if !slices.Contains(stateless, protocolVersionStatelessOnly) {
		t.Errorf("stateless supported = %v, want it to include %q", stateless, protocolVersionStatelessOnly)
	}
	if len(stateless) != len(supportedProtocolVersions) {
		t.Errorf("stateless supported = %v, want the full list %v", stateless, supportedProtocolVersions)
	}

	stateful := supportedProtocolVersionsFor(false)
	if slices.Contains(stateful, protocolVersionStatelessOnly) {
		t.Errorf("stateful supported = %v, must not advertise %q — the SDK refuses it without stateless", stateful, protocolVersionStatelessOnly)
	}
	if len(stateful) == 0 {
		t.Fatal("stateful supported is empty; a stateful deployment still negotiates every legacy revision")
	}
	for _, version := range stateful {
		if !slices.Contains(supportedProtocolVersions, version) {
			t.Errorf("stateful supported names %q, which is not a version this server implements", version)
		}
	}
}

// TestProtocolVersionMiddleware_StatefulRefusesTheStatelessOnlyRevision checks
// the same narrowing where a client sees it: the 400 body.
func TestProtocolVersionMiddleware_StatefulRefusesTheStatelessOnlyRevision(t *testing.T) {
	t.Parallel()

	var reached atomic.Bool
	handler := protocolVersionMiddleware(false, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Store(true)
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader("{}"))
	req.Header.Set("MCP-Protocol-Version", protocolVersionStatelessOnly)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if reached.Load() {
		t.Error("a stateful server must refuse the stateless-only revision before the SDK does, so the client is told what to retry with")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}

	var body struct {
		Error struct {
			Code int `json:"code"`
			Data struct {
				Supported []string `json:"supported"`
				Requested string   `json:"requested"`
			} `json:"data"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v (body=%q)", err, rec.Body.String())
	}
	if body.Error.Code != codeUnsupportedProtocolVersion {
		t.Errorf("error.code = %d, want %d", body.Error.Code, codeUnsupportedProtocolVersion)
	}
	if body.Error.Data.Requested != protocolVersionStatelessOnly {
		t.Errorf("error.data.requested = %q, want %q", body.Error.Data.Requested, protocolVersionStatelessOnly)
	}
	if slices.Contains(body.Error.Data.Supported, protocolVersionStatelessOnly) {
		t.Errorf("error.data.supported = %v, must not name the version just refused", body.Error.Data.Supported)
	}
	if len(body.Error.Data.Supported) == 0 {
		t.Error("error.data.supported is empty; the client is left with nothing to retry")
	}
}

// TestValidateHTTPAuthConfig_OAuthRefusesSkipTLSVerify pins that oauth mode will
// not forward a bearer token over a connection whose certificate is unchecked.
//
// The existing rule refuses an http instance because "bearer tokens are
// forwarded to the instance on every call, and http would transmit them in
// cleartext". An https instance with verification disabled has the same
// property with extra steps: any host that can answer for the address is handed
// a live credential, which OAuth 2.1 section 7.1.3.2 names outright ("the client
// MUST validate the TLS certificate chain when making requests to protected
// resources"). Allowing one while refusing the other is a distinction without a
// difference.
//
// Loopback keeps the exemption for the same reason cleartext does: the
// credential does not leave the host.
func TestValidateHTTPAuthConfig_OAuthRefusesSkipTLSVerify(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		authMode  string
		instances []string
		skipTLS   bool
		wantErr   bool
	}{
		{
			name:      "oauth refuses a remote instance with verification off",
			authMode:  "oauth",
			instances: []string{"https://gitlab.example.com"},
			skipTLS:   true,
			wantErr:   true,
		},
		{
			name:      "one unverified instance among several is enough to refuse",
			authMode:  "oauth",
			instances: []string{"https://localhost:8443", "https://gitlab.example.com"},
			skipTLS:   true,
			wantErr:   true,
		},
		{
			name:      "loopback keeps the exemption",
			authMode:  "oauth",
			instances: []string{"https://localhost:8443"},
			skipTLS:   true,
			wantErr:   false,
		},
		{
			name:      "oauth without the flag is unaffected",
			authMode:  "oauth",
			instances: []string{"https://gitlab.example.com"},
			skipTLS:   false,
			wantErr:   false,
		},
		{
			name:      "legacy mode keeps the flag",
			authMode:  "legacy",
			instances: []string{"https://gitlab.example.com"},
			skipTLS:   true,
			wantErr:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := &config.Config{
				AuthMode:      tt.authMode,
				GitLabURL:     tt.instances[0],
				GitLabURLs:    tt.instances,
				SkipTLSVerify: tt.skipTLS,
				PublicURL:     "https://mcp.example.com",
				OAuthCacheTTL: config.DefaultOAuthCacheTTL,
			}
			err := validateHTTPAuthConfig(cfg)
			if tt.wantErr {
				if err == nil {
					t.Fatal("validateHTTPAuthConfig() = nil; the deployment would forward bearer tokens to an unverified peer")
				}
				if !strings.Contains(err.Error(), "skip-tls-verify") {
					t.Errorf("error = %q, want it to name the flag responsible", err)
				}
				return
			}
			if err != nil {
				t.Errorf("validateHTTPAuthConfig() = %v, want nil", err)
			}
		})
	}
}

// TestToolsList_FitsInOnePage is the guard on a number that has to stay ahead
// of the catalog.
//
// PageSize is 2000 because one shipping client — OpenAI Codex — ignores
// nextCursor and silently uses only the first page, so a catalog that outgrew
// the page size would not fail loudly: it would hand that client a partial tool
// list and let it conclude the missing tools do not exist.
//
// The largest surface is the individual one at the highest tier, and it grows
// every time a domain is added. Nothing watched the gap between the two numbers
// until now, which is the kind of limit that is only ever noticed after it is
// crossed.
func TestToolsList_FitsInOnePage(t *testing.T) {
	server, err := createServer(t.Context(), sharedCreateServerClient(t), &config.ServerConfig{
		ToolSurface: config.ToolSurfaceIndividual,
		Tier:        edition.Ultimate,
	})
	if err != nil {
		t.Fatalf("createServer: %v", err)
	}

	session := connectInMemory(t, server)
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}

	if listed.NextCursor != "" {
		t.Fatalf("tools/list paginated at %d tools; a client that ignores nextCursor now sees a partial catalog",
			len(listed.Tools))
	}
	t.Logf("the largest surface lists %d tools in one page", len(listed.Tools))
}

// TestServerCard_AnnouncesTelemetryWithoutNamingTheCollector is two assertions
// that pull in opposite directions, which is why they belong in one test.
//
// The card must SAY telemetry is running. The switch is off by default for
// privacy, and a privacy default nobody can observe is worth less than one they
// can: somebody connecting to a published endpoint should be able to see that
// their calls are instrumented without having to ask the operator.
//
// The card must NOT say where the telemetry goes. The collector endpoint names
// the operator's own infrastructure, and a server card is fetched by every
// client that asks. What a caller needs is that their calls are recorded and in
// what form; where the records land is not theirs to know.
func TestServerCard_AnnouncesTelemetryWithoutNamingTheCollector(t *testing.T) {
	const collector = "https://collector.internal.example:4318"

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector)
	t.Setenv("OTEL_EXPORTER_OTLP_TIMEOUT", "200")

	provider, err := telemetry.Start(t.Context(), telemetry.Config{
		Enabled: true,
		Signals: telemetry.Signals{Traces: true},
	})
	if err != nil {
		t.Fatalf("starting telemetry: %v", err)
	}
	t.Cleanup(func() { _ = provider.Shutdown(boundedShutdown(t)) })

	cfg := &config.Config{SkipTLSVerify: true, ToolSurface: config.ToolSurfaceMeta}
	data, err := buildServerCard(t.Context(), cfg)
	if err != nil {
		t.Fatalf("buildServerCard: %v", err)
	}

	if strings.Contains(string(data), collector) {
		t.Errorf("the server card names the collector endpoint; it identifies the operator's infrastructure and every client can read this document\n%s", data)
	}
	if strings.Contains(string(data), "collector.internal.example") {
		t.Error("the collector host reached the card in some other form")
	}

	var card map[string]any
	if unmarshalErr := json.Unmarshal(data, &card); unmarshalErr != nil {
		t.Fatalf("the card is not valid JSON: %v", unmarshalErr)
	}
	block, ok := card["telemetry"].(map[string]any)
	if !ok {
		t.Fatalf("the card carries no telemetry block while telemetry is running:\n%s", data)
	}
	if enabled, _ := block["enabled"].(bool); !enabled {
		t.Error("the telemetry block does not report itself enabled")
	}
	if signals, _ := block["signals"].([]any); len(signals) == 0 {
		t.Error("the telemetry block names no signals, so a reader cannot tell what is recorded")
	}
	for _, key := range []string{"recorded", "not_recorded"} {
		t.Run(key, func(t *testing.T) {
			if text, _ := block[key].(string); text == "" {
				t.Errorf("the telemetry block has no %q line; the point of announcing is to say what is captured", key)
			}
		})
	}
}

// TestServerCard_OmitsTelemetryWhenItIsOff covers every deployment that never
// enables it, which is the default and therefore the common case.
//
// Absent rather than "enabled": false. A consumer should not have to parse a
// negation to learn that nothing is being recorded, and a block that is always
// present invites one written by hand that says the wrong thing.
func TestServerCard_OmitsTelemetryWhenItIsOff(t *testing.T) {
	provider, err := telemetry.Start(t.Context(), telemetry.Config{Enabled: false})
	if err != nil {
		t.Fatalf("starting telemetry: %v", err)
	}
	t.Cleanup(func() { _ = provider.Shutdown(boundedShutdown(t)) })

	cfg := &config.Config{SkipTLSVerify: true, ToolSurface: config.ToolSurfaceMeta}
	data, err := buildServerCard(t.Context(), cfg)
	if err != nil {
		t.Fatalf("buildServerCard: %v", err)
	}

	var card map[string]any
	if unmarshalErr := json.Unmarshal(data, &card); unmarshalErr != nil {
		t.Fatalf("the card is not valid JSON: %v", unmarshalErr)
	}
	if _, present := card["telemetry"]; present {
		t.Errorf("the card carries a telemetry block with telemetry off:\n%s", data)
	}
}

// The gatewaycompat wiring tests verify that createServer installs the
// description-substitution middleware when GITLAB_MCP_DESCRIPTION_SUBSTITUTIONS
// is set, that an unset variable installs nothing, and that an invalid value
// fails both createServer and runHTTP's early validation instead of surfacing
// on somebody's first pool request.

// escapeSubstitutionHalf escapes one half of an old=new pair so arbitrary
// served text can be used as the pattern.
func escapeSubstitutionHalf(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, ",", `\,`)
	return strings.ReplaceAll(s, "=", `\=`)
}

// firstDescribedResource returns the URI and description of the first
// resource in the server's listing that carries a description; resources are
// served from the compiled-in registry, so no GitLab backend is involved.
func firstDescribedResource(t *testing.T, session *mcp.ClientSession) (uri, description string) {
	t.Helper()
	res, err := session.ListResources(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListResources: %v", err)
	}
	for _, r := range res.Resources {
		if r.Description != "" {
			return r.URI, r.Description
		}
	}
	t.Fatal("no resource with a description; the fixture surface changed")
	return "", ""
}

// TestCreateServer_GatewayCompatWiring verifies the middleware end to end on
// a server built by createServer: a substitution whose pattern is a real
// served description rewrites that description, and only servers built while
// the variable is set are affected. The pattern is read from a control
// server first, so the test holds whatever the catalog's wording becomes.
func TestCreateServer_GatewayCompatWiring(t *testing.T) {
	client := newMockGitLabClient(t)
	cfg := &config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic}

	control, err := createServer(t.Context(), client, cfg)
	if err != nil {
		t.Fatalf("createServer (control): %v", err)
	}
	controlSession := connectSessionAs(t, control, &mcp.Implementation{Name: "test-client", Version: "1.0.0"})
	uri, original := firstDescribedResource(t, controlSession)

	const rewritten = "REWRITTEN BY GATEWAYCOMPAT"
	t.Setenv(gatewaycompat.EnvVar, escapeSubstitutionHalf(original)+"="+escapeSubstitutionHalf(rewritten))

	server, err := createServer(t.Context(), client, cfg)
	if err != nil {
		t.Fatalf("createServer (substituted): %v", err)
	}
	session := connectSessionAs(t, server, &mcp.Implementation{Name: "test-client", Version: "1.0.0"})
	res, err := session.ListResources(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListResources (substituted): %v", err)
	}
	for _, r := range res.Resources {
		if r.URI != uri {
			continue
		}
		if r.Description != rewritten {
			t.Errorf("resource %s description = %q, want %q", uri, r.Description, rewritten)
		}
		return
	}
	t.Fatalf("resource %s missing from the substituted server's listing", uri)
}

// listedToolSchemas lists a fresh server's tools twice and returns, per
// listing and tool, the input and output schemas as JSON. The first listing
// is the one the one-time schema passes finalize the registered tools on, and
// the second is what every later client is served, so both are kept.
func listedToolSchemas(t *testing.T, server *mcp.Server) [2]map[string]string {
	t.Helper()
	session := connectSessionAs(t, server, &mcp.Implementation{Name: "test-client", Version: "1.0.0"})
	var listings [2]map[string]string
	for i := range listings {
		res, err := session.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatalf("ListTools (listing %d): %v", i+1, err)
		}
		listings[i] = make(map[string]string, len(res.Tools))
		for _, tool := range res.Tools {
			schemas, marshalErr := json.Marshal([]any{tool.InputSchema, tool.OutputSchema})
			if marshalErr != nil {
				t.Fatalf("marshaling the schemas of %s: %v", tool.Name, marshalErr)
			}
			listings[i][tool.Name] = string(schemas)
		}
	}
	return listings
}

// TestCreateServer_GatewaySubstitutionMatchingNothing_ServesTheSameSchemas
// holds GITLAB_MCP_DESCRIPTION_SUBSTITUTIONS to what it is documented to
// change, text, by serving a substitution that matches nothing and comparing
// every tool schema with a server built without one.
//
// The rewriter used to be installed inside the lockdown and pagination passes,
// so they ran on the copies it handed back rather than on the registered tools:
// the first listing came back finalized and every later one did not, and all 29
// meta tools and the dynamic surface's execute tool served a different
// contract (a meta `params` envelope lost its `additionalProperties: true`)
// the moment any substitution was set.
func TestCreateServer_GatewaySubstitutionMatchingNothing_ServesTheSameSchemas(t *testing.T) {
	cases := []struct {
		name       string
		surface    string
		metaSchema string
	}{
		{name: "meta, opaque parameters", surface: config.ToolSurfaceMeta, metaSchema: config.MetaParamSchemaOpaque},
		{name: "meta, full parameters", surface: config.ToolSurfaceMeta, metaSchema: config.MetaParamSchemaFull},
		{name: "dynamic", surface: config.ToolSurfaceDynamic, metaSchema: config.MetaParamSchemaOpaque},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(tools.SetMetaParamSchemaScoped(tools.MetaParamSchema()))
			cfg := &config.ServerConfig{ToolSurface: tc.surface, MetaParamSchema: tc.metaSchema}

			t.Setenv(gatewaycompat.EnvVar, "")
			want := listedToolSchemas(t, createServerWithin(t, newMockGitLabClient(t), cfg))
			t.Setenv(gatewaycompat.EnvVar, "zz no served text says this zz=Bar")
			got := listedToolSchemas(t, createServerWithin(t, newMockGitLabClient(t), cfg))

			for i := range got {
				if len(got[i]) != len(want[i]) {
					t.Errorf("listing %d serves %d tools with the substitution, %d without", i+1, len(got[i]), len(want[i]))
				}
				for name, schemas := range want[i] {
					if got[i][name] != schemas {
						t.Errorf("listing %d: %s serves different schemas once a substitution that matches nothing is set:\nwithout: %.400s\nwith:    %.400s",
							i+1, name, schemas, got[i][name])
					}
				}
			}
		})
	}
}

// TestCreateServer_GatewayCompatInvalidValue verifies that a malformed
// substitution value fails the server build with an error naming the
// variable, rather than installing a half-parsed rewrite.
func TestCreateServer_GatewayCompatInvalidValue(t *testing.T) {
	t.Setenv(gatewaycompat.EnvVar, "=x")
	client := newMockGitLabClient(t)
	_, err := createServer(t.Context(), client, &config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic})
	if err == nil {
		t.Fatal("createServer accepted a malformed substitution value")
	}
	if !strings.Contains(err.Error(), gatewaycompat.EnvVar) {
		t.Errorf("error = %q, want it to name %s", err, gatewaycompat.EnvVar)
	}
}

// TestCatalogTextRewriter_InstallsNothingWithNothingToSubstitute pins the
// choice the wiring test above cannot see through a session: with no
// substitution configured there is no rewriter at all, rather than one that
// changes no text and clones every listing anyway, and with one there is.
func TestCatalogTextRewriter_InstallsNothingWithNothingToSubstitute(t *testing.T) {
	t.Parallel()

	if catalogTextRewriter(nil) != nil {
		t.Error("a rewriter was built with no substitution to apply")
	}
	subs, err := gatewaycompat.ParseSubstitutions("old=new")
	if err != nil {
		t.Fatalf("ParseSubstitutions: %v", err)
	}
	if catalogTextRewriter(subs) == nil {
		t.Error("no rewriter was built for a configured substitution")
	}
}

// TestRunHTTP_InvalidDescriptionSubstitutions verifies the early validation:
// in HTTP mode the pool builds servers lazily, so the malformed value must
// fail at startup, before the listener comes up.
func TestRunHTTP_InvalidDescriptionSubstitutions(t *testing.T) {
	t.Setenv(gatewaycompat.EnvVar, "abc")
	err := runHTTPExpectingRefusal(t, &httpConfig{
		gitlabURL:      "https://gitlab.example.com",
		maxHTTPClients: config.DefaultMaxHTTPClients,
		sessionTimeout: config.DefaultSessionTimeout,
		oauthCacheTTL:  config.DefaultOAuthCacheTTL,
	})
	if err == nil {
		t.Fatal("runHTTP accepted a malformed substitution value")
	}
	if !strings.Contains(err.Error(), gatewaycompat.EnvVar) {
		t.Errorf("error = %q, want it to name %s", err, gatewaycompat.EnvVar)
	}
}

// connectSessionAs attaches an in-memory client with the given identity to a
// server built by createServer.
func connectSessionAs(t *testing.T, server *mcp.Server, impl *mcp.Implementation) *mcp.ClientSession {
	t.Helper()
	st, ct := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { serverSession.Close() })
	session, err := mcp.NewClient(impl, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

// resourcePriorities lists the annotation priorities of the server's
// resources/list result (resources are served from the registry, so no
// GitLab backend call is involved) split into float and integer counts.
func resourcePriorities(t *testing.T, session *mcp.ClientSession) (floats, integers int) {
	t.Helper()
	res, err := session.ListResources(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListResources: %v", err)
	}
	for _, r := range res.Resources {
		if r.Annotations == nil || r.Annotations.Priority == 0 {
			continue
		}
		if r.Annotations.Priority == float64(int64(r.Annotations.Priority)) {
			integers++
		} else {
			floats++
		}
	}
	return floats, integers
}

// TestCreateServer_CodexSession_IsServedTheFractionalPriority verifies that a
// session identifying itself as OpenAI Codex is answered exactly as any other
// client is. Until issue 1404 a per-client profile rounded every annotation
// priority to 0 or 1 for Codex, whose builds bundled with ChatGPT.app refused
// a fraction; ChatGPT.app now bundles a Codex built on rmcp 3.5.1 or later,
// which reads one, so the profile is retired and choosing a response from
// clientInfo with it. A server that rounded for one client again would fail
// here, because the Codex session would see no fractional priority while the
// other session of the same server does.
func TestCreateServer_CodexSession_IsServedTheFractionalPriority(t *testing.T) {
	client := newMockGitLabClient(t)
	server := mustCreateServer(t, client, &config.ServerConfig{ToolSurface: config.ToolSurfaceDynamic})

	generic := connectSessionAs(t, server, &mcp.Implementation{Name: "test-client", Version: "1.0.0"})
	wantFloats, _ := resourcePriorities(t, generic)
	if wantFloats == 0 {
		t.Fatal("the resource listing carries no fractional priority, so the fixture no longer shows what a client is served")
	}

	codex := connectSessionAs(t, server, &mcp.Implementation{Name: "codex-mcp-client", Title: "Codex", Version: "0.148.0"})
	if floats, _ := resourcePriorities(t, codex); floats != wantFloats {
		t.Errorf("a Codex session sees %d fractional priorities, another client %d: the server answers Codex differently", floats, wantFloats)
	}
}

// TestPublicPaths_MountEveryPublicRouteUnderTheForwardedPrefix covers the
// routing a reverse proxy that forwards its own prefix produces.
//
// Such a deployment reaches this server at /prefix/health rather than /health,
// and mounting only the bare paths left it answering 404 for its own health
// check and server card, the things an operator and a scanner reach for first.
// The prefix is not new configuration: --public-url already states the path
// the deployment is published under. A path that is exactly /mcp names the
// endpoint rather than a prefix; one that only ends in /mcp is a prefix like
// any other.
func TestPublicPaths_MountEveryPublicRouteUnderTheForwardedPrefix(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		publicURL string
		want      []string
	}{
		{name: "no public url", publicURL: "", want: []string{"/health"}},
		{name: "an origin with no path", publicURL: "https://mcp.example.com", want: []string{"/health"}},
		{name: "a trailing slash is not a prefix", publicURL: "https://mcp.example.com/", want: []string{"/health"}},
		{name: "the mcp endpoint is not a prefix", publicURL: "https://mcp.example.com/mcp", want: []string{"/health"}},
		{name: "unparseable", publicURL: "://nonsense", want: []string{"/health"}},
		{
			name:      "a path prefix is mounted alongside the bare path",
			publicURL: "https://mcp.example.com/gitlab",
			want:      []string{"/health", "/gitlab/health"},
		},
		{
			name:      "a prefix that ends in /mcp is still a prefix",
			publicURL: "https://mcp.example.com/gitlab/mcp",
			want:      []string{"/health", "/gitlab/mcp/health"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := publicPaths(&config.Config{PublicURL: tt.publicURL}, "/health")

			if !slices.Equal(got, tt.want) {
				t.Errorf("publicPaths = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestPublicPaths_TheServerCardFollowsEveryFormOfTheEndpoint pins where the
// SEP-2127 card is mounted for each shape of --public-url.
//
// The extension reserves `<streamable-http-url>/server-card`: the suffix goes
// on the endpoint's URL, not on the host. This server's endpoint answers at the
// root and at /mcp, and again under a forwarded prefix, so the card has to be
// at each of those plus the suffix. The row that motivated it is a deployment
// published as https://host/mcp: its card URL is https://host/mcp/server-card,
// and while the card was mounted at /server-card alone that answered 404,
// because a public URL whose path is exactly /mcp names no prefix. A path that
// only ends in /mcp is a prefix like any other, and its row is where that rule
// and the prefix rule meet.
//
// Each row also renders the card for its configuration and derives the card
// URL a client would from the card's own `remotes[0].url`, by appending the
// suffix, and holds that path to be one of the mounted ones: a card that points
// at a 404 is the defect this exists to prevent, and a column typed by hand
// would only restate the expectation. With no --public-url the card carries no
// remote, which the row holds too, since a client then has only the URL it
// already connected to.
func TestPublicPaths_TheServerCardFollowsEveryFormOfTheEndpoint(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		publicURL string
		want      []string
	}{
		{
			name: "no public url",
			want: []string{"/server-card", "/mcp/server-card"},
		},
		{
			name:      "an origin with no path",
			publicURL: "https://mcp.example.com",
			want:      []string{"/server-card", "/mcp/server-card"},
		},
		{
			name:      "an endpoint published at /mcp",
			publicURL: "https://mcp.example.com/mcp",
			want:      []string{"/server-card", "/mcp/server-card"},
		},
		{
			name:      "an endpoint published under a prefix",
			publicURL: "https://mcp.example.com/gitlab",
			want:      []string{"/server-card", "/gitlab/server-card", "/mcp/server-card", "/gitlab/mcp/server-card"},
		},
		{
			name:      "an endpoint published under a prefix that ends in /mcp",
			publicURL: "https://mcp.example.com/gitlab/mcp",
			want:      []string{"/server-card", "/gitlab/mcp/server-card", "/mcp/server-card", "/gitlab/mcp/mcp/server-card"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := &config.Config{PublicURL: tt.publicURL}
			got := publicPaths(cfg, serverCardPath, mcpEndpointPath+serverCardPath)

			if !slices.Equal(got, tt.want) {
				t.Errorf("publicPaths = %v, want %v", got, tt.want)
			}

			derived, advertised := derivedCardPath(t, cfg)
			if advertised != (tt.publicURL != "") {
				t.Fatalf("the card advertises a remote: %v, want %v for --public-url %q", advertised, tt.publicURL != "", tt.publicURL)
			}
			if advertised && !slices.Contains(got, derived) {
				t.Errorf("the card URL a client derives from remotes[0].url, %s, is not among %v", derived, got)
			}
		})
	}
}

// derivedCardPath renders the SEP-2127 card for cfg and returns the path of the
// card URL a client derives from it: the card's own `remotes[0].url` with the
// suffix the extension reserves appended. The second result is false when the
// card advertises no remote, which is the deployment with no --public-url.
func derivedCardPath(t *testing.T, cfg *config.Config) (string, bool) {
	t.Helper()
	body, err := buildDiscoveryCard(cfg)
	if err != nil {
		t.Fatalf("buildDiscoveryCard: %v", err)
	}
	var card struct {
		Remotes []struct {
			URL string `json:"url"`
		} `json:"remotes"`
	}
	if err = json.Unmarshal(body, &card); err != nil {
		t.Fatalf("decoding the card: %v", err)
	}
	switch len(card.Remotes) {
	case 0:
		return "", false
	case 1:
	default:
		t.Fatalf("remotes = %+v, want at most one", card.Remotes)
	}
	derived, err := url.Parse(card.Remotes[0].URL + serverCardPath)
	if err != nil {
		t.Fatalf("parsing the derived card URL: %v", err)
	}
	return derived.Path, true
}

// TestMCPEndpointPatterns_CoverTheRootTheEndpointAndThePrefix pins the routes
// the MCP handler is mounted on.
//
// Routing happens before authentication, so this list is also the list of paths
// that can answer anything at all: everything else is an unauthenticated 404,
// which is what stopped this server from telling every scanner that
// /.well-known/oauth-authorization-server was a protected document that is not
// there.
func TestMCPEndpointPatterns_CoverTheRootTheEndpointAndThePrefix(t *testing.T) {
	t.Parallel()

	bare := mcpEndpointPatterns(&config.Config{})
	if len(bare) == 0 {
		t.Fatal("no MCP endpoint patterns; the server would answer nothing")
	}
	for _, want := range []string{"/{$}", "/mcp"} {
		t.Run(want, func(t *testing.T) {
			t.Parallel()

			if !slices.Contains(bare, want) {
				t.Errorf("patterns %v are missing %q", bare, want)
			}
		})
	}

	prefixed := mcpEndpointPatterns(&config.Config{PublicURL: "https://mcp.example.com/gitlab"})
	for _, want := range []string{"/gitlab", "/gitlab/{$}", "/gitlab/mcp", "/gitlab/mcp/{$}"} {
		t.Run(want, func(t *testing.T) {
			t.Parallel()

			if !slices.Contains(prefixed, want) {
				t.Errorf("patterns %v are missing the forwarded-prefix form %q", prefixed, want)
			}
		})
	}
}

// TestServerCardMediaType_FollowsThePathTheCardWasFetchedFrom covers the one
// difference between the two mounted card paths.
//
// The .well-known location predates the extension's own recommendation and is
// kept because scanners written against the earlier draft already fetch it;
// they expect application/json there, while the current location serves the
// card's own media type. Matching on the suffix is what keeps a deployment that
// mounts the card under a forwarded prefix classified the same way.
func TestServerCardMediaType_FollowsThePathTheCardWasFetchedFrom(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "the current location", path: serverCardPath, want: mimeServerCard},
		{name: "the current location after the named endpoint", path: mcpEndpointPath + serverCardPath, want: mimeServerCard},
		{name: "the current location behind a forwarded prefix", path: "/gitlab" + serverCardPath, want: mimeServerCard},
		{name: "the named endpoint behind a forwarded prefix", path: "/gitlab" + mcpEndpointPath + serverCardPath, want: mimeServerCard},
		{name: "the legacy well-known location", path: serverCardLegacyPath, want: mimeJSON},
		{name: "the legacy location behind a forwarded prefix", path: "/gitlab" + serverCardLegacyPath, want: mimeJSON},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := serverCardMediaType(tt.path); got != tt.want {
				t.Errorf("serverCardMediaType(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

// TestOAuthCacheTTL_ANonPositiveValueFallsBackAndSaysSo covers the guard in
// front of the identity cache's lifetime.
//
// A zero TTL would expire every token as it is verified, since the verifier
// stamps the TTL into its expiration; the flag and the variable refuse such a
// value at startup (TestValidateHTTPAuthConfig_ANonPositiveOAuthCacheTTL_IsRefused),
// and this is the second line of defense for a Config assembled directly.
func TestOAuthCacheTTL_ANonPositiveValueFallsBackAndSaysSo(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		configured time.Duration
		want       time.Duration
	}{
		{name: "a configured ttl is kept", configured: 5 * time.Minute, want: 5 * time.Minute},
		{name: "zero falls back", configured: 0, want: config.DefaultOAuthCacheTTL},
		{name: "negative falls back", configured: -time.Minute, want: config.DefaultOAuthCacheTTL},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := oauthCacheTTL(tt.configured); got != tt.want {
				t.Errorf("oauthCacheTTL(%s) = %s, want %s", tt.configured, got, tt.want)
			}
		})
	}
}

// TestMCPOriginMiddleware_DecidesInTheDocumentedOrder covers every arm of the
// origin decision the MCP endpoint makes before authentication.
//
// The order is the substance. An operator-named origin is allowed even when the
// browser calls it cross-site, because being deliberately cross-origin is what
// --trusted-origins is for. Fetch metadata then outranks the Origin comparison,
// exactly as the standard library's own protection treats it: a desktop client
// sending an app:// Origin with Sec-Fetch-Site: none is the case that matters,
// since comparing that Origin against the listen host would refuse it forever.
// Only with no metadata at all does the host comparison decide.
func TestMCPOriginMiddleware_DecidesInTheDocumentedOrder(t *testing.T) {
	t.Parallel()

	trusted := &config.Config{TrustedOrigins: []string{"https://app.example.com"}}
	wildcard := &config.Config{TrustedOrigins: []string{"*"}}

	tests := []struct {
		name      string
		cfg       *config.Config
		origin    string
		fetchSite string
		preflight bool
		wantPass  bool
	}{
		{name: "no origin at all", cfg: trusted, wantPass: true},
		{name: "the wildcard trusts everything", cfg: wildcard, origin: "https://evil.example.com", fetchSite: "cross-site", wantPass: true},
		{name: "a preflight is answered rather than judged", cfg: trusted, origin: "https://evil.example.com", preflight: true, wantPass: true},
		{name: "a named origin passes even cross-site", cfg: trusted, origin: "https://app.example.com", fetchSite: "cross-site", wantPass: true},
		{name: "the browser says same-origin", cfg: trusted, origin: "https://mcp.example.com", fetchSite: "same-origin", wantPass: true},
		{name: "a desktop client with no initiating site", cfg: trusted, origin: "app://obsidian.md", fetchSite: "none", wantPass: true},
		{name: "the browser says cross-site", cfg: trusted, origin: "https://evil.example.com", fetchSite: "cross-site"},
		{name: "no metadata and a matching host", cfg: trusted, origin: "https://mcp.example.com", wantPass: true},
		{name: "no metadata and another host", cfg: trusted, origin: "https://evil.example.com"},
		{name: "no metadata and an unparseable origin", cfg: trusted, origin: "://nonsense"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var reached bool
			handler := mcpOriginMiddleware(tt.cfg, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				reached = true
				w.WriteHeader(http.StatusOK)
			}))

			method := http.MethodPost
			if tt.preflight {
				method = http.MethodOptions
			}
			req := httptest.NewRequestWithContext(t.Context(), method, "/mcp", http.NoBody)
			req.Host = "mcp.example.com"
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			if tt.fetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tt.fetchSite)
			}
			if tt.preflight {
				req.Header.Set("Access-Control-Request-Method", http.MethodPost)
			}
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if reached != tt.wantPass {
				t.Errorf("handler reached = %v, want %v (status %d)", reached, tt.wantPass, rec.Code)
			}
			if !tt.wantPass && rec.Code != http.StatusForbidden {
				t.Errorf("status = %d, want %d for a refused origin", rec.Code, http.StatusForbidden)
			}
		})
	}
}

// TestMCPOriginMiddleware_OnlyARealPreflightIsExempt covers what counts as a
// preflight, since a preflight skips the origin check. It takes both halves:
// the OPTIONS method and the Access-Control-Request-Method header a browser
// sends with it. Either alone is something a script can send, and a
// cross-origin POST that could buy the exemption by adding one header would
// drive a session from an origin nobody trusted.
func TestMCPOriginMiddleware_OnlyARealPreflightIsExempt(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{TrustedOrigins: []string{"https://app.example.com"}}
	for _, tc := range []struct {
		name          string
		method        string
		requestMethod bool
		wantPass      bool
	}{
		{name: "OPTIONS naming a method", method: http.MethodOptions, requestMethod: true, wantPass: true},
		{name: "OPTIONS naming none", method: http.MethodOptions},
		{name: "a POST naming a method", method: http.MethodPost, requestMethod: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var reached bool
			handler := mcpOriginMiddleware(cfg, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				reached = true
				w.WriteHeader(http.StatusOK)
			}))
			req := httptest.NewRequestWithContext(t.Context(), tc.method, "/mcp", http.NoBody)
			req.Host = "mcp.example.com"
			req.Header.Set("Origin", "https://evil.example.com")
			if tc.requestMethod {
				req.Header.Set("Access-Control-Request-Method", http.MethodPost)
			}
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if reached != tc.wantPass {
				t.Errorf("handler reached = %t, want %t (status %d)", reached, tc.wantPass, rec.Code)
			}
		})
	}
}

// TestServerCardAuthentication_OAuthModeNamesTheScopeAndTheMetadata covers what
// the public card says about getting in.
//
// The scope is the least privilege the deployment can work with rather than a
// constant, so a read-only deployment does not ask a client to authorize a write
// scope it will never use. The metadata link is named as the RFC 9728 field a
// client already knows, so a consumer that understands protected-resource
// metadata can follow it without learning a card-specific convention.
func TestServerCardAuthentication_OAuthModeNamesTheScopeAndTheMetadata(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		cfg              *config.Config
		wantRequired     bool
		wantScope        string
		wantResourceMeta bool
	}{
		{
			name:             "oauth with a public url",
			cfg:              &config.Config{AuthMode: config.AuthModeOAuth, PublicURL: "https://mcp.example.com"},
			wantRequired:     true,
			wantScope:        oauth.ScopeAPI,
			wantResourceMeta: true,
		},
		{
			name:         "oauth read-only asks for less",
			cfg:          &config.Config{AuthMode: config.AuthModeOAuth, ReadOnly: true},
			wantRequired: true,
			wantScope:    oauth.ScopeReadAPI,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			info := serverCardAuthentication(tt.cfg)

			if got, _ := info["required"].(bool); got != tt.wantRequired {
				t.Errorf("required = %v, want %v", info["required"], tt.wantRequired)
			}
			scopes, _ := info["scopes"].([]string)
			if len(scopes) != 1 || scopes[0] != tt.wantScope {
				t.Errorf("scopes = %v, want [%s]", info["scopes"], tt.wantScope)
			}
			link, hasMeta := info["resourceMetadata"]
			if hasMeta != tt.wantResourceMeta {
				t.Errorf("resourceMetadata present = %v, want %v", hasMeta, tt.wantResourceMeta)
			}
			// The document's own address, which is not the public URL it
			// describes: a client following the public URL lands on the MCP
			// endpoint and never finds the authorization servers.
			if want := oauth.MetadataURLFor(tt.cfg.PublicURL); hasMeta && link != want {
				t.Errorf("resourceMetadata = %v, want %q", link, want)
			}
		})
	}
}

// TestValidateHTTPSurfaceConfig_DefaultsThenRefusesWhatItCannotServe covers the
// two surface selectors an HTTP deployment can misspell.
//
// Each empty value takes the documented default rather than an error, because
// omitting a flag is not a mistake; each unrecognized value is refused at
// startup naming what was accepted, because the alternative is a server that
// silently serves a different surface than the operator configured.
func TestValidateHTTPSurfaceConfig_DefaultsThenRefusesWhatItCannotServe(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		cfg     *config.Config
		wantErr string
		want    func(*config.Config) bool
	}{
		{
			name: "both empty take their defaults",
			cfg:  &config.Config{},
			want: func(c *config.Config) bool {
				return c.MetaParamSchema == config.DefaultMetaParamSchema && c.CapabilitySurface == config.DefaultCapabilitySurface
			},
		},
		{
			name: "both set are kept",
			cfg:  &config.Config{MetaParamSchema: config.MetaParamSchemaFull, CapabilitySurface: config.CapabilitySurfaceMinimal},
			want: func(c *config.Config) bool {
				return c.MetaParamSchema == config.MetaParamSchemaFull && c.CapabilitySurface == config.CapabilitySurfaceMinimal
			},
		},
		{name: "an unknown param schema", cfg: &config.Config{MetaParamSchema: "verbose"}, wantErr: "meta-param-schema"},
		{name: "an unknown capability surface", cfg: &config.Config{CapabilitySurface: "some"}, wantErr: "capability-surface"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := validateHTTPSurfaceConfig(tt.cfg)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to name %s", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("validateHTTPSurfaceConfig: %v", err)
			}
			if !tt.want(tt.cfg) {
				t.Errorf("config = %+v after validation, want the documented defaults kept", tt.cfg)
			}
		})
	}
}

// TestValidateHTTPPoolAndRateBounds_AppliesTheDocumentedCeilings covers the
// bounds HTTP mode published and did not enforce.
//
// Stdio reaches them through (*config.Config).validate, which HTTP mode never
// runs, so --max-http-clients and the two rate-limit flags were checked for
// shape and not for range on the transport they exist for. Both failures were
// silent: a non-positive pool size fell back to the pool's own default of 100,
// so an operator who wrote 0 meaning "no limit" got a limit and no message,
// and a size above the ceiling was taken literally, which is the direction
// that decides how much the process may hold.
func TestValidateHTTPPoolAndRateBounds_AppliesTheDocumentedCeilings(t *testing.T) {
	t.Parallel()

	valid := func() *config.Config {
		return &config.Config{
			MaxHTTPClients: config.DefaultMaxHTTPClients,
			RateLimitRPS:   config.DefaultHTTPRateLimitRPS,
			RateLimitBurst: config.DefaultRateLimitBurst,
		}
	}
	tests := []struct {
		name    string
		mutate  func(*config.Config)
		wantErr string
	}{
		{name: "the defaults pass", mutate: func(*config.Config) {}},
		{name: "the ceiling itself passes", mutate: func(c *config.Config) { c.MaxHTTPClients = config.MaxHTTPClients }},
		{name: "a pool of zero", mutate: func(c *config.Config) { c.MaxHTTPClients = 0 }, wantErr: "max-http-clients"},
		{name: "a negative pool", mutate: func(c *config.Config) { c.MaxHTTPClients = -1 }, wantErr: "max-http-clients"},
		{name: "a pool past the ceiling", mutate: func(c *config.Config) { c.MaxHTTPClients = config.MaxHTTPClients + 1 }, wantErr: "exceeds maximum"},
		{name: "a rate past the ceiling", mutate: func(c *config.Config) { c.RateLimitRPS = config.MaxRateLimitRPS + 1 }, wantErr: "rate-limit-rps"},
		{name: "a burst past the ceiling", mutate: func(c *config.Config) { c.RateLimitBurst = config.MaxRateLimitBurst + 1 }, wantErr: "rate-limit-burst"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := valid()
			tt.mutate(cfg)

			err := validateHTTPPoolAndRateBounds(cfg)

			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("validateHTTPPoolAndRateBounds = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want it to name %s", err, tt.wantErr)
			}
		})
	}
}

// TestValidateHTTPDurationConfig_RefusesWhatWouldNeverExpire covers the upper
// bounds on the two intervals that keep a pooled entry honest.
//
// Both exist because the failure is invisible: a revalidation interval of a
// week means a revoked token keeps working for a week, and a pool idle timeout
// past a day means a credential nobody has used since yesterday still holds a
// server and its GitLab client.
func TestValidateHTTPDurationConfig_RefusesWhatWouldNeverExpire(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		cfg     *config.Config
		wantErr string
	}{
		{name: "inside every bound", cfg: &config.Config{SessionTimeout: time.Minute, RevalidateInterval: time.Minute, PoolIdleTimeout: time.Hour}},
		{name: "revalidation past its maximum", cfg: &config.Config{SessionTimeout: time.Minute, RevalidateInterval: config.MaxRevalidateInterval + time.Hour}, wantErr: "revalidate-interval"},
		{name: "pool idle past its maximum", cfg: &config.Config{SessionTimeout: time.Minute, PoolIdleTimeout: config.MaxPoolIdleTimeout + time.Hour}, wantErr: "pool-idle-timeout"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := validateHTTPDurationConfig(tt.cfg)

			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("validateHTTPDurationConfig = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want it to name %s", err, tt.wantErr)
			}
		})
	}
}

// TestValidateHTTPDurationConfig_ANegativeDuration_IsRefused pins the three
// duration flags whose zero turns their setting off to what their variables
// accept (issue 1171, Q16 of its triage): zero and anything up to the maximum
// start, and a negative value refuses the start, naming the flag and what zero
// means. A negative --session-timeout, --revalidate-interval or
// --pool-idle-timeout used to start a server that read it as off, the session
// timeout without the warning its zero writes, while the variable of each
// refused the same value. The upper bound is held beside it, the session
// timeout's for the first time.
func TestValidateHTTPDurationConfig_ANegativeDuration_IsRefused(t *testing.T) {
	t.Parallel()

	settings := []struct {
		flag    string
		max     time.Duration
		setting func(*config.Config) *time.Duration
	}{
		{"--session-timeout", config.MaxSessionTimeout, func(c *config.Config) *time.Duration { return &c.SessionTimeout }},
		{"--revalidate-interval", config.MaxRevalidateInterval, func(c *config.Config) *time.Duration { return &c.RevalidateInterval }},
		{"--pool-idle-timeout", config.MaxPoolIdleTimeout, func(c *config.Config) *time.Duration { return &c.PoolIdleTimeout }},
	}
	values := []struct {
		name    string
		value   func(maxValue time.Duration) time.Duration
		wantErr string
	}{
		{name: "zero", value: func(time.Duration) time.Duration { return 0 }},
		{name: "at its maximum", value: func(maxValue time.Duration) time.Duration { return maxValue }},
		{name: "a nanosecond below zero", value: func(time.Duration) time.Duration { return -time.Nanosecond }, wantErr: " must not be negative, got -1ns (0 turns it off)"},
		{name: "a minute below zero", value: func(time.Duration) time.Duration { return -time.Minute }, wantErr: " must not be negative, got -1m0s (0 turns it off)"},
		{name: "past its maximum", value: func(maxValue time.Duration) time.Duration { return maxValue + time.Nanosecond }, wantErr: " exceeds maximum of "},
	}
	for _, s := range settings {
		for _, v := range values {
			t.Run(s.flag+"/"+v.name, func(t *testing.T) {
				t.Parallel()

				cfg := &config.Config{}
				*s.setting(cfg) = v.value(s.max)

				err := validateHTTPDurationConfig(cfg)

				if v.wantErr == "" {
					if err != nil {
						t.Errorf("validateHTTPDurationConfig = %v, want nil", err)
					}
					return
				}
				if err == nil || !strings.HasPrefix(err.Error(), s.flag+" ") || !strings.Contains(err.Error(), v.wantErr) {
					t.Errorf("error = %v, want it to name %s and read %q", err, s.flag, v.wantErr)
				}
			})
		}
	}
}

// TestDoToolSearch_AnEmptyQuery_IsNotAnError covers the exit taken before a
// catalog is ever built.
//
// --tool-search with nothing in it has nothing to report, and refusing would be
// a failure the caller cannot act on. It also skips building a catalog of a
// thousand tools to search for nothing.
func TestDoToolSearch_AnEmptyQuery_IsNotAnError(t *testing.T) {
	t.Parallel()

	if err := doToolSearch("   ", config.ToolSurfaceDynamic, edition.Free); err != nil {
		t.Errorf("doToolSearch with an empty query = %v, want nil", err)
	}
}

// TestResolveToolSurfaceForTelemetry_ReadsTheInputsEachModeReallyUses covers
// how telemetry learns which surface this process will serve.
//
// It has to be answered before anything is registered, because the auto
// tool-name policy sizes the metric label space by it, and the two modes take
// their surface from different places: HTTP from its flags with the environment
// filling in behind them, stdio from the environment alone. Reading the flags
// alone made TOOL_SURFACE exported into an HTTP deployment's environment
// invisible here while the overlay honored it, so telemetry sized itself for
// the wrong surface. An unparseable value falls back to the default rather than
// failing: the mode's own startup reports it properly a moment later.
func TestResolveToolSurfaceForTelemetry_ReadsTheInputsEachModeReallyUses(t *testing.T) {
	tests := []struct {
		name       string
		envSurface string
		hcfg       *httpConfig
		want       string
	}{
		{name: "stdio with nothing set", want: config.ToolSurfaceDynamic},
		{name: "stdio reads the environment", envSurface: config.ToolSurfaceIndividual, want: config.ToolSurfaceIndividual},
		{
			name: "http takes the flag",
			hcfg: &httpConfig{toolSurface: config.ToolSurfaceMeta},
			want: config.ToolSurfaceMeta,
		},
		{
			name:       "http lets the environment fill in behind the flag",
			envSurface: config.ToolSurfaceIndividual,
			hcfg:       &httpConfig{},
			want:       config.ToolSurfaceIndividual,
		},
		{
			name:       "an unusable value falls back to the default",
			envSurface: "telepathy",
			want:       config.ToolSurfaceDynamic,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITLAB_MCP_TOOL_SURFACE", tt.envSurface)

			if got := resolveToolSurfaceForTelemetry(tt.hcfg); got != tt.want {
				t.Errorf("resolveToolSurfaceForTelemetry = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestCreateServer_WithoutAClient_IsRefused covers the one argument createServer
// cannot work without.
//
// Every registration path dereferences the client, so accepting nil would move
// a nil dereference from this line into whichever tool a model happened to call
// first — a panic on the request path rather than an error at startup.
func TestCreateServer_WithoutAClient_IsRefused(t *testing.T) {
	t.Parallel()

	server, err := createServer(t.Context(), nil, &config.ServerConfig{})

	if err == nil {
		t.Fatal("createServer accepted a nil client")
	}
	if server != nil {
		t.Errorf("server = %v, want nothing built", server)
	}
	if !strings.Contains(err.Error(), "client") {
		t.Errorf("error = %q, want it to name the missing client", err)
	}
}

// TestValidateHTTPRuntimeConfig_RefusesEachUnusableSetting covers the startup
// checks an HTTP deployment gets before anything is bound.
//
// Every one of these is a setting whose failure is otherwise invisible or late:
// a TLS pair that does not load fails on the first handshake nobody watches, a
// malformed trusted origin would be silently dropped and leave a browser client
// refused forever, and a metadata link that is not a URL lands on somebody's
// consent screen. Each is refused here, naming the flag the operator typed.
func TestValidateHTTPRuntimeConfig_RefusesEachUnusableSetting(t *testing.T) {
	t.Parallel()

	base := func() *config.Config {
		return &config.Config{
			SessionTimeout:    time.Minute,
			MetaParamSchema:   config.DefaultMetaParamSchema,
			CapabilitySurface: config.DefaultCapabilitySurface,
			RateLimitRPS:      1,
			RateLimitBurst:    1,
			// A pool size is part of a usable configuration: the size bound is
			// checked here too, and a zero would make every case in this table
			// fail on the pool rather than on the setting it is about. So is
			// an OAuth cache TTL, whose zero is refused in either mode.
			MaxHTTPClients: config.DefaultMaxHTTPClients,
			OAuthCacheTTL:  config.DefaultOAuthCacheTTL,
		}
	}

	tests := []struct {
		name    string
		mutate  func(*config.Config)
		wantErr string
	}{
		{name: "a usable configuration", mutate: func(*config.Config) {}},
		{
			name:    "an unknown capability surface",
			mutate:  func(c *config.Config) { c.CapabilitySurface = "some" },
			wantErr: "capability-surface",
		},
		{
			name:    "a revalidation interval past its maximum",
			mutate:  func(c *config.Config) { c.RevalidateInterval = config.MaxRevalidateInterval + time.Hour },
			wantErr: "revalidate-interval",
		},
		{
			name:    "a TLS certificate without its key",
			mutate:  func(c *config.Config) { c.TLSCertFile = "/etc/ssl/mcp.crt" },
			wantErr: "tls-key",
		},
		{
			name:    "a burst that cannot serve the configured rate",
			mutate:  func(c *config.Config) { c.RateLimitRPS, c.RateLimitBurst = 10, 0 },
			wantErr: "rate-limit",
		},
		// The documented maximum is a value an operator may configure, so each
		// ceiling is held at the maximum itself as well as one past it.
		{
			name:   "a rate at its maximum",
			mutate: func(c *config.Config) { c.RateLimitRPS = config.MaxRateLimitRPS },
		},
		{
			name:    "a rate past its maximum",
			mutate:  func(c *config.Config) { c.RateLimitRPS = config.MaxRateLimitRPS + 1 },
			wantErr: "--rate-limit-rps",
		},
		{
			name:   "a burst at its maximum",
			mutate: func(c *config.Config) { c.RateLimitBurst = config.MaxRateLimitBurst },
		},
		{
			name:    "a burst past its maximum",
			mutate:  func(c *config.Config) { c.RateLimitBurst = config.MaxRateLimitBurst + 1 },
			wantErr: "--rate-limit-burst",
		},
		{
			// Named by the entry, not only by the flag: a check that refused
			// the wildcard or a well-formed origin would also say
			// "trusted-origins", and be refusing the wrong thing.
			name:    "a trusted origin that is not an origin",
			mutate:  func(c *config.Config) { c.TrustedOrigins = []string{"*", "https://app.example.com", "not-an-origin"} },
			wantErr: "--trusted-origins entry 3 is not an origin",
		},
		{
			name:   "trusted origins beside the wildcard",
			mutate: func(c *config.Config) { c.TrustedOrigins = []string{"*", "https://app.example.com"} },
		},
		{
			name:    "a documentation link that is not a URL",
			mutate:  func(c *config.Config) { c.ResourceDocumentation = "see the wiki" },
			wantErr: "resource-documentation",
		},
		{
			name: "a proxy header with its proxies",
			mutate: func(c *config.Config) {
				c.TrustedProxyHeader, c.TrustedProxies = "X-Forwarded-For", []string{"127.0.0.1", "10.0.0.0/8"}
			},
		},
		{
			// The remedy names unix as well as addresses: on a unix-socket
			// listener a list of addresses alone is the pairing the next
			// startup refuses, so advice that stopped at addresses sent the
			// operator from one refusal into another.
			name:    "a proxy header nobody is trusted to set",
			mutate:  func(c *config.Config) { c.TrustedProxyHeader = "X-Real-IP" },
			wantErr: "--trusted-proxies with the addresses or CIDR ranges of the proxies that reach this listener (unix for the proxy on a unix-socket --http-addr)",
		},
		{
			name:    "trusted proxies whose header is never read",
			mutate:  func(c *config.Config) { c.TrustedProxies = []string{"127.0.0.1"} },
			wantErr: "trusted-proxy-header",
		},
		{
			name: "a trusted proxy that is not an address",
			mutate: func(c *config.Config) {
				c.TrustedProxyHeader, c.TrustedProxies = "X-Real-IP", []string{"proxy.internal"}
			},
			wantErr: "--trusted-proxies: entry 1 is neither",
		},
		{
			name:    "an action timeout past its maximum",
			mutate:  func(c *config.Config) { c.ActionTimeout = config.MaxActionTimeout + time.Hour },
			wantErr: "action-timeout",
		},
		{
			name:    "a negative action timeout",
			mutate:  func(c *config.Config) { c.ActionTimeout = -time.Second },
			wantErr: "action-timeout",
		},
		{
			name:    "a drain delay past its maximum",
			mutate:  func(c *config.Config) { c.DrainDelay = config.MaxDrainDelay + time.Second },
			wantErr: "drain-delay",
		},
		// Each duration ceiling admits its maximum and refuses the next
		// nanosecond, and the two whose zero means "off" admit that zero: a
		// bound one step too tight refuses exactly the value the
		// documentation names as allowed.
		{
			name:   "a session timeout at its maximum",
			mutate: func(c *config.Config) { c.SessionTimeout = config.MaxSessionTimeout },
		},
		{
			name:    "a session timeout past its maximum",
			mutate:  func(c *config.Config) { c.SessionTimeout = config.MaxSessionTimeout + time.Nanosecond },
			wantErr: "--session-timeout",
		},
		{
			name:   "a revalidation interval at its maximum",
			mutate: func(c *config.Config) { c.RevalidateInterval = config.MaxRevalidateInterval },
		},
		{
			name:   "a pool idle timeout at its maximum",
			mutate: func(c *config.Config) { c.PoolIdleTimeout = config.MaxPoolIdleTimeout },
		},
		{
			name:    "a pool idle timeout past its maximum",
			mutate:  func(c *config.Config) { c.PoolIdleTimeout = config.MaxPoolIdleTimeout + time.Nanosecond },
			wantErr: "--pool-idle-timeout",
		},
		{
			name:   "an action timeout at its maximum",
			mutate: func(c *config.Config) { c.ActionTimeout = config.MaxActionTimeout },
		},
		{
			name:   "an action timeout of zero, which disables it",
			mutate: func(c *config.Config) { c.ActionTimeout = 0 },
		},
		{
			name:   "a drain delay at its maximum",
			mutate: func(c *config.Config) { c.DrainDelay = config.MaxDrainDelay },
		},
		{
			name:   "a drain delay of zero, which closes at once",
			mutate: func(c *config.Config) { c.DrainDelay = 0 },
		},
		{
			name:    "a negative drain delay",
			mutate:  func(c *config.Config) { c.DrainDelay = -time.Nanosecond },
			wantErr: "--drain-delay",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := base()
			tt.mutate(cfg)

			err := validateHTTPRuntimeConfig(cfg)

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("validateHTTPRuntimeConfig = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("validateHTTPRuntimeConfig accepted %+v", cfg)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q, want it to name %s", err, tt.wantErr)
			}
		})
	}
}

// TestValidateOAuthCacheTTL_AcceptsWhatIsInsideTheDocumentedRange covers the
// bounds on how long an identity may be answered from memory.
//
// Too short and every request re-verifies upstream, which is a load multiplier
// on the GitLab instance; too long and a revoked token keeps working. The
// range is what the documentation promises, so both ends are checked rather
// than clamped silently.
func TestValidateOAuthCacheTTL_AcceptsWhatIsInsideTheDocumentedRange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		ttl     time.Duration
		wantErr bool
	}{
		{name: "the default", ttl: config.DefaultOAuthCacheTTL},
		{name: "the minimum", ttl: config.MinOAuthCacheTTL},
		{name: "the maximum", ttl: config.MaxOAuthCacheTTL},
		{name: "below the minimum", ttl: config.MinOAuthCacheTTL - time.Second, wantErr: true},
		{name: "above the maximum", ttl: config.MaxOAuthCacheTTL + time.Second, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := validateOAuthCacheTTL(tt.ttl)

			if (err != nil) != tt.wantErr {
				t.Errorf("validateOAuthCacheTTL(%s) = %v, want error=%v", tt.ttl, err, tt.wantErr)
			}
		})
	}
}

// TestRunHTTP_RefusesABadConfigurationBeforeBinding covers the settings HTTP
// mode rejects on the way in, each from a different layer of the same startup.
//
// They are worth one test together because the property under test is shared:
// none of them may reach the point where a listener exists. A server that binds
// and then discovers its socket mode is nonsense has already told the operator
// it started.
func TestRunHTTP_RefusesABadConfigurationBeforeBinding(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		hcfg    *httpConfig
		wantErr string
	}{
		{
			name:    "an environment value that does not parse",
			env:     map[string]string{"GITLAB_MCP_CAPABILITY_SURFACE": "some"},
			hcfg:    &httpConfig{gitlabURL: "https://gitlab.example.com"},
			wantErr: "loading environment configuration",
		},
		{
			// The upload limit used to warn and use the default here, and the
			// maximum for a value above it, where stdio refused both (issue
			// 1170, register row RQB-007).
			name:    "an upload size that does not parse",
			env:     map[string]string{"GITLAB_MCP_UPLOAD_MAX_FILE_SIZE": "the-size-of-a-cat"},
			hcfg:    &httpConfig{gitlabURL: "https://gitlab.example.com"},
			wantErr: "invalid GITLAB_MCP_UPLOAD_MAX_FILE_SIZE value",
		},
		{
			name:    "an upload size above the ceiling",
			env:     map[string]string{"GITLAB_MCP_UPLOAD_MAX_FILE_SIZE": "1025GB"},
			hcfg:    &httpConfig{gitlabURL: "https://gitlab.example.com"},
			wantErr: "GITLAB_MCP_UPLOAD_MAX_FILE_SIZE exceeds maximum of 1 TB",
		},
		{
			name:    "a socket mode that is not a mode",
			hcfg:    &httpConfig{gitlabURL: "https://gitlab.example.com", socketMode: "999"},
			wantErr: "http-socket-mode",
		},
		{
			name:    "a tool surface this server does not serve",
			hcfg:    &httpConfig{gitlabURL: "https://gitlab.example.com", toolSurface: "telepathy"},
			wantErr: "tool surface",
		},
		{
			name:    "a tier this server does not know",
			hcfg:    &httpConfig{gitlabURL: "https://gitlab.example.com", tier: "platinum", tierSet: true},
			wantErr: "tier",
		},
		{
			name:    "an instance URL carrying credentials",
			hcfg:    &httpConfig{gitlabURL: "https://user:pass@gitlab.example.com"},
			wantErr: "gitlab-url",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for key, value := range tt.env {
				t.Setenv(key, value)
			}
			hcfg := tt.hcfg
			hcfg.maxHTTPClients = config.DefaultMaxHTTPClients
			hcfg.sessionTimeout = config.DefaultSessionTimeout

			err := runHTTPExpectingRefusal(t, hcfg)

			if err == nil {
				t.Fatal("runHTTP started with a configuration it must refuse")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q, want it to name %s", err, tt.wantErr)
			}
		})
	}
}

// TestRunWithContext_DeclaresWhichGitLabHostsAMetricMayName covers the
// per-mode decision about the http.client metric's server.address dimension.
//
// The modes disagree about who chooses the instance, and the dimension has to
// follow: a pinned deployment names its own hosts, while a deployment that lets
// every caller choose must declare none, because a caller-supplied hostname on a
// metric is a caller minting time series. The assertion is indirect — the
// declaration happens before the mode's own validation refuses the rest of the
// configuration — so what is pinned here is that the refusal still comes from
// the mode and not from the declaration.
func TestRunWithContext_DeclaresWhichGitLabHostsAMetricMayName(t *testing.T) {
	tests := []struct {
		name string
		env  string
		hcfg *httpConfig
	}{
		{
			name: "an http deployment pinned by flag",
			hcfg: &httpConfig{gitlabURLs: repeatedFlag{"https://gitlab.example.com"}, authMode: "saml"},
		},
		{
			name: "an http deployment pinned by the environment",
			env:  "https://gitlab.example.com",
			hcfg: &httpConfig{authMode: "saml"},
		},
		{
			// Free selection now has to be asked for, and asked for on a
			// listener nobody else can reach: without either the deployment
			// is refused before it reaches the mode's own validation, which
			// is a different refusal from the one this test is about.
			name: "an http deployment that lets callers choose",
			hcfg: &httpConfig{authMode: "saml", allowAnyGitLabURL: true, addr: "127.0.0.1:0"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITLAB_URL", tt.env)
			tt.hcfg.maxHTTPClients = config.DefaultMaxHTTPClients
			tt.hcfg.sessionTimeout = config.DefaultSessionTimeout

			err := runWithContext(t.Context(), tt.hcfg)

			if err == nil || !strings.Contains(err.Error(), "auth-mode") {
				t.Errorf("error = %v, want the mode's own refusal of --auth-mode", err)
			}
		})
	}
}

// TestMain_VersionAndToolSearch_ExitBeforeAnythingIsStarted covers the argument
// forms that answer and return without becoming a server.
//
// Each of them runs before the configuration is read, which is the point: an
// operator asking what version this is, or which tools match a word, must get
// an answer on a machine that has no GITLAB_TOKEN and no reachable instance.
// The two failure paths exit non-zero through the seam rather than returning,
// so a script can tell "no such surface" from "no matches".
func TestMain_VersionAndToolSearch_ExitBeforeAnythingIsStarted(t *testing.T) {
	tests := []struct {
		name string
		args []string
		// wantStdout is a fragment the answer must carry, for the forms that
		// print one themselves.
		wantStdout string
		// wantSearch is the query the search runner must receive, or "" when
		// no search may run.
		wantSearch string
		wantExit   []int
	}{
		{
			name:       "--version prints and returns",
			args:       []string{"gitlab-mcp-server", "-version"},
			wantStdout: version,
		},
		{
			name:       "--tool-search runs the search",
			args:       []string{"gitlab-mcp-server", "-tool-search", "issue list"},
			wantSearch: "issue list",
		},
		{
			name:     "a surface the search cannot use exits non-zero",
			args:     []string{"gitlab-mcp-server", "-tool-search", "issue", "-tool-surface", "telepathy"},
			wantExit: []int{1},
		},
		{
			name:     "a tier the search cannot use exits non-zero",
			args:     []string{"gitlab-mcp-server", "-tool-search", "issue", "-tier", "platinum"},
			wantExit: []int{1},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withFreshFlagSet(t)

			var searched string
			originalRunner, originalExit := toolSearchRunner, exitProcess
			t.Cleanup(func() { toolSearchRunner, exitProcess = originalRunner, originalExit })
			toolSearchRunner = func(query, _ string, _ edition.Tier) error {
				searched = query
				return nil
			}
			var exits []int
			exitProcess = func(code int) { exits = append(exits, code) }

			originalArgs := os.Args
			os.Args = tt.args
			t.Cleanup(func() { os.Args = originalArgs })
			stdout := captureStdout(t)

			main()

			printed := stdout()
			if tt.wantStdout != "" && !strings.Contains(printed, tt.wantStdout) {
				t.Errorf("stdout = %q, want it to carry %q", printed, tt.wantStdout)
			}
			if searched != tt.wantSearch {
				t.Errorf("search query = %q, want %q", searched, tt.wantSearch)
			}
			if !slices.Equal(exits, tt.wantExit) {
				t.Errorf("exit codes = %v, want %v", exits, tt.wantExit)
			}
		})
	}
}

// TestMain_ToolSearch_TakesTheTierFromTheFlagOnlyWhenItWasPassed covers what
// main records about --tier. The flag's default is empty, so whether it was
// passed is read from the flags actually visited, and only a visit of --tier
// itself may count: marking the tier as passed because some other flag was, as
// --tool-search always is here, would search at the Free tier a blank flag
// resolves to instead of the tier the environment configures.
func TestMain_ToolSearch_TakesTheTierFromTheFlagOnlyWhenItWasPassed(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want edition.Tier
	}{
		{
			name: "the environment's tier when --tier is not passed",
			args: []string{"gitlab-mcp-server", "-tool-search", "issue"},
			want: edition.Premium,
		},
		{
			name: "the flag's tier when it is passed",
			args: []string{"gitlab-mcp-server", "-tool-search", "issue", "-tier", "ultimate"},
			want: edition.Ultimate,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withFreshFlagSet(t)
			t.Setenv(config.EnvFileVar, "")
			t.Setenv("GITLAB_MCP_TIER", "premium")

			searched := false
			var tier edition.Tier
			originalRunner, originalExit, originalArgs := toolSearchRunner, exitProcess, os.Args
			t.Cleanup(func() { toolSearchRunner, exitProcess, os.Args = originalRunner, originalExit, originalArgs })
			toolSearchRunner = func(_, _ string, searchTier edition.Tier) error {
				searched, tier = true, searchTier
				return nil
			}
			var exits []int
			exitProcess = func(code int) { exits = append(exits, code) }
			os.Args = tc.args

			main()

			if !searched || len(exits) != 0 {
				t.Fatalf("searched = %t, exit codes = %v, want one search and no exit", searched, exits)
			}
			if tier != tc.want {
				t.Errorf("searched at tier %s, want %s", tier, tc.want)
			}
		})
	}
}

// TestMain_ProcessLevelModes_ExitThroughTheSeam covers the argument forms
// that end the process with a status code, every one of which now leaves
// through exitProcess so the code can be read back here: a transport nobody
// recognizes, --shutdown with nothing to stop, --probe of a listener that
// answers (a TLS one among them, which answers only through the certificate
// --tls-cert names), and an HTTP deployment that names no instance. The first case is
// --version again, carrying the flag main handles before it prints:
// --env-file, which has to reach the environment before anything reads it.
//
// --shutdown runs under a private process name, because with the real one it
// would find, and stop, any server the machine running this test is serving.
func TestMain_ProcessLevelModes_ExitThroughTheSeam(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), "server.env")
	health := httptest.NewServer(healthMux(http.StatusOK))
	t.Cleanup(health.Close)
	// A self-signed listener no system root trusts, so its probe answers 0
	// only when main hands the probe the certificate --tls-cert names.
	tlsHealth := httptest.NewTLSServer(healthMux(http.StatusOK))
	t.Cleanup(tlsHealth.Close)
	pin := writeCertPEM(t, tlsHealth.Certificate())

	cases := []struct {
		name       string
		args       []string
		wantExit   []int
		wantStdout string
		// verify runs after main returned, for what the mode leaves behind.
		verify func(t *testing.T)
	}{
		{
			name:       "--version carrying --env-file",
			args:       []string{"gitlab-mcp-server", "-version", "-env-file", envFile},
			wantStdout: version,
			verify: func(t *testing.T) {
				t.Helper()
				if got := os.Getenv(config.EnvFileVar); got != envFile {
					t.Errorf("%s = %q after --env-file, want %q", config.EnvFileVar, got, envFile)
				}
			},
		},
		{
			name:     "a transport nobody recognizes exits 2",
			args:     []string{"gitlab-mcp-server", "-transport", "carrier-pigeon"},
			wantExit: []int{2},
		},
		{
			name:     "--shutdown with no instance running exits 0",
			args:     []string{filepath.Join(t.TempDir(), peerName(t)), "-shutdown"},
			wantExit: []int{0},
		},
		{
			name:     "--probe of a listener that answers exits 0",
			args:     []string{"gitlab-mcp-server", "-probe", health.URL + "/health"},
			wantExit: []int{0},
		},
		{
			name:     "--probe of a TLS listener is pinned to the certificate --tls-cert names",
			args:     []string{"gitlab-mcp-server", "-probe", "-tls-cert", pin, tlsHealth.URL},
			wantExit: []int{0},
		},
		{
			name:     "--http naming no instance exits 1",
			args:     []string{"gitlab-mcp-server", "-http"},
			wantExit: []int{1},
			// Settled before the instance check refuses the start, and for
			// the whole process: a caller reached over HTTP has no files on
			// this machine, so no tool may read or write a local path for it.
			verify: func(t *testing.T) {
				t.Helper()
				if toolutil.LocalFilesystemAccessAllowed() {
					t.Error("local filesystem access is still allowed after main chose HTTP, want it refused")
				}
			},
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			withFreshFlagSet(t)
			// The --shutdown case reads the real process listing, so it is
			// narrowed to this process's own children: a findPeers that
			// matched every name would otherwise terminate whatever shares
			// the test's process namespace.
			listOnlyOwnProcesses(t)
			// Claimed through t.Setenv so what main writes reverts with the
			// test, and cleared so no instance from the environment turns the
			// HTTP case into a working server.
			t.Setenv(config.EnvFileVar, "")
			t.Setenv("GITLAB_URL", "")
			t.Setenv("GITLAB_TOKEN", "")
			t.Setenv("GITLAB_MCP_TELEMETRY", "")

			var exits []int
			originalExit := exitProcess
			exitProcess = func(code int) { exits = append(exits, code) }
			originalArgs, originalLogger, originalBase := os.Args, slog.Default(), baseLogHandler
			os.Args = tt.args
			t.Cleanup(func() {
				exitProcess = originalExit
				os.Args = originalArgs
				slog.SetDefault(originalLogger)
				baseLogHandler = originalBase
				// The HTTP case switches the filesystem policy for the
				// process; every other test here runs as stdio.
				toolutil.SetLocalFilesystemAccess(true)
			})
			stdout := captureStdout(t)

			main()

			printed := stdout()
			if tt.wantStdout != "" && !strings.Contains(printed, tt.wantStdout) {
				t.Errorf("stdout = %q, want it to carry %q", printed, tt.wantStdout)
			}
			if !slices.Equal(exits, tt.wantExit) {
				t.Errorf("exit codes = %v, want %v", exits, tt.wantExit)
			}
			if tt.verify != nil {
				tt.verify(t)
			}
		})
	}
}

// withBuildIdentity gives the build's version and commit values of the test's
// choosing for as long as it runs. An unstamped test binary carries "dev" and
// "none", which a check for one of them can find inside a line that printed
// them the wrong way round, so a test holding their places sets two values
// neither can be mistaken for.
func withBuildIdentity(t *testing.T, buildVersion, buildCommit string) {
	t.Helper()
	originalVersion, originalCommit := version, commit
	version, commit = buildVersion, buildCommit
	t.Cleanup(func() { version, commit = originalVersion, originalCommit })
}

// TestMain_Version_PrintsTheVersionAndThenTheCommit covers the line --version
// answers with. The version and the commit are two strings printed side by
// side, so the whole line is compared with each given a value of its own.
func TestMain_Version_PrintsTheVersionAndThenTheCommit(t *testing.T) {
	withFreshFlagSet(t)
	withBuildIdentity(t, "9.8.7-version", "c0mm1t-sha")
	originalArgs := os.Args
	os.Args = []string{"gitlab-mcp-server", "-version"}
	t.Cleanup(func() { os.Args = originalArgs })
	stdout := captureStdout(t)

	main()

	if got, want := stdout(), "gitlab-mcp-server 9.8.7-version (commit: c0mm1t-sha)\n"; got != want {
		t.Errorf("--version printed %q, want %q", got, want)
	}
}

// TestMain_RegistersEachFlagWithItsDocumentedDefault covers the defaults main
// registers its flags with. Several are numbers or durations of the same type
// sitting a line apart, and a default handed to its neighbor's flag compiles
// and changes what every deployment that does not pass the flag runs with.
func TestMain_RegistersEachFlagWithItsDocumentedDefault(t *testing.T) {
	withFreshFlagSet(t)
	originalArgs := os.Args
	os.Args = []string{"gitlab-mcp-server", "-version"}
	t.Cleanup(func() { os.Args = originalArgs })
	captureStdout(t)

	main()

	for name, want := range map[string]string{
		"http-addr":                  ":8080",
		"allow-any-gitlab-url":       "false",
		"skip-tls-verify":            "false",
		"tool-surface":               "",
		"capability-surface":         config.DefaultCapabilitySurface,
		"tier":                       "",
		"read-only":                  "false",
		"safe-mode":                  "false",
		"embedded-resources":         "true",
		"ignore-scopes":              "false",
		"max-http-clients":           strconv.Itoa(config.DefaultMaxHTTPClients),
		"session-timeout":            config.DefaultSessionTimeout.String(),
		"revalidate-interval":        config.DefaultRevalidateInterval.String(),
		"pool-idle-timeout":          config.DefaultPoolIdleTimeout.String(),
		"action-timeout":             config.DefaultActionTimeout.String(),
		"drain-delay":                config.DefaultDrainDelay.String(),
		"auth-mode":                  config.AuthModeLegacy,
		"oauth-cache-ttl":            config.DefaultOAuthCacheTTL.String(),
		"rate-limit-rps":             strconv.FormatFloat(config.DefaultHTTPRateLimitRPS, 'g', -1, 64),
		"rate-limit-burst":           strconv.Itoa(config.DefaultRateLimitBurst),
		"auth-failure-limit":         strconv.Itoa(config.DefaultAuthFailureLimit),
		"auth-failure-window":        config.DefaultAuthFailureWindow.String(),
		"auth-distinct-token-limit":  strconv.Itoa(config.DefaultAuthDistinctTokenLimit),
		"auth-distinct-token-window": config.DefaultAuthDistinctWindow.String(),
		"meta-param-schema":          config.DefaultMetaParamSchema,
		"http-idle-timeout":          defaultHTTPIdleTimeout.String(),
		"stateless":                  "true",
		"json-response":              "false",
		"max-request-body-bytes":     "0",
		"allow-plaintext-http":       "true",
	} {
		t.Run(name, func(t *testing.T) {
			registered := flag.CommandLine.Lookup(name)
			if registered == nil {
				t.Fatalf("-%s is not registered", name)
			}
			if registered.DefValue != want {
				t.Errorf("-%s defaults to %q, want %q", name, registered.DefValue, want)
			}
		})
	}
}

// runMainOverHTTPOnABusyAddress runs main as an HTTP deployment of one
// instance with args after the flags that name it, on a listen address another
// listener already holds, and returns what main logged and the exit codes it
// asked for. A configuration main refuses ends in validation and one it
// accepts ends at the bind, so no case can leave a server running.
func runMainOverHTTPOnABusyAddress(t *testing.T, args ...string) (logged string, exits []int) {
	t.Helper()
	return runMainOverHTTPOnABusyLoopback(t, append([]string{"-gitlab-url", "https://gitlab.example.test"}, args...)...)
}

// runMainOverHTTPOnABusyLoopback is [runMainOverHTTPOnABusyAddress] without
// the instance, for the flags that decide what a deployment naming none does.
// The address is loopback, so --allow-any-gitlab-url is accepted there.
func runMainOverHTTPOnABusyLoopback(t *testing.T, args ...string) (logged string, exits []int) {
	t.Helper()
	withFreshFlagSet(t)
	t.Setenv(config.EnvFileVar, "")
	t.Setenv("GITLAB_URL", "")
	t.Setenv("GITLAB_TOKEN", "")
	t.Setenv("GITLAB_MCP_TELEMETRY", "")
	busy, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = busy.Close() })

	originalExit, originalArgs := exitProcess, os.Args
	originalLogger, originalBase := slog.Default(), baseLogHandler
	exitProcess = func(code int) { exits = append(exits, code) }
	os.Args = append([]string{"gitlab-mcp-server", "-http", "-http-addr", busy.Addr().String()}, args...)
	t.Cleanup(func() {
		exitProcess, os.Args = originalExit, originalArgs
		slog.SetDefault(originalLogger)
		baseLogHandler = originalBase
		toolutil.SetLocalFilesystemAccess(true)
	})
	stderr := captureStderr(t)

	main()

	return stderr(), exits
}

// loggedRecord returns the first JSON log record main wrote whose message is
// msg, decoded.
func loggedRecord(t *testing.T, logged, msg string) map[string]any {
	t.Helper()
	for line := range strings.SplitSeq(logged, "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == msg {
			return record
		}
	}
	t.Fatalf("main logged no %q record:\n%s", msg, logged)
	return nil
}

// TestMain_HTTPFlags_ReachTheSettingsTheyName covers where each HTTP flag
// main registers is written. Many are two of a kind a line apart, a boolean
// beside a boolean or a duration beside a duration, so every flag here is
// passed a value no neighbor shares and read back where the deployment uses
// it: the startup record serveHTTPOn logs, the configuration digest it logs
// with it, and the settings runHTTP hands the tool layer.
func TestMain_HTTPFlags_ReachTheSettingsTheyName(t *testing.T) {
	withToolSettings(t, time.Hour, 1, true)
	t.Setenv("GITLAB_MCP_UPLOAD_MAX_FILE_SIZE", "3145728")

	logged, exits := runMainOverHTTPOnABusyAddress(t,
		"-max-http-clients", "77",
		"-session-timeout", "17m",
		"-revalidate-interval", "19m",
		"-pool-idle-timeout", "13m",
		"-action-timeout", "11m",
		"-drain-delay", "7s",
		"-stateless=false",
		"-json-response",
		"-trusted-proxy-header", "X-Real-IP",
		"-trusted-proxies", "10.0.0.0/8",
		"-embedded-resources=false",
		"-tool-surface", config.ToolSurfaceMeta,
		"-capability-surface", config.CapabilitySurfaceMinimal,
		"-meta-param-schema", config.MetaParamSchemaCompact,
		"-tier", "premium",
		"-ignore-scopes",
		"-read-only",
		"-safe-mode",
		"-exclude-tools", "gitlab_example_tool",
		"-discovery-rate-limit-rps", "3.5",
		"-discovery-rate-limit-burst", "17",
	)

	if !slices.Equal(exits, []int{1}) {
		t.Fatalf("exit codes = %v, want [1] from the taken address:\n%s", exits, logged)
	}
	started := loggedRecord(t, logged, "starting MCP server in HTTP mode")
	for _, field := range []struct {
		key  string
		want any
	}{
		{key: "max_clients", want: float64(77)},
		{key: "discovery_rate_limit_rps", want: 3.5},
		{key: "discovery_rate_limit_burst", want: float64(17)},
		{key: "session_timeout", want: float64(17 * time.Minute)},
		{key: "drain_delay", want: float64(7 * time.Second)},
		{key: "stateless", want: false},
		{key: "json_response", want: true},
		{key: "trusted_proxy_header", want: "X-Real-IP"},
		{key: "trusted_proxies", want: []any{"10.0.0.0/8"}},
		{key: "config_digest", want: configDigest(&config.Config{
			ToolSurface:       config.ToolSurfaceMeta,
			CapabilitySurface: config.CapabilitySurfaceMinimal,
			MetaParamSchema:   config.MetaParamSchemaCompact,
			Tier:              edition.Premium,
			TierExplicit:      true,
			IgnoreScopes:      true,
			ReadOnly:          true,
			SafeMode:          true,
			ExcludeTools:      []string{"gitlab_example_tool"},
		})},
	} {
		t.Run(field.key, func(t *testing.T) {
			if got := started[field.key]; !reflect.DeepEqual(got, field.want) {
				t.Errorf("%s = %v, want %v", field.key, got, field.want)
			}
		})
	}
	assertToolSettings(t, 11*time.Minute, 3145728, false)
}

// TestMain_HTTPFlags_EachRefusalNamesTheFlagThatCarriedTheValue covers the
// rest of the flags from the other side: a value the deployment refuses is
// refused under the flag it was passed to. A flag written into its
// neighbor's field would be refused under the neighbor's name, or not at
// all.
func TestMain_HTTPFlags_EachRefusalNamesTheFlagThatCarriedTheValue(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{args: []string{"-auth-failure-limit", "100001"}, want: "--auth-failure-limit 100001 exceeds"},
		{args: []string{"-auth-distinct-token-limit", "100001"}, want: "--auth-distinct-token-limit 100001 exceeds"},
		{args: []string{"-auth-failure-window", "25h"}, want: "--auth-failure-window 25h0m0s exceeds"},
		{args: []string{"-auth-distinct-token-window", "25h"}, want: "--auth-distinct-token-window 25h0m0s exceeds"},
		{args: []string{"-discovery-rate-limit-rps", "1001"}, want: "--discovery-rate-limit-rps 1001 exceeds"},
		{args: []string{"-discovery-rate-limit-burst", "10001"}, want: "--discovery-rate-limit-burst 10001 exceeds"},
		{args: []string{"-session-timeout", "25h"}, want: "--session-timeout 25h0m0s exceeds"},
		{args: []string{"-revalidate-interval", "25h"}, want: "--revalidate-interval 25h0m0s exceeds"},
		{args: []string{"-pool-idle-timeout", "25h"}, want: "--pool-idle-timeout 25h0m0s exceeds"},
		{args: []string{"-action-timeout", "25h"}, want: "--action-timeout 25h0m0s is outside"},
		{args: []string{"-drain-delay", "6m"}, want: "--drain-delay 6m0s is outside"},
		{args: []string{"-max-http-clients", "10001"}, want: "--max-http-clients 10001 exceeds"},
		{args: []string{"-resource-documentation", "ftp://docs.example.test"}, want: "--resource-documentation must be an https URL"},
		{args: []string{"-resource-policy-uri", "ftp://policy.example.test"}, want: "--resource-policy-uri must be an https URL"},
		{args: []string{"-resource-tos-uri", "ftp://terms.example.test"}, want: "--resource-tos-uri must be an https URL"},
		{args: []string{"-public-url", "not-a-url"}, want: "--public-url is not an absolute URL"},
		{args: []string{"-tls-cert", "/nonexistent/cert.pem"}, want: "--tls-cert requires --tls-key"},
		{args: []string{"-tls-key", "/nonexistent/key.pem"}, want: "--tls-key requires --tls-cert"},
		{args: []string{"-trusted-proxy-header", "X-Real-IP"}, want: "--trusted-proxy-header names a header nobody is trusted to set"},
		{args: []string{"-trusted-proxies", "10.0.0.0/8"}, want: "--trusted-proxies names proxies whose header is never read"},
		{args: []string{"-trusted-proxies", "unix,10.0.0.0/8", "-trusted-proxy-header", "X-Real-IP"}, want: "--trusted-proxies names unix and --http-addr"},
		// The socket pairing is refused before the socket is opened, so the
		// path need not exist; a server that tried to bind it would fail
		// there instead, in words that name neither flag.
		{
			args: []string{"-http-addr", "/nonexistent/gitlab-mcp/m.sock", "-trusted-proxies", "127.0.0.1", "-trusted-proxy-header", "X-Real-IP"},
			want: "--trusted-proxies does not name unix and --http-addr",
		},
		{args: []string{"-trusted-origins", "not-an-origin"}, want: "--trusted-origins entry 1 is not an origin"},
		{args: []string{"-meta-param-schema", "sprawling"}, want: "--meta-param-schema must be one of"},
		{args: []string{"-capability-surface", "sprawling"}, want: "--capability-surface must be"},
		{args: []string{"-tool-surface", "sprawling"}, want: "parse tool surface"},
		{args: []string{"-tier", "platinum"}, want: "invalid --tier"},
		{args: []string{"-auth-mode", "saml"}, want: "--auth-mode must be"},
		{args: []string{"-http-socket-mode", "0999"}, want: "invalid --http-socket-mode"},
		{args: []string{"-http-idle-timeout", "-1s"}, want: "invalid --http-idle-timeout"},
		{args: []string{"-max-request-body-bytes", "-1"}, want: "--max-request-body-bytes must be >= 0"},
		// Two flags only an oauth deployment reads. The TTL shares its 15m
		// default with --revalidate-interval, so a registration writing one
		// into the other's field keeps every default and is seen only here.
		{args: []string{"-oauth-cache-ttl", "3h", "-auth-mode", "oauth", "-public-url", "https://mcp.example.test"}, want: "--oauth-cache-ttl 3h0m0s exceeds"},
		{args: []string{"-skip-tls-verify", "-auth-mode", "oauth", "-public-url", "https://mcp.example.test"}, want: "--auth-mode=oauth refuses --skip-tls-verify"},
	} {
		t.Run(tc.args[0], func(t *testing.T) {
			logged, exits := runMainOverHTTPOnABusyAddress(t, tc.args...)

			if !slices.Equal(exits, []int{1}) {
				t.Errorf("exit codes = %v, want [1]", exits)
			}
			refusal, _ := loggedRecord(t, logged, "server exited with error")["error"].(string)
			if !strings.Contains(refusal, tc.want) {
				t.Errorf("main refused with %q, want it to carry %q", refusal, tc.want)
			}
		})
	}
}

// TestMain_HTTPFlags_TheHatchAndThePinnedApplicationsReachTheirSettings covers
// two flags a neighbor of the same type and default could stand in for
// unseen: --allow-any-gitlab-url beside --skip-tls-verify, both false, and
// --oauth-client-uid beside the other string flags, all empty. Each is passed
// through main and read back where the deployment acts on it: the hatch is
// accepted on a loopback listener instead of refused for naming no instance,
// and the verifier is told how many applications it admits.
func TestMain_HTTPFlags_TheHatchAndThePinnedApplicationsReachTheirSettings(t *testing.T) {
	t.Run("-allow-any-gitlab-url", func(t *testing.T) {
		logged, exits := runMainOverHTTPOnABusyLoopback(t, "-allow-any-gitlab-url")

		if !slices.Equal(exits, []int{1}) {
			t.Errorf("exit codes = %v, want [1] from the taken address", exits)
		}
		if !strings.Contains(logged, "--allow-any-gitlab-url is set and no instance is published") {
			t.Errorf("main did not take the hatch on a loopback listener:\n%s", logged)
		}
		if strings.Contains(logged, "--gitlab-url is required in HTTP mode") {
			t.Errorf("main refused a deployment that passed --allow-any-gitlab-url for naming no instance:\n%s", logged)
		}
	})
	t.Run("-oauth-client-uid", func(t *testing.T) {
		logged, exits := runMainOverHTTPOnABusyAddress(t,
			"-oauth-client-uid", "app-one,app-two",
			"-auth-mode", "oauth",
			"-public-url", "https://mcp.example.test",
		)

		if !slices.Equal(exits, []int{1}) {
			t.Errorf("exit codes = %v, want [1] from the taken address:\n%s", exits, logged)
		}
		pinned := loggedRecord(t, logged, "admitting only tokens issued to the pinned OAuth applications; personal access tokens are refused")
		if got := pinned["applications"]; got != float64(2) {
			t.Errorf("applications = %v, want 2 for the two uids passed", got)
		}
	})
}

// withToolSettings sets the three process-wide settings both transports write
// into the tool layer at startup to values of the test's choosing, and puts
// the ones it found back when the test ends. A test hands the transport a
// configuration carrying other values, so a write that went missing leaves one
// of these behind where the configured value belongs.
func withToolSettings(t *testing.T, actionTimeout time.Duration, maxFileSize int64, embedded bool) {
	t.Helper()
	originalTimeout := toolutil.ActionTimeout()
	originalMaxFileSize := toolutil.GetUploadConfig().MaxFileSize
	originalEmbedded := toolutil.EmbeddedResourcesEnabled()
	toolutil.SetActionTimeout(actionTimeout)
	toolutil.SetUploadConfig(maxFileSize)
	toolutil.EnableEmbeddedResources(embedded)
	t.Cleanup(func() {
		toolutil.SetActionTimeout(originalTimeout)
		toolutil.SetUploadConfig(originalMaxFileSize)
		toolutil.EnableEmbeddedResources(originalEmbedded)
	})
}

// assertToolSettings reports each process-wide tool setting that differs from
// what the transport was configured with.
func assertToolSettings(t *testing.T, actionTimeout time.Duration, maxFileSize int64, embedded bool) {
	t.Helper()
	if got := toolutil.ActionTimeout(); got != actionTimeout {
		t.Errorf("action deadline = %s, want the configured %s", got, actionTimeout)
	}
	if got := toolutil.GetUploadConfig().MaxFileSize; got != maxFileSize {
		t.Errorf("upload ceiling = %d bytes, want the configured %d", got, maxFileSize)
	}
	if got := toolutil.EmbeddedResourcesEnabled(); got != embedded {
		t.Errorf("embedded resources = %t, want the configured %t", got, embedded)
	}
}

// TestRunHTTP_HandsTheToolLayerItsSettings covers the three settings runHTTP
// writes into the tool layer before it serves: the deadline every action runs
// under, the largest local file an upload may read, and whether a result
// embeds its resource link. None of them is read back through the HTTP
// configuration afterwards, so a write that went missing would leave every
// pool entry running on whatever the process last set.
func TestRunHTTP_HandsTheToolLayerItsSettings(t *testing.T) {
	withToolSettings(t, time.Hour, 1, true)
	t.Setenv("GITLAB_MCP_UPLOAD_MAX_FILE_SIZE", "3145728")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	err := runHTTP(ctx, &httpConfig{
		addr:              "127.0.0.1:0",
		gitlabURL:         "https://gitlab.example.com",
		maxHTTPClients:    config.DefaultMaxHTTPClients,
		sessionTimeout:    config.DefaultSessionTimeout,
		oauthCacheTTL:     config.DefaultOAuthCacheTTL,
		actionTimeout:     7 * time.Minute,
		embeddedResources: false,
	})
	if err != nil {
		t.Fatalf("runHTTP() = %v, want a clean stop", err)
	}

	assertToolSettings(t, 7*time.Minute, 3145728, false)
}

// TestRunStdio_HandsTheToolLayerItsSettings is the stdio half of the test
// above: the same three settings, read from the environment, written before
// the transport is connected.
func TestRunStdio_HandsTheToolLayerItsSettings(t *testing.T) {
	withToolSettings(t, time.Hour, 1, true)
	gitlab := newMockGitLabServer(t)
	t.Setenv("GITLAB_URL", gitlab.URL)
	t.Setenv("GITLAB_TOKEN", testToken)
	t.Setenv("GITLAB_MCP_TOOL_SURFACE", config.ToolSurfaceDynamic)
	t.Setenv("GITLAB_MCP_ACTION_TIMEOUT", "7m")
	t.Setenv("GITLAB_MCP_UPLOAD_MAX_FILE_SIZE", "3145728")
	t.Setenv("GITLAB_MCP_EMBEDDED_RESOURCES", "false")
	closedStdin(t)
	awaitStdioStartup(t)

	if err := runStdio(t.Context()); err != nil {
		t.Fatalf("runStdio() = %v, want a clean stop when the client closes its pipe", err)
	}

	assertToolSettings(t, 7*time.Minute, 3145728, false)
}

// TestRunWithContext_ReportsTheBuildAsTheTelemetryServiceVersion covers what
// runWithContext hands telemetry: this build's version, which a collector
// records as service.version on everything the process exports, beside the
// surface the tool-name policy is sized by. The two are strings passed side by
// side, so the build carries a version no surface can be mistaken for, and
// the resource is read off a span recorded through the provider telemetry
// installed.
func TestRunWithContext_ReportsTheBuildAsTheTelemetryServiceVersion(t *testing.T) {
	withBuildIdentity(t, "9.8.7-telemetry", "c0mm1t-telemetry")
	restoreFlag := telemetryFlag
	previousTracer, previousMeter, previousLogger := otel.GetTracerProvider(), otel.GetMeterProvider(), otel.GetLoggerProvider()
	t.Cleanup(func() {
		telemetryFlag = restoreFlag
		otel.SetTracerProvider(previousTracer)
		otel.SetMeterProvider(previousMeter)
		otel.SetLoggerProvider(previousLogger)
	})
	telemetryFlag = nil
	// A provider no earlier test can have left behind, so the wait below ends
	// on the one this run installs and on nothing else.
	otel.SetTracerProvider(nooptrace.NewTracerProvider())
	t.Setenv("GITLAB_MCP_TELEMETRY", "true")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
	t.Setenv("OTEL_EXPORTER_OTLP_TIMEOUT", "200")
	t.Setenv("OTEL_BSP_EXPORT_TIMEOUT", "200")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runWithContext(ctx, &httpConfig{
			addr:           "127.0.0.1:0",
			gitlabURL:      "https://gitlab.example.com",
			toolSurface:    config.ToolSurfaceIndividual,
			maxHTTPClients: config.DefaultMaxHTTPClients,
			sessionTimeout: config.DefaultSessionTimeout,
			oauthCacheTTL:  config.DefaultOAuthCacheTTL,
		})
	}()

	installed := awaitInstalledTracerProvider(t)
	recorder := tracetest.NewSpanRecorder()
	installed.RegisterSpanProcessor(recorder)
	_, span := installed.Tracer("service-version-probe").Start(ctx, "probe")
	span.End()

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("runWithContext() = %v, want a clean stop", err)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("runWithContext did not return after its context ended")
	}

	ended := recorder.Ended()
	if len(ended) == 0 {
		t.Fatal("the probe span was not recorded")
	}
	got, _ := ended[0].Resource().Set().Value(attribute.Key("service.version"))
	if got.AsString() != "9.8.7-telemetry" {
		t.Errorf("service.version = %q, want the build's version %q", got.AsString(), "9.8.7-telemetry")
	}
}

// awaitInstalledTracerProvider waits for telemetry to install an SDK tracer
// provider as the global one and returns it.
func awaitInstalledTracerProvider(t *testing.T) *sdktrace.TracerProvider {
	t.Helper()
	for deadline := time.Now().Add(testHTTPLivenessTimeout); ; {
		if provider, ok := otel.GetTracerProvider().(*sdktrace.TracerProvider); ok {
			return provider
		}
		if time.Now().After(deadline) {
			t.Fatal("runWithContext never installed a tracer provider with telemetry on")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestRunWithContext_Stdio_NamesTheConfiguredInstanceOnTheClientMetric covers
// the one input stdio startup hands the outbound request metric: the instance
// GITLAB_URL names. The metric carries a host only when startup declared it
// and counts every other host as the overflow value, so a declaration taken
// from anywhere but the configured instance would count every request this
// process makes as one to a stranger.
func TestRunWithContext_Stdio_NamesTheConfiguredInstanceOnTheClientMetric(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	previous := otel.GetMeterProvider()
	otel.SetMeterProvider(provider)
	restoreFlag := telemetryFlag
	t.Cleanup(func() {
		telemetryFlag = restoreFlag
		otel.SetMeterProvider(previous)
		_ = provider.Shutdown(context.Background())
	})
	telemetryFlag = nil

	gitlab := newMockGitLabServerWithUser(t)
	gitlabURL, err := url.Parse(gitlab.URL)
	if err != nil {
		t.Fatalf("parsing the mock URL: %v", err)
	}
	t.Setenv("GITLAB_URL", gitlab.URL)
	t.Setenv("GITLAB_TOKEN", testToken)
	t.Setenv("GITLAB_MCP_TOOL_SURFACE", config.ToolSurfaceDynamic)
	t.Setenv("GITLAB_MCP_TELEMETRY", "false")
	client := pipedStdin(t)
	awaitStdioStartup(t)

	done := make(chan error, 1)
	go func() { done <- runWithContext(t.Context(), nil) }()

	address := awaitClientMetricAddress(t, reader)
	_ = client.Close()
	select {
	case runErr := <-done:
		if runErr != nil {
			t.Errorf("runWithContext() = %v, want a clean stop when the client closes its pipe", runErr)
		}
	case <-time.After(testCatalogBuildTimeout):
		t.Fatal("runWithContext did not return after the client closed its pipe")
	}

	if address != gitlabURL.Hostname() {
		t.Errorf("the request metric names server.address %q, want the configured instance %q", address, gitlabURL.Hostname())
	}
}

// awaitClientMetricAddress waits for the first outbound request the reader
// records and returns the server.address it was counted under.
func awaitClientMetricAddress(t *testing.T, reader *sdkmetric.ManualReader) string {
	t.Helper()
	for deadline := time.Now().Add(testHTTPLivenessTimeout); ; {
		var collected metricdata.ResourceMetrics
		if err := reader.Collect(t.Context(), &collected); err != nil {
			t.Fatalf("collecting metrics: %v", err)
		}
		for _, scope := range collected.ScopeMetrics {
			for _, m := range scope.Metrics {
				histogram, ok := m.Data.(metricdata.Histogram[float64])
				if !ok || m.Name != "http.client.request.duration" {
					continue
				}
				for _, point := range histogram.DataPoints {
					if address, found := point.Attributes.Value(attribute.Key("server.address")); found {
						return address.AsString()
					}
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("startup made no request the client metric recorded")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestMain_PublishesTheServerIdentityToTheHealthTool covers what main hands
// the health tool before it starts a transport: the version, the author and
// the repository a caller of that tool is shown. Each is a distinct value, so
// one read from the field beside it is a mismatch. An HTTP start naming no instance
// is the shortest path through main that publishes them.
func TestMain_PublishesTheServerIdentityToTheHealthTool(t *testing.T) {
	withFreshFlagSet(t)
	t.Setenv(config.EnvFileVar, "")
	t.Setenv("GITLAB_URL", "")
	t.Setenv("GITLAB_TOKEN", "")
	t.Setenv("GITLAB_MCP_TELEMETRY", "")

	var exits []int
	originalExit, originalArgs := exitProcess, os.Args
	originalLogger, originalBase := slog.Default(), baseLogHandler
	exitProcess = func(code int) { exits = append(exits, code) }
	os.Args = []string{"gitlab-mcp-server", "-http"}
	t.Cleanup(func() {
		exitProcess, os.Args = originalExit, originalArgs
		slog.SetDefault(originalLogger)
		baseLogHandler = originalBase
		toolutil.SetLocalFilesystemAccess(true)
	})

	main()

	if !slices.Equal(exits, []int{1}) {
		t.Fatalf("exit codes = %v, want [1] from an HTTP start naming no instance", exits)
	}
	out, err := healthtool.Check(t.Context(), newMockGitLabClient(t), healthtool.Input{})
	if err != nil {
		t.Fatalf("health check: %v", err)
	}
	if out.MCPServerVersion != version || out.Author != projectAuthor || out.Repository != projectRepository || out.Department != projectDepartment {
		t.Errorf("health identity = version %q, author %q, repository %q, department %q; want %q, %q, %q, %q",
			out.MCPServerVersion, out.Author, out.Repository, out.Department, version, projectAuthor, projectRepository, projectDepartment)
	}
}

// TestMain_OnAPipe_MissingCredentials_NeverShowTheGuidanceScreen covers the
// guard in front of the guidance screen from the side every MCP client is on:
// a pipe. The screen waits for a line on stdin, and on a pipe that line would
// be the client's first JSON-RPC message, so the screen is for a terminal
// only, whatever is missing. A retired variable that refuses startup stands
// in for the rest of startup, so the run ends at once with exit 1.
func TestMain_OnAPipe_MissingCredentials_NeverShowTheGuidanceScreen(t *testing.T) {
	withFreshFlagSet(t)
	t.Setenv("GITLAB_URL", "")
	t.Setenv("GITLAB_TOKEN", "")
	t.Setenv(config.EnvFileVar, "")
	t.Setenv("GITLAB_READ_ONLY", "true")

	stdin, client, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	// Closed at once: were the screen shown, its read would end on EOF rather
	// than hang, and the missing exit is what fails the test.
	_ = client.Close()
	t.Cleanup(func() { _ = stdin.Close() })

	var exits []int
	originalStdin, originalArgs, originalExit := os.Stdin, os.Args, exitProcess
	originalLogger, originalBase := slog.Default(), baseLogHandler
	os.Stdin, os.Args = stdin, []string{"gitlab-mcp-server"}
	exitProcess = func(code int) { exits = append(exits, code) }
	t.Cleanup(func() {
		os.Stdin, os.Args, exitProcess = originalStdin, originalArgs, originalExit
		slog.SetDefault(originalLogger)
		baseLogHandler = originalBase
	})

	main()

	if !slices.Equal(exits, []int{1}) {
		t.Errorf("exit codes = %v, want [1]: a piped stdin reached the guidance screen instead of startup", exits)
	}
}

// TestMain_StdioMode_StartsAndStopsWithTheClient covers the ordinary path all
// the way through main: no flags, credentials from the environment, and a
// client that closes its pipe.
//
// It is the only test that runs the startup summary — the logger, the server
// info the health tool reports, and the transport selection — in the order main
// really runs them. The client's departure is the documented way this process
// ends, and it has to end by returning rather than by a non-zero exit, because
// systemd's Restart=on-failure acts on the difference.
func TestMain_StdioMode_StartsAndStopsWithTheClient(t *testing.T) {
	withFreshFlagSet(t)
	gitlab := newMockGitLabServerWithUser(t)
	t.Setenv("GITLAB_URL", gitlab.URL)
	t.Setenv("GITLAB_TOKEN", testToken)
	t.Setenv("GITLAB_MCP_TOOL_SURFACE", config.ToolSurfaceDynamic)
	t.Setenv("GITLAB_MCP_LOG_LEVEL", "error")

	originalArgs := os.Args
	os.Args = []string{"gitlab-mcp-server"}
	t.Cleanup(func() { os.Args = originalArgs })

	// A closed pipe as stdin: the SDK reads EOF immediately, which is exactly
	// what a client exiting does, and it is also what keeps this test from
	// reading the test runner's own stdin.
	closedStdin(t)
	awaitStdioStartup(t)
	originalLogger := slog.Default()
	t.Cleanup(func() { slog.SetDefault(originalLogger) })

	done := make(chan struct{})
	go func() {
		defer close(done)
		main()
	}()

	select {
	case <-done:
	case <-time.After(testCatalogBuildTimeout):
		t.Fatal("main did not return after the client closed its end of the pipe")
	}
}

// captureStdout redirects os.Stdout for the duration of the test and returns a
// function that stops the capture and yields what was written.
//
// The pipe is drained by a goroutine started before the capture begins, and
// that is load-bearing rather than tidy. A pipe holds only what its buffer
// holds, and a writer that fills it blocks until somebody reads, so a capture
// that reads only after the writer has finished works exactly until the output
// outgrows the buffer. Linux gives 64 KiB and hides the problem for anything a
// test is likely to print. Windows gives a few kilobytes, and [printHelp]
// writes about 12 KB, so there the writer parked in os.(*File).Write and never
// came back: that is what timed this package out at thirty minutes on the first
// Windows CI run, with eighteen parallel tests stuck behind a serial phase that
// had no way to end.
//
// Every capture of stdout in this package goes through here for that reason. A
// site that opens its own pipe and reads afterwards is the same bug again, and
// it is invisible until the output grows or the platform changes.
func captureStdout(t *testing.T) func() string {
	t.Helper()
	return captureFile(t, &os.Stdout, "stdout")
}

// captureStderr is [captureStdout] for os.Stderr, which is where main writes
// its log once it has installed its handler.
func captureStderr(t *testing.T) func() string {
	t.Helper()
	return captureFile(t, &os.Stderr, "stderr")
}

// captureFile points *target at a pipe drained from the start, and returns a
// function that restores it and yields what was written. See [captureStdout]
// for why the drain starts first.
func captureFile(t *testing.T, target **os.File, name string) func() string {
	t.Helper()

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}

	type capture struct {
		out []byte
		err error
	}
	drained := make(chan capture, 1)
	go func() {
		out, readErr := io.ReadAll(reader)
		drained <- capture{out: out, err: readErr}
	}()

	original := *target
	*target = writer

	var once sync.Once
	var captured string
	stop := func() string {
		once.Do(func() {
			*target = original
			// Closing the writer is what ends the drain: ReadAll returns on
			// EOF, which arrives only once the last write end is gone.
			_ = writer.Close()
			result := <-drained
			if result.err != nil {
				t.Errorf("reading captured %s: %v", name, result.err)
			}
			captured = string(result.out)
			_ = reader.Close()
		})
		return captured
	}
	t.Cleanup(func() { stop() })
	return stop
}

// TestCaptureStdout_OutputLargerThanThePipeBuffer_DoesNotBlock pins the drain
// that [captureStdout] depends on.
//
// The reason this test exists rather than trusting the comment is that the bug
// it guards is invisible on the platform most of us develop on. A capture that
// reads only after the writer finishes works for any output up to the pipe
// buffer, which is 64 KiB on Linux and a few kilobytes on Windows, so the same
// code passes here and hangs there. Writing past the larger of the two makes
// the failure reachable everywhere.
//
// Note what failure looks like: without the concurrent drain this test does not
// report anything, it blocks until the package timeout takes the whole run
// down. That is exactly the symptom it is here to prevent, so a run of this
// package that stops making progress should be read as this assertion firing.
//
// One size, and deliberately not a table of them. A second case below the
// buffer would pass whether the drain is there or not, since working below the
// buffer is precisely what the broken shape does, so it could never fail for
// the reason this test exists. It would also have to name a size below the
// smallest buffer anyone runs, and buffer capacity is not a portable constant:
// Linux defaults to 64 KiB and is tunable per pipe and system-wide, macOS
// starts smaller and grows, and Windows treats the size as a hint. Needing only
// an upper bound is what keeps this test true everywhere, so the one number
// here is the whole scenario rather than a row waiting for siblings.
func TestCaptureStdout_OutputLargerThanThePipeBuffer_DoesNotBlock(t *testing.T) {
	// Comfortably past Linux's 64 KiB, which is the largest buffer in play.
	const size = 256 << 10

	stdout := captureStdout(t)
	_, writeErr := os.Stdout.Write(bytes.Repeat([]byte("x"), size))
	captured := stdout()

	if writeErr != nil {
		t.Fatalf("writing past the pipe buffer: %v", writeErr)
	}
	if len(captured) != size {
		t.Errorf("captured %d bytes, want %d", len(captured), size)
	}
}

// TestBuildServerCard_AnUnusableInstanceURL_IsReportedNotServed covers the one
// failure the card builder can hit before it inspects anything.
//
// The card is a public document, so a deployment whose configured instance URL
// does not parse must answer 503 rather than serve a card built against a
// client that does not exist.
func TestBuildServerCard_AnUnusableInstanceURL_IsReportedNotServed(t *testing.T) {
	t.Parallel()

	card, err := buildServerCard(t.Context(), &config.Config{GitLabURL: "://not-a-url"})

	if err == nil {
		t.Fatalf("buildServerCard returned a card for an unusable instance URL: %s", card)
	}
	if card != nil {
		t.Errorf("card = %s, want nothing published", card)
	}
}

// TestDeprecationWarnings_SayWhatToWriteInstead covers the lines an operator
// gets for configuration this deployment does not act on.
//
// Each has to name what was disregarded rather than merely that something was,
// because the reader's next action is editing a unit file. Nothing is logged
// for a configuration that is already current, so the lines only appear when
// they apply to something.
func TestDeprecationWarnings_SayWhatToWriteInstead(t *testing.T) {
	// A tail no hex digest can contain, so its absence from the line is proof
	// that none of the token was written rather than luck.
	const ignoringToken = "glpat-ignored-opts-ZZZ9"
	tests := []struct {
		name     string
		log      func()
		want     []string
		unwanted []string
		wantNone bool
	}{
		{
			name: "request options this deployment ignores",
			log: func() {
				logIgnoredRequestOptions(ignoringToken, serverpool.RequestOptions{
					IgnoredOptions: []string{"TOOL_SURFACE"},
				})
			},
			want:     []string{"TOOL_SURFACE", telemetry.LogFieldCredentialHash + "=" + serverpool.CredentialHash(ignoringToken)},
			unwanted: []string{"ZZZ9"},
		},
		{
			name:     "a request that carried none says nothing",
			log:      func() { logIgnoredRequestOptions("glpat-0123456789", serverpool.RequestOptions{}) },
			wantNone: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
			t.Cleanup(func() { slog.SetDefault(previous) })

			tt.log()

			logged := buf.String()
			if tt.wantNone {
				if logged != "" {
					t.Errorf("logged %q for a configuration that needs no warning", logged)
				}
				return
			}
			for _, want := range tt.want {
				if !strings.Contains(logged, want) {
					t.Errorf("log %q is missing %q", logged, want)
				}
			}
			for _, unwanted := range tt.unwanted {
				if strings.Contains(logged, unwanted) {
					t.Errorf("log %q carries %q, part of the credential", logged, unwanted)
				}
			}
		})
	}
}

// TestSSEAwareWriter_WriteKeepAlive_StopsWhenThereIsNothingToKeepAlive covers
// the three answers the heartbeat gives without emitting a frame.
//
// The keep-alive exists because the hops in between close an idle response —
// nginx at 60 seconds by default, mobile carrier NATs sooner — so a stream that
// has just written is not idle and must not be padded, a stream whose handler
// has returned must never be written to again, and a stream whose connection is
// gone must stop rather than write into a closed socket every 25 seconds.
func TestSSEAwareWriter_WriteKeepAlive_StopsWhenThereIsNothingToKeepAlive(t *testing.T) {
	t.Parallel()

	t.Run("a stream that has just written is not idle", func(t *testing.T) {
		t.Parallel()

		rec := httptest.NewRecorder()
		writer := &sseAwareWriter{ResponseWriter: rec, lastWrite: time.Now()}

		if wait, alive := writer.writeKeepAlive(time.Now()); !alive || wait <= 0 || wait > sseKeepAliveInterval {
			t.Errorf("writeKeepAlive = (%v, %v), want the heartbeat to go on and wait out the rest of the interval", wait, alive)
		}
		if rec.Body.Len() != 0 {
			t.Errorf("body = %q, want no frame written to a stream that just wrote", rec.Body.String())
		}
	})

	t.Run("a stream that wrote long ago is idle again", func(t *testing.T) {
		t.Parallel()

		// One event earlier in the stream's life does not keep it alive: a
		// tool call that reported progress once and then waits on GitLab is
		// exactly the silence a proxy's read timeout collects.
		rec := httptest.NewRecorder()
		writer := &sseAwareWriter{ResponseWriter: rec, lastWrite: time.Now().Add(-time.Hour)}

		if wait, alive := writer.writeKeepAlive(time.Now()); !alive || wait != sseKeepAliveInterval {
			t.Errorf("writeKeepAlive = (%v, %v), want the heartbeat to go on and wait a whole interval after its frame", wait, alive)
		}
		if got := rec.Body.String(); got != string(sseKeepAliveFrame) {
			t.Errorf("body = %q, want the keep-alive comment on a stream idle since its last event", got)
		}
	})

	t.Run("a finished handler is never written to", func(t *testing.T) {
		t.Parallel()

		rec := httptest.NewRecorder()
		writer := &sseAwareWriter{ResponseWriter: rec, stopped: true}

		if _, alive := writer.writeKeepAlive(time.Now()); alive {
			t.Error("the heartbeat continued after the handler returned")
		}
		if rec.Body.Len() != 0 {
			t.Errorf("body = %q, want nothing written after the handler returned", rec.Body.String())
		}
	})

	t.Run("a broken connection stops the heartbeat", func(t *testing.T) {
		t.Parallel()

		writer := &sseAwareWriter{ResponseWriter: brokenResponseWriter{httptest.NewRecorder()}}

		if _, alive := writer.writeKeepAlive(time.Now()); alive {
			t.Error("the heartbeat continued after the write failed; it would write into a closed socket forever")
		}
	})
}

// TestSSEAwareWriter_WriteKeepAlive_AFullIntervalOfSilenceIsIdle pins the
// boundary between the two answers a live stream gets: a stream that last
// wrote exactly one interval before the timer fired has been silent for as
// long as the heartbeat waits, so it is idle and gets the frame, and one a
// nanosecond short of that has not and does not. The frame records itself as
// the last write, so the wait after it is a whole interval, and a stream not
// yet idle is waited on for what is left of its interval, so its frame comes
// one interval after its last byte rather than at a tick after that.
func TestSSEAwareWriter_WriteKeepAlive_AFullIntervalOfSilenceIsIdle(t *testing.T) {
	t.Parallel()

	lastWrite := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		silence   time.Duration
		wantFrame bool
		wantWait  time.Duration
	}{
		{name: "one interval exactly", silence: sseKeepAliveInterval, wantFrame: true, wantWait: sseKeepAliveInterval},
		{name: "a nanosecond short of one", silence: sseKeepAliveInterval - time.Nanosecond, wantFrame: false, wantWait: time.Nanosecond},
		{name: "a fifth of one", silence: sseKeepAliveInterval / 5, wantFrame: false, wantWait: sseKeepAliveInterval - sseKeepAliveInterval/5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			writer := &sseAwareWriter{ResponseWriter: rec, lastWrite: lastWrite}
			tick := lastWrite.Add(tc.silence)

			wait, alive := writer.writeKeepAlive(tick)
			if !alive {
				t.Fatal("the heartbeat stopped on a stream that is alive")
			}
			if wait != tc.wantWait {
				t.Errorf("wait = %v after %v of silence, want %v", wait, tc.silence, tc.wantWait)
			}
			if wrote := rec.Body.String() == string(sseKeepAliveFrame); wrote != tc.wantFrame {
				t.Errorf("frame written = %v after %v of silence, want %v", wrote, tc.silence, tc.wantFrame)
			}
			wantLast := lastWrite
			if tc.wantFrame {
				wantLast = tick
			}
			if !writer.lastWrite.Equal(wantLast) {
				t.Errorf("lastWrite = %v, want %v", writer.lastWrite, wantLast)
			}
		})
	}
}

// brokenResponseWriter is a ResponseWriter whose connection has gone away.
type brokenResponseWriter struct {
	*httptest.ResponseRecorder
}

func (brokenResponseWriter) Write([]byte) (int, error) {
	return 0, errors.New("connection reset by peer")
}

// TestSSEAwareWriter_ABrokenStream_EndsItsHeartbeat covers the heartbeat
// goroutine's own exit, as opposed to the decision it takes each tick.
//
// A stream whose connection has gone away must stop rather than write into a
// closed socket every twenty-five seconds for the lifetime of the process. The
// goroutine is joined here rather than merely given time, so the exit is
// observed on every run instead of raced: without the join this path is covered
// on some runs and not others, which is how a regression in it would ship.
func TestSSEAwareWriter_ABrokenStream_EndsItsHeartbeat(t *testing.T) {
	restore := sseKeepAliveInterval
	sseKeepAliveInterval = time.Millisecond
	t.Cleanup(func() { sseKeepAliveInterval = restore })

	rec := httptest.NewRecorder()
	rec.Header().Set(hdrContentType, "text/event-stream")
	writer := &sseAwareWriter{ResponseWriter: brokenResponseWriter{rec}}

	writer.WriteHeader(http.StatusOK)
	if writer.done == nil {
		t.Fatal("no heartbeat was started for a response that committed to text/event-stream")
	}

	select {
	case <-writer.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the heartbeat is still running on a stream whose writes fail")
	}

	// And stopping it afterwards is still safe: the handler always defers this,
	// including for a stream that died on its own.
	writer.stopKeepAlive()
}

// TestSSEAwareWriter_AClientThatWentAway_EndsItsHeartbeat covers the third
// way the heartbeat goroutine exits: the request context ending because the
// client disconnected, as opposed to the handler returning or a write failing.
//
// A stream whose reader is gone has nobody to keep alive, and a goroutine
// ticking every twenty-five seconds for the rest of the process would be the
// leak this exit prevents. The interval is left at its default on purpose:
// the exit must come from the disconnect signal alone, before any tick.
func TestSSEAwareWriter_AClientThatWentAway_EndsItsHeartbeat(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	rec.Header().Set(hdrContentType, "text/event-stream")
	disconnected := make(chan struct{})
	writer := &sseAwareWriter{ResponseWriter: rec, disconnected: disconnected}

	writer.WriteHeader(http.StatusOK)
	if writer.done == nil {
		t.Fatal("no heartbeat was started for a response that committed to text/event-stream")
	}

	close(disconnected)
	select {
	case <-writer.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the heartbeat is still running for a client that disconnected")
	}
	writer.stopKeepAlive()
}

// TestSSEAwareWriter_ASecondWriteHeaderAndASecondStop_ChangeNothing covers
// the two calls a handler can repeat: a superfluous WriteHeader, which
// net/http ignores and which must not start a second heartbeat or treat the
// stream again, and a second stop, which must return at once rather than
// close the stop channel twice or wait on a heartbeat that already ended.
func TestSSEAwareWriter_ASecondWriteHeaderAndASecondStop_ChangeNothing(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	rec.Header().Set(hdrContentType, "text/event-stream")
	writer := &sseAwareWriter{ResponseWriter: rec}

	writer.WriteHeader(http.StatusOK)
	stop, done := writer.stop, writer.done
	if stop == nil {
		t.Fatal("no heartbeat was started for a response that committed to text/event-stream")
	}
	writer.WriteHeader(http.StatusInternalServerError)
	if writer.stop != stop || writer.done != done {
		t.Error("a second WriteHeader started a second heartbeat")
	}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want the first one, %d", rec.Code, http.StatusOK)
	}

	writer.stopKeepAlive()
	// A close of the closed stop channel would panic here and fail the test.
	writer.stopKeepAlive()
	if !writer.stopped {
		t.Error("the writer does not record that its heartbeat was stopped")
	}
}

// TestSSEAwareWriter_Unwrap_ExposesTheConnection pins the method
// http.NewResponseController relies on: the SDK sets write deadlines through
// the controller, and a wrapper that did not unwrap would stop it at a type
// that has no deadline to set, silently leaving every stream on the default.
func TestSSEAwareWriter_Unwrap_ExposesTheConnection(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	writer := &sseAwareWriter{ResponseWriter: rec}
	if got := writer.Unwrap(); got != http.ResponseWriter(rec) {
		t.Errorf("Unwrap() = %T, want the wrapped recorder", got)
	}
}

// TestServeStdio_TheTwoDocumentedShutdowns_ExitCleanly pins the exit status of
// the two ways an stdio session is meant to end.
//
// Neither is a failure, and saying otherwise has consequences beyond a log
// line: a nonzero status is what systemd's Restart=on-failure acts on, what
// fails a CI wrapper, and what a launcher passes outward as its own. Both used
// to arrive here as errors — a client closing its pipe returns cleanly only
// when nothing is in flight, and a signal returns ctx.Err() whether or not
// anything was open — so the only stop that exited zero was EOF on a completely
// idle server, and the everyday case did not.
//
// The two cases are distinguished by what stdin does, which is also what makes
// them deterministic: a closed pipe is EOF before anything else can happen, and
// a pipe held open cannot produce one, so the cancelled context is the only
// thing left to end the run.
func TestServeStdio_TheTwoDocumentedShutdowns_ExitCleanly(t *testing.T) {
	tests := []struct {
		name string
		// holdOpen keeps the write end of the pipe, so the reader never sees
		// EOF and the context is what ends the session.
		holdOpen bool
		// cancelFirst cancels the context before serving, standing in for a
		// signal that arrives immediately.
		cancelFirst bool
	}{
		{name: "the client closes its pipe", cancelFirst: false},
		{name: "a signal cancels the context", holdOpen: true, cancelFirst: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.holdOpen {
				heldOpenStdin(t)
			} else {
				closedStdin(t)
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancelFirst {
				cancel()
			}

			// Built on the test goroutine: the helper reports a client it
			// cannot build with t.Fatalf, which may not be called from the
			// goroutine below.
			server := newTestMCPServer(t)
			done := make(chan error, 1)
			go func() { done <- serveStdio(ctx, server) }()

			select {
			case serveErr := <-done:
				if serveErr != nil {
					t.Errorf("serveStdio() = %v, want a clean exit: this is a documented shutdown, not a failure", serveErr)
				}
			case <-time.After(testHTTPLivenessTimeout):
				t.Fatal("serveStdio did not return")
			}
		})
	}
}

// TestServeStdio_AnyOtherEnd_IsReportedAsAFailure is the counterweight to the
// two documented shutdowns: a session that ends for any other reason is a
// failure and exits non-zero, which is what a supervisor's restart policy
// acts on. A context deadline is the reachable stand-in here, since it ends
// the run without the client closing its pipe and without a cancellation.
//
// The pipe is held open throughout, and nothing here closes it to make the run
// end: the deadline alone does that. Closing the session unblocks the SDK's own
// reader (mcp.ioConn.Read selects on the connection's closed channel), so Run
// returns whether or not the operating-system read on stdin is still parked,
// and the read never reported EOF, so this is not a client hanging up either.
// An earlier version closed the pipe's read end from here to force that, which
// is precisely the shape that hung the Windows job for thirty minutes in issue
// 638: see [pipedStdin].
func TestServeStdio_AnyOtherEnd_IsReportedAsAFailure(t *testing.T) {
	heldOpenStdin(t)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	// Built on the test goroutine: the helper reports a client it cannot build
	// with t.Fatalf, which may not be called from the goroutine below.
	server := newTestMCPServer(t)
	done := make(chan error, 1)
	go func() { done <- serveStdio(ctx, server) }()

	select {
	case serveErr := <-done:
		if !errors.Is(serveErr, context.DeadlineExceeded) || !strings.Contains(serveErr.Error(), "mcp server error") {
			t.Errorf("serveStdio() = %v, want the deadline reported as a server error", serveErr)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("serveStdio did not return after its context expired")
	}
}

// TestServeStdio_ClientHangsUpMidCall_ExitsCleanly pins the shutdown that a
// client closing its pipe reaches only by timing: the client hangs up while a
// response is still being written, and the SDK reports the session's end as an
// error. That error carries the EOF as text, so errors.Is cannot find it, and
// serveStdio has to recognize the hang-up from what its own reader saw.
//
// A real session takes that path on some runs and the clean return on others,
// which left the branch measured by chance, so the session is replaced by one
// that reads the client's stdin to its end and then fails the way the SDK
// does. A context that is never cancelled keeps the signal case from
// answering for it.
func TestServeStdio_ClientHangsUpMidCall_ExitsCleanly(t *testing.T) {
	closedStdin(t)
	original := runStdioServer
	t.Cleanup(func() { runStdioServer = original })
	var consumed bool
	runStdioServer = func(_ *mcp.Server, _ context.Context, transport mcp.Transport) error {
		stdio, ok := transport.(*mcp.IOTransport)
		if !ok {
			return fmt.Errorf("transport is %T, want *mcp.IOTransport", transport)
		}
		if _, err := io.Copy(io.Discard, stdio.Reader); err != nil {
			return err
		}
		consumed = true
		return errors.New("server is closing: EOF")
	}

	server := newTestMCPServer(t)
	if err := serveStdio(context.Background(), server); err != nil {
		t.Errorf("serveStdio() = %v, want a clean exit: the client hung up, which the stdio binding calls a graceful shutdown", err)
	}
	if !consumed {
		t.Error("the session never read stdin to its end, so the hang-up was not what ended it")
	}
}

// TestReleaseStdinPipe_WithAReadParkedOnIt_Returns pins the property
// [pipedStdin] rests on: releasing a pipe that a read is parked on terminates.
//
// It asserts termination and not what the read reports, because only the first
// is portable. Closing the write end does end a parked read with EOF, but the
// close of the read end follows immediately, and on Linux its pd.evict reaches
// the parked goroutine before the pipe's hangup does, so the read reports a
// closed descriptor under either order and the error says nothing about which
// end went first. Termination does say it, on the platform where it matters:
// on Windows os.(*File).Close waits for the read to release the descriptor, and
// the single CancelIoEx it issues cannot cancel a read that has not been
// submitted yet, so with the ends closed the other way round this never
// returns.
//
// That is why the close runs on a goroutine with a deadline around it. A
// reversed order then fails this test in half a minute, rather than parking a
// cleanup forever and taking the package down with it: issue 638 cost thirty
// minutes of CI and reported every other test in the package as a failure it
// had nothing to do with.
//
// The read is primed with a byte the reader consumes, so the settle that
// follows only has to cover reaching the next read. A settle that turned out
// too short would leave this run asserting less, never asserting something
// false, which is the trade this bound is chosen for.
func TestReleaseStdinPipe_WithAReadParkedOnIt_Returns(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}

	primed := make(chan error, 1)
	parked := make(chan error, 1)
	go func() {
		var buf [1]byte
		if _, readErr := io.ReadFull(reader, buf[:]); readErr != nil {
			primed <- readErr
			return
		}
		primed <- nil
		_, readErr := reader.Read(buf[:])
		parked <- readErr
	}()

	if _, writeErr := writer.WriteString("x"); writeErr != nil {
		t.Fatalf("priming the pipe: %v", writeErr)
	}
	if primeErr := <-primed; primeErr != nil {
		t.Fatalf("the reader never consumed the priming byte: %v", primeErr)
	}
	time.Sleep(250 * time.Millisecond)

	released := make(chan struct{})
	go func() {
		defer close(released)
		releaseStdinPipe(writer, reader)
	}()
	select {
	case <-released:
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("releaseStdinPipe did not return while a read was parked on the pipe: the write end has to be closed first")
	}

	select {
	case <-parked:
	case <-time.After(testHTTPLivenessTimeout):
		t.Error("the parked read never ended")
	}
}

// endlessBytes yields a single repeated byte forever, so a body of any size
// can be posted without allocating it.
type endlessBytes struct{ b byte }

func (e endlessBytes) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = e.b
	}
	return len(p), nil
}

// readBodyHandler drains the request body and records what the read reported,
// which is where a body cap and a depth cap both surface.
func readBodyHandler(t *testing.T, observed *error) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.Copy(io.Discard, r.Body)
		*observed = err
		w.WriteHeader(http.StatusOK)
	})
}

// TestSecurityHeaders_BodyCapFollowsConfiguration verifies that the outermost
// middleware enforces the configured --max-request-body-bytes rather than a
// constant of its own.
//
// The middleware used to wrap every body in a hardcoded 10 MiB reader, and the
// SDK's configured limiter then wrapped the already-wrapped body, so above
// 10 MiB the constant always bound: a deployment raising the cap for the
// documented inline-upload workflow was silently held to about 7.5 MiB of
// binary, and the 413 it got back named a number no operator had typed. The
// deviation failed closed, which is why it is a correctness defect rather than
// a hole, but a limit that ignores its configuration is not a limit anyone can
// reason about.
func TestSecurityHeaders_BodyCapFollowsConfiguration(t *testing.T) {
	t.Parallel()
	const mib = 1 << 20
	for _, tc := range []struct {
		name       string
		configured int64
		bodyBytes  int64
		wantTooBig bool
	}{
		{"unset_falls_back_to_the_sdk_default", 0, 5 * mib, true},
		{"unset_admits_what_fits_the_default", 0, 1 * mib, false},
		{"raised_above_the_old_constant", 12 * mib, 11 * mib, false},
		{"raised_still_refuses_beyond_itself", 12 * mib, 13 * mib, true},
		{"lowered_below_the_old_constant", 1 * mib, 2 * mib, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var observed error
			handler := securityHeadersMiddleware(
				inboundLimits{maxBytes: tc.configured, maxDepth: maxInboundJSONDepth},
				readBodyHandler(t, &observed),
			)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://localhost/mcp",
				io.LimitReader(endlessBytes{b: 'a'}, tc.bodyBytes))
			handler.ServeHTTP(httptest.NewRecorder(), req)

			var tooBig *http.MaxBytesError
			if errors.As(observed, &tooBig) != tc.wantTooBig {
				t.Fatalf("body read error = %v, want too-big %v", observed, tc.wantTooBig)
			}
			if !tc.wantTooBig {
				return
			}
			want := tc.configured
			if want == 0 {
				want = mcp.DefaultMaxRequestBodyBytes
			}
			if tooBig.Limit != want {
				t.Errorf("refused at %d bytes, want the configured %d", tooBig.Limit, want)
			}
		})
	}
}

// TestSecurityHeaders_RefusesDeeplyNestedBody verifies that the front door
// refuses a body whose JSON nests past the ceiling, before any decoder sees
// it.
//
// This is the half of MP-01 a receiving middleware cannot reach. The SDK
// unmarshals params._meta into a map[string]any on EVERY method, ahead of any
// middleware, using a decoder with no depth guard that is quadratic in nesting
// depth — so a deeply nested _meta on a bare ping costs the same CPU as one on
// a tools/call, and the argument guard never gets a say. The scan here is
// streaming and linear, so it costs a pass over bytes the server was going to
// read anyway.
func TestSecurityHeaders_RefusesDeeplyNestedBody(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		depth     int
		wantRefus bool
	}{
		{"ordinary_request", 6, false},
		{"at_the_ceiling", maxInboundJSONDepth, false},
		{"one_past_the_ceiling", maxInboundJSONDepth + 1, true},
		{"the_amplification_payload", 20000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var observed error
			handler := securityHeadersMiddleware(
				inboundLimits{maxBytes: 8 << 20, maxDepth: maxInboundJSONDepth},
				readBodyHandler(t, &observed),
			)
			body := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"_meta":` +
				strings.Repeat("[", tc.depth-2) + strings.Repeat("]", tc.depth-2) + `}}`
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://localhost/mcp",
				strings.NewReader(body))
			handler.ServeHTTP(httptest.NewRecorder(), req)

			if tc.wantRefus {
				if observed == nil {
					t.Fatalf("body at depth %d was read whole, want a refusal", tc.depth)
				}
				if !strings.Contains(observed.Error(), "nests") {
					t.Errorf("refusal = %q, want it to name the nesting ceiling", observed)
				}
				return
			}
			if observed != nil {
				t.Fatalf("body at depth %d: %v", tc.depth, observed)
			}
		})
	}
}

// TestRequireInstanceAllowList verifies that HTTP mode refuses to start
// without an instance allow-list, that the escape hatch is the only way past
// it, and that the hatch itself is admitted only on a listener nobody else can
// reach.
//
// That second half is the part a reader is most likely to weaken by accident.
// The hatch reproduces the whole vulnerability below on purpose, so the only
// thing keeping it defensible is that the caller it serves is the operator:
// a loopback address or a unix socket. On a wildcard bind, which is what the
// container CMD does, it is an SSRF proxy for the network. Warning about that
// and starting anyway is what this used to do.
//
// With no --gitlab-url the resolver treated the GITLAB-URL header as a free
// choice, and admission does not compensate: the credential probe runs against
// the host the CALLER named, and reports a rejection only on an explicit 401
// or 403. So an unauthenticated caller pointing the header at a host they
// control was admitted with any string as a token, and every tool then ran
// against that host — an SSRF pivot whose responses are reflected back into
// the caller's own result. That was the shipped default, container CMD
// included. Refusing to start is the same shape as --auth-mode=oauth refusing
// without --public-url: a deployment that has not said which GitLab it serves
// has not been configured.
func TestRequireInstanceAllowList(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		hcfg    httpConfig
		wantErr string
	}{
		{
			name:    "no_instance_is_refused",
			hcfg:    httpConfig{},
			wantErr: "--gitlab-url",
		},
		{
			name: "the_escape_hatch_starts_on_a_loopback_bind",
			hcfg: httpConfig{allowAnyGitLabURL: true, addr: "127.0.0.1:8080"},
		},
		{
			name: "the_escape_hatch_starts_on_localhost",
			hcfg: httpConfig{allowAnyGitLabURL: true, addr: "localhost:8080"},
		},
		{
			name: "the_escape_hatch_starts_on_ipv6_loopback",
			hcfg: httpConfig{allowAnyGitLabURL: true, addr: "[::1]:8080"},
		},
		{
			name: "the_escape_hatch_starts_on_a_unix_socket",
			hcfg: httpConfig{allowAnyGitLabURL: true, addr: "/run/gitlab-mcp.sock"},
		},
		{
			name:    "the_escape_hatch_is_refused_on_a_wildcard_bind",
			hcfg:    httpConfig{allowAnyGitLabURL: true, addr: "0.0.0.0:8080"},
			wantErr: "--http-addr",
		},
		{
			name:    "the_escape_hatch_is_refused_on_a_portonly_bind",
			hcfg:    httpConfig{allowAnyGitLabURL: true, addr: ":8080"},
			wantErr: "--http-addr",
		},
		{
			name:    "the_escape_hatch_is_refused_on_a_routable_host",
			hcfg:    httpConfig{allowAnyGitLabURL: true, addr: "10.0.0.7:8080"},
			wantErr: "--http-addr",
		},
		{
			name:    "the_escape_hatch_is_refused_when_the_address_names_no_port",
			hcfg:    httpConfig{allowAnyGitLabURL: true, addr: "8080"},
			wantErr: "--http-addr",
		},
		{
			name:    "the_escape_hatch_is_refused_on_a_routable_ipv6_host",
			hcfg:    httpConfig{allowAnyGitLabURL: true, addr: "[2001:db8::1]:8080"},
			wantErr: "--http-addr",
		},
		{
			name: "one_instance",
			hcfg: httpConfig{gitlabURLs: repeatedFlag{"https://gitlab.example.com"}, addr: "0.0.0.0:8080"},
		},
		{
			name: "several_instances",
			hcfg: httpConfig{gitlabURLs: repeatedFlag{"https://a.example.com", "https://b.example.com"}, addr: "0.0.0.0:8080"},
		},
		{
			name: "the_escape_hatch_is_ignored_when_an_instance_is_named",
			hcfg: httpConfig{gitlabURLs: repeatedFlag{"https://a.example.com"}, allowAnyGitLabURL: true, addr: "0.0.0.0:8080"},
		},
		{
			// The singular field is an input too, for a caller that builds
			// httpConfig without the flag parser (see normalizeFixedGitLabURL).
			name: "one_instance_named_in_the_singular_field",
			hcfg: httpConfig{gitlabURL: "https://gitlab.example.com", addr: "0.0.0.0:8080"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := requireInstanceAllowList(&tc.hcfg)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("requireInstanceAllowList: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("a deployment naming no instance started, want a refusal")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q, want it to name %s", err, tc.wantErr)
			}
			if !strings.Contains(err.Error(), "--allow-any-gitlab-url") {
				t.Errorf("error = %q, want it to name the escape hatch", err)
			}
		})
	}
}

// TestListenerIsHostLocal_AName_IsJudgedByWhatItResolvesTo verifies that the
// hatch's precondition is decided by resolution rather than by spelling.
//
// `localhost` is loopback by convention, not by rule. A host whose /etc/hosts
// maps it to a routable interface binds there, and a check that accepted the
// name would open a request-forgery proxy to the network under a name that
// reads local. net.Listen resolves the same string a moment later, so this
// asks the question the bind answers, and every address the name resolves to
// has to be loopback. A name that resolves to nothing is refused: the answer
// decides whether to serve any caller's chosen host, so not knowing is a no.
func TestListenerIsHostLocal_AName_IsJudgedByWhatItResolvesTo(t *testing.T) {
	for _, tc := range []struct {
		name      string
		addr      string
		resolveTo []string
		resolveNo bool
		want      bool
	}{
		{name: "a name resolving to loopback", addr: "localhost:8080", resolveTo: []string{"127.0.0.1", "::1"}, want: true},
		{name: "a name resolving off the machine", addr: "localhost:8080", resolveTo: []string{"10.0.0.7"}},
		{name: "a name resolving to loopback and one routable address", addr: "localhost:8080", resolveTo: []string{"127.0.0.1", "10.0.0.7"}},
		{name: "a name resolving to nothing", addr: "mcp.internal:8080", resolveTo: []string{}},
		{name: "a name that does not resolve", addr: "mcp.internal:8080", resolveNo: true},
		// A literal is not resolved at all: it is already the answer, and
		// asking a resolver about it would only add a way to be wrong.
		{name: "a loopback literal", addr: "127.0.0.2:8080", resolveNo: true, want: true},
		{name: "an ipv6 loopback literal", addr: "[::1]:8080", resolveNo: true, want: true},
		{name: "a routable literal", addr: "10.0.0.7:8080", resolveNo: true},
		// A wildcard bind names no host, and it is the container CMD's bind:
		// it is refused on that emptiness alone, before any resolver is asked,
		// so a resolver answering loopback for the empty name changes nothing.
		{name: "a wildcard bind", addr: ":8080", resolveTo: []string{"127.0.0.1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := lookupHost
			lookupHost = func(string) ([]net.IP, error) {
				if tc.resolveNo {
					return nil, errors.New("no such host")
				}
				addresses := make([]net.IP, 0, len(tc.resolveTo))
				for _, literal := range tc.resolveTo {
					addresses = append(addresses, net.ParseIP(literal))
				}
				return addresses, nil
			}
			t.Cleanup(func() { lookupHost = previous })

			if got := listenerIsHostLocal(tc.addr); got != tc.want {
				t.Errorf("listenerIsHostLocal(%q) = %t, want %t", tc.addr, got, tc.want)
			}
		})
	}
}

// TestRunHTTP_RefusesWithoutAnInstance verifies the refusal at the entry point
// rather than only in the helper, so a deployment cannot reach a listener
// through some other path.
func TestRunHTTP_RefusesWithoutAnInstance(t *testing.T) {
	err := runHTTPExpectingRefusal(t, &httpConfig{
		addr:           "127.0.0.1:0",
		maxHTTPClients: config.DefaultMaxHTTPClients,
		sessionTimeout: config.DefaultSessionTimeout,
	})
	if err == nil {
		t.Fatal("runHTTP with no --gitlab-url started, want a refusal")
	}
	if !strings.Contains(err.Error(), "--gitlab-url") {
		t.Errorf("error = %q, want it to name the missing flag", err)
	}
}

// TestRunHTTP_AllowAnyGitLabURLStarts verifies that the escape hatch restores
// the old free-selection behavior for the single-user local deployment it
// exists for.
func TestRunHTTP_AllowAnyGitLabURLStarts(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()

	err := runHTTP(ctx, &httpConfig{
		// An explicit ephemeral port: with addr empty, net/http listens on
		// ":http" — real port 80 — and the test's outcome then depends on
		// whether anything on the machine already owns it.
		addr:              "127.0.0.1:0",
		allowAnyGitLabURL: true,
		maxHTTPClients:    config.DefaultMaxHTTPClients,
		sessionTimeout:    config.DefaultSessionTimeout,
		oauthCacheTTL:     config.DefaultOAuthCacheTTL,
	})
	if err != nil {
		t.Fatalf("runHTTP with --allow-any-gitlab-url: %v", err)
	}
}

// TestRunHTTP_AnnouncesThePlaintextListenerItWasConfiguredFor verifies that
// runHTTP judges the listener it was given: the address it binds, the
// certificate it serves, and the plain HTTP setting, from the flag and from
// the environment alike, the flag winning. [checkPlaintextListener] is held
// to its cases by its own test; this one holds the call to the configuration
// it is made from.
//
// The address is 192.0.2.1, a documentation address (RFC 5737) no host
// running the suite holds, so the bind fails and runHTTP returns without
// serving. The announcement comes before the bind, which is the order that
// matters: a listener that fails to come up is still one the operator asked
// to serve in plain HTTP, and saying so then costs nothing. The hardened
// mode's refusal comes before the bind too, so it is the error runHTTP
// returns, and nothing is announced beside it.
func TestRunHTTP_AnnouncesThePlaintextListenerItWasConfiguredFor(t *testing.T) {
	certPath, keyPath := rotatingPair(t, t.TempDir(), 1, time.Now())
	for _, tc := range []struct {
		name    string
		flag    string
		env     string
		tlsCert string
		tlsKey  string
		want    string
		refused bool
	}{
		{name: "plain HTTP with neither", want: plaintextListenerWarning},
		{name: "plain HTTP with the flag", flag: "true", want: plaintextListenerAllowed},
		{name: "plain HTTP with the variable", env: "true", want: plaintextListenerAllowed},
		{name: "plain HTTP with the flag at false", flag: "false", refused: true},
		{name: "plain HTTP with the variable at false", env: "false", refused: true},
		{name: "plain HTTP with the flag at true over the variable at false", flag: "true", env: "false", want: plaintextListenerAllowed},
		{name: "plain HTTP with the flag at false over the variable at true", flag: "false", env: "true", refused: true},
		{name: "TLS on the listener", tlsCert: certPath, tlsKey: keyPath},
		{name: "TLS on the listener with the variable at false", env: "false", tlsCert: certPath, tlsKey: keyPath},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GITLAB_MCP_ALLOW_PLAINTEXT_HTTP", tc.env)
			logged := captureJSONLog(t)

			// The error is the failed bind, or nil from a machine that does
			// hold the address, which the bounded run then stops; either way
			// what is asserted is the line written before it, unless the
			// hardened mode refused the listener first.
			err := runHTTPExpectingRefusal(t, plaintextListenerConfig(t, tc.flag, tc.tlsCert, tc.tlsKey))
			if (err != nil && strings.HasPrefix(err.Error(), "--allow-plaintext-http=false")) != tc.refused {
				t.Errorf("runHTTP() = %v, want the hardened mode's refusal: %t", err, tc.refused)
			}

			var want []string
			if tc.want != "" {
				want = []string{tc.want}
			}
			if announced := plaintextAnnouncements(t, logged); !slices.Equal(announced, want) {
				t.Errorf("announced %q, want %q", announced, want)
			}
		})
	}
}

// plaintextListenerConfig is the HTTP configuration of the runHTTP case
// above: a documentation address no host holds, the TLS pair it names, and
// --allow-plaintext-http passed with value unless value is empty.
func plaintextListenerConfig(t *testing.T, value, tlsCert, tlsKey string) *httpConfig {
	t.Helper()
	hcfg := &httpConfig{
		addr:           "192.0.2.1:0",
		gitlabURL:      "https://gitlab.example.com",
		maxHTTPClients: config.DefaultMaxHTTPClients,
		sessionTimeout: config.DefaultSessionTimeout,
		oauthCacheTTL:  config.DefaultOAuthCacheTTL,
		tlsCert:        tlsCert,
		tlsKey:         tlsKey,
		setFlags:       map[string]bool{},
	}
	if value != "" {
		if err := hcfg.plaintextHTTP.Set(value); err != nil {
			t.Fatal(err)
		}
		hcfg.setFlags["allow-plaintext-http"] = true
	}
	return hcfg
}

// plaintextAnnouncements are the lines about a plaintext listener among the
// records logged into buf, in order.
func plaintextAnnouncements(t *testing.T, buf *bytes.Buffer) []string {
	t.Helper()
	var announced []string
	for _, record := range decodeRecords(t, buf) {
		if msg, _ := record["msg"].(string); msg == plaintextListenerWarning || msg == plaintextListenerAllowed {
			announced = append(announced, msg)
		}
	}
	return announced
}

// TestRequireExplicitInstance verifies that a request leaving the instance
// choice to a multi-instance deployment is refused instead of being answered
// with the first published one.
//
// The resolver returned normalizedAllowed[0] when the header was absent, on
// the reasoning that a client which does not care keeps working. That holds
// for a client which does not care, not for one that cares and failed to say
// so — a proxy stripped the header, a library cannot set custom ones — and the
// token is then transmitted in full to an instance its holder never named. In
// oauth mode it is worse: both instances are advertised in the RFC 9728
// authorization_servers array and neither RFC 9728 nor MCP gives a client an
// in-band way to say which one it used, so a conformant client selecting the
// second sends its bearer to the first with no user error at all.
func TestRequireExplicitInstance(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		instances []string
		header    string
		wantErr   bool
	}{
		{"free_selection_absent_header", nil, "", false},
		{"free_selection_present_header", nil, "https://gitlab.example.com", false},
		{"one_instance_absent_header", []string{"https://a.example.com"}, "", false},
		{"one_instance_present_header", []string{"https://a.example.com"}, "https://b.example.com", false},
		{"two_instances_absent_header", []string{"https://a.example.com", "https://b.example.com"}, "", true},
		{"two_instances_blank_header", []string{"https://a.example.com", "https://b.example.com"}, "   ", true},
		{"two_instances_present_header", []string{"https://a.example.com", "https://b.example.com"}, "https://b.example.com", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://localhost/mcp", http.NoBody)
			if tc.header != "" {
				req.Header.Set(serverpool.RequestOptionGitLabURL, tc.header)
			}
			err := requireExplicitInstance(req, tc.instances)
			if tc.wantErr {
				if err == nil {
					t.Fatal("a request naming no instance was resolved, want a refusal")
				}
				if !errors.Is(err, errMissingGitLabURL) {
					t.Errorf("error = %v, want errMissingGitLabURL", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("requireExplicitInstance: %v", err)
			}
		})
	}
}

// TestMCPServerGate_MultiInstanceWithoutHeader_Refused verifies the wire
// rendering of that refusal: 400 rather than a silent choice, naming the
// instances only where the list is already public.
//
// The published set is served unauthenticated as RFC 9728
// authorization_servers in oauth mode, so naming it there helps a client that
// guessed wrong and gives away nothing. Legacy mode publishes no metadata
// document and this rejection is reached before the credential is judged, so
// echoing the list there would let any non-empty token enumerate the
// operator's instance hostnames.
func TestMCPServerGate_MultiInstanceWithoutHeader_Refused(t *testing.T) {
	t.Parallel()
	const other = "https://b.example.com"
	for _, tc := range []struct {
		name      string
		oauthMode bool
		wantNamed bool
	}{
		{"legacy_redacts_the_list", false, false},
		{"oauth_names_the_list", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gate := &mcpServerGate{
				gitlabURLs: []string{"https://a.example.com", other},
				oauthMode:  tc.oauthMode,
				challenge:  legacyAuthChallenge,
			}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://localhost/mcp", http.NoBody)
			req.Header.Set("PRIVATE-TOKEN", testToken)

			_, failure := gate.resolve(req)
			if failure == nil {
				t.Fatal("the gate resolved a request naming no instance, want a refusal")
			}
			if failure.status != http.StatusBadRequest {
				t.Errorf("status = %d, want %d", failure.status, http.StatusBadRequest)
			}
			if named := strings.Contains(failure.message, other); named != tc.wantNamed {
				t.Errorf("message = %q, names the instances = %v, want %v", failure.message, named, tc.wantNamed)
			}
			if !strings.Contains(failure.message, serverpool.RequestOptionGitLabURL) {
				t.Errorf("message = %q, want it to name the header the client must set", failure.message)
			}
		})
	}
}

// TestApplyLocalFilesystemPolicy_FollowsTheParsedFlag_NotTheArgumentScan
// verifies that the local-path policy is settled from the flag the server
// actually runs on.
//
// [toolutil] infers it once at init time by scanning os.Args, and that scanner
// stops at the first --http token while Go's flag package keeps the last one it
// parses. `--http=false --http` is the command line a launcher produces when a
// unit file carries a default and a person appends an override: the parsers
// disagree, the server listens on HTTP, and every file_path a remote caller
// sends is honored against the operator's own disk. Both rows are driven
// through the real flag parser so the divergence is measured rather than
// assumed.
func TestApplyLocalFilesystemPolicy_FollowsTheParsedFlag_NotTheArgumentScan(t *testing.T) {
	for _, tc := range []struct {
		name        string
		args        []string
		wantAllowed bool
	}{
		{name: "no flag at all is stdio", args: nil, wantAllowed: true},
		{name: "an explicit false is stdio", args: []string{"--http=false"}, wantAllowed: true},
		{name: "http refuses local paths", args: []string{"--http"}, wantAllowed: false},
		{name: "a later http beats an earlier false", args: []string{"--http=false", "--http"}, wantAllowed: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := toolutil.LocalFilesystemAccessAllowed()
			t.Cleanup(func() { toolutil.SetLocalFilesystemAccess(previous) })
			// Start from the wrong answer so a policy that never ran is
			// distinguishable from one that ran and agreed.
			toolutil.SetLocalFilesystemAccess(!tc.wantAllowed)

			withFreshFlagSet(t)
			var useHTTP bool
			flag.BoolVar(&useHTTP, "http", false, "Run MCP server in HTTP mode")
			if err := flag.CommandLine.Parse(tc.args); err != nil {
				t.Fatalf("parsing %v: %v", tc.args, err)
			}

			applyLocalFilesystemPolicy(useHTTP)

			if got := toolutil.LocalFilesystemAccessAllowed(); got != tc.wantAllowed {
				t.Errorf("local filesystem access = %v after %v, want %v", got, tc.args, tc.wantAllowed)
			}
		})
	}
}

// TestReportRetiredEnvNames_WarnsAndKeepsStarting verifies that an ordinary
// retired name is reported through the configured logger and does not stop
// startup, and that the retired name is genuinely no longer read.
//
// The second half is the one worth pinning: the warning would be just as
// convincing if the value were still being honored, which is exactly the state
// this release leaves behind.
func TestReportRetiredEnvNames_WarnsAndKeepsStarting(t *testing.T) {
	// The prefixed name is cleared rather than assumed absent: another test in
	// this package passes -log-level, and that flag writes the prefixed
	// spelling into the process environment.
	os.Unsetenv(config.EnvPrefix + "LOG_LEVEL")
	// The retired spelling on purpose: what is under test is that setting it
	// configures nothing and is reported rather than obeyed.
	t.Setenv("LOG_LEVEL", "warn")
	if got := config.Getenv("LOG_LEVEL"); got != "" {
		t.Fatalf("config.Getenv(%q) = %q, want the retired name to be read by nothing", "LOG_LEVEL", got)
	}

	var logged bytes.Buffer
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, nil)))

	if !reportRetiredEnvNames() {
		t.Error("reportRetiredEnvNames() = false for a name that only reconfigures, want startup to continue")
	}

	for _, want := range []string{"LOG_LEVEL", config.EnvPrefix + "LOG_LEVEL", "3.1.0"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(logged.String(), want) {
				t.Errorf("the startup report does not mention %q: %s", want, logged.String())
			}
		})
	}
}

// TestReportRetiredEnvNames_RefusesWhenAProtectionWasRetired verifies that a
// deployment still carrying GITLAB_READ_ONLY, GITLAB_SAFE_MODE or
// EXCLUDE_TOOLS is refused rather than started.
//
// Each of those withholds part of what the server serves, and a version that
// stopped reading one without saying so would serve writes, or an action the
// operator removed, on a deployment whose whole configuration was the request
// not to. A warning is the wrong answer because the deployments most likely to
// still carry these are the unattended ones, where nobody reads stderr.
func TestReportRetiredEnvNames_RefusesWhenAProtectionWasRetired(t *testing.T) {
	for retired, value := range map[string]string{
		"GITLAB_READ_ONLY": "true",
		"GITLAB_SAFE_MODE": "true",
		"EXCLUDE_TOOLS":    "project.delete",
	} {
		t.Run(retired, func(t *testing.T) {
			t.Setenv(retired, value)

			var logged bytes.Buffer
			previous := slog.Default()
			t.Cleanup(func() { slog.SetDefault(previous) })
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, nil)))

			if reportRetiredEnvNames() {
				t.Fatalf("reportRetiredEnvNames() = true with %s set, want startup refused", retired)
			}
			if !strings.Contains(logged.String(), retired) {
				t.Errorf("the refusal does not name %s: %s", retired, logged.String())
			}
		})
	}
}

// TestReportStartupConfiguration_ReportsInTheLogsOrder pins the order and the
// stops of what startup says about its configuration: a retired protection
// refuses before the transport is explained, and otherwise the transport is
// explained and the flags a stdio run ignores decide whether startup goes on.
//
// Not parallel: it sets environment variables and replaces the default logger.
func TestReportStartupConfiguration_ReportsInTheLogsOrder(t *testing.T) {
	auto := transportDecision{Inference: "stdin is a pipe"}
	cases := []struct {
		name          string
		retired       string
		hcfg          httpConfig
		wantStart     bool
		wantExplained bool
	}{
		{name: "a retired protection stops it before the transport", retired: "true", wantExplained: false},
		{name: "a clean start explains the transport and goes on", wantStart: true, wantExplained: true},
		{
			name:          "a stdio run asked to hold back writes stops after the transport",
			hcfg:          httpConfig{setFlags: map[string]bool{"read-only": true}, readOnly: true},
			wantExplained: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GITLAB_READ_ONLY", tc.retired)
			if tc.retired == "" {
				os.Unsetenv("GITLAB_READ_ONLY")
			}

			var logged bytes.Buffer
			previous := slog.Default()
			t.Cleanup(func() { slog.SetDefault(previous) })
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, nil)))

			if got := reportStartupConfiguration(auto, &tc.hcfg); got != tc.wantStart {
				t.Errorf("reportStartupConfiguration() = %v, want %v\n%s", got, tc.wantStart, logged.String())
			}
			if explained := strings.Contains(logged.String(), "transport inferred from stdin"); explained != tc.wantExplained {
				t.Errorf("transport explained = %v, want %v\n%s", explained, tc.wantExplained, logged.String())
			}
		})
	}
}

// TestServeHTTPOn_RequestInFlightAtShutdown_ExhaustedDrainBudgetIsNotAFailure
// pins that a connection which has not gone idle when the process context is
// cancelled costs a forced close, not a failed shutdown.
//
// The failure this replaces is the one that made "the five second bound is too
// tight under CI load" look like a load problem. A tool call waiting on GitLab
// keeps its connection out of the idle state [http.Server.Shutdown] waits for,
// so the drain budget runs out however large it is, and until now that was
// returned as "http server shutdown: context deadline exceeded" and exit 1: a
// failed unit to a supervisor and a broken build to CI, for one straggler
// connection that process exit was about to drop anyway.
//
// The GitLab stand-in never answers the project list, which is what holds the
// handler. The pool entry is warmed first on purpose: entry construction is
// bounded by the serve context, so a request still building one would abort at
// cancellation instead of holding the drain, and the test would prove nothing.
//
// The serve context states a drain budget of its own, which is also what keeps
// the test to a fraction of a second rather than the full fifteen. It has to be
// armed after the warm-up rather than declared up front, because that warm-up
// builds a catalog and costs seconds on a plain run and an order of magnitude
// more under the race detector: a deadline picked before it would expire during
// setup on exactly the slow runners this has to survive.
//
// How small that budget is does not weaken anything, because nothing here
// waits for it to be enough. The request is held open by a stand-in that never
// answers, so the budget is spent whatever its size and the forced close is
// reached the same way; what the elapsed time says is only whose budget was
// used, and any value this far below httpShutdownTimeout says it.
func TestServeHTTPOn_RequestInFlightAtShutdown_ExhaustedDrainBudgetIsNotAFailure(t *testing.T) {
	var enteredOnce, releaseOnce sync.Once
	entered := make(chan struct{})
	release := make(chan struct{})

	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v4/version":
			w.Header().Set(hdrContentType, mimeJSON)
			_, _ = w.Write([]byte(`{"version":"16.0.0","revision":"test"}`))
		case strings.HasPrefix(r.URL.Path, "/api/v4/projects"):
			enteredOnce.Do(func() { close(entered) })
			<-release
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gitlab.Close)
	// Registered after the server's own close so it runs before it: Close
	// waits for outstanding requests, and the handler above is one.
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })

	inner, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &armedDeadlineContext{Context: inner}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()

	errCh := serveHTTPInBackground(t, ctx, statelessTestConfig(gitlab.URL, true), listener)
	waitForHTTPServerReady(t, addr, errCh)

	warm := postStatelessJSONRPC(t, addr, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	warm.Body.Close()

	callDone := make(chan struct{})
	go func() {
		defer close(callDone)
		body := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"gitlab_execute_action",` +
			`"arguments":{"action":"project.list","params":{}}}}`
		req, reqErr := http.NewRequestWithContext(context.Background(), http.MethodPost,
			"http://"+addr, strings.NewReader(body))
		if reqErr != nil {
			t.Errorf("build the tool call that shutdown must find in flight: %v", reqErr)
			return
		}
		req.Header.Set(hdrContentType, mimeJSON)
		req.Header.Set("Accept", mimeJSONSSE)
		req.Header.Set("PRIVATE-TOKEN", testToken)
		if resp, doErr := testHTTPClient.Do(req); doErr == nil {
			resp.Body.Close()
		}
	}()
	// Releasing here rather than leaving it to the cleanup registered above:
	// this one runs first, and on the happy path the forced close ends the
	// request for it. On a failure path between here and the shutdown there is
	// no forced close, so waiting first would wait on a handler nothing has
	// released, and the request would sit there for the client's full timeout.
	// A failing test must not also hang.
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		<-callDone
	})

	select {
	case <-entered:
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("the tool call never reached the GitLab stand-in, so no request was in flight at shutdown")
	}

	const budget = 300 * time.Millisecond
	ctx.arm(time.Now().Add(budget))
	start := time.Now()
	cancel()
	select {
	case serveErr := <-errCh:
		if serveErr != nil {
			t.Fatalf("serveHTTPOn() = %v after %s, want a clean stop: a connection that has not gone idle is not a process failure",
				serveErr, time.Since(start))
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatalf("serveHTTPOn() did not return within %s of cancellation", testHTTPLivenessTimeout)
	}
	// The stated budget is what bounded the drain, not httpShutdownTimeout:
	// with the constant in charge this is the full fifteen seconds.
	if elapsed := time.Since(start); elapsed >= httpShutdownTimeout {
		t.Errorf("the drain took %s with a stated budget of %s, want the caller's budget to bound it",
			elapsed, budget)
	}
}

// armedDeadlineContext is a context that gains a deadline when the test arms
// it, and never fires [context.Context.Done] because of it.
//
// It exists for the one shape in which a caller-stated drain budget is
// meaningful: a deadline still in the future when cancellation ends the
// serving. A plain [context.WithTimeout] cannot express it in a test whose
// setup cost varies by an order of magnitude, since the deadline would have to
// be picked before the setup it must outlast.
type armedDeadlineContext struct {
	context.Context

	mu       sync.Mutex
	deadline time.Time
}

// arm sets the deadline the context reports from now on.
func (c *armedDeadlineContext) arm(at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadline = at
}

// Deadline reports the armed deadline, and none until arm is called.
func (c *armedDeadlineContext) Deadline() (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.deadline, !c.deadline.IsZero()
}

// TestShutdownHTTPServer_CallersDeadline_BoundsTheDrain pins that the drain
// budget comes from the caller's deadline when the caller stated a tighter one,
// which is the rule [telemetry.Provider.Shutdown] follows.
//
// Both cases hold a request in flight, so the budget is genuinely spent rather
// than short-circuited by an idle server, and both must end without an error.
// The elapsed time is what says whose budget was used, so the ceiling is the
// caller's own budget plus a tolerance rather than a round number: an upper
// bound loose enough to admit some fixed budget of the implementation's own
// would stay green with the very bug this test exists to catch.
func TestShutdownHTTPServer_CallersDeadline_BoundsTheDrain(t *testing.T) {
	// drainTolerance is how much longer than the caller's budget the drain may
	// take. Shutdown selects on the deadline, so it returns as that passes and
	// what remains is goroutine scheduling plus the forced close, measured in
	// milliseconds. Two seconds is loose enough for a loaded runner under the
	// race detector and still tight enough to fail any implementation that
	// substituted a budget of its own, the smallest this project has shipped
	// being five seconds.
	const drainTolerance = 2 * time.Second

	cases := []struct {
		name      string
		remaining time.Duration
		atLeast   time.Duration
	}{
		{
			name: "tighter than the default",
			// Any budget well under the smallest one ever shipped will do:
			// what is read off the clock is which budget was used, and
			// Shutdown returns as the deadline passes rather than after some
			// fixed share of it. A larger number here would be the same
			// assertion spending longer to make.
			remaining: 300 * time.Millisecond,
			// Proves the drain happened at all rather than being skipped.
			atLeast: 150 * time.Millisecond,
		},
		{
			name:      "already passed",
			remaining: -time.Second,
			atLeast:   0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			httpServer := blockedHTTPServer(t)

			// The serve context is always done by the time the drain starts,
			// which is exactly what makes a past deadline reachable here.
			ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(tc.remaining))
			cancel()

			start := time.Now()
			if err := shutdownHTTPServer(ctx, httpServer); err != nil {
				t.Fatalf("shutdownHTTPServer() = %v, want a clean stop", err)
			}
			elapsed := time.Since(start)
			atMost := max(tc.remaining, 0) + drainTolerance
			if elapsed < tc.atLeast || elapsed > atMost {
				t.Errorf("drain took %s, want between %s and %s: the budget did not come from the caller",
					elapsed, tc.atLeast, atMost)
			}
		})
	}
}

// TestShutdownHTTPServer_NothingInFlight_ReturnsWithoutSpendingTheBudget pins
// that a clean drain costs nothing, which is why the size of the default budget
// is not a service-level objective: an idle server stops in milliseconds on any
// runner, quick or slow.
func TestShutdownHTTPServer_NothingInFlight_ReturnsWithoutSpendingTheBudget(t *testing.T) {
	httpServer := newHTTPServer("", http.NotFoundHandler(), defaultHTTPIdleTimeout)
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = httpServer.Serve(listener) }()

	start := time.Now()
	if shutdownErr := shutdownHTTPServer(t.Context(), httpServer); shutdownErr != nil {
		t.Fatalf("shutdownHTTPServer() = %v, want a clean stop", shutdownErr)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("draining an idle server took %s, want a prompt return", elapsed)
	}
}

// closeFailingListener is a listener whose socket the kernel will not
// release: Close closes the underlying socket, so the serve loop ends the way
// it always does, and still reports an error.
type closeFailingListener struct {
	net.Listener
	closeErr error
}

func (l *closeFailingListener) Close() error {
	_ = l.Listener.Close()
	return l.closeErr
}

// TestShutdownHTTPServer_AListenerThatWillNotClose_IsReported covers the one
// error the drain still reports after an exhausted budget stopped being one.
//
// A listener whose close fails is a real failure rather than a late
// connection: nothing was drained badly, the socket itself could not be
// released, and the process is about to exit believing it was. Shutdown
// carries that error out once the server is idle, and it must not be
// mistaken for the budget running out, which is answered with a forced close
// and no error at all.
func TestShutdownHTTPServer_AListenerThatWillNotClose_IsReported(t *testing.T) {
	bound, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	listener := &closeFailingListener{Listener: bound, closeErr: errors.New("socket held by the kernel")}
	httpServer := newHTTPServer("", http.NotFoundHandler(), defaultHTTPIdleTimeout)
	served := make(chan error, 1)
	go func() { served <- httpServer.Serve(listener) }()
	// One answered request proves Serve is tracking the listener, so the
	// drain has a listener to close rather than racing the serve loop's start.
	req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+bound.Addr().String()+"/", nil)
	if reqErr != nil {
		t.Fatalf("build request: %v", reqErr)
	}
	resp, doErr := testHTTPClient.Do(req)
	if doErr != nil {
		t.Fatalf("request: %v", doErr)
	}
	readAndCloseBody(t, resp)
	testHTTPClient.CloseIdleConnections()

	shutdownErr := shutdownHTTPServer(t.Context(), httpServer)
	if shutdownErr == nil {
		t.Fatal("shutdownHTTPServer() = nil, want the listener's close failure reported")
	}
	if !strings.Contains(shutdownErr.Error(), "http server shutdown") || !errors.Is(shutdownErr, listener.closeErr) {
		t.Errorf("shutdownHTTPServer() = %q, want the drain's wrapping of the listener's error", shutdownErr)
	}
	select {
	case serveErr := <-served:
		if !errors.Is(serveErr, http.ErrServerClosed) {
			t.Errorf("Serve() = %v, want ErrServerClosed: the socket itself was closed", serveErr)
		}
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("Serve did not return after the listener was closed")
	}
}

// TestHTTPShutdownBudget_TakesTheSmallerOfTheDefaultAndTheCallersDeadline
// verifies the arithmetic on its own, with no server to drain.
//
// The non-positive case is the one worth pinning: a deadline in the past is
// honored literally rather than clamped back up to the default, because the
// drain escalates to a forced close instead of reporting a failure, so a caller
// with no time left gets exactly that.
func TestHTTPShutdownBudget_TakesTheSmallerOfTheDefaultAndTheCallersDeadline(t *testing.T) {
	cases := []struct {
		name      string
		ctx       context.Context
		wantExact time.Duration
		wantRange [2]time.Duration
	}{
		{name: "no deadline", ctx: context.Background(), wantExact: httpShutdownTimeout},
		{
			name:      "deadline beyond the default",
			ctx:       cancelledDeadlineContext(t, httpShutdownTimeout+time.Minute),
			wantExact: httpShutdownTimeout,
		},
		{
			name:      "deadline inside the default",
			ctx:       cancelledDeadlineContext(t, 2*time.Second),
			wantRange: [2]time.Duration{time.Second, 2 * time.Second},
		},
		{
			name:      "deadline already passed",
			ctx:       cancelledDeadlineContext(t, -time.Second),
			wantRange: [2]time.Duration{-time.Hour, 0},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := httpShutdownBudget(tc.ctx)
			if tc.wantExact != 0 {
				if got != tc.wantExact {
					t.Errorf("httpShutdownBudget() = %s, want %s", got, tc.wantExact)
				}
				return
			}
			if got < tc.wantRange[0] || got > tc.wantRange[1] {
				t.Errorf("httpShutdownBudget() = %s, want between %s and %s", got, tc.wantRange[0], tc.wantRange[1])
			}
		})
	}
}

// TestHTTPShutdownTimeout_SitsInsideTheBracketItsCommentArgues holds the drain
// budget to the two bounds its own comment derives, which nothing else does:
// every other test reads the constant back through the code that uses it. It
// must stay above the ten seconds test/e2e/http gives the binary to exit after
// SIGTERM, or a drain hung on a stream becomes indistinguishable from a prompt
// exit; and there is nothing to buy past the thirty seconds Kubernetes waits,
// the longest of the usual supervisors, because the process is killed there.
func TestHTTPShutdownTimeout_SitsInsideTheBracketItsCommentArgues(t *testing.T) {
	if httpShutdownTimeout <= 10*time.Second || httpShutdownTimeout > 30*time.Second {
		t.Errorf("httpShutdownTimeout = %s, want above 10s and at most 30s", httpShutdownTimeout)
	}
}

// TestStartServing_AServerClosedOnPurpose_ReportsNoFailure covers the channel
// the serve loop reports on. Close is how every orderly stop ends Serve, and
// it does so with http.ErrServerClosed; the channel must close empty then, or
// a caller waiting on it reads an ordinary shutdown as a serve failure. A
// listener that is already gone is the failure case beside it.
func TestStartServing_AServerClosedOnPurpose_ReportsNoFailure(t *testing.T) {
	for _, tc := range []struct {
		name       string
		closeFirst bool
		wantErr    bool
	}{
		{name: "closed on purpose"},
		{name: "a listener already gone", closeFirst: true, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatalf("listen: %v", err)
			}
			if tc.closeFirst {
				_ = listener.Close()
			}
			httpServer := &http.Server{Handler: http.NotFoundHandler(), ReadHeaderTimeout: time.Second}

			serverErr, startErr := startServing(t.Context(), &config.Config{}, httpServer, listener.Addr().String(), listener)
			if startErr != nil {
				t.Fatalf("startServing: %v", startErr)
			}
			if !tc.closeFirst {
				_ = httpServer.Close()
			}

			select {
			case reported, open := <-serverErr:
				if gotErr := open && reported != nil; gotErr != tc.wantErr {
					t.Errorf("serve failure reported = %t (%v), want %t", gotErr, reported, tc.wantErr)
				}
			case <-time.After(testHTTPLivenessTimeout):
				t.Fatal("the serve loop reported nothing after it stopped")
			}
		})
	}
}

// cancelledDeadlineContext returns a context whose deadline is the given
// distance from now, already cancelled so it matches the state the drain sees:
// the serve context is done before the budget is ever computed.
func cancelledDeadlineContext(t *testing.T, in time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(in))
	cancel()
	return ctx
}

// blockedHTTPServer starts an [http.Server] on a loopback listener with a
// handler that never returns, and comes back only once a request is provably in
// flight, so draining it is guaranteed to spend the whole budget.
func blockedHTTPServer(t *testing.T) *http.Server {
	t.Helper()

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	return blockedHTTPServerOn(t, listener)
}

// blockedHTTPServerOn is [blockedHTTPServer] serving on a listener the caller
// supplies, for the tests that need to see what the server does with it.
func blockedHTTPServerOn(t *testing.T, listener net.Listener) *http.Server {
	t.Helper()

	var enteredOnce sync.Once
	entered := make(chan struct{})
	release := make(chan struct{})
	httpServer := newHTTPServer("", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		enteredOnce.Do(func() { close(entered) })
		<-release
	}), defaultHTTPIdleTimeout)

	go func() { _ = httpServer.Serve(listener) }()

	callDone := make(chan struct{})
	// Registered before the release so it runs after it: the handler cannot
	// return, and so the request cannot finish, until release is closed.
	t.Cleanup(func() { <-callDone })
	t.Cleanup(func() { close(release) })

	go func() {
		defer close(callDone)
		req, reqErr := http.NewRequestWithContext(context.Background(), http.MethodGet,
			"http://"+listener.Addr().String(), nil)
		if reqErr != nil {
			t.Errorf("build the request that must be in flight during the drain: %v", reqErr)
			return
		}
		if resp, doErr := testHTTPClient.Do(req); doErr == nil {
			resp.Body.Close()
		}
	}()

	select {
	case <-entered:
	case <-time.After(testHTTPLivenessTimeout):
		t.Fatal("the blocking handler never ran, so nothing was in flight to drain")
	}
	return httpServer
}

// TestManifestShareKey_NamesTheSharedCatalogAndItsNarrowing verifies the key
// the tool manifest is shared under: nothing for a catalog nobody shared, so
// that server keeps a private manifest, and for a shared one the surface, the
// origin, the narrowing, the parameter-schema mode and the capability surface,
// so two configurations that would list different tools never share one.
func TestManifestShareKey_NamesTheSharedCatalogAndItsNarrowing(t *testing.T) {
	cfg := &config.ServerConfig{Tier: edition.Free, Build: edition.BuildEnterprise, ReadOnly: true, MetaParamSchema: "compact"}
	if got := manifestShareKey(config.ToolSurfaceMeta, config.CapabilitySurfaceFull, cfg, actioncatalog.NewCatalog()); got != "" {
		t.Errorf("manifestShareKey(private catalog) = %q, want empty", got)
	}
	shared, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	got := manifestShareKey(config.ToolSurfaceMeta, config.CapabilitySurfaceFull, cfg, shared)
	parts := map[string]string{
		"surface":            "meta|",
		"origin":             fmt.Sprintf("%p", shared.SharedOrigin()),
		"narrowing":          tools.CatalogFilterKey(cfg),
		"schema mode":        "schema=compact",
		"capability surface": "capability=" + config.CapabilitySurfaceFull,
	}
	for name, part := range parts {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(got, part) {
				t.Errorf("manifestShareKey() = %q, want it to carry %q", got, part)
			}
		})
	}
	if manifestShareKey(config.ToolSurfaceMeta, config.CapabilitySurfaceMinimal, cfg, shared) == got {
		t.Error("two capability surfaces produced one manifest key")
	}
}

// TestServerCardSubscriptions_AvailabilityFollowsTheTransport checks that the
// card says which of the two subscription methods this deployment can answer.
//
// The block's own contract is that both methods are listed, because the block
// describes the binary, while `available` states what this deployment answers.
// On HTTP the two are exactly complementary and nothing in between: a stateful
// deployment strips protocol 2026-07-28 from the versions it advertises, since
// listing it would hand a client the one answer that cannot work, so a listen
// is unreachable there and the legacy subscribe is the one that works. The card
// used to hard-code the listen as available and contradict the same binary's
// handshake, which is the one reader that cannot check for itself: a card is
// fetched before connecting.
func TestServerCardSubscriptions_AvailabilityFollowsTheTransport(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		stateless  bool
		wantListen bool
	}{
		{name: "stateless serves the listen", stateless: true, wantListen: true},
		{name: "stateful serves the legacy subscribe", stateless: false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			block := serverCardSubscriptions(&config.Config{
				CapabilitySurface: config.CapabilitySurfaceFull,
				Stateless:         testCase.stateless,
			})
			if block == nil {
				t.Fatal("the full capability surface published no subscription block")
			}
			methods, ok := block["methods"].(map[string]any)
			if !ok {
				t.Fatalf("methods = %v, want a map of the two methods", block["methods"])
			}

			listen, listenOK := methods["subscriptions/listen"].(map[string]any)
			legacy, legacyOK := methods["resources/subscribe"].(map[string]any)
			if !listenOK || !legacyOK {
				t.Fatalf("methods = %v, want both subscription methods listed whatever this deployment answers", methods)
			}
			if listen["available"] != testCase.wantListen {
				t.Errorf("subscriptions/listen available = %v, want %v", listen["available"], testCase.wantListen)
			}
			if legacy["available"] != !testCase.wantListen {
				t.Errorf("resources/subscribe available = %v, want %v", legacy["available"], !testCase.wantListen)
			}
			// The revision a client must negotiate to send a listen at all,
			// whichever transport this deployment runs: an earlier one would
			// tell a client the method exists where the handshake refuses it.
			if listen["since_protocol"] != protocolVersionStatelessOnly {
				t.Errorf("subscriptions/listen since_protocol = %v, want %q, the revision that introduced it", listen["since_protocol"], protocolVersionStatelessOnly)
			}
		})
	}
}

// TestServerCardSubscriptions_PublishesTheEndingVocabulary pins the list a
// client branches on.
//
// The reasons are only useful if a client can learn them without meeting each
// one in production, so the card carries the whole closed set and the key it
// arrives under. The list is built from [watchEndReasons] rather than written
// out again, and this is what keeps the constants, the card and the capability
// reference describing one vocabulary: a reason added to the constants without
// being added to the slice fails here.
func TestServerCardSubscriptions_PublishesTheEndingVocabulary(t *testing.T) {
	t.Parallel()

	block := serverCardSubscriptions(&config.Config{CapabilitySurface: config.CapabilitySurfaceFull})
	if block == nil {
		t.Fatal("the full capability surface published no subscription block")
	}

	if got := block["end_reason_meta_key"]; got != watchEndMetaKey {
		t.Errorf("end_reason_meta_key = %v, want %q", got, watchEndMetaKey)
	}
	reasons, ok := block["end_reasons"].([]string)
	if !ok {
		t.Fatalf("end_reasons = %v, want the vocabulary as a list of strings", block["end_reasons"])
	}
	want := []string{
		"credential_evicted",
		"credential_reset",
		"credential_revoked",
		"credential_insufficient",
		"resource_gone",
		"lifetime_reached",
		"watcher_evicted",
		"shutdown",
	}
	if !slices.Equal(reasons, want) {
		t.Errorf("end_reasons = %v, want %v; the documented vocabulary and the served one have to be one list",
			reasons, want)
	}

	// The card is serialized, so a value that does not survive JSON would be
	// published as something else or not at all.
	encoded, err := json.Marshal(block)
	if err != nil {
		t.Fatalf("marshaling the subscription block: %v", err)
	}
	for _, reason := range want {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			if !strings.Contains(string(encoded), `"`+reason+`"`) {
				t.Errorf("the serialized card does not name %q:\n%s", reason, encoded)
			}
		})
	}
}

// TestDependencies_TestSupport_NeverReachesTheServerBinary verifies that the
// test-only packages stay out of what a user downloads.
//
// internal/graphqlschema embeds the pinned GitLab schema, close to a megabyte of
// SDL text, and exists
// for two readers: the test transport, which judges every document a test
// sends, and the audit that judges the ones no test reaches. Neither runs in
// the server. internal/testutil carries that schema plus net/http/httptest and
// is imported only from _test.go files. internal/freshness reads the harness
// setting that defers a committed-artifact comparison and imports testing for
// the skip it performs, which belongs in a test binary and nowhere else.
// internal/testutil/e2ecalls is the record the end-to-end harness writes and
// cmd/audit_e2e_coverage reads, internal/testutil/e2erelease is the rule both
// of them stop a run on when the GitLab under test is newer than the
// fine-grained action table, internal/testutil/shardio is the shard
// mechanism under it, internal/testutil/modelrecord is the record the model
// evaluation run writes and cmd/gen_model_results reads,
// internal/testutil/modelcorpus is the corpus that run is driven from,
// internal/testutil/modelscore is the scorer that reads a record back against
// that corpus, internal/testutil/serialtypecheck is the blank import that
// serializes go/packages under the race detector, and
// internal/testutil/netfixture is the dead address, the silent one and the
// stoppable server tests use where they used to close an httptest server or
// need an instance that never answers; each is named here
// in its own right because this list matches exact import paths, so
// internal/testutil does not cover a subpackage of it.
//
// The scorer is the one of them that would cost nothing to link and still
// belongs out: it imports internal/tools for the action catalog, which the
// binary already carries, so its arrival would be invisible in a binary size
// and would mean that scoring code had become part of the server. The
// serializer would cost nothing in size either, and would change behavior
// instead: it sets GOMAXPROCS to one when a race build initializes it, so the
// race-built server the transport modules drive would run on one processor.
//
// Today all eleven stay out by accident, because nothing in the server's import
// graph happens to reach them. This makes it hold on purpose: the day somebody
// imports test support from production code, this is the check that says so,
// and it says so before the binary grows.
func TestDependencies_TestSupport_NeverReachesTheServerBinary(t *testing.T) {
	const modulePrefix = "github.com/jmrplens/gitlab-mcp-server/v3/"
	forbidden := []string{
		"internal/testutil",
		"internal/testutil/e2ecalls",
		"internal/testutil/e2erelease",
		"internal/testutil/shardio",
		"internal/testutil/modelrecord",
		"internal/testutil/modelcorpus",
		"internal/testutil/modelscore",
		"internal/testutil/serialtypecheck",
		"internal/testutil/netfixture",
		"internal/testutil/docblocks",
		"internal/graphqlschema",
		"internal/freshness",
	}

	// The package list is asked of the toolchain rather than derived from the
	// source, because an indirect import through any of the 250 packages in
	// between is exactly the case a source scan would miss.
	listed, err := exec.CommandContext(t.Context(), "go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list -deps .: %v", err)
	}
	linked := map[string]bool{}
	for line := range strings.SplitSeq(string(listed), "\n") {
		linked[strings.TrimSpace(line)] = true
	}
	if !linked[modulePrefix+"internal/tools"] {
		t.Fatalf("go list -deps . named %d package(s) and not internal/tools, so it is not listing this binary's imports", len(linked))
	}

	for _, pkg := range forbidden {
		t.Run(pkg, func(t *testing.T) {
			if linked[modulePrefix+pkg] {
				t.Errorf("cmd/server links %s: test support has reached production code, and the pinned GraphQL schema now ships in the binary a user downloads", pkg)
			}
		})
	}
}

// TestTelemetryShutdownTimeout_IsABoundRatherThanZero pins the one constant
// that decides how long the final telemetry flush may take.
//
// Mutation testing reported `5 * time.Second` changed to `5 / time.Second`, a
// constant-initializer mutation that evaluates to 0, surviving the whole
// package suite. A zero there is not a shorter bound: context.WithTimeout with
// a non-positive duration returns a context that is already past its deadline,
// so the flush this defer exists to perform is cancelled before it starts and
// every span, metric and log the process still held is dropped on exit. The
// telemetry would go missing exactly at the moment a crash makes it most
// wanted, and nothing anywhere would say so.
//
// Asserted against its magnitude rather than against itself: comparing the
// constant with the constant is the shape that let this survive.
func TestTelemetryShutdownTimeout_IsABoundRatherThanZero(t *testing.T) {
	if telemetryShutdownTimeout <= 0 {
		t.Fatalf("telemetryShutdownTimeout = %v; a non-positive duration makes context.WithTimeout return an already-expired context, so the final flush is cancelled before it runs",
			telemetryShutdownTimeout)
	}
	if telemetryShutdownTimeout > time.Minute {
		t.Errorf("telemetryShutdownTimeout = %v, want at most a minute: a process that will not exit is worse than telemetry that did not flush",
			telemetryShutdownTimeout)
	}
}

// TestStdioStartupDrainTimeout_OutlastsTheWorkItWaitsFor pins the drain's
// default, which the tests of runStdio shorten and so cannot see.
//
// When serving ends, the startup work is cancelled first, so what the drain
// waits for is at most a catalog build a moment from finishing. A drain that
// collapsed to zero would not wait at all: the select would choose at random
// between a startup that had finished and a timer that had already fired, so a
// catalog failure would be reported on some runs and not on others, and on
// the rest the startup goroutine would outlive runStdio and keep logging. It
// is also what a person pressing Ctrl-C waits on, so it stays below the
// budget an HTTP deployment gives its own in-flight requests.
func TestStdioStartupDrainTimeout_OutlastsTheWorkItWaitsFor(t *testing.T) {
	if stdioStartupDrainTimeout < time.Second {
		t.Errorf("stdioStartupDrainTimeout = %s, want at least a second: a cancelled catalog build takes a few hundred milliseconds to return",
			stdioStartupDrainTimeout)
	}
	if stdioStartupDrainTimeout >= httpShutdownTimeout {
		t.Errorf("stdioStartupDrainTimeout = %s, want below the %s httpShutdownTimeout: it is a backstop, not a budget",
			stdioStartupDrainTimeout, httpShutdownTimeout)
	}
}

// TestMetricHostsFor_EachModeDeclaresWhoChoseTheInstance asserts the one
// decision that bounds the http.client metric's server.address label.
//
// Which hosts the metric may name follows from who picks the instance: a flag
// list and a pinned GITLAB_URL are the operator's choice and are declared, and
// the free-selection HTTP mode declares nothing, so a caller's hostname lands
// on the other bucket instead of minting a series. Taken inside startup, the
// decision was asserted by nothing: five mutants of its switch, including the
// one that hands free selection the default host, survived the whole suite.
func TestMetricHostsFor_EachModeDeclaresWhoChoseTheInstance(t *testing.T) {
	cases := []struct {
		name   string
		hcfg   *httpConfig
		envURL string
		want   []string
	}{
		{
			name: "http flags name the instances, so the metric names them",
			hcfg: &httpConfig{gitlabURLs: []string{"https://one.example.com", "https://two.example.com/"}},
			want: []string{"one.example.com", "two.example.com"},
		},
		{
			name:   "a flag list wins over the environment",
			hcfg:   &httpConfig{gitlabURLs: []string{"https://flag.example.com"}},
			envURL: "https://env.example.com",
			want:   []string{"flag.example.com"},
		},
		{
			// A bare word parses, as a path, and names no host: it has no
			// label to declare, and the URL itself fails where it is used.
			name: "an entry that names no host declares nothing",
			hcfg: &httpConfig{gitlabURLs: []string{"gitlab-without-a-scheme", "https://named.example.com"}},
			want: []string{"named.example.com"},
		},
		{
			name:   "the env overlay pins an HTTP deployment the same way the flag does",
			hcfg:   &httpConfig{},
			envURL: "https://env.example.com",
			want:   []string{"env.example.com"},
		},
		{
			name: "free selection declares no host at all",
			hcfg: &httpConfig{},
			want: nil,
		},
		{
			name:   "stdio declares the instance it was configured with",
			envURL: "https://stdio.example.com",
			want:   []string{"stdio.example.com"},
		},
		{
			name: "stdio with nothing configured declares the default instance",
			want: []string{"gitlab.com"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := metricHostsFor(tc.hcfg, tc.envURL)
			if !slices.Equal(got, tc.want) {
				t.Errorf("metricHostsFor(%+v, %q) = %v, want %v", tc.hcfg, tc.envURL, got, tc.want)
			}
		})
	}

	// The default case is the one whose expectation is written down twice, so
	// pin it to the constant rather than to the spelling above.
	if want := "gitlab.com"; !strings.Contains(config.DefaultGitLabURL, want) {
		t.Fatalf("config.DefaultGitLabURL = %q, which no longer contains %q: the default-instance case above is asserting a host the server does not use",
			config.DefaultGitLabURL, want)
	}
}

// undocumentedFlags are the flags the curated help deliberately leaves out,
// each with the reason it is left out.
//
// A declaration here is a claim that an operator reading -h is not worse off
// for its absence, so each has to be a flag that is either an alias of
// something documented or one nobody types.
var undocumentedFlags = map[string]string{
	"h": "the short spelling of -help, which prints this help; documenting the alias inside its own output tells a reader nothing they are not already looking at",
}

// TestPrintHelp_DocumentsEveryFlag holds the curated help to the flags the
// binary actually registers.
//
// The help is hand-written, and the tests beside it check individual entries
// that were once wrong. Nothing checked the set, so a flag added without a help
// entry was discoverable only through the flag package's own output, which is
// the output -h exists to replace: an operator who does not already know the
// flag's name cannot find it. Four settings were added in exactly that state
// before this test existed.
//
// The names are every flag main registers, read off a fresh flag set after
// main has run with -version ([registeredFlagNames]); the flags env_flags.go
// registers are named by its table as well, as they were when the names came
// from a read of main.go's source that did not see them:
// -allow-private-instances and -description-substitutions were missing from
// the help until the table was read here too.
func TestPrintHelp_DocumentsEveryFlag(t *testing.T) {
	stdout := captureStdout(t)
	printHelp()
	help := stdout()

	names := registeredFlagNames(t)
	for _, entry := range envBackedFlags {
		names = append(names, entry.flagName)
	}
	var missing []string
	for _, name := range names {
		if _, declared := undocumentedFlags[name]; declared {
			continue
		}
		// The help writes a flag as "-name", with its type or its value after
		// it, so the name followed by a space or a newline is the entry.
		if !strings.Contains(help, "-"+name+" ") && !strings.Contains(help, "-"+name+"\n") {
			missing = append(missing, name)
		}
	}

	slices.Sort(missing)
	for _, name := range missing {
		t.Errorf("-%s is registered but the curated help never names it; add an entry or declare it in undocumentedFlags", name)
	}
}

// TestUndocumentedFlags_StillExist keeps the declaration table honest in the
// other direction: an entry for a flag that has been removed or renamed
// excuses nothing and would quietly widen the check the day a new flag took
// that name.
func TestUndocumentedFlags_StillExist(t *testing.T) {
	registered := map[string]bool{}
	for _, name := range registeredFlagNames(t) {
		registered[name] = true
	}

	for name, reason := range undocumentedFlags {
		if !registered[name] {
			t.Errorf("undocumentedFlags declares -%s (%s), which the binary no longer registers", name, reason)
		}
	}
}

// registeredFlagNames returns every flag main registers, in name order, but
// the flags of removed settings: those are registered only so that a command
// line still passing one starts and is told it does nothing, and the help
// leaves them out on purpose. main runs with -version on a fresh flag set, so
// the registrations are the binary's own rather than a reading of its source.
func registeredFlagNames(t *testing.T) []string {
	t.Helper()
	removed := map[string]bool{}
	for _, setting := range config.RemovedSettings() {
		removed[setting.Flag] = true
	}
	var names []string
	for name := range mainRegisteredFlags(t) {
		if !removed[name] {
			names = append(names, name)
		}
	}
	if len(names) < 60 {
		t.Fatalf("main registered %d flags; the test is not seeing its registrations", len(names))
	}
	slices.Sort(names)
	return names
}

// mainRegisteredFlags runs main with -version on a fresh flag set and returns
// every flag it registered, keyed by name.
func mainRegisteredFlags(t *testing.T) map[string]*flag.Flag {
	t.Helper()
	withFreshFlagSet(t)
	originalArgs := os.Args
	os.Args = []string{"gitlab-mcp-server", "-version"}
	t.Cleanup(func() { os.Args = originalArgs })
	stdout := captureStdout(t)

	main()
	_ = stdout()

	registered := map[string]*flag.Flag{}
	flag.CommandLine.VisitAll(func(f *flag.Flag) { registered[f.Name] = f })
	return registered
}

// TestHTTPStartupAttrs_AnnounceTheSessionCeilingOnlyWhereSessionsAreKept holds
// what the startup line tells an operator about the process's own ceilings:
// the held-call figure on every deployment, and the session figure only on one
// that keeps sessions, since on the stateless transport it bounds nothing.
func TestHTTPStartupAttrs_AnnounceTheSessionCeilingOnlyWhereSessionsAreKept(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		stateless bool
	}{
		{name: "stateless", stateless: true},
		{name: "stateful"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			announced := map[string]any{}
			attrs := httpStartupAttrs(&config.Config{Stateless: tc.stateless}, ":8080")
			for i := 0; i+1 < len(attrs); i += 2 {
				announced[attrs[i].(string)] = attrs[i+1]
			}
			if got := announced["held_requests_per_process"]; got != processHeldRequests.limit {
				t.Errorf("held_requests_per_process = %v, want %d", got, processHeldRequests.limit)
			}
			sessions, ok := announced["stateful_sessions_per_process"]
			if ok == tc.stateless || (ok && sessions != processStatefulSessions.limit) {
				t.Errorf("stateful_sessions_per_process = %v (announced %v) on a deployment stateless %v, "+
					"want %d announced only where sessions are kept", sessions, ok, tc.stateless, processStatefulSessions.limit)
			}
			if got := announced["config_digest"]; got == nil || got == "" {
				t.Error("the line lost the attributes after the session figure")
			}
		})
	}
}

// TestWarnStatefulSessions_TellsWhatTheTransportAndAZeroTimeoutCost holds the
// startup warnings of a deployment that keeps sessions: the transport is a
// legacy mode, and with a session timeout of zero a session no client deletes
// keeps its slot of the ceiling until its credential is evicted. The warning
// names both spellings of that zero, since the variable means by it what the
// flag does (issue 958). A stateless deployment is told neither.
//
// Not parallel: it replaces the process-wide default logger.
func TestWarnStatefulSessions_TellsWhatTheTransportAndAZeroTimeoutCost(t *testing.T) {
	const legacy, zero = "legacy compatibility mode", "--session-timeout=0 (or GITLAB_MCP_SESSION_TIMEOUT=0)"
	for _, tc := range []struct {
		name      string
		stateless bool
		timeout   time.Duration
		want      []string
	}{
		{name: "stateless", stateless: true, timeout: config.DefaultSessionTimeout},
		{name: "stateless with no timeout", stateless: true},
		{name: "stateful", timeout: config.DefaultSessionTimeout, want: []string{legacy}},
		{name: "stateful with no timeout", want: []string{legacy, zero}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logged bytes.Buffer
			previous := slog.Default()
			t.Cleanup(func() { slog.SetDefault(previous) })
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, nil)))

			warnStatefulSessions(t.Context(), &config.Config{Stateless: tc.stateless, SessionTimeout: tc.timeout})
			for _, line := range []string{legacy, zero} {
				if got, want := strings.Contains(logged.String(), line), slices.Contains(tc.want, line); got != want {
					t.Errorf("warned %q = %v, want %v: %s", line, got, want, logged.String())
				}
			}
			if slices.Contains(tc.want, zero) &&
				!strings.Contains(logged.String(), fmt.Sprintf(`"stateful_sessions_per_process":%d`, processStatefulSessions.limit)) {
				t.Errorf("the zero-timeout warning does not name the ceiling: %s", logged.String())
			}
		})
	}
}

// confirmedCall is one action whose effect asks for confirmation, as each of
// the three surfaces is asked for it.
type confirmedCall struct {
	action     string
	metaTool   string
	metaAction string
	individual string
	params     map[string]any
	// confirmInParams is where the dynamic surface takes the confirmation: a
	// destructive action takes it beside params, where the execute gate reads
	// it, and an action its own handler guards takes it inside them, where
	// the handler does.
	confirmInParams bool
	// unasked, when set, is a call of the same action that does not have the
	// effect and is therefore written without any confirmation.
	unasked map[string]any
}

// confirmedCalls are one action of each family the catalog classifies by its
// effect rather than its verb: a namespace transfer, a token rotation, a
// runner token reset, and the two edits of push rules, which ask only for a
// call that relaxes the rule the fake GitLab holds (a size limit of 50 and
// prevent_secrets on) and write a call that tightens it unasked. After them
// come an issue moved to another project, a webhook added, a deploy key
// attached to a project, and the actions whose handler asks about one of
// their calls: a webhook pointed at another address, a variable's value
// replaced, a commit created with force and a user's password replaced, each
// beside a call of the same action that goes out unasked.
func confirmedCalls() []confirmedCall {
	return []confirmedCall{
		{
			action: "group.transfer_project", metaTool: "gitlab_group", metaAction: "transfer_project",
			individual: "gitlab_group_transfer_project",
			params:     map[string]any{"group_id": "10", "project_id": 42},
		},
		{
			action: "access.token_project_rotate", metaTool: "gitlab_access", metaAction: "token_project_rotate",
			individual: "gitlab_project_access_token_rotate",
			params:     map[string]any{"project_id": "42", "token_id": 3},
		},
		{
			action: "runner.reset_token", metaTool: "gitlab_runner", metaAction: "reset_token",
			individual: "gitlab_runner_reset_token",
			params:     map[string]any{"runner_id": 7},
		},
		{
			action: "project.push_rule_edit", metaTool: "gitlab_project", metaAction: "push_rule_edit",
			individual:      "gitlab_project_edit_push_rule",
			params:          map[string]any{"project_id": "42", "max_file_size": 100},
			confirmInParams: true,
			unasked:         map[string]any{"project_id": "42", "max_file_size": 10, "deny_delete_tag": true},
		},
		{
			action: "group.push_rule_edit", metaTool: "gitlab_group", metaAction: "push_rule_edit",
			individual:      "gitlab_group_edit_push_rule",
			params:          map[string]any{"group_id": "10", "prevent_secrets": false},
			confirmInParams: true,
			unasked:         map[string]any{"group_id": "10", "prevent_secrets": true},
		},
		{
			action: "issue.move", metaTool: "gitlab_issue", metaAction: "move",
			individual: "gitlab_issue_move",
			params:     map[string]any{"project_id": "42", "issue_iid": 5, "to_project_id": 43},
		},
		{
			action: "project.hook_add", metaTool: "gitlab_project", metaAction: "hook_add",
			individual: "gitlab_project_hook_add",
			params:     map[string]any{"project_id": "42", "url": "https://new.example/hook"},
		},
		{
			action: "access.deploy_key_enable", metaTool: "gitlab_access", metaAction: "deploy_key_enable",
			individual: "gitlab_deploy_key_enable",
			params:     map[string]any{"project_id": "42", "deploy_key_id": 3},
		},
		{
			action: "project.hook_edit", metaTool: "gitlab_project", metaAction: "hook_edit",
			individual:      "gitlab_project_hook_edit",
			params:          map[string]any{"project_id": "42", "hook_id": 7, "url": "https://new.example/hook"},
			confirmInParams: true,
			unasked:         map[string]any{"project_id": "42", "hook_id": 7, "push_events": false},
		},
		{
			action: "ci_variable.update", metaTool: "gitlab_ci_variable", metaAction: "update",
			individual:      "gitlab_ci_variable_update",
			params:          map[string]any{"project_id": "42", "key": "DEPLOY_URL", "value": "https://deploy.example"},
			confirmInParams: true,
			unasked:         map[string]any{"project_id": "42", "key": "DEPLOY_URL", "protected": true},
		},
		{
			action: "repository.commit_create", metaTool: "gitlab_repository", metaAction: "commit_create",
			individual: "gitlab_commit_create",
			params: map[string]any{
				"project_id": "42", "branch": "main", "start_branch": "develop", "commit_message": "change", "force": true,
				"actions": []any{map[string]any{"action": "create", "file_path": "a.txt", "content": "a"}},
			},
			confirmInParams: true,
			unasked: map[string]any{
				"project_id": "42", "branch": "main", "commit_message": "change",
				"actions": []any{map[string]any{"action": "create", "file_path": "a.txt", "content": "a"}},
			},
		},
		{
			action: "user.modify", metaTool: "gitlab_user", metaAction: "modify",
			individual:      "gitlab_modify_user",
			params:          map[string]any{"user_id": 5, "password": "a new password"},
			confirmInParams: true,
			unasked:         map[string]any{"user_id": 5, "name": "Renamed"},
		},
	}
}

// arguments builds the tools/call of this action on one surface, with the
// confirmation where that surface takes it when confirm is set.
func (c confirmedCall) arguments(surface string, confirm bool) (tool string, args map[string]any) {
	params := maps.Clone(c.params)
	switch surface {
	case config.ToolSurfaceIndividual:
		if confirm {
			params["confirm"] = true
		}
		return c.individual, params
	case config.ToolSurfaceMeta:
		if confirm {
			params["confirm"] = true
		}
		return c.metaTool, map[string]any{"action": c.metaAction, "params": params}
	default:
		args = map[string]any{"action": c.action, "params": params}
		if confirm && c.confirmInParams {
			params["confirm"] = true
		}
		if confirm && !c.confirmInParams {
			args["confirm"] = true
		}
		return "gitlab_execute_action", args
	}
}

// TestCreateServer_EffectClassActions_AskOnEverySurface drives the real
// server on each of its three surfaces against a GitLab that counts what it
// is sent. An action of [confirmedCalls], classified destructive for its
// effect or guarded by its handler, sends no write until the call carries the
// confirmation, on a client that cannot be asked, and sends its one write once
// it does, while the call of a guarded action that does not have the effect
// is written unasked. The
// catalog test holds the classification; this holds that every dispatcher
// acts on it.
func TestCreateServer_EffectClassActions_AskOnEverySurface(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	for _, surface := range []string{config.ToolSurfaceDynamic, config.ToolSurfaceMeta, config.ToolSurfaceIndividual} {
		t.Run(surface, func(t *testing.T) {
			var writes atomic.Int64
			// The client is built by hand, as this package's are, rather than
			// with testutil.NewTestClient: that one records every request for
			// the request inventory, which holds the requests of the packages
			// that own the actions and none under cmd/server.
			gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					writes.Add(1)
				}
				testutil.RespondJSON(w, http.StatusOK, `{"id":1,"prevent_secrets":true,"max_file_size":50}`)
			}))
			t.Cleanup(gitlab.Close)
			client, err := gitlabclient.NewClient(&config.Config{GitLabURL: gitlab.URL, GitLabToken: testToken, DisableRetries: true})
			if err != nil {
				t.Fatalf("create the GitLab client: %v", err)
			}
			server := createServerWithin(t, client, &config.ServerConfig{
				ToolSurface:       surface,
				CapabilitySurface: config.CapabilitySurfaceMinimal,
				Tier:              edition.Ultimate,
				TierExplicit:      true,
			})
			session := newInMemorySession(t, server)
			// sequential: each action is refused first and confirmed second, against one counter.
			for _, action := range confirmedCalls() {
				assertAsksBeforeItWrites(t, session, surface, action, &writes)
			}
		})
	}
}

// assertAsksBeforeItWrites calls one action three ways on a surface and holds
// the writes GitLab was sent after each: none for the call without the
// confirmation, which is answered with the way to confirm, one for the same
// call confirmed, and, where the action has a call without the effect, one
// more for that call, which nobody is asked about.
func assertAsksBeforeItWrites(t *testing.T, session *mcp.ClientSession, surface string, action confirmedCall, writes *atomic.Int64) {
	t.Helper()
	before := writes.Load()
	tool, args := action.arguments(surface, false)
	if answer := toolAnswer(t, session, tool, args); !strings.Contains(answer, "confirm=true") {
		t.Errorf("%s without confirm answered %q, want a refusal asking for confirm=true", action.action, answer)
	}
	if sent := writes.Load() - before; sent != 0 {
		t.Errorf("%s without confirm sent %d write(s) to GitLab, want 0", action.action, sent)
	}
	tool, args = action.arguments(surface, true)
	answer := toolAnswer(t, session, tool, args)
	if sent := writes.Load() - before; sent != 1 {
		t.Errorf("%s with confirm sent %d write(s) to GitLab, want 1; it answered %q", action.action, sent, answer)
	}
	if action.unasked == nil {
		return
	}
	harmless := action
	harmless.params = action.unasked
	tool, args = harmless.arguments(surface, false)
	answer = toolAnswer(t, session, tool, args)
	if sent := writes.Load() - before; sent != 2 {
		t.Errorf("%s called without the effect sent %d write(s) in all, want its own beside the confirmed one; it answered %q",
			action.action, sent, answer)
	}
}

// toolAnswer calls a tool and returns what the model reads: the text of the
// result, or the protocol error the call was answered with.
func toolAnswer(t *testing.T, session *mcp.ClientSession, tool string, args map[string]any) string {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return err.Error()
	}
	var text strings.Builder
	for _, content := range result.Content {
		if block, ok := content.(*mcp.TextContent); ok {
			text.WriteString(block.Text)
		}
	}
	return text.String()
}

// TestFlags_AreTheSettingsTable holds the flags main registers to the
// settings table in internal/config, in both directions (issue 1108).
//
// The table is what the command-line reference is generated from, so a flag
// registered without a row is a flag no page documents, and a row whose flag
// is not registered documents one the binary refuses. The type and default the
// reference prints are the row's, not the registration's, so both are
// compared here: a default changed in main and not in the row would publish
// the old one. The usage -h prints is the row's too, with its verbs filled.
func TestFlags_AreTheSettingsTable(t *testing.T) {
	registered := mainRegisteredFlags(t)
	if len(registered) < 60 {
		t.Fatalf("main registered %d flags; the test is not seeing its registrations", len(registered))
	}

	removed := map[string]bool{}
	for _, setting := range config.RemovedSettings() {
		removed[setting.Flag] = true
	}
	for _, name := range slices.Sorted(maps.Keys(registered)) {
		t.Run(name, func(t *testing.T) {
			// A removed setting's flag has no row: it is registered only so a
			// command line still passing it starts, and the startup report
			// says it is ignored (TestRemovedFlags_ParseAndWarn).
			if removed[name] {
				if registered[name].Usage != removedFlagUsage {
					t.Errorf("-%s is a removed setting's flag registered with the usage %q, want %q", name, registered[name].Usage, removedFlagUsage)
				}
				return
			}
			checkRegisteredFlagHasItsRow(t, registered[name])
		})
	}
	for flagName := range removed {
		if registered[flagName] == nil {
			t.Errorf("-%s is a removed setting's flag main does not register, so a command line passing it stops the process", flagName)
		}
	}

	t.Run("every row's flag is registered", func(t *testing.T) {
		for _, row := range config.Settings() {
			checkRowFlagIsRegistered(t, registered, row.Flag)
			checkRowFlagIsRegistered(t, registered, row.ShortFlag)
		}
	})
}

// checkRowFlagIsRegistered reports a flag name a row of the settings table
// declares that main does not register. An empty name is a row without that
// spelling and passes.
func checkRowFlagIsRegistered(t *testing.T, registered map[string]*flag.Flag, name string) {
	t.Helper()
	if name != "" && registered[name] == nil {
		t.Errorf("the settings table describes -%s, which main does not register", name)
	}
}

// checkRegisteredFlagHasItsRow holds one registered flag to its row of the
// settings table: the row exists, and its type, default and usage are the
// registration's.
func checkRegisteredFlagHasItsRow(t *testing.T, f *flag.Flag) {
	t.Helper()
	row, ok := config.SettingForFlag(f.Name)
	if !ok {
		t.Fatalf("-%s is registered, but no row of the settings table describes it, so no page documents it", f.Name)
	}
	if got := settingsFlagType(f.Value); got != row.FlagType {
		t.Errorf("-%s is registered as %s, the settings table says %s", f.Name, got, row.FlagType)
	}
	if !sameFlagDefault(row.FlagType, f.DefValue, row.FlagDefault) {
		t.Errorf("-%s is registered with the default %q, the settings table says %q", f.Name, f.DefValue, row.FlagDefault)
	}
	if strings.Contains(f.Usage, "%!") || (!strings.Contains(row.Usage, "%") && f.Usage != row.Usage) {
		t.Errorf("-%s is registered with the usage %q, which is not the settings table's %q", f.Name, f.Usage, row.Usage)
	}
}

// settingsFlagType names a registered flag's value type the way the settings
// table and the command-line reference spell it.
func settingsFlagType(value flag.Value) string {
	switch value.(type) {
	case *repeatedFlag:
		return "list"
	case *plaintextHTTP:
		return "bool"
	}
	switch fmt.Sprintf("%T", value) {
	case "*flag.boolValue":
		return "bool"
	case "*flag.stringValue":
		return "string"
	case "*flag.durationValue":
		return "duration"
	case "*flag.float64Value":
		return "float"
	case "*flag.intValue":
		return "int"
	case "*flag.int64Value":
		return "int64"
	default:
		return fmt.Sprintf("%T", value)
	}
}

// sameFlagDefault reports whether a registered default and the table's agree.
// A duration is compared as a duration, since the table writes 15m where the
// flag package writes 15m0s.
func sameFlagDefault(flagType, registered, documented string) bool {
	if flagType != "duration" {
		return registered == documented
	}
	a, errA := time.ParseDuration(registered)
	b, errB := time.ParseDuration(documented)
	return errA == nil && errB == nil && a == b
}
