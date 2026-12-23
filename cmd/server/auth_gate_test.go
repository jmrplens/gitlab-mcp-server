// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/mcpotel"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/oauth"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/serverpool"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tenancy"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const gateTestToken = "glpat-test-token-value"

// gateStubGitLab returns a GitLab stub for the pool's credential probe. It
// accepts every token unless reject is true, in which case it answers 401.
func gateStubGitLab(t *testing.T, reject bool) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		if reject {
			http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":42,"username":"testuser"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

// gateStubGitLabByName respells a stub instance's address as a host name.
//
// The gate judges an address literal and leaves a name entirely to the dialer,
// so a name is what a row about that rule has to carry — and a name resolving
// to the very loopback address the literal rows are refused for states the
// rule more sharply than a public one would, since a gate that did resolve
// names would refuse this and admit that. The instance behind it is still the
// local stub, so the pool entry an admitted row goes on to build costs a round
// trip on loopback rather than a resolver timeout.
func gateStubGitLabByName(t *testing.T, stubURL string) string {
	t.Helper()
	_, port, err := net.SplitHostPort(strings.TrimPrefix(stubURL, "http://"))
	if err != nil {
		t.Fatalf("stub URL %q is not host:port: %v", stubURL, err)
	}
	return "http://localhost:" + port
}

// newGateTestPool builds a pool against a stub instance. The tier is pinned and
// scope detection is off, so the only GitLab round-trip is the credential
// probe — and it is served locally rather than over the real network.
func newGateTestPool(t *testing.T, factory serverpool.ServerFactory, gitlabURL string) *serverpool.ServerPool {
	t.Helper()
	cfg := &config.Config{
		GitLabURL:    gitlabURL,
		Tier:         edition.Free,
		TierExplicit: true,
		IgnoreScopes: true,
	}
	return serverpool.New(cfg, factory)
}

// okFactory returns a minimal server, standing in for a fully registered one.
func okFactory(_ *gitlabclient.Client, _ *config.ServerConfig) (*mcp.Server, error) {
	return mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil), nil
}

func failingFactory(_ *gitlabclient.Client, _ *config.ServerConfig) (*mcp.Server, error) {
	return nil, errors.New("internal pool detail that must not reach the client")
}

// newGate wires a gate the way registerLegacyMCPHandlers does, against a stub
// GitLab that accepts any credential.
func newGate(t *testing.T, factory serverpool.ServerFactory) *mcpServerGate {
	t.Helper()
	return newGateAgainst(t, factory, gateStubGitLab(t, false))
}

// newGateAgainst wires a gate against a specific GitLab base URL.
func newGateAgainst(t *testing.T, factory serverpool.ServerFactory, gitlabURL string) *mcpServerGate {
	t.Helper()
	return &mcpServerGate{
		pool:       newGateTestPool(t, factory, gitlabURL),
		gitlabURLs: []string{gitlabURL},
		limiter:    serverpool.NewAuthRateLimiter(authFailureLimit, authFailureWindow),
		challenge:  legacyAuthChallenge,
	}
}

// decodeJSONRPCError asserts the body is a JSON-RPC error response and returns
// it.
//
// wantID is the id the response must carry, written as it appears on the wire;
// omit it for the requests that carry none, where the member must be absent
// rather than null. Null is what this used to send unconditionally, and it is
// not a legal RequestId: under 2026-07-28 the member is a string or an integer,
// and optional so that an unknown id can be left out.
func decodeJSONRPCError(t *testing.T, body string, wantID ...string) jsonRPCError {
	t.Helper()
	var decoded jsonRPCError
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("body is not JSON: %v (body=%q)", err, body)
	}
	if decoded.JSONRPC != "2.0" {
		t.Errorf("jsonrpc = %q, want \"2.0\"", decoded.JSONRPC)
	}
	want := ""
	if len(wantID) > 0 {
		want = wantID[0]
	}
	if got := string(decoded.ID); got != want {
		if want == "" {
			t.Errorf("id = %s, want the member omitted (the request carried no id)", got)
		} else {
			t.Errorf("id = %q, want %q echoed back from the request", got, want)
		}
	}
	if decoded.Error.Message == "" {
		t.Error("error.message is empty; the rejection must say what went wrong")
	}
	return decoded
}

// TestMCPServerGate_MissingCredential_Returns401WithBearerChallenge verifies the
// core fix: a request with no credential must be a 401 carrying a
// WWW-Authenticate challenge, never the SDK's opaque 400.
//
// The challenge must NOT advertise resource_metadata, because legacy mode
// mounts no protected-resource document and clients would start an OAuth
// discovery flow that cannot complete.
func TestMCPServerGate_MissingCredential_Returns401WithBearerChallenge(t *testing.T) {
	gate := newGate(t, okFactory)
	rec := httptest.NewRecorder()

	gate.middleware(http.NotFoundHandler()).ServeHTTP(
		rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}")),
	)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	challenge := rec.Header().Get("WWW-Authenticate")
	if challenge == "" {
		t.Fatal("401 without WWW-Authenticate violates RFC 9110")
	}
	if !strings.HasPrefix(challenge, "Bearer ") {
		t.Errorf("challenge = %q, want a Bearer challenge", challenge)
	}
	if strings.Contains(challenge, "resource_metadata") {
		t.Errorf("challenge = %q must not advertise OAuth discovery in legacy mode", challenge)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}

	decoded := decodeJSONRPCError(t, rec.Body.String())
	if decoded.Error.Code != errCodeUnauthorized {
		t.Errorf("error.code = %d, want %d", decoded.Error.Code, errCodeUnauthorized)
	}
	// The message is the only place the caller learns the accepted headers.
	for _, want := range []string{"PRIVATE-TOKEN", "Bearer"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(decoded.Error.Message, want) {
				t.Errorf("message %q does not mention %q", decoded.Error.Message, want)
			}
		})
	}
}

// TestMCPServerGate_OAuthChallenge_AdvertisesResourceMetadata is the mirror of
// the legacy case: in OAuth mode the discovery document does exist, so the
// challenge must point at it.
func TestMCPServerGate_OAuthChallenge_AdvertisesResourceMetadata(t *testing.T) {
	gate := newGate(t, okFactory)
	gate.limiter = nil // OAuth mode has no gate-level limiter
	gate.challenge = `Bearer resource_metadata="http://localhost:8080/.well-known/oauth-protected-resource"`
	rec := httptest.NewRecorder()

	gate.middleware(http.NotFoundHandler()).ServeHTTP(
		rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}")),
	)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	if got := rec.Header().Get("WWW-Authenticate"); !strings.Contains(got, "resource_metadata=") {
		t.Errorf("challenge = %q, want a resource_metadata parameter", got)
	}
}

// TestMCPServerGate_InvalidGitLabURLHeader_Returns400WithReason checks the
// second nil-returning branch. It stays a 400 — the request really is
// malformed — but gains a JSON-RPC body naming the offending header, so a
// client can tell it apart from a protocol-version rejection.
func TestMCPServerGate_InvalidGitLabURLHeader_Returns400WithReason(t *testing.T) {
	gate := newGate(t, okFactory)
	gate.gitlabURLs = nil // no fixed instance, so the header is authoritative
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}"))
	req.Header.Set("PRIVATE-TOKEN", gateTestToken)
	req.Header.Set("GITLAB-URL", "://not a url")
	rec := httptest.NewRecorder()

	gate.middleware(http.NotFoundHandler()).ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	decoded := decodeJSONRPCError(t, rec.Body.String())
	if decoded.Error.Code != errCodeInvalidRequest {
		t.Errorf("error.code = %d, want %d", decoded.Error.Code, errCodeInvalidRequest)
	}
	if !strings.Contains(decoded.Error.Message, "GITLAB-URL") {
		t.Errorf("message %q does not name the offending header", decoded.Error.Message)
	}
}

// TestMCPServerGate_PoolFailure_Returns503WithoutLeakingDetail covers the third
// branch. A backend that cannot be initialized is 503, not 400, and the pool's
// internal error text must stay in the logs.
func TestMCPServerGate_PoolFailure_Returns503WithoutLeakingDetail(t *testing.T) {
	gate := newGate(t, failingFactory)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}"))
	req.Header.Set("PRIVATE-TOKEN", gateTestToken)
	rec := httptest.NewRecorder()

	gate.middleware(http.NotFoundHandler()).ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	decoded := decodeJSONRPCError(t, rec.Body.String())
	if decoded.Error.Code != errCodeUpstreamUnavailable {
		t.Errorf("error.code = %d, want %d", decoded.Error.Code, errCodeUpstreamUnavailable)
	}
	if strings.Contains(decoded.Error.Message, "internal pool detail") {
		t.Errorf("message %q leaks the internal pool error", decoded.Error.Message)
	}
}

// TestMCPServerGate_PoolFailure_NamesTheTokenByItsHandle covers the line the
// gate writes when a credential's pool entry could not be built: the token was
// never judged, and the line names it by its handle so an operator can tie it
// to the pool's own lines about the same credential, while the export drops
// the handle (issue 1780).
func TestMCPServerGate_PoolFailure_NamesTheTokenByItsHandle(t *testing.T) {
	stderr, recorder := captureBothLogLegs(t)
	gate := newGate(t, failingFactory)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}"))
	req.Header.Set("PRIVATE-TOKEN", gateTestToken)

	if _, failure := gate.resolve(req); failure == nil || failure.status != http.StatusServiceUnavailable {
		t.Fatalf("failure = %+v, want the 503 of an entry that could not be built", failure)
	}
	assertTheHandleStaysOnStderr(t, stderr, recorder, "failed to create server for token", serverpool.CredentialHash(gateTestToken))
}

// TestMCPServerGate_CredentialGitLabRefuses_Returns401 covers the admission
// check: a token GitLab answers 401 to is an authentication failure, so it must
// surface as 401 with a challenge — not as the 503 every other pool error gets.
//
// This is also what stops a stream of invented tokens from churning the pool:
// each one is refused before it can occupy an entry.
func TestMCPServerGate_CredentialGitLabRefuses_Returns401(t *testing.T) {
	gate := newGateAgainst(t, okFactory, gateStubGitLab(t, true))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}"))
	req.Header.Set("PRIVATE-TOKEN", "glpat-invented")
	rec := httptest.NewRecorder()

	gate.middleware(http.NotFoundHandler()).ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d (a refused credential is not a backend failure)",
			rec.Code, http.StatusUnauthorized)
	}
	if rec.Header().Get("WWW-Authenticate") == "" {
		t.Error("401 without WWW-Authenticate violates RFC 9110")
	}
	decoded := decodeJSONRPCError(t, rec.Body.String())
	if decoded.Error.Code != errCodeUnauthorized {
		t.Errorf("error.code = %d, want %d", decoded.Error.Code, errCodeUnauthorized)
	}
	if gate.pool.Size() != 0 {
		t.Errorf("pool size = %d, want 0 — a refused credential must not occupy an entry", gate.pool.Size())
	}
}

// TestMCPServerGate_PoolFailures_DoNotConsumeAuthRateLimit pins the boundary
// between "the credential was rejected" and "the backend was unreachable".
//
// A pool failure never judged the credential, so charging it to the
// authentication limiter would let a GitLab outage lock out clients holding
// perfectly valid tokens — the same conflation of causes this gate removes.
func TestMCPServerGate_PoolFailures_DoNotConsumeAuthRateLimit(t *testing.T) {
	gate := newGate(t, failingFactory)
	handler := gate.middleware(http.NotFoundHandler())

	// Far more pool failures than the limiter's threshold.
	for range authFailureLimit * 2 {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}"))
		req.Header.Set("PRIVATE-TOKEN", gateTestToken)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
		}
	}

	// The limiter must be untouched: a credential-less request still gets the
	// ordinary 401, not the 429 that an exhausted limiter would produce.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}")))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d — backend failures must not consume the auth rate limit",
			rec.Code, http.StatusUnauthorized)
	}
}

// TestMCPServerGate_RepeatedAuthFailures_Returns429WithRetryAfter checks the
// fourth branch. Exhausting the limiter must report 429 with Retry-After rather
// than reusing the credential-missing 401.
func TestMCPServerGate_RepeatedAuthFailures_Returns429WithRetryAfter(t *testing.T) {
	gate := newGate(t, okFactory)
	handler := gate.middleware(http.NotFoundHandler())

	// Each credential-less POST records one failure; the limit blocks the next.
	for range authFailureLimit {
		handler.ServeHTTP(httptest.NewRecorder(),
			httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}")))
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}")))

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d after %d failures", rec.Code, http.StatusTooManyRequests, authFailureLimit)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("429 without Retry-After leaves the client guessing")
	}
	decoded := decodeJSONRPCError(t, rec.Body.String())
	if decoded.Error.Code != errCodeTooManyRequests {
		t.Errorf("error.code = %d, want %d", decoded.Error.Code, errCodeTooManyRequests)
	}
}

// gateTokenGatedGitLab is a stub instance that accepts exactly one credential
// and answers 401 to every other, counting the credential probes it is asked
// for. The count is what makes "the block cost nothing upstream" observable:
// every probe is a request this deployment would be making to GitLab from its
// own address.
func gateTokenGatedGitLab(t *testing.T, accepted string, probes *atomic.Int64) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		if r.Header.Get("PRIVATE-TOKEN") != accepted {
			http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":42,"username":"neighbor"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

// TestMCPServerGate_BlockedAddress_StillServesACredentialThePoolHolds pins the
// two halves of what an address block means, which used to be one half.
//
// The budget is keyed on the address, and an address is not a client: a NAT, a
// campus, a carrier and a proxy without --trusted-proxy-header all present one
// for many people. Because the block was consulted before the credential was
// read, one client relaying invented tokens answered 429 to every neighbor for
// the rest of the window, a neighbor holding a token this server had already
// verified and was serving from a pool entry included.
//
// So the block must still refuse every credential the pool does not hold —
// which is the whole of what a sprayer can send, and the property the budget
// was built for — while a credential it does hold is served. Neither answer may
// reach GitLab, and the probe count is what says so: the exemption is a map
// read, not a second chance to spend the deployment's standing upstream.
func TestMCPServerGate_BlockedAddress_StillServesACredentialThePoolHolds(t *testing.T) {
	var probes atomic.Int64
	gate := newGateAgainst(t, okFactory, gateTokenGatedGitLab(t, gateTestToken, &probes))

	var reached atomic.Int64
	handler := gate.middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	post := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}"))
		req.Header.Set("PRIVATE-TOKEN", token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// The neighbor authenticates before the spray begins. That is the whole
	// of its claim: its credential was verified and is in the pool.
	if rec := post(gateTestToken); rec.Code != http.StatusOK {
		t.Fatalf("the neighbor's first request = %d, want %d", rec.Code, http.StatusOK)
	}

	// The sprayer spends the shared address's budget.
	for i := range authFailureLimit {
		if rec := post("glpat-invented-" + strconv.Itoa(i)); rec.Code != http.StatusUnauthorized {
			t.Fatalf("spray attempt %d = %d, want %d", i, rec.Code, http.StatusUnauthorized)
		}
	}

	spent := probes.Load()

	// An invented token from the blocked address is refused, and refused
	// without asking GitLab about it.
	blocked := post("glpat-invented-past-the-budget")
	if blocked.Code != http.StatusTooManyRequests {
		t.Fatalf("an unknown credential from a blocked address = %d, want %d — the budget no longer bounds the spray",
			blocked.Code, http.StatusTooManyRequests)
	}
	if got := probes.Load(); got != spent {
		t.Errorf("the blocked request cost %d upstream probe(s); a block must cost nothing", got-spent)
	}

	// The neighbor, on the same address, is still served.
	served := post(gateTestToken)
	if served.Code == http.StatusTooManyRequests {
		t.Fatalf("a credential the pool already holds was refused 429 for its neighbor's spending")
	}
	if served.Code != http.StatusOK {
		t.Fatalf("the neighbor's request = %d, want %d", served.Code, http.StatusOK)
	}
	if reached.Load() != 2 {
		t.Errorf("the handler was reached %d time(s), want 2 — once before the block and once during it", reached.Load())
	}
	if got := probes.Load(); got != spent {
		t.Errorf("serving the admitted credential cost %d upstream probe(s); it is a pool hit, not a verification", got-spent)
	}
}

// TestMCPServerGate_BlockedAddress_WithNoPool_StaysBlocked covers the gate that
// holds no pool, which is the one shape in which the exemption has nothing to
// consult.
//
// The block is the path that must cost nothing, so it is also the path that may
// not reach for state that is not there: asking a nil pool whether it holds
// this credential takes the process down, and it does so only once an address
// is already blocked, which is exactly when a deployment is under a spray. The
// gate answers 429 instead, because a deployment with no pool holds no
// credential, so there is nothing for the exemption to be true of.
//
// The budget is spent with requests carrying no credential at all, since those
// are refused before anything touches the pool; a request with a token would
// reach [serverpool.ServerPool.GetOrCreateEntry] and tell us nothing about the
// exemption.
func TestMCPServerGate_BlockedAddress_WithNoPool_StaysBlocked(t *testing.T) {
	gate := &mcpServerGate{
		gitlabURLs: []string{"https://gitlab.example.com"},
		limiter:    serverpool.NewAuthRateLimiter(authFailureLimit, authFailureWindow),
		challenge:  legacyAuthChallenge,
	}

	var reached atomic.Int64
	handler := gate.middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	post := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}"))
		if token != "" {
			req.Header.Set("PRIVATE-TOKEN", token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	for i := range authFailureLimit {
		if rec := post(""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("spending attempt %d = %d, want %d", i, rec.Code, http.StatusUnauthorized)
		}
	}

	// A credential arrives at a blocked address. There is no pool, so it
	// cannot be one this deployment already serves, and the gate must say so
	// rather than go looking.
	blocked := post(gateTestToken)
	if blocked.Code != http.StatusTooManyRequests {
		t.Fatalf("a credential at a blocked address with no pool = %d, want %d",
			blocked.Code, http.StatusTooManyRequests)
	}
	if reached.Load() != 0 {
		t.Errorf("the handler was reached %d time(s) from a blocked address", reached.Load())
	}
}

// TestMCPServerGate_BlockedAddress_ExemptionIsScopedToTheInstanceSelected pins
// what the exemption is keyed on, which is a credential and not a token.
//
// A pool entry belongs to one token at one instance, because a token means
// nothing away from the GitLab that issued it. So the exemption has to resolve
// the instance the request selected and ask about that pair, and the three ways
// a request can fail to name one it holds all have to stay blocked: a published
// instance the pool holds no entry for, an instance this deployment does not
// publish, and no selection at all where several are published.
//
// Only the first of those is a lookup. The other two are the resolver refusing
// to name an instance for the request, which leaves the exemption nothing to
// ask about and so leaves the block standing; the request is then answered the
// way any blocked request is, rather than being let through to be told which
// instances exist.
//
// The probe count is the second half of every case: none of these answers may
// spend the deployment's standing with GitLab, which is what the budget is
// there to protect.
func TestMCPServerGate_BlockedAddress_ExemptionIsScopedToTheInstanceSelected(t *testing.T) {
	var probes atomic.Int64
	published := gateTokenGatedGitLab(t, gateTestToken, &probes)
	alsoPublished := gateTokenGatedGitLab(t, gateTestToken, &probes)

	gate := newGateAgainst(t, okFactory, published)
	gate.gitlabURLs = []string{published, alsoPublished}

	var reached atomic.Int64
	handler := gate.middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	post := func(token, instance string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}"))
		req.Header.Set("PRIVATE-TOKEN", token)
		if instance != "" {
			req.Header.Set(serverpool.RequestOptionGitLabURL, instance)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// The credential earns its entry, at one of the two published instances.
	if rec := post(gateTestToken, published); rec.Code != http.StatusOK {
		t.Fatalf("warming the pool entry = %d, want %d", rec.Code, http.StatusOK)
	}

	for i := range authFailureLimit {
		if rec := post("glpat-invented-"+strconv.Itoa(i), published); rec.Code != http.StatusUnauthorized {
			t.Fatalf("spray attempt %d = %d, want %d", i, rec.Code, http.StatusUnauthorized)
		}
	}
	spent := probes.Load()

	cases := []struct {
		name     string
		instance string
		want     int
		why      string
	}{
		{
			name:     "the instance the entry belongs to",
			instance: published,
			want:     http.StatusOK,
			why:      "a credential the pool already holds must be served whoever shares its address",
		},
		{
			name:     "another published instance",
			instance: alsoPublished,
			want:     http.StatusTooManyRequests,
			why:      "the pool holds no entry for this token there, so serving it would mean verifying it upstream",
		},
		{
			name:     "an instance this deployment does not publish",
			instance: "https://gitlab.invented.example",
			want:     http.StatusTooManyRequests,
			why:      "the resolver names no instance for this request, so the exemption has nothing to ask about",
		},
		{
			name:     "no instance selected where two are published",
			instance: "",
			want:     http.StatusTooManyRequests,
			why:      "the resolver refuses to choose, so the exemption has nothing to ask about",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := probes.Load()
			rec := post(gateTestToken, tc.instance)
			if rec.Code != tc.want {
				t.Errorf("= %d, want %d: %s", rec.Code, tc.want, tc.why)
			}
			if got := probes.Load(); got != before {
				t.Errorf("cost %d upstream probe(s); no answer from a blocked address may reach GitLab", got-before)
			}
		})
	}

	if got := probes.Load(); got != spent {
		t.Errorf("the blocked address spent %d upstream probe(s) in total; it must spend none", got-spent)
	}
	if reached.Load() != 2 {
		t.Errorf("the handler was reached %d time(s), want 2: the warm-up and the one exempt request", reached.Load())
	}
}

// TestMCPServerGate_NonPOSTMethods_ReachTheHandler guards both halves of the
// non-POST rule.
//
// On the default stateless transport, GET and DELETE must still reach the SDK
// so it answers 405, which is what protocol 2026-07-28 prescribes for them;
// gating them as 401 would replace a correct answer with a misleading one.
//
// On a stateful deployment they are live operations on a session — GET opens
// its standalone SSE stream, DELETE terminates it — so they are gated there.
// OPTIONS is exempt in both modes: it is a CORS preflight, which a browser
// sends without credentials by definition, so refusing it for lacking one would
// refuse the request that exists to ask whether the real request is allowed.
func TestMCPServerGate_NonPOSTMethods_ReachTheHandler(t *testing.T) {
	passesThrough := func(t *testing.T, gate *mcpServerGate, method string) bool {
		t.Helper()
		var reached atomic.Bool
		handler := gate.middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			reached.Store(true)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, "/", nil))
		if reached.Load() && rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s reached the handler but the status was %d", method, rec.Code)
		}
		return reached.Load()
	}

	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodOptions} {
		t.Run("stateless/"+method, func(t *testing.T) {
			gate := newGate(t, okFactory)
			gate.stateless = true
			if !passesThrough(t, gate, method) {
				t.Errorf("%s was gated; it must pass through so the SDK can answer 405", method)
			}
		})
	}

	t.Run("stateful/OPTIONS", func(t *testing.T) {
		gate := newGate(t, okFactory)
		if !passesThrough(t, gate, http.MethodOptions) {
			t.Error("a CORS preflight was gated; a browser sends it without credentials")
		}
	})

	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		t.Run("stateful/"+method, func(t *testing.T) {
			gate := newGate(t, okFactory)
			if passesThrough(t, gate, method) {
				t.Errorf("%s reached the session layer unauthenticated; a session ID would be enough to read or end someone else's session", method)
			}
		})
	}
}

