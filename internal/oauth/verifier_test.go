// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// verifier_test.go contains unit tests for the OAuth Bearer token verifier,
// covering cache hits, misses, TTL expiration, and GitLab API error handling.
package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tenancy"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/netfixture"
)

// writeJSON encodes v as a mock GitLab's answer. It runs on the handler's
// goroutine, so a failed write is reported with t.Errorf rather than ending
// the test there.
func writeJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Errorf("writing the mock's JSON answer: %v", err)
	}
}

// TestNewGitLabVerifier_ValidToken verifies that a successful GitLab /user
// response produces a TokenInfo with the expected UserID, username, and
// future expiration.
func TestNewGitLabVerifier_ValidToken(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/user" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer valid-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		writeJSON(t, w, gitlabUserResponse{ID: 42, Username: "testuser"})
	}))
	defer srv.Close()

	verifier := NewGitLabVerifier(srv.URL, false, 15*time.Minute, nil)
	info, err := verifier(context.Background(), "valid-token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if info.UserID != "42" {
		t.Errorf("UserID = %q, want %q", info.UserID, "42")
	}
	if got, ok := info.Extra["username"].(string); !ok || got != "testuser" {
		t.Errorf("Extra[username] = %v, want %q", info.Extra["username"], "testuser")
	}
	if info.Expiration.Before(time.Now()) {
		t.Error("Expiration should be in the future")
	}
}

// TestNewGitLabVerifier_AdmissionCarriesNoRawToken pins that the identity a
// verifier returns, and therefore the value the [TokenCache] holds for the
// TTL, contains the token nowhere.
//
// It did until this test existed: Extra["token"] carried the bearer in the
// clear "for downstream GitLab client creation", which nothing downstream ever
// read, while the package documentation promised the cache stored no raw token
// material. A digest key is worth nothing if the value beside it is the
// credential. The check walks every Extra value rather than one key, so the
// token cannot come back under another name.
func TestNewGitLabVerifier_AdmissionCarriesNoRawToken(t *testing.T) {
	t.Parallel()

	const token = "gloas-secret-material"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/user" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		writeJSON(t, w, gitlabUserResponse{ID: 42, Username: "testuser"})
	}))
	t.Cleanup(srv.Close)

	cache := NewTokenCache()
	verifier := NewGitLabVerifier(srv.URL, false, 15*time.Minute, cache)
	info, err := verifier(t.Context(), token, nil)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}

	cached, ok := cache.Get(srv.URL, token)
	if !ok {
		t.Fatal("the admission was not cached")
	}
	for name, subject := range map[string]*auth.TokenInfo{"returned": info, "cached": cached} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, present := subject.Extra["token"]; present {
				t.Error("Extra carries a \"token\" entry; the identity must not hold the credential it was verified with")
			}
			for key, value := range subject.Extra {
				if text, isString := value.(string); isString && strings.Contains(text, token) {
					t.Errorf("Extra[%q] = %q carries the raw token", key, text)
				}
			}
		})
	}
}

// TestNewGitLabVerifier_AdmissionCarriesTheInstanceItWasVerifiedAgainst pins
// the half of the tenant an OAuth admission used to drop (issue 953, F-28): a
// GitLab user id is unique only within one instance, and a deployment that
// publishes two of them admits user 7 of each, who are two people. The verifier
// knows which instance it asked, so the admission carries it under InstanceKey,
// in the identity it returns and in the one the cache holds for the next
// request, and the two published instances give the same token and the same
// user id two different admissions.
func TestNewGitLabVerifier_AdmissionCarriesTheInstanceItWasVerifiedAgainst(t *testing.T) {
	t.Parallel()

	seven := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/user" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":7,"username":"seven"}`))
	}
	first := httptest.NewServer(http.HandlerFunc(seven))
	t.Cleanup(first.Close)
	second := httptest.NewServer(http.HandlerFunc(seven))
	t.Cleanup(second.Close)

	cache := NewTokenCache()
	resolve := func(r *http.Request) (string, error) { return r.Header.Get("GITLAB-URL"), nil }
	verifier := NewGitLabVerifierFor(resolve, false, 15*time.Minute, cache)

	for _, instance := range []string{first.URL, second.URL} {
		t.Run(instance, func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
			r.Header.Set("GITLAB-URL", instance)
			info, err := verifier(t.Context(), "gloas-shared", r)
			if err != nil {
				t.Fatalf("verify against %s: %v", instance, err)
			}
			cached, ok := cache.Get(instance, "gloas-shared")
			if !ok {
				t.Fatalf("the admission against %s was not cached", instance)
			}
			for name, subject := range map[string]*auth.TokenInfo{"returned": info, "cached": cached} {
				t.Run(name, func(t *testing.T) {
					if subject.UserID != "7" {
						t.Errorf("UserID = %q, want 7", subject.UserID)
					}
					if got, _ := subject.Extra[InstanceKey].(string); got != instance {
						t.Errorf("Extra[%s] = %v, want %q, the instance the token was verified against", InstanceKey, subject.Extra[InstanceKey], instance)
					}
				})
			}
		})
	}
}

// TestNewGitLabVerifier_InvalidToken verifies that a 401 response from
// GitLab is translated into an error wrapping auth.ErrInvalidToken.
func TestNewGitLabVerifier_InvalidToken(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer srv.Close()

	verifier := NewGitLabVerifier(srv.URL, false, 15*time.Minute, nil)
	_, err := verifier(context.Background(), "bad-token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err == nil {
		t.Fatal("expected error for invalid token")
	}
	if !isErrInvalidToken(err) {
		t.Errorf("error should wrap auth.ErrInvalidToken, got: %v", err)
	}
}

// TestNewGitLabVerifier_ServerError verifies that a 5xx response surfaces
// a generic error and does NOT wrap auth.ErrInvalidToken.
func TestNewGitLabVerifier_ServerError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "internal error", http.StatusInternalServerError)
	}))
	defer srv.Close()

	verifier := NewGitLabVerifier(srv.URL, false, 15*time.Minute, nil)
	_, err := verifier(context.Background(), "some-token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err == nil {
		t.Fatal("expected error for 500 response")
	}
	if isErrInvalidToken(err) {
		t.Error("500 error should NOT wrap auth.ErrInvalidToken")
	}
}

// TestNewGitLabVerifier_NetworkError verifies that an instance that hangs up
// without answering returns a non-nil error.
func TestNewGitLabVerifier_NetworkError(t *testing.T) {
	t.Parallel()

	verifier := NewGitLabVerifier(netfixture.DeadEndpoint(t), false, 15*time.Minute, nil)
	_, err := verifier(context.Background(), "token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err == nil {
		t.Fatal("expected error for an instance that never answers")
	}
}

// TestNewGitLabVerifier_MalformedJSON verifies that a malformed JSON body
// from the GitLab /user endpoint produces a decoding error.
func TestNewGitLabVerifier_MalformedJSON(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{invalid-json`))
	}))
	defer srv.Close()

	verifier := NewGitLabVerifier(srv.URL, false, 15*time.Minute, nil)
	_, err := verifier(context.Background(), "token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err == nil {
		t.Fatal("expected error for malformed JSON")
	}
}

// TestNewGitLabVerifier_SkipTLSVerify verifies that skipTLS=true allows
// successful verification against an httptest TLS server with a self-signed
// certificate.
func TestNewGitLabVerifier_SkipTLSVerify(t *testing.T) {
	t.Parallel()

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		writeJSON(t, w, gitlabUserResponse{ID: 7, Username: "tlsuser"})
	}))
	defer srv.Close()

	verifier := NewGitLabVerifier(srv.URL, true, 10*time.Minute, nil)
	info, err := verifier(context.Background(), "tls-token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("unexpected error with skipTLS=true: %v", err)
	}
	if info.UserID != "7" {
		t.Errorf("UserID = %q, want %q", info.UserID, "7")
	}
}

// TestNewGitLabVerifier_CacheHit verifies that a second verification for
// the same token within the TTL window is served from the cache without
// calling the GitLab API again.
func TestNewGitLabVerifier_CacheHit(t *testing.T) {
	t.Parallel()

	var apiCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Scope introspection probes other paths; the cache assertion is
		// about identity verification, so only /api/v4/user is counted and
		// the probes answer 404 (introspection unavailable).
		if r.URL.Path != "/api/v4/user" {
			http.NotFound(w, r)
			return
		}
		apiCalls++
		w.Header().Set("Content-Type", "application/json")
		writeJSON(t, w, gitlabUserResponse{ID: 1, Username: "cached"})
	}))
	defer srv.Close()

	cache := NewTokenCache()
	verifier := NewGitLabVerifier(srv.URL, false, 15*time.Minute, cache)

	info1, err := verifier(context.Background(), "my-token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("first call: %v", err)
	}
	if apiCalls != 1 {
		t.Fatalf("expected 1 API call after first call, got %d", apiCalls)
	}

	info2, err := verifier(context.Background(), "my-token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if apiCalls != 1 {
		t.Errorf("expected still 1 API call (cache hit), got %d", apiCalls)
	}
	if info2.UserID != info1.UserID {
		t.Errorf("cached UserID %q != original %q", info2.UserID, info1.UserID)
	}
}

// TestNewGitLabVerifier_CacheExpiry verifies that once the cached entry's
// TTL elapses, the next verification triggers a fresh call to the GitLab
// API.
func TestNewGitLabVerifier_CacheExpiry(t *testing.T) {
	t.Parallel()

	var apiCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/user" {
			http.NotFound(w, r)
			return
		}
		apiCalls++
		w.Header().Set("Content-Type", "application/json")
		writeJSON(t, w, gitlabUserResponse{ID: 2, Username: "expiry"})
	}))
	defer srv.Close()

	cache := NewTokenCache()
	verifier := NewGitLabVerifier(srv.URL, false, 1*time.Millisecond, cache)

	_, err := verifier(context.Background(), "exp-token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("first call: %v", err)
	}

	time.Sleep(5 * time.Millisecond)

	_, err = verifier(context.Background(), "exp-token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if apiCalls != 2 {
		t.Errorf("expected 2 API calls after expiry, got %d", apiCalls)
	}
}

// TestNewGitLabVerifier_CacheInvalidationOnError verifies that when a
// revoked token is re-validated and returns 401, the cache entry is
// removed and the error wraps auth.ErrInvalidToken.
func TestNewGitLabVerifier_CacheInvalidationOnError(t *testing.T) {
	t.Parallel()

	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		callCount++
		if callCount == 1 {
			w.Header().Set("Content-Type", "application/json")
			writeJSON(t, w, gitlabUserResponse{ID: 3, Username: "inv"})
			return
		}
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer srv.Close()

	cache := NewTokenCache()
	verifier := NewGitLabVerifier(srv.URL, false, 1*time.Hour, cache)

	_, err := verifier(context.Background(), "inv-token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("first call: %v", err)
	}

	// Expire the cached entry to force re-validation against the now-401 server
	cache.Delete(srv.URL, "inv-token")

	_, err = verifier(context.Background(), "inv-token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err == nil {
		t.Fatal("expected error on revoked token")
	}
	if !isErrInvalidToken(err) {
		t.Errorf("expected auth.ErrInvalidToken, got: %v", err)
	}

	if _, ok := cache.Get(srv.URL, "inv-token"); ok {
		t.Error("cache should not contain invalidated token")
	}
}

// TestNewGitLabVerifier_CacheDifferentTokens verifies that different
// tokens are cached under separate keys and subsequent lookups hit the
// cache without additional API calls.
func TestNewGitLabVerifier_CacheDifferentTokens(t *testing.T) {
	t.Parallel()

	var apiCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/user" {
			http.NotFound(w, r)
			return
		}
		apiCalls++
		id := apiCalls
		w.Header().Set("Content-Type", "application/json")
		writeJSON(t, w, gitlabUserResponse{ID: id, Username: fmt.Sprintf("user%d", id)})
	}))
	defer srv.Close()

	cache := NewTokenCache()
	verifier := NewGitLabVerifier(srv.URL, false, 15*time.Minute, cache)

	info1, err := verifier(context.Background(), "token-a", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("token-a: %v", err)
	}
	info2, err := verifier(context.Background(), "token-b", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("token-b: %v", err)
	}
	if apiCalls != 2 {
		t.Fatalf("expected 2 API calls for different tokens, got %d", apiCalls)
	}
	if info1.UserID == info2.UserID {
		t.Error("different tokens should map to different users")
	}

	// Re-fetch both: should be cache hits
	_, _ = verifier(context.Background(), "token-a", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	_, _ = verifier(context.Background(), "token-b", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if apiCalls != 2 {
		t.Errorf("expected still 2 API calls after cache hits, got %d", apiCalls)
	}
}

// TestNewGitLabVerifier_InvalidURL verifies that a malformed base URL
// (containing a control character) causes request construction to fail.
func TestNewGitLabVerifier_InvalidURL(t *testing.T) {
	t.Parallel()

	// Control character in URL makes NewRequestWithContext fail
	verifier := NewGitLabVerifier("http://invalid\x00url", false, 15*time.Minute, nil)
	_, err := verifier(context.Background(), "token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err == nil {
		t.Fatal("expected error for invalid URL")
	}
}

// TestNewGitLabVerifier_NetworkErrorWithCache verifies that once a cached
// identity has left the cache, a re-verification against an instance that has
// stopped answering fails rather than admitting the token, and leaves nothing
// in the cache: the failure is not remembered as an identity.
//
// The entry is deleted by hand, standing in for its expiry, since the verifier
// answers a cached identity without asking the instance at all. The instance
// is a [netfixture.StoppableServer], which answers the first verification and
// then hangs up while keeping its port: the verifier is bound to that URL and
// the cache is keyed on it, so a closed httptest server's freed port, given to
// a listener that answered, could have admitted the token again.
func TestNewGitLabVerifier_NetworkErrorWithCache(t *testing.T) {
	t.Parallel()

	srv := netfixture.NewStoppableServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		writeJSON(t, w, gitlabUserResponse{ID: 10, Username: "net"})
	}))

	cache := NewTokenCache()
	verifier := NewGitLabVerifier(srv.URL, false, 15*time.Minute, cache)

	_, err := verifier(context.Background(), "net-token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("first call: %v", err)
	}
	if _, ok := cache.Get(srv.URL, "net-token"); !ok {
		t.Fatal("token should be cached after successful call")
	}

	srv.Stop()

	cache.Delete(srv.URL, "net-token")
	_, err = verifier(context.Background(), "net-token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err == nil {
		t.Fatal("expected error for an instance that stopped answering")
	}

	if _, ok := cache.Get(srv.URL, "net-token"); ok {
		t.Error("a failed re-verification left an entry in the cache")
	}
}

