// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

// oauth_test.go pins --auth-mode=oauth over real HTTP: what a rejection tells
// the client, what it costs upstream, and what the metadata endpoint says.
//
// Every case here corresponds to a bug that shipped. OAuth mode never
// authenticated anyone until v2.7.4 because the pooled client sent the token in
// the wrong header; the challenge carried no RFC 6750 error code, so a client
// could not tell "reauthorize" from "ask for more scope"; a throttled GitLab
// was reported as an invalid token, which makes a well-behaved client discard a
// good credential; and an invalid token was relayed upstream on every retry.
//
// The last case is of a start rather than a request: the metadata document is
// answered without authentication, so a credential in the URL it publishes has
// to keep the server from serving it at all.
package httpe2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const publicURL = "https://mcp.example.com"

// oauthServer starts the binary in OAuth mode against a fake GitLab.
func oauthServer(t *testing.T, gitlabURL string, extra ...string) *server {
	t.Helper()
	flags := append([]string{
		"--auth-mode=oauth",
		"--gitlab-url=" + gitlabURL,
		"--public-url=" + publicURL,
	}, extra...)
	return startServer(t, nil, flags...)
}

// TestOAuth_MetadataAdvertisesTheScopesItAccepts verifies the RFC 9728
// document, including the scopes a client may authorize with.
//
// A client reads scopes_supported to decide what to ask GitLab for, and asks
// for every scope listed. A read-only deployment advertising "api" would make
// every user grant write access it can never use; a writing deployment
// advertising both would have a client ask for both, which GitLab refuses from
// an application that has only one of them. A read_api token is still
// admitted by a writing deployment and served the actions GitLab accepts from
// read_api; the client that wants one names read_api itself.
func TestOAuth_MetadataAdvertisesTheScopesItAccepts(t *testing.T) {
	gitlab := startFakeGitLab(t, http.StatusUnauthorized, "")

	for _, tc := range []struct {
		name  string
		flags []string
		want  []string
	}{
		{"writes possible", nil, []string{"api"}},
		{"read-only", []string{"--read-only"}, []string{"read_api"}},
		{"safe mode", []string{"--safe-mode"}, []string{"read_api"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := oauthServer(t, gitlab.url, tc.flags...)

			got := srv.do(t, request{method: http.MethodGet, path: "/.well-known/oauth-protected-resource"})
			if got.status != http.StatusOK {
				t.Fatalf("status = %d, want %d", got.status, http.StatusOK)
			}

			var meta struct {
				Resource        string   `json:"resource"`
				AuthServers     []string `json:"authorization_servers"`
				ScopesSupported []string `json:"scopes_supported"`
				ResourceName    string   `json:"resource_name"`
			}
			if err := json.Unmarshal([]byte(got.body), &meta); err != nil {
				t.Fatalf("metadata is not JSON: %v\n%s", err, got.body)
			}
			if meta.Resource != publicURL {
				t.Errorf("resource = %q, want %q", meta.Resource, publicURL)
			}
			if len(meta.AuthServers) != 1 || meta.AuthServers[0] != gitlab.url {
				t.Errorf("authorization_servers = %v, want [%q]", meta.AuthServers, gitlab.url)
			}
			if !slices.Equal(meta.ScopesSupported, tc.want) {
				t.Errorf("scopes_supported = %v, want %v", meta.ScopesSupported, tc.want)
			}
			if meta.ResourceName == "" {
				t.Error("resource_name is RECOMMENDED by RFC 9728 and lets a consent screen name this resource")
			}
		})
	}
}

// TestOAuth_MetadataAnswersItsOwnPreflight verifies that the metadata endpoint
// is fetchable cross-origin by a browser-based client.
//
// It was once mounted GET-only, which sent the preflight to the catch-all gate
// and got it 401 — locking out exactly the clients that discover a server this
// way.
func TestOAuth_MetadataAnswersItsOwnPreflight(t *testing.T) {
	gitlab := startFakeGitLab(t, http.StatusUnauthorized, "")
	srv := oauthServer(t, gitlab.url)

	got := srv.do(t, request{
		method: http.MethodOptions,
		path:   "/.well-known/oauth-protected-resource",
		headers: map[string]string{
			"Origin":                        "https://claude.ai",
			"Access-Control-Request-Method": http.MethodGet,
		},
	})

	if got.status == http.StatusUnauthorized {
		t.Fatal("the metadata preflight was answered 401; browser clients cannot discover this server")
	}
	if got.header.Get("Access-Control-Allow-Origin") == "" {
		t.Error("the metadata preflight carries no Access-Control-Allow-Origin")
	}
}

// TestOAuth_MissingCredentialChallengeHasNoErrorCode verifies RFC 6750 §3.1: a
// challenge answering a request that carried no credential must not name an
// error, because the client has not got anything wrong yet.
func TestOAuth_MissingCredentialChallengeHasNoErrorCode(t *testing.T) {
	gitlab := startFakeGitLab(t, http.StatusUnauthorized, "")
	srv := oauthServer(t, gitlab.url)

	got := srv.do(t, mcpPOST(nil))

	if got.status != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", got.status, http.StatusUnauthorized)
	}
	challenge := got.header.Get("WWW-Authenticate")
	if strings.Contains(challenge, "error=") {
		t.Errorf("challenge names an error for a request that carried no credential: %q", challenge)
	}
	if !strings.Contains(challenge, "resource_metadata=") {
		t.Errorf("challenge must point at the metadata URL so a client can discover the authorization server: %q", challenge)
	}
	// The MCP authorization specification says a server SHOULD name the
	// scope in the challenge, "following the principle of least privilege
	// and preventing clients from requesting excessive permissions". A
	// client that reads the header and stops there would otherwise guess,
	// and the guess that costs it — asking for every scope the
	// authorization server advertises — is answered by GitLab with
	// invalid_scope.
	if !strings.Contains(challenge, `scope="api"`) {
		t.Errorf("challenge %q does not name the scope a client should request", challenge)
	}
}

// TestOAuth_ChallengeIsReadableCrossOrigin verifies that a browser-based
// client can actually READ the challenge it is sent.
//
// WWW-Authenticate is an unsafelisted response header, so without naming it
// in Access-Control-Expose-Headers the browser hides it: the client gets the
// 401 but cannot see the resource_metadata URL, and automatic discovery — the
// entire point of the challenge — fails for exactly the audience CORS serves.
func TestOAuth_ChallengeIsReadableCrossOrigin(t *testing.T) {
	gitlab := startFakeGitLab(t, http.StatusUnauthorized, "")
	srv := oauthServer(t, gitlab.url, "--trusted-origins=https://claude.ai")

	got := srv.do(t, mcpPOST(map[string]string{"Origin": "https://claude.ai"}))

	if got.status != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", got.status, http.StatusUnauthorized)
	}
	exposed := got.header.Get("Access-Control-Expose-Headers")
	if !strings.Contains(exposed, "WWW-Authenticate") {
		t.Errorf("Access-Control-Expose-Headers = %q; a browser client cannot read the challenge without it", exposed)
	}
}

// TestOAuth_UnknownPathIs404NotAChallenge verifies that routing happens before
// authentication.
//
// Every unknown path used to answer 401, because the auth gate was the
// catch-all handler. That tells a scanner probing
// /.well-known/oauth-authorization-server that a protected metadata document
// lives there when it simply is not served, and leaves nothing able to
// distinguish "exists but needs a token" from "is not here".
func TestOAuth_UnknownPathIs404NotAChallenge(t *testing.T) {
	gitlab := startFakeGitLab(t, http.StatusUnauthorized, "")
	srv := oauthServer(t, gitlab.url)

	for _, path := range []string{
		"/.well-known/oauth-authorization-server",
		"/.well-known/mcp",
		"/a-path-this-server-does-not-serve",
	} {
		t.Run(path, func(t *testing.T) {
			got := srv.do(t, request{method: http.MethodPost, path: path, body: toolsListBody})

			if got.status != http.StatusNotFound {
				t.Errorf("status = %d, want %d for a path this server does not serve", got.status, http.StatusNotFound)
			}
			if challenge := got.header.Get("WWW-Authenticate"); challenge != "" {
				t.Errorf("a 404 must not carry an authentication challenge, got %q", challenge)
			}
			if got.header.Get("X-Content-Type-Options") != "nosniff" {
				t.Error("the security headers apply to a 404 like any other response")
			}
		})
	}
}

// TestOAuth_ServerCardFollowsTheAuthMode verifies that the card describes THIS
// deployment rather than the binary.
//
// It declared header-token whatever --auth-mode said, so an oauth deployment
// published a card contradicting its own 401 challenge, and a directory
// rendering the card told users to send a header the endpoint refuses.
func TestOAuth_ServerCardFollowsTheAuthMode(t *testing.T) {
	gitlab := startFakeGitLab(t, http.StatusUnauthorized, "")
	srv := oauthServer(t, gitlab.url)

	// The `authentication` block belongs to the enumerating SEP-1649
	// document, which lives at the .well-known path. /server-card answers the
	// SEP-2127 card, whose equivalent claim is the credential header on its
	// remote, and which is asserted separately below.
	got := srv.do(t, request{method: http.MethodGet, path: "/.well-known/mcp/server-card.json"})
	if got.status != http.StatusOK {
		t.Fatalf("status = %d, want %d", got.status, http.StatusOK)
	}

	var card struct {
		Authentication struct {
			Required         bool     `json:"required"`
			Schemes          []string `json:"schemes"`
			ResourceMetadata string   `json:"resourceMetadata"`
			Scopes           []string `json:"scopes"`
		} `json:"authentication"`
	}
	if err := json.Unmarshal([]byte(got.body), &card); err != nil {
		t.Fatalf("card is not JSON: %v\n%s", err, got.body)
	}
	if !slices.Equal(card.Authentication.Schemes, []string{"oauth2"}) {
		t.Errorf("schemes = %v, want [oauth2] in oauth mode", card.Authentication.Schemes)
	}
	if !card.Authentication.Required {
		t.Error("required = false, want true")
	}
	if card.Authentication.ResourceMetadata == "" {
		t.Error("the card should point at the RFC 9728 document in oauth mode")
	}
	if !slices.Contains(card.Authentication.Scopes, "api") {
		t.Errorf("scopes = %v, want it to name the scope this deployment recommends", card.Authentication.Scopes)
	}
}

// TestOAuth_DiscoveryCardCarriesNoPrimitivesAndNamesTheCredential pins the
// half of the split that a conformance checker looks at.
//
// /server-card is the location SEP-2127 reserves, and that extension omits
// primitives on purpose. Until the split this path answered the enumerating
// document, so a checker reading the reserved location found a shape that
// extension does not define, and the public deployment had to shadow the route
// with a static file to be conformant.
//
// The credential claim does not disappear with the primitives: it moves to the
// remote's header input, which is where that extension puts it.
func TestOAuth_DiscoveryCardCarriesNoPrimitivesAndNamesTheCredential(t *testing.T) {
	gitlab := startFakeGitLab(t, http.StatusUnauthorized, "")
	srv := oauthServer(t, gitlab.url)

	got := srv.do(t, request{method: http.MethodGet, path: "/server-card"})
	if got.status != http.StatusOK {
		t.Fatalf("status = %d, want %d", got.status, http.StatusOK)
	}

	var card map[string]any
	if err := json.Unmarshal([]byte(got.body), &card); err != nil {
		t.Fatalf("card is not JSON: %v\n%s", err, got.body)
	}
	for _, key := range []string{"tools", "resources", "resourceTemplates", "prompts", "capabilities"} {
		t.Run(key, func(t *testing.T) {
			if _, found := card[key]; found {
				t.Errorf("the SEP-2127 card carries %q; that extension omits primitives on purpose", key)
			}
		})
	}
	for _, key := range []string{"$schema", "name", "version", "description"} {
		t.Run(key, func(t *testing.T) {
			if _, found := card[key]; !found {
				t.Errorf("the SEP-2127 card is missing the required field %q", key)
			}
		})
	}

	// The half this test is named for, and which it did not check until a
	// review noticed. oauthServer passes --public-url, so the card must carry
	// exactly one remote pointing at it, and the credential must be stated as
	// an input on that remote: it is where a card says what the enumerating
	// document says in an authentication block. Without this the route wiring
	// could regress to publishing no remote at all and everything above would
	// still pass.
	t.Run("the remote names the credential", func(t *testing.T) {
		var carded struct {
			Remotes []struct {
				Type    string `json:"type"`
				URL     string `json:"url"`
				Headers []struct {
					Name       string `json:"name"`
					IsRequired bool   `json:"isRequired"`
					IsSecret   bool   `json:"isSecret"`
				} `json:"headers"`
			} `json:"remotes"`
		}
		if err := json.Unmarshal([]byte(got.body), &carded); err != nil {
			t.Fatalf("card is not JSON: %v\n%s", err, got.body)
		}
		if len(carded.Remotes) != 1 {
			t.Fatalf("remotes = %d, want exactly one for a deployment that names a public URL: %s", len(carded.Remotes), got.body)
		}
		remote := carded.Remotes[0]
		if remote.URL != publicURL {
			t.Errorf("remote url = %q, want the deployment's public URL %q", remote.URL, publicURL)
		}
		if remote.Type != "streamable-http" {
			t.Errorf("remote type = %q, want streamable-http", remote.Type)
		}
		if len(remote.Headers) != 1 || remote.Headers[0].Name != "Authorization" {
			t.Fatalf("headers = %+v, want Authorization in oauth mode", remote.Headers)
		}
		if !remote.Headers[0].IsRequired {
			t.Error("isRequired = false, but a connection with no credential is answered 401")
		}
		if !remote.Headers[0].IsSecret {
			t.Error("isSecret = false for a credential header")
		}
	})
}

