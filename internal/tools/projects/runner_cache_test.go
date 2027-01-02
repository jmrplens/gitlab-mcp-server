// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// runner_cache_test.go holds the tests of the action that clears a project's
// CI/CD runner caches through client-go's Projects.ClearRunnerCache, which
// sends GitLab's runnerCacheClear mutation for the project's numeric ID.
package projects

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// runnerCacheGitLab stands in for GitLab: it answers the project lookup with
// lookupStatus and lookupBody, the mutation with mutationStatus and
// mutationBody, and records every request and the projectId each mutation
// named, for the test to read after the call returns.
type runnerCacheGitLab struct {
	lookupStatus   int
	lookupBody     string
	mutationStatus int
	mutationBody   string

	mu         sync.Mutex
	requests   []string
	projectIDs []any
}

// ServeHTTP answers one request and records it.
func (g *runnerCacheGitLab) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.requests = append(g.requests, r.Method+" "+r.URL.EscapedPath())
	g.mu.Unlock()
	if r.Method == http.MethodPost && r.URL.Path == "/api/graphql" {
		vars, err := testutil.ParseGraphQLVariables(r)
		if err == nil {
			if input, ok := vars["input"].(map[string]any); ok {
				g.mu.Lock()
				g.projectIDs = append(g.projectIDs, input["projectId"])
				g.mu.Unlock()
			}
		}
		testutil.RespondJSON(w, g.mutationStatus, g.mutationBody)
		return
	}
	testutil.RespondJSON(w, g.lookupStatus, g.lookupBody)
}

// sent returns the requests recorded so far.
func (g *runnerCacheGitLab) sent() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.requests)
}

// named returns the projectId of every mutation recorded so far.
func (g *runnerCacheGitLab) named() []any {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.projectIDs)
}

// clearedBody is GitLab's answer to a runnerCacheClear it ran.
const clearedBody = `{"data":{"runnerCacheClear":{"errors":[]}}}`

// TestClearRunnerCacheOutput_EachWayOfNamingTheProject_SendsTheMutationForItsID
// verifies a numeric project_id goes straight to the mutation, a path is read
// into its ID first, and both answer the success message naming the project
// as the caller wrote it.
func TestClearRunnerCacheOutput_EachWayOfNamingTheProject_SendsTheMutationForItsID(t *testing.T) {
	for _, tc := range []struct {
		name      string
		projectID toolutil.StringOrInt
		requests  []string
	}{
		{name: "numeric ID", projectID: "42", requests: []string{"POST /api/graphql"}},
		{name: "path", projectID: "top/app", requests: []string{"GET /api/v4/projects/top%2Fapp", "POST /api/graphql"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gitlab := &runnerCacheGitLab{
				lookupStatus: http.StatusOK, lookupBody: `{"id":42,"path_with_namespace":"top/app"}`,
				mutationStatus: http.StatusOK, mutationBody: clearedBody,
			}
			client := testutil.NewTestClient(t, gitlab)

			out, err := ClearRunnerCacheOutput(t.Context(), client, ClearRunnerCacheInput{ProjectID: tc.projectID})
			if err != nil {
				t.Fatalf("ClearRunnerCacheOutput() error = %v", err)
			}
			if want := "Runner caches cleared for project " + string(tc.projectID); out.Status != statusSuccess || out.Message != want {
				t.Errorf("ClearRunnerCacheOutput() = %+v, want status %q and message %q", out, statusSuccess, want)
			}
			if got := gitlab.sent(); !slices.Equal(got, tc.requests) {
				t.Errorf("requests = %q, want %q", got, tc.requests)
			}
			if got := gitlab.named(); !slices.Equal(got, []any{"gid://gitlab/Project/42"}) {
				t.Errorf("the mutation named %v, want only gid://gitlab/Project/42", got)
			}
		})
	}
}