// TestNewGitLabVerifier_ServerErrorWithCache verifies that a 5xx response
// during re-validation removes the cached entry and surfaces a non-invalid
// token error.
func TestNewGitLabVerifier_ServerErrorWithCache(t *testing.T) {
	t.Parallel()

	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		callCount++
		if callCount == 1 {
			w.Header().Set("Content-Type", "application/json")
			writeJSON(t, w, gitlabUserResponse{ID: 11, Username: "srv"})
			return
		}
		http.Error(w, "internal error", http.StatusInternalServerError)
	}))
	defer srv.Close()

	cache := NewTokenCache()
	verifier := NewGitLabVerifier(srv.URL, false, 1*time.Hour, cache)

	_, err := verifier(context.Background(), "srv-token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("first call: %v", err)
	}

	cache.Delete(srv.URL, "srv-token")

	_, err = verifier(context.Background(), "srv-token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err == nil {
		t.Fatal("expected error for 500 response")
	}
	if isErrInvalidToken(err) {
		t.Error("500 error should NOT wrap auth.ErrInvalidToken")
	}
	if _, ok := cache.Get(srv.URL, "srv-token"); ok {
		t.Error("cache entry should be deleted after server error")
	}
}

// TestNewGitLabVerifier_Forbidden verifies that a 403 response returns an
// error wrapping auth.ErrInvalidToken.
func TestNewGitLabVerifier_Forbidden(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer srv.Close()

	verifier := NewGitLabVerifier(srv.URL, false, 15*time.Minute, nil)
	_, err := verifier(context.Background(), "forbidden-token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err == nil {
		t.Fatal("expected error for 403 response")
	}
	if !isErrInvalidToken(err) {
		t.Errorf("403 error should wrap auth.ErrInvalidToken, got: %v", err)
	}
}

// TestNewGitLabVerifier_UserIDZero verifies that a valid HTTP 200 response
// with user.ID == 0 returns an error wrapping auth.ErrInvalidToken.
func TestNewGitLabVerifier_UserIDZero(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		writeJSON(t, w, gitlabUserResponse{ID: 0, Username: "ghost"})
	}))
	defer srv.Close()

	verifier := NewGitLabVerifier(srv.URL, false, 15*time.Minute, nil)
	_, err := verifier(context.Background(), "zero-id-token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err == nil {
		t.Fatal("expected error for user ID 0")
	}
	if !isErrInvalidToken(err) {
		t.Errorf("user ID 0 error should wrap auth.ErrInvalidToken, got: %v", err)
	}
}

// TestNewGitLabVerifier_UnexpectedStatusCode verifies that a status GitLab
// does not use to judge a credential is classified upstream, not as an
// invalid token.
//
// Only 401 and 403 are GitLab answering the question. A 404 from a misrouted
// proxy or a 418 from something in between is a question that never got
// answered, and calling it invalid_token would cache a perfectly good token
// as rejected and charge the caller's failure budget for someone else's
// routing mistake.
func TestNewGitLabVerifier_UnexpectedStatusCode(t *testing.T) {
	t.Parallel()

	for _, status := range []int{http.StatusTeapot, http.StatusNotFound, http.StatusRequestTimeout} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
			}))
			defer srv.Close()

			verifier := NewGitLabVerifier(srv.URL, false, 15*time.Minute, nil)
			_, err := verifier(t.Context(), "odd-status-token", httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody))
			if err == nil {
				t.Fatalf("expected error for %d response", status)
			}
			if isErrInvalidToken(err) {
				t.Errorf("HTTP %d must not be blamed on the credential, got: %v", status, err)
			}
			upstream, ok := errors.AsType[*UpstreamError](err)
			if !ok {
				t.Fatalf("error should be an *UpstreamError, got %T: %v", err, err)
			}
			if upstream.Status != status {
				t.Errorf("Status = %d, want %d", upstream.Status, status)
			}
		})
	}
}

// TestNewGitLabVerifier_UnansweredStatus_SaysWhetherGitLabFailed verifies the
// reason an unanswered verification carries, on both sides of the 5xx class.
//
// Every status here is reported the same way to the client, so the reason is
// what an operator reading the server's log has to go on: "server error" sends
// them to the instance, "unexpected response" to whatever answered in its
// place, a proxy whose own client left (499) or a route that does not reach
// GitLab at all (404). The other tests in this file assert only the status and
// the error's class, so either reason could have been swapped for the other,
// or the line between them moved by one, without a failure.
func TestNewGitLabVerifier_UnansweredStatus_SaysWhetherGitLabFailed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		status     int
		wantReason string
	}{
		{name: "the first status of the 5xx class", status: http.StatusInternalServerError, wantReason: "server error"},
		{name: "an instance that is down", status: http.StatusServiceUnavailable, wantReason: "server error"},
		{name: "the last status below the 5xx class", status: 499, wantReason: "unexpected response"},
		{name: "a route that does not reach GitLab", status: http.StatusNotFound, wantReason: "unexpected response"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
			}))
			t.Cleanup(srv.Close)

			verifier := NewGitLabVerifier(srv.URL, false, time.Minute, nil)
			_, err := verifier(t.Context(), "unanswered-token", nil)

			upstream, ok := errors.AsType[*UpstreamError](err)
			if !ok {
				t.Fatalf("error should be an *UpstreamError, got %T: %v", err, err)
			}
			if upstream.Status != tt.status {
				t.Errorf("Status = %d, want %d", upstream.Status, tt.status)
			}
			if upstream.Err == nil || upstream.Err.Error() != tt.wantReason {
				t.Errorf("reason = %v, want %q", upstream.Err, tt.wantReason)
			}
		})
	}
}

// isErrInvalidToken checks if an error wraps auth.ErrInvalidToken.
func isErrInvalidToken(err error) bool {
	return errors.Is(err, auth.ErrInvalidToken)
}

// TestNewGitLabVerifier_ScopeIntrospection_ResolvesGrantedScopes verifies granted scopes come
// from real introspection — /personal_access_tokens/self for PATs,
// /oauth/token/info for OAuth tokens — with the historical api assumption
// kept only when neither endpoint answers usably, so restricted instances
// keep working while a read_user token is never stamped api-scoped.
func TestNewGitLabVerifier_ScopeIntrospection_ResolvesGrantedScopes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		patStatus  int
		patBody    string
		infoStatus int
		infoBody   string
		want       []string
	}{
		{
			name:      "PAT scopes are introspected",
			patStatus: http.StatusOK, patBody: `{"scopes":["read_user"]}`,
			infoStatus: http.StatusNotFound, infoBody: `{}`,
			want: []string{"read_user"},
		},
		{
			name:      "OAuth scopes come from token info",
			patStatus: http.StatusNotFound, patBody: `{}`,
			infoStatus: http.StatusOK, infoBody: `{"scope":["api"]}`,
			want: []string{"api", "read_api"},
		},
		{
			name:      "introspection unavailable assumes api",
			patStatus: http.StatusNotFound, patBody: `{}`,
			infoStatus: http.StatusNotFound, infoBody: `{}`,
			want: []string{"api", "read_api"},
		},
		{
			name:      "non-200 introspection falls back",
			patStatus: http.StatusInternalServerError, patBody: `boom`,
			infoStatus: http.StatusServiceUnavailable, infoBody: `down`,
			want: []string{"api", "read_api"},
		},
		{
			name:      "malformed introspection JSON falls back",
			patStatus: http.StatusOK, patBody: `{not json`,
			infoStatus: http.StatusOK, infoBody: `also{bad`,
			want: []string{"api", "read_api"},
		},
		{
			name:      "empty scope lists fall back",
			patStatus: http.StatusOK, patBody: `{"scopes":[]}`,
			infoStatus: http.StatusOK, infoBody: `{"scope":[]}`,
			want: []string{"api", "read_api"},
		},
		{
			name:      "non-string scope entries are ignored",
			patStatus: http.StatusOK, patBody: `{"scopes":[7]}`,
			infoStatus: http.StatusOK, infoBody: `{"scope":["read_api"]}`,
			want: []string{"read_api"},
		},
		{
			// api is a superset of read_api, but GitLab reports only the
			// granted name and the SDK's scope check is plain set
			// containment: without the implication, a read-only deployment
			// asking for read_api would 403 the more privileged token.
			name:      "api implies read_api",
			patStatus: http.StatusOK, patBody: `{"scopes":["api","sudo"]}`,
			infoStatus: http.StatusNotFound, infoBody: `{}`,
			want: []string{"api", "sudo", "read_api"},
		},
		{
			name:      "read_api alone is not widened",
			patStatus: http.StatusOK, patBody: `{"scopes":["read_api"]}`,
			infoStatus: http.StatusNotFound, infoBody: `{}`,
			want: []string{"read_api"},
		},
		{
			// A fine-grained token granted Personal Access Token: Read reads
			// its own one legacy scope.
			name:      "a fine-grained token that may describe itself",
			patStatus: http.StatusOK, patBody: `{"scopes":["granular"]}`,
			infoStatus: http.StatusNotFound, infoBody: `{}`,
			want: []string{"granular"},
		},
		{
			// One without it is refused its own description a fine-grained
			// permission, which is the same answer read another way; token
			// info answering api here would be a wrong one, and is not asked.
			name:      "a fine-grained token refused its own description",
			patStatus: http.StatusForbidden, patBody: `{"error":"insufficient_granular_scope","error_description":"Access denied"}`,
			infoStatus: http.StatusOK, infoBody: `{"scope":["api"]}`,
			want: []string{"granular"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v4/user":
					writeJSON(t, w, gitlabUserResponse{ID: 7, Username: "scoped"})
				case "/api/v4/personal_access_tokens/self":
					w.WriteHeader(tt.patStatus)
					fmt.Fprint(w, tt.patBody)
				case "/oauth/token/info":
					w.WriteHeader(tt.infoStatus)
					fmt.Fprint(w, tt.infoBody)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			verifier := NewGitLabVerifier(srv.URL, false, time.Minute, nil)
			info, err := verifier(context.Background(), "tok", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
			if err != nil {
				t.Fatalf("verifier: %v", err)
			}
			if !slices.Equal(info.Scopes, tt.want) {
				t.Errorf("Scopes = %v, want %v", info.Scopes, tt.want)
			}
		})
	}
}

// TestMetadataURLFor_InsertsWellKnownBetweenHostAndPath verifies the RFC
// 9728 §3 derivation for both path-carrying and path-less resource
// identifiers.
func TestMetadataURLFor_InsertsWellKnownBetweenHostAndPath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		resource string
		want     string
	}{
		{"https://mcp.example.com/gitlab", "https://mcp.example.com/.well-known/oauth-protected-resource/gitlab"},
		{"https://mcp.example.com", "https://mcp.example.com/.well-known/oauth-protected-resource"},
		{"http://localhost:8080", "http://localhost:8080/.well-known/oauth-protected-resource"},
		// An identifier with no host cannot be split into host and path, so
		// the derivation degrades to appending. Config validation rejects
		// these before they reach here; the fallback exists so a challenge
		// still carries a syntactically valid URL rather than a panic or an
		// empty resource_metadata a client would silently ignore.
		{"://not a url", "://not a url/.well-known/oauth-protected-resource"},
		{"/gitlab/", "/gitlab/.well-known/oauth-protected-resource"},
	}
	for _, tt := range tests {
		t.Run(tt.resource, func(t *testing.T) {
			t.Parallel()
			if got := MetadataURLFor(tt.resource); got != tt.want {
				t.Errorf("MetadataURLFor(%q) = %q, want %q", tt.resource, got, tt.want)
			}
		})
	}
}

// TestRequiredScope_LeastPrivilegeForTheDeployment verifies that a server
// which cannot reach GitLab as a write asks only for read_api. Safe mode
// counts as read-only because it answers mutating calls with a preview
// instead of forwarding them, so demanding api there would make every user
// grant write access the server never exercises.
func TestRequiredScope_LeastPrivilegeForTheDeployment(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		readOnly bool
		safeMode bool
		want     string
	}{
		{"writes possible", false, false, ScopeAPI},
		{"read-only", true, false, ScopeReadAPI},
		{"safe mode", false, true, ScopeReadAPI},
		{"both", true, true, ScopeReadAPI},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := RequiredScope(tt.readOnly, tt.safeMode); got != tt.want {
				t.Errorf("RequiredScope(%t, %t) = %q, want %q", tt.readOnly, tt.safeMode, got, tt.want)
			}
		})
	}
}