// TestOAuth_RejectedTokenSaysInvalidToken verifies that a refused credential is
// described as such, so a client knows to reauthorize rather than to ask for
// more scope or simply retry.
func TestOAuth_RejectedTokenSaysInvalidToken(t *testing.T) {
	gitlab := startFakeGitLab(t, http.StatusUnauthorized, "")
	srv := oauthServer(t, gitlab.url)

	got := srv.do(t, mcpPOST(map[string]string{"Authorization": "Bearer gloas-rejected"}))

	if got.status != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", got.status, http.StatusUnauthorized)
	}
	challenge := got.header.Get("WWW-Authenticate")
	for _, want := range []string{`error="invalid_token"`, "error_description=", "resource_metadata="} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(challenge, want) {
				t.Errorf("challenge %q is missing %s", challenge, want)
			}
		})
	}
}

// TestOAuth_RejectedTokenIsNotRelayedUpstreamEveryTime verifies the
// amplification defense: a replayed bad token is answered from memory.
//
// Without it, unauthenticated traffic anyone can generate becomes load on
// someone else's API, and on gitlab.com rate-limit pressure charged to this
// server's address, where it lands on the legitimate users sharing it.
func TestOAuth_RejectedTokenIsNotRelayedUpstreamEveryTime(t *testing.T) {
	gitlab := startFakeGitLab(t, http.StatusUnauthorized, "")
	srv := oauthServer(t, gitlab.url)

	const attempts = 5
	for range attempts {
		got := srv.do(t, mcpPOST(map[string]string{"Authorization": "Bearer gloas-same-bad-token"}))
		if got.status != http.StatusUnauthorized {
			t.Fatalf("every attempt with a rejected token should be 401, got %d", got.status)
		}
	}

	if calls := gitlab.calls(); calls >= attempts {
		t.Errorf("%d upstream verification calls for %d attempts; the rejection cache is not absorbing replays", calls, attempts)
	}
}

// TestOAuth_FineGrainedTokenWithoutUserRead_IsForbiddenUncharged drives the
// OAuth door with fine-grained tokens GitLab accepts and refuses the
// permission to read their own user, which the verifier asks.
//
// Each is answered 403 with an insufficient_scope challenge whose description
// is the server's own constant, and GitLab's sentence in the body; never
// charged, so past the failure budget it is still a 403; and remembered, so
// GitLab is asked once for any number of requests carrying the token. A
// hostile instance's sentence, which under --allow-any-gitlab-url is the
// caller's own, reaches the challenge not at all and the body only as
// printable ASCII within 512 bytes. A deployment pinned to its OAuth
// applications answers the same token with its recipient refusal instead.
func TestOAuth_FineGrainedTokenWithoutUserRead_IsForbiddenUncharged(t *testing.T) {
	const (
		refused = "glpat-fine-grained-without-user-read"
		hostile = "glpat-fine-grained-hostile-instance"
	)
	hostileSentence := `Access denied: "hostile" \ ` + "\r\n\x01" + strings.Repeat("x", 3800)
	gitlab := startFineGrainedFakeGitLab(t, map[string]fineGrainedToken{
		refused: {userRefusal: userReadSentence},
		hostile: {userRefusal: hostileSentence},
	})
	srv := oauthServer(t, gitlab.url)

	t.Run("named, uncharged and asked once", func(t *testing.T) {
		const attempts = 15
		for i := range attempts {
			assertOAuthPermissionRefusal(t, i, srv.do(t, mcpPOST(map[string]string{"Authorization": "Bearer " + refused})))
		}
		if n := gitlab.userCalls(refused); n != 1 {
			t.Errorf("GET /api/v4/user was asked %d times for %d requests carrying one token, want once", n, attempts)
		}
	})

	t.Run("a hostile sentence is filtered and cut", func(t *testing.T) {
		got := srv.do(t, mcpPOST(map[string]string{"Authorization": "Bearer " + hostile}))
		if got.status != http.StatusForbidden {
			t.Fatalf("status = %d, want %d: %s", got.status, http.StatusForbidden, truncate(got.body))
		}
		if challenge := got.header.Get("WWW-Authenticate"); strings.Contains(challenge, "hostile") || !strings.Contains(challenge, permissionChallengeDescription) {
			t.Errorf("challenge = %q, want the server's own description and nothing of the instance's", challenge)
		}
		message := decodeJSONRPCError(t, got.body).Error.Message
		_, said, found := strings.Cut(message, "GitLab said: ")
		if !found || !strings.HasPrefix(said, `Access denied: "hostile" \ xxx`) {
			t.Fatalf("message = %q, want GitLab's sentence quoted with its printable text kept", message)
		}
		if len(said) > 512 || strings.ContainsFunc(said, func(r rune) bool { return r < ' ' || r > '~' }) {
			t.Errorf("quoted sentence is %d bytes: %q; want printable ASCII within 512 bytes", len(said), said)
		}
	})

	// Only a personal access token is refused a fine-grained grant, and a
	// deployment that pins its OAuth applications admits none, so there the
	// token is told what the recipient check would end in rather than sent to
	// create a token this deployment refuses too. Still uncharged, and still
	// remembered.
	t.Run("a pinned deployment refuses it as a token of no admitted application", func(t *testing.T) {
		pinned := oauthServer(t, gitlab.url, "--oauth-client-uid=5a4f1c0e-ours")
		before := gitlab.userCalls(refused)
		assertRecipientRefusal(t, pinned, refused, publishedResourceDocumentation(t, pinned))
		assertRefusalIsFree(t, pinned, refused)
		if n := gitlab.userCalls(refused) - before; n != 1 {
			t.Errorf("GET /api/v4/user was asked %d times for 13 requests carrying one token, want once", n)
		}
	})
}

// permissionChallengeDescription is the error_description the OAuth door's
// challenge carries for a token GitLab refused the permission to read its own
// user: the server's constant, never the instance's sentence.
const permissionChallengeDescription = `error_description="GitLab refused this token the permission to read its own user"`

// assertOAuthPermissionRefusal holds attempt i's answer to the OAuth door's
// permission refusal: 403, an insufficient_scope challenge carrying the
// server's own description, and -40300 with GitLab's sentence quoted last.
func assertOAuthPermissionRefusal(t *testing.T, i int, got response) {
	t.Helper()
	if got.status != http.StatusForbidden {
		t.Fatalf("attempt %d: status = %d, want %d: %s", i, got.status, http.StatusForbidden, truncate(got.body))
	}
	challenge := got.header.Get("WWW-Authenticate")
	if !strings.Contains(challenge, `error="insufficient_scope"`) || !strings.Contains(challenge, permissionChallengeDescription) {
		t.Errorf("attempt %d: challenge = %q, want insufficient_scope with the server's own description", i, challenge)
	}
	body := decodeJSONRPCError(t, got.body)
	if body.Error.Code != -40300 || !strings.HasSuffix(body.Error.Message, "GitLab said: "+userReadSentence) {
		t.Errorf("attempt %d: error = %d %q, want -40300 quoting GitLab", i, body.Error.Code, body.Error.Message)
	}
}

// TestOAuth_FineGrainedTokenIsAdmittedAsUnknownAuthority drives the OAuth door
// with fine-grained tokens that may read their own user, one that may also
// describe itself and one that may not. Both are admitted and served a tool
// list: the one scope such a token has, granular, names no authority, so the
// read_api minimum does not refuse it, and GitLab judges each call against the
// grant. The second one's refused self description is itself the answer, since
// only a fine-grained token is refused a grant on that route, so
// /oauth/token/info is never asked for either.
func TestOAuth_FineGrainedTokenIsAdmittedAsUnknownAuthority(t *testing.T) {
	const (
		describable   = "glpat-fine-grained-reads-itself"
		undescribable = "glpat-fine-grained-cannot-read-itself"
	)
	gitlab := startFineGrainedFakeGitLab(t, map[string]fineGrainedToken{
		describable: {},
		undescribable: {selfRefusal: "Access denied: This operation requires a fine-grained personal access token " +
			"with the following user permissions: [Personal Access Token: Read]."},
	})
	srv := oauthServer(t, gitlab.url)

	for _, token := range []string{describable, undescribable} {
		t.Run(token, func(t *testing.T) {
			got := srv.do(t, mcpPOST(map[string]string{"Authorization": "Bearer " + token}))
			if got.status != http.StatusOK || !strings.Contains(got.body, `"tools"`) {
				t.Fatalf("status = %d, want %d and a tool list: %s", got.status, http.StatusOK, truncate(got.body))
			}
		})
	}
	if n := gitlab.tokenInfoCalls(); n != 0 {
		t.Errorf("/oauth/token/info was asked %d times, want none: a fine-grained token's refused self description is the answer", n)
	}
}

// TestOAuth_ThrottledUpstreamIsNotBlamedOnTheToken verifies the classification
// that keeps a GitLab outage from looking like a credential problem.
//
// Reporting a 429 as invalid_token makes a well-behaved MCP client discard a
// perfectly good credential and start a fresh authorization flow — generating
// more upstream traffic at exactly the moment the instance asked for less, and
// asking the user to re-approve an application that was never the problem.
func TestOAuth_ThrottledUpstreamIsNotBlamedOnTheToken(t *testing.T) {
	gitlab := startFakeGitLab(t, http.StatusTooManyRequests, "")
	srv := oauthServer(t, gitlab.url)

	got := srv.do(t, mcpPOST(map[string]string{"Authorization": "Bearer gloas-good"}))

	if got.status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d — a throttled GitLab is not a verdict on the token", got.status, http.StatusServiceUnavailable)
	}
	if got.header.Get("Retry-After") == "" {
		t.Error("a 503 must tell the caller when to come back")
	}
	if challenge := got.header.Get("WWW-Authenticate"); challenge != "" {
		t.Errorf("an upstream failure must not challenge the client to reauthorize, got %q", challenge)
	}
	if !strings.Contains(got.body, "not been rejected") {
		t.Errorf("the message should say the token was not rejected, got %s", got.body)
	}
}

// TestOAuth_PrivateTokenHeaderIsNotAccepted verifies that OAuth mode accepts
// exactly what its challenge advertises. Preferring a PRIVATE-TOKEN a request
// also carried would execute as an identity the bearer layer never verified.
func TestOAuth_PrivateTokenHeaderIsNotAccepted(t *testing.T) {
	gitlab := startFakeGitLab(t, http.StatusOK, `{"id":7,"username":"someone"}`)
	srv := oauthServer(t, gitlab.url)

	got := srv.do(t, mcpPOST(map[string]string{"PRIVATE-TOKEN": "glpat-legacy-only"}))

	if got.status != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d — oauth mode is Bearer-only", got.status, http.StatusUnauthorized)
	}
}

// TestOAuth_RequiresPublicURL verifies that the server refuses to start rather
// than run without the RFC 9728 resource identifier, which cannot be derived
// from a bind address.
func TestOAuth_RequiresPublicURL(t *testing.T) {
	bin := serverBinary(t)
	port := freePort(t)

	out, err := runServerExpectingExit(t, bin,
		"--http", "--http-addr=127.0.0.1:"+itoa(port),
		"--auth-mode=oauth",
		"--gitlab-url=https://gitlab.example.com",
	)
	if err == nil {
		t.Fatal("oauth mode started with no --public-url")
	}
	if !strings.Contains(out, "public-url") {
		t.Errorf("the startup error should name the missing flag; got:\n%s", out)
	}
}