// TestMCPServerGate_ValidToken_AttachesServerAndResolvesPoolOnce verifies the
// happy path and the reason the server travels in the context: the pool is
// consulted by the gate, not again by the SDK callback.
func TestMCPServerGate_ValidToken_AttachesServerAndResolvesPoolOnce(t *testing.T) {
	var factoryCalls atomic.Int32
	countingFactory := func(c *gitlabclient.Client, cfg *config.ServerConfig) (*mcp.Server, error) {
		factoryCalls.Add(1)
		return okFactory(c, cfg)
	}
	gate := newGate(t, countingFactory)

	var seen *mcp.Server
	handler := gate.middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = serverFromRequestContext(r)
	}))

	// No t.Parallel in these subtests: they share `seen` and the factory
	// counter asserted after the loop.
	for _, tc := range []struct{ header, value string }{
		{header: "PRIVATE-TOKEN", value: gateTestToken},
		{header: "Authorization", value: "Bearer " + gateTestToken},
	} {
		t.Run(tc.header, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}"))
			req.Header.Set(tc.header, tc.value)
			rec := httptest.NewRecorder()

			seen = nil
			handler.ServeHTTP(rec, req)

			if seen == nil {
				t.Error("handler received no server from the request context")
			}
			if rec.Code != http.StatusOK {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
			}
		})
	}

	// Both headers carry the same token, so the pool must build exactly one entry.
	if got := factoryCalls.Load(); got != 1 {
		t.Errorf("factory called %d times, want 1 (both requests share a pool key)", got)
	}
}

// TestServerFromRequestContext_WithoutGate_ReturnsNil documents the fallback:
// without the gate the callback has nothing to return, which is the very
// "no server available" path the gate exists to prevent. It is logged as a
// wiring fault, since the SDK's own answer to the nil names no cause.
func TestServerFromRequestContext_WithoutGate_ReturnsNil(t *testing.T) {
	logged := testutil.CaptureSlog(t)
	if got := serverFromRequestContext(httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)); got != nil {
		t.Errorf("server = %v, want nil when the gate did not run", got)
	}
	if !strings.Contains(logged.String(), "reached without a gated server") {
		t.Errorf("log = %q, want the missing gate reported", logged.String())
	}
}

// TestServerFromRequestContext_ReturnsTheGatedServerQuietly is the path every
// gated request takes: the server the gate resolved comes back, and nothing is
// logged, because a wiring fault reported on every healthy request would bury
// the one that is real.
func TestServerFromRequestContext_ReturnsTheGatedServerQuietly(t *testing.T) {
	logged := testutil.CaptureSlog(t)
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	ctx := context.WithValue(t.Context(), resolvedServerContextKey{}, server)

	if got := serverFromRequestContext(httptest.NewRequestWithContext(ctx, http.MethodPost, "/", nil)); got != server {
		t.Errorf("server = %p, want the gated %p", got, server)
	}
	if strings.Contains(logged.String(), "reached without a gated server") {
		t.Errorf("a gated request was reported as a wiring fault: %s", logged.String())
	}
}

// TestGateErrorCodes_AllocatedOutsideReservedRange enforces the MCP error-code
// policy: -32000..-32019 is legacy, -32020..-32099 belongs to the specification,
// and application codes must sit outside the whole -32768..-32000 reserved
// range. Only the standard JSON-RPC codes may fall inside it.
func TestGateErrorCodes_AllocatedOutsideReservedRange(t *testing.T) {
	standard := map[int]bool{-32700: true, -32600: true, -32601: true, -32602: true, -32603: true}
	for name, code := range map[string]int{
		"errCodeInvalidRequest":      errCodeInvalidRequest,
		"errCodeUnauthorized":        errCodeUnauthorized,
		"errCodeForbidden":           errCodeForbidden,
		"errCodeTooManyRequests":     errCodeTooManyRequests,
		"errCodeUpstreamUnavailable": errCodeUpstreamUnavailable,
	} {
		t.Run(name, func(t *testing.T) {
			if standard[code] {
				return
			}
			if code >= -32768 && code <= -32000 {
				t.Errorf("%s = %d is inside the JSON-RPC reserved range; application codes must be outside it", name, code)
			}
		})
	}
}

// TestRefusalCodes_MirrorTheirStatusAndSitWhereTheSpecificationAllows pins the
// values of the codes themselves, which nothing else in this package does.
//
// Every test that reads a refusal off the wire compares the code it found
// against the same constant the handler wrote it from, so the two move
// together and a constant that changed value fails nothing.
// TestGateErrorCodes_AllocatedOutsideReservedRange is the closest thing to a
// check on the values, and it asks only whether a code falls inside
// -32768..-32000 — which a positive number does not, so a code whose sign was
// lost passes it.
//
// What these codes have to be is stated above them: one this server allocates
// mirrors the HTTP status it travels with, multiplied by -100, which is what
// puts it below the whole reserved range and lets a reader map a code back to
// a status without a table. Deriving the expected value from the status here
// rather than repeating the literal is the point: it asserts the convention,
// so a code that stopped following it is caught even if somebody updated the
// literal to match.
func TestRefusalCodes_MirrorTheirStatusAndSitWhereTheSpecificationAllows(t *testing.T) {
	t.Parallel()

	mirrored := map[string]struct {
		code   int
		status int
	}{
		"errCodeUnauthorized":        {errCodeUnauthorized, http.StatusUnauthorized},
		"errCodeForbidden":           {errCodeForbidden, http.StatusForbidden},
		"errCodeTooManyRequests":     {errCodeTooManyRequests, http.StatusTooManyRequests},
		"errCodeUpstreamUnavailable": {errCodeUpstreamUnavailable, http.StatusServiceUnavailable},
	}
	for name, mapping := range mirrored {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if want := -100 * mapping.status; mapping.code != want {
				t.Errorf("%s = %d, want %d: a code this server allocates mirrors its HTTP status times -100",
					name, mapping.code, want)
			}
			// Below the range rather than merely outside it. A positive code
			// is outside too, and is what a lost sign produces.
			if mapping.code > -32768 {
				t.Errorf("%s = %d is not below the reserved range -32768..-32000; "+
					"a code allocated by this server has to sit under the whole of it", name, mapping.code)
			}
		})
	}

	// The one code here the specification defines rather than this server, and
	// therefore the one that belongs inside the range the specification kept
	// for itself. Asserting the other direction for it is what keeps the two
	// conventions from being confused for each other.
	t.Run("codeUnsupportedProtocolVersion", func(t *testing.T) {
		t.Parallel()

		if codeUnsupportedProtocolVersion < -32099 || codeUnsupportedProtocolVersion > -32020 {
			t.Errorf("codeUnsupportedProtocolVersion = %d, want a code in -32099..-32020, "+
				"the band the JSON-RPC specification reserved for itself and the MCP specification allocated this one from",
				codeUnsupportedProtocolVersion)
		}
	})

	// errCodeInvalidRequest is not this server's to choose at all: it is the
	// standard JSON-RPC code for a request that is not well formed, and a
	// client matching on it is matching on the standard.
	t.Run("errCodeInvalidRequest", func(t *testing.T) {
		t.Parallel()

		if errCodeInvalidRequest != -32600 {
			t.Errorf("errCodeInvalidRequest = %d, want the standard JSON-RPC \"Invalid Request\" code -32600",
				errCodeInvalidRequest)
		}
	})
}

// TestRegisterLegacyMCPHandlers_UnauthenticatedPOST_NeverReturnsNoServerAvailable
// is the end-to-end guard for the reported defect. It exercises the real mux
// wiring rather than the gate in isolation, because the bug was never in a
// helper: it was that the SDK's getServer callback could return nil, and the
// SDK answers every nil with "400 no server available" in text/plain.
//
// That string is emitted inside go-sdk (mcp/streamable.go), so it cannot be
// caught by grepping this repository — only by asserting on a real response.
func TestRegisterLegacyMCPHandlers_UnauthenticatedPOST_NeverReturnsNoServerAvailable(t *testing.T) {
	cfg := &config.Config{
		GitLabURL:    "https://gitlab.example.com",
		Tier:         edition.Free,
		TierExplicit: true,
		IgnoreScopes: true,
		Stateless:    true,
	}
	mux := http.NewServeMux()
	registerLegacyMCPHandlers(t.Context(), cfg, newGateTestPool(t, okFactory, cfg.GitLabURL),
		poolBinding{credentials: &credentialStates{}, sessions: newSessionOwners(false)}, mux)

	srv := httptest.NewServer(mux)
	defer srv.Close()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL,
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	if err != nil {
		t.Fatalf("building request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")

	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	// io.ReadAll, not a single Read: a short read would truncate the JSON and
	// fail the decode below for reasons unrelated to the gate.
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading response body: %v", err)
	}
	got := string(body)

	if strings.Contains(got, "no server available") {
		t.Errorf("response still carries the SDK's opaque rejection: %q", got)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusUnauthorized)
	}
	if resp.Header.Get("WWW-Authenticate") == "" {
		t.Error("401 without WWW-Authenticate violates RFC 9110")
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json so clients can parse the reason", ct)
	}
	decodeJSONRPCError(t, got, "1")
}