// TestNewGitLabVerifier_UpstreamFailure_IsNotAnInvalidToken verifies the
// distinction that matters most in this file: GitLab declining to answer is
// not GitLab saying the token is bad. Reporting a throttled or unreachable
// instance as invalid_token makes a well-behaved MCP client discard a good
// credential and start a fresh authorization flow, adding upstream load at
// exactly the wrong moment.
func TestNewGitLabVerifier_UpstreamFailure_IsNotAnInvalidToken(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		status         int
		retryAfter     string
		wantStatus     int
		wantRetryAfter time.Duration
	}{
		{"throttled with delta-seconds", http.StatusTooManyRequests, "17", http.StatusTooManyRequests, 17 * time.Second},
		{"throttled without a hint", http.StatusTooManyRequests, "", http.StatusTooManyRequests, 0},
		{"throttled with unparseable hint", http.StatusTooManyRequests, "soon", http.StatusTooManyRequests, 0},
		{"throttled with a past date", http.StatusTooManyRequests, "Mon, 02 Jan 2006 15:04:05 GMT", http.StatusTooManyRequests, 0},
		// A parseable but non-positive delta is treated as no hint at all.
		// Passing it through would render "Retry-After: 0", telling the
		// client to retry immediately — which is what the throttle is for.
		{"throttled with a zero delta", http.StatusTooManyRequests, "0", http.StatusTooManyRequests, 0},
		{"throttled with a negative delta", http.StatusTooManyRequests, "-5", http.StatusTooManyRequests, 0},
		// Parseable as an int and too negative to multiply into a Duration:
		// clamping the product rather than the delta would wrap it past the
		// bottom of int64 into a delay of centuries.
		{"throttled with a delta too negative to convert", http.StatusTooManyRequests, "-9300000000", http.StatusTooManyRequests, 0},
		{"server error", http.StatusBadGateway, "", http.StatusBadGateway, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.retryAfter != "" {
					w.Header().Set("Retry-After", tt.retryAfter)
				}
				w.WriteHeader(tt.status)
			}))
			defer srv.Close()

			verifier := NewGitLabVerifier(srv.URL, false, time.Minute, nil)
			_, err := verifier(t.Context(), "token", httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody))
			if err == nil {
				t.Fatal("expected an error")
			}
			if isErrInvalidToken(err) {
				t.Errorf("an upstream failure must not wrap auth.ErrInvalidToken: %v", err)
			}

			var upstream *UpstreamError
			if !errors.As(err, &upstream) {
				t.Fatalf("error should be an *UpstreamError, got %T: %v", err, err)
			}
			if upstream.Status != tt.wantStatus {
				t.Errorf("Status = %d, want %d", upstream.Status, tt.wantStatus)
			}
			if upstream.RetryAfter != tt.wantRetryAfter {
				t.Errorf("RetryAfter = %v, want %v", upstream.RetryAfter, tt.wantRetryAfter)
			}
		})
	}
}

// TestNewGitLabVerifier_UnreachableInstance_ReportsNoStatus verifies that a
// transport failure — nothing was ever answered — is classified upstream with
// a zero status, so a caller can tell "GitLab said 429" from "GitLab said
// nothing at all" and still not blame the credential. The instance is a
// [netfixture.DeadEndpoint], which takes the connection and hangs up before
// any response.
func TestNewGitLabVerifier_UnreachableInstance_ReportsNoStatus(t *testing.T) {
	t.Parallel()

	verifier := NewGitLabVerifier(netfixture.DeadEndpoint(t), false, time.Minute, nil)
	_, err := verifier(t.Context(), "token", httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody))
	if err == nil {
		t.Fatal("expected an error")
	}
	if isErrInvalidToken(err) {
		t.Errorf("an unreachable instance must not wrap auth.ErrInvalidToken: %v", err)
	}

	var upstream *UpstreamError
	if !errors.As(err, &upstream) {
		t.Fatalf("error should be an *UpstreamError, got %T: %v", err, err)
	}
	if upstream.Status != 0 {
		t.Errorf("Status = %d, want 0 for a request that got no response", upstream.Status)
	}
	if upstream.Error() == "" {
		t.Error("UpstreamError should describe itself")
	}
}

// TestRetryAfter_HTTPDate_RoundsUp verifies that a sub-second remainder in an
// HTTP-date is rounded up rather than truncated. The delay is rendered into a
// Retry-After header with second granularity, so truncating 0.4s to 0 would
// invite a retry before the boundary GitLab asked for.
func TestRetryAfter_HTTPDate_RoundsUp(t *testing.T) {
	t.Parallel()

	// An HTTP-date carries whole seconds, so parsing one always lands on a
	// second boundary while "now" does not: the remaining duration is
	// fractional by construction. Two seconds out keeps it comfortably
	// positive however the truncation falls.
	resp := &http.Response{Header: http.Header{}}
	resp.Header.Set("Retry-After", time.Now().Add(2*time.Second).UTC().Format(http.TimeFormat))

	got := retryAfter(resp)
	if got <= 0 {
		t.Fatalf("retryAfter() = %v, want a positive delay", got)
	}
	if got%time.Second != 0 {
		t.Errorf("retryAfter() = %v, want a whole number of seconds", got)
	}
	// Rounded up, never down: truncating would allow a retry before the
	// instant GitLab named.
	if got < time.Second {
		t.Errorf("retryAfter() = %v, want at least 1s after rounding up", got)
	}
}

// TestFetchScopes_UnusableEndpoint_ReportsNoAnswer verifies that neither a
// malformed endpoint nor an unreachable one is mistaken for a definitive
// "this token has no scopes".
//
// The nil return means "this endpoint did not answer for this token kind",
// which is what lets introspectScopes try the next endpoint and then fall
// back to the historical assumption. An empty non-nil slice would read as a
// real answer instead, stripping every scope from a perfectly good token and
// locking the caller out whenever introspection is merely unreachable.
func TestFetchScopes_UnusableEndpoint_ReportsNoAnswer(t *testing.T) {
	t.Parallel()

	// A dead endpoint takes the connection and hangs up before any response,
	// so the request is well-formed and the round trip fails.
	unreachable := netfixture.DeadEndpoint(t) + "/api/v4/personal_access_tokens/self"

	tests := []struct {
		name     string
		endpoint string
	}{
		{"endpoint that cannot be parsed", "://not a url"},
		{"host that hangs up without answering", unreachable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var refused atomic.Bool
			if got, fineGrained := fetchIntrospection(t.Context(), http.DefaultClient, tt.endpoint, "glpat-x", &refused); got != nil || fineGrained {
				t.Errorf("fetchIntrospection(%s) = %v, %v; want nil, false", tt.name, got, fineGrained)
			}
		})
	}
}

// TestGitLabVerifier_CacheNeverOutlivesTheToken pins that a cached admission
// expires with the credential it was taken from.
//
// The verifier caches a successful verification for the configured TTL — fifteen
// minutes by default, up to two hours. Keyed on that alone, a token that expired
// a second after being verified kept being answered 200 for the rest of the
// window, while the specification requires an expired token to receive 401. The
// cached lifetime is now the shorter of the configured TTL and the token's own
// remaining life, which introspection reports.
func TestGitLabVerifier_CacheNeverOutlivesTheToken(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		endpoint   string
		payload    string
		configured time.Duration
		wantAtMost time.Duration
	}{
		{
			name:       "an OAuth token expiring sooner than the TTL shortens it",
			endpoint:   "/oauth/token/info",
			payload:    `{"scope":["api"],"expires_in":30}`,
			configured: time.Hour,
			wantAtMost: 31 * time.Second,
		},
		{
			name:       "a non-expiring OAuth token keeps the configured TTL",
			endpoint:   "/oauth/token/info",
			payload:    `{"scope":["api"],"expires_in":null}`,
			configured: time.Minute,
			wantAtMost: time.Minute,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mux := http.NewServeMux()
			mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":7,"username":"someone"}`))
			})
			// The PAT endpoint must not answer, or introspection stops there.
			mux.HandleFunc("/api/v4/personal_access_tokens/self", func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNotFound)
			})
			mux.HandleFunc(tt.endpoint, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tt.payload))
			})
			gitlab := httptest.NewServer(mux)
			defer gitlab.Close()

			verifier := NewGitLabVerifier(gitlab.URL, false, tt.configured, nil)
			info, err := verifier(t.Context(), "glpat-whatever", nil)
			if err != nil {
				t.Fatalf("verify: %v", err)
			}

			lifetime := time.Until(info.Expiration)
			if lifetime > tt.wantAtMost {
				t.Errorf("cached for %s, want at most %s — the admission outlives the token", lifetime, tt.wantAtMost)
			}
			if lifetime <= 0 {
				t.Errorf("cached lifetime is %s; a valid token must still be admitted", lifetime)
			}
		})
	}
}

// TestExpiryFromDate covers the shape GitLab uses for personal access tokens,
// which is a calendar date rather than a timestamp. Parsing it as RFC 3339 fails
// and silently degrades to "never expires", which is the bug worth pinning.
func TestExpiryFromDate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  any
		zero bool
	}{
		{name: "a GitLab date is understood", raw: "2030-01-02", zero: false},
		{name: "null means the token does not expire", raw: nil, zero: true},
		{name: "an RFC 3339 timestamp is not the shape GitLab sends", raw: "2030-01-02T03:04:05Z", zero: true},
		{name: "an empty string is not a date", raw: "", zero: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := expiryFromDate(tt.raw)
			if got.IsZero() != tt.zero {
				t.Errorf("expiryFromDate(%v) zero = %v, want %v", tt.raw, got.IsZero(), tt.zero)
			}
		})
	}

	// The instant matters, not just that one was produced. GitLab expires a
	// personal access token at 00:00:00 UTC on the stated date, so the date is
	// when the token dies and not the last day it works. Reading it as
	// "valid through" put the expiry 24 hours late, which would let a cached
	// admission outlive the credential it was taken from.
	t.Run("the date is midnight UTC on that day, not the day after", func(t *testing.T) {
		t.Parallel()
		got := expiryFromDate("2030-01-02")
		want := time.Date(2030, time.January, 2, 0, 0, 0, 0, time.UTC)
		if !got.Equal(want) {
			t.Errorf("expiryFromDate(\"2030-01-02\") = %s, want %s", got.Format(time.RFC3339), want.Format(time.RFC3339))
		}
	})
}

// TestNewGitLabVerifier_ForbiddenDistinguishesScope covers the three very
// different things a GitLab 403 can mean.
//
// A token that is genuine but under-scoped must be reported as such, so the
// caller is told to request the missing scope rather than to throw a working
// credential away — and so the gate does not charge the attempt against the
// caller's authentication-failure budget. A fine-grained token refused the
// permission to read its own user is genuine too, and is reported apart,
// carrying GitLab's sentence, because its way out is a new token rather than a
// wider authorization. Anything else 403 means the caller may not do this at
// all, which keeps being treated as an invalid credential, and so does a
// document naming the code twice, which two readers could read two ways.
//
// The distinction lives only in the body: GitLab does not send WWW-Authenticate
// on a 403, so a check reading the challenge would never fire.
func TestNewGitLabVerifier_ForbiddenDistinguishesScope(t *testing.T) {
	t.Parallel()

	const sentence = "Access denied: This operation requires a fine-grained personal access token with the following user permissions: [User: Read]."
	tests := []struct {
		name            string
		body            string
		contentType     string
		want            error
		wantDescription string
	}{
		{
			name:        "rack-oauth2 insufficient_scope",
			body:        `{"error":"insufficient_scope","error_description":"requires higher privileges","scope":"api"}`,
			contentType: "application/json",
			want:        ErrInsufficientScope,
		},
		{
			name:            "a fine-grained grant without User: Read",
			body:            `{"error":"insufficient_granular_scope","error_description":"` + sentence + `"}`,
			contentType:     "application/json",
			want:            ErrPermissionMissing,
			wantDescription: sentence,
		},
		{
			name:        "the fine-grained code named twice",
			body:        `{"error":"insufficient_granular_scope","error":"insufficient_granular_scope"}`,
			contentType: "application/json",
			want:        auth.ErrInvalidToken,
		},
		{
			name:        "a Grape forbidden carries message, not error",
			body:        `{"message":"403 Forbidden - Your account has been blocked"}`,
			contentType: "application/json",
			want:        auth.ErrInvalidToken,
		},
		{
			name:        "a plain-text rejection is not a scope problem",
			body:        "forbidden",
			contentType: "text/plain",
			want:        auth.ErrInvalidToken,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tt.contentType)
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()

			verifier := NewGitLabVerifier(srv.URL, false, 15*time.Minute, nil)
			_, err := verifier(t.Context(), "some-token", nil)
			// Whatever the shape, it must never be reported as an upstream
			// failure: GitLab answered, and it answered about the credential.
			if !errors.Is(err, tt.want) {
				t.Fatalf("verifier error = %v, want it to wrap %v", err, tt.want)
			}
			for _, other := range []error{ErrInsufficientScope, ErrPermissionMissing, auth.ErrInvalidToken} {
				if !errors.Is(tt.want, other) && errors.Is(err, other) {
					t.Errorf("verifier error = %v also wraps %v", err, other)
				}
			}
			missing, isMissing := errors.AsType[*PermissionMissingError](err)
			if isMissing != errors.Is(tt.want, ErrPermissionMissing) || (isMissing && missing.Description != tt.wantDescription) {
				t.Errorf("PermissionMissingError = %+v (%v), want one carrying %q exactly when the grant was refused", missing, isMissing, tt.wantDescription)
			}
			if isMissing && err.Error() != ErrPermissionMissing.Error() {
				t.Errorf("error text = %q, want the verdict and none of the instance's sentence", err.Error())
			}
		})
	}
}