// TestOAuth_ConfigurableFromTheEnvironmentAlone verifies that a deployment with
// no command line — a container, a compose stack — can enable OAuth.
//
// AUTH_MODE was read from the environment and PUBLIC_URL was not, so such a
// deployment started, read the mode, and then refused to run demanding a flag
// it had no way to pass. The reference documented PUBLIC_URL as the flag's
// equivalent the whole time.
func TestOAuth_ConfigurableFromTheEnvironmentAlone(t *testing.T) {
	gitlab := startFakeGitLab(t, http.StatusUnauthorized, "")
	srv := startServer(t, map[string]string{
		"GITLAB_MCP_AUTH_MODE":       "oauth",
		"GITLAB_URL":                 gitlab.url,
		"GITLAB_MCP_PUBLIC_URL":      publicURL,
		"GITLAB_MCP_TRUSTED_ORIGINS": trustedOrigin,
	})

	got := srv.do(t, request{method: http.MethodGet, path: "/.well-known/oauth-protected-resource"})
	if got.status != http.StatusOK {
		t.Fatalf("metadata status = %d, want %d — the server did not come up in oauth mode from the environment", got.status, http.StatusOK)
	}
	if !strings.Contains(got.body, publicURL) {
		t.Errorf("PUBLIC_URL did not reach the resource identifier: %s", got.body)
	}

	// TRUSTED_ORIGINS must reach the cross-origin decision from the
	// environment too.
	cors := srv.do(t, request{
		method: http.MethodOptions, path: "/mcp",
		headers: map[string]string{
			"Origin":                        trustedOrigin,
			"Access-Control-Request-Method": http.MethodPost,
		},
	})
	if cors.header.Get("Access-Control-Allow-Origin") != trustedOrigin {
		t.Errorf("TRUSTED_ORIGINS did not reach the cross-origin decision; preflight headers: %v", cors.header)
	}
}

// TestOAuth_ReadAPITokenIsAdmitted pins the change this branch exists for, at
// the only level that proves it: the real binary, over real HTTP.
//
// A deployment that can write used to demand `api` at the door, so a token
// carrying only read_api was refused on the FIRST call — before tools/list,
// with JSON-RPC code -40300. That is what blocked a read-only OAuth
// application outright. Admission now asks only for what every action needs.
//
// Without this test the fix could be reverted and every other case in this
// module would still pass, because none of them uses a token whose scopes
// GitLab actually reports.
func TestOAuth_ReadAPITokenIsAdmitted(t *testing.T) {
	gitlab := startScopedFakeGitLab(t, map[string][]string{
		"gloas-read-only": {"read_api"},
		"gloas-full":      {"api"},
		"gloas-no-api":    {"read_user"},
	})
	srv := oauthServer(t, gitlab.url)

	tests := []struct {
		name  string
		token string
		want  int
	}{
		{name: "read_api is admitted", token: "gloas-read-only", want: http.StatusOK},
		{name: "api is admitted", token: "gloas-full", want: http.StatusOK},
		// The only credential still refused: one carrying no GitLab API
		// scope at all. 403, not 401 — the token is genuine.
		{name: "no API scope is forbidden", token: "gloas-no-api", want: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := srv.do(t, mcpPOST(map[string]string{"Authorization": "Bearer " + tt.token}))

			if got.status != tt.want {
				t.Fatalf("status = %d, want %d: %s", got.status, tt.want, got.body)
			}
			if tt.want != http.StatusOK {
				return
			}
			// Admitted means it reached the MCP layer and got a tool list —
			// not merely that the door opened.
			if !strings.Contains(got.body, `"tools"`) {
				t.Errorf("an admitted token must reach tools/list; body: %s", got.body)
			}
		})
	}
}

// TestOAuth_ReadAPITokenIsServedWhatReadAPIReaches is the other half:
// admitting the token is only safe because what it may DO is settled per
// action, by what GitLab accepts from read_api for each.
//
// The deployment runs the default dynamic surface, where the tool COUNT does
// not move (there are two tools either way), so the question is which actions
// each credential can reach through them. Three actions decide it. An api
// token must find a write and a read_api token must not, or the door would
// have been opened without the office being locked; a read_api token must not
// find the CI lint either, a read GitLab answers only from api because it is
// sent as a POST; and it must find the package download, which writes to the
// local disk and reads GitLab with a GET, and which a read-only surface hid.
func TestOAuth_ReadAPITokenIsServedWhatReadAPIReaches(t *testing.T) {
	gitlab := startScopedFakeGitLab(t, map[string][]string{
		"gloas-read-only": {"read_api"},
		"gloas-full":      {"api"},
	})
	srv := oauthServer(t, gitlab.url)

	findAction := func(token, query string) string {
		t.Helper()
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"gitlab_find_action","arguments":{"query":"` + query + `"},"_meta":{"io.modelcontextprotocol/protocolVersion":"` + protocolVersion + `","io.modelcontextprotocol/clientCapabilities":{}}}}`
		got := srv.do(t, request{
			method:  http.MethodPost,
			path:    "/mcp",
			body:    body,
			headers: map[string]string{"Authorization": "Bearer " + token},
		})
		if got.status != http.StatusOK {
			t.Fatalf("find_action(%q) for %s = %d: %s", query, token, got.status, got.body)
		}
		return got.body
	}

	// A write action, named the way the catalog names it.
	const mutating = "issue_create"

	full := findAction("gloas-full", "create issue")
	readAPI := findAction("gloas-read-only", "create issue")

	if !strings.Contains(full, mutating) {
		t.Fatalf("an api token must be able to find %q; got: %s", mutating, truncate(full))
	}
	if strings.Contains(readAPI, mutating) {
		t.Errorf("a read_api token reached the mutating action %q — the per-action write gate is not applied: %s",
			mutating, truncate(readAPI))
	}

	// The CI lint is a read sent as a POST, which GitLab answers only from api.
	const lint = `"id":"template.lint"`
	if found := findAction("gloas-full", "lint ci configuration"); !strings.Contains(found, lint) {
		t.Fatalf("an api token must be able to find %s; got: %s", lint, truncate(found))
	}
	if found := findAction("gloas-read-only", "lint ci configuration"); strings.Contains(found, lint) {
		t.Errorf("a read_api token reached %s, which GitLab refuses it: %s", lint, truncate(found))
	}
	// The package download writes a local file and reads GitLab with a GET.
	const download = `"id":"package.download"`
	if found := findAction("gloas-read-only", "download package file"); !strings.Contains(found, download) {
		t.Errorf("a read_api token must be able to find %s, which GitLab serves it: %s", download, truncate(found))
	}
}

// startTokenKindFakeGitLab is an instance that answers the way GitLab answers
// the two kinds of token a client of an OAuth deployment can send as Bearer
// (issue 1238): a personal access token is described by its own self
// endpoint, and an OAuth access token is refused there with GitLab's 400 and
// described by /oauth/token/info instead, as issued to the application "app"
// with the scopes oauthScopes names for it. The personal access token
// carries api.
func startTokenKindFakeGitLab(t *testing.T, oauthScopes map[string][]string, personalToken string) *fakeGitLab {
	t.Helper()
	bearer := func(r *http.Request) string {
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		return token
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"19.5.0","revision":"abcdef"}`))
	})
	mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, r *http.Request) {
		if _, oauth := oauthScopes[bearer(r)]; !oauth && bearer(r) != personalToken {
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":1,"username":"kind"}`))
	})
	mux.HandleFunc("/api/v4/personal_access_tokens/self", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if bearer(r) != personalToken {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"400 Bad request - This endpoint requires token type to be a personal access token"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":3,"scopes":["api"],"active":true}`))
	})
	mux.HandleFunc("/oauth/token/info", func(w http.ResponseWriter, r *http.Request) {
		scopes, oauth := oauthScopes[bearer(r)]
		if !oauth {
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}
		described, err := json.Marshal(map[string]any{"scope": scopes, "expires_in": 7200, "application": map[string]string{"uid": "app"}})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(described)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &fakeGitLab{url: srv.URL, calls: func() int { return 0 }}
}

// postAsBearer posts body to srv's MCP endpoint with token as the Bearer
// token, with the parameter header protocol 2026-07-28 requires beside a
// call's action argument when action is set, and returns the body of the 200
// it must answer.
func postAsBearer(t *testing.T, srv *server, token, action, body string) string {
	t.Helper()
	headers := map[string]string{"Authorization": "Bearer " + token}
	if action != "" {
		headers["Mcp-Param-Action"] = action
	}
	got := srv.do(t, request{method: http.MethodPost, path: "/mcp", body: body, headers: headers})
	if got.status != http.StatusOK {
		t.Fatalf("POST for %s = %d: %s", token, got.status, truncate(got.body))
	}
	return got.body
}

// assertAnswerSays checks an answer carries every sentence of want and none
// of never, one subtest each.
func assertAnswerSays(t *testing.T, got string, want, never []string) {
	t.Helper()
	for _, sentence := range want {
		t.Run(sentence, func(t *testing.T) {
			if !strings.Contains(got, sentence) {
				t.Errorf("the answer does not say %q:\n%s", sentence, truncate(got))
			}
		})
	}
	for _, sentence := range never {
		t.Run("not "+sentence, func(t *testing.T) {
			if strings.Contains(got, sentence) {
				t.Errorf("the answer says %q:\n%s", sentence, truncate(got))
			}
		})
	}
}

// TestOAuth_AnOAuthTokenIsNotServedWhatGitLabRefusesItsKind drives the
// credential kind on the real binary (issue 1238, register row AUT-009): an
// OAuth access token is not listed the calling token's own rotations and
// revocation on the individual surface, the personal token read stays
// listed, since a call naming the token by id is served to an OAuth token,
// and a call for a withheld one on the dynamic surface and through
// gitlab_access on meta is answered with the credential's kind and the way
// out, before anything reaches GitLab: a personal access token, carrying api
// for a read_api OAuth token rather than a reauthorization GitLab would
// refuse again, and the operator on a deployment pinning its OAuth
// application, whose door refuses every personal access token. A personal
// access token sent as Bearer to the same deployment is served them.
func TestOAuth_AnOAuthTokenIsNotServedWhatGitLabRefusesItsKind(t *testing.T) {
	const oauthToken, readAPIToken, personalToken = "gloas-kind", "gloas-kind-read", "glpat-kind"
	gitlab := startTokenKindFakeGitLab(t, map[string][]string{oauthToken: {"api"}, readAPIToken: {"read_api"}}, personalToken)
	call, says := postAsBearer, assertAnswerSays
	const kind = "the credential in use is an OAuth access token"
	// The rotation is destructive, so each call carries the confirmation: a
	// call without it is refused for that before the session's credential is
	// what decides the answer for the token GitLab does serve.
	executeBody := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"gitlab_execute_action","arguments":{"action":"access.token_personal_rotate_self","params":{},"confirm":true},"_meta":{"io.modelcontextprotocol/protocolVersion":"` + protocolVersion + `","io.modelcontextprotocol/clientCapabilities":{}}}}`

	t.Run("individual listing", func(t *testing.T) {
		srv := startServer(t, map[string]string{"GITLAB_MCP_TOOL_SURFACE": "individual"},
			"--auth-mode=oauth", "--gitlab-url="+gitlab.url, "--public-url="+publicURL)
		oauthList := call(t, srv, oauthToken, "", toolsListBody)
		personalList := call(t, srv, personalToken, "", toolsListBody)
		for _, name := range []string{"gitlab_personal_access_token_rotate_self", "gitlab_personal_access_token_revoke_self", "gitlab_project_access_token_rotate_self", "gitlab_group_access_token_rotate_self"} {
			t.Run(name, func(t *testing.T) {
				if strings.Contains(oauthList, `"name":"`+name+`"`) {
					t.Errorf("an OAuth token is listed %s, which GitLab refuses it", name)
				}
				if !strings.Contains(personalList, `"name":"`+name+`"`) {
					t.Errorf("a personal access token sent as Bearer is not listed %s", name)
				}
			})
		}
		if !strings.Contains(oauthList, `"name":"gitlab_personal_access_token_get"`) {
			t.Error("an OAuth token lost gitlab_personal_access_token_get, whose call by id GitLab serves it")
		}
	})

	t.Run("dynamic execute", func(t *testing.T) {
		srv := oauthServer(t, gitlab.url)
		got := call(t, srv, oauthToken, "access.token_personal_rotate_self", executeBody)
		says(t, got, []string{
			`action \"access.token_personal_rotate_self\" exists but is not available to this session`,
			kind, "Authenticate with a personal access token, sent as the Bearer token",
		}, nil)
		if served := call(t, srv, personalToken, "access.token_personal_rotate_self", executeBody); strings.Contains(served, kind) {
			t.Errorf("a personal access token sent as Bearer was answered as an OAuth token:\n%s", truncate(served))
		}
		t.Run("a read_api OAuth token", func(t *testing.T) {
			narrow := call(t, srv, readAPIToken, "access.token_personal_rotate_self", executeBody)
			says(t, narrow, []string{kind, "Authenticate with a personal access token carrying the api scope"}, []string{"Reauthorize"})
		})
	})

	t.Run("meta call", func(t *testing.T) {
		srv := startServer(t, map[string]string{"GITLAB_MCP_TOOL_SURFACE": "meta"},
			"--auth-mode=oauth", "--gitlab-url="+gitlab.url, "--public-url="+publicURL)
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"gitlab_access","arguments":{"action":"token_personal_rotate_self","params":{"confirm":true}},"_meta":{"io.modelcontextprotocol/protocolVersion":"` + protocolVersion + `","io.modelcontextprotocol/clientCapabilities":{}}}}`
		got := call(t, srv, oauthToken, "token_personal_rotate_self", body)
		says(t, got, []string{
			`gitlab_access: action \"token_personal_rotate_self\" exists but is not available to this session`,
			kind, "Authenticate with a personal access token, sent as the Bearer token",
		}, []string{"validating", "does not equal any of"})
		if served := call(t, srv, personalToken, "token_personal_rotate_self", body); strings.Contains(served, kind) {
			t.Errorf("a personal access token sent as Bearer was answered as an OAuth token:\n%s", truncate(served))
		}
	})

	t.Run("a door pinning the OAuth application", func(t *testing.T) {
		srv := oauthServer(t, gitlab.url, "--oauth-client-uid=app")
		got := call(t, srv, oauthToken, "access.token_personal_rotate_self", executeBody)
		says(t, got, []string{
			kind, "This deployment admits only the OAuth applications its operator named",
			"Ask the operator for a deployment that admits personal access tokens",
		}, []string{"Authenticate with a personal access token"})
	})
}