// TestMcpServerGate_WithIdentity_AttachesThePooledUser verifies that HTTP mode
// now resolves an identity for tool handlers.
//
// toolutil.ResolveIdentity reads req.Extra.TokenInfo first and falls back to
// the context. Only the SDK's bearer middleware can fill that field, and
// legacy mode does not mount it, so every HTTP legacy request used to resolve
// the zero identity and log lines carried no user at all.
func TestMcpServerGate_WithIdentity_AttachesThePooledUser(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"17.0.0"}`))
	})
	mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":77,"username":"legacy-user"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	cfg := &config.Config{GitLabURL: srv.URL, IgnoreScopes: true, TierExplicit: true}
	pool := serverpool.New(cfg, func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		return mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil), nil
	})
	gate := &mcpServerGate{pool: pool, gitlabURLs: []string{srv.URL}, challenge: legacyAuthChallenge}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
	req.Header.Set("PRIVATE-TOKEN", "glpat-legacy")

	if _, failure := gate.resolve(req); failure != nil {
		t.Fatalf("resolve: %+v", failure)
	}

	identity := toolutil.IdentityFromContext(gate.withIdentity(t.Context(), req))
	if !identity.IsAuthenticated() {
		t.Fatal("legacy mode should now resolve an identity")
	}
	if identity.UserID != "77" || identity.Username != "legacy-user" {
		t.Errorf("identity = %+v, want {77 legacy-user}", identity)
	}
}

// TestMcpServerGate_Resolve_RefusesACallerNamedPrivateInstance covers the
// early refusal the gate makes when the header names an address this server
// would decline to dial anyway.
//
// The dialer is the authority and would refuse the same destination, but only
// after the credential has been admitted, a pool entry built and every action
// attempted. Refusing here costs one comparison and gives an operator a 400
// that names the flag instead of a server that starts and then fails
// everything (ADR-0022).
//
// The published-instance row is the other half of the rule and the one that
// keeps every ordinary deployment working: with an instance published, the
// header selects among the operator's own, so nothing here judges it. The
// gate never resolves a name either, which the hostname row pins: only the
// dialer sees what a name resolved to.
//
// Which address classes count as private is settled by the predicate's own
// table in internal/gitlab and is not restated here. A row naming a publicly
// routable literal would be admitted, and every admitted row goes on to build
// a pool entry against the instance it names: both therefore name the local
// stub, the hostname row through a name that resolves to it. Naming a host
// nothing answers on costs the two five-second probes that build the entry —
// ten seconds for an answer this test never reads.
func TestMcpServerGate_Resolve_RefusesACallerNamedPrivateInstance(t *testing.T) {
	stub := gateStubGitLab(t, false)

	tests := []struct {
		name        string
		published   []string
		header      string
		wantRefused bool
	}{
		{name: "an unpinned deployment refuses a loopback instance", header: "http://127.0.0.1:8080", wantRefused: true},
		{name: "an unpinned deployment refuses a metadata address", header: "http://169.254.169.254", wantRefused: true},
		{name: "an unpinned deployment leaves a host name to the dialer", header: gateStubGitLabByName(t, stub), wantRefused: false},
		{
			name:      "a published instance is the operator's own",
			published: []string{stub}, header: stub, wantRefused: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Retries off so that a row naming something unanswered is one
			// failed round trip rather than retryablehttp's linear backoff,
			// on a probe whose answer this test does not read either way.
			cfg := &config.Config{GitLabURL: "https://gitlab.example.com", IgnoreScopes: true, TierExplicit: true, DisableRetries: true}
			pool := serverpool.New(cfg, func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
				return mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil), nil
			})
			t.Cleanup(pool.Close)
			gate := &mcpServerGate{pool: pool, gitlabURLs: tt.published, challenge: legacyAuthChallenge}

			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
			req.Header.Set("PRIVATE-TOKEN", "glpat-caller")
			req.Header.Set("GITLAB-URL", tt.header)

			_, failure := gate.resolve(req)

			refused := failure != nil && failure.status == http.StatusBadRequest &&
				strings.Contains(failure.message, "destination refused")
			if refused != tt.wantRefused {
				t.Fatalf("refused = %v, want %v (failure = %+v)", refused, tt.wantRefused, failure)
			}
		})
	}
}

// TestMcpServerGate_WithIdentity_UnknownTokenLeavesContextAlone verifies that
// an unresolved identity is left absent rather than stored empty, so a handler
// can tell "the lookup did not succeed" from "a user with no name".
func TestMcpServerGate_WithIdentity_UnknownTokenLeavesContextAlone(t *testing.T) {
	cfg := &config.Config{GitLabURL: "https://gitlab.example.com", IgnoreScopes: true, TierExplicit: true}
	pool := serverpool.New(cfg, func(*gitlabclient.Client, *config.ServerConfig) (*mcp.Server, error) {
		return mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil), nil
	})
	gate := &mcpServerGate{pool: pool, gitlabURLs: []string{cfg.GitLabURL}, challenge: legacyAuthChallenge}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
	req.Header.Set("PRIVATE-TOKEN", "glpat-never-pooled")

	// No GetOrCreate ran for this token, so the pool holds nothing.
	if identity := toolutil.IdentityFromContext(gate.withIdentity(t.Context(), req)); identity.IsAuthenticated() {
		t.Errorf("identity = %+v, want the zero value for a token the pool never built", identity)
	}
}

// TestGate_AllowListIsOnlyNamedWhereItIsAlreadyPublic pins who gets to see the
// set of instances a deployment publishes.
//
// Naming them helps a client that guessed wrong, and it costs nothing in oauth
// mode: the same list is served unauthenticated as RFC 9728
// `authorization_servers`, and the bearer guard has already verified the caller
// before the gate runs. Legacy mode has neither property — no metadata document
// publishes the list, and this rejection is reached before the credential is
// validated — so any non-empty token would have enumerated the operator's
// instance hostnames, internal ones included.
func TestGate_AllowListIsOnlyNamedWhereItIsAlreadyPublic(t *testing.T) {
	t.Parallel()

	const published = "https://gitlab.internal.example"

	newRequest := func(t *testing.T) *http.Request {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader("{}"))
		req.Header.Set("PRIVATE-TOKEN", "glpat-anything")
		req.Header.Set(serverpool.RequestOptionGitLabURL, "https://gitlab.attacker.example")
		return req
	}

	// Two published instances, because with exactly one the header is ignored
	// by design and never reaches the rejection under test.
	withAllowList := func(t *testing.T) *mcpServerGate {
		t.Helper()
		gate := newGateAgainst(t, okFactory, published)
		gate.gitlabURLs = []string{published, "https://gitlab.other.example"}
		return gate
	}

	t.Run("legacy mode redacts it", func(t *testing.T) {
		t.Parallel()
		gate := withAllowList(t)
		rec := httptest.NewRecorder()
		gate.middleware(http.NotFoundHandler()).ServeHTTP(rec, newRequest(t))

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
		}
		if strings.Contains(rec.Body.String(), "gitlab.internal.example") {
			t.Errorf("the published instance leaked to an unverified caller: %s", rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "does not serve") {
			t.Errorf("the caller was not told what went wrong: %s", rec.Body.String())
		}
	})

	t.Run("oauth mode names it", func(t *testing.T) {
		t.Parallel()
		gate := withAllowList(t)
		gate.oauthMode = true
		rec := httptest.NewRecorder()
		gate.middleware(http.NotFoundHandler()).ServeHTTP(rec, newRequest(t))

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
		}
		if !strings.Contains(rec.Body.String(), "gitlab.internal.example") {
			t.Errorf("oauth mode must keep naming the list it already publishes: %s", rec.Body.String())
		}
	})
}

// gateTestEntry resolves one pooled credential, which is what the ownership
// check compares a session against now that a server is shared by every
// credential of a configuration shape.
func gateTestEntry(t *testing.T, pool *serverpool.ServerPool, token, gitlabURL string) *serverpool.Entry {
	t.Helper()
	entry, err := pool.GetOrCreateEntry(token, gitlabURL, nil)
	if err != nil {
		t.Fatalf("GetOrCreateEntry(%q): %v", token, err)
	}
	return entry
}

// wantSessionRefusal is the gate's one answer to a session ID that names no
// session open for the presented credential, written out rather than read from
// the code so that a change to the words fails here (issue 1102).
const wantSessionRefusal = "This session is not open for the presented credential. Start a new session by sending initialize without a session ID."

// The two lines the session check leaves, one per case the wire answer does
// not tell apart (issue 1102).
const (
	foreignSessionLine = "request rejected: session ID does not belong to the presented credential"
	unheldSessionLine  = "request rejected: session ID names no session open in this process"
)

// TestMcpServerGate_CheckSessionOwnership_RefusesASessionFromAnotherCredential
// covers the check that makes a session ID insufficient on its own.
//
// A session belongs to the pooled credential whose first request opened it,
// which [sessionOwners] recorded at that moment; the same ID presented with a
// different credential is therefore somebody else's session. Waving it through
// would make the ID alone enough to read another user's server-initiated stream
// or to end their session. An ID this deployment never recorded is refused for
// the same reason: stateless mode issues none at all, so anything unrecorded is
// stale or forged, and so is anything belonging to an evicted credential. The
// refusal is a 404 rather than a 403, which is what the SDK answers for a
// session it does not know and therefore says nothing about which IDs exist.
//
// Every refusal carries the same code and words, which are true of all three
// cases: telling a client whose own session ended that it presented another
// credential's was false, and telling a caller that another credential holds
// the ID is what INV-019 forbids. The log is where the cases part: another
// credential's session is a WARN line, since it is somebody presenting an ID
// that is not theirs, and an ID the process does not hold is an INFO line of
// its own, since an idle timeout, an eviction or a restart produce it every
// day. A request the check lets through writes neither.
//
// Not parallel: it replaces the process-wide default logger.
func TestMcpServerGate_CheckSessionOwnership_RefusesASessionFromAnotherCredential(t *testing.T) {
	gitlab := gateStubGitLab(t, false)
	pool := newGateTestPool(t, okFactory, gitlab)
	mine := gateTestEntry(t, pool, gateTestToken, gitlab)
	theirs := gateTestEntry(t, pool, gateTestToken+"-other", gitlab)

	minted := newIdentifiedSessions(t)
	sessions := newSessionOwners(false)
	ownID := minted.recordUnder(t, sessions, mine.Owner())
	otherID := minted.recordUnder(t, sessions, theirs.Owner())

	// A credential the pool has since evicted: its sessions were forgotten with
	// it, so the ID is as unknown as one that was never opened.
	evicted := newSessionOwners(false)
	evictedID := minted.recordUnder(t, evicted, mine.Owner())
	evicted.forgetOwner(mine.Owner())

	tests := []struct {
		name        string
		owners      *sessionOwners
		sessionID   string
		wantRefusal bool
		// line is the message the refusal logs, and level its level; a
		// request let through logs nothing.
		line  string
		level string
	}{
		{name: "no session id is nothing to own", owners: sessions},
		{name: "no ownership table at all is no check", owners: nil, sessionID: otherID},
		{name: "the credential's own session", owners: sessions, sessionID: ownID},
		{
			name: "a session opened by another credential", owners: sessions, sessionID: otherID, wantRefusal: true,
			line: foreignSessionLine, level: "WARN",
		},
		{
			name: "an id this deployment never recorded", owners: sessions, sessionID: "never-opened-here", wantRefusal: true,
			line: unheldSessionLine, level: "INFO",
		},
		{
			name: "a session whose credential has been evicted", owners: evicted, sessionID: evictedID, wantRefusal: true,
			line: unheldSessionLine, level: "INFO",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logged := captureJSONLog(t)
			gate := &mcpServerGate{sessions: tt.owners, challenge: legacyAuthChallenge}
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
			if tt.sessionID != "" {
				r.Header.Set(mcpSessionIDHeader, tt.sessionID)
			}

			failure := gate.checkSessionOwnership(r, mine)

			if (failure != nil) != tt.wantRefusal {
				t.Fatalf("failure = %+v, want refused=%v", failure, tt.wantRefusal)
			}
			if failure != nil {
				if failure.status != http.StatusNotFound {
					t.Errorf("status = %d, want %d so the refusal says nothing about which sessions exist", failure.status, http.StatusNotFound)
				}
				if failure.code != errCodeInvalidRequest || failure.message != wantSessionRefusal {
					t.Errorf("refusal = %d %q, want %d %q, the one answer every case shares", failure.code, failure.message, errCodeInvalidRequest, wantSessionRefusal)
				}
			}
			assertSessionCheckLogged(t, logged.String(), tt.line, tt.level)
		})
	}
}

// assertSessionCheckLogged fails unless, of the two lines the session check
// writes, exactly the line msg was logged, once and at level, or, with msg
// empty, neither was. Lines about anything else are not the check's and are
// not counted: the sessions the test opened run on a real streamable server
// whose goroutines may log while a case runs.
func assertSessionCheckLogged(t *testing.T, logged, msg, level string) {
	t.Helper()
	var lines []map[string]any
	for raw := range strings.Lines(logged) {
		var line map[string]any
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			t.Fatalf("a log line is not JSON: %q: %v", raw, err)
		}
		if line["msg"] == foreignSessionLine || line["msg"] == unheldSessionLine {
			lines = append(lines, line)
		}
	}
	if msg == "" {
		if len(lines) != 0 {
			t.Errorf("a request the check let through logged %v, want neither session line", lines)
		}
		return
	}
	if len(lines) != 1 || lines[0]["msg"] != msg || lines[0]["level"] != level {
		t.Errorf("the refusal logged %v, want the one %s line %q", lines, level, msg)
	}
}

// TestMcpServerGate_WithIdentity_WithoutAPoolOrAUsableURL_LeavesTheContext
// covers the two ways identity resolution declines to say anything.
//
// Both leave the context untouched rather than storing an empty identity,
// because a handler has to be able to tell "the lookup did not succeed" from
// "a user with no name" — the second would be logged as an authenticated call
// by nobody.
func TestMcpServerGate_WithIdentity_WithoutAPoolOrAUsableURL_LeavesTheContext(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		gate   *mcpServerGate
		header string
	}{
		{name: "no pool at all", gate: &mcpServerGate{}},
		{
			name:   "an instance this deployment does not publish",
			gate:   &mcpServerGate{pool: serverpool.New(&config.Config{GitLabURL: "https://gitlab.example.com", IgnoreScopes: true, TierExplicit: true}, okFactory), gitlabURLs: []string{"https://a.example.com", "https://b.example.com"}},
			header: "https://elsewhere.example.com",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
			r.Header.Set("PRIVATE-TOKEN", "glpat-something")
			if tt.header != "" {
				r.Header.Set(serverpool.RequestOptionGitLabURL, tt.header)
			}

			ctx := tt.gate.withIdentity(t.Context(), r)

			if toolutil.IdentityFromContext(ctx).IsAuthenticated() {
				t.Error("an identity was attached from a lookup that never succeeded")
			}
		})
	}
}

// TestMcpServerGate_InvalidURLMessage_SaysOnlyWhatTheCallerAlreadyKnows covers
// what a rejected GITLAB-URL is told.
//
// A client that sent no header is looking at the operator's own misconfigured
// --gitlab-url, and echoing the parse detail there would reflect server-side
// configuration back to anyone who asks. Naming the published instances is safe
// exactly in oauth mode, where the same list is already served unauthenticated
// as RFC 9728 authorization_servers; legacy mode publishes no such document and
// this rejection is reached before the credential is checked, so echoing the
// list would let any non-empty token enumerate the operator's hostnames.
func TestMcpServerGate_InvalidURLMessage_SaysOnlyWhatTheCallerAlreadyKnows(t *testing.T) {
	t.Parallel()

	disallowed := &serverpool.DisallowedGitLabURLError{Allowed: []string{"https://gitlab.com", "https://gitlab.example.com"}}

	tests := []struct {
		name      string
		gate      *mcpServerGate
		header    string
		err       error
		wantSays  string
		wantHides string
	}{
		{
			name:     "no header names the operator, not the caller",
			gate:     &mcpServerGate{},
			err:      disallowed,
			wantSays: "contact the operator",
		},
		{
			name:      "legacy mode does not list the instances",
			gate:      &mcpServerGate{},
			header:    "https://elsewhere.example.com",
			err:       disallowed,
			wantSays:  "does not serve",
			wantHides: "gitlab.example.com",
		},
		{
			name:     "oauth mode may name what it already publishes",
			gate:     &mcpServerGate{oauthMode: true},
			header:   "https://elsewhere.example.com",
			err:      disallowed,
			wantSays: "gitlab.example.com",
		},
		{
			name:     "another parse failure is returned as a sentence",
			gate:     &mcpServerGate{},
			header:   "://nonsense",
			err:      &serverpool.InvalidGitLabURLError{Reason: "malformed URL"},
			wantSays: "GITLAB-URL",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
			if tt.header != "" {
				r.Header.Set(serverpool.RequestOptionGitLabURL, tt.header)
			}

			message := tt.gate.invalidURLMessage(r, tt.err)

			if !strings.Contains(message, tt.wantSays) {
				t.Errorf("message = %q, want it to say %q", message, tt.wantSays)
			}
			if tt.wantHides != "" && strings.Contains(message, tt.wantHides) {
				t.Errorf("message = %q, want it to keep %q to itself", message, tt.wantHides)
			}
			if message != "" && message[0] >= 'a' && message[0] <= 'z' {
				t.Errorf("message = %q, want it to read as a sentence", message)
			}
		})
	}
}

// TestCapitalizeFirst_AnEmptyStringStaysEmpty covers the guard in front of the
// slice that would otherwise panic.
//
// The input is an error string, and an error whose message is empty is exactly
// the kind of thing that only turns up in production.
func TestCapitalizeFirst_AnEmptyStringStaysEmpty(t *testing.T) {
	t.Parallel()

	if got := capitalizeFirst(""); got != "" {
		t.Errorf("capitalizeFirst(\"\") = %q, want the empty string", got)
	}
	if got := capitalizeFirst("gitlab refused the token"); got != "Gitlab refused the token" {
		t.Errorf("capitalizeFirst = %q, want the first letter upper-cased", got)
	}
}

// TestMcpServerGate_InvalidTokenChallenge_NamesTheVerdictInOAuthMode covers the
// difference between the two modes' challenges for a credential GitLab refused.
//
// The bearer guard emits error="invalid_token" for the identical judgement, and
// the gate reaches this only for a pool rejection the guard could not see:
// answering the same verdict two different ways leaves a client unable to tell
// "reauthorize" from "you sent nothing". Legacy mode carries no such parameters
// because it publishes no metadata document for a client to act on.
func TestMcpServerGate_InvalidTokenChallenge_NamesTheVerdictInOAuthMode(t *testing.T) {
	t.Parallel()

	legacy := (&mcpServerGate{challenge: legacyAuthChallenge}).invalidTokenChallenge()
	if legacy != legacyAuthChallenge {
		t.Errorf("legacy challenge = %q, want it unchanged", legacy)
	}

	oauthed := (&mcpServerGate{challenge: `Bearer resource_metadata="https://mcp.example.com/.well-known/oauth-protected-resource"`, oauthMode: true}).invalidTokenChallenge()
	for _, want := range []string{`error="invalid_token"`, "error_description="} {
		t.Run(want, func(t *testing.T) {
			t.Parallel()

			if !strings.Contains(oauthed, want) {
				t.Errorf("oauth challenge %q is missing %s", oauthed, want)
			}
		})
	}
}

// TestMCPServerGate_SpoofedProxyHeaderRotation_StaysBounded verifies that a
// caller who supplies the trusted proxy header themselves cannot mint a fresh
// failure budget per request.
//
// When --trusted-proxy-header is set the limiter key comes from that header,
// which is correct for the intended topology and wrong the moment the server
// is also reachable directly: an attacker rotates the value, every request
// gets a distinct "client IP", the ten-failures-a-minute lockout never fires,
// and each invalid-token request is relayed one to one to GitLab as a /user
// verification. The secondary budget is charged to the transport source, which
// no header can change.
//
// It is deliberately far coarser than the per-caller one. Charging both to the
// same ten would break the correctly configured topology outright: behind a
// genuine proxy the transport source is the proxy for every client, so ten
// aggregate failures a minute would lock out the whole fleet.
func TestMCPServerGate_SpoofedProxyHeaderRotation_StaysBounded(t *testing.T) {
	for _, tc := range []struct {
		name        string
		header      string
		rotate      bool
		wantBlocked bool
	}{
		{"rotating_a_spoofed_header", "X-Forwarded-For", true, true},
		{"repeating_one_header_value", "X-Forwarded-For", false, true},
		{"no_trusted_header_configured", "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gate := newGate(t, okFactory)
			gate.trustedProxyHeader = tc.header
			if tc.header != "" {
				gate.trustedProxies = trustedProxiesOf([]string{"203.0.113.7"})
				gate.sourceBudget = newTransportBudget(serverpool.NewAuthRateLimiter(transportFailureLimit, authFailureWindow), authFailureWindow)
			}
			handler := gate.middleware(http.NotFoundHandler())

			// One more than the coarse budget, which is the only one a
			// rotating caller can exhaust.
			blocked := false
			for i := range transportFailureLimit + 1 {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}"))
				req.RemoteAddr = "203.0.113.7:44444"
				if tc.header != "" {
					value := "198.51.100.1"
					if tc.rotate {
						// Two octets vary: the key is the address alone, a
						// port on the hop is stripped, and one octet gives
						// fewer distinct keys than the coarse budget holds.
						value = "198.51." + strconv.Itoa(i/250) + "." + strconv.Itoa(i%250+1)
					}
					req.Header.Set(tc.header, value)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				if rec.Code == http.StatusTooManyRequests {
					blocked = true
					break
				}
			}
			if blocked != tc.wantBlocked {
				t.Errorf("blocked = %v after %d credential-less requests, want %v",
					blocked, transportFailureLimit+1, tc.wantBlocked)
			}
		})
	}
}

// TestMCPServerGate_TrustedProxyKeepsPerClientGranularity verifies that the
// coarse transport budget does not collapse a genuine proxy's clients into one
// bucket: one client behind the proxy exhausting its own ten failures must not
// refuse the next client through the same proxy.
//
// This is the pair to the test above, and it is the real acceptance criterion:
// a fix that bounded rotation by keying on the transport source alone would
// pass that one and fail this.
func TestMCPServerGate_TrustedProxyKeepsPerClientGranularity(t *testing.T) {
	gate := newGate(t, okFactory)
	gate.trustedProxyHeader = "X-Forwarded-For"
	gate.trustedProxies = trustedProxiesOf([]string{"203.0.113.7"})
	gate.sourceBudget = newTransportBudget(serverpool.NewAuthRateLimiter(transportFailureLimit, authFailureWindow), authFailureWindow)
	handler := gate.middleware(http.NotFoundHandler())

	post := func(client string) int {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}"))
		req.RemoteAddr = "203.0.113.7:44444"
		req.Header.Set("X-Forwarded-For", client)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}

	for range authFailureLimit {
		post("198.51.100.1")
	}
	if got := post("198.51.100.1"); got != http.StatusTooManyRequests {
		t.Fatalf("the exhausted client got %d, want %d", got, http.StatusTooManyRequests)
	}
	if got := post("198.51.100.2"); got != http.StatusUnauthorized {
		t.Errorf("a second client behind the same proxy got %d, want %d — the fleet must not share one budget",
			got, http.StatusUnauthorized)
	}
}

// TestMCPServerGate_TrustedProxy_TheFleetBudgetCountsClientsNotFailures is the
// acceptance criterion the coarseness of [transportFailureLimit] was supposed
// to buy and did not.
//
// Behind a genuine proxy the transport source is the proxy for every client, so
// charging it once per failure aggregates the whole fleet: fifty clients
// failing their own ten times each spend the five hundred between them, and the
// budget is checked before the credential is read, so the next request through
// that proxy is refused whatever it carries. The rotation the budget exists to
// bound mints a fresh key every request, which is what makes counting keys
// rather than failures separate the two.
func TestMCPServerGate_TrustedProxy_TheFleetBudgetCountsClientsNotFailures(t *testing.T) {
	gate := newGate(t, okFactory)
	gate.trustedProxyHeader = "X-Forwarded-For"
	gate.trustedProxies = trustedProxiesOf([]string{"203.0.113.7"})
	gate.sourceBudget = newTransportBudget(serverpool.NewAuthRateLimiter(transportFailureLimit, authFailureWindow), authFailureWindow)
	handler := gate.middleware(http.NotFoundHandler())

	post := func(client, token string) int {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}"))
		req.RemoteAddr = "203.0.113.7:44444"
		req.Header.Set("X-Forwarded-For", client)
		if token != "" {
			req.Header.Set("PRIVATE-TOKEN", token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}

	// Every client stays inside its own budget, so nothing here is an abuse
	// the primary limiter would catch: it is an ordinary bad afternoon for a
	// fleet of fifty behind one proxy.
	clients := transportFailureLimit / authFailureLimit
	for client := range clients {
		address := "198.51.100." + strconv.Itoa(client+1)
		for range authFailureLimit {
			if got := post(address, ""); got != http.StatusUnauthorized {
				t.Fatalf("client %s got %d for a credential-less request, want %d", address, got, http.StatusUnauthorized)
			}
		}
	}

	if got := post("198.51.100.251", testToken); got == http.StatusTooManyRequests {
		t.Errorf("a client presenting a valid token through the same proxy got %d; %d failures spread over %d clients locked out the fleet",
			got, transportFailureLimit, clients)
	}
}

// proxiedGatePost is a POST that reached the gate through the trusted proxy
// 203.0.113.7, forwarding client and carrying token as PRIVATE-TOKEN when it
// is not empty. It returns the status the gate answered.
func proxiedGatePost(t *testing.T, handler http.Handler, client, token string) int {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader("{}"))
	req.RemoteAddr = "203.0.113.7:44444"
	req.Header.Set("X-Forwarded-For", client)
	if token != "" {
		req.Header.Set("PRIVATE-TOKEN", token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec.Code
}

// proxiedGate is a gate behind the trusted proxy 203.0.113.7, against a GitLab
// that refuses every credential, with the fast budget and the transport source
// budget at their defaults and the others left for the test to arm.
func proxiedGate(t *testing.T) *mcpServerGate {
	t.Helper()
	gate := newGateAgainst(t, okFactory, gateStubGitLab(t, true))
	gate.trustedProxyHeader = "X-Forwarded-For"
	gate.trustedProxies = trustedProxiesOf([]string{"203.0.113.7"})
	gate.sourceBudget = newTransportBudget(serverpool.NewAuthRateLimiter(transportFailureLimit, authFailureWindow), authFailureWindow)
	return gate
}

// TestMCPServerGate_IPv6RotationInsideOneSlash64_SpendsOneBudget is the defect
// issue 954 opened with: an IPv6 caller holds at least a /64 and rotating its
// low bits used to mint a fresh budget per request, so neither the fast budget
// nor the distinct-credential one bounded it. Every address of one /64 is now
// one key, so the rotation is cut off where a fixed address would be, and a
// caller in the next /64 keeps a budget of its own.
func TestMCPServerGate_IPv6RotationInsideOneSlash64_SpendsOneBudget(t *testing.T) {
	inSlash64 := func(i int) string { return "2001:db8:1:2::" + strconv.FormatInt(int64(i+1), 16) }

	t.Run("the fast budget", func(t *testing.T) {
		handler := proxiedGate(t).middleware(http.NotFoundHandler())
		for i := range authFailureLimit {
			if got := proxiedGatePost(t, handler, inSlash64(i), ""); got != http.StatusUnauthorized {
				t.Fatalf("failure %d from %s got %d, want %d", i+1, inSlash64(i), got, http.StatusUnauthorized)
			}
		}
		if got := proxiedGatePost(t, handler, inSlash64(authFailureLimit), ""); got != http.StatusTooManyRequests {
			t.Errorf("a never-seen address of the same /64 got %d, want %d: rotating the low bits minted a fresh budget",
				got, http.StatusTooManyRequests)
		}
		if got := proxiedGatePost(t, handler, "2001:db8:1:3::1", ""); got != http.StatusUnauthorized {
			t.Errorf("a caller in the next /64 got %d, want %d: one /64 spent another's budget", got, http.StatusUnauthorized)
		}
	})

	t.Run("the distinct-credential budget", func(t *testing.T) {
		gate := proxiedGate(t)
		gate.limiter = nil
		gate.spray = serverpool.NewDistinctTokenBudget(3, time.Minute, time.Minute)
		handler := gate.middleware(http.NotFoundHandler())
		for i := range 3 {
			if got := proxiedGatePost(t, handler, inSlash64(i), "glpat-refused-"+strconv.Itoa(i)); got != http.StatusUnauthorized {
				t.Fatalf("refused credential %d got %d, want %d", i+1, got, http.StatusUnauthorized)
			}
		}
		if got := proxiedGatePost(t, handler, inSlash64(3), "glpat-refused-3"); got != http.StatusTooManyRequests {
			t.Errorf("a fourth credential from a never-seen address of the same /64 got %d, want %d: "+
				"the distinct credentials were counted per address", got, http.StatusTooManyRequests)
		}
	})
}

// TestMCPServerGate_Slash64sRotatingInOneSlash48_TripTheNetworkAggregate pins
// the bound on the next rotation up (AUB-006): a caller holding a /48 owns
// 65536 /64s, each with budgets of its own, so the /64s inside one /48 that
// have a credential refused are counted, and at the register's limit the /48
// is refused before its credential is read, a /64 it never used included. A
// /48 that stops short of the limit is not refused, and another /48 is not
// touched.
func TestMCPServerGate_Slash64sRotatingInOneSlash48_TripTheNetworkAggregate(t *testing.T) {
	gate := proxiedGate(t)
	gate.limiter = nil
	gate.network = authNetworkBudget(&config.Config{})
	handler := gate.middleware(http.NotFoundHandler())
	slash64 := func(i int) string { return "2001:db8:1:" + strconv.FormatInt(int64(i+1), 16) + "::1" }

	for i := range networkFailingPrefixes {
		if i == networkFailingPrefixes-1 {
			if got := proxiedGatePost(t, handler, "2001:db8:1:ff00::1", ""); got != http.StatusUnauthorized {
				t.Fatalf("one /64 short of the limit, a fresh /64 of the /48 got %d, want %d", got, http.StatusUnauthorized)
			}
		}
		if got := proxiedGatePost(t, handler, slash64(i), "glpat-refused-"+strconv.Itoa(i)); got != http.StatusUnauthorized {
			t.Fatalf("the refused credential from /64 %d got %d, want %d", i+1, got, http.StatusUnauthorized)
		}
	}
	if got := proxiedGatePost(t, handler, "2001:db8:1:ff00::1", ""); got != http.StatusTooManyRequests {
		t.Errorf("a /64 the /48 never used got %d once %d of its /64s had a credential refused, want %d",
			got, networkFailingPrefixes, http.StatusTooManyRequests)
	}
	if got := proxiedGatePost(t, handler, "2001:db8:2::1", "glpat-refused-elsewhere"); got != http.StatusUnauthorized {
		t.Errorf("a caller in another /48 got %d, want %d", got, http.StatusUnauthorized)
	}
}

// TestMCPServerGate_NetworkAggregate_CountsOnlyRefusedCredentials holds the
// aggregate to what the distinct-credential budget counts: a credential GitLab
// refused. A /64 that sent none is a client that forgot its header, which a
// network of honest subnets produces, so twice the limit of them leave the /48
// unrefused. An IPv4 caller has no /48, so a spray spread over an IPv4 /24
// never reaches it either.
func TestMCPServerGate_NetworkAggregate_CountsOnlyRefusedCredentials(t *testing.T) {
	gate := proxiedGate(t)
	gate.limiter = nil
	gate.network = authNetworkBudget(&config.Config{})
	handler := gate.middleware(http.NotFoundHandler())

	for i := range 2 * networkFailingPrefixes {
		client := "2001:db8:1:" + strconv.FormatInt(int64(i+1), 16) + "::1"
		if got := proxiedGatePost(t, handler, client, ""); got != http.StatusUnauthorized {
			t.Fatalf("credential-less request %d from %s got %d, want %d", i+1, client, got, http.StatusUnauthorized)
		}
	}
	for i := range 2 * networkFailingPrefixes {
		client := "198.51.100." + strconv.Itoa(i+1)
		if got := proxiedGatePost(t, handler, client, "glpat-refused-"+strconv.Itoa(i)); got != http.StatusUnauthorized {
			t.Fatalf("refused credential %d from %s got %d, want %d", i+1, client, got, http.StatusUnauthorized)
		}
	}
}

// TestMCPServerGate_UnixSocketCallers_ShareOneKeyUnlessUnixIsTrusted drives the
// unix-socket half of issue 954 through the gate. Without a proxy vouching for
// anybody, every caller on the socket is the one key unix: one caller failing
// past the budget refuses another presenting a valid credential the pool has
// not admitted, which is the cost the flag help and the HTTP guide state. With
// unix in --trusted-proxies the proxy on the socket names each caller, and the
// second caller is served.
func TestMCPServerGate_UnixSocketCallers_ShareOneKeyUnlessUnixIsTrusted(t *testing.T) {
	for _, tc := range []struct {
		name    string
		proxies []string
		want    int
	}{
		{"nothing trusted", nil, http.StatusTooManyRequests},
		{"unix trusted", []string{"unix"}, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gate := newGate(t, okFactory)
			if tc.proxies != nil {
				gate.trustedProxyHeader = "X-Forwarded-For"
				gate.trustedProxies = trustedProxiesOf(tc.proxies)
			}
			handler := gate.middleware(http.NotFoundHandler())
			post := func(client, token string) int {
				r := unixSocketRequest(t, http.Header{"X-Forwarded-For": {client}})
				r.Body = io.NopCloser(strings.NewReader("{}"))
				if token != "" {
					r.Header.Set("PRIVATE-TOKEN", token)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, r)
				return rec.Code
			}
			for range authFailureLimit {
				post("198.51.100.1", "")
			}
			if got := post("198.51.100.2", gateTestToken); got != tc.want {
				t.Errorf("a second caller on the socket presenting a valid credential got %d, want %d", got, tc.want)
			}
		})
	}
}

// TestTransportBudget_ChargesOncePerKeyPerWindow pins the accounting the gates
// share, without a request in sight.
//
// The source budget is a bound on how many distinct primary keys one transport
// source may mint, not on how often the clients behind it fail. A key that is
// already known keeps its own ten-a-minute budget and costs the source nothing
// further, so the fleet total tracks the number of failing clients.
func TestTransportBudget_ChargesOncePerKeyPerWindow(t *testing.T) {
	t.Parallel()

	budget := newTransportBudget(serverpool.NewAuthRateLimiter(2, authFailureWindow), authFailureWindow)
	const source = "203.0.113.7"

	for range 50 {
		budget.charge(source, "198.51.100.1")
	}
	if blocked, _ := budget.blockedFor(source); blocked {
		t.Error("fifty failures from one client exhausted a budget of two distinct clients")
	}

	budget.charge(source, "198.51.100.2")
	if blocked, _ := budget.blockedFor(source); !blocked {
		t.Error("a second distinct client did not reach a budget of two")
	}
}

// TestTransportBudget_NilBudgetIsInert covers the deployment without
// --trusted-proxy-header, where the primary key is already the transport source
// and a second budget over the same string would only halve it.
func TestTransportBudget_NilBudgetIsInert(t *testing.T) {
	t.Parallel()

	var budget *transportBudget
	budget.charge("203.0.113.7", "203.0.113.7")
	if blocked, remaining := budget.blockedFor("203.0.113.7"); blocked || remaining != 0 {
		t.Errorf("an absent budget answered (%v, %v), want (false, 0)", blocked, remaining)
	}
	if budget.rateLimiter() != nil {
		t.Error("an absent budget handed out a limiter")
	}
	budget.cleanup()
}

// TestTransportSource verifies that the connection's own address is read from
// RemoteAddr and never from a header, since that is the whole point of the
// secondary budget, and that it is keyed as every budget's address is: an IPv6
// peer by its /64 (AUB-002, issue 954). A connection accepted on a unix socket
// is [unixPeer], which TestRemoteHost_AUnixSocketConnection_IsTheSharedKeyUnix
// pins.
func TestTransportSource(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		remote string
		want   string
	}{
		{"host_and_port", "203.0.113.7:44444", "203.0.113.7"},
		{"ipv6", "[2001:db8::1]:443", "2001:db8::/64"},
		{"ipv6_elsewhere_in_the_same_slash64", "[2001:db8::ffff:1]:443", "2001:db8::/64"},
		{"ipv4_mapped", "[::ffff:203.0.113.7]:443", "203.0.113.7"},
		// A peer without a port on a connection that names no unix listener
		// is charged as reported rather than to an empty key.
		{"no_port", "203.0.113.7", "203.0.113.7"},
		{"no_address", "@", "@"},
		{"empty", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", http.NoBody)
			req.RemoteAddr = tc.remote
			req.Header.Set("X-Forwarded-For", "198.51.100.9")
			if got := transportSource(req); got != tc.want {
				t.Errorf("transportSource(%q) = %q, want %q", tc.remote, got, tc.want)
			}
		})
	}
}

// TestGateFailure_Write_LogsARefusalTheClientNeverReceived covers the write
// failing under the refusal: the status is already committed, so nothing can
// be resent, and the log line is the only trace that a rejection was lost.
// The writer is the same broken connection the SSE heartbeat tests use.
func TestGateFailure_Write_LogsARefusalTheClientNeverReceived(t *testing.T) {
	logged := testutil.CaptureSlog(t)
	failure := &gateFailure{status: http.StatusUnauthorized, code: errCodeUnauthorized, message: "no token"}
	recorder := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(`{"id":7}`))

	failure.write(brokenResponseWriter{recorder}, r)

	if recorder.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d committed before the body failed", recorder.Code, http.StatusUnauthorized)
	}
	if !strings.Contains(logged.String(), "failed to write gate error response") {
		t.Errorf("log = %q, want the lost refusal reported", logged.String())
	}
}

// TestMcpServerGate_Middleware_RefusesASessionMintedForAnotherCredential
// drives the ownership check through the middleware rather than calling it
// directly, so the refusal is asserted the way a client sees it: a 404 with a
// JSON-RPC body, and the handler behind the gate never reached.
//
// GET and DELETE are covered beside the POST because on a stateful deployment
// they are the two methods that act on a session someone else created — GET
// opens its standalone SSE stream, DELETE terminates it — and because they used
// to be safe structurally rather than by this check: while each credential had a
// server of its own, a session ID could not name another credential's session on
// the server the request resolved to. One server per configuration shape removes
// that guarantee, so the check is the only thing left holding them.
func TestMcpServerGate_Middleware_RefusesASessionMintedForAnotherCredential(t *testing.T) {
	methods := map[string]string{
		http.MethodPost:   `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		http.MethodGet:    "",
		http.MethodDelete: "",
	}

	for method, body := range methods {
		t.Run(method, func(t *testing.T) {
			gate := newGate(t, okFactory)
			// A stateful deployment: GET and DELETE address a live session, so
			// they are resolved and ownership-checked like a POST.
			gate.stateless = false
			// An ownership table that knows nothing about the ID presented, so
			// whatever arrives was opened by somebody else or never existed.
			gate.sessions = newSessionOwners(false)

			var reached atomic.Bool
			handler := gate.middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				reached.Store(true)
			}))

			var payload io.Reader = http.NoBody
			if body != "" {
				payload = strings.NewReader(body)
			}
			req := httptest.NewRequestWithContext(t.Context(), method, "/mcp", payload)
			req.Header.Set("PRIVATE-TOKEN", gateTestToken)
			req.Header.Set(mcpSessionIDHeader, "opened-by-somebody-else")
			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, req)

			if recorder.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want %d for a session not open for the credential: %s",
					recorder.Code, http.StatusNotFound, recorder.Body.String())
			}
			if reached.Load() {
				t.Error("the MCP handler ran on a session the credential does not own")
			}
			// Only the POST carries a JSON-RPC id to echo; the other two have no
			// body at all, and the refusal must omit the member rather than send
			// a null id, which is not a legal RequestId.
			decoded := decodeJSONRPCError(t, recorder.Body.String(), jsonRPCIDFor(method)...)
			if decoded.Error.Message != wantSessionRefusal {
				t.Errorf("message = %q, want %q, which is true whichever of the two the ID was", decoded.Error.Message, wantSessionRefusal)
			}
		})
	}
}

