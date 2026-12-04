// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// terraform_namespace_test.go covers the download of a module version from a
// top-level group's namespace: the two requests it sends and how each is
// authenticated, the token it carries from the first to the second and
// never publishes, and its refusals.
package packageformats

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// The paths the two requests of a module version are sent to, and the
// token the mock mints.
const (
	namespaceLocationPath = "/api/v4/packages/terraform/modules/v1/my-group/infra/aws/1.0.0/download"
	namespaceFilePath     = "/api/v4/packages/terraform/modules/v1/my-group/infra/aws/1.0.0/file"
	mintedToken           = "eyJminted.jwt.value"
)

// namespaceInput names the module version every case downloads.
func namespaceInput() GroupTerraformModuleInput {
	return GroupTerraformModuleInput{ModuleNamespace: "my-group", ModuleName: "infra", ModuleSystem: "aws", ModuleVersion: "1.0.0"}
}

// namespaceRegistry is a mock of the two routes: the location route answers
// locationStatus and the location header given, the archive route fileStatus
// and the archive. It records what each request carried.
type namespaceRegistry struct {
	mu       sync.Mutex
	location sent
	file     sent
	hits     int
}

// newNamespaceRegistry returns a client for the mock.
func newNamespaceRegistry(t *testing.T, locationStatus int, location string, fileStatus int) (*gitlab.Client, *namespaceRegistry) {
	t.Helper()
	r := &namespaceRegistry{}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		auth := "private"
		if strings.HasPrefix(req.Header.Get("Authorization"), "Bearer ") {
			auth = "bearer"
		}
		got := sent{path: req.URL.EscapedPath(), query: req.URL.RawQuery, auth: auth}
		r.mu.Lock()
		r.hits++
		r.mu.Unlock()
		switch req.URL.Path {
		case namespaceLocationPath:
			r.mu.Lock()
			r.location = got
			r.mu.Unlock()
			if location != "" {
				w.Header().Set(terraformGetHeader, location)
			}
			w.WriteHeader(locationStatus)
		case namespaceFilePath:
			r.mu.Lock()
			r.file = got
			r.mu.Unlock()
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(fileStatus)
			_, _ = io.WriteString(w, "module archive")
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	return client, r
}

// requests returns what the two requests carried and how many were sent.
func (r *namespaceRegistry) requests() (location, file sent, hits int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.location, r.file, r.hits
}

// mintedLocation is the location GitLab answers, with the minted token.
func mintedLocation() string {
	return "/api/v4/packages/terraform/modules/v1/my-group/infra/aws/1.0.0/file?token=" + mintedToken + "&archive=tgz"
}

// TestGroupTerraformModuleDownload_SendsBothRequestsAndPublishesNoToken
// holds the download to terraform init's two requests: the location with
// the token as a Bearer, then the archive with the minted token alone, at a
// path built from the input rather than the location's. The archive's bytes
// are published, and the minted token nowhere.
func TestGroupTerraformModuleDownload_SendsBothRequestsAndPublishesNoToken(t *testing.T) {
	client, reg := newNamespaceRegistry(t, http.StatusNoContent, mintedLocation(), http.StatusOK)
	out, err := GroupTerraformModuleDownload(t.Context(), client, namespaceInput())
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	location, file, hits := reg.requests()
	if hits != 2 || location.path != namespaceLocationPath || location.auth != "bearer" || location.query != "" {
		t.Errorf("location request = %+v (%d requests), want the Bearer GET of %s", location, hits, namespaceLocationPath)
	}
	if file.path != namespaceFilePath || file.query != "token="+url.QueryEscape(mintedToken) {
		t.Errorf("archive request = %+v, want %s with the minted token alone", file, namespaceFilePath)
	}
	decoded, _ := base64.StdEncoding.DecodeString(out.ContentBase64)
	if string(decoded) != "module archive" || out.FileName != "infra-aws-1.0.0.tgz" || out.Location != "" {
		t.Errorf("output = %+v, want the archive's bytes and no location", out)
	}
	published, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal the output: %v", err)
	}
	if strings.Contains(string(published), mintedToken) {
		t.Errorf("output %s carries the minted token", published)
	}
}