// TestOAuth_TokenFoundBelowTheMinimumBehindTheGuard_GetsTheGuardsChallenge
// covers the one way a token below the minimum passes the OAuth bearer guard
// (issue 952): neither introspection endpoint answers, so the verifier admits
// the token on its own api assumption, and the pool's own read of the token
// then finds read_user alone. The gate behind the guard answers that first
// request with the guard's refusal, its words and its insufficient_scope
// challenge, and every later request gets the same from the guard's memory.
// The stand-in answers the token's description 503 the first time, which is
// the verifier's read, and with read_user after that, which is the pool's.
func TestOAuth_TokenFoundBelowTheMinimumBehindTheGuard_GetsTheGuardsChallenge(t *testing.T) {
	var descriptions atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"19.4.1","revision":"abcdef"}`))
	})
	mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":1,"username":"reader"}`))
	})
	mux.HandleFunc("/api/v4/personal_access_tokens/self", func(w http.ResponseWriter, _ *http.Request) {
		if descriptions.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":1,"scopes":["read_user"],"active":true}`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	gitlab := httptest.NewServer(mux)
	t.Cleanup(gitlab.Close)
	srv := oauthServer(t, gitlab.URL)

	for i := range 3 {
		got := srv.do(t, mcpPOST(map[string]string{"Authorization": "Bearer glpat-read-user"}))
		challenge := got.header.Get("WWW-Authenticate")
		if got.status != http.StatusForbidden || !strings.Contains(challenge, `error="insufficient_scope"`) {
			t.Fatalf("request %d: status %d with challenge %q, want 403 with insufficient_scope: %s", i, got.status, challenge, truncate(got.body))
		}
		if body := decodeJSONRPCError(t, got.body); !strings.HasPrefix(body.Error.Message, "GitLab rejected this token for lacking the scope") {
			t.Errorf("request %d: message %q, want the guard's words", i, body.Error.Message)
		}
	}
	if got := descriptions.Load(); got < 2 {
		t.Errorf("the token's description was read %d times, want the verifier's read and the pool's: the gate's path was not reached", got)
	}
}

// TestOAuth_MultiInstanceAllowList pins the allow-list that makes a
// per-request instance safe in oauth mode.
//
// The server verifies the bearer token AGAINST the instance, so a free-form
// GITLAB-URL header would let a caller name a host of their own and be handed
// the token. Publishing several instances turns the header into a choice among
// them; anything else is refused rather than quietly served from the default.
func TestOAuth_MultiInstanceAllowList(t *testing.T) {
	primary := startScopedFakeGitLab(t, map[string][]string{"gloas-full": {"api"}})
	secondary := startScopedFakeGitLab(t, map[string][]string{"gloas-full": {"api"}})

	srv := startServer(t, nil,
		"--auth-mode=oauth",
		"--gitlab-url="+primary.url,
		"--gitlab-url="+secondary.url,
		"--public-url="+publicURL,
	)

	headers := func(extra map[string]string) map[string]string {
		h := map[string]string{"Authorization": "Bearer gloas-full"}
		maps.Copy(h, extra)
		return h
	}

	t.Run("no header is refused rather than served from a default", func(t *testing.T) {
		primaryBefore, secondaryBefore := primary.calls(), secondary.calls()
		got := srv.do(t, mcpPOST(headers(nil)))
		if got.status != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d: %s", got.status, http.StatusBadRequest, got.body)
		}
		if !strings.Contains(got.body, primary.url) || !strings.Contains(got.body, secondary.url) {
			t.Errorf("the refusal must name the instances this deployment publishes; got: %s", got.body)
		}
		// Both counters, not just the first instance's. Watching the default
		// alone catches nothing but a regression back to "resolve to the
		// first published"; last published, round robin, or verifying against
		// each instance in turn all put the bearer on the wire just as surely
		// while leaving that one counter still.
		if primary.calls() != primaryBefore {
			t.Error("a request naming no instance still reached the first published one: the bearer went on the wire before the caller chose where")
		}
		if secondary.calls() != secondaryBefore {
			t.Error("a request naming no instance still reached the second published one: the bearer went on the wire before the caller chose where")
		}
	})

	t.Run("the header selects another published instance", func(t *testing.T) {
		before := secondary.calls()
		got := srv.do(t, mcpPOST(headers(map[string]string{"GITLAB-URL": secondary.url})))
		if got.status != http.StatusOK {
			t.Fatalf("status = %d, want %d: %s", got.status, http.StatusOK, got.body)
		}
		if secondary.calls() == before {
			t.Error("the selected instance was never contacted; the header was ignored")
		}
	})

	t.Run("an unpublished instance is refused, not silently replaced", func(t *testing.T) {
		hostile := startScopedFakeGitLab(t, map[string][]string{"gloas-full": {"api"}})
		before := hostile.calls()

		got := srv.do(t, mcpPOST(headers(map[string]string{"GITLAB-URL": hostile.url})))
		if got.status != http.StatusForbidden {
			t.Fatalf("status = %d, want %d: %s", got.status, http.StatusForbidden, got.body)
		}
		// The point of the refusal: the bearer token must never be sent to
		// an instance the operator did not publish.
		if hostile.calls() != before {
			t.Error("the token was sent to an unpublished instance")
		}
	})

	// Both instances are advertised so a client can discover which ones it
	// may select.
	t.Run("the metadata publishes every instance", func(t *testing.T) {
		got := srv.do(t, request{method: http.MethodGet, path: "/.well-known/oauth-protected-resource"})
		if got.status != http.StatusOK {
			t.Fatalf("status = %d, want %d", got.status, http.StatusOK)
		}
		var meta struct {
			AuthServers []string `json:"authorization_servers"`
		}
		if err := json.Unmarshal([]byte(got.body), &meta); err != nil {
			t.Fatalf("metadata is not JSON: %v", err)
		}
		if !slices.Contains(meta.AuthServers, primary.url) || !slices.Contains(meta.AuthServers, secondary.url) {
			t.Errorf("authorization_servers = %v, want both published instances", meta.AuthServers)
		}
	})
}

// TestOAuth_OneUserIDOnTwoInstances_IsTwoCallers is the measure issue 953 set
// for the instance an OAuth tool call lost (F-28).
//
// A GitLab user id is unique only within one instance, so a deployment that
// publishes two of them can be called by user 7 of each, who are two people.
// In oauth mode the handlers resolve a tool call's caller from the verifier's
// admission, which carried the user id and the name and no instance, so both
// calls below were logged as user 7 and nothing else, and the telemetry
// identity policy recorded the user id alone whatever the mode. Each instance
// here answers the same token as user 7 with the same name, so the instance is
// the only thing that can tell the two callers apart: on the stderr line of
// each tool call, on its span under the full policy, and on the exported copy
// of its log line, which has to name the caller as the span does.
func TestOAuth_OneUserIDOnTwoInstances_IsTwoCallers(t *testing.T) {
	const project = "group/project"
	issues := "/api/v4/projects/" + url.PathEscape(project) + "/issues"
	routes := map[string]http.HandlerFunc{issues: func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}}
	instances := []*privacyGitLab{startPrivacyGitLab(t, routes), startPrivacyGitLab(t, routes)}

	c := startCollector(t)
	env := collectorEnv(c)
	env["GITLAB_MCP_TELEMETRY_IDENTITY"] = "full"
	env["OTEL_BLRP_SCHEDULE_DELAY"] = "100"
	srv := startServer(t, env,
		"--auth-mode=oauth",
		"--gitlab-url="+instances[0].url,
		"--gitlab-url="+instances[1].url,
		"--public-url="+publicURL,
	)

	// sequential: the two calls are the traffic the subtests below read, not cases of their own
	for i, instance := range instances {
		call := executeAction(i+1, "issue.list", `{"project_id":"`+project+`"}`)
		call.headers = map[string]string{
			"Authorization":    "Bearer gloas-user-seven",
			"GITLAB-URL":       instance.url,
			"Mcp-Param-Action": "issue.list",
		}
		got := srv.do(t, call)
		if got.status != http.StatusOK {
			t.Fatalf("the tool call on %s answered %d: %s", instance.url, got.status, got.body)
		}
		assertReached(t, "the tool call on "+instance.url, got)
		instance.assertCalled(t, issues)
	}
	want := []string{instances[0].url, instances[1].url}
	slices.Sort(want)

	t.Run("each stderr line names its instance", func(t *testing.T) {
		if got := loggedInstancesOfUserSeven(srv.logs()); !slices.Equal(got, want) {
			t.Errorf("the tool calls of user 7 were logged under instances %v, want %v:\n%s", got, want, srv.logs())
		}
	})

	t.Run("each span names its instance", func(t *testing.T) {
		got := awaitInstances(func() []string { return spannedInstancesOfUserSeven(t, c) }, want)
		if !slices.Equal(got, want) {
			t.Errorf("the tools/call spans of user 7 carry gitlab_mcp.instance %v, want %v", got, want)
		}
	})

	t.Run("each exported log record names its instance as the span does", func(t *testing.T) {
		got := awaitInstances(func() []string { return exportedInstancesOfUserSeven(t, c) }, want)
		if !slices.Equal(got, want) {
			t.Errorf("the exported tool-call records of user 7 carry gitlab_mcp.instance %v, want %v", got, want)
		}
	})
}

// spannedInstancesOfUserSeven returns the gitlab_mcp.instance of every
// tools/call span of user 7 the collector has received.
func spannedInstancesOfUserSeven(t *testing.T, c *collector) []string {
	t.Helper()
	var seen []string
	for _, span := range c.spans(t) {
		if id, _ := stringAttribute(span.GetAttributes(), "user.id"); id != "7" || !strings.HasPrefix(span.GetName(), "tools/call") {
			continue
		}
		if instance, carried := stringAttribute(span.GetAttributes(), "gitlab_mcp.instance"); carried {
			seen = append(seen, instance)
		}
	}
	return seen
}

// exportedInstancesOfUserSeven returns the gitlab_mcp.instance of every
// exported tool-call record of user 7, and fails on one that still carries
// the stderr field instance: the policy names the instance gitlab_mcp.instance
// on the exported copy, as on the span.
func exportedInstancesOfUserSeven(t *testing.T, c *collector) []string {
	t.Helper()
	var seen []string
	for _, record := range c.logRecords(t) {
		if id, _ := stringAttribute(record.GetAttributes(), "user.id"); id != "7" || !strings.HasPrefix(record.GetBody().GetStringValue(), "tool call ") {
			continue
		}
		if _, raw := stringAttribute(record.GetAttributes(), "instance"); raw {
			t.Errorf("an exported tool-call record carries the stderr field instance: %v", record.GetAttributes())
		}
		if instance, carried := stringAttribute(record.GetAttributes(), "gitlab_mcp.instance"); carried {
			seen = append(seen, instance)
		}
	}
	return seen
}