// jsonRPCIDFor is the id a refusal to method must echo: the one the POST body
// carried, and none for the methods that carry no body.
func jsonRPCIDFor(method string) []string {
	if method == http.MethodPost {
		return []string{"1"}
	}
	return nil
}

// TestMcpServerGate_Middleware_AcceptsASessionTheCredentialOwns is the positive
// half: an ID recorded under the very entry the request resolves to is not a
// refusal, so the check refuses foreign sessions rather than sessions.
func TestMcpServerGate_Middleware_AcceptsASessionTheCredentialOwns(t *testing.T) {
	gitlab := gateStubGitLab(t, false)
	gate := newGateAgainst(t, okFactory, gitlab)
	gate.stateless = false
	gate.sessions = newSessionOwners(false)

	// The entry the gate will resolve for this credential, so the session is
	// recorded under the owner the request arrives as.
	entry := gateTestEntry(t, gate.pool, gateTestToken, gitlab)
	sessionID := newIdentifiedSessions(t).recordUnder(t, gate.sessions, entry.Owner())

	var reached atomic.Bool
	handler := gate.middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Store(true)
		w.WriteHeader(http.StatusAccepted)
	}))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp", http.NoBody)
	req.Header.Set("PRIVATE-TOKEN", gateTestToken)
	req.Header.Set(mcpSessionIDHeader, sessionID)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, req)

	if !reached.Load() {
		t.Fatalf("the request was refused with %d: %s", recorder.Code, recorder.Body.String())
	}
	if recorder.Code != http.StatusAccepted {
		t.Errorf("status = %d, want %d from the handler behind the gate", recorder.Code, http.StatusAccepted)
	}
}

// TestNewTransportBudget_WithoutALimiter_IsAbsent pins that no limiter means
// no budget at all rather than a budget that panics on first use: the nil
// budget is the documented shape of a deployment without a trusted proxy
// header, and every method already tolerates it.
func TestNewTransportBudget_WithoutALimiter_IsAbsent(t *testing.T) {
	t.Parallel()
	if budget := newTransportBudget(nil, authFailureWindow); budget != nil {
		t.Errorf("newTransportBudget(nil) = %+v, want nil", budget)
	}
	limiter := serverpool.NewAuthRateLimiter(2, authFailureWindow)
	if newTransportBudget(limiter, authFailureWindow).rateLimiter() != limiter {
		t.Error("rateLimiter() did not hand back the limiter the budget wraps")
	}
}

// TestLongestAuthBlock_AnswersWithTheLongestActiveBlock covers what a refused
// request is told when more than one budget holds it.
//
// Returning the first active budget understated whenever a shorter one was
// checked first: one failure can raise the minute-long lockout and the
// hour-long distinct-token block together, and a client told to come back in a
// minute spends the other fifty-nine being refused. Retry-After is a promise
// about when the next attempt can succeed.
func TestLongestAuthBlock_AnswersWithTheLongestActiveBlock(t *testing.T) {
	t.Parallel()

	const (
		lockout = time.Minute
		source  = 5 * time.Minute
		network = 10 * time.Minute
		spray   = time.Hour
	)

	cases := []struct {
		name                                          string
		lockedOut, sourceBlocked, sprayed, networkRef bool
		wantBlocked                                   bool
		wantAfter                                     time.Duration
		wantReason                                    string
	}{
		{name: "nothing active", wantBlocked: false},
		{name: "lockout alone", lockedOut: true, wantBlocked: true, wantAfter: lockout, wantReason: mcpotel.AuthBlockFailureLockout},
		{name: "source alone", sourceBlocked: true, wantBlocked: true, wantAfter: source, wantReason: mcpotel.AuthBlockTransportSource},
		{name: "spray alone", sprayed: true, wantBlocked: true, wantAfter: spray, wantReason: mcpotel.AuthBlockDistinctTokens},
		{name: "network alone", networkRef: true, wantBlocked: true, wantAfter: network, wantReason: mcpotel.AuthBlockNetworkAggregate},
		{
			name:      "lockout and spray together answer with the spray",
			lockedOut: true, sprayed: true,
			wantBlocked: true, wantAfter: spray, wantReason: mcpotel.AuthBlockDistinctTokens,
		},
		{
			name:      "lockout and source together answer with the source",
			lockedOut: true, sourceBlocked: true,
			wantBlocked: true, wantAfter: source, wantReason: mcpotel.AuthBlockTransportSource,
		},
		{
			name:          "source and network together answer with the network",
			sourceBlocked: true, networkRef: true,
			wantBlocked: true, wantAfter: network, wantReason: mcpotel.AuthBlockNetworkAggregate,
		},
		{
			name:      "all four answer with the longest",
			lockedOut: true, sourceBlocked: true, sprayed: true, networkRef: true,
			wantBlocked: true, wantAfter: spray, wantReason: mcpotel.AuthBlockDistinctTokens,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			blocked, after, reason := longestAuthBlock(
				authBlock{tc.lockedOut, lockout, mcpotel.AuthBlockFailureLockout},
				authBlock{tc.sourceBlocked, source, mcpotel.AuthBlockTransportSource},
				authBlock{tc.sprayed, spray, mcpotel.AuthBlockDistinctTokens},
				authBlock{tc.networkRef, network, mcpotel.AuthBlockNetworkAggregate},
			)
			if blocked != tc.wantBlocked || after != tc.wantAfter || reason != tc.wantReason {
				t.Errorf("longestAuthBlock() = (%v, %v, %q), want (%v, %v, %q)",
					blocked, after, reason, tc.wantBlocked, tc.wantAfter, tc.wantReason)
			}
		})
	}
}

// TestLongestAuthBlock_EqualDurations_KeepTheEarlierReason pins the tie-break,
// which is the one thing the comparison cannot decide on length. The earlier
// budget wins, so the reason recorded for two blocks of the same length does
// not depend on evaluation order changing.
func TestLongestAuthBlock_EqualDurations_KeepTheEarlierReason(t *testing.T) {
	t.Parallel()

	const equal = 30 * time.Second
	_, after, reason := longestAuthBlock(
		authBlock{true, equal, mcpotel.AuthBlockFailureLockout},
		authBlock{true, equal, mcpotel.AuthBlockTransportSource},
		authBlock{true, equal, mcpotel.AuthBlockDistinctTokens},
		authBlock{true, equal, mcpotel.AuthBlockNetworkAggregate},
	)
	if after != equal {
		t.Errorf("retryAfter = %v, want %v", after, equal)
	}
	if reason != mcpotel.AuthBlockFailureLockout {
		t.Errorf("reason = %q, want the first budget's %q", reason, mcpotel.AuthBlockFailureLockout)
	}
}

// TestLongestAuthBlock_AShorterLaterBlock_KeepsTheLongerEarlierOne covers the
// order the table above never produces, since its blocks lengthen in the
// order they are checked: a budget checked first can hold a request longer
// than the ones after it, because a block is measured by what is left of it.
// A lockout with fifty minutes left and a transport-source block with five
// must still answer fifty, and an escalated distinct-token block that has
// almost run out must not shorten it either.
func TestLongestAuthBlock_AShorterLaterBlock_KeepsTheLongerEarlierOne(t *testing.T) {
	t.Parallel()

	const (
		lockout = 50 * time.Minute
		source  = 5 * time.Minute
		spray   = time.Minute
		network = 2 * time.Minute
	)
	blocked, after, reason := longestAuthBlock(
		authBlock{true, lockout, mcpotel.AuthBlockFailureLockout},
		authBlock{true, source, mcpotel.AuthBlockTransportSource},
		authBlock{true, spray, mcpotel.AuthBlockDistinctTokens},
		authBlock{true, network, mcpotel.AuthBlockNetworkAggregate},
	)
	if !blocked || after != lockout || reason != mcpotel.AuthBlockFailureLockout {
		t.Errorf("longestAuthBlock() = (%v, %v, %q), want (true, %v, %q)",
			blocked, after, reason, lockout, mcpotel.AuthBlockFailureLockout)
	}
}

// TestTransportBudget_Window_FallsBackToTheDefault covers the two shapes a
// caller can leave the effective window in: a nil budget, which is a
// deployment without a trusted proxy header, and one built from a
// non-positive --auth-failure-window, which [transportFailureBudget] resolves
// to the default. Both answer with the default, because that is what their
// limiter was built with, and Retry-After is read off this value.
func TestTransportBudget_Window_FallsBackToTheDefault(t *testing.T) {
	t.Parallel()

	var absent *transportBudget
	if got := absent.window(); got != authFailureWindow {
		t.Errorf("(nil).window() = %v, want %v", got, authFailureWindow)
	}

	for _, window := range []time.Duration{0, -time.Second} {
		t.Run(window.String(), func(t *testing.T) {
			t.Parallel()
			budget := transportFailureBudget(&config.Config{TrustedProxyHeader: "X-Forwarded-For", AuthFailureWindow: window})
			if got := budget.window(); got != authFailureWindow {
				t.Errorf("window() with a configured window of %v = %v, want %v", window, got, authFailureWindow)
			}
		})
	}

	const configured = 5 * time.Minute
	limiter := serverpool.NewAuthRateLimiter(2, configured)
	if got := newTransportBudget(limiter, configured).window(); got != configured {
		t.Errorf("window() = %v, want the configured %v", got, configured)
	}
}

// TestTransportBudget_Cleanup_ForgetsLapsedPairsOnly covers the sweep the
// periodic cleanup runs: a pair whose window has passed is dropped, so the
// same key charges the source again on its next failure, and a pair still
// inside its window is kept, so it does not.
func TestTransportBudget_Cleanup_ForgetsLapsedPairsOnly(t *testing.T) {
	t.Parallel()

	budget := newTransportBudget(serverpool.NewAuthRateLimiter(3, authFailureWindow), authFailureWindow)
	const source = "203.0.113.7"
	budget.charge(source, "198.51.100.1")
	budget.charge(source, "198.51.100.2")

	budget.mu.Lock()
	budget.charged[source+"\x00"+"198.51.100.1"] = time.Now().Add(-2 * authFailureWindow)
	budget.mu.Unlock()

	budget.cleanup()

	budget.mu.Lock()
	remaining := len(budget.charged)
	budget.mu.Unlock()
	if remaining != 1 {
		t.Fatalf("cleanup left %d pair(s), want 1: the lapsed pair forgotten and the live one kept", remaining)
	}

	// The kept pair is still counted, so charging it again costs nothing.
	budget.charge(source, "198.51.100.2")
	if blocked, _ := budget.blockedFor(source); blocked {
		t.Fatal("a key still inside its window was charged a second time")
	}
	// The forgotten pair is a fresh key again, and it is the third one.
	budget.charge(source, "198.51.100.1")
	if blocked, _ := budget.blockedFor(source); !blocked {
		t.Error("a key whose window lapsed did not charge the source again after cleanup")
	}
}

// TestTransportFailureBudget_AZeroWindow_DeduplicatesOverTheDefault covers the
// configuration that reaches the budget with no window of its own: a zero
// --auth-failure-window, which turns the primary budget off and leaves this one
// to fall back to the default.
//
// The fallback has to reach the accounting, not only the value the budget
// reports. A pair remembered for no time at all is forgotten at once, so every
// failure of one client charges the source again, and the fleet budget counts
// failures rather than clients: the very aggregation it exists to avoid. A
// charge that counts again re-opens its pair at the time it was made, so a
// pair still stamped with its first charge was counted once.
func TestTransportFailureBudget_AZeroWindow_DeduplicatesOverTheDefault(t *testing.T) {
	t.Parallel()

	budget := transportFailureBudget(&config.Config{TrustedProxyHeader: "X-Forwarded-For"})
	const source, key = "203.0.113.7", "198.51.100.1"
	pair := source + "\x00" + key
	budget.charge(source, key)
	budget.mu.Lock()
	first := budget.charged[pair]
	budget.mu.Unlock()
	for range 4 {
		time.Sleep(time.Millisecond)
		budget.charge(source, key)
	}

	budget.mu.Lock()
	defer budget.mu.Unlock()
	if len(budget.charged) != 1 || !budget.charged[pair].Equal(first) {
		t.Errorf("one client failing five times left %d pair(s), the pair stamped %v after %v; a zero window deduplicated over nothing",
			len(budget.charged), budget.charged[pair], first)
	}
}

// TestTransportBudget_Charge_RechargesAPairWhoseWindowLapsed covers a pair the
// sweep has not reached yet. Its window has passed, so the key is a fresh
// failing client again and the source pays for it, whether or not cleanup has
// run in between: the sweep bounds the map, and the window is what decides.
func TestTransportBudget_Charge_RechargesAPairWhoseWindowLapsed(t *testing.T) {
	t.Parallel()

	budget := newTransportBudget(serverpool.NewAuthRateLimiter(2, authFailureWindow), authFailureWindow)
	const source, key = "203.0.113.7", "198.51.100.1"
	budget.charge(source, key)

	budget.mu.Lock()
	budget.charged[source+"\x00"+key] = time.Now().Add(-2 * authFailureWindow)
	budget.mu.Unlock()

	budget.charge(source, key)
	if blocked, _ := budget.blockedFor(source); !blocked {
		t.Error("a key whose window lapsed was not charged again; the source is let off a client it has not paid for this window")
	}
}

// TestTransportBudget_Charge_KeepsAPairThroughTheLastInstantOfItsWindow pins
// the edge of the deduplication window to the limiter's own.
//
// The limiter still counts a failure exactly one window after it, and forgets
// it only once more than a window has passed, so the pair that failure came
// from has to stay remembered at that instant too. Re-opening the pair one
// instant early charges the source a second time for a client the limiter
// still holds against it, which is the per-failure aggregation the budget
// exists to avoid. Only a fake clock can land a charge on that instant, which
// is what the bubble is for: nothing here touches a socket.
func TestTransportBudget_Charge_KeepsAPairThroughTheLastInstantOfItsWindow(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		budget := newTransportBudget(serverpool.NewAuthRateLimiter(2, authFailureWindow), authFailureWindow)
		const source, key = "203.0.113.7", "198.51.100.1"
		budget.charge(source, key)

		time.Sleep(authFailureWindow)
		budget.charge(source, key)
		if blocked, _ := budget.blockedFor(source); blocked {
			t.Error("a client charged exactly one window ago was charged again, while the limiter still holds its first failure: the source paid twice for one client")
		}
	})
}