// TestGroupTerraformModuleDownload_LocationWithoutToken_IsRefused refuses a
// location that names no token, which GitLab answers for a token it did not
// resolve, before any request to the archive.
func TestGroupTerraformModuleDownload_LocationWithoutToken_IsRefused(t *testing.T) {
	tests := []struct{ name, location string }{
		{name: "empty token", location: "/api/v4/packages/terraform/modules/v1/my-group/infra/aws/1.0.0/file?token=&archive=tgz"},
		{name: "no header"},
		{name: "unparsable", location: "%zz"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, reg := newNamespaceRegistry(t, http.StatusNoContent, tt.location, http.StatusOK)
			_, err := GroupTerraformModuleDownload(t.Context(), client, namespaceInput())
			if err == nil || !strings.Contains(err.Error(), "personal access token") {
				t.Fatalf("error = %v, want the no-token refusal", err)
			}
			if _, file, hits := reg.requests(); hits != 1 || file.path != "" {
				t.Errorf("%d requests, archive %+v; want the location request alone", hits, file)
			}
		})
	}
}

// TestGroupTerraformModuleDownload_Refusals_CarryTheirHint covers what each
// refusal says: the location route's 401 or 403 names the Bearer it reads,
// its 404 the namespace, and the archive route's refusal its own. Each is
// wrapped once, so it names the operation once and carries one hint, never
// the Basic-auth hint of the other registry routes beside the Bearer one.
func TestGroupTerraformModuleDownload_Refusals_CarryTheirHint(t *testing.T) {
	tests := []struct {
		name                       string
		locationStatus, fileStatus int
		want, notWant              string
	}{
		{name: "location unauthorized", locationStatus: http.StatusUnauthorized, fileStatus: http.StatusOK, want: "OAuth session is refused", notWant: hintUnauthorized},
		{name: "location forbidden", locationStatus: http.StatusForbidden, fileStatus: http.StatusOK, want: "OAuth session is refused", notWant: hintUnauthorized},
		{name: "location not found", locationStatus: http.StatusNotFound, fileStatus: http.StatusOK, want: "top-level group", notWant: hintNamespaceUnauthorized},
		{name: "archive unauthorized", locationStatus: http.StatusNoContent, fileStatus: http.StatusUnauthorized, want: "registry refused the token", notWant: hintNamespaceUnauthorized},
		{name: "archive not found", locationStatus: http.StatusNoContent, fileStatus: http.StatusNotFound, want: "top-level group", notWant: hintNamespaceUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := newNamespaceRegistry(t, tt.locationStatus, mintedLocation(), tt.fileStatus)
			_, err := GroupTerraformModuleDownload(t.Context(), client, namespaceInput())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to say %q", err, tt.want)
			}
			said := err.Error()
			if strings.Contains(said, tt.notWant) {
				t.Errorf("error %q carries the hint %q of another refusal", said, tt.notWant)
			}
			if n := strings.Count(said, opTerraformNamespace); n != 1 {
				t.Errorf("error %q names the operation %d times, want it wrapped once", said, n)
			}
			if n := strings.Count(said, "Suggestion:"); n != 1 {
				t.Errorf("error %q carries %d suggestions, want one", said, n)
			}
			if strings.Contains(said, mintedToken) {
				t.Errorf("error %q carries the minted token", said)
			}
		})
	}
}