// awaitInstances polls collect until it reports every instance of want, for
// as long as the exporters take to send a batch, and returns the distinct
// instances it last reported, sorted.
func awaitInstances(collect func() []string, want []string) []string {
	deadline := time.Now().Add(20 * time.Second)
	for {
		got := slices.Compact(slices.Sorted(slices.Values(collect())))
		if slices.Equal(got, want) || time.Now().After(deadline) {
			return got
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// loggedInstancesOfUserSeven reads the server's stderr for the tool-call lines
// of user 7 and returns the distinct instances they name, sorted. A line with
// no instance names none, which is what an OAuth tool call wrote before issue
// 953.
func loggedInstancesOfUserSeven(logs string) []string {
	var seen []string
	for line := range strings.Lines(logs) {
		var record struct {
			Msg      string `json:"msg"`
			UserID   string `json:"user_id"`
			Instance string `json:"instance"`
		}
		if json.Unmarshal([]byte(line), &record) != nil || record.UserID != "7" || !strings.HasPrefix(record.Msg, "tool call ") {
			continue
		}
		if record.Instance != "" {
			seen = append(seen, record.Instance)
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(seen)))
}

// TestOAuth_PlaintextInstanceIsRefusedAtStartup verifies that the https-only
// rule covers EVERY published instance, not just the first.
//
// The bearer token is forwarded to whichever instance the request selected, so
// one cleartext entry in the list puts a live credential on the wire (CWE-319)
// exactly as a cleartext deployment would. Validating only the first entry
// made the check trivially bypassable by adding a second.
func TestOAuth_PlaintextInstanceIsRefusedAtStartup(t *testing.T) {
	out, err := runServerExpectingExit(t, serverBinary(t),
		"--http", "--http-addr=127.0.0.1:0",
		"--auth-mode=oauth",
		"--gitlab-url=https://gitlab.example.com",
		"--gitlab-url=http://plaintext.example.com",
		"--public-url="+publicURL,
	)

	if err == nil {
		t.Fatalf("the server started with a plaintext instance in the list; output:\n%s", out)
	}
	if !strings.Contains(out, "requires an https --gitlab-url") {
		t.Errorf("a plaintext instance anywhere in the list must stop startup; output:\n%s", out)
	}
}

// TestOAuth_SatisfiesRemoteDirectoryAuthProbe pins the contract that external
// MCP directories verify, in one place, because each half of it is easy to
// break from a different direction.
//
// A directory probes authorization twice: at the `initialize` handshake and at
// a `tools/call` naming a tool that does not exist. Both must answer 401 with a
// challenge pointing at reachable metadata. The second probe is the fragile
// one: authentication currently wraps the MCP handler, so an unknown tool never
// reaches the dispatcher. Move the gate inside it and that request starts
// answering 200 with a JSON-RPC "unknown tool" error instead — the server would
// still be secure for real tools, but every directory would grade it as
// serving unauthenticated, because the probe it uses to detect authentication
// no longer sees any.
func TestOAuth_SatisfiesRemoteDirectoryAuthProbe(t *testing.T) {
	gitlab := startFakeGitLab(t, http.StatusUnauthorized, "")
	srv := oauthServer(t, gitlab.url)

	probes := []struct {
		name string
		body string
	}{
		{
			name: "initialize handshake",
			body: `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"directory-probe","version":"0"}}}`,
		},
		{
			name: "tools/call naming a tool that does not exist",
			body: `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"definitely_not_a_tool","arguments":{}}}`,
		},
	}

	for _, probe := range probes {
		t.Run(probe.name, func(t *testing.T) {
			got := srv.do(t, request{method: http.MethodPost, path: "/mcp", body: probe.body})

			if got.status != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d — a directory reads anything else as an unauthenticated server", got.status, http.StatusUnauthorized)
			}
			challenge := got.header.Get("WWW-Authenticate")
			if !strings.HasPrefix(challenge, "Bearer") {
				t.Errorf("challenge %q does not name the Bearer scheme", challenge)
			}
			if !strings.Contains(challenge, "resource_metadata=") {
				t.Errorf("challenge %q carries no resource_metadata pointer", challenge)
			}
		})
	}
}

// TestOAuth_DirectoryReadableMetadata verifies the metadata document a remote
// directory fetches after following the challenge, for both shapes RFC 9728 §3
// derives: a server that owns its hostname publishes at the bare well-known
// path, and one mounted under a path prefix publishes at the suffixed form.
//
// The path is read out of the challenge rather than written down here, because
// a readable document is only worth anything at the URL clients are told to
// fetch. Which paths do NOT answer is
// TestOAuth_MetadataAnswersOnlyItsOwnDerivedPath.
func TestOAuth_DirectoryReadableMetadata(t *testing.T) {
	gitlab := startFakeGitLab(t, http.StatusUnauthorized, "")

	deployments := []struct {
		name      string
		publicURL string
		want      string
	}{
		{"a server owning its hostname", publicURL, metadataBasePath},
		{"a server under a path prefix", publicURL + "/gitlab", metadataBasePath + "/gitlab"},
	}

	for _, deployment := range deployments {
		t.Run(deployment.name, func(t *testing.T) {
			srv := startServer(t, nil,
				"--gitlab-url="+gitlab.url,
				"--auth-mode=oauth",
				"--public-url="+deployment.publicURL,
			)

			path := metadataPathFromChallenge(t, srv)
			if path != deployment.want {
				t.Fatalf("challenge points at %q, want %q", path, deployment.want)
			}

			got := srv.do(t, request{method: http.MethodGet, path: path})
			if got.status != http.StatusOK {
				t.Fatalf("status = %d, want %d", got.status, http.StatusOK)
			}
			assertDirectoryMetadata(t, got.body)
		})
	}
}

// metadataBasePath is the RFC 9728 well-known path suffix, and the whole
// metadata path of a resource that has no path of its own.
const metadataBasePath = "/.well-known/oauth-protected-resource"

// metadataPathFromChallenge returns the path component of the resource_metadata
// URL an unauthenticated request is answered with, which is where a client
// actually goes looking for the document.
func metadataPathFromChallenge(t *testing.T, srv *server) string {
	t.Helper()

	got := srv.do(t, mcpPOST(nil))
	if got.status != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 to get a challenge: %s", got.status, got.body)
	}
	challenge := got.header.Get("WWW-Authenticate")
	_, after, found := strings.Cut(challenge, `resource_metadata="`)
	if !found {
		t.Fatalf("challenge %q carries no resource_metadata pointer", challenge)
	}
	raw, _, found := strings.Cut(after, `"`)
	if !found {
		t.Fatalf("challenge %q has an unterminated resource_metadata value", challenge)
	}
	metadataURL, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("resource_metadata %q is not a URL: %v", raw, err)
	}
	return metadataURL.Path
}

// TestOAuth_MetadataAnswersOnlyItsOwnDerivedPath pins that the
// protected-resource document is served on exactly the one path RFC 9728 §3
// derives from this deployment's resource identifier, and on no other.
//
// It used to be mounted twice, the second time under a "/{rest...}" wildcard,
// so every suffix returned the same body. On a host running several MCP
// servers behind one name, asking about the neighbor at
// /.well-known/oauth-protected-resource/libgen got this deployment's document
// back: a configuration demanding OAuth against this deployment's GitLab,
// describing a server that is not it. RFC 9728 §3.3 tells a client to discard a
// document whose resource value is not the identifier it derived the URL from,
// so the extra paths were worthless to a conforming client and a false
// statement to a lax one.
//
// This is on the wire rather than on the handler because what changed is a
// property of the running server's routing table. The handler was right the
// whole time, and every happy path kept working while the wildcard was there,
// which is precisely why nothing noticed.
func TestOAuth_MetadataAnswersOnlyItsOwnDerivedPath(t *testing.T) {
	gitlab := startFakeGitLab(t, http.StatusUnauthorized, "")

	t.Run("a server under a path prefix answers only the suffixed form", func(t *testing.T) {
		srv := startServer(t, nil,
			"--gitlab-url="+gitlab.url,
			"--auth-mode=oauth",
			"--public-url="+publicURL+"/gitlab",
		)

		assertMetadataDocumentAt(t, srv, metadataBasePath+"/gitlab", publicURL+"/gitlab")

		foreign := []struct {
			name string
			path string
		}{
			{"a neighboring MCP server on the same host", metadataBasePath + "/libgen"},
			{"a suffix nobody deployed", metadataBasePath + "/zzz-invented"},
			// The path-less form is the document of the resource that IS the
			// origin. This deployment lives under /gitlab, so answering it
			// would be claiming the host root's identity.
			{"the host root's own document", metadataBasePath},
			// A trailing-slash mount would be a ServeMux subtree, which is the
			// wildcard again under another name.
			{"anything below the derived path", metadataBasePath + "/gitlab/deeper"},
			{"the derived path with a trailing slash", metadataBasePath + "/gitlab/"},
		}
		for _, probe := range foreign {
			t.Run(probe.name, func(t *testing.T) {
				assertNoMetadataAt(t, srv, probe.path)
			})
		}
	})

	t.Run("a server owning its hostname answers only the path-less form", func(t *testing.T) {
		srv := oauthServer(t, gitlab.url)

		assertMetadataDocumentAt(t, srv, metadataBasePath, publicURL)

		for _, path := range []string{metadataBasePath + "/gitlab", metadataBasePath + "/libgen"} {
			t.Run(path, func(t *testing.T) {
				assertNoMetadataAt(t, srv, path)
			})
		}
	})
}

// assertMetadataDocumentAt checks that the document is served at path and
// claims exactly the identifier the deployment was started with. Both halves
// matter: a client that fetched it compares the two and discards a mismatch.
func assertMetadataDocumentAt(t *testing.T, srv *server, path, wantResource string) {
	t.Helper()

	got := srv.do(t, request{method: http.MethodGet, path: path})
	if got.status != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200; the derived path must serve the document: %s", path, got.status, got.body)
	}
	var metadata struct {
		Resource string `json:"resource"`
	}
	if err := json.Unmarshal([]byte(got.body), &metadata); err != nil {
		t.Fatalf("decode metadata: %v", err)
	}
	if metadata.Resource != wantResource {
		t.Errorf("resource = %q, want %q", metadata.Resource, wantResource)
	}
}

// assertNoMetadataAt fails when a path this deployment does not own answers at
// all, and says so loudly when it answers with the document, which is the harm
// rather than the symptom.
func assertNoMetadataAt(t *testing.T, srv *server, path string) {
	t.Helper()

	got := srv.do(t, request{method: http.MethodGet, path: path})
	if strings.Contains(got.body, "authorization_servers") {
		t.Errorf("GET %s served the protected-resource document; this deployment is speaking for a resource that is not it: %s", path, got.body)
	}
	if got.status != http.StatusNotFound {
		t.Errorf("GET %s = %d, want 404", path, got.status)
	}
}

// assertDirectoryMetadata checks the four RFC 9728 fields a directory reads.
func assertDirectoryMetadata(t *testing.T, body string) {
	t.Helper()

	var metadata struct {
		Resource               string   `json:"resource"`
		AuthorizationServers   []string `json:"authorization_servers"`
		BearerMethodsSupported []string `json:"bearer_methods_supported"`
		ScopesSupported        []string `json:"scopes_supported"`
	}
	if err := json.Unmarshal([]byte(body), &metadata); err != nil {
		t.Fatalf("decode metadata: %v", err)
	}
	if metadata.Resource == "" {
		t.Error("resource is empty")
	}
	if len(metadata.AuthorizationServers) == 0 {
		t.Error("authorization_servers is empty")
	}
	if !slices.Contains(metadata.BearerMethodsSupported, "header") {
		t.Errorf("bearer_methods_supported = %v, must include \"header\"", metadata.BearerMethodsSupported)
	}
	if len(metadata.ScopesSupported) == 0 {
		t.Error("scopes_supported is empty")
	}
}