// TestTransportBudget_Cleanup_KeepsAPairThroughTheLastInstantOfItsWindow is
// the sweep's half of the same edge. A sweep that lands exactly one window
// after a pair was charged keeps it, as the limiter's own sweep keeps the
// failure, so the client failing again at that instant does not cost the
// source a second time.
func TestTransportBudget_Cleanup_KeepsAPairThroughTheLastInstantOfItsWindow(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		budget := newTransportBudget(serverpool.NewAuthRateLimiter(2, authFailureWindow), authFailureWindow)
		const source, key = "203.0.113.7", "198.51.100.1"
		budget.charge(source, key)

		time.Sleep(authFailureWindow)
		budget.cleanup()
		budget.charge(source, key)
		if blocked, _ := budget.blockedFor(source); blocked {
			t.Error("a sweep exactly one window after a charge forgot the pair while the limiter kept the failure, so the same client charged the source twice")
		}
	})
}

// TestTransportBudget_Charge_KeepsTheSourceAndKeyApart pins the separator in
// the pair a charge is remembered under.
//
// Two addresses concatenate into one string in more than one way: source
// 10.0.0.1 with key 23.4.5.6 and source 10.0.0.12 with key 3.4.5.6 both read
// 10.0.0.123.4.5.6. Without the separator the second pair is taken for the
// first, and a source that has never been charged is let off its first client.
func TestTransportBudget_Charge_KeepsTheSourceAndKeyApart(t *testing.T) {
	t.Parallel()

	budget := newTransportBudget(serverpool.NewAuthRateLimiter(1, authFailureWindow), authFailureWindow)
	budget.charge("10.0.0.1", "23.4.5.6")
	budget.charge("10.0.0.12", "3.4.5.6")

	for _, source := range []string{"10.0.0.1", "10.0.0.12"} {
		t.Run(source, func(t *testing.T) {
			t.Parallel()
			if blocked, _ := budget.blockedFor(source); !blocked {
				t.Errorf("source %s was not charged for its one client", source)
			}
		})
	}
}

// pairsOf counts the (source, key) pairs the budget remembers for one source.
func pairsOf(budget *transportBudget, source string) int {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	n := 0
	for pair := range budget.charged {
		if strings.HasPrefix(pair, source+"\x00") {
			n++
		}
	}
	return n
}

// remembers reports whether the budget holds the pair of source and key.
func remembers(budget *transportBudget, source, key string) bool {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	_, held := budget.charged[source+"\x00"+key]
	return held
}

// fillerSource is the i'th of the distinct transport sources a test fills the
// limiter's table with.
func fillerSource(i int) string {
	return "10.1." + strconv.Itoa(i/256) + "." + strconv.Itoa(i%256)
}

// TestTransportBudget_Charge_KeepsNoPairForASourceTheFullLimiterDidNotRecord
// is issue 982's measurement with the limiter's table full.
//
// Once as many sources as the table tracks have failed inside one window, the
// limiter records no new one, so a source arriving then is never blocked by
// this budget. The pairs the budget kept for it were the only thing left
// growing: one for every key that source failed with, removed only by the
// sweep. A pair is now kept only for a failure the limiter recorded, so the
// source keeps none however many keys it fails with, and the map stays at the
// one pair each filling source was charged.
func TestTransportBudget_Charge_KeepsNoPairForASourceTheFullLimiterDidNotRecord(t *testing.T) {
	t.Parallel()

	budget := newTransportBudget(serverpool.NewAuthRateLimiter(transportFailureLimit, authFailureWindow), authFailureWindow)
	for i := range tenancy.AuthTrackedSources {
		budget.charge(fillerSource(i), "198.51.100.1")
	}

	const source = "203.0.113.7"
	const keys = 100000
	for i := range keys {
		budget.charge(source, "key-"+strconv.Itoa(i))
	}

	if got := pairsOf(budget, source); got != 0 {
		t.Errorf("a source the full limiter never recorded holds %d pairs after failing with %d keys, want none: the record grows with the keys a caller mints", got, keys)
	}
	budget.mu.Lock()
	total := len(budget.charged)
	budget.mu.Unlock()
	if total != tenancy.AuthTrackedSources {
		t.Errorf("the budget holds %d pairs, want the %d the filling sources were charged", total, tenancy.AuthTrackedSources)
	}
	if blocked, _ := budget.blockedFor(source); blocked {
		t.Error("a source whose failures the limiter never recorded was blocked")
	}
}

// TestTransportBudget_Charge_BlocksAtTheLimitAndKeepsNoMoreThanItsPairs is the
// same measurement with room in the table: the source is blocked at the limit,
// as before, and the pairs it holds stay at the limit's worth whatever it is
// charged after that, a charge the gates can still make for a request that
// passed their check before the block. At the bound a fresh key takes the
// place of the source's own oldest pair (issue 982), so another source's pair
// is never what makes room (INV-005).
func TestTransportBudget_Charge_BlocksAtTheLimitAndKeepsNoMoreThanItsPairs(t *testing.T) {
	t.Parallel()

	budget := newTransportBudget(serverpool.NewAuthRateLimiter(transportFailureLimit, authFailureWindow), authFailureWindow)
	const source, other, otherKey = "203.0.113.7", "203.0.113.8", "198.51.100.9"
	budget.charge(other, otherKey)

	for i := range transportFailureLimit {
		budget.charge(source, "key-"+strconv.Itoa(i))
	}
	if blocked, _ := budget.blockedFor(source); !blocked {
		t.Fatalf("a source charged %d distinct keys was not blocked", transportFailureLimit)
	}

	for i := range transportFailureLimit {
		budget.charge(source, "past-the-block-"+strconv.Itoa(i))
	}
	if got := pairsOf(budget, source); got != transportFailureLimit {
		t.Errorf("the source holds %d pairs, want the %d its limit is worth", got, transportFailureLimit)
	}
	if !remembers(budget, other, otherKey) {
		t.Error("another source's pair was taken to make room for this one's")
	}
}

// TestTransportBudget_Charge_AfterTheBlockLifts_StillChargesAFreshKey covers
// the bound's other half (issue 982, decided 2026-10-17): a source whose block
// has lifted can still hold its limit's worth of pairs from the window that
// blocked it, and a fresh key then takes the place of the source's own oldest
// pair and is charged as any other. Stopping at the bound instead would let the
// source fail with fresh keys uncharged until its old pairs lapse. Only a fake
// clock can put the block's end between the two pairs' windows.
func TestTransportBudget_Charge_AfterTheBlockLifts_StillChargesAFreshKey(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		budget := newTransportBudget(serverpool.NewAuthRateLimiter(2, authFailureWindow), authFailureWindow)
		const source, other, otherKey = "203.0.113.7", "203.0.113.8", "198.51.100.9"
		// The oldest pair of all is another source's, so a bound that made
		// room across sources would take it first.
		budget.charge(other, otherKey)
		budget.charge(source, "198.51.100.1")
		time.Sleep(authFailureWindow / 2)
		budget.charge(source, "198.51.100.2")
		if blocked, _ := budget.blockedFor(source); !blocked {
			t.Fatal("two distinct keys did not block a source whose limit is two")
		}

		time.Sleep(authFailureWindow/2 + time.Second)
		if blocked, _ := budget.blockedFor(source); blocked {
			t.Fatal("the block did not lift a window after the first failure")
		}

		budget.charge(source, "198.51.100.3")
		if got := pairsOf(budget, source); got != 2 {
			t.Errorf("the source holds %d pairs after a fresh key at its bound, want its limit of 2", got)
		}
		if remembers(budget, source, "198.51.100.1") || !remembers(budget, source, "198.51.100.2") {
			t.Error("the fresh key did not take the place of the source's oldest pair")
		}

		budget.charge(source, "198.51.100.4")
		if blocked, _ := budget.blockedFor(source); !blocked {
			t.Error("fresh keys after the block lifted were not charged: the source fails uncharged at its bound")
		}
		if got := pairsOf(budget, source); got != 2 {
			t.Errorf("the source holds %d pairs, want its limit of 2", got)
		}
		if !remembers(budget, other, otherKey) {
			t.Error("another source's pair was taken to make room for this one's")
		}
	})
}

// TestTransportBudget_Charge_ALapsedPairReopensInPlace pins that a key whose
// pair lapsed is re-opened where it stands: it is already one of the source's
// pairs, so failing again takes no room and reclaims nothing, and the source
// still holds its other pair. A fresh key after it is the one that has to make
// room, and takes the oldest.
func TestTransportBudget_Charge_ALapsedPairReopensInPlace(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		budget := newTransportBudget(serverpool.NewAuthRateLimiter(2, authFailureWindow), authFailureWindow)
		const source = "203.0.113.7"
		budget.charge(source, "198.51.100.1")
		time.Sleep(authFailureWindow / 4)
		budget.charge(source, "198.51.100.2")

		time.Sleep(authFailureWindow + authFailureWindow/2)
		budget.charge(source, "198.51.100.2")
		if got := pairsOf(budget, source); got != 2 {
			t.Errorf("re-opening a lapsed pair left the source %d pairs, want both kept: re-opening one is not growth", got)
		}

		budget.charge(source, "198.51.100.3")
		if got := pairsOf(budget, source); got != 2 {
			t.Errorf("the source holds %d pairs after a fresh key at its bound, want its limit of 2", got)
		}
		if remembers(budget, source, "198.51.100.1") {
			t.Error("the fresh key did not take the place of the source's oldest pair")
		}
	})
}

// TestTransportBudget_Charge_ChargesAFailureOnceTheFullLimiterHasRoom covers
// what a pair kept for an unrecorded failure used to cost. With the limiter's
// table full a source's failure is not counted, which is the cap's own choice,
// and the source is not blocked by it (INV-007). The pair kept beside it then
// stood in for a charge that never happened: once the table had room, the same
// key failing again inside the pair's window was not charged at all. Kept only
// for a recorded failure, it is charged once the limiter can record it.
func TestTransportBudget_Charge_ChargesAFailureOnceTheFullLimiterHasRoom(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		budget := newTransportBudget(serverpool.NewAuthRateLimiter(1, authFailureWindow), authFailureWindow)
		for i := range tenancy.AuthTrackedSources {
			budget.charge(fillerSource(i), "198.51.100.1")
		}

		time.Sleep(authFailureWindow / 2)
		const source, key = "203.0.113.7", "198.51.100.7"
		budget.charge(source, key)
		if blocked, _ := budget.blockedFor(source); blocked {
			t.Fatal("a failure the full limiter did not record blocked the source")
		}
		if got := pairsOf(budget, source); got != 0 {
			t.Errorf("the source holds %d pairs for a failure the limiter did not record, want none", got)
		}

		// The filling sources' windows pass, and the limiter has room again.
		time.Sleep(authFailureWindow/2 + time.Second)
		budget.charge(source, key)
		if blocked, _ := budget.blockedFor(source); !blocked {
			t.Error("the key's next failure was not charged once the limiter had room: the pair kept for an unrecorded failure stood in for a charge")
		}
	})
}

// TestTransportBudget_Cleanup_KeepsTheRoomOfAPairItKeeps covers the sweep's
// side of the bound: a pair it keeps still counts against its source's room, so
// the fresh keys after it make room as any others do, and a source whose every
// pair lapsed leaves nothing behind.
func TestTransportBudget_Cleanup_KeepsTheRoomOfAPairItKeeps(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		budget := newTransportBudget(serverpool.NewAuthRateLimiter(2, authFailureWindow), authFailureWindow)
		const source, other = "203.0.113.7", "203.0.113.8"
		budget.charge(other, "198.51.100.9")
		budget.charge(source, "198.51.100.1")
		time.Sleep(authFailureWindow / 2)
		budget.charge(source, "198.51.100.2")

		time.Sleep(authFailureWindow/2 + time.Second)
		budget.cleanup()
		if got := pairsOf(budget, source); got != 1 {
			t.Fatalf("cleanup left the source %d pairs, want the one still inside its window", got)
		}
		if got := pairsOf(budget, other); got != 0 {
			t.Errorf("cleanup left %d pairs of a source whose every pair lapsed, want none", got)
		}

		budget.charge(source, "198.51.100.3")
		budget.charge(source, "198.51.100.4")
		if got := pairsOf(budget, source); got != 2 {
			t.Errorf("the source holds %d pairs, want its limit of 2: the sweep lost count of the pair it kept", got)
		}
	})
}

// TestTransportBudget_Cleanup_ForgetsASourceWithNoPairLeft holds the index of
// pairs by source to the pairs themselves: a source whose every pair lapsed is
// dropped from it by the sweep, so the index is bounded as the pairs are
// rather than by every source that ever failed.
func TestTransportBudget_Cleanup_ForgetsASourceWithNoPairLeft(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		budget := newTransportBudget(serverpool.NewAuthRateLimiter(2, authFailureWindow), authFailureWindow)
		budget.charge("203.0.113.7", "198.51.100.1")
		budget.charge("203.0.113.8", "198.51.100.1")

		time.Sleep(authFailureWindow + time.Second)
		budget.cleanup()

		budget.mu.Lock()
		sources, pairs := len(budget.bySource), len(budget.charged)
		budget.mu.Unlock()
		if sources != 0 || pairs != 0 {
			t.Errorf("after every pair lapsed the budget indexes %d sources and holds %d pairs, want neither", sources, pairs)
		}
	})
}

// sourcesHeld counts the distinct transport sources the budget holds a pair
// of, and the pairs, read off the flat map alone.
func sourcesHeld(budget *transportBudget) (sources, pairs int) {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	seen := map[string]struct{}{}
	for pair := range budget.charged {
		source, _, _ := strings.Cut(pair, "\x00")
		seen[source] = struct{}{}
	}
	return len(seen), len(budget.charged)
}

// TestTransportBudget_Charge_TurningTheLimiterOverDoesNotStackSources is the
// cross-source half of issue 982's bound under the rotation that broke it. The
// limiter's full table forgets a lapsed record on its own, at most an eighth of
// a window after it lapses, so it takes a whole new table of sources every
// window, while the budget forgot a pair only at its sweep, every five minutes
// (AUB-005): each generation of sources between two sweeps stacked on the
// last, and four of them held four tables' worth of pairs. Once the budget
// indexes as many sources as the limiter's table can hold, a new source first
// makes it forget every source none of whose pairs is live, so a generation
// whose pairs have all lapsed leaves nothing behind for the next.
func TestTransportBudget_Charge_TurningTheLimiterOverDoesNotStackSources(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		const limit = 2
		budget := newTransportBudget(serverpool.NewAuthRateLimiter(limit, authFailureWindow), authFailureWindow)
		for generation := range 4 {
			for i := range tenancy.AuthTrackedSources {
				source := "g" + strconv.Itoa(generation) + "-" + fillerSource(i)
				for k := range limit {
					budget.charge(source, "key-"+strconv.Itoa(k))
				}
			}
			sources, pairs := sourcesHeld(budget)
			if sources != tenancy.AuthTrackedSources || pairs != limit*tenancy.AuthTrackedSources {
				t.Fatalf("after generation %d the budget holds %d pairs of %d sources, want the %d pairs of the %d sources this generation charged",
					generation, pairs, sources, limit*tenancy.AuthTrackedSources, tenancy.AuthTrackedSources)
			}
			time.Sleep(authFailureWindow + time.Second)
		}
	})
}

// TestTransportBudget_Charge_HoldsAtMostThreeTablesOfSources is the bound the
// cross-source half rests on, under the rotation that comes nearest it. A pair
// outlives its source's record in the limiter when the source is charged late
// in that record's window, so the limiter can take a new table of sources
// while the last one's pairs are still live, and the budget keeps those. What
// it never keeps, once its index is full, is a source with no live pair, and
// every source it holds was charged while the limiter held a record of it, so
// it holds no more sources than the limiter's table held over a window and an
// eighth: three tables' worth at most, whatever the window. Each generation
// here leaves two, and before the bound every generation stayed until the
// sweep.
func TestTransportBudget_Charge_HoldsAtMostThreeTablesOfSources(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		budget := newTransportBudget(serverpool.NewAuthRateLimiter(2, authFailureWindow), authFailureWindow)
		const most = 3 * tenancy.AuthTrackedSources
		for generation := range 6 {
			sources := make([]string, tenancy.AuthTrackedSources)
			for i := range sources {
				sources[i] = "g" + strconv.Itoa(generation) + "-" + fillerSource(i)
				budget.charge(sources[i], "first")
			}
			// The second key is charged into each record a second before
			// it lapses, so its pair outlives the record by a window less
			// that second.
			time.Sleep(authFailureWindow - time.Second)
			for _, source := range sources {
				budget.charge(source, "last")
			}
			if held, _ := sourcesHeld(budget); held > most {
				t.Fatalf("after generation %d the budget holds pairs of %d sources, want at most the %d of three limiter tables", generation, held, most)
			}
			time.Sleep(2 * time.Second)
		}
	})
}

// TestTransportBudget_Charge_ForgetsLapsedSourcesAnEighthOfAWindowApart pins
// when the budget forgets a source with no live pair outside its sweep: when a
// new source arrives while it indexes as many sources as the limiter's table
// can hold, and at most once every eighth of a window, as the limiter sweeps
// its own full table, so a flood of new sources cannot make each of them pay
// for a pass over the index. A source last charged exactly a window ago is
// still live, and is kept.
func TestTransportBudget_Charge_ForgetsLapsedSourcesAnEighthOfAWindowApart(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		budget := newTransportBudget(serverpool.NewAuthRateLimiter(transportFailureLimit, authFailureWindow), authFailureWindow)
		const lapsing, lapsingToo, edge = "203.0.113.1", "203.0.113.2", "203.0.113.3"
		const first, second, third = "203.0.113.11", "203.0.113.12", "203.0.113.13"
		eighth := authFailureWindow / 8
		start := time.Now()
		firstSweep := authFailureWindow + time.Second
		secondSweep := firstSweep + eighth
		at := func(offset time.Duration) { time.Sleep(time.Until(start.Add(offset))) }

		// The index fills to the limiter's ceiling: a generation that has
		// lapsed by the first sweep, two sources that outlive it and lapse
		// before the second, and one exactly a window old at the second.
		for i := range tenancy.AuthTrackedSources - 3 {
			budget.charge(fillerSource(i), "key")
		}
		at(2 * time.Second)
		budget.charge(lapsing, "key")
		budget.charge(lapsingToo, "key")
		at(secondSweep - authFailureWindow)
		budget.charge(edge, "key")

		at(firstSweep)
		budget.charge(first, "key")
		if held, _ := sourcesHeld(budget); held != 4 || remembers(budget, fillerSource(0), "key") {
			t.Fatalf("a new source at the ceiling left pairs of %d sources, want the 3 still live and itself: the lapsed generation was not forgotten", held)
		}
		for i := range tenancy.AuthTrackedSources - 4 {
			budget.charge("b-"+fillerSource(i), "key")
		}

		// An eighth of a window less a nanosecond after the first sweep, a
		// new source does not sweep again, though two sources have lapsed.
		at(secondSweep - time.Nanosecond)
		budget.blockedFor(lapsing) // the limiter forgets its lapsed record, which makes room for one more
		budget.charge(second, "key")
		if !remembers(budget, lapsing, "key") {
			t.Fatal("a new source swept the index again before an eighth of a window had passed")
		}

		at(secondSweep)
		budget.charge(third, "key")
		if remembers(budget, lapsing, "key") || remembers(budget, lapsingToo, "key") {
			t.Error("a new source an eighth of a window after the last sweep did not forget the sources with no live pair")
		}
		if !remembers(budget, edge, "key") {
			t.Error("a source last charged exactly a window ago was forgotten while its pair was live")
		}
		if held, _ := sourcesHeld(budget); held != tenancy.AuthTrackedSources {
			t.Errorf("the budget holds pairs of %d sources, want the %d still live", held, tenancy.AuthTrackedSources)
		}
	})
}

// TestTransportBudget_Charge_ChargesAConcurrentFreshPairOnce pins what asking
// the limiter under the budget's own lock buys (issue 982): failures of one
// fresh pair that arrive together are one key failing, and are charged once.
// Were the limiter asked after the lock is released, every failure that read
// the pair as fresh before the first one kept it would be charged, and a
// source whose limit is two would be blocked by a single key.
func TestTransportBudget_Charge_ChargesAConcurrentFreshPairOnce(t *testing.T) {
	t.Parallel()

	budget := newTransportBudget(serverpool.NewAuthRateLimiter(2, authFailureWindow), authFailureWindow)
	const rounds, callers = 200, 32
	blocked := 0
	for round := range rounds {
		source := fillerSource(round)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range callers {
			wg.Go(func() {
				<-start
				budget.charge(source, "198.51.100.1")
			})
		}
		close(start)
		wg.Wait()
		if isBlocked, _ := budget.blockedFor(source); isBlocked {
			blocked++
		}
	}
	if blocked != 0 {
		t.Errorf("%d of %d sources were blocked by %d concurrent failures of one key, want none: a fresh pair was charged more than once", blocked, rounds, callers)
	}
}

// TestNewHeader_IgnoresAnOddTrailingName pins what the pair builder does with
// a name that has no value: it is dropped, rather than emitted empty or read
// past the end of the list.
func TestNewHeader_IgnoresAnOddTrailingName(t *testing.T) {
	t.Parallel()

	h := newHeader("WWW-Authenticate", `Bearer realm="x"`, "Retry-After")

	if got := h.Get("WWW-Authenticate"); got != `Bearer realm="x"` {
		t.Errorf("WWW-Authenticate = %q, want the value it was paired with", got)
	}
	if _, present := h["Retry-After"]; present {
		t.Errorf("header = %v, want the unpaired Retry-After left out", h)
	}
	if len(h) != 1 {
		t.Errorf("header = %v, want exactly the one complete pair", h)
	}
}

