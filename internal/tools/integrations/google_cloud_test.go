// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// google_cloud_test.go covers the two Google Cloud setup scripts: the route
// and query each sends, the script it reads, the hint a self-managed
// instance's 404 carries, the ceiling, the refusals before any request and
// the context each request carries.
package integrations

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// googleCloudScript is a script of the shape GitLab writes.
const googleCloudScript = "#!/bin/sh\ngcloud iam workload-identity-pools create gitlab\n```\n"

// googleCloudCalls are the two downloads, each with the input that reaches
// GitLab.
var googleCloudCalls = map[string]func(context.Context, *gitlab.Client) (GoogleCloudScriptOutput, error){
	"integration": func(ctx context.Context, c *gitlab.Client) (GoogleCloudScriptOutput, error) {
		return GetGoogleCloudIntegrationScript(ctx, c, GoogleCloudIntegrationScriptInput{
			ProjectID: "g/p", EnableGoogleCloudArtifactRegistry: new(true), GoogleCloudArtifactRegistryProjectID: "gcp-1",
		})
	},
	"runner": func(ctx context.Context, c *gitlab.Client) (GoogleCloudScriptOutput, error) {
		return GetGoogleCloudRunnerScript(ctx, c, GoogleCloudRunnerScriptInput{ProjectID: "g/p", GoogleCloudProjectID: "gcp-1"})
	},
}

// TestGoogleCloudScripts_SendTheirRouteAndReadTheScript holds each download
// to its route and query and to the script GitLab answered.
func TestGoogleCloudScripts_SendTheirRouteAndReadTheScript(t *testing.T) {
	want := map[string]struct{ path, query string }{
		"integration": {"/api/v4/projects/g%2Fp/google_cloud/setup/integrations.sh", "enable_google_cloud_artifact_registry=true&google_cloud_artifact_registry_project_id=gcp-1"},
		"runner":      {"/api/v4/projects/g%2Fp/google_cloud/setup/runner_deployment_project.sh", "google_cloud_project_id=gcp-1"},
	}
	for name, call := range googleCloudCalls {
		t.Run(name, func(t *testing.T) {
			var path, query atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path.Store(r.URL.EscapedPath())
				query.Store(r.URL.RawQuery)
				w.Header().Set("Content-Type", "text/plain")
				_, _ = w.Write([]byte(googleCloudScript))
			}))
			out, err := call(t.Context(), client)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if path.Load() != want[name].path || query.Load() != want[name].query {
				t.Errorf("request = %v?%v, want %s?%s", path.Load(), query.Load(), want[name].path, want[name].query)
			}
			if out.Script != googleCloudScript || out.SizeBytes != len(googleCloudScript) || out.ProjectID != "g/p" {
				t.Errorf("output = %+v, want the script", out)
			}
			md := FormatGoogleCloudScriptMarkdown(out)
			if !strings.Contains(md, "gcloud iam") || !strings.Contains(md, "````") {
				t.Errorf("markdown = %s, want the script in a fence longer than the one it holds", md)
			}
		})
	}
}

// TestGetGoogleCloudIntegrationScript_LeftOutRegistryFlag_SendsFalse holds
// the integration script to sending enable_google_cloud_artifact_registry
// when the caller leaves it out, as when the caller says false: GitLab
// declares at_least_one_of on that one parameter, so a request without it is
// refused with 400.
func TestGetGoogleCloudIntegrationScript_LeftOutRegistryFlag_SendsFalse(t *testing.T) {
	for name, enable := range map[string]*bool{"left out": nil, "false": new(false)} {
		t.Run(name, func(t *testing.T) {
			var query atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query.Store(r.URL.RawQuery)
				w.Header().Set("Content-Type", "text/plain")
				_, _ = w.Write([]byte(googleCloudScript))
			}))
			if _, err := GetGoogleCloudIntegrationScript(t.Context(), client, GoogleCloudIntegrationScriptInput{
				ProjectID: "g/p", EnableGoogleCloudArtifactRegistry: enable, GoogleCloudArtifactRegistryProjectID: "gcp-1",
			}); err != nil {
				t.Fatalf("error: %v", err)
			}
			if got := query.Load(); got != "enable_google_cloud_artifact_registry=false&google_cloud_artifact_registry_project_id=gcp-1" {
				t.Errorf("query = %v, want enable_google_cloud_artifact_registry=false beside the project", got)
			}
		})
	}
}