// TestOAuth_UnderScopedTokenIsForbiddenNotInvalid pins the answer to a token
// GitLab accepts as genuine but rejects for lacking a scope.
//
// Reporting it as an invalid token tells the client to discard a working
// credential and re-run its authorization flow, which returns the same
// under-scoped token and loops. Worse, the invalid-token path charges the
// caller's address an authentication failure and caches the token as rejected,
// so a client retrying with its genuine credential can lock its own address out
// of the endpoint. The server already answers this exact condition correctly
// when it notices the missing scope itself; this is the same fact arriving from
// GitLab instead.
//
// The distinction is only in the body — GitLab sends no WWW-Authenticate on a
// 403 — so the fake reproduces rack-oauth2's JSON error document.
func TestOAuth_UnderScopedTokenIsForbiddenNotInvalid(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"17.0.0","revision":"abcdef"}`))
	})
	mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"insufficient_scope","error_description":"requires higher privileges","scope":"api"}`))
	})
	gitlab := httptest.NewServer(mux)
	defer gitlab.Close()

	srv := oauthServer(t, gitlab.URL)
	// The page the refusal names for a client that registered itself, the one
	// that carries the client ID to configure (issue 1592): the same page the
	// metadata document publishes, read from it rather than written down.
	page := publishedResourceDocumentation(t, srv)

	// More attempts than the authentication-failure budget allows. If any of
	// them were charged, the address would be locked out and the status would
	// turn into 429 partway through.
	for attempt := range 12 {
		got := srv.do(t, request{
			method: http.MethodPost, path: "/mcp", body: toolsListBody,
			headers: map[string]string{"Authorization": "Bearer glpat-under-scoped"},
		})

		if got.status == http.StatusTooManyRequests {
			t.Fatalf("attempt %d was rate limited: a genuine token was charged against the address", attempt+1)
		}
		if got.status != http.StatusForbidden {
			t.Fatalf("attempt %d: status = %d, want 403 — an under-scoped token is not an invalid one", attempt+1, got.status)
		}
		challenge := got.header.Get("WWW-Authenticate")
		if !strings.Contains(challenge, `error="insufficient_scope"`) {
			t.Errorf("challenge %q does not say the scope is what is missing", challenge)
		}
		if strings.Contains(challenge, `error="invalid_token"`) {
			t.Errorf("challenge %q tells the client to discard a working credential", challenge)
		}
		if !strings.Contains(challenge, `error_uri="`+page+`"`) {
			t.Errorf("challenge %q does not name the page the document publishes, %q", challenge, page)
		}
		if !strings.Contains(got.body, "A client that registered itself with GitLab is granted only GitLab's mcp scope") {
			t.Errorf("the refusal does not tell a client that registered itself where its client ID goes; got: %s", got.body)
		}
	}
}

// TestOAuth_BlockedAddressStillServesATokenAlreadyVerified is the oauth-mode
// counterpart of the legacy gate's case, and it has to be driven separately
// because the two layers make the decision independently: the bearer guard runs
// in front of the gate, so in oauth mode a blocked request never reaches the
// gate's exemption at all.
//
// Behind a NAT, a campus, a carrier or a proxy without --trusted-proxy-header,
// one address is many people, and the block used to be consulted before the
// credential was read. A caller whose token this deployment had verified
// minutes earlier was therefore answered 429 because somebody sharing their
// address was spraying invented ones.
//
// What the guard exempts is its verified-token cache, so the spray gains
// nothing: a token that cache does not hold stays refused, and refusing it
// still costs no upstream verification.
func TestOAuth_BlockedAddressStillServesATokenAlreadyVerified(t *testing.T) {
	const neighbor = "gloas-neighbor"
	gitlab := startScopedFakeGitLab(t, map[string][]string{neighbor: {"api"}})
	srv := oauthServer(t, gitlab.url)

	post := func(token string) response {
		return srv.do(t, mcpPOST(map[string]string{"Authorization": "Bearer " + token}))
	}

	if warm := post(neighbor); warm.status != http.StatusOK {
		t.Fatalf("the neighbor's first request = %d, want %d: %s", warm.status, http.StatusOK, truncate(warm.body))
	}

	var blocked bool
	for i := range 20 {
		if post("gloas-invented-"+strconv.Itoa(i)).status == http.StatusTooManyRequests {
			blocked = true
			break
		}
	}
	if !blocked {
		t.Fatal("a stream of invented bearer tokens from one address was never cut off")
	}

	if still := post("gloas-invented-past-the-budget"); still.status != http.StatusTooManyRequests {
		t.Errorf("an unverified token from the blocked address = %d, want %d — the spray is no longer bounded",
			still.status, http.StatusTooManyRequests)
	}

	served := post(neighbor)
	if served.status == http.StatusTooManyRequests {
		t.Fatalf("a token this deployment had already verified was refused 429 for its neighbor's spending: %s", truncate(served.body))
	}
	if served.status != http.StatusOK {
		t.Fatalf("the neighbor's request during the block = %d, want %d: %s", served.status, http.StatusOK, truncate(served.body))
	}
}

// floodTokenPrefix marks the bearer tokens startHoldingFakeGitLab holds.
const floodTokenPrefix = "gloas-flood-"

// startHoldingFakeGitLab serves a GitLab that answers every token as a valid
// api credential and holds the identity request of each token carrying
// floodTokenPrefix until the test calls release. calls counts those held
// requests, which while the hold lasts are exactly the ones in flight: none of
// them can finish before the release.
func startHoldingFakeGitLab(t *testing.T) (gitlab *fakeGitLab, release func()) {
	t.Helper()

	var held atomic.Int64
	gate := make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"17.0.0","revision":"abcdef"}`))
	})
	mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), floodTokenPrefix) {
			held.Add(1)
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":1,"username":"flooded"}`))
	})
	mux.HandleFunc("/api/v4/personal_access_tokens/self", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":1,"scopes":["api"],"active":true}`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})

	srv := httptest.NewServer(mux)
	// Registered after the close, so it runs first: a request still held when
	// the test ends is let go before the server waits for it.
	t.Cleanup(srv.Close)
	t.Cleanup(release)

	return &fakeGitLab{url: srv.URL, calls: func() int { return int(held.Load()) }}, release
}

// postBearer is one tools/list carrying token, forwarded for client by the
// trusted proxy the flood test runs behind, for a goroutine: it never touches
// a *testing.T, and a failure to make the call at all is its error.
func postBearer(ctx context.Context, srv *server, client, token string) (response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.baseURL+"/mcp", strings.NewReader(toolsListBody))
	if err != nil {
		return response{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", acceptHeader)
	req.Header.Set("MCP-Protocol-Version", protocolVersion)
	req.Header.Set("Mcp-Method", "tools/list")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Forwarded-For", client)
	resp, err := srv.httpClient().Do(req)
	if err != nil {
		return response{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return response{status: resp.StatusCode, header: resp.Header, body: string(raw)}, err
}

// floodAnswer is what one flood request met, or why it could not be made.
type floodAnswer struct {
	resp response
	err  error
}

// floodClient is the forwarded address flood request i arrives from: one
// address per token, the shape of a flood spread over many sources, which the
// per-address budgets cannot see as one.
func floodClient(i int) string {
	return "198.51.100." + strconv.Itoa(i+1)
}

// floodVerifications sends n tools/list requests at once, each carrying a
// distinct token startHoldingFakeGitLab holds and each forwarded for an
// address of its own, and returns where their answers arrive. The context is
// read here, on the test goroutine, so the goroutines touch no *testing.T.
func floodVerifications(t *testing.T, srv *server, n int) <-chan floodAnswer {
	t.Helper()
	ctx := t.Context()
	answers := make(chan floodAnswer, n)
	for i := range n {
		go func() {
			resp, err := postBearer(ctx, srv, floodClient(i), floodTokenPrefix+strconv.Itoa(i))
			answers <- floodAnswer{resp, err}
		}()
	}
	return answers
}

// nextFloodAnswer is the next answer of the flood, failing the test when the
// request could not be made or when nothing answers within a minute.
func nextFloodAnswer(t *testing.T, answers <-chan floodAnswer) response {
	t.Helper()
	select {
	case got := <-answers:
		if got.err != nil {
			t.Fatalf("a flood request could not be made: %v", got.err)
		}
		return got.resp
	case <-time.After(time.Minute):
		t.Fatal("no answer from the flood within a minute")
		return response{}
	}
}

// assertVerificationSaturated checks the refusal of a request that waited in
// vain for a verification slot: 503 -50300 with the fixed Retry-After, no
// challenge, and the words a verification with no verdict is always answered
// with, so the refusal says nothing a caller could not infer from being
// refused at all.
func assertVerificationSaturated(t *testing.T, got response) {
	t.Helper()
	if got.status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", got.status, truncate(got.body))
	}
	if retry := got.header.Get("Retry-After"); retry != "30" {
		t.Errorf("Retry-After = %q, want 30", retry)
	}
	if challenge := got.header.Get("WWW-Authenticate"); challenge != "" {
		t.Errorf("a refusal nobody judged challenged the client to reauthorize: %q", challenge)
	}
	for _, want := range []string{"-50300", "GitLab could not verify this token right now.", "has not been rejected"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got.body, want) {
				t.Errorf("body lacks %q: %s", want, truncate(got.body))
			}
		})
	}
}

// TestOAuth_VerificationFlood_IsBoundedAndChargesNothing pins issue 950's
// verification ceiling (register row ADM-014) against the binary.
//
// Twenty distinct tokens arrive at once, each forwarded by a trusted proxy for
// an address of its own, against an instance that holds each identity request.
// That is the distributed shape the per-address budgets cannot see as one.
// Sixteen reach GitLab, which is the ceiling, and no more arrive while they
// are held. The other four wait out their five seconds and are answered 503
// -50300 with Retry-After, in the words a verification with no verdict is
// always answered with, so the wording adds nothing to what being refused
// tells a caller. None of that is charged: the per-address and
// distinct-credential budgets both block on their first charge here, and a
// new token from every address of the flood is still served afterwards. The
// operator reads the cause in one throttled log line that names no token.
//
// A credential the deployment already holds is served while every slot is
// taken, because the identity cache is read before a slot is asked for.
func TestOAuth_VerificationFlood_IsBoundedAndChargesNothing(t *testing.T) {
	const slots, excess = 16, 4
	gitlab, release := startHoldingFakeGitLab(t)
	srv := oauthServer(t, gitlab.url,
		"--auth-failure-limit=1", "--auth-distinct-token-limit=1",
		"--trusted-proxy-header=X-Forwarded-For", "--trusted-proxies=127.0.0.1,::1")

	if warm := srv.do(t, mcpPOST(map[string]string{"Authorization": "Bearer gloas-in-service"})); warm.status != http.StatusOK {
		t.Fatalf("the credential in service = %d before the flood, want 200: %s", warm.status, truncate(warm.body))
	}

	answers := floodVerifications(t, srv, slots+excess)

	// Nothing held can answer before the release, so the first answers are
	// the refused excess.
	refused := make([]response, 0, excess)
	for range excess {
		refused = append(refused, nextFloodAnswer(t, answers))
	}
	if got := gitlab.calls(); got != slots {
		t.Errorf("%d identity requests reached GitLab while every slot was held, want the ceiling, %d", got, slots)
	}

	inService := srv.do(t, mcpPOST(map[string]string{"Authorization": "Bearer gloas-in-service"}))
	if inService.status != http.StatusOK {
		t.Errorf("the credential in service = %d while every slot was held, want 200 from the cache: %s",
			inService.status, truncate(inService.body))
	}

	release()
	for range slots {
		if got := nextFloodAnswer(t, answers); got.status != http.StatusOK {
			t.Errorf("a held token = %d once released, want 200: %s", got.status, truncate(got.body))
		}
	}

	for i, got := range refused {
		t.Run("refused "+strconv.Itoa(i), func(t *testing.T) {
			assertVerificationSaturated(t, got)
		})
	}

	for i := range slots + excess {
		t.Run("a new token from "+floodClient(i), func(t *testing.T) {
			after, err := postBearer(t.Context(), srv, floodClient(i), "gloas-after-the-flood-"+strconv.Itoa(i))
			if err != nil {
				t.Fatalf("the request could not be made: %v", err)
			}
			if after.status != http.StatusOK {
				t.Errorf("a new token after the flood = %d, want 200: a refusal nobody judged was charged to the address: %s",
					after.status, truncate(after.body))
			}
		})
	}

	logs := srv.logs()
	if lines := strings.Count(logs, "token verification refused: every verification slot stayed busy"); lines != 1 {
		t.Errorf("%d saturation lines logged for %d refusals, want one: the line is throttled", lines, excess)
	}
	if strings.Contains(logs, floodTokenPrefix) {
		t.Error("the log names a flood token; the saturation line carries the cause and nothing about the caller")
	}
}