// TestLongestAuthBlock_AnActiveBlockWithNoTimeLeftStillRefuses covers a budget
// that reports itself blocked with nothing left to wait.
//
// Whether a request is refused is the budget's answer, and the time is only
// what Retry-After says about it. A block ending this instant is still a block,
// and [retryAfterSeconds] answers it with one second; dropping it for having no
// length would admit the request the budget just refused.
func TestLongestAuthBlock_AnActiveBlockWithNoTimeLeftStillRefuses(t *testing.T) {
	t.Parallel()

	blocked, after, reason := longestAuthBlock(
		authBlock{true, 0, mcpotel.AuthBlockFailureLockout},
		authBlock{false, 0, mcpotel.AuthBlockTransportSource},
		authBlock{false, 0, mcpotel.AuthBlockDistinctTokens},
		authBlock{false, 0, mcpotel.AuthBlockNetworkAggregate},
	)
	if !blocked || after != 0 || reason != mcpotel.AuthBlockFailureLockout {
		t.Errorf("longestAuthBlock(active, 0) = (%v, %v, %q), want (true, 0, %q)",
			blocked, after, reason, mcpotel.AuthBlockFailureLockout)
	}
}

// TestMcpServerGate_WithIdentity_AnUnresolvedUserIsLeftAbsent covers the pool
// holding an entry whose user it could not name: GitLab accepted the token and
// answered /user without an id.
//
// The entry exists, so the lookup succeeds, and it is the identity inside it
// that is empty. Storing it would put an identity with an instance and no user
// on the context, which a handler reads as an authenticated call by nobody.
func TestMcpServerGate_WithIdentity_AnUnresolvedUserIsLeftAbsent(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"username":"no-id-sent"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	gate := newGateAgainst(t, okFactory, srv.URL)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
	req.Header.Set("PRIVATE-TOKEN", "glpat-anonymous")
	if _, failure := gate.resolve(req); failure != nil {
		t.Fatalf("resolve: %+v", failure)
	}
	if _, pooled := gate.pool.IdentityFor("glpat-anonymous", srv.URL); !pooled {
		t.Fatal("the pool holds no entry for the credential; the case under test is an entry with an unnamed user")
	}

	if got := toolutil.IdentityFromContext(gate.withIdentity(t.Context(), req)); got != (toolutil.UserIdentity{}) {
		t.Errorf("identity = %+v, want nothing stored for a user the pool could not name", got)
	}
}

// TestMCPServerGate_Blocked_RetryAfterIsTheBlockThatHoldsIt is the gate's
// half of the guard test of the same name: the 429 announces what the block
// holding the request has left, ten minutes for the distinct-token budget's
// first rung here, and not the one-minute failure window.
func TestMCPServerGate_Blocked_RetryAfterIsTheBlockThatHoldsIt(t *testing.T) {
	gate := newGateAgainst(t, okFactory, gateStubGitLab(t, true))
	gate.limiter = nil
	gate.spray = serverpool.NewDistinctTokenBudget(2, time.Hour, 10*time.Minute)
	handler := gate.middleware(http.NotFoundHandler())

	post := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader("{}"))
		if token != "" {
			req.Header.Set("PRIVATE-TOKEN", token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	post("glpat-refused-a")
	post("glpat-refused-b")

	rec := post("")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusTooManyRequests)
	}
	assertRetryAfterWithin(t, rec.Header().Get("Retry-After"), 9*time.Minute, 10*time.Minute)
}

// TestMCPServerGate_OAuthMode_EachUnauthorizedNamesItsOwnVerdict drives the
// gate's two 401s in oauth mode, where their challenges differ: RFC 6750
// section 3.1 forbids an error code on the answer to a request that carried no
// credential, and a credential GitLab refused is answered with invalid_token,
// the verdict the bearer guard gives the same judgement. In legacy mode the two
// challenges are the same string, so only this mode can tell them apart.
func TestMCPServerGate_OAuthMode_EachUnauthorizedNamesItsOwnVerdict(t *testing.T) {
	newOAuthGate := func(t *testing.T) *mcpServerGate {
		t.Helper()
		gate := newGateAgainst(t, okFactory, gateStubGitLab(t, true))
		gate.limiter = nil
		gate.oauthMode, gate.bearerOnly = true, true
		gate.challenge = oauthChallenge("api", testMetadataURL)
		return gate
	}
	post := func(t *testing.T, gate *mcpServerGate, bearer string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader("{}"))
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		gate.middleware(http.NotFoundHandler()).ServeHTTP(rec, req)
		return rec
	}

	t.Run("no credential", func(t *testing.T) {
		gate := newOAuthGate(t)
		rec := post(t, gate, "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
		if got := rec.Header().Get("WWW-Authenticate"); got != gate.challenge {
			t.Errorf("challenge = %q, want the plain %q: a request that carried nothing has got nothing wrong", got, gate.challenge)
		}
	})

	t.Run("a credential GitLab refused", func(t *testing.T) {
		gate := newOAuthGate(t)
		rec := post(t, gate, "gloas-refused")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
		if got := rec.Header().Get("WWW-Authenticate"); !strings.Contains(got, `error="invalid_token"`) {
			t.Errorf("challenge = %q, want the invalid_token verdict", got)
		}
	})
}

// gateRequestCarrying builds a POST to the MCP endpoint carrying each header
// whose value is not empty.
func gateRequestCarrying(t *testing.T, headers map[string]string) *http.Request {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader("{}"))
	for name, value := range headers {
		if value != "" {
			req.Header.Set(name, value)
		}
	}
	return req
}

// TestMCPServerGate_EachRefusal_CarriesItsOwnStatusAndCode drives every
// refusal the legacy gate makes through its middleware and reads what a client
// reads: the status, the JSON-RPC code, the challenge, the Retry-After and the
// sentence.
//
// The status and the code travel together and a client may act on either, so
// each is asserted apart; a refusal whose code was taken from a neighboring
// branch reads as a different condition to a client that routes on the code.
// Only a block answers Retry-After. The failure lockout and the transport
// source each have a row, with windows the other does not share, so a block
// announced with its neighbor's remaining time is a different number; the
// distinct-token block is held by
// TestMCPServerGate_Blocked_RetryAfterIsTheBlockThatHoldsIt.
//
// The two session cases are answered alike on the wire (issue 1102), so the
// response alone cannot show which branch refused them, and a foreign session
// whose ID was never recorded would pass as one. Each therefore asserts the
// line the session check logged as well, and every other case that the check
// logged neither.
//
// Not parallel: it replaces the process-wide default logger.
func TestMCPServerGate_EachRefusal_CarriesItsOwnStatusAndCode(t *testing.T) {
	stub := gateStubGitLab(t, false)
	refusing := gateStubGitLab(t, true)
	// A session recorded under a credential other than the one the request
	// presents. The gate answers it in the words it answers a session it does
	// not hold at all, the case after it (issue 1102).
	foreign := newSessionOwners(false)
	foreignID := newIdentifiedSessions(t).recordUnder(t, foreign, "another-credential")

	cases := []struct {
		name string
		// instance is the stub the gate's pool asks about credentials.
		instance string
		// factory builds the pool's servers; nil is okFactory.
		factory serverpool.ServerFactory
		// arm puts the gate in the state under test, or nil for none.
		arm       func(*mcpServerGate)
		token     string
		header    string
		session   string
		status    int
		code      int
		challenge string
		// retryAfter is the length of the block that refused the request,
		// or zero where the refusal must carry no Retry-After; see
		// [assertRetryAfterIsTheBlock].
		retryAfter time.Duration
		says       string
		// line is the message the session check logged, and level its
		// level; empty for a refusal made before the check, which logs
		// neither of its lines.
		line  string
		level string
	}{
		{
			name: "no credential", instance: stub,
			status: http.StatusUnauthorized, code: errCodeUnauthorized,
			challenge: legacyAuthChallenge, says: missingTokenMessage,
		},
		{
			name: "a blocked address", instance: stub,
			arm: func(g *mcpServerGate) {
				g.limiter = serverpool.NewAuthRateLimiter(1, authFailureWindow)
				g.limiter.RecordFailure("192.0.2.1")
			},
			token:  gateTestToken,
			status: http.StatusTooManyRequests, code: errCodeTooManyRequests,
			retryAfter: authFailureWindow, says: "Too many failed authentication attempts",
		},
		{
			// The gate's own failure limiter stays armed and unspent, so the
			// one budget holding the request is the source's, and a
			// Retry-After taken from the limiter's side reads as a second.
			name: "a blocked transport source", instance: stub,
			arm: func(g *mcpServerGate) {
				g.sourceBudget = newTransportBudget(serverpool.NewAuthRateLimiter(1, sourceBlockWindow), sourceBlockWindow)
				g.sourceBudget.charge("192.0.2.1", "198.51.100.1")
			},
			token:  gateTestToken,
			status: http.StatusTooManyRequests, code: errCodeTooManyRequests,
			retryAfter: sourceBlockWindow, says: "Too many failed authentication attempts",
		},
		{
			name: "no instance selected where several are published", instance: stub,
			arm:    func(g *mcpServerGate) { g.gitlabURLs = []string{stub, "https://gitlab.other.example"} },
			token:  gateTestToken,
			status: http.StatusBadRequest, code: errCodeInvalidRequest,
			says: "Ask the operator which instances it publishes.",
		},
		{
			name: "no instance named where none is published", instance: stub,
			arm:    func(g *mcpServerGate) { g.gitlabURLs = nil },
			token:  gateTestToken,
			status: http.StatusBadRequest, code: errCodeInvalidRequest,
			says: capitalizeFirst(serverpool.ErrMissingGitLabURL.Error()) + ".",
		},
		{
			name: "a destination the caller named that this server will not dial", instance: stub,
			arm:   func(g *mcpServerGate) { g.gitlabURLs = nil },
			token: gateTestToken, header: "http://169.254.169.254",
			status: http.StatusBadRequest, code: errCodeInvalidRequest,
			says: "destination refused",
		},
		{
			name: "a credential GitLab refused", instance: refusing,
			token:  "glpat-refused",
			status: http.StatusUnauthorized, code: errCodeUnauthorized,
			challenge: legacyAuthChallenge, says: "GitLab rejected this token.",
		},
		{
			name: "a pool that could not be built", instance: stub, factory: failingFactory,
			token:  gateTestToken,
			status: http.StatusServiceUnavailable, code: errCodeUpstreamUnavailable,
			says: "retry shortly",
		},
		{
			name: "a session another credential owns", instance: stub,
			arm:   func(g *mcpServerGate) { g.sessions = foreign },
			token: gateTestToken, session: foreignID,
			status: http.StatusNotFound, code: errCodeInvalidRequest,
			says: wantSessionRefusal, line: foreignSessionLine, level: "WARN",
		},
		{
			name: "a session this process does not hold", instance: stub,
			arm:   func(g *mcpServerGate) { g.sessions = newSessionOwners(false) },
			token: gateTestToken, session: "ended-or-never-opened-here",
			status: http.StatusNotFound, code: errCodeInvalidRequest,
			says: wantSessionRefusal, line: unheldSessionLine, level: "INFO",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			factory := tc.factory
			if factory == nil {
				factory = okFactory
			}
			gate := newGateAgainst(t, factory, tc.instance)
			if tc.arm != nil {
				tc.arm(gate)
			}
			logged := captureJSONLog(t)
			rec := httptest.NewRecorder()
			gate.middleware(http.NotFoundHandler()).ServeHTTP(rec, gateRequestCarrying(t, map[string]string{
				"PRIVATE-TOKEN":                   tc.token,
				serverpool.RequestOptionGitLabURL: tc.header,
				mcpSessionIDHeader:                tc.session,
			}))

			if rec.Code != tc.status {
				t.Errorf("status = %d, want %d", rec.Code, tc.status)
			}
			decoded := decodeJSONRPCError(t, rec.Body.String())
			if decoded.Error.Code != tc.code {
				t.Errorf("error.code = %d, want %d", decoded.Error.Code, tc.code)
			}
			if got := rec.Header().Get("WWW-Authenticate"); got != tc.challenge {
				t.Errorf("WWW-Authenticate = %q, want %q", got, tc.challenge)
			}
			assertRetryAfterIsTheBlock(t, rec.Header().Get("Retry-After"), tc.retryAfter)
			if !strings.Contains(decoded.Error.Message, tc.says) {
				t.Errorf("message = %q, want it to carry %q", decoded.Error.Message, tc.says)
			}
			assertSessionCheckLogged(t, logged.String(), tc.line, tc.level)
		})
	}
}

// TestMCPServerGate_OAuthMode_BuildsTheEntryOnTheScopesTheBearerCarried covers
// the scopes the bearer middleware verified reaching the pool.
//
// The pool cannot ask GitLab what an OAuth access token may do, since the PAT
// self endpoint does not answer for one, so the scopes introspection already
// returned are the only account of its authority there is. A read_api bearer
// whose scopes were dropped on the way is built as a token of unknown
// authority, which is to say one that may write, and is served the writing
// surface. The stub answers /user and nothing else, which is what an instance
// asked about an OAuth token's scopes effectively does.
func TestMCPServerGate_OAuthMode_BuildsTheEntryOnTheScopesTheBearerCarried(t *testing.T) {
	stub := gateStubGitLab(t, false)
	pool := serverpool.New(&config.Config{GitLabURL: stub, Tier: edition.Free, TierExplicit: true}, okFactory)
	t.Cleanup(pool.Close)
	gate := &mcpServerGate{
		pool: pool, gitlabURLs: []string{stub},
		challenge: oauthChallenge("api", testMetadataURL), oauthMode: true, bearerOnly: true,
	}
	verify := func(context.Context, string, *http.Request) (*auth.TokenInfo, error) {
		return &auth.TokenInfo{UserID: "7", Scopes: []string{"read_api"}, Expiration: time.Now().Add(time.Hour)}, nil
	}
	handler := auth.RequireBearerToken(verify, nil)(gate.middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer gloas-read-only")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	entry := gateTestEntry(t, pool, "gloas-read-only", stub)
	if cfg := entry.Config(); !cfg.ReadAPIOnly || !slices.Equal(cfg.TokenScopes, []string{"read_api"}) {
		t.Errorf("entry built with scopes %v, read_api only %v; want the bearer's [read_api] and the surface read_api reaches",
			cfg.TokenScopes, cfg.ReadAPIOnly)
	}
}

// TestMCPServerGate_OAuthMode_TheExemptionIsJudgedOnTheBearer covers which
// credential the address-block exemption asks the pool about in oauth mode.
//
// The request executes as its bearer, never as a PRIVATE-TOKEN it may also
// carry, so the bearer is what has to be admitted. A request pairing an
// admitted PRIVATE-TOKEN with a bearer nobody has verified would otherwise be
// let past the block on the strength of a credential it will not run as, and
// the unverified bearer would be taken to GitLab from an address that is
// blocked.
func TestMCPServerGate_OAuthMode_TheExemptionIsJudgedOnTheBearer(t *testing.T) {
	stub := gateStubGitLab(t, false)
	gate := newGateAgainst(t, okFactory, stub)
	gate.oauthMode, gate.bearerOnly = true, true
	gate.challenge = oauthChallenge("api", testMetadataURL)
	gateTestEntry(t, gate.pool, "gloas-admitted", stub)
	gate.limiter = serverpool.NewAuthRateLimiter(1, authFailureWindow)
	gate.limiter.RecordFailure("192.0.2.1")

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader("{}"))
	req.Header.Set("PRIVATE-TOKEN", "gloas-admitted")
	req.Header.Set("Authorization", "Bearer gloas-never-verified")
	rec := httptest.NewRecorder()
	gate.middleware(http.NotFoundHandler()).ServeHTTP(rec, req)

	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want %d: the bearer is not admitted, whatever PRIVATE-TOKEN says", rec.Code, http.StatusTooManyRequests)
	}
}

// TestMCPServerGate_Middleware_HandsTheHandlerWhatItResolved covers what the
// gate puts on the request it lets through, read where the handler reads it:
// the server the SDK callback returns, the credential the binding middleware
// installs, the identity handlers log under with the instance it belongs to,
// and the mark that makes the request wait for the catalog.
//
// It runs in oauth mode with a PRIVATE-TOKEN beside the bearer, both valid and
// naming different users, so every one of those answers has to come from the
// bearer: the credential the request executes as.
func TestMCPServerGate_Middleware_HandsTheHandlerWhatItResolved(t *testing.T) {
	mux := http.NewServeMux()
	users := map[string]string{
		"gloas-user-1": `{"id":1,"username":"user-1"}`,
		"gloas-user-2": `{"id":2,"username":"user-2"}`,
	}
	mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, r *http.Request) {
		body, known := users[r.Header.Get("PRIVATE-TOKEN")]
		if !known {
			http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	gate := newGateAgainst(t, okFactory, srv.URL)
	gate.oauthMode, gate.bearerOnly = true, true
	gate.challenge = oauthChallenge("api", testMetadataURL)
	entry := gateTestEntry(t, gate.pool, "gloas-user-2", srv.URL)
	state := &credentialState{owner: entry.Owner()}
	gate.credentials = &credentialStates{}
	gate.credentials.add(state)

	var reached bool
	handler := gate.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		if got := serverFromRequestContext(r); got != entry.Server() {
			t.Errorf("server = %p, want the bearer's entry's %p", got, entry.Server())
		}
		if got := credentialFromRequestContext(r.Context()); got != state {
			t.Errorf("credential = %v, want the bearer's entry's state", got)
		}
		want := toolutil.UserIdentity{UserID: "2", Username: "user-2", Instance: srv.URL}
		if got := toolutil.IdentityFromContext(r.Context()); got != want {
			t.Errorf("identity = %+v, want %+v", got, want)
		}
		if !readinessEnforced(r.Context()) {
			t.Error("the request was not marked to wait for the catalog")
		}
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader("{}"))
	req.Header.Set("PRIVATE-TOKEN", "gloas-user-1")
	req.Header.Set("Authorization", "Bearer gloas-user-2")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if !reached {
		t.Fatalf("the request was refused with %d: %s", rec.Code, rec.Body.String())
	}
}

// gateSpend is one request a test sends to put a budget in the state under
// test: the forwarded client address, and the credential it carries, if any.
type gateSpend struct{ client, token string }

