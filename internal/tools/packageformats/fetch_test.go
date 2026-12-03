// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// fetch_test.go covers what every registry read shares: the request it
// records for the other tests, the ceiling a body is read under, the hint
// each refusal carries, the context a request carries, and the escaping and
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
// body above the ceiling, a 401 of a Basic route in an OAuth session, a
// permission refusal, and a 404.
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

// TestOwnerBasicAuth_RefusedOwnerRead_StopsBeforeTheDownload holds a
// download whose owner read GitLab refuses to that refusal, with no request
// to the registry.
func TestOwnerBasicAuth_RefusedOwnerRead_StopsBeforeTheDownload(t *testing.T) {
	var registryHits int
	var mu sync.Mutex
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/api/v4/user" {
			testutil.RespondJSON(w, http.StatusUnauthorized, `{"message":"401 Unauthorized"}`)
			return
		}
		mu.Lock()
		registryHits++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	_, err := DebianFileDownload(t.Context(), client, DebianFileInput{
		ProjectID: "1", Distribution: "sid", Letter: "m", PackageName: "m", PackageVersion: "1.0", FileName: "m.deb",
	})
	if err == nil || !strings.Contains(err.Error(), opDebian) {
		t.Fatalf("error = %v, want the owner read's refusal under %s", err, opDebian)
	}
	mu.Lock()
	defer mu.Unlock()
	if registryHits != 0 {
		t.Errorf("sent %d registry requests after the owner read failed", registryHits)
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