// TestOAuth_PathCarryingPublicURLIsSelfConsistent pins discovery for a
// deployment whose resource identifier carries a path — the shape a server
// mounted behind a prefix actually has, and the one the suite never exercised
// because every other case here uses the bare origin.
//
// RFC 9728 §3.3 tells a client to discard metadata whose `resource` value is not
// identical to the URL it used, so the three things a client sees must agree:
// the metadata URL named in the challenge, the path that URL is served on, and
// the `resource` inside the document. If they drift, the official Go SDK falls
// back to treating the MCP host itself as the authorization server and opens a
// metadata URL that does not exist — a failure that looks like a broken
// authorization server rather than a misconfigured identifier.
func TestOAuth_PathCarryingPublicURLIsSelfConsistent(t *testing.T) {
	gitlab := startFakeGitLab(t, http.StatusUnauthorized, "")
	srv := startServer(t, nil,
		"--gitlab-url="+gitlab.url,
		"--auth-mode=oauth",
		"--public-url=https://mcp.example.com/gitlab",
	)

	got := srv.do(t, mcpPOST(nil))
	if got.status != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", got.status)
	}

	challenge := got.header.Get("WWW-Authenticate")
	const wantMetadata = "https://mcp.example.com/.well-known/oauth-protected-resource/gitlab"
	if !strings.Contains(challenge, `resource_metadata="`+wantMetadata+`"`) {
		t.Fatalf("challenge %q does not point at %s — the well-known segment goes between host and path", challenge, wantMetadata)
	}

	// The document must be served on the path the challenge named, and must
	// claim exactly the identifier the deployment was started with.
	doc := srv.do(t, request{method: http.MethodGet, path: "/.well-known/oauth-protected-resource/gitlab"})
	if doc.status != http.StatusOK {
		t.Fatalf("metadata status = %d, want 200 — the challenge points at a path that is not served", doc.status)
	}

	var metadata struct {
		Resource string `json:"resource"`
	}
	if err := json.Unmarshal([]byte(doc.body), &metadata); err != nil {
		t.Fatalf("decode metadata: %v", err)
	}
	if metadata.Resource != "https://mcp.example.com/gitlab" {
		t.Errorf("resource = %q, want the --public-url value; a client comparing the two discards this document", metadata.Resource)
	}
}

// TestOAuth_ResourceDocumentationIsOperatorConfigurable pins that
// --resource-documentation reaches the RFC 9728 metadata document.
//
// The plumbing existed end to end — a config field, a parameter on
// NewProtectedResourceHandler, a default — with no flag registering it, so the
// field was always empty and the documented flag did not exist. Passing it
// would have killed the process with "flag provided but not defined", which is
// what makes starting the real binary the test that matters here.
//
// It exists because the default points at this project's own OAuth setup guide,
// and an operator running their own OAuth application needs to point clients at
// a page describing *their* client ID and redirect URIs.
func TestOAuth_ResourceDocumentationIsOperatorConfigurable(t *testing.T) {
	const ownGuide = "https://example.com/our-own-oauth-app"

	gitlab := startFakeGitLab(t, http.StatusUnauthorized, "")

	t.Run("the operator's page is published", func(t *testing.T) {
		srv := startServer(t, nil,
			"--gitlab-url="+gitlab.url,
			"--auth-mode=oauth",
			"--public-url="+publicURL,
			"--resource-documentation="+ownGuide,
		)
		got := srv.do(t, request{method: http.MethodGet, path: "/.well-known/oauth-protected-resource"})
		if got.status != http.StatusOK {
			t.Fatalf("metadata status = %d, want %d: %s", got.status, http.StatusOK, got.body)
		}
		if !strings.Contains(got.body, ownGuide) {
			t.Errorf("resource_documentation did not carry the operator's page: %s", got.body)
		}
	})

	t.Run("omitting it keeps this project's guide", func(t *testing.T) {
		srv := startServer(t, nil,
			"--gitlab-url="+gitlab.url,
			"--auth-mode=oauth",
			"--public-url="+publicURL,
		)
		got := srv.do(t, request{method: http.MethodGet, path: "/.well-known/oauth-protected-resource"})
		if got.status != http.StatusOK {
			t.Fatalf("metadata status = %d, want %d: %s", got.status, http.StatusOK, got.body)
		}
		if !strings.Contains(got.body, "resource_documentation") {
			t.Errorf("no resource_documentation published at all: %s", got.body)
		}
		if strings.Contains(got.body, ownGuide) {
			t.Errorf("an unset flag published the test's value: %s", got.body)
		}
	})
}