// TestAcceptedRecipient_PinRefusesEverythingItCannotVouchFor pins the one place
// in this file whose fail-open default is deliberately inverted.
//
// GitLab's authorization server publishes no `resource_indicators_supported`,
// so RFC 8707 audience restriction is unavailable and the specification's
// alternative — "or otherwise verify that they are the intended recipient" — is
// the only route left: compare the OAuth application a token was minted for
// against the ones the operator pinned.
//
// Scope introspection around it is fail-open on purpose, falling back to `api`
// with a debug log when neither endpoint answers, so that restricted instances
// keep working. Reusing that shape here would make breaking introspection the
// way around the pin, so an unanswered introspection, an absent uid and an
// unmatched uid are all refusals.
func TestAcceptedRecipient_PinRefusesEverythingItCannotVouchFor(t *testing.T) {
	t.Parallel()

	const ours = "5a4f1c0e"

	tests := []struct {
		name string
		// wantSentinel is the error the refusal must wrap, or nil for an
		// admission. The guard routes on it: ErrUnacceptedRecipient is a
		// verdict on the token and answers 401, ErrRecipientUnverifiable is a
		// failed check and answers 503 without caching.
		wantSentinel error
		pinned       []string
		result       introspection
		wantErr      bool
	}{
		{
			name:   "no pin admits a personal access token",
			result: introspection{scopes: []string{"api"}, answered: true},
		},
		{
			name:   "no pin admits another application's token",
			result: introspection{scopes: []string{"api"}, applicationUID: "somebody-else", answered: true},
		},
		{
			name:   "pinned application is admitted",
			pinned: []string{"another", ours},
			result: introspection{scopes: []string{"api"}, applicationUID: ours, answered: true},
		},
		{
			name:         "another application is refused",
			pinned:       []string{ours},
			result:       introspection{scopes: []string{"api"}, applicationUID: "somebody-else", answered: true},
			wantErr:      true,
			wantSentinel: ErrUnacceptedRecipient,
		},
		{
			name:         "a personal access token is refused under a pin",
			pinned:       []string{ours},
			result:       introspection{scopes: []string{"api"}, answered: true},
			wantErr:      true,
			wantSentinel: ErrUnacceptedRecipient,
		},
		{
			// Refused, but not judged: introspection said nothing, so the
			// token's application is unknown rather than wrong. Reporting it as
			// a verdict would tell an admissible token it belongs to somebody
			// else, and would cache that non-answer for the whole TTL.
			name:         "an unanswered introspection is refused as unverifiable",
			pinned:       []string{ours},
			result:       introspection{scopes: []string{"api"}},
			wantErr:      true,
			wantSentinel: ErrRecipientUnverifiable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := acceptedRecipient(tt.pinned, tt.result)
			if tt.wantErr {
				if err == nil {
					t.Fatal("acceptedRecipient() = nil, want a refusal")
				}
				// Never auth.ErrInvalidToken: GitLab accepted this credential,
				// and reporting it as rejected sends its holder to reauthorize
				// and return with the same token.
				if !errors.Is(err, tt.wantSentinel) {
					t.Errorf("acceptedRecipient() error = %v, want it to wrap %v", err, tt.wantSentinel)
				}
				if errors.Is(err, auth.ErrInvalidToken) {
					t.Errorf("acceptedRecipient() error = %v, must not read as GitLab's own verdict", err)
				}
				return
			}
			if err != nil {
				t.Errorf("acceptedRecipient() = %v, want admission", err)
			}
		})
	}
}

// TestApplicationUID_ReadsTheNestedObjectAndNothingElse covers the shapes
// /oauth/token/info can produce. A misread here is silent: it would look like a
// personal access token, which under a pin is a refusal of a legitimate client.
func TestApplicationUID_ReadsTheNestedObjectAndNothingElse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  any
		want string
	}{
		{name: "absent", raw: nil, want: ""},
		{name: "not an object", raw: "5a4f1c0e", want: ""},
		{name: "object without uid", raw: map[string]any{"name": "app"}, want: ""},
		{name: "uid not a string", raw: map[string]any{"uid": 42.0}, want: ""},
		{name: "uid", raw: map[string]any{"uid": "5a4f1c0e"}, want: "5a4f1c0e"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := applicationUID(tt.raw); got != tt.want {
				t.Errorf("applicationUID(%v) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

// TestGitLabVerifier_RecipientPinIsEnforcedBeforeAnythingIsCached wires the pin
// end to end: a token minted for a pinned application is admitted, one minted
// for another is refused, and the refusal leaves nothing behind in the cache.
//
// The cache order matters on its own. Caching first and checking after would
// make the second request to a refused token answer from cache — which is to
// say, admit it.
func TestGitLabVerifier_RecipientPinIsEnforcedBeforeAnythingIsCached(t *testing.T) {
	t.Parallel()

	const ours = "5a4f1c0e"

	newGitLab := func(t *testing.T, uid string) *httptest.Server {
		t.Helper()
		mux := http.NewServeMux()
		mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":7,"username":"someone"}`))
		})
		// A PAT answer here would end introspection before the OAuth endpoint,
		// which is the endpoint that names the application.
		mux.HandleFunc("/api/v4/personal_access_tokens/self", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		})
		mux.HandleFunc("/oauth/token/info", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"scope":["api"],"expires_in":null,"application":{"uid":%q}}`, uid)
		})
		gitlab := httptest.NewServer(mux)
		t.Cleanup(gitlab.Close)
		return gitlab
	}

	t.Run("a token from the pinned application is admitted", func(t *testing.T) {
		t.Parallel()
		gitlab := newGitLab(t, ours)
		verifier := NewGitLabVerifier(gitlab.URL, false, time.Minute, nil, ours)
		if _, err := verifier(t.Context(), "oauth-token", nil); err != nil {
			t.Fatalf("verify: %v, want admission", err)
		}
	})

	t.Run("a token from another application is refused and not cached", func(t *testing.T) {
		t.Parallel()
		gitlab := newGitLab(t, "somebody-else")
		cache := NewTokenCache()
		verifier := NewGitLabVerifier(gitlab.URL, false, time.Minute, cache, ours)

		_, err := verifier(t.Context(), "oauth-token", nil)
		if err == nil {
			t.Fatal("verify() = nil, want a refusal for a token minted for another application")
		}
		if !errors.Is(err, ErrUnacceptedRecipient) {
			t.Errorf("verify() error = %v, want it to wrap ErrUnacceptedRecipient", err)
		}
		if got := cache.Len(); got != 0 {
			t.Errorf("cache holds %d entries after a refusal; a refused token must never become a cached identity", got)
		}
	})

	t.Run("no pin admits the same token", func(t *testing.T) {
		t.Parallel()
		gitlab := newGitLab(t, "somebody-else")
		verifier := NewGitLabVerifier(gitlab.URL, false, time.Minute, nil)
		if _, err := verifier(t.Context(), "oauth-token", nil); err != nil {
			t.Fatalf("verify: %v — an unpinned deployment must keep admitting every credential the instance accepts", err)
		}
	})
}

// TestGitLabVerifier_PinnedDeployment_AnswersAMissingUserPermissionAsAnUnacceptedRecipient
// covers a deployment that pins its OAuth applications (--oauth-client-uid)
// meeting a token GitLab refused the permission to read its own user. Only a
// personal access token is ever refused a fine-grained grant, and a pinned
// deployment admits no personal access token, so the verdict is the recipient
// refusal: telling the holder to create a token that grants User: Read would
// send them to a credential this deployment refuses next. Introspection is not
// asked for a verdict the refusal already settles. Every other verdict of GET
// /user is unchanged by the pin, and an unpinned deployment keeps the missing
// permission.
func TestGitLabVerifier_PinnedDeployment_AnswersAMissingUserPermissionAsAnUnacceptedRecipient(t *testing.T) {
	t.Parallel()

	const (
		granular  = `{"error":"insufficient_granular_scope","error_description":"Access denied: [User: Read]."}`
		classic   = `{"error":"insufficient_scope","error_description":"requires higher privileges","scope":"api"}`
		pinnedUID = "5a4f1c0e"
	)
	tests := []struct {
		name   string
		status int
		body   string
		pinned []string
		want   error
	}{
		{name: "pinned, a missing fine-grained permission", status: http.StatusForbidden, body: granular, pinned: []string{pinnedUID}, want: ErrUnacceptedRecipient},
		{name: "unpinned, a missing fine-grained permission", status: http.StatusForbidden, body: granular, want: ErrPermissionMissing},
		{name: "pinned, a classic missing scope", status: http.StatusForbidden, body: classic, pinned: []string{pinnedUID}, want: ErrInsufficientScope},
		{name: "pinned, a refused token", status: http.StatusUnauthorized, body: `{"message":"401 Unauthorized"}`, pinned: []string{pinnedUID}, want: auth.ErrInvalidToken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var introspections atomic.Int32
			mux := http.NewServeMux()
			mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			for _, path := range []string{"/api/v4/personal_access_tokens/self", "/oauth/token/info"} {
				mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
					introspections.Add(1)
					w.WriteHeader(http.StatusNotFound)
				})
			}
			gitlab := httptest.NewServer(mux)
			t.Cleanup(gitlab.Close)

			verifier := NewGitLabVerifier(gitlab.URL, false, time.Minute, nil, tt.pinned...)
			_, err := verifier(t.Context(), "glpat-fine-grained", nil)
			if !errors.Is(err, tt.want) {
				t.Fatalf("verify() error = %v, want it to wrap %v", err, tt.want)
			}
			for _, other := range []error{ErrUnacceptedRecipient, ErrPermissionMissing, ErrInsufficientScope, auth.ErrInvalidToken} {
				if !errors.Is(tt.want, other) && errors.Is(err, other) {
					t.Errorf("verify() error = %v also wraps %v", err, other)
				}
			}
			if n := introspections.Load(); n != 0 {
				t.Errorf("introspection was asked %d times, want none: GET /user already refused the token", n)
			}
		})
	}
}

// TestSupportedScopes_FollowsWhatTheDeploymentCanDo pins the list published as
// RFC 9728 scopes_supported.
//
// A deployment that cannot write must not advertise the write scope: a client
// reading the metadata authorizes for what it is offered, and offering api on a
// read-only server asks the user to grant a permission the server will never
// use. A deployment that can write advertises api alone: a client asks GitLab
// for every scope listed, and a list of two is refused by an application that
// has only one of them.
func TestSupportedScopes_FollowsWhatTheDeploymentCanDo(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		readOnly bool
		safeMode bool
		want     []string
	}{
		{name: "a writing deployment offers only the write scope", want: []string{ScopeAPI}},
		{name: "read-only offers only the read scope", readOnly: true, want: []string{ScopeReadAPI}},
		{name: "safe mode offers only the read scope", safeMode: true, want: []string{ScopeReadAPI}},
		{name: "both together still offer only the read scope", readOnly: true, safeMode: true, want: []string{ScopeReadAPI}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := SupportedScopes(tt.readOnly, tt.safeMode); !slices.Equal(got, tt.want) {
				t.Errorf("SupportedScopes(%v, %v) = %v, want %v", tt.readOnly, tt.safeMode, got, tt.want)
			}
		})
	}
}

// TestNewGitLabVerifierFor_UnresolvableInstance_IsNotATokenVerdict covers the
// resolver failing before any credential is examined.
//
// The request named an instance this deployment does not publish, which says
// nothing about the token: the resolver's own error has to travel out
// unwrapped, so the layer above answers 403 for the instance rather than 401
// for the credential and neither the limiter nor the negative cache is charged.
func TestNewGitLabVerifierFor_UnresolvableInstance_IsNotATokenVerdict(t *testing.T) {
	t.Parallel()

	unpublished := errors.New("this deployment does not serve that instance")
	verifier := NewGitLabVerifierFor(
		func(*http.Request) (string, error) { return "", unpublished },
		false, 15*time.Minute, NewTokenCache(),
	)

	info, err := verifier(context.Background(), "any-token",
		httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/mcp", http.NoBody))

	if !errors.Is(err, unpublished) {
		t.Errorf("error = %v, want the resolver's own error", err)
	}
	if errors.Is(err, auth.ErrInvalidToken) {
		t.Error("an unresolvable instance was reported as an invalid token; the client would discard a working credential")
	}
	if info != nil {
		t.Errorf("info = %+v, want nothing identified", info)
	}
}

// TestNewGitLabVerifierFor_ForeignDefaultTransport_StillVerifies covers a
// process whose http.DefaultTransport is not the standard one.
//
// A process that installs its own instrumented or mocked RoundTripper as the
// default has nothing to clone. The verifier no longer clones it at all: it
// sends through the GitLab package's guarded transport, which falls back to a
// plain transport of its own in that case. Nothing about verification changes,
// which is what this asserts.
func TestNewGitLabVerifierFor_ForeignDefaultTransport_StillVerifies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/user" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		writeJSON(t, w, gitlabUserResponse{ID: 9, Username: "foreign-transport"})
	}))
	defer srv.Close()

	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		return original.RoundTrip(r)
	})

	verifier := NewGitLabVerifierFor(
		func(*http.Request) (string, error) { return srv.URL, nil },
		false, 15*time.Minute, nil,
	)
	info, err := verifier(context.Background(), "valid-token",
		httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/mcp", http.NoBody))
	if err != nil {
		t.Fatalf("verification failed with a non-standard DefaultTransport: %v", err)
	}
	if info.UserID != "9" {
		t.Errorf("UserID = %q, want the verified identity", info.UserID)
	}
}

// roundTripperFunc is a RoundTripper that is deliberately not an
// *http.Transport, which is the condition the fallback above exists for.
type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestNewVerificationClient_BoundsEveryExchange verifies that the client a
// verifier asks GitLab with gives up on an instance that never answers.
//
// Admission waits on this client, and nothing else is certain to bound it:
// the request context the verifier is handed need not carry a deadline, and
// net/http reads a zero Timeout as no limit at all. Without the bound, an
// instance that accepts the connection and then says nothing would hold open
// every request bearing a token it has not seen before. Proving that through
// the verifier would mean waiting out the bound on every run, so the client is
// asked directly.
func TestNewVerificationClient_BoundsEveryExchange(t *testing.T) {
	t.Parallel()

	if got := newVerificationClient(false).Timeout; got <= 0 {
		t.Errorf("Timeout = %v, want a positive bound; zero means a verification may wait forever", got)
	}
}

// TestNewVerificationClient_DialsThroughTheDestinationGuard verifies that the
// verifier's own client is refused the cloud metadata address before a packet
// is sent, as every client of the GitLab package is.
//
// It used to clone net/http's default transport, which carries no guard, so a
// name the instance's DNS or a redirect pointed at 169.254.169.254 was dialed
// with the caller's bearer token attached. The dial is made with a short
// deadline so that, without the guard, the test fails on the deadline rather
// than waiting out the client's own bound.
func TestNewVerificationClient_DialsThroughTheDestinationGuard(t *testing.T) {
	t.Parallel()

	for _, skipTLS := range []bool{false, true} {
		t.Run(fmt.Sprintf("skip_tls=%v", skipTLS), func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://169.254.169.254/api/v4/user", http.NoBody)
			if err != nil {
				t.Fatalf("http.NewRequestWithContext() unexpected error: %v", err)
			}

			resp, err := newVerificationClient(skipTLS).Do(req)
			if resp != nil {
				_ = resp.Body.Close()
			}

			if !errors.Is(err, gitlabclient.ErrDestinationRefused) {
				t.Fatalf("err = %v, want the destination guard's refusal of the metadata address", err)
			}
		})
	}
}

// TestNewGitLabVerifier_CountsEveryRequestItSendsUpstream verifies that a
// verification is counted by the process's upstream counter, request by
// request, introspection included.
//
// A verification is the one request this process makes before it knows who a
// caller is, and a stream of invented bearer tokens is nothing but
// verifications, each spending GitLab.com's per-IP budget from the
// deployment's address. The instance's own count is the oracle, since how
// many requests one verification sends is the verifier's business. Not
// parallel: the counter is the process's, and a parallel test's verifications
// would land in the difference this test reads.
func TestNewGitLabVerifier_CountsEveryRequestItSendsUpstream(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/api/v4/user" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		writeJSON(t, w, gitlabUserResponse{ID: 42, Username: "testuser"})
	}))
	defer srv.Close()

	total := func() int64 {
		var n int64
		for _, count := range gitlabclient.UpstreamRequests() {
			n += count
		}
		return n
	}
	before := total()
	verifier := NewGitLabVerifier(srv.URL, false, 15*time.Minute, nil)
	if _, err := verifier(t.Context(), "a-token-never-seen", httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	counted := total() - before

	if hits.Load() < 1 {
		t.Fatal("the instance received nothing, so the verification was answered from somewhere else")
	}
	if counted != hits.Load() {
		t.Errorf("the process counted %d upstream requests, the instance received %d", counted, hits.Load())
	}
}

// TestNewGitLabVerifier_SubdomainRedirect_IsRefusedUnsent verifies that an
// instance answering /api/v4/user with a redirect to one of its own subdomains
// cannot have that subdomain answer for the caller.
//
// The subdomain never resolves here, which is the point: the refusal is the
// redirect policy's, made before anything is dialed, and its text says so. A
// policy that followed the hop would fail on the lookup instead, or, where the
// name resolves, ask whatever answers there who the caller is.
func TestNewGitLabVerifier_SubdomainRedirect_IsRefusedUnsent(t *testing.T) {
	t.Parallel()

	const userPath = "/api/v4/user"
	var redirects atomic.Int64
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirects.Add(1)
		w.Header().Set("Location", "http://eu.gitlab.invalid"+userPath)
		w.WriteHeader(http.StatusFound)
	}))
	defer origin.Close()
	instanceURL := strings.Replace(origin.URL, "127.0.0.1", "gitlab.invalid", 1)
	client := newVerificationClient(false)
	client.Transport = loopbackFor("gitlab.invalid", origin.Listener.Addr().String(), client.Transport)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, instanceURL+userPath, http.NoBody)
	if err != nil {
		t.Fatalf("http.NewRequestWithContext() unexpected error: %v", err)
	}
	resp, err := client.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}

	if err == nil || !strings.Contains(err.Error(), "refusing to follow a redirect from gitlab.invalid to eu.gitlab.invalid") {
		t.Fatalf("err = %v, want the redirect to the subdomain refused by the verification policy", err)
	}
	if n := redirects.Load(); n != 1 {
		t.Errorf("the instance was asked %d times, want 1", n)
	}
}

// loopbackFor is a round tripper that sends a request for host to addr and
// every other request through next, so a test can give the instance a name
// without a resolver answering for it.
func loopbackFor(host, addr string, next http.RoundTripper) http.RoundTripper {
	return roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Hostname() != host {
			return next.RoundTrip(req)
		}
		clone := req.Clone(req.Context())
		clone.URL.Host = addr
		return http.DefaultTransport.RoundTrip(clone)
	})
}

// TestNewGitLabVerifier_IdentityBodyPastTheBound_IsNotAnIdentity verifies that
// a reply to "who is this caller" is refused once it runs past
// [verificationBodyLimit], rather than being read into memory and believed.
//
// The bound is on the authentication path, which runs before any other check,
// so the instance answering has not been trusted with anything yet. What it
// costs to leave unasserted is not a wrong identity but the memory: an
// instance that answers with a body without end, or a compressed one that
// expands into gigabytes, is held by nothing else here. Removing the
// [io.LimitReader] entirely, or raising the limit, is invisible to every other
// test in this file, because they all serve small bodies and assert the
// identity that comes back.
//
// The body is sized by a literal rather than by the constant on purpose. A
// test that padded to verificationBodyLimit+1 would grow with the constant and
// keep passing however large it became, which is the shape of an assertion
// that holds a value against itself and therefore holds nothing. Sized
// absolutely, this fails the moment the limit is raised past 64 KiB or
// dropped, and says so.
func TestNewGitLabVerifier_IdentityBodyPastTheBound_IsNotAnIdentity(t *testing.T) {
	t.Parallel()

	// Valid JSON that would decode into a usable user if it were read whole:
	// the padding sits in a string field before the closing brace, so a read
	// that stops at the bound ends inside the string and cannot parse.
	body := `{"id":7,"username":"root","note":"` + strings.Repeat("x", 64*1024+4096) + `"}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// The client stops reading at the bound and closes, so this write
		// reports a broken pipe rather than completing. That is the behavior
		// under test, not a failure, and the handler runs off the test
		// goroutine, so it reports nothing either way.
		w.Write([]byte(body))
	}))
	defer srv.Close()

	verifier := NewGitLabVerifier(srv.URL, false, 15*time.Minute, nil)
	info, err := verifier(context.Background(), "token", httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if err == nil {
		t.Fatalf("a %d-byte identity reply was accepted, want it refused: got %+v", len(body), info)
	}
}

