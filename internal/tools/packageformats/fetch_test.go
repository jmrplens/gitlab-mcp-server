// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// fetch_test.go covers what every registry read shares: the request it
// records for the other tests, the ceiling a body is read under, the hint
// each refusal carries, a request that cannot be built, the context a request
// carries, the owner read some of them need first, and the escaping and
// refusals of the coordinates a route takes.
package packageformats

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ownerUsername is the username the mock answers GET /user with, which the
// Basic routes that hold the username to the token are sent.
const ownerUsername = "alice"

// sent is what the registry request carried: its escaped path, its query,
// and how it was authenticated.
type sent struct {
	path, query, auth, symbolChecksum string
}

// registry is a mock that answers GET /user with the token's owner and every
// other request with status and body, recording the last such request.
type registry struct {
	mu   sync.Mutex
	last sent
	hits int
}

// newRegistry returns a client for a registry mock answering status, body
// and the extra response headers given.
func newRegistry(t *testing.T, status int, body string, headers map[string]string) (*gitlab.Client, *registry) {
	t.Helper()
	r := &registry{}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/api/v4/user" {
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"username":"`+ownerUsername+`"}`)
			return
		}
		auth := "private"
		if user, _, ok := req.BasicAuth(); ok {
			auth = "basic:" + user
		} else if strings.HasPrefix(req.Header.Get("Authorization"), "Bearer ") {
			auth = "bearer"
		}
		r.mu.Lock()
		r.last = sent{path: req.URL.EscapedPath(), query: req.URL.RawQuery, auth: auth, symbolChecksum: req.Header.Get("Symbolchecksum")}
		r.hits++
		r.mu.Unlock()
		for name, value := range headers {
			w.Header().Set(name, value)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	return client, r
}

// request returns what the last registry request carried and how many there
// were.
func (r *registry) request() (sent, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last, r.hits
}

// TestFetch_Refusals_CarryTheirHint covers the hint each refusal carries: a
// body above the ceiling, a 401 of a Basic route in an OAuth session and of
// no other route or session, a permission refusal, and a 404.
func TestFetch_Refusals_CarryTheirHint(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		body     string
		bearer   bool
		how      fetchOptions
		wantText string
	}{
		{name: "too large", status: http.StatusOK, body: strings.Repeat("x", toolutil.MaxDownloadBytes+1), how: fetchOptions{op: "op"}, wantText: "too large"},
		{name: "basic route in an oauth session", status: http.StatusUnauthorized, bearer: true, how: fetchOptions{op: "op", basic: true}, wantText: "OAuth session"},
		{name: "basic route forbidden in an oauth session", status: http.StatusForbidden, bearer: true, how: fetchOptions{op: "op", basic: true}, wantText: "read_registry"},
		{name: "basic route refusing a personal access token", status: http.StatusUnauthorized, how: fetchOptions{op: "op", basic: true}, wantText: "read_registry"},
		{name: "another route in an oauth session", status: http.StatusUnauthorized, bearer: true, how: fetchOptions{op: "op"}, wantText: "read_registry"},
		{name: "permission refusal", status: http.StatusForbidden, how: fetchOptions{op: "op"}, wantText: "read_registry"},
		{name: "not found", status: http.StatusNotFound, how: fetchOptions{op: "op", notFound: "verify the coordinates"}, wantText: "verify the coordinates"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			})
			client := testutil.NewTestClient(t, handler)
			if tt.bearer {
				client = testutil.NewOAuthTestClient(t, handler)
			}
			_, _, err := fetch(t.Context(), client, fmt.Sprintf(rubygemPath, "1", "x.gem"), tt.how)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("fetch() error = %v, want one naming %q", err, tt.wantText)
			}
		})
	}
}

// TestFetch_BodyAtTheCeiling_IsReturnedWhole holds the ceiling to its own
// size: a file of exactly that many bytes is returned, every byte of it.
func TestFetch_BodyAtTheCeiling_IsReturnedWhole(t *testing.T) {
	client, _ := newRegistry(t, http.StatusOK, strings.Repeat("x", toolutil.MaxDownloadBytes), nil)
	data, _, err := fetch(t.Context(), client, fmt.Sprintf(rubygemPath, "1", "x.gem"), fetchOptions{op: "op"})
	if err != nil || len(data) != toolutil.MaxDownloadBytes {
		t.Fatalf("fetch() = %d bytes, %v, want the %d GitLab answered", len(data), err, toolutil.MaxDownloadBytes)
	}
}

// TestRequests_NotBuilt_EndTheAction holds each of the three shapes a
// registry is read in, a file, a document and a ping, to a request that could
// not be built: the call ends in that failure under its own operation, having
// asked for that one request.
func TestRequests_NotBuilt_EndTheAction(t *testing.T) {
	tests := []struct {
		name     string
		call     func(context.Context, *gitlab.Client) error
		wantOp   string
		wantPath string
	}{
		{name: "download", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := MavenFileDownload(ctx, c, MavenFileInput{ProjectID: "1", Path: "a/b/1.0", FileName: "b.jar"})
			return err
		}, wantOp: opMaven, wantPath: "/api/v4/projects/1/packages/maven/a/b/1.0/b.jar"},
		{name: "document", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := NugetIndex(ctx, c, NugetProjectInput{ProjectID: "12"})
			return err
		}, wantOp: opNugetIndex, wantPath: "/api/v4/projects/12/packages/nuget/index"},
		{name: "ping", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ConanPingInstance(ctx, c, ConanPingInstanceInput{})
			return err
		}, wantOp: opConanPing, wantPath: "/api/v4/packages/conan/v1/ping"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, http.MethodGet, tt.wantPath)
			if err == nil || !strings.HasPrefix(err.Error(), tt.wantOp+":") {
				t.Errorf("error = %v, want one under %s", err, tt.wantOp)
			}
		})
	}
}

// TestFetch_CarriesTheCallersContext holds a registry request, and the read
// of the token's owner before one, to the handler's context.
func TestFetch_CarriesTheCallersContext(t *testing.T) {
	t.Run("download", func(t *testing.T) {
		ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "x")
		})
		if _, err := MavenFileDownload(ctx, client, MavenFileInput{ProjectID: "1", Path: "a/b/1.0", FileName: "b.jar"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
	})
	t.Run("owner read", func(t *testing.T) {
		ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, `{"username":"alice"}`)
		})
		if _, err := RubygemDownload(ctx, client, RubygemInput{ProjectID: "1", FileName: "g.gem"}); err == nil {
			t.Fatal("RubygemDownload() answered under a cancelled context")
		}
		if _, err := RpmFileDownload(ctx, client, RpmFileInput{ProjectID: "1", PackageFileID: 2, FileName: "r.rpm"}); err == nil {
			t.Fatal("RpmFileDownload() answered under a cancelled context")
		}
	})
	t.Run("ping", func(t *testing.T) {
		ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
		if _, err := ConanPingInstance(ctx, client, ConanPingInstanceInput{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
	})
}

// TestOwnerBasicAuth_RefusedOwnerRead_StopsBeforeTheDownload holds every
// download that names the token's owner, those whose request downloadCases
// authenticates as that owner, to the refusal of the read that names it, with
// no request to the registry.
func TestOwnerBasicAuth_RefusedOwnerRead_StopsBeforeTheDownload(t *testing.T) {
	operations := map[string]string{
		"nuget package": opNuget, "rpm file": opRpm, "debian project": opDebian, "debian group": opDebian,
		"terraform latest": opTerraform, "terraform version": opTerraform,
	}
	reached := 0
	for _, tt := range downloadCases() {
		if tt.want.auth != "basic:"+ownerUsername {
			continue
		}
		reached++
		t.Run(tt.name, func(t *testing.T) {
			var registryHits atomic.Int64
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.URL.Path == "/api/v4/user" {
					testutil.RespondJSON(w, http.StatusUnauthorized, `{"message":"401 Unauthorized"}`)
					return
				}
				registryHits.Add(1)
				w.WriteHeader(http.StatusOK)
			}))
			_, err := tt.call(t.Context(), client)
			if !toolutil.IsHTTPStatus(err, http.StatusUnauthorized) || !strings.HasPrefix(err.Error(), operations[tt.name]+":") {
				t.Errorf("error = %v, want the owner read's 401 under %q", err, operations[tt.name])
			}
			if hits := registryHits.Load(); hits != 0 {
				t.Errorf("sent %d registry requests after the owner read failed", hits)
			}
		})
	}
	if reached != len(operations) {
		t.Errorf("%d downloads read the token's owner, want the %d named here", reached, len(operations))
	}
}

// TestSegments_RefuseWhatNamesAnotherRoute covers the coordinate escaping: a
// slash kept between segments and escaped inside one, and an empty value or
// a dot segment refused.
func TestSegments_RefuseWhatNamesAnotherRoute(t *testing.T) {
	if got, err := segments("op", "path", "/com/my co/app/1.0/"); err != nil || got.String() != "com/my%20co/app/1.0" {
		t.Errorf("segments() = %q, %v", got, err)
	}
	if got, err := segment("op", "f", "a/b"); err != nil || got.String() != "a%2Fb" {
		t.Errorf("segment() = %q, %v", got, err)
	}
	for _, value := range []string{"", " ", "a/../b", ".."} {
		t.Run(value, func(t *testing.T) {
			if _, err := segments("op", "path", value); err == nil {
				t.Errorf("segments(%q) was not refused", value)
			}
			if _, err := segment("op", "f", value); err == nil {
				t.Errorf("segment(%q) was not refused", value)
			}
		})
	}
}
