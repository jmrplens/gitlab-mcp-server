// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// base_login_test.go verifies that the login a GITLAB_URL carries is still
// sent to the instance, only there, and is never part of an address the client
// gives out.
package gitlab

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/netfixture"
)

// baseLoginSecret is the fake password of the login under test.
const baseLoginSecret = "FAKEfakeFAKEfake0001"

// TestNewClient_URLCarryingALogin_SendsItWithoutHoldingIt verifies that both
// clients a [Client] builds authenticate with the login to the proxy in front
// of the instance, as they did when the URL held it, and that no address the
// client gives out carries it.
func TestNewClient_URLCarryingALogin_SendsItWithoutHoldingIt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		userinfo     string
		wantUser     string
		wantPassword string
	}{
		{"a user and a password", "proxy:" + baseLoginSecret + "@", "proxy", baseLoginSecret},
		{"a user alone", baseLoginSecret + "@", baseLoginSecret, ""},
		{"a password that is escaped", "proxy:a%40" + baseLoginSecret + "@", "proxy", "a@" + baseLoginSecret},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			seen := make(chan string, 8)
			instance := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if user, password, ok := r.BasicAuth(); !ok || user != tt.wantUser || password != tt.wantPassword {
					t.Errorf("%s: basic auth = %q %q %v, want the login of the URL", r.URL.Path, user, password, ok)
				}
				seen <- r.URL.Path
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"version":"19.7.0"}`))
			}))
			t.Cleanup(instance.Close)

			client, err := NewClient(&config.Config{
				GitLabURL:      strings.Replace(instance.URL, "://", "://"+tt.userinfo, 1),
				GitLabToken:    "glpat-x",
				DisableRetries: true,
			})
			if err != nil {
				t.Fatalf("NewClient() unexpected error: %v", err)
			}
			if got := client.InstanceURL(); got != instance.URL {
				t.Errorf("InstanceURL() = %q, want %q", got, instance.URL)
			}
			if got := client.GL().BaseURL(); got.User != nil {
				t.Errorf("BaseURL() = %q, want no login in it", got)
			}

			if _, pingErr := client.Ping(t.Context()); pingErr != nil {
				t.Errorf("Ping() unexpected error: %v", pingErr)
			}
			health := len(seen)
			if _, _, sdkErr := client.GL().Version.GetVersion(gl.WithContext(t.Context())); sdkErr != nil {
				t.Errorf("GetVersion() unexpected error: %v", sdkErr)
			}
			if health == 0 || len(seen) == health {
				t.Errorf("requests seen = %d then %d, want one of each client", health, len(seen))
			}
		})
	}
}

// TestNewClient_InstanceThatDoesNotAnswer_ErrorLeavesTheLoginOut verifies the
// error text net/http builds from the request's URL, which masks a password and
// prints a user name.
func TestNewClient_InstanceThatDoesNotAnswer_ErrorLeavesTheLoginOut(t *testing.T) {
	t.Parallel()

	client, err := NewClient(&config.Config{
		GitLabURL:      strings.Replace(netfixture.DeadEndpoint(t), "://", "://"+baseLoginSecret+"@", 1),
		GitLabToken:    "glpat-x",
		DisableRetries: true,
	})
	if err != nil {
		t.Fatalf("NewClient() unexpected error: %v", err)
	}

	_, pingErr := client.Ping(t.Context())
	_, _, sdkErr := client.GL().Version.GetVersion(gl.WithContext(t.Context()))
	if pingErr == nil || sdkErr == nil {
		t.Fatalf("Ping() = %v, GetVersion() = %v, want both to fail", pingErr, sdkErr)
	}
	if text := pingErr.Error() + sdkErr.Error(); strings.Contains(text, baseLoginSecret) {
		t.Errorf("errors = %q, which name the login", text)
	}
}

// TestSplitBaseLogin_URLWithoutALogin_IsReturnedAsWritten verifies that only a
// URL that carries a login is rewritten.
func TestSplitBaseLogin_URLWithoutALogin_IsReturnedAsWritten(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{"https://gitlab.example.com/Sub/", "", "http://[::1"} {
		t.Run(raw, func(t *testing.T) {
			t.Parallel()
			if bare, login := splitBaseLogin(raw); bare != raw || login != nil {
				t.Errorf("splitBaseLogin(%q) = %q, %v, want it unchanged and no login", raw, bare, login)
			}
		})
	}
}

// TestWithBaseLogin_NothingToAdd_ReturnsTheBaseTransport verifies that a client
// with no login, or no instance to hold one to, keeps the transport it had.
func TestWithBaseLogin_NothingToAdd_ReturnsTheBaseTransport(t *testing.T) {
	t.Parallel()

	base := &http.Transport{}
	tests := []struct {
		name  string
		bare  string
		login *url.Userinfo
	}{
		{"no login", "https://gitlab.example.com", nil},
		{"an instance that does not parse", "http://[::1", url.User("proxy")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := withBaseLogin(base, tt.bare, tt.login); got != http.RoundTripper(base) {
				t.Errorf("withBaseLogin() = %T, want the base transport", got)
			}
		})
	}
}

// redirectedRequest returns the request to the last of hops as net/http builds
// it after following the ones before, carrying authorization and no other.
func redirectedRequest(t *testing.T, hops []string, authorization string) *http.Request {
	t.Helper()
	var req *http.Request
	for _, hop := range hops {
		previous := req
		req = newRedirectRequest(t, hop)
		if previous != nil {
			req.Response = &http.Response{Request: previous}
		}
	}
	req.Header.Del("Authorization")
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	return req
}

// TestBaseLoginTransport_AnAnswerThatNamesNoRequest_EndsTheChain verifies that
// a request made on an answer that does not say which request it is to, as a
// transport other than net/http's may leave it, is judged by its own address:
// the chain ends there, and the login goes to the instance alone.
func TestBaseLoginTransport_AnAnswerThatNamesNoRequest_EndsTheChain(t *testing.T) {
	t.Parallel()

	const instance = "https://gitlab.example.com"
	for address, want := range map[string]bool{instance + "/a": true, "https://evil.example/a": false} {
		t.Run(address, func(t *testing.T) {
			t.Parallel()

			req := newRedirectRequest(t, address)
			req.Response = &http.Response{}
			base, err := url.Parse(instance)
			if err != nil {
				t.Fatal(err)
			}
			if got := (&baseLoginTransport{instance: base}).neverLeft(req); got != want {
				t.Errorf("neverLeft() = %t, want %t", got, want)
			}
		})
	}
}

// TestBaseLoginTransport_OnlyAChainThatNeverLeft_CarriesTheLogin verifies which
// requests are given the login: those to the instance's own origin, reached
// without passing through another host, that carry no Authorization header.
func TestBaseLoginTransport_OnlyAChainThatNeverLeft_CarriesTheLogin(t *testing.T) {
	t.Parallel()

	const instance = "https://gitlab.example.com"
	tests := []struct {
		name          string
		hops          []string
		authorization string
		want          bool
	}{
		{name: "the instance", hops: []string{instance + "/a"}, want: true},
		{name: "the instance in other case", hops: []string{"https://GitLab.example.com/a"}, want: true},
		{name: "a redirect within the instance", hops: []string{instance + "/a", instance + "/b"}, want: true},
		{name: "an authorization of its own", hops: []string{instance + "/a"}, authorization: "Bearer x"},
		{name: "another host", hops: []string{"https://evil.example"}},
		{name: "a subdomain", hops: []string{"https://objects.gitlab.example.com/a"}},
		{name: "another port", hops: []string{instance + ":8443/a"}},
		{name: "plain HTTP", hops: []string{"http://gitlab.example.com/a"}},
		{name: "a chain that left and came back", hops: []string{instance + "/a", "https://evil.example", instance + "/b"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := redirectedRequest(t, tt.hops, tt.authorization)

			errSent := errors.New("sent")
			var sent string
			transport := withBaseLogin(roundTripFunc(func(r *http.Request) (*http.Response, error) {
				sent = r.Header.Get("Authorization")
				return nil, errSent
			}), instance, url.UserPassword("proxy", baseLoginSecret))

			resp, err := transport.RoundTrip(req)
			if resp != nil {
				_ = resp.Body.Close()
			}
			if !errors.Is(err, errSent) {
				t.Fatalf("RoundTrip() = %v, want the base transport's answer", err)
			}
			if strings.HasPrefix(sent, "Basic ") != tt.want {
				t.Errorf("Authorization sent = %q, want the login sent = %v", sent, tt.want)
			}
			if tt.authorization != "" && sent != tt.authorization {
				t.Errorf("Authorization sent = %q, want %q kept", sent, tt.authorization)
			}
			if got := req.Header.Get("Authorization"); got != tt.authorization {
				t.Errorf("the caller's request was changed: Authorization = %q, want %q", got, tt.authorization)
			}
		})
	}
}