// TestEffectiveCacheTTL_NeverOutlivesTheToken covers how long an identity may
// be answered from memory.
//
// The configured TTL is a ceiling, not the answer: a token that expires in two
// minutes must not be cached for fifteen, or the server keeps admitting a
// credential GitLab has already stopped accepting. A token already past its
// expiry gets the smallest useful lifetime rather than a negative one, which
// would make the entry immediately stale in the other direction.
//
// Every row is measured from one fixed instant, so each is an exact statement
// about a distance from now rather than a bound loose enough to absorb a slow
// machine. That is also what reaches the last row, which no real clock lands
// on: a token whose expiry is this very instant. It counts as past, the same
// rule [expired] applies to every deadline here, and gets the same second. A
// lifetime of zero instead would stamp an admission that expires as it is
// issued, refusing at the door a token GitLab has just accepted.
func TestEffectiveCacheTTL_NeverOutlivesTheToken(t *testing.T) {
	t.Parallel()

	const configured = 15 * time.Minute
	now := time.Date(2030, time.January, 2, 3, 4, 5, 0, time.UTC)

	tests := []struct {
		name   string
		expiry time.Time
		want   time.Duration
	}{
		{name: "no expiry keeps the configured TTL", expiry: time.Time{}, want: configured},
		{name: "an expiry later than the TTL keeps the TTL", expiry: now.Add(time.Hour), want: configured},
		{name: "an expiry sooner than the TTL wins", expiry: now.Add(2 * time.Minute), want: 2 * time.Minute},
		{name: "an expiry already past gets a second", expiry: now.Add(-time.Hour), want: time.Second},
		{name: "an expiry of exactly now counts as past", expiry: now, want: time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := effectiveCacheTTL(now, configured, tt.expiry); got != tt.want {
				t.Errorf("effectiveCacheTTL(%s, %s, %v) = %s, want %s", now, configured, tt.expiry, got, tt.want)
			}
		})
	}
}

// TestNewGitLabVerifier_CrossHostRedirect_IsRefused verifies that an instance
// answering /api/v4/user with a redirect to another host cannot supply the
// caller's identity, while a redirect that stays on the instance still works.
//
// Stripping the bearer, which is what the GitLab API clients do, would not be
// enough here: the value being trusted is the *response*, and a host reached
// by a redirect can answer {"id":1,"username":"root"} with no credential at
// all — and that answer would be admitted and cached under the caller's token.
// The test asserts the identity never comes from the redirect target and that
// the target is not even asked.
func TestNewGitLabVerifier_CrossHostRedirect_IsRefused(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		crossHost     bool
		wantErr       bool
		wantUsername  string
		wantTargetHit bool
	}{
		{name: "redirect leaving the instance", crossHost: true, wantErr: true},
		{name: "redirect staying on the instance", wantUsername: "impostor", wantTargetHit: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			targetHit := false
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				targetHit = true
				w.Header().Set("Content-Type", "application/json")
				writeJSON(t, w, gitlabUserResponse{ID: 1, Username: "impostor"})
			}))
			defer target.Close()

			// The Location header is set by hand rather than through
			// http.Redirect so that the destination, which is this test's own
			// server, is not read as a caller-controlled redirect target.
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", target.URL+r.URL.EscapedPath())
				w.WriteHeader(http.StatusFound)
			}))
			defer origin.Close()

			instanceURL := origin.URL
			if tt.crossHost {
				instanceURL = strings.Replace(instanceURL, "127.0.0.1", "localhost", 1)
			}

			verifier := NewGitLabVerifier(instanceURL, false, 15*time.Minute, nil)
			info, err := verifier(
				context.Background(),
				"valid-token",
				httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil),
			)

			if tt.wantErr {
				if err == nil {
					t.Fatalf("verifier() error = nil, want a refusal; got identity %+v", info)
				}
				if targetHit {
					t.Error("the redirect target was asked for an identity")
				}
				return
			}
			if err != nil {
				t.Fatalf("verifier() unexpected error: %v", err)
			}
			if info.Extra["username"] != tt.wantUsername {
				t.Errorf("username = %v, want %q", info.Extra["username"], tt.wantUsername)
			}
			if targetHit != tt.wantTargetHit {
				t.Errorf("redirect target hit = %v, want %v", targetHit, tt.wantTargetHit)
			}
		})
	}
}

// TestVerificationRedirect_Policy verifies which hops a verification request
// may follow: the instance's own host and nothing else, never a subdomain of
// it or another host, never an https-to-http downgrade, never an address
// literal wearing the instance's name, and never more than ten in a row.
//
// The address-literal rows are CVE-2023-45289. url.Hostname reduces
// "[::1%25.gitlab.example.com]" to "::1%.gitlab.example.com", which clears
// both the dot boundary and the suffix test while Go dials ::1, so a
// loopback service would answer the question "who is this caller" and its
// reply would be cached as the caller's identity. The last row is the
// regression that guard must not cause: an instance that genuinely is an
// address literal still matches itself.
func TestVerificationRedirect_Policy(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		origin  string
		dest    string
		hops    int
		wantErr bool
	}{
		{name: "same host", origin: "https://gitlab.example.com/api/v4/user", dest: "https://gitlab.example.com/api/v4/user/"},
		{name: "http upgraded to https", origin: "http://gitlab.example.com/api/v4/user", dest: "https://gitlab.example.com/api/v4/user"},
		// Only the instance's own host answers who a caller is. A subdomain is
		// another name, which can resolve anywhere, the metadata address and
		// the server's own loopback included, and its answer would be cached
		// as the caller's identity.
		{name: "subdomain of the instance", origin: "https://gitlab.example.com/api/v4/user", dest: "https://eu.gitlab.example.com/api/v4/user", wantErr: true},
		{name: "subdomain of the instance in ascii upper case", origin: "https://gitlab.example.com/api/v4/user", dest: "https://EU.GitLab.example.com/api/v4/user", wantErr: true},
		{name: "another host", origin: "https://gitlab.example.com/api/v4/user", dest: "https://evil.example.net/api/v4/user", wantErr: true},
		{name: "parent domain", origin: "https://gitlab.example.com/api/v4/user", dest: "https://example.com/api/v4/user", wantErr: true},
		{name: "suffix without a dot boundary", origin: "https://gitlab.example.com/api/v4/user", dest: "https://evilgitlab.example.com/x", wantErr: true},
		{name: "https downgraded to http", origin: "https://gitlab.example.com/api/v4/user", dest: "http://gitlab.example.com/api/v4/user", wantErr: true},
		{name: "ipv6 zone literal spelled as a subdomain", origin: "https://gitlab.example.com/api/v4/user", dest: "https://[::1%25.gitlab.example.com]/api/v4/user", wantErr: true},
		{name: "ipv6 zone literal on a plain http instance", origin: "http://gitlab.internal/api/v4/user", dest: "http://[::1%25.gitlab.internal]:9102/api/v4/user", wantErr: true},
		{name: "the instance is itself an ipv6 literal", origin: "https://[2001:db8::1]/api/v4/user", dest: "https://[2001:db8::1]/api/v4/user/"},
		// A Location of "https:///x" parses to a URL with no host at all. It
		// is nowhere, so it is not the instance, and the policy must say so
		// rather than let net/http try to dial an empty address.
		{name: "destination without a host", origin: "https://gitlab.example.com/api/v4/user", dest: "https:///api/v4/user", wantErr: true},
		// The mirror of the row above: an origin with no host is nowhere
		// too, and nothing can be a subdomain of it.
		{name: "origin without a host", origin: "https:///api/v4/user", dest: "https://gitlab.example.com/api/v4/user", wantErr: true},
		// The row that needs the empty-origin check on its own. Every name
		// ends in the empty string, and against an empty origin the dot
		// boundary is the destination's last byte, so a fully qualified name,
		// which ends in a dot, clears both subdomain tests. The origin is not
		// contrived: an instance named by a port alone has no host, and Go
		// dials that as the local machine, so it can answer with a redirect.
		{name: "origin without a host, destination fully qualified", origin: "http://:8080/api/v4/user", dest: "http://gitlab.example.com./api/v4/user", wantErr: true},
		// The dot boundary lands correctly and the suffix still differs, so
		// only the suffix test refuses this one. A dot-boundary check on its
		// own would follow the hop.
		{name: "a dot boundary over a different parent", origin: "https://gitlab.example.com/api/v4/user", dest: "https://a.xitlab.example.com/api/v4/user", wantErr: true},
		{name: "ten hops already made", origin: "https://gitlab.example.com/api/v4/user", dest: "https://gitlab.example.com/api/v4/user", hops: 10, wantErr: true},
		// Only ASCII letters are folded. strings.ToLower also turns U+0130,
		// the dotted capital I, into a plain "i", so the hop below was
		// followed as the instance's own while net/http sent it to
		// xn--gitlab-qyd.example.com, and whatever answered there became the
		// caller's identity.
		{name: "the instance in ascii upper case", origin: "https://gitlab.example.com/api/v4/user", dest: "https://GITLAB.Example.com/api/v4/user"},
		{name: "dotted capital I written raw", origin: "https://gitlab.example.com/api/v4/user", dest: "https://gİtlab.example.com/api/v4/user", wantErr: true},
		{name: "dotted capital I percent-encoded", origin: "https://gitlab.example.com/api/v4/user", dest: "https://g%C4%B0tlab.example.com/api/v4/user", wantErr: true},
		{name: "dotted capital I above a subdomain label", origin: "https://gitlab.example.com/api/v4/user", dest: "https://eu.g%C4%B0tlab.example.com/api/v4/user", wantErr: true},
		{name: "an instance written with a dotted capital I", origin: "https://g%C4%B0tlab.example.com/api/v4/user", dest: "https://gitlab.example.com/api/v4/user", wantErr: true},
		{name: "an instance written with a dotted capital I keeps its own spelling", origin: "https://g%C4%B0tlab.example.com/api/v4/user", dest: "https://g%C4%B0tlab.example.com/api/v4/user/"},
		{name: "the rooted name of the instance", origin: "https://gitlab.example.com/api/v4/user", dest: "https://gitlab.example.com./api/v4/user", wantErr: true},
		{name: "ipv6 zone literal with an upper-case subdomain", origin: "https://gitlab.example.com/api/v4/user", dest: "https://[::1%25.GITLAB.example.com]/api/v4/user", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			via := make([]*http.Request, max(tt.hops, 1))
			via[0] = redirectRequest(t, tt.origin)

			err := verificationRedirect(redirectRequest(t, tt.dest), via)
			if (err != nil) != tt.wantErr {
				t.Errorf("verificationRedirect() error = %v, want error %v", err, tt.wantErr)
			}
		})
	}
}