// startApplicationFakeGitLab serves a GitLab whose /oauth/token/info names the
// OAuth application each bearer was minted for, which is the only recipient
// signal the instance offers: GitLab publishes no resource_indicators_supported,
// so the "or otherwise verify that they are the intended recipient" alternative
// the specification allows is a comparison against that uid (ADR-0019).
//
// The PAT endpoint answers 404 on purpose. A PAT answer ends introspection
// before the OAuth endpoint is asked, and the OAuth endpoint is the one that
// names the application. A token the map does not know is refused everywhere.
func startApplicationFakeGitLab(t *testing.T, applicationFor map[string]string) *fakeGitLab {
	t.Helper()

	var mu sync.Mutex
	calls := 0

	bearer := func(r *http.Request) string {
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		return token
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"17.0.0","revision":"abcdef"}`))
	})
	mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		if _, known := applicationFor[bearer(r)]; !known {
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":1,"username":"pinned"}`))
	})
	mux.HandleFunc("/api/v4/personal_access_tokens/self", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/oauth/token/info", func(w http.ResponseWriter, r *http.Request) {
		uid, known := applicationFor[bearer(r)]
		if !known {
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"scope":["api"],"expires_in":7200,"application":{"uid":%q}}`, uid)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return &fakeGitLab{
		url: srv.URL,
		calls: func() int {
			mu.Lock()
			defer mu.Unlock()
			return calls
		},
	}
}

// TestOAuth_RecipientRefusalNamesTheDocumentationPage pins the refusal a pinned
// deployment gives a token from another OAuth application, on the wire.
//
// It is the one refusal whose remedy is not in the protocol. A missing
// credential says authorize, an invalid token says reauthorize, a missing scope
// names the scope; this one says "obtain a token from the application the
// operator published", and which application that is lives on the page the
// metadata document publishes as resource_documentation. RFC 6750's error_uri
// is the parameter for exactly that, and the challenge now carries it, so the
// holder is not sent to fetch a document to find a page.
//
// The page in the challenge is read out of the document rather than written
// down here: the two are the same page or the challenge is a lie, and that is
// the property under test. The refusal must also stay repeatable, because a
// refusal that charged the address would let one misconfigured client lock a
// shared address out for everybody holding a credential this deployment does
// admit.
func TestOAuth_RecipientRefusalNamesTheDocumentationPage(t *testing.T) {
	const ours, theirs = "5a4f1c0e-ours", "9b8e7d6c-theirs"
	gitlab := startApplicationFakeGitLab(t, map[string]string{
		"gloas-ours":   ours,
		"gloas-theirs": theirs,
	})

	deployments := []struct {
		name string
		// page is what the operator named, or "" for the project default.
		page string
	}{
		{name: "the operator's own page", page: "https://example.com/our-oauth-app"},
		{name: "the project page when none is named", page: ""},
	}

	for _, deployment := range deployments {
		t.Run(deployment.name, func(t *testing.T) {
			flags := []string{"--oauth-client-uid=" + ours}
			if deployment.page != "" {
				flags = append(flags, "--resource-documentation="+deployment.page)
			}
			srv := oauthServer(t, gitlab.url, flags...)

			page := publishedResourceDocumentation(t, srv)
			if deployment.page != "" && page != deployment.page {
				t.Fatalf("resource_documentation = %q, want the operator's %q", page, deployment.page)
			}

			t.Run("a token from another application is refused with the page", func(t *testing.T) {
				assertRecipientRefusal(t, srv, "gloas-theirs", page)
			})
			t.Run("a token from the pinned application is admitted", func(t *testing.T) {
				assertTokenAdmitted(t, srv, "gloas-ours")
			})
			t.Run("the refusal costs the address nothing", func(t *testing.T) {
				assertRefusalIsFree(t, srv, "gloas-theirs")
			})
		})
	}
}

// publishedResourceDocumentation reads the page the metadata document names,
// which is the page a recipient refusal must name too.
func publishedResourceDocumentation(t *testing.T, srv *server) string {
	t.Helper()

	got := srv.do(t, request{method: http.MethodGet, path: metadataBasePath})
	if got.status != http.StatusOK {
		t.Fatalf("metadata status = %d, want 200: %s", got.status, got.body)
	}
	var document struct {
		ResourceDocumentation string `json:"resource_documentation"`
	}
	if err := json.Unmarshal([]byte(got.body), &document); err != nil {
		t.Fatalf("metadata is not JSON: %v", err)
	}
	if document.ResourceDocumentation == "" {
		t.Fatal("the document publishes no resource_documentation, so there is no page for the challenge to name")
	}
	return document.ResourceDocumentation
}

// assertRecipientRefusal checks the 401 a pinned deployment gives a token from
// another application: the RFC 6750 code, the error_uri naming page, and a
// message that says what is true rather than that GitLab rejected the token.
func assertRecipientRefusal(t *testing.T, srv *server, token, page string) {
	t.Helper()

	got := srv.do(t, mcpPOST(map[string]string{"Authorization": "Bearer " + token}))
	if got.status != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401: %s", got.status, got.body)
	}
	challenge := got.header.Get("WWW-Authenticate")
	if !strings.Contains(challenge, `error="invalid_token"`) {
		t.Errorf("challenge %q lacks the RFC 6750 error code", challenge)
	}
	if !strings.Contains(challenge, `error_uri="`+page+`"`) {
		t.Errorf("challenge %q does not name the page the document publishes, %q", challenge, page)
	}
	if !strings.Contains(got.body, "not issued to an OAuth application") {
		t.Errorf("the refusal must say what is actually wrong; got: %s", got.body)
	}
	if strings.Contains(got.body, "expired") || strings.Contains(challenge, "expired") {
		t.Error("the refusal claims GitLab rejected the token; it did not, and reauthorizing returns the same one")
	}
}

// assertTokenAdmitted checks that a token reaches tools/list, which is what
// admission means: not merely that the door opened.
func assertTokenAdmitted(t *testing.T, srv *server, token string) {
	t.Helper()

	got := srv.do(t, mcpPOST(map[string]string{"Authorization": "Bearer " + token}))
	if got.status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", got.status, got.body)
	}
	if !strings.Contains(got.body, `"tools"`) {
		t.Errorf("an admitted token must reach tools/list; body: %s", truncate(got.body))
	}
}

// assertRefusalIsFree repeats a refusal past the authentication-failure budget
// and fails if the address is ever locked out. A refusal that charged the
// budget would let one misconfigured client lock a shared address out for
// everybody holding a credential the deployment does admit.
func assertRefusalIsFree(t *testing.T, srv *server, token string) {
	t.Helper()

	for attempt := range 12 {
		got := srv.do(t, mcpPOST(map[string]string{"Authorization": "Bearer " + token}))
		if got.status == http.StatusTooManyRequests {
			t.Fatalf("attempt %d was rate limited: a genuine token from another application was charged against the address", attempt+1)
		}
		if got.status != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status = %d, want 401", attempt+1, got.status)
		}
	}
}

// TestOAuth_PublishedAuthorizationServerIsTheCanonicalIssuer pins the string
// clients read out of authorization_servers.
//
// A client builds the authorization-server metadata URL from that value and
// then, per the discovery page, checks that the document's issuer "MUST be
// identical to the issuer identifier used to construct the well-known URL",
// discarding the metadata otherwise. GitLab's issuer is the canonical form of
// the instance URL: lowercase host, no default port, no trailing slash, the
// relative root kept. Whatever spelling the operator typed, that is what has
// to be published, or every client's discovery fails against a document that
// is perfectly correct.
func TestOAuth_PublishedAuthorizationServerIsTheCanonicalIssuer(t *testing.T) {
	tests := []struct {
		name       string
		configured string
		want       string
	}{
		{name: "case, default port and trailing slash are canonicalized", configured: "https://GitLab.Example.com:443/", want: "https://gitlab.example.com"},
		{name: "a relative URL root is kept, since it is part of the issuer", configured: "https://gitlab.example.com/gitlab/", want: "https://gitlab.example.com/gitlab"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := startServer(t, nil,
				"--auth-mode=oauth",
				"--gitlab-url="+tt.configured,
				"--public-url="+publicURL,
			)

			got := srv.do(t, request{method: http.MethodGet, path: metadataBasePath})
			if got.status != http.StatusOK {
				t.Fatalf("metadata status = %d, want 200: %s", got.status, got.body)
			}
			var document struct {
				AuthorizationServers []string `json:"authorization_servers"`
			}
			if err := json.Unmarshal([]byte(got.body), &document); err != nil {
				t.Fatalf("metadata is not JSON: %v", err)
			}
			if !slices.Equal(document.AuthorizationServers, []string{tt.want}) {
				t.Errorf("authorization_servers = %v, want [%q]: a client compares this against the issuer GitLab publishes", document.AuthorizationServers, tt.want)
			}
		})
	}
}

// TestOAuth_RefusesToStartWithNoAuthorizationServerToPublish pins the
// discovery page's requirement that the metadata document "MUST include the
// authorization_servers field containing at least one authorization server".
//
// --allow-any-gitlab-url publishes no instance, which in legacy mode is a
// choice about who selects the instance. In oauth mode it would be a document
// naming nowhere to authorize, so the combination is refused before anything
// listens rather than served as an empty list.
func TestOAuth_RefusesToStartWithNoAuthorizationServerToPublish(t *testing.T) {
	out, err := runServerExpectingExit(t, serverBinary(t),
		"--http", "--http-addr=127.0.0.1:"+itoa(freePort(t)),
		"--auth-mode=oauth",
		"--allow-any-gitlab-url",
		"--public-url="+publicURL,
	)

	if err == nil {
		t.Fatalf("oauth mode started with no authorization server to publish; output:\n%s", out)
	}
	if !strings.Contains(out, "--gitlab-url") {
		t.Errorf("the startup error should say what is missing; got:\n%s", out)
	}
}

// TestOAuth_SkipTLSVerifyScope verifies where oauth mode will and will not
// forward bearer tokens over a connection whose certificate is unchecked.
//
// oauth mode already refuses an http instance, because "bearer tokens are
// forwarded to the instance on every call, and http would transmit them in
// cleartext". An https instance with verification disabled has the same
// property: any host that can answer for the address collects a live
// credential. OAuth 2.1 section 7.1.3.2 states it directly, and in the upstream
// leg this server is the client it addresses.
//
// Loopback keeps the exemption, for the same reason cleartext does: the
// credential does not leave the host. That case is here too, because a rule
// that refused it would break local development and no refusal test would
// notice.
func TestOAuth_SkipTLSVerifyScope(t *testing.T) {
	bin := serverBinary(t)

	tests := []struct {
		name       string
		gitlabURL  string
		wantRefuse bool
		wantInOut  []string
	}{
		{
			name:       "a remote instance is refused",
			gitlabURL:  "https://gitlab.example.com",
			wantRefuse: true,
			wantInOut:  []string{"skip-tls-verify", "SSL_CERT_FILE"},
		},
		{
			name:       "one unverified instance among several is enough",
			gitlabURL:  "https://localhost:8443,https://gitlab.example.com",
			wantRefuse: true,
			wantInOut:  []string{"a --gitlab-url that is not loopback"},
		},
		{
			name:       "a loopback instance keeps the exemption",
			gitlabURL:  "https://localhost:8443",
			wantRefuse: false,
		},
		{
			name:       "127.0.0.1 is loopback too",
			gitlabURL:  "https://127.0.0.1:8443",
			wantRefuse: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The listen address belongs to whichever harness starts the
			// process: startServer assigns and polls its own, so passing one
			// here would leave it polling a port nothing is bound to.
			authArgs := []string{
				"--auth-mode=oauth",
				"--public-url=" + publicURL,
				"--gitlab-url=" + tt.gitlabURL,
				"--skip-tls-verify",
			}

			if !tt.wantRefuse {
				// A loopback instance must get past validation. The server is
				// then started for real, so serving /health is the assertion:
				// nothing behind the URL needs to exist for that.
				srv := startServer(t, nil, authArgs...)
				got := srv.do(t, request{method: http.MethodGet, path: "/health"})
				if got.status != http.StatusOK {
					t.Fatalf("a loopback instance was refused: /health = %d %s", got.status, got.body)
				}
				return
			}

			args := append([]string{"--http", "--http-addr=127.0.0.1:" + itoa(freePort(t))}, authArgs...)
			out, err := runServerExpectingExit(t, bin, args...)
			if err == nil {
				t.Fatal("oauth mode started with certificate verification disabled")
			}
			for _, want := range tt.wantInOut {
				if !strings.Contains(out, want) {
					t.Errorf("the startup error should mention %q; got:\n%s", want, out)
				}
			}
		})
	}
}

// slowGitLabStep is how long the stand-in of [startSlowFakeGitLab] takes to
// answer the nth request (counted from 1) to one path.
type slowGitLabStep func(path string, nth int) time.Duration

// startSlowFakeGitLab is a GitLab that accepts the personal access token
// token with the api scope, answering each request after what step says, and
// records every request it answered with when, relative to its start.
// lastAnswer reports when the latest request to any of paths was answered,
// the zero time when none was.
func startSlowFakeGitLab(t *testing.T, token string, step slowGitLabStep) (gitlabURL string, requests func() []string, lastAnswer func(paths ...string) time.Time) {
	t.Helper()
	var (
		mu       sync.Mutex
		counts   = map[string]int{}
		log      []string
		answered = map[string]time.Time{}
		started  = time.Now()
	)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		counts[r.URL.Path]++
		nth := counts[r.URL.Path]
		mu.Unlock()
		select {
		case <-time.After(step(r.URL.Path, nth)):
		case <-r.Context().Done():
			return
		}
		mu.Lock()
		now := time.Now()
		answered[r.URL.Path] = now
		log = append(log, fmt.Sprintf("%5.1fs %s %s", now.Sub(started).Seconds(), r.Method, r.URL.Path))
		mu.Unlock()
		bearer, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v4/version":
			_, _ = w.Write([]byte(`{"version":"19.5.0","revision":"abcdef"}`))
		case bearer != token:
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		case r.URL.Path == "/api/v4/user":
			_, _ = w.Write([]byte(`{"id":1,"username":"slow"}`))
		case r.URL.Path == "/api/v4/personal_access_tokens/self":
			_, _ = w.Write([]byte(`{"id":3,"scopes":["api"],"active":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL, func() []string {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(log)
		}, func(paths ...string) time.Time {
			mu.Lock()
			defer mu.Unlock()
			var last time.Time
			for _, path := range paths {
				if at := answered[path]; at.After(last) {
					last = at
				}
			}
			return last
		}
}

// TestOAuth_FirstPOSTPastTheReadDeadline_IsReadOnceTheEntryIsBuilt holds
// issue 1821 against the real binary. The listener's read deadline, 30
// seconds, is counted from when the request starts being read; in oauth mode
// the token is verified and its pool entry built before the SDK reads the
// body, and together they can take longer than that. The server holds the
// deadline while it waits on GitLab and starts it again when it reads the
// body, so a first POST whose body is still arriving after 30 seconds is read
// whole.
//
// The stand-in GitLab takes about 32 seconds over the verification and the
// build, each request at least two seconds inside its own clock (ten seconds
// for a verification request, five for the credential probe and the user
// behind the credential, ten for what the build asks after the probe), and the
// client sends the second half of its body only once 31 seconds have passed,
// after the deadline the listener set. What makes the case is the build
// outlasting that deadline, so the test checks when the stand-in answered the
// build's last request rather than how long the exchange took, which the late
// tail alone makes longer than 31 seconds.
//
// Parallel, because it spends its 32 seconds waiting on its own server and
// stand-in, and would otherwise add them to the module's run.
func TestOAuth_FirstPOSTPastTheReadDeadline_IsReadOnceTheEntryIsBuilt(t *testing.T) {
	t.Parallel()
	const token = "glpat-slow-build"
	gitlabURL, requests, lastAnswer := startSlowFakeGitLab(t, token, func(path string, nth int) time.Duration {
		switch {
		// The verification before the gate: GET /user, then the token's own
		// description, ten seconds each.
		case path == "/api/v4/user" && nth == 1, path == "/api/v4/personal_access_tokens/self":
			return 8 * time.Second
		// The build: the credential probe and the user behind the credential,
		// five seconds each, and the tier's namespace read, inside the ten
		// seconds of what the build asks after the probe.
		case path == "/api/v4/user":
			return 4 * time.Second
		case path == "/api/v4/namespaces":
			return 8 * time.Second
		default:
			return 0
		}
	})
	srv := oauthServer(t, gitlabURL)

	head := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{` +
		`"io.modelcontextprotocol/protocolVersion":"` + protocolVersion + `",` +
		`"io.modelcontextprotocol/clientCapabilities":{},"padding":"`
	tail := strings.Repeat("a", 16<<10) + `"}}}`
	body, writer := io.Pipe()
	go func() {
		if _, err := io.WriteString(writer, head); err != nil {
			writer.CloseWithError(err)
			return
		}
		select {
		case <-time.After(31 * time.Second):
		case <-t.Context().Done():
			writer.CloseWithError(t.Context().Err())
			return
		}
		_, err := io.WriteString(writer, tail)
		writer.CloseWithError(err)
	}()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.baseURL+"/mcp", body)
	if err != nil {
		t.Fatalf("building the request: %v", err)
	}
	req.ContentLength = int64(len(head) + len(tail))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", acceptHeader)
	req.Header.Set("MCP-Protocol-Version", protocolVersion)
	req.Header.Set("Mcp-Method", "tools/list")
	req.Header.Set("Authorization", "Bearer "+token)

	started := time.Now()
	resp, err := srv.httpClient().Do(req)
	if err != nil {
		t.Fatalf("POST: %v\nGitLab answered:\n%s", err, strings.Join(requests(), "\n"))
	}
	raw, err := io.ReadAll(resp.Body)
	if closeErr := resp.Body.Close(); err == nil {
		err = closeErr
	}
	elapsed := time.Since(started)
	t.Logf("answered after %s; GitLab answered:\n%s", elapsed.Round(100*time.Millisecond), strings.Join(requests(), "\n"))
	if err != nil {
		t.Fatalf("reading the answer: %v", err)
	}
	if built := lastAnswer("/api/v4/user", "/api/v4/namespaces").Sub(started); built < 30*time.Second {
		t.Fatalf("the stand-in answered the build's last request %s after the POST, inside the 30-second read deadline: the build did not outlast it, so the test proves nothing", built.Round(100*time.Millisecond))
	}
	var answer struct {
		Result struct {
			Tools []json.RawMessage `json:"tools"`
		} `json:"result"`
	}
	if resp.StatusCode != http.StatusOK ||
		json.Unmarshal([]byte(jsonRPCPayload(t, string(raw))), &answer) != nil ||
		len(answer.Result.Tools) == 0 {
		t.Errorf("status %d, body %s; want 200 with the tool list, the body read after the entry was built", resp.StatusCode, truncate(string(raw)))
	}
}

// TestOAuth_PublicURLCarryingACredential_RefusesToStart holds the process to
// never publishing a credential written into --public-url. The metadata document
// and the challenge of every 401 repeat that URL to whoever asks, so a server
// that started would hand it out unauthenticated; the refusal leaves it out of
// the log too, by the flag and by the variable, whichever mode is configured.
func TestOAuth_PublicURLCarryingACredential_RefusesToStart(t *testing.T) {
	const token = "glpat-FAKEfakeFAKEfake-FAKEfake0001FA.01.0z1abcdef"

	for _, tt := range []struct {
		name, publicURL string
		args            []string
	}{
		{name: "a login", publicURL: "https://u:" + token + "@mcp.example.com", args: []string{"--auth-mode=oauth"}},
		{name: "a login in legacy mode", publicURL: "https://u:" + token + "@mcp.example.com"},
		{name: "a token pasted for the URL", publicURL: token, args: []string{"--auth-mode=oauth"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			args := append([]string{"--http", "--http-addr=127.0.0.1:0", "--gitlab-url=https://gitlab.example.com"}, tt.args...)
			byFlag, flagErr := runServerExpectingExit(t, serverBinary(t), append(slices.Clone(args), "--public-url="+tt.publicURL)...)
			byVariable, variableErr := runServerWithEnvExpectingExit(t, serverBinary(t),
				map[string]string{"GITLAB_MCP_PUBLIC_URL": tt.publicURL}, args...)
			if flagErr == nil || variableErr == nil {
				t.Errorf("the flag was refused with %v and the variable with %v, want both refused", flagErr, variableErr)
			}
			for _, out := range []string{byFlag, byVariable} {
				if !strings.Contains(out, "--public-url") || !strings.Contains(out, "value not shown") {
					t.Errorf("the refusal does not name --public-url and say its value is left out:\n%s", out)
				}
				if strings.Contains(out, "fake0001") {
					t.Errorf("the output holds the credential:\n%s", out)
				}
			}
		})
	}
}