// TestGoogleCloudScripts_Refusals covers the hint a 404 and a refused
// permission carry, an error that is not a refusal, a script at the ceiling
// and one over it, and the context each request carries.
func TestGoogleCloudScripts_Refusals(t *testing.T) {
	for name, call := range googleCloudCalls {
		for reason, status := range map[string]int{" not found": http.StatusNotFound, " forbidden": http.StatusForbidden} {
			t.Run(name+reason, func(t *testing.T) {
				client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, status, `{"message":"refused"}`)
				}))
				if _, err := call(t.Context(), client); err == nil || !strings.Contains(err.Error(), "GitLab.com only") {
					t.Fatalf("error = %v, want the GitLab.com hint", err)
				}
			})
		}
		t.Run(name+" at the ceiling", func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(make([]byte, toolutil.MaxDownloadBytes))
			}))
			if out, err := call(t.Context(), client); err != nil || out.SizeBytes != toolutil.MaxDownloadBytes {
				t.Fatalf("script = %d bytes, %v, want it whole", out.SizeBytes, err)
			}
		})
		t.Run(name+" server error", func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusInternalServerError, `{"message":"boom"}`)
			}))
			if _, err := call(t.Context(), client); err == nil || strings.Contains(err.Error(), "GitLab.com only") {
				t.Fatalf("error = %v, want the plain error", err)
			}
		})
		t.Run(name+" too large", func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(make([]byte, toolutil.MaxDownloadBytes+1))
			}))
			if _, err := call(t.Context(), client); err == nil || !strings.Contains(err.Error(), "larger than the server downloads") {
				t.Fatalf("error = %v, want the ceiling's hint", err)
			}
		})
		t.Run(name+" context", func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(googleCloudScript))
			})
			if _, err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestDownloadGoogleCloudScript_PathThatCannotBeBuilt_ReturnsTheError verifies
// a request client-go cannot build is an error naming the operation.
func TestDownloadGoogleCloudScript_PathThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := downloadGoogleCloudScript(t.Context(), client, "google_cloud_script", "5", "projects/%zz/script", nil); err == nil || !strings.Contains(err.Error(), "google_cloud_script") {
		t.Errorf("downloadGoogleCloudScript() error = %v, want one naming the operation", err)
	}
}

// TestGoogleCloudScripts_RefuseBeforeAnyRequest covers the inputs refused,
// and a cancelled context, with no request sent.
func TestGoogleCloudScripts_RefuseBeforeAnyRequest(t *testing.T) {
	refused := map[string]func(context.Context, *gitlab.Client) error{
		"integration without project": func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetGoogleCloudIntegrationScript(ctx, c, GoogleCloudIntegrationScriptInput{GoogleCloudArtifactRegistryProjectID: "gcp-1"})
			return err
		},
		"integration without artifact registry project": func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetGoogleCloudIntegrationScript(ctx, c, GoogleCloudIntegrationScriptInput{ProjectID: "5", EnableGoogleCloudArtifactRegistry: new(false)})
			return err
		},
		"runner without project": func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetGoogleCloudRunnerScript(ctx, c, GoogleCloudRunnerScriptInput{GoogleCloudProjectID: "x"})
			return err
		},
		"runner without google cloud project": func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetGoogleCloudRunnerScript(ctx, c, GoogleCloudRunnerScriptInput{ProjectID: "5"})
			return err
		},
	}
	for name, call := range refused {
		t.Run(name, func(t *testing.T) {
			var hits atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
			}))
			if err := call(t.Context(), client); err == nil {
				t.Fatal("error = nil, want a refusal")
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Errorf("cancelled error = %v, want context.Canceled", err)
			}
			if hits.Load() != 0 {
				t.Errorf("%d requests sent, want none", hits.Load())
			}
		})
	}
}