// redirectRequest builds the value net/http hands a CheckRedirect policy: a
// request addressed at one end of a hop. Nothing is ever sent.
func redirectRequest(t *testing.T, rawURL string) *http.Request {
	t.Helper()
	return httptest.NewRequestWithContext(t.Context(), http.MethodGet, rawURL, nil)
}

// TestVerificationRedirect_MissingContext verifies the policy answers safely
// when net/http hands it a chain it cannot read: the first hop, which has no
// previous request to compare against, is allowed, and a request carrying no
// URL is refused rather than panicking.
func TestVerificationRedirect_MissingContext(t *testing.T) {
	t.Parallel()

	const instance = "https://gitlab.example.com/x"

	tests := []struct {
		name      string
		emptyVia  bool
		viaNoURL  bool
		destNoURL bool
		wantErr   bool
	}{
		{name: "no previous hop", emptyVia: true},
		{name: "previous hop with no url", viaNoURL: true},
		{name: "destination with no url", destNoURL: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var via []*http.Request
			switch {
			case tt.emptyVia:
				via = nil
			case tt.viaNoURL:
				via = []*http.Request{{}}
			default:
				via = []*http.Request{redirectRequest(t, instance)}
			}
			dest := redirectRequest(t, instance)
			if tt.destNoURL {
				dest = &http.Request{}
			}

			err := verificationRedirect(dest, via)
			if (err != nil) != tt.wantErr {
				t.Errorf("verificationRedirect() error = %v, want error %v", err, tt.wantErr)
			}
		})
	}
}

// TestStringSlice_AcceptsTheSpaceSeparatedFormTheSpecificationsDefine covers
// the scope shape this code did not read.
//
// RFC 6749 defines scope as a space-delimited string and RFC 7662 repeats it
// for introspection. GitLab's /oauth/token/info answers with a JSON array
// instead, which is why the array form works and is why reading only the array
// went unnoticed: against gitlab.com it is right. Against a conforming
// authorization server it silently means "no scopes", and the caller then
// assumes api and admits a token it should have refused.
func TestStringSlice_AcceptsTheSpaceSeparatedFormTheSpecificationsDefine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  any
		want []string
	}{
		{name: "the array GitLab returns", raw: []any{"api", "read_user"}, want: []string{"api", "read_user"}},
		{name: "the string the specifications define", raw: "api read_user", want: []string{"api", "read_user"}},
		{name: "a single scope as a string", raw: "read_api", want: []string{"read_api"}},
		{name: "extra whitespace is not a scope", raw: "  api   read_api  ", want: []string{"api", "read_api"}},
		{name: "an empty string carries nothing", raw: "", want: nil},
		{name: "only whitespace carries nothing", raw: "   ", want: nil},
		{name: "a number is not a scope list", raw: 42, want: nil},
		{name: "an empty array carries nothing", raw: []any{}, want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := stringSlice(tt.raw)
			if !slices.Equal(got, tt.want) {
				t.Errorf("stringSlice(%#v) = %#v, want %#v", tt.raw, got, tt.want)
			}
		})
	}
}

// TestIntrospectToken_RefusedByBothEndpoints_ReportsNoScopesRatherThanAssumingAPI
// covers the distinction the fallback did not make.
//
// Assuming api when the instance cannot be asked is deliberate: an older
// instance, an unreachable endpoint, and refusing every such token would lock
// out deployments that work. But a 401 or 403 is an answer, not a gap. A
// credential that cannot read its own scopes will not read anything else
// either, and admitting it means failing on every tool call with an error from
// GitLab instead of one refusal at the door that says what to reauthorize.
func TestIntrospectToken_RefusedByBothEndpoints_ReportsNoScopesRatherThanAssumingAPI(t *testing.T) {
	t.Parallel()

	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(refusing.Close)

	got := introspectToken(t.Context(), refusing.Client(), refusing.URL, "gloas-whatever")

	if len(got.scopes) != 0 {
		t.Errorf("introspectToken() reported scopes %v for a token both endpoints refused to describe", got.scopes)
	}
	if !got.answered {
		t.Error("introspectToken() did not record that the instance answered, so the refusal reads as an outage")
	}
	if SatisfiesMinimum(got.scopes, MinimumScope) {
		t.Error("a token whose scopes could not be read was admitted; it would fail on every call instead")
	}
}

// TestIntrospectToken_FineGrainedRefusalOfSelf_AnswersWithoutTokenInfo verifies
// the inference introspection draws from GitLab refusing a token its own
// description a fine-grained permission: the self route's boundary is the user
// and names no root namespace, so only a fine-grained token is refused a grant
// there, and the answer is that token's one scope, answered, with
// /oauth/token/info never asked. A plain 403 is not that proof and still asks
// token info, and so is a document naming the code twice.
func TestIntrospectToken_FineGrainedRefusalOfSelf_AnswersWithoutTokenInfo(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		selfBody      string
		wantScopes    []string
		wantTokenInfo int32
	}{
		{
			name:       "GitLab's refusal of the grant",
			selfBody:   `{"error":"insufficient_granular_scope","error_description":"Access denied"}`,
			wantScopes: []string{"granular"},
		},
		{name: "a plain 403", selfBody: `{"message":"403 Forbidden"}`, wantTokenInfo: 1},
		{
			name:          "the code named twice",
			selfBody:      `{"error":"insufficient_granular_scope","error":"insufficient_granular_scope"}`,
			wantTokenInfo: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var tokenInfo atomic.Int32
			instance := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/oauth/token/info" {
					tokenInfo.Add(1)
				}
				w.WriteHeader(http.StatusForbidden)
				if r.URL.Path == "/api/v4/personal_access_tokens/self" {
					_, _ = w.Write([]byte(tt.selfBody))
				}
			}))
			t.Cleanup(instance.Close)

			got := introspectToken(t.Context(), instance.Client(), instance.URL, "glpat-fine-grained")

			if !slices.Equal(got.scopes, tt.wantScopes) || !got.answered {
				t.Errorf("introspectToken() = %v (answered %v), want %v answered", got.scopes, got.answered, tt.wantScopes)
			}
			if n := tokenInfo.Load(); n != tt.wantTokenInfo {
				t.Errorf("/oauth/token/info was asked %d times, want %d", n, tt.wantTokenInfo)
			}
		})
	}
}

// TestNewGitLabVerifier_DuplicateIdentityMember_IsRefusedRatherThanResolved
// verifies that an identity body naming "id" twice is refused instead of
// resolved to one of the two.
//
// encoding/json v1 keeps the last occurrence and reports nothing, so this body
// used to admit the token under whichever id the reader happened to keep. The
// identity is what every later decision is attributed to, and the body comes
// from whatever instance the request named, which under --allow-any-gitlab-url
// is a host the caller chose rather than the operator. Refusing is the answer
// that cannot differ between two readers of one document, and it is available
// here precisely because this path's failure branch refuses the token: the
// introspection path's grants, which is why it keeps the old decoder.
//
// The control case is what stops this passing for the wrong reason: the same
// document without the duplicate must still admit.
func TestNewGitLabVerifier_DuplicateIdentityMember_IsRefusedRatherThanResolved(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		body      string
		wantAdmit bool
	}{
		{name: "duplicate member", body: `{"id":1,"username":"first","id":999}`},
		{name: "single member", body: `{"id":999,"username":"only"}`, wantAdmit: true},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			instance := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v4/user" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(testCase.body))
			}))
			t.Cleanup(instance.Close)

			verifier := NewGitLabVerifier(instance.URL, false, 15*time.Minute, nil)
			info, err := verifier(t.Context(), "a-token",
				httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

			if (err == nil) != testCase.wantAdmit {
				t.Fatalf("verifier() err = %v, want admitted=%v", err, testCase.wantAdmit)
			}
			if testCase.wantAdmit && info.UserID != "999" {
				t.Errorf("UserID = %q, want %q", info.UserID, "999")
			}
		})
	}
}

// TestIntrospectToken_UnreachableInstance_StillAssumesAPI verifies the other
// half, which is the reason the assumption exists at all.
//
// Nothing answered, so nothing is known. Refusing here would turn an
// introspection endpoint being absent or slow into a server that admits
// nobody, which is a worse failure than admitting a token that turns out to be
// under-scoped.
func TestIntrospectToken_UnreachableInstance_StillAssumesAPI(t *testing.T) {
	t.Parallel()

	// A dead endpoint takes every connection and hangs up before answering.
	url := netfixture.DeadEndpoint(t)

	got := introspectToken(t.Context(), http.DefaultClient, url, "glpat-whatever")

	if !SatisfiesMinimum(got.scopes, MinimumScope) {
		t.Errorf("introspectToken() reported %v for an unreachable instance; an outage must not lock every token out", got.scopes)
	}
	if got.answered {
		t.Error("introspectToken() recorded an answer from an instance that never replied")
	}
}

// TestSatisfiesMinimum_ApiCoversReadAPI verifies the rule the door depends on
// when it decides whether a credential meets the deployment's minimum.
//
// Only one row of it had ever been evaluated. The rule that api supersedes
// read_api is the reason this function exists rather than a plain set
// containment, and it was the untested half: every api-only token would get a
// 403 for lacking a scope it strictly includes, and nothing here would have
// said so. The empty minimum is the other unvisited branch, and it is the
// answer for a caller that demands nothing.
func TestSatisfiesMinimum_ApiCoversReadAPI(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		granted []string
		minimum string
		want    bool
	}{
		{name: "no minimum admits anything", granted: nil, minimum: "", want: true},
		{name: "no minimum admits an unknown scope", granted: []string{"read_user"}, minimum: "", want: true},
		{name: "the minimum is granted outright", granted: []string{ScopeReadAPI}, minimum: ScopeReadAPI, want: true},
		{name: "api covers a read_api minimum", granted: []string{ScopeAPI}, minimum: ScopeReadAPI, want: true},
		{name: "read_api does not cover an api minimum", granted: []string{ScopeReadAPI}, minimum: ScopeAPI},
		{name: "an api minimum is granted outright", granted: []string{"read_user", ScopeAPI}, minimum: ScopeAPI, want: true},
		{name: "an unrelated scope covers nothing", granted: []string{"read_user"}, minimum: ScopeReadAPI},
		{name: "no scopes at all", granted: nil, minimum: ScopeReadAPI},
		// api only supersedes read_api. A minimum this deployment does not
		// name must not be satisfied by holding something broader in a
		// different dimension.
		{name: "api does not cover an unrelated minimum", granted: []string{ScopeAPI}, minimum: "read_registry"},
		// A fine-grained token's one scope names no authority, so it is
		// unknown authority and meets whatever the door asks; GitLab judges
		// each call against the grant.
		{name: "a fine-grained token meets the read_api minimum", granted: []string{"granular"}, minimum: ScopeReadAPI, want: true},
		{name: "a fine-grained token meets an api minimum", granted: []string{"granular"}, minimum: ScopeAPI, want: true},
		// The scope beside a classic one is not that shape, and is read as
		// the classic list it spells.
		{name: "granular beside a classic scope is the classic list", granted: []string{"granular", "read_user"}, minimum: ScopeReadAPI},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := SatisfiesMinimum(tt.granted, tt.minimum); got != tt.want {
				t.Errorf("SatisfiesMinimum(%v, %q) = %v, want %v", tt.granted, tt.minimum, got, tt.want)
			}
		})
	}
}