// TestMCPServerGate_ABlockedRequest_IsCountedUnderTheBudgetThatRefusedIt holds
// the gate to the telemetry an operator reads: each refusal is counted once,
// under the budget that made it, and under no other.
//
// Every request arrives through one trusted proxy, so the client a failure is
// charged to and the source the fleet budget is charged to are different
// addresses, and a count filed under the wrong one of them is visible.
func TestMCPServerGate_ABlockedRequest_IsCountedUnderTheBudgetThatRefusedIt(t *testing.T) {
	const proxy = "203.0.113.7"

	cases := []struct {
		name    string
		arm     func(*mcpServerGate)
		spend   []gateSpend
		refused string
		want    mcpotel.AuthBlockCounts
	}{
		{
			name: "the failure lockout",
			arm: func(g *mcpServerGate) {
				g.limiter = serverpool.NewAuthRateLimiter(1, authFailureWindow)
			},
			spend:   []gateSpend{{"198.51.100.1", ""}},
			refused: "198.51.100.1",
			want:    mcpotel.AuthBlockCounts{FailureLockout: 1},
		},
		{
			name: "the transport source",
			arm: func(g *mcpServerGate) {
				g.limiter = nil
				g.sourceBudget = newTransportBudget(serverpool.NewAuthRateLimiter(1, authFailureWindow), authFailureWindow)
			},
			spend:   []gateSpend{{"198.51.100.1", ""}},
			refused: "198.51.100.2",
			want:    mcpotel.AuthBlockCounts{TransportSource: 1},
		},
		{
			name: "the distinct-token budget",
			arm: func(g *mcpServerGate) {
				g.limiter = nil
				g.spray = serverpool.NewDistinctTokenBudget(2, time.Minute, time.Minute)
			},
			spend:   []gateSpend{{"198.51.100.1", "glpat-refused-a"}, {"198.51.100.1", "glpat-refused-b"}},
			refused: "198.51.100.1",
			want:    mcpotel.AuthBlockCounts{DistinctTokens: 1},
		},
		{
			name: "the network aggregate",
			arm: func(g *mcpServerGate) {
				g.limiter = nil
				g.network = serverpool.NewDistinctTokenBudget(2, time.Minute, time.Minute)
			},
			spend:   []gateSpend{{"2001:db8:1:1::1", "glpat-refused-a"}, {"2001:db8:1:2::1", "glpat-refused-b"}},
			refused: "2001:db8:1:3::1",
			want:    mcpotel.AuthBlockCounts{NetworkAggregate: 1},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gate := newGateAgainst(t, okFactory, gateStubGitLab(t, true))
			gate.trustedProxyHeader = "X-Forwarded-For"
			gate.trustedProxies = trustedProxiesOf([]string{proxy})
			gate.blocks = &authBlockCounters{}
			tc.arm(gate)
			handler := gate.middleware(http.NotFoundHandler())

			post := func(client, token string) int {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader("{}"))
				req.RemoteAddr = proxy + ":44444"
				req.Header.Set("X-Forwarded-For", client)
				if token != "" {
					req.Header.Set("PRIVATE-TOKEN", token)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				return rec.Code
			}

			for _, s := range tc.spend {
				if got := post(s.client, s.token); got != http.StatusUnauthorized {
					t.Fatalf("spending the budget from %s got %d, want %d", s.client, got, http.StatusUnauthorized)
				}
			}
			if got := gate.blocks.counts(); got != (mcpotel.AuthBlockCounts{}) {
				t.Fatalf("counts before any refusal = %+v, want none: a failure is not a block", got)
			}
			if got := post(tc.refused, ""); got != http.StatusTooManyRequests {
				t.Fatalf("the request from %s got %d, want %d", tc.refused, got, http.StatusTooManyRequests)
			}
			if got := gate.blocks.counts(); got != tc.want {
				t.Errorf("counts = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// gatePermissionGitLab is a stub instance that answers the credential probe,
// GET /api/v4/user, with GitLab's refusal of a fine-grained permission
// carrying sentence, counting the probes it is asked.
func gatePermissionGitLab(t *testing.T, sentence string, probes *atomic.Int64) string {
	t.Helper()
	body, err := json.Marshal(map[string]string{"error": "insufficient_granular_scope", "error_description": sentence})
	if err != nil {
		t.Fatalf("marshal the refusal: %v", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		probes.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write(body)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

// TestMCPServerGate_FineGrainedTokenWithoutUserRead_IsForbiddenUncharged
// covers the legacy door for a fine-grained token GitLab accepted and refused
// the permission to read its own user. It is answered 403 with no challenge
// and GitLab's sentence in the body, never charged however often it comes back
// (a request carrying no credential afterwards still gets the plain 401 rather
// than the 429 an exhausted budget would give), and remembered, so the
// instance is probed once for every one of those requests. Without a
// rejected-token structure it is answered the same and probed each time.
func TestMCPServerGate_FineGrainedTokenWithoutUserRead_IsForbiddenUncharged(t *testing.T) {
	const requests = authFailureLimit * 2
	tests := []struct {
		name       string
		remember   bool
		wantProbes int64
	}{
		{name: "remembered", remember: true, wantProbes: 1},
		{name: "not remembered", wantProbes: requests},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var probes atomic.Int64
			gate := newGateAgainst(t, okFactory, gatePermissionGitLab(t, userReadSentence, &probes))
			if tt.remember {
				gate.rejected = oauth.NewRejectedTokens(8, time.Minute)
			}
			handler := gate.middleware(http.NotFoundHandler())

			for i := range requests {
				assertLegacyPermissionRefusal(t, i, handler)
			}
			if got := probes.Load(); got != tt.wantProbes {
				t.Errorf("GET /api/v4/user was asked %d times for %d requests, want %d", got, requests, tt.wantProbes)
			}
			if gate.pool.Size() != 0 {
				t.Errorf("pool size = %d, want 0: a credential the probe was not answered for is not served", gate.pool.Size())
			}

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}")))
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("status = %d, want %d: the permission refusals must not have spent the failure budget", rec.Code, http.StatusUnauthorized)
			}
		})
	}
}

// TestMCPServerGate_BehindTheGuard_AnswersInTheGuardsWords covers the gate in
// oauth mode, which refuses a genuine credential only where the verifier in
// front could not judge it: a token below the minimum the verifier admitted
// on its own api assumption, a personal access token no introspection
// describes, and one refused User: Read where the pool's probe and the
// verifier's disagree. The first answer, from the pool, and the later one,
// from memory, are both the bearer guard's refusal with its insufficient_scope
// challenge (RFC 6750 section 3.1), the answer the guard itself gives every
// later request with that credential; before, the first one was the legacy
// gate's, challenge-free and, below the minimum, worded otherwise.
func TestMCPServerGate_BehindTheGuard_AnswersInTheGuardsWords(t *testing.T) {
	guard := newTestGuard(nil)
	tests := []struct {
		name     string
		instance func(t *testing.T, probes *atomic.Int64) string
		want     *gateFailure
	}{
		{
			name: "below the minimum",
			instance: func(t *testing.T, probes *atomic.Int64) string {
				t.Helper()
				return gateBelowMinimumGitLab(t, false, probes)
			},
			want: guard.insufficientScopeFailure(),
		},
		{
			name: "refused User: Read",
			instance: func(t *testing.T, probes *atomic.Int64) string {
				t.Helper()
				return gatePermissionGitLab(t, userReadSentence, probes)
			},
			want: guard.permissionMissingFailure(oauth.QuotedDescription(userReadSentence)),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var probes atomic.Int64
			gate := newGateAgainst(t, okFactory, tt.instance(t, &probes))
			gate.challenge = oauthChallenge(oauth.ScopeAPI, testMetadataURL)
			gate.oauthMode, gate.bearerOnly = true, true
			gate.rejected = oauth.NewRejectedTokens(8, time.Minute)
			gate.guard = guard

			for _, when := range []string{"found by the pool", "answered from memory"} {
				t.Run(when, func(t *testing.T) {
					assertGuardsAnswer(t, gate, tt.want)
				})
			}
			if got := probes.Load(); got != 1 {
				t.Errorf("GET /api/v4/user was asked %d times, want once: the second answer comes from memory", got)
			}
		})
	}
}

// assertGuardsAnswer resolves one bearer request through gate and holds the
// refusal to want, the guard's own: status, code, words and challenge.
func assertGuardsAnswer(t *testing.T, gate *mcpServerGate, want *gateFailure) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
	req.Header.Set("Authorization", "Bearer glpat-narrow")
	_, failure := gate.resolve(req)
	if failure == nil || failure.status != want.status || failure.code != want.code || failure.message != want.message {
		t.Fatalf("resolve failure = %+v, want the guard's %+v", failure, want)
	}
	if got := failure.header.Get(headerWWWAuthenticate); got != want.header.Get(headerWWWAuthenticate) || !strings.Contains(got, `error="insufficient_scope"`) {
		t.Errorf("WWW-Authenticate = %q, want the guard's insufficient_scope challenge %q", got, want.header.Get(headerWWWAuthenticate))
	}
}

// gateBelowMinimumGitLab is an instance that knows the token and finds it
// below the read_api minimum, in one of the two ways GitLab says so: the
// credential probe refused for want of a scope (refuseProbe), or accepted with
// the token's own description naming read_user alone. Every probe is counted.
func gateBelowMinimumGitLab(t *testing.T, refuseProbe bool, probes *atomic.Int64) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		probes.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if refuseProbe {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token.","scope":"api read_api read_user"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":42,"username":"reader"}`))
	})
	mux.HandleFunc("GET /api/v4/personal_access_tokens/self", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":1,"scopes":["read_user"],"active":true}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

// assertBelowMinimumAnswers sends handler requests POSTs carrying the token
// below the minimum and holds each answer to the legacy door's refusal of it:
// 403 with no challenge, -40300 and the door's fixed words.
func assertBelowMinimumAnswers(t *testing.T, handler http.Handler, requests int) {
	t.Helper()
	for i := range requests {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}"))
		req.Header.Set("PRIVATE-TOKEN", "glpat-narrow")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden || rec.Header().Get("WWW-Authenticate") != "" {
			t.Fatalf("request %d: status %d with challenge %q, want 403 with none", i, rec.Code, rec.Header().Get("WWW-Authenticate"))
		}
		if decoded := decodeJSONRPCError(t, rec.Body.String()); decoded.Error.Code != errCodeForbidden || decoded.Error.Message != belowMinimumMessage {
			t.Errorf("request %d: error = %d %q\nwant %d %q", i, decoded.Error.Code, decoded.Error.Message, errCodeForbidden, belowMinimumMessage)
		}
	}
}

// TestMCPServerGate_TokenBelowTheMinimum_IsForbiddenUnchargedAndRemembered
// covers the legacy door for a token GitLab accepted that carries neither
// read_api nor api (issue 952), whichever way GitLab says so. It is answered
// 403 with no challenge, in the door's fixed words, never charged however
// often it comes back (a request carrying no credential afterwards still gets
// the plain 401 rather than the 429 an exhausted budget would give), builds no
// entry, and is remembered, so the instance is probed once for every one of
// those requests. Before, the token GET /api/v4/user refused was answered 401
// and charged, and the read_user one was admitted and failed on every call. A
// gate with no rejected-token cache answers the same and stays uncharged, and
// asks the instance on every request, since nothing remembers the verdict.
func TestMCPServerGate_TokenBelowTheMinimum_IsForbiddenUnchargedAndRemembered(t *testing.T) {
	const requests = authFailureLimit * 2
	for _, tt := range []struct {
		name        string
		refuseProbe bool
		noCache     bool
	}{
		{name: "refused by the probe for want of a scope", refuseProbe: true},
		{name: "described as carrying read_user"},
		{name: "refused by the probe, with no rejected-token cache", refuseProbe: true, noCache: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var probes atomic.Int64
			gate := newGateAgainst(t, okFactory, gateBelowMinimumGitLab(t, tt.refuseProbe, &probes))
			wantProbes := int64(requests)
			if !tt.noCache {
				gate.rejected = oauth.NewRejectedTokens(8, time.Minute)
				wantProbes = 1
			}
			handler := gate.middleware(http.NotFoundHandler())

			assertBelowMinimumAnswers(t, handler, requests)
			if got := probes.Load(); got != wantProbes {
				t.Errorf("GET /api/v4/user was asked %d times for %d requests, want %d", got, requests, wantProbes)
			}
			if gate.pool.Size() != 0 {
				t.Errorf("pool size = %d, want 0: a token below the minimum is not served", gate.pool.Size())
			}

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}")))
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("status = %d, want %d: the refusals must not have spent the failure budget", rec.Code, http.StatusUnauthorized)
			}
		})
	}
}

// assertLegacyPermissionRefusal sends request i, carrying the fine-grained
// token, through handler and holds its answer to the legacy door's permission
// refusal: 403, no challenge, and the fixed words followed by GitLab's
// sentence.
func assertLegacyPermissionRefusal(t *testing.T, i int, handler http.Handler) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}"))
	req.Header.Set("PRIVATE-TOKEN", "glpat-fine-grained")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("request %d: status = %d, want %d", i, rec.Code, http.StatusForbidden)
	}
	if challenge := rec.Header().Get("WWW-Authenticate"); challenge != "" {
		t.Errorf("request %d: WWW-Authenticate = %q, want none on the legacy door's 403", i, challenge)
	}
	decoded := decodeJSONRPCError(t, rec.Body.String())
	if want := doorPermissionPrefix + doorPermissionAdvice + " GitLab said: " + userReadSentence; decoded.Error.Code != errCodeForbidden || decoded.Error.Message != want {
		t.Errorf("request %d: error = %d %q\nwant %d %q", i, decoded.Error.Code, decoded.Error.Message, errCodeForbidden, want)
	}
}

// TestMCPServerGate_PermissionMissing_QuotesAHostileSentenceOnlyFilteredAndCut
// is the legacy door's half of the bearer guard's test of the same name. The
// instance's sentence, which under --allow-any-gitlab-url is the caller's own,
// carries quotes, a backslash, control characters and another script: the
// first answer, the one GitLab was asked for, quotes it only as printable
// ASCII within 512 bytes with its printable text kept, and so does the answer
// served from memory. A gate without a rejected-token structure answers the
// same, asking GitLab each time.
func TestMCPServerGate_PermissionMissing_QuotesAHostileSentenceOnlyFilteredAndCut(t *testing.T) {
	// As long as the probe allows: GitLab's whole error document around it
	// has to fit the 4 KiB the credential probe reads, or the probe reads a
	// truncated document and proves only a refusal.
	hostile := `Access denied: "quoted" \ back` + "\r\n\x00é" + strings.Repeat("x", 3900)
	for name, remember := range map[string]bool{"remembered": true, "not remembered": false} {
		t.Run(name, func(t *testing.T) {
			var probes atomic.Int64
			gate := newGateAgainst(t, okFactory, gatePermissionGitLab(t, hostile, &probes))
			if remember {
				gate.rejected = oauth.NewRejectedTokens(8, time.Minute)
			}
			handler := gate.middleware(http.NotFoundHandler())

			for i := range 2 {
				assertLegacyHostileQuotation(t, i, handler)
				wantProbes := int64(i + 1)
				if remember {
					wantProbes = 1
				}
				if got := probes.Load(); got != wantProbes {
					t.Errorf("request %d: GET /api/v4/user was asked %d times, want %d", i, got, wantProbes)
				}
			}
		})
	}
}

// assertLegacyHostileQuotation sends request i, carrying the token a hostile
// instance refused, through handler and holds the legacy door's answer to
// quoting that instance's sentence only filtered and cut: 403, the fixed words,
// and then printable ASCII within 512 bytes that keeps the sentence's
// printable start.
func assertLegacyHostileQuotation(t *testing.T, i int, handler http.Handler) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}"))
	req.Header.Set("PRIVATE-TOKEN", "glpat-hostile")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("request %d: status = %d, want %d: %s", i, rec.Code, http.StatusForbidden, rec.Body.String())
	}
	message := decodeJSONRPCError(t, rec.Body.String()).Error.Message
	quoted, found := strings.CutPrefix(message, doorPermissionPrefix+doorPermissionAdvice+" GitLab said: ")
	if !found {
		t.Fatalf("request %d: message = %q, want the prefix, the advice and GitLab's sentence", i, message)
	}
	if len(quoted) > 512 || strings.ContainsFunc(quoted, func(r rune) bool { return r < ' ' || r > '~' }) {
		t.Errorf("request %d: quoted sentence is %d bytes and carries %q, want printable ASCII within 512 bytes", i, len(quoted), quoted)
	}
	if !strings.HasPrefix(quoted, `Access denied: "quoted" \ back x`) {
		t.Errorf("request %d: quoted sentence = %q, want its printable text kept", i, quoted)
	}
}

// TestMCPServerGate_KnownRefusalOfAnotherKind_IsNotTheDoorPermissionRefusal
// covers the gate reading a rejected-token structure that knows the presented
// credential under another kind. That is the structure's ordinary state in
// oauth mode, where the bearer guard shares it and records invalid tokens and
// tokens of an application the deployment does not admit there too. The gate
// answers only the missing permission from memory, so for either of the others
// it asks the pool, which probes GitLab and admits the credential; the
// permission row, recorded under the same key, is what shows the lookup finds
// the credential at all.
func TestMCPServerGate_KnownRefusalOfAnotherKind_IsNotTheDoorPermissionRefusal(t *testing.T) {
	tests := []struct {
		name       string
		record     func(rejected *oauth.RejectedTokens, instance string)
		wantStatus int
		wantAsked  bool
	}{
		{
			name:      "an invalid token",
			record:    func(rejected *oauth.RejectedTokens, instance string) { rejected.Record(instance, gateTestToken) },
			wantAsked: true,
		},
		{
			name: "a token of an application the deployment does not admit",
			record: func(rejected *oauth.RejectedTokens, instance string) {
				rejected.RecordKind(instance, gateTestToken, oauth.RejectionUnaccepted)
			},
			wantAsked: true,
		},
		{
			name: "the missing permission",
			record: func(rejected *oauth.RejectedTokens, instance string) {
				rejected.RecordPermissionMissing(instance, gateTestToken, userReadSentence)
			},
			wantStatus: http.StatusForbidden,
		},
		{
			name: "a token below the minimum",
			record: func(rejected *oauth.RejectedTokens, instance string) {
				rejected.RecordBelowMinimum(instance, gateTestToken)
			},
			wantStatus: http.StatusForbidden,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var probes atomic.Int64
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
				probes.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":42,"username":"testuser"}`))
			})
			instance := httptest.NewServer(mux)
			t.Cleanup(instance.Close)
			gate := newGateAgainst(t, okFactory, instance.URL)
			gate.rejected = oauth.NewRejectedTokens(8, time.Minute)
			tt.record(gate.rejected, instance.URL)

			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
			req.Header.Set("PRIVATE-TOKEN", gateTestToken)
			_, failure := gate.resolve(req)
			gotStatus := 0
			if failure != nil {
				gotStatus = failure.status
			}
			if gotStatus != tt.wantStatus {
				t.Errorf("resolve failure = %+v, want status %d (0 is admission)", failure, tt.wantStatus)
			}
			if n := probes.Load(); (n > 0) != tt.wantAsked {
				t.Errorf("GET /api/v4/user was asked %d times, want asked = %v", n, tt.wantAsked)
			}
		})
	}
}

// TestDoorPermissionDetail_QuotesGitLabOnlyWhenItSaidSomething holds the tail
// of the doors' permission refusal: the advice alone when GitLab gave no
// sentence, and the advice followed by the sentence when it did.
func TestDoorPermissionDetail_QuotesGitLabOnlyWhenItSaidSomething(t *testing.T) {
	if got := doorPermissionDetail(""); got != doorPermissionAdvice {
		t.Errorf("doorPermissionDetail(\"\") = %q, want the advice alone", got)
	}
	if got, want := doorPermissionDetail("Access denied."), doorPermissionAdvice+" GitLab said: Access denied."; got != want {
		t.Errorf("doorPermissionDetail = %q, want %q", got, want)
	}
}

// TestSentencePermissions_CountsTheListAndNamesAtMostThree holds what a door's
// log line reads of GitLab's sentence: every name of the bracketed list
// counted, at most three named, each cut at 64 bytes, and nothing read from a
// sentence with no list, an unclosed one or an empty one.
func TestSentencePermissions_CountsTheListAndNamesAtMostThree(t *testing.T) {
	long := strings.Repeat("n", maxLoggedPermissionBytes+10)
	tests := []struct {
		name      string
		sentence  string
		wantCount int
		wantNames []string
	}{
		{name: "one permission", sentence: userReadSentence, wantCount: 1, wantNames: []string{"User: Read"}},
		{
			name:      "more than three",
			sentence:  "Access denied: [Project: Read, Issue: Read, Issue: Create, Merge Request: Read]",
			wantCount: 4, wantNames: []string{"Project: Read", "Issue: Read", "Issue: Create"},
		},
		{name: "a long name is cut", sentence: "[" + long + "]", wantCount: 1, wantNames: []string{long[:maxLoggedPermissionBytes]}},
		{name: "the last list is read", sentence: "a [b] then [User: Read]", wantCount: 1, wantNames: []string{"User: Read"}},
		{name: "empty entries are skipped", sentence: "[, User: Read ,]", wantCount: 1, wantNames: []string{"User: Read"}},
		{name: "no list", sentence: "Access denied: Fine-grained personal access tokens are not yet supported."},
		{name: "an unclosed list", sentence: "Access denied: [User: Read"},
		{name: "an empty list", sentence: "Access denied: []"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			count, names := sentencePermissions(tt.sentence)
			if count != tt.wantCount || !slices.Equal(names, tt.wantNames) {
				t.Errorf("sentencePermissions(%q) = %d, %q; want %d, %q", tt.sentence, count, names, tt.wantCount, tt.wantNames)
			}
		})
	}
}

// TestMCPServerGate_ARefusedToken_IsLoggedByItsHandleAndNoneOfIt covers the
// legacy gate's lines about a credential it refuses, the refusal of a
// fine-grained token's missing permission aside, which names nothing about the
// caller: GitLab's rejection, and a token carrying neither read_api nor api,
// remembered or learned from the pool.
//
// The rejection used to carry the last four characters of whatever was sent,
// often a mistyped or expired token and sometimes not a token at all, and the
// two below the minimum carried nothing, while the bearer guard's lines for
// the same verdict named the token. All three carry the keyed handle the
// bearer guard's lines and the pool's own line carry.
func TestMCPServerGate_ARefusedToken_IsLoggedByItsHandleAndNoneOfIt(t *testing.T) {
	const (
		token    = "glpat-rejected-token-" + loggedTokenTail
		instance = "https://gitlab.example.com"
		address  = "192.0.2.10"
	)
	tests := []struct {
		name       string
		refuse     func(ctx context.Context, gate *mcpServerGate) *gateFailure
		wantStatus int
		msg        string
	}{
		{
			name: "gitlab rejected the token",
			refuse: func(ctx context.Context, gate *mcpServerGate) *gateFailure {
				return gate.classify(ctx, serverpool.ErrInvalidCredential, address, address, instance, token)
			},
			wantStatus: http.StatusUnauthorized,
			msg:        "request rejected: gitlab rejected the supplied token",
		},
		{
			name: "the pool learned the token is below the minimum",
			refuse: func(ctx context.Context, gate *mcpServerGate) *gateFailure {
				return gate.classify(ctx, serverpool.ErrCredentialBelowMinimum, address, address, instance, token)
			},
			wantStatus: http.StatusForbidden,
			msg:        "request rejected at the gate: gitlab accepted the token, which carries neither read_api nor api",
		},
		{
			name: "the token is remembered as below the minimum",
			refuse: func(ctx context.Context, gate *mcpServerGate) *gateFailure {
				gate.rejected.RecordBelowMinimum(instance, token)
				req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp", http.NoBody)
				req.Header.Set("PRIVATE-TOKEN", token)
				_, failure := gate.resolve(req)
				return failure
			},
			wantStatus: http.StatusForbidden,
			msg:        "request rejected at the gate: token already known to carry neither read_api nor api",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logged := captureJSONLog(t)
			gate := newGateAgainst(t, okFactory, instance)
			gate.rejected = oauth.NewRejectedTokens(8, time.Minute)

			failure := tt.refuse(t.Context(), gate)

			if failure == nil || failure.status != tt.wantStatus {
				t.Fatalf("failure = %+v, want status %d", failure, tt.wantStatus)
			}
			assertNamesTheTokenByItsHandle(t, logged, tt.msg, token)
		})
	}
}

// shortenHTTPDeadlines sets the listener's read and write deadlines for one
// test and restores them when it ends. A test calling it must not be parallel:
// every HTTP server the package starts reads both.
func shortenHTTPDeadlines(t *testing.T, read, write time.Duration) {
	t.Helper()
	restoreRead, restoreWrite := baseHTTPReadTimeout, baseHTTPWriteTimeout
	baseHTTPReadTimeout, baseHTTPWriteTimeout = read, write
	t.Cleanup(func() { baseHTTPReadTimeout, baseHTTPWriteTimeout = restoreRead, restoreWrite })
}

// newSlowUserGitLab is [newMockGitLabServerWithUser] answering every
// GET /api/v4/user after delay. An entry build asks it twice, the credential
// probe and the user behind the credential, and an oauth verification once
// more before the gate, so the build outlasts any deadline shorter than delay
// while each request stays inside its own clock. lastUserAnswer reports when
// the latest of those requests was answered, the zero time before the first.
func newSlowUserGitLab(t *testing.T, delay time.Duration) (srv *httptest.Server, lastUserAnswer func() time.Time) {
	t.Helper()
	inner := newMockGitLabServerWithUser(t)
	target, err := url.Parse(inner.URL)
	if err != nil {
		t.Fatalf("parsing the stub's URL: %v", err)
	}
	forward := httputil.NewSingleHostReverseProxy(target)
	var (
		mu       sync.Mutex
		answered time.Time
	)
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/user" {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
			mu.Lock()
			answered = time.Now()
			mu.Unlock()
		}
		forward.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return answered
	}
}