// TestClearRunnerCache_AValueNoProjectCanHave_IsRefusedWithoutARequest
// verifies nothing, zero and a negative number name the field and send
// nothing.
func TestClearRunnerCache_AValueNoProjectCanHave_IsRefusedWithoutARequest(t *testing.T) {
	for _, value := range []toolutil.StringOrInt{"", "0", "-1"} {
		t.Run("refused "+string(value), func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			err := ClearRunnerCache(t.Context(), client, ClearRunnerCacheInput{ProjectID: value})
			if err == nil || !strings.Contains(err.Error(), "project_id is required") {
				t.Errorf("ClearRunnerCache(%q) error = %v, want project_id is required", value, err)
			}
		})
	}
}

// TestClearRunnerCache_EachRefusal_SaysWhatItMeans verifies a refusal of the
// mutation among GraphQL's top-level errors names the role it takes; a request
// the endpoint refuses, which refuses the credential before any role is read,
// an error the payload carries and a path no project has are reported as
// GitLab put them, without that hint.
func TestClearRunnerCache_EachRefusal_SaysWhatItMeans(t *testing.T) {
	const refused = `{"data":{"runnerCacheClear":null},"errors":[{"message":"The resource that you are attempting to access does not exist or you don't have permission to perform this action"}]}`
	for _, tc := range []struct {
		name      string
		projectID toolutil.StringOrInt
		gitlab    *runnerCacheGitLab
		want      string
		roleHint  bool
	}{
		{
			name: "refused among the top-level errors", projectID: "42",
			gitlab:   &runnerCacheGitLab{mutationStatus: http.StatusOK, mutationBody: refused},
			want:     "don't have permission",
			roleHint: true,
		},
		{
			name: "refused request", projectID: "42",
			gitlab: &runnerCacheGitLab{mutationStatus: http.StatusForbidden, mutationBody: `{"message":"403 Forbidden"}`},
			want:   "403",
		},
		{
			name: "an error of the payload", projectID: "42",
			gitlab: &runnerCacheGitLab{mutationStatus: http.StatusOK, mutationBody: `{"data":{"runnerCacheClear":{"errors":["the cache could not be cleared"]}}}`},
			want:   "the cache could not be cleared",
		},
		{
			name: "a path no project has", projectID: "top/gone",
			gitlab: &runnerCacheGitLab{lookupStatus: http.StatusNotFound, lookupBody: `{"message":"404 Project Not Found"}`},
			want:   "no project with this path",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tc.gitlab)
			err := ClearRunnerCache(t.Context(), client, ClearRunnerCacheInput{ProjectID: tc.projectID})
			if err == nil || !strings.HasPrefix(err.Error(), opClearRunnerCache+":") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ClearRunnerCache() error = %v, want %q under the operation's label", err, tc.want)
			}
			if got := strings.Contains(err.Error(), hintClearRunnerCacheRole); got != tc.roleHint {
				t.Errorf("the error names the role %t, want %t: %v", got, tc.roleHint, err)
			}
		})
	}
}

// TestClearRunnerCache_FirstRequest_CarriesTheCallersContext verifies the
// first request of each way of naming the project, the mutation for an ID and
// the lookup for a path, is sent with the caller's context.
func TestClearRunnerCache_FirstRequest_CarriesTheCallersContext(t *testing.T) {
	for _, projectID := range []toolutil.StringOrInt{"42", "top/app"} {
		t.Run(string(projectID), func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"id":42}`)
			})
			if err := ClearRunnerCache(ctx, client, ClearRunnerCacheInput{ProjectID: projectID}); !errors.Is(err, context.Canceled) {
				t.Errorf("ClearRunnerCache() error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestClearRunnerCache_CancelledContext_SendsNothing verifies a context that
// already ended stops the call before any request.
func TestClearRunnerCache_CancelledContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ClearRunnerCacheOutput(ctx, client, ClearRunnerCacheInput{ProjectID: "42"}); !errors.Is(err, context.Canceled) {
		t.Errorf("ClearRunnerCacheOutput() error = %v, want context.Canceled", err)
	}
}