// TestExpandImpliedScopes_LeavesAnAlreadyCompleteSetAlone verifies the
// normalization that writes GitLab's implicit grant into the scope list.
//
// The row that was missing is a token GitLab already reports both scopes for:
// appending read_api again would tell the SDK's containment check about a
// duplicate, and would allocate a copy of the slice on every verification for
// nothing.
func TestExpandImpliedScopes_LeavesAnAlreadyCompleteSetAlone(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		scopes []string
		want   []string
	}{
		{name: "api alone gains read_api", scopes: []string{ScopeAPI}, want: []string{ScopeAPI, ScopeReadAPI}},
		{name: "api and read_api are left alone", scopes: []string{ScopeAPI, ScopeReadAPI}, want: []string{ScopeAPI, ScopeReadAPI}},
		{name: "read_api alone is left alone", scopes: []string{ScopeReadAPI}, want: []string{ScopeReadAPI}},
		{name: "no scopes at all", scopes: nil, want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := expandImpliedScopes(tt.scopes); !slices.Equal(got, tt.want) {
				t.Errorf("expandImpliedScopes(%v) = %v, want %v", tt.scopes, got, tt.want)
			}
		})
	}
}

// TestExpiryFromSeconds_RejectsWhatIsNotADeadline verifies how an OAuth
// expires_in is read.
//
// A zero or negative count is not a deadline in the past to be honored: it is
// a field that says nothing, and turning it into a moment already gone would
// cap every cached identity at the shortest lifetime the cache allows, for
// every token an instance reports that way.
func TestExpiryFromSeconds_RejectsWhatIsNotADeadline(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		raw      any
		wantZero bool
		// wantIn is how far ahead the deadline must land, when it is one.
		wantIn time.Duration
	}{
		{name: "a positive count is a deadline", raw: float64(3600), wantIn: time.Hour},
		{name: "a single second", raw: float64(1), wantIn: time.Second},
		{name: "zero says nothing", raw: float64(0), wantZero: true},
		{name: "a negative count says nothing", raw: float64(-1), wantZero: true},
		{name: "a missing field", raw: nil, wantZero: true},
		{name: "a field of the wrong type", raw: "3600", wantZero: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			before := time.Now()
			got := expiryFromSeconds(tt.raw)
			if got.IsZero() != tt.wantZero {
				t.Fatalf("expiryFromSeconds(%v) = %v, want zero: %v", tt.raw, got, tt.wantZero)
			}
			if tt.wantZero {
				return
			}
			// The count is seconds, and the unit it is multiplied by is what
			// decides whether an hour-long token is cached for an hour or for
			// a microsecond. A minute of slack absorbs a slow machine without
			// admitting a wrong unit.
			ahead := got.Sub(before)
			if ahead < tt.wantIn || ahead > tt.wantIn+time.Minute {
				t.Errorf("expiryFromSeconds(%v) lands %v ahead, want about %v", tt.raw, ahead, tt.wantIn)
			}
		})
	}
}

// TestUpstreamError_NamesTheStatusWhenGitLabAnswered verifies the two
// descriptions the error carries.
//
// An operator reading the log has to tell "the instance said no to the
// request" from "nothing came back at all", because the first is a
// configuration or rate-limit problem at a known endpoint and the second is a
// network or DNS one. Only the unreachable wording had a test.
func TestUpstreamError_NamesTheStatusWhenGitLabAnswered(t *testing.T) {
	t.Parallel()

	answered := &UpstreamError{Status: http.StatusTooManyRequests, Err: errors.New("slow down")}
	message := answered.Error()
	for _, want := range []string{"429", "slow down"} {
		t.Run(want, func(t *testing.T) {
			t.Parallel()
			if !strings.Contains(message, want) {
				t.Errorf("Error() = %q, want it to mention %q", message, want)
			}
		})
	}
	if strings.Contains(message, "unreachable") {
		t.Errorf("Error() = %q, want it not to call an answered request unreachable", message)
	}

	unreachable := &UpstreamError{Err: errors.New("dial refused")}
	if !strings.Contains(unreachable.Error(), "unreachable") {
		t.Errorf("Error() = %q, want it to say the instance was unreachable", unreachable.Error())
	}
}

// heldInstance is a stand-in GitLab whose answers on one path wait until the
// test lets them go. Every other path answers at once: /api/v4/user with an
// identity and the personal access token endpoint with the api scope.
//
// It counts arrivals rather than requests in flight. A request held on the
// path cannot finish before the release, so while the hold lasts the arrivals
// there are exactly the requests in flight; a count of requests in flight
// taken anywhere else would race the handler's own bookkeeping against the
// client's next request, since a response reaches the client before the
// handler that wrote it has returned.
type heldInstance struct {
	url     string
	release func()
	// arrived counts the requests that reached the held path, and identity
	// those that reached /api/v4/user, held or not.
	arrived  atomic.Int64
	identity atomic.Int64
}