// TestGroupTerraformModuleDownload_ArchiveTransportFailure_KeepsTheTokenOut
// drives the whole download to a transport failure of the archive request,
// after the location route minted the token: the connection dropped before
// any answer, and the caller's context ended while the request waited. The
// URL net/http names in either error carries the token in its query, and the
// error the handler returns, which reaches the model and the log, must not.
func TestGroupTerraformModuleDownload_ArchiveTransportFailure_KeepsTheTokenOut(t *testing.T) {
	tests := []struct {
		name string
		// archive answers the archive request; cancel ends the call's context.
		archive func(w http.ResponseWriter, r *http.Request, cancel context.CancelFunc)
	}{
		{name: "connection dropped", archive: func(http.ResponseWriter, *http.Request, context.CancelFunc) {
			panic(http.ErrAbortHandler)
		}},
		{name: "context cancelled", archive: func(_ http.ResponseWriter, r *http.Request, cancel context.CancelFunc) {
			cancel()
			<-r.Context().Done()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case namespaceLocationPath:
					w.Header().Set(terraformGetHeader, mintedLocation())
					w.WriteHeader(http.StatusNoContent)
				case namespaceFilePath:
					tt.archive(w, r, cancel)
				default:
					w.WriteHeader(http.StatusTeapot)
				}
			}))
			_, err := GroupTerraformModuleDownload(ctx, client, namespaceInput())
			if err == nil {
				t.Fatal("error = nil, want the archive request's failure")
			}
			if strings.Contains(err.Error(), mintedToken) {
				t.Errorf("error %q carries the minted token", err)
			}
		})
	}
}

// TestWithoutQuery_TransportError_DropsTheToken holds the archive route's
// transport error, whose URL net/http renders whole, to its path alone, and
// leaves an error that names no URL as it was. The handler's own path to it
// is held by TestGroupTerraformModuleDownload_ArchiveTransportFailure_KeepsTheTokenOut.
func TestWithoutQuery_TransportError_DropsTheToken(t *testing.T) {
	transport := &url.Error{Op: "Get", URL: "https://gitlab.example.com" + namespaceFilePath + "?token=" + mintedToken, Err: errors.New("connection reset")}
	if got := withoutQuery(transport).Error(); strings.Contains(got, mintedToken) || !strings.Contains(got, namespaceFilePath) {
		t.Errorf("withoutQuery() = %q, want the path without the token", got)
	}
	unparsable := &url.Error{Op: "Get", URL: "https://gitlab.example.com/%zz?token=" + mintedToken, Err: errors.New("connection reset")}
	if got := withoutQuery(unparsable).Error(); strings.Contains(got, mintedToken) {
		t.Errorf("withoutQuery() = %q, want the unparsable URL withheld", got)
	}
	plain := errors.New("plain")
	if got := withoutQuery(plain); !errors.Is(got, plain) {
		t.Errorf("withoutQuery() = %v, want the error unchanged", got)
	}
}

// TestGroupTerraformModuleDownload_RefusesBeforeAnyRequest covers the
// coordinates refused before anything is sent: an empty one, and one that
// would name another route.
func TestGroupTerraformModuleDownload_RefusesBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*GroupTerraformModuleInput)
	}{
		{name: "no namespace", mutate: func(in *GroupTerraformModuleInput) { in.ModuleNamespace = "" }},
		{name: "namespace traversal", mutate: func(in *GroupTerraformModuleInput) { in.ModuleNamespace = ".." }},
		{name: "no name", mutate: func(in *GroupTerraformModuleInput) { in.ModuleName = " " }},
		{name: "no system", mutate: func(in *GroupTerraformModuleInput) { in.ModuleSystem = "" }},
		{name: "no version", mutate: func(in *GroupTerraformModuleInput) { in.ModuleVersion = "" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, reg := newNamespaceRegistry(t, http.StatusNoContent, mintedLocation(), http.StatusOK)
			input := namespaceInput()
			tt.mutate(&input)
			if _, err := GroupTerraformModuleDownload(t.Context(), client, input); err == nil {
				t.Fatal("error = nil, want a refusal")
			}
			if _, _, hits := reg.requests(); hits != 0 {
				t.Errorf("%d requests sent, want none", hits)
			}
		})
	}
	t.Run("cancelled context", func(t *testing.T) {
		client, _ := newNamespaceRegistry(t, http.StatusNoContent, mintedLocation(), http.StatusOK)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := GroupTerraformModuleDownload(ctx, client, namespaceInput()); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
	})
}

// TestGroupTerraformModuleDownload_CarriesTheCallersContext holds the first
// request to the handler's context.
func TestGroupTerraformModuleDownload_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(terraformGetHeader, mintedLocation())
		w.WriteHeader(http.StatusNoContent)
	})
	if _, err := GroupTerraformModuleDownload(ctx, client, namespaceInput()); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}