// deadlineTransport is how a deadline test reaches the server: over plain
// HTTP/1.1, or over TLS the server terminates itself (--tls-cert), where the
// client and the server negotiate HTTP/2. The two hold a deadline in different
// places: HTTP/1.1 on the connection, which can be set again after it has
// passed, and HTTP/2 on each stream, where a deadline that has fired has
// already ended the stream's body or reset the stream.
type deadlineTransport struct {
	name  string
	start func(t *testing.T, cfg *config.Config) (baseURL string, client *http.Client, shutdown func())
}

// deadlineTransports are the two ways a client reaches an HTTP deployment.
func deadlineTransports() []deadlineTransport {
	return []deadlineTransport{
		{name: "http1", start: func(t *testing.T, cfg *config.Config) (string, *http.Client, func()) {
			t.Helper()
			addr, shutdown := startStatelessServeHTTP(t, cfg)
			return "http://" + addr, testHTTPClient, shutdown
		}},
		{name: "tls-h2", start: startServeHTTPSWithHTTP2},
	}
}

// startServeHTTPSWithHTTP2 serves cfg over TLS with a fresh self-signed pair,
// as --tls-cert and --tls-key do, and returns its base URL with a client that
// trusts the pair and negotiates HTTP/2. It fails the test when the server
// answers its health check in anything else, so a case run through it is an
// HTTP/2 case.
func startServeHTTPSWithHTTP2(t *testing.T, cfg *config.Config) (baseURL string, client *http.Client, shutdown func()) {
	t.Helper()
	certPath, keyPath, cert := selfSignedTLSPair(t)
	cfg.TLSCertFile, cfg.TLSKeyFile = certPath, keyPath

	ctx, cancel := context.WithCancel(context.Background())
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		cancel()
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()
	errCh := serveHTTPInBackground(t, ctx, cfg, listener)

	roots := x509.NewCertPool()
	roots.AddCert(cert)
	client = &http.Client{
		Timeout: testCatalogBuildTimeout,
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
			ForceAttemptHTTP2: true,
		},
	}
	baseURL = "https://" + addr
	stop := func() {
		client.CloseIdleConnections()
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

	deadline := time.Now().Add(testHTTPLivenessTimeout)
	for {
		select {
		case serveErr := <-errCh:
			cancel()
			t.Fatalf("serveHTTPOn exited before answering: %v", serveErr)
		default:
		}
		req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+"/health", nil)
		if reqErr != nil {
			stop()
			t.Fatalf("build request: %v", reqErr)
		}
		resp, doErr := client.Do(req)
		if doErr == nil {
			readAndCloseBody(t, resp)
			if resp.ProtoMajor != 2 {
				stop()
				t.Fatalf("/health over TLS answered in %s; want HTTP/2", resp.Proto)
			}
			return baseURL, client, stop
		}
		if time.Now().After(deadline) {
			stop()
			t.Fatalf("the TLS listener never answered: %v", doErr)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// deadlineMode is one authentication mode a deadline test runs in: the
// configuration it serves and the header its credential travels in.
type deadlineMode struct {
	name   string
	cfg    *config.Config
	path   string
	header string
	value  string
}

// deadlineModes are the legacy and oauth deployments of gitlabURL, stateless
// so a single POST is a whole exchange, answering JSON when jsonResponse is
// set.
func deadlineModes(gitlabURL string, jsonResponse bool) []deadlineMode {
	legacy := statelessTestConfig(gitlabURL, jsonResponse)
	oauthCfg := statelessTestConfig(gitlabURL, jsonResponse)
	oauthCfg.AuthMode = config.AuthModeOAuth
	oauthCfg.PublicURL = "https://mcp.example.com"
	oauthCfg.OAuthCacheTTL = config.DefaultOAuthCacheTTL
	oauthCfg.Tier, oauthCfg.TierExplicit, oauthCfg.IgnoreScopes = edition.Free, true, true
	return []deadlineMode{
		{name: "legacy", cfg: legacy, path: "/", header: "PRIVATE-TOKEN", value: testToken},
		{name: "oauth", cfg: oauthCfg, path: "/mcp", header: "Authorization", value: "Bearer " + testToken},
	}
}

// postInMode sends body through client to baseURL in mode and returns the
// status, the content type and the body of the answer, or the error the
// exchange ended in. A positive tailAfter holds back the second half of body
// until that long after the request was sent.
func postInMode(t *testing.T, baseURL string, client *http.Client, mode deadlineMode, body string, tailAfter time.Duration) (status int, contentType, answer string, err error) {
	t.Helper()
	var reader io.Reader = strings.NewReader(body)
	if tailAfter > 0 {
		reader = lateTailBody(t, body[:len(body)/2], body[len(body)/2:], tailAfter)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+mode.path, reader)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.ContentLength = int64(len(body))
	req.Header.Set(hdrContentType, mimeJSON)
	req.Header.Set("Accept", mimeJSONSSE)
	req.Header.Set(mode.header, mode.value)
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", "", err
	}
	raw, err := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	return resp.StatusCode, resp.Header.Get(hdrContentType), string(raw), errors.Join(err, closeErr)
}

// lateTailBody is a request body that yields head at once and tail only once
// after has passed, or ends with the test's error when the test ends first.
// A body whose tail arrives late is what a read deadline is about on both
// transports: HTTP/2 buffers what the client sent before the handler reads it,
// so a body sent whole reads whole there whatever the deadline did.
func lateTailBody(t *testing.T, head, tail string, after time.Duration) io.Reader {
	t.Helper()
	reader, writer := io.Pipe()
	go func() {
		if _, err := io.WriteString(writer, head); err != nil {
			writer.CloseWithError(err)
			return
		}
		select {
		case <-time.After(after):
		case <-t.Context().Done():
			writer.CloseWithError(t.Context().Err())
			return
		}
		_, err := io.WriteString(writer, tail)
		writer.CloseWithError(err)
	}()
	return reader
}

// paddedPing is a ping carrying padding bytes in its _meta, which the server
// reads and ignores, so its body can be larger than the one read that takes
// in the request's headers.
//
// A ping because the readiness gate lets it through before the entry's
// catalog is registered: the first registration in a process takes tens of
// seconds under the race detector, and a call that waited for it would make
// what these tests time depend on which test ran first.
func paddedPing(padding int) string {
	return `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"_meta":{"padding":"` +
		strings.Repeat("a", padding) + `"}}}`
}

// pingAnswered reports whether answer, a bare JSON-RPC message or one SSE
// frame, is the result of the ping paddedPing sends.
func pingAnswered(answer string) bool {
	payload := answer
	for line := range strings.SplitSeq(answer, "\n") {
		if data, isData := strings.CutPrefix(line, "data: "); isData {
			payload = data
		}
	}
	var message struct {
		ID     json.RawMessage  `json:"id"`
		Result *json.RawMessage `json:"result"`
	}
	return json.Unmarshal([]byte(payload), &message) == nil && string(message.ID) == "1" && message.Result != nil
}

// TestMCPServerGate_EntryBuildOutlastsTheReadDeadline_StillReadsTheBody holds
// the read half of issue 1821: the listener's read deadline is counted from
// when the request starts being read, and the gate builds a new credential's
// pool entry before the SDK reads the body, so a first POST whose body was
// still arriving when the deadline passed used to fail its body read when the
// build took longer than the deadline. The deadlines are held while the
// server waits on GitLab, so the body is read whole, in legacy mode, where
// the build is the whole wait, and in oauth mode, where the token's
// verification comes before it, over HTTP/1.1 and over HTTP/2.
//
// Not parallel: it shortens the listener's deadlines.
func TestMCPServerGate_EntryBuildOutlastsTheReadDeadline_StillReadsTheBody(t *testing.T) {
	const readDeadline = 300 * time.Millisecond
	shortenHTTPDeadlines(t, readDeadline, baseHTTPWriteTimeout)
	gitlab, lastUserAnswer := newSlowUserGitLab(t, 2*readDeadline)
	body := paddedPing(64 << 10)

	for _, transport := range deadlineTransports() {
		for _, mode := range deadlineModes(gitlab.URL, false) {
			t.Run(transport.name+"/"+mode.name, func(t *testing.T) {
				baseURL, client, shutdown := transport.start(t, mode.cfg)
				defer shutdown()

				started := time.Now()
				status, _, answer, err := postInMode(t, baseURL, client, mode, body, readDeadline+readDeadline/3)
				if err != nil {
					t.Fatalf("POST: %v", err)
				}
				if built := lastUserAnswer().Sub(started); built < readDeadline {
					t.Fatalf("GitLab answered the build's last request %s after the POST, inside the %s read deadline: the build did not outlast it, so the test proves nothing", built, readDeadline)
				}
				if status != http.StatusOK || !pingAnswered(answer) {
					t.Errorf("status %d, body %.300s; want 200 with the ping's result, the body read after the build", status, answer)
				}
			})
		}
	}
}

// TestMCPServerGate_JSONResponsePastTheWriteDeadline_ArrivesWhole holds the
// write half of issue 1821: under --json-response nothing clears the write
// deadline, which is counted from when the request's headers were read, so a
// first response whose entry build took longer than the deadline was cut by
// the server itself. The deadlines are held while the server waits on GitLab,
// so the response is delivered whole, over HTTP/1.1 and over HTTP/2, where a
// stream's write deadline that fires resets the stream.
//
// Not parallel: it shortens the listener's deadlines.
func TestMCPServerGate_JSONResponsePastTheWriteDeadline_ArrivesWhole(t *testing.T) {
	const writeDeadline = time.Second
	shortenHTTPDeadlines(t, baseHTTPReadTimeout, writeDeadline)
	gitlab, lastUserAnswer := newSlowUserGitLab(t, writeDeadline)

	for _, transport := range deadlineTransports() {
		for _, mode := range deadlineModes(gitlab.URL, true) {
			t.Run(transport.name+"/"+mode.name, func(t *testing.T) {
				baseURL, client, shutdown := transport.start(t, mode.cfg)
				defer shutdown()

				started := time.Now()
				status, contentType, answer, err := postInMode(t, baseURL, client, mode, paddedPing(0), 0)
				if err != nil {
					t.Fatalf("POST: %v; want the JSON answer delivered whole", err)
				}
				if built := lastUserAnswer().Sub(started); built < writeDeadline {
					t.Fatalf("GitLab answered the build's last request %s after the POST, inside the %s write deadline: the build did not outlast it, so the test proves nothing", built, writeDeadline)
				}
				if status != http.StatusOK || !strings.HasPrefix(contentType, mimeJSON) {
					t.Fatalf("status %d, content type %q; want 200 application/json", status, contentType)
				}
				if !pingAnswered(answer) {
					t.Errorf("body %.300s is not the ping's result; want the whole JSON answer", answer)
				}
			})
		}
	}
}

// TestHoldRequestDeadlines_BodyThatNeverEnds_IsEndedByTheReadDeadline holds
// that the deadlines are off only while the server works on its own: the
// first read of the request's body or the first write of its response starts
// both again, whichever comes first, so a body that never ends is still ended
// by the read deadline, over HTTP/1.1 and over HTTP/2. A refused request
// writes its status before it reads the body for its JSON-RPC id; an admitted
// one has the SDK read the body before anything is written.
//
// Not parallel: it shortens the listener's deadlines.
func TestHoldRequestDeadlines_BodyThatNeverEnds_IsEndedByTheReadDeadline(t *testing.T) {
	const readDeadline = 300 * time.Millisecond
	shortenHTTPDeadlines(t, readDeadline, baseHTTPWriteTimeout)
	gitlab := newMockGitLabServerWithUser(t)

	cases := []struct {
		name       string
		credential string
		wantStatus int
	}{
		{name: "refused writes first", wantStatus: http.StatusUnauthorized},
		{name: "admitted reads first", credential: testToken, wantStatus: http.StatusBadRequest},
	}
	for _, transport := range deadlineTransports() {
		for _, tc := range cases {
			t.Run(transport.name+"/"+tc.name, func(t *testing.T) {
				cfg := statelessTestConfig(gitlab.URL, false)
				baseURL, client, shutdown := transport.start(t, cfg)
				defer shutdown()

				// The tail never comes, so only a read deadline started again
				// ends the read. The body ends with the request's context, so
				// a server that never ends the read fails the test at limit
				// rather than holding the client's write of the body forever.
				const limit = 20 * readDeadline
				ctx, cancel := context.WithTimeout(t.Context(), limit)
				defer cancel()
				reader, writer := io.Pipe()
				go func() {
					if _, err := io.WriteString(writer, `{"jsonrpc":"2.0","id":7,"method":"ping","params":{"_meta":{"padding":"`); err != nil {
						return
					}
					<-ctx.Done()
					writer.CloseWithError(ctx.Err())
				}()
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/", reader)
				if err != nil {
					t.Fatalf("build request: %v", err)
				}
				req.ContentLength = 1 << 20
				req.Header.Set(hdrContentType, mimeJSON)
				req.Header.Set("Accept", mimeJSONSSE)
				if tc.credential != "" {
					req.Header.Set("PRIVATE-TOKEN", tc.credential)
				}

				resp, err := client.Do(req)
				if err != nil {
					t.Fatalf("POST: %v; want an answer once the %s read deadline ended the body read, inside %s", err, readDeadline, limit)
				}
				answer := readAndCloseBody(t, resp)
				if resp.StatusCode != tc.wantStatus {
					t.Errorf("status %d, body %.300s; want %d", resp.StatusCode, answer, tc.wantStatus)
				}
			})
		}
	}
}

// TestHoldRequestDeadlines_StatefulGETStream_OutlivesTheReadDeadline holds
// that a request with no body to read is never given a read deadline again.
// Over HTTP/1.1, net/http reads ahead on the connection before the handler of
// such a request runs, to learn when the client goes away, and a read
// deadline set under that read ends the request's context when it fires. A
// --stateless=false deployment answers the GET that opens a session's event
// stream with a response that stays open, so a read deadline started again
// when the response is first written would end the stream one deadline after
// it opened. Over HTTP/2 a stream's read deadline only ends its body; the case
// runs there too.
//
// Not parallel: it shortens the listener's deadlines.
func TestHoldRequestDeadlines_StatefulGETStream_OutlivesTheReadDeadline(t *testing.T) {
	const readDeadline = 500 * time.Millisecond
	shortenHTTPDeadlines(t, readDeadline, baseHTTPWriteTimeout)
	gitlab := newMockGitLabServerWithUser(t)

	for _, transport := range deadlineTransports() {
		t.Run(transport.name, func(t *testing.T) {
			cfg := statelessTestConfig(gitlab.URL, false)
			cfg.Stateless = false
			baseURL, client, shutdown := transport.start(t, cfg)
			defer shutdown()
			sessionID, closeSession := openStatefulSession(t, client, baseURL)
			defer closeSession()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stream := sessionRequest(t, ctx, client, baseURL, http.MethodGet, sessionID, "")
			defer func() { _ = stream.Body.Close() }()
			if contentType := stream.Header.Get(hdrContentType); stream.StatusCode != http.StatusOK || !strings.HasPrefix(contentType, "text/event-stream") {
				t.Fatalf("GET status = %d, content type %q; want 200 text/event-stream", stream.StatusCode, contentType)
			}

			ended := make(chan error, 1)
			go func() {
				_, err := io.Copy(io.Discard, stream.Body)
				ended <- err
			}()
			const outlive = 4 * readDeadline
			select {
			case err := <-ended:
				t.Errorf("the event stream ended (%v) inside %s, with a %s read deadline; want it open until the client leaves", err, outlive, readDeadline)
			case <-time.After(outlive):
			}
		})
	}
}

// readDeadlineOnlyWriter is a response writer that can take its read deadline
// off and refuses to touch its write deadline, the one way the second half of
// [holdRequestDeadlines]'s check fails while the first half succeeds.
type readDeadlineOnlyWriter struct {
	http.ResponseWriter
	readDeadlines int
}

// SetReadDeadline counts the call and succeeds.
func (w *readDeadlineOnlyWriter) SetReadDeadline(time.Time) error {
	w.readDeadlines++
	return nil
}

// SetWriteDeadline refuses, as a writer that cannot reach a connection does.
func (w *readDeadlineOnlyWriter) SetWriteDeadline(time.Time) error {
	return http.ErrNotSupported
}

// TestHoldRequestDeadlines_WriterWithoutDeadlines_PassesTheRequestOnAsItCame
// holds that a writer whose deadlines cannot both be taken off has its request
// passed on untouched: the handler further in is given the writer and the body
// it came with, so nothing later starts a deadline on a writer that has none.
// A test recorder refuses the read deadline already; the other case takes the
// read deadline off and refuses the write deadline, so each half of the check
// is the one that fails once.
func TestHoldRequestDeadlines_WriterWithoutDeadlines_PassesTheRequestOnAsItCame(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		wrap          func(*httptest.ResponseRecorder) http.ResponseWriter
		readDeadlines int
	}{
		{
			name: "no deadlines at all",
			wrap: func(rec *httptest.ResponseRecorder) http.ResponseWriter { return rec },
		},
		{
			name: "a read deadline but no write deadline",
			wrap: func(rec *httptest.ResponseRecorder) http.ResponseWriter {
				return &readDeadlineOnlyWriter{ResponseWriter: rec}
			},
			readDeadlines: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			w := tt.wrap(rec)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
			body := req.Body
			var gotWriter http.ResponseWriter
			var gotBody io.ReadCloser
			holdRequestDeadlines(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotWriter, gotBody = w, r.Body
				w.WriteHeader(http.StatusNoContent)
			})).ServeHTTP(w, req)

			if gotWriter != w {
				t.Errorf("the handler was given %T; want the writer the request came with, %T", gotWriter, w)
			}
			if gotBody != body {
				t.Errorf("the handler was given a body of %T; want the request's own, %T", gotBody, body)
			}
			if rec.Code != http.StatusNoContent {
				t.Errorf("status = %d; want %d from the handler", rec.Code, http.StatusNoContent)
			}
			if only, ok := w.(*readDeadlineOnlyWriter); ok && only.readDeadlines != tt.readDeadlines {
				t.Errorf("read deadline set %d times; want %d, the one taking it off", only.readDeadlines, tt.readDeadlines)
			}
		})
	}
}

// writeDeadlineRecorder is a response writer that takes both deadlines and
// keeps the last write deadline it was given.
type writeDeadlineRecorder struct {
	http.ResponseWriter
	write time.Time
}

// SetReadDeadline succeeds.
func (w *writeDeadlineRecorder) SetReadDeadline(time.Time) error { return nil }

// SetWriteDeadline keeps the deadline and succeeds.
func (w *writeDeadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	w.write = deadline
	return nil
}

// TestHoldRequestDeadlines_AResponseController_ReachesTheConnection holds that
// a handler further in can set the connection's deadlines through the writer it
// is handed, which is how a response that commits to an event stream takes off
// the write deadline its own first write started: without it that stream would
// end one write deadline after it opened.
func TestHoldRequestDeadlines_AResponseController_ReachesTheConnection(t *testing.T) {
	t.Parallel()
	connection := &writeDeadlineRecorder{ResponseWriter: httptest.NewRecorder()}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp", http.NoBody)
	holdRequestDeadlines(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		if connection.write.IsZero() {
			t.Error("the response started with no write deadline, want one from its first write")
		}
		if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil {
			t.Errorf("SetWriteDeadline through the held writer = %v, want it to reach the connection", err)
		}
	})).ServeHTTP(connection, req)
	if !connection.write.IsZero() {
		t.Errorf("the connection's write deadline = %s, want none after the handler took it off", connection.write)
	}
}

// openStatefulSession initializes a session of a --stateless=false
// deployment at baseURL through client and announces it initialized. It
// returns the session's ID and a func that ends the session, to be called
// while the server still runs.
func openStatefulSession(t *testing.T, client *http.Client, baseURL string) (sessionID string, closeSession func()) {
	t.Helper()
	initResp := sessionRequest(t, t.Context(), client, baseURL, http.MethodPost, "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`)
	_ = readAndCloseBody(t, initResp)
	sessionID = initResp.Header.Get(hdrMCPSessionID)
	if initResp.StatusCode != http.StatusOK || sessionID == "" {
		t.Fatalf("initialize status = %d, session = %q, want 200 and a session ID", initResp.StatusCode, sessionID)
	}
	initialized := sessionRequest(t, t.Context(), client, baseURL, http.MethodPost, sessionID, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	_, _ = io.Copy(io.Discard, initialized.Body)
	_ = initialized.Body.Close()
	return sessionID, func() {
		ended := sessionRequest(t, context.Background(), client, baseURL, http.MethodDelete, sessionID, "")
		_, _ = io.Copy(io.Discard, ended.Body)
		_ = ended.Body.Close()
	}
}

// sessionRequest sends method to baseURL through client with the test's
// credential, in the session sessionID when it is not empty and with body as
// its JSON-RPC message when that is not empty. The caller closes the
// response's body.
func sessionRequest(t *testing.T, ctx context.Context, client *http.Client, baseURL, method, sessionID, body string) *http.Response {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL+"/", reader)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if body != "" {
		req.Header.Set(hdrContentType, mimeJSON)
	}
	req.Header.Set("Accept", mimeJSONSSE)
	req.Header.Set("PRIVATE-TOKEN", testToken)
	if sessionID != "" {
		req.Header.Set(hdrMCPSessionID, sessionID)
		req.Header.Set("MCP-Protocol-Version", "2025-11-25")
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return resp
}