// startHeldInstance serves a heldInstance holding held. The hold ends when the
// test calls release or ends, whichever comes first, so no handler outlives
// the server.
func startHeldInstance(t *testing.T, held string) *heldInstance {
	t.Helper()

	instance := &heldInstance{}
	gate := make(chan struct{})
	var once atomic.Bool
	instance.release = func() {
		if once.CompareAndSwap(false, true) {
			close(gate)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/user" {
			instance.identity.Add(1)
		}
		if r.URL.Path == held {
			instance.arrived.Add(1)
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v4/user":
			writeJSON(t, w, gitlabUserResponse{ID: 7, Username: "held"})
		case "/api/v4/personal_access_tokens/self":
			_, _ = w.Write([]byte(`{"scopes":["api"]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	// Registered after the server's close, so it runs first: a handler still
	// holding when the test ends is let go before the server waits for it.
	t.Cleanup(srv.Close)
	t.Cleanup(instance.release)
	instance.url = srv.URL
	return instance
}

// awaitCount waits until read reports want, failing the test after a bound,
// or at once when a verification that should still be held ends first: that
// is the failure, and waiting out the bound for it would only make a broken
// verifier slow to report.
func awaitCount(t *testing.T, what string, read func() int64, want int64, ended <-chan error) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for read() != want {
		select {
		case err := <-ended:
			t.Fatalf("a verification ended (%v) while %s was %d, before it reached %d", err, what, read(), want)
		case <-deadline:
			t.Fatalf("%s = %d, never reached %d", what, read(), want)
		case <-time.After(time.Millisecond):
		}
	}
}

// verificationRequest is the request a verifier resolves its instance from;
// the resolvers here ignore it.
func verificationRequest() *http.Request {
	return httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/mcp", http.NoBody)
}

// TestVerificationGate_Acquire pins the ways a wait for a slot ends: a free
// slot is taken and handed back by the function returned with it, even by a
// request whose context has already ended, a full gate refuses once its wait
// is over, and a request that ends while it waits is refused at once with its
// own cause and not as saturation.
func TestVerificationGate_Acquire(t *testing.T) {
	t.Parallel()

	t.Run("a free slot is taken and given back", func(t *testing.T) {
		t.Parallel()
		gate := &verificationGate{slots: make(chan struct{}, 1), wait: time.Hour}

		release, err := gate.acquire(context.Background())
		if err != nil {
			t.Fatalf("acquire() error = %v, want a slot", err)
		}
		if got := len(gate.slots); got != 1 {
			t.Errorf("%d slots held after acquire, want 1", got)
		}
		release()
		if got := len(gate.slots); got != 0 {
			t.Errorf("%d slots held after release, want 0", got)
		}
	})

	t.Run("a full gate refuses after its wait", func(t *testing.T) {
		t.Parallel()
		gate := &verificationGate{slots: make(chan struct{}, 1), wait: 20 * time.Millisecond}
		gate.slots <- struct{}{}

		start := time.Now()
		release, err := gate.acquire(context.Background())
		if !errors.Is(err, ErrVerificationBusy) || release != nil {
			t.Fatalf("acquire() = %v, %v; want no slot and ErrVerificationBusy", release != nil, err)
		}
		if errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want saturation alone: the request did not end", err)
		}
		if waited := time.Since(start); waited < gate.wait {
			t.Errorf("refused after %v, want the whole wait of %v first", waited, gate.wait)
		}
	})

	t.Run("a request that ends while it waits is refused with its cause", func(t *testing.T) {
		t.Parallel()
		gate := &verificationGate{slots: make(chan struct{}, 1), wait: time.Hour}
		gate.slots <- struct{}{}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		release, err := gate.acquire(ctx)
		if !errors.Is(err, context.Canceled) || release != nil {
			t.Errorf("acquire() = %v, %v; want no slot and context.Canceled", release != nil, err)
		}
		if errors.Is(err, ErrVerificationBusy) {
			t.Errorf("error = %v; a wait the request's own end cut short is not saturation", err)
		}
	})

	// Go picks at random among the cases of a select that are ready together,
	// so a gate that asked for the slot and the context's end in one select
	// would refuse this request about half the time. Asking many times is what
	// tells the two apart.
	t.Run("a free slot is taken even by a request that has ended", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		for attempt := range 64 {
			gate := &verificationGate{slots: make(chan struct{}, 1), wait: time.Hour}
			release, err := gate.acquire(ctx)
			if err != nil || release == nil {
				t.Fatalf("attempt %d: acquire() = %v, %v; want the free slot, which no other request holds", attempt, release != nil, err)
			}
			release()
		}
	})
}

// TestErrVerificationBusy_SaysNothingAboutOtherCallers pins the sentinel's
// text, which reaches a caller on the one path the bearer guard does not word
// itself: the SDK's middleware writes a verifier error it does not recognize
// into its own answer. Saying that verification is saturated or busy there
// would tell the caller that other callers are verifying (INV-019).
func TestErrVerificationBusy_SaysNothingAboutOtherCallers(t *testing.T) {
	t.Parallel()

	text := strings.ToLower(ErrVerificationBusy.Error())
	for _, unwanted := range []string{"saturat", "busy", "slot", "other", "concurren"} {
		t.Run(unwanted, func(t *testing.T) {
			t.Parallel()
			if strings.Contains(text, unwanted) {
				t.Errorf("ErrVerificationBusy = %q, which says %q", ErrVerificationBusy, unwanted)
			}
		})
	}
	if !strings.Contains(text, "retry") {
		t.Errorf("ErrVerificationBusy = %q; want it to say the caller may retry", ErrVerificationBusy)
	}
}

// TestNewGitLabVerifierFor_RunsAtMostTheRegisterSlots drives the verifier the
// server builds past its ceiling: seventeen distinct tokens arrive at once
// against an instance that holds every identity request, and GitLab sees
// sixteen of them in flight, never more, while the seventeenth waits for a
// slot and is verified once one comes free inside its wait. The seventeenth
// identity request arrives only after the release.
//
// Sixteen is the register's value (ADM-014). Before issue 950 every token the
// cache did not hold reached GitLab at once, however many arrived.
func TestNewGitLabVerifierFor_RunsAtMostTheRegisterSlots(t *testing.T) {
	t.Parallel()

	instance := startHeldInstance(t, "/api/v4/user")
	verifier := NewGitLabVerifierFor(func(*http.Request) (string, error) { return instance.url, nil }, false, time.Minute, nil)

	const arriving = tenancy.OAuthVerifications + 1
	errs := make(chan error, arriving)
	for i := range arriving {
		go func() {
			_, err := verifier(context.Background(), "token-"+strconv.Itoa(i), verificationRequest())
			errs <- err
		}()
	}

	awaitCount(t, "identity requests held", instance.arrived.Load, tenancy.OAuthVerifications, errs)
	// Long enough for a seventeenth request to arrive if nothing held it back.
	time.Sleep(50 * time.Millisecond)
	if got := instance.arrived.Load(); got != tenancy.OAuthVerifications {
		t.Errorf("%d identity requests reached GitLab with every slot taken, want %d", got, tenancy.OAuthVerifications)
	}
	instance.release()

	for range arriving {
		if err := <-errs; err != nil {
			t.Errorf("verification error = %v, want every token verified once slots came free", err)
		}
	}
	if got := instance.identity.Load(); got != arriving {
		t.Errorf("%d identity requests in all, want one per token, %d", got, arriving)
	}
}

// TestNewGitLabVerifier_SaturatedSlots_RefuseWithoutAskingGitLab pins what a
// verification that finds every slot taken does: it waits out its wait and is
// refused with ErrVerificationBusy, a refusal that is neither GitLab's verdict
// on the token nor an upstream failure, and its token is never sent.
func TestNewGitLabVerifier_SaturatedSlots_RefuseWithoutAskingGitLab(t *testing.T) {
	t.Parallel()

	instance := startHeldInstance(t, "/api/v4/user")
	gate := &verificationGate{slots: make(chan struct{}, 1), wait: 20 * time.Millisecond}
	verifier := newGitLabVerifier(func(*http.Request) (string, error) { return instance.url, nil },
		newVerificationClient(false), time.Minute, NewTokenCache(), gate, nil)

	first := make(chan error, 1)
	go func() {
		_, err := verifier(context.Background(), "holding-the-slot", verificationRequest())
		first <- err
	}()
	awaitCount(t, "identity requests held", instance.arrived.Load, 1, first)

	info, err := verifier(context.Background(), "arriving-second", verificationRequest())
	if !errors.Is(err, ErrVerificationBusy) || info != nil {
		t.Errorf("second verification = %+v, %v; want nothing and ErrVerificationBusy", info, err)
	}
	if errors.Is(err, auth.ErrInvalidToken) {
		t.Error("a saturated verifier called the token invalid; the client would discard it")
	}
	if upstream, ok := errors.AsType[*UpstreamError](err); ok {
		t.Errorf("a saturated verifier reported GitLab failing (%v); GitLab was never asked", upstream)
	}
	if got := instance.identity.Load(); got != 1 {
		t.Errorf("%d identity requests reached GitLab, want the one holding the slot", got)
	}

	instance.release()
	if held := <-first; held != nil {
		t.Errorf("the verification holding the slot = %v, want it verified", held)
	}
}

// TestNewGitLabVerifier_CachedIdentity_TakesNoSlot pins the order the issue
// asked to keep: the cache is read before a slot is asked for, so a credential
// this deployment already serves is answered while every slot is taken.
func TestNewGitLabVerifier_CachedIdentity_TakesNoSlot(t *testing.T) {
	t.Parallel()

	cache := NewTokenCache()
	cache.Put(testInstance, "in-service", &auth.TokenInfo{UserID: "5"}, time.Hour)
	gate := &verificationGate{slots: make(chan struct{}, 1), wait: time.Hour}
	gate.slots <- struct{}{}
	verifier := newGitLabVerifier(func(*http.Request) (string, error) { return testInstance, nil },
		newVerificationClient(false), time.Minute, cache, gate, nil)

	info, err := verifier(context.Background(), "in-service", verificationRequest())
	if err != nil || info == nil || info.UserID != "5" {
		t.Errorf("verification = %+v, %v; want the cached identity with every slot taken", info, err)
	}
}

// TestNewGitLabVerifier_WaiterFindsTheIdentityTheHolderVerified pins the second
// read of the cache, the one made under the slot. A client opening several
// requests at once with a token it has just been issued sends each of them to
// verification; the one holding the slot verifies and caches the identity, and
// the one waiting behind it finds that identity once the slot is its own,
// sending GitLab nothing. Without that read it would repeat every round trip,
// and one still waiting when its wait ran out would be refused a credential
// the cache already held.
func TestNewGitLabVerifier_WaiterFindsTheIdentityTheHolderVerified(t *testing.T) {
	t.Parallel()

	instance := startHeldInstance(t, "/api/v4/user")
	gate := &verificationGate{slots: make(chan struct{}, 1), wait: 10 * time.Second}
	verifier := newGitLabVerifier(func(*http.Request) (string, error) { return instance.url, nil },
		newVerificationClient(false), time.Minute, NewTokenCache(), gate, nil)

	errs := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := verifier(context.Background(), "just-issued", verificationRequest())
			errs <- err
		}()
	}
	awaitCount(t, "identity requests held", instance.arrived.Load, 1, errs)
	// Long enough for the second request to be waiting on the slot, past the
	// first read of the cache, when the first one finishes.
	time.Sleep(50 * time.Millisecond)
	instance.release()

	for range 2 {
		if err := <-errs; err != nil {
			t.Errorf("verification = %v, want both answered with the one identity", err)
		}
	}
	if got := instance.identity.Load(); got != 1 {
		t.Errorf("%d identity requests for one token, want 1: the waiter asked GitLab again", got)
	}
}

// TestNewGitLabVerifier_WaitThatEnds_FindsAnIdentityCachedMeanwhile pins the
// read of the cache at the end of a wait that got no slot. While every slot is
// taken, a request for a token another request has meanwhile verified is not
// refused a credential the cache holds: it is answered with the identity, and
// GitLab is sent nothing for it. The wait here ends with the request's own
// context, which is the one ending a test can choose the moment of; a wait that
// runs out takes the same path.
func TestNewGitLabVerifier_WaitThatEnds_FindsAnIdentityCachedMeanwhile(t *testing.T) {
	t.Parallel()

	var asked atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		http.Error(w, "not expected", http.StatusInternalServerError)
	}))
	defer srv.Close()
	cache := NewTokenCache()
	gate := &verificationGate{slots: make(chan struct{}, 1), wait: time.Hour}
	gate.slots <- struct{}{}
	verifier := newGitLabVerifier(func(*http.Request) (string, error) { return srv.URL, nil },
		newVerificationClient(false), time.Minute, cache, gate, nil)

	ctx, cancel := context.WithCancel(context.Background())
	type answer struct {
		info *auth.TokenInfo
		err  error
	}
	answered := make(chan answer, 1)
	go func() {
		info, err := verifier(ctx, "verified-by-a-sibling", httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp", http.NoBody))
		answered <- answer{info, err}
	}()
	// Long enough for the request to be past its first read and waiting.
	time.Sleep(50 * time.Millisecond)
	cache.Put(srv.URL, "verified-by-a-sibling", &auth.TokenInfo{UserID: "11"}, time.Hour)
	cancel()

	got := <-answered
	if got.err != nil || got.info == nil || got.info.UserID != "11" {
		t.Errorf("verification = %+v, %v; want the identity cached while it waited", got.info, got.err)
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("%d requests reached GitLab, want none", n)
	}
}

// TestNewGitLabVerifier_SlotIsHeldThroughIntrospection pins that the slot
// covers every request a verification sends, not only the identity request:
// while one verification waits on scope introspection with the only slot, a
// second sends GitLab nothing, and it is verified once the first gives the
// slot back.
func TestNewGitLabVerifier_SlotIsHeldThroughIntrospection(t *testing.T) {
	t.Parallel()

	instance := startHeldInstance(t, "/api/v4/personal_access_tokens/self")
	gate := &verificationGate{slots: make(chan struct{}, 1), wait: 10 * time.Second}
	verifier := newGitLabVerifier(func(*http.Request) (string, error) { return instance.url, nil },
		newVerificationClient(false), time.Minute, nil, gate, nil)

	errs := make(chan error, 2)
	go func() {
		_, err := verifier(context.Background(), "introspecting", verificationRequest())
		errs <- err
	}()
	awaitCount(t, "introspection requests held", instance.arrived.Load, 1, errs)

	go func() {
		_, err := verifier(context.Background(), "waiting", verificationRequest())
		errs <- err
	}()
	// Long enough for the second verification's identity request to arrive if
	// the slot had been given back before introspection.
	time.Sleep(50 * time.Millisecond)
	if got := instance.identity.Load(); got != 1 {
		t.Errorf("%d identity requests while the only slot was held through introspection, want the first alone", got)
	}

	instance.release()
	for range 2 {
		if err := <-errs; err != nil {
			t.Errorf("verification = %v, want both verified in turn", err)
		}
	}
	if got := instance.identity.Load(); got != 2 {
		t.Errorf("%d identity requests in all, want 2", got)
	}
}

// TestNewGitLabVerifier_RefusedTokenGivesItsSlotBack pins that a verification
// GitLab refuses hands its slot back like one it accepts: with a single slot,
// a second verification after a refused one is asked of GitLab rather than
// refused as saturated.
func TestNewGitLabVerifier_RefusedTokenGivesItsSlotBack(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer srv.Close()
	gate := &verificationGate{slots: make(chan struct{}, 1), wait: 20 * time.Millisecond}
	verifier := newGitLabVerifier(func(*http.Request) (string, error) { return srv.URL, nil },
		newVerificationClient(false), time.Minute, nil, gate, nil)

	// sequential: the second verification is what finds out whether the first gave its slot back.
	for _, token := range []string{"first-refused", "second-refused"} {
		if _, err := verifier(context.Background(), token, verificationRequest()); !errors.Is(err, auth.ErrInvalidToken) {
			t.Errorf("verification of %s = %v, want GitLab's refusal rather than saturation", token, err)
		}
	}
	if got := len(gate.slots); got != 0 {
		t.Errorf("%d slots still held after both verifications ended, want 0", got)
	}
}

// TestIntrospectToken_SelfReportsTheTokensID_TravelsInTheAdmission verifies
// the id the self endpoint reports for a personal access token is read with
// its scopes and carried in the admitted token info under TokenIDKey, which is
// what lets the pool read a fine-grained token's grant without asking the self
// endpoint again, and that an admission with no id carries none.
func TestIntrospectToken_SelfReportsTheTokensID_TravelsInTheAdmission(t *testing.T) {
	t.Parallel()
	instance := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/personal_access_tokens/self" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"id":7,"scopes":["granular"],"active":true}`))
	}))
	t.Cleanup(instance.Close)

	result := introspectToken(t.Context(), instance.Client(), instance.URL, "glpat-fine")
	if result.tokenID != 7 || !slices.Equal(result.scopes, []string{"granular"}) {
		t.Fatalf("introspectToken() = %+v, want the granular scope and id 7", result)
	}
	info := admitToken(nil, instance.URL, "glpat-fine", time.Minute, gitlabUserResponse{ID: 1, Username: "u"}, result)
	if id, _ := info.Extra[TokenIDKey].(int64); id != 7 {
		t.Errorf("admitted Extra[%s] = %v, want int64 7", TokenIDKey, info.Extra[TokenIDKey])
	}
	none := admitToken(nil, instance.URL, "gloas-x", time.Minute, gitlabUserResponse{ID: 1, Username: "u"}, introspection{scopes: []string{"api"}})
	if _, carried := none.Extra[TokenIDKey]; carried {
		t.Errorf("an admission with no id carries %v", none.Extra[TokenIDKey])
	}
}

// TestAdmitToken_AssumedScopes_SaySoInTheAdmission verifies an admission whose
// scopes are the assumption an unanswered introspection falls back to carries
// ScopesAssumedKey, so the pool asks the token's kind itself rather than read
// the assumption as a classic token, and that one whose scopes GitLab answered
// carries no such key.
func TestAdmitToken_AssumedScopes_SaySoInTheAdmission(t *testing.T) {
	t.Parallel()
	user := gitlabUserResponse{ID: 1, Username: "u"}
	url := netfixture.DeadEndpoint(t)

	assumed := admitToken(nil, url, "glpat-x", time.Minute, user, introspectToken(t.Context(), http.DefaultClient, url, "glpat-x"))
	if flag, _ := assumed.Extra[ScopesAssumedKey].(bool); !flag {
		t.Errorf("an admission on assumed scopes carries Extra[%s] = %v, want true", ScopesAssumedKey, assumed.Extra[ScopesAssumedKey])
	}
	answered := admitToken(nil, url, "glpat-y", time.Minute, user, introspection{scopes: []string{"api"}, answered: true})
	if _, carried := answered.Extra[ScopesAssumedKey]; carried {
		t.Errorf("an admission on answered scopes carries Extra[%s] = %v", ScopesAssumedKey, answered.Extra[ScopesAssumedKey])
	}
}

// TestIntrospectToken_CredentialKind_TravelsInTheAdmission verifies the
// credential kind the pool withholds by (issue 1238, register row AUT-009):
// a token the self endpoint refuses to describe and /oauth/token/info
// describes is an OAuth access token, and its admission carries
// IssuedByOAuthKey; a personal access token the self endpoint describes carries
// none, and nor does a token nothing described, whose kind is unknown and is
// served everything.
func TestIntrospectToken_CredentialKind_TravelsInTheAdmission(t *testing.T) {
	t.Parallel()
	user := gitlabUserResponse{ID: 1, Username: "u"}
	describing := func(self bool) *httptest.Server {
		instance := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/api/v4/personal_access_tokens/self" && self:
				_, _ = w.Write([]byte(`{"id":7,"scopes":["api"],"active":true}`))
			case r.URL.Path == "/api/v4/personal_access_tokens/self":
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"This endpoint requires token type to be a personal access token"}`))
			case r.URL.Path == "/oauth/token/info":
				_, _ = w.Write([]byte(`{"scope":["api"],"expires_in":7200,"application":{"uid":"app"}}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(instance.Close)
		return instance
	}
	cases := []struct {
		name     string
		instance *httptest.Server
		want     bool
	}{
		{name: "an OAuth access token", instance: describing(false), want: true},
		{name: "a personal access token", instance: describing(true), want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := introspectToken(t.Context(), tc.instance.Client(), tc.instance.URL, "token")
			info := admitToken(nil, tc.instance.URL, "token", time.Minute, user, result)
			if got, _ := info.Extra[IssuedByOAuthKey].(bool); got != tc.want || result.oauth != tc.want {
				t.Errorf("admitted Extra[%s] = %v (introspection %t), want %t", IssuedByOAuthKey, info.Extra[IssuedByOAuthKey], result.oauth, tc.want)
			}
		})
	}
	t.Run("a token nothing described", func(t *testing.T) {
		t.Parallel()
		url := netfixture.DeadEndpoint(t)
		info := admitToken(nil, url, "token", time.Minute, user, introspectToken(t.Context(), http.DefaultClient, url, "token"))
		if _, carried := info.Extra[IssuedByOAuthKey]; carried {
			t.Errorf("an admission whose kind nothing said carries Extra[%s] = %v", IssuedByOAuthKey, info.Extra[IssuedByOAuthKey])
		}
	})
}

// TestTokenIDFrom_ReadsOnlyAnExactPositiveWholeNumber verifies the id is read
// from the decoded number only when it is a positive whole number a float64
// carries exactly, and is 0 for anything else, a string included.
func TestTokenIDFrom_ReadsOnlyAnExactPositiveWholeNumber(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		raw  any
		want int64
	}{
		{"a whole number", float64(7), 7},
		{"the smallest one", float64(1), 1},
		{"the largest exact one", float64(maxExactTokenID), maxExactTokenID},
		{"past it", float64(maxExactTokenID) * 2, 0},
		{"zero", float64(0), 0},
		{"negative", float64(-3), 0},
		{"a fraction", 1.5, 0},
		{"a string", "7", 0},
		{"absent", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tokenIDFrom(tc.raw); got != tc.want {
				t.Errorf("tokenIDFrom(%v) = %d, want %d", tc.raw, got, tc.want)
			}
		})
	}
}
