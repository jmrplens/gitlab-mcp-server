// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// url_configurations_test.go covers the four URL configuration actions of an
// agent for Kubernetes: the route, method and body each sends, the entity
// they publish (never the client key), the refusals before any request, the
// hints GitLab's refusals carry and the context each request carries.
package clusteragents

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// urlConfigBodyJSON is one API::Entities::Clusters::AgentUrlConfiguration of
// JWT authentication.
const urlConfigBodyJSON = `{"id":3,"agent_id":5,"url":"grpcs://agent.example.com:443","public_key":"cHVi","client_cert":null,"ca_cert":"-----BEGIN CERTIFICATE-----","tls_host":"agent.example.com"}`

// urlRequest is what one request carried.
type urlRequest struct {
	method, path, body string
}

// urlConfigClient answers every request with status and body and stores what
// the request carried.
func urlConfigClient(t *testing.T, status int, body string, got *atomic.Value) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		got.Store(urlRequest{method: r.Method, path: r.URL.EscapedPath(), body: string(sent)})
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
}

// TestURLConfig_Actions_SendTheirRequest holds each action to its method,
// route and body, and to the configuration it publishes.
func TestURLConfig_Actions_SendTheirRequest(t *testing.T) {
	tests := []struct {
		name   string
		status int
		answer string
		call   func(context.Context, *gitlabclient.Client) (URLConfigOutput, error)
		want   urlRequest
	}{
		{name: "list", status: http.StatusOK, answer: "[" + urlConfigBodyJSON + "]", call: func(ctx context.Context, c *gitlabclient.Client) (URLConfigOutput, error) {
			out, err := ListURLConfigs(ctx, c, URLConfigListInput{ProjectID: "group/project", AgentID: 5})
			if len(out.URLConfigurations) != 1 {
				return URLConfigOutput{}, err
			}
			return out.URLConfigurations[0], err
		}, want: urlRequest{method: http.MethodGet, path: "/api/v4/projects/group%2Fproject/cluster_agents/5/url_configurations"}},
		{name: "get", status: http.StatusOK, answer: urlConfigBodyJSON, call: func(ctx context.Context, c *gitlabclient.Client) (URLConfigOutput, error) {
			return GetURLConfig(ctx, c, URLConfigInput{ProjectID: "1", AgentID: 5, URLConfigurationID: 3})
		}, want: urlRequest{method: http.MethodGet, path: "/api/v4/projects/1/cluster_agents/5/url_configurations/3"}},
		{name: "create", status: http.StatusCreated, answer: urlConfigBodyJSON, call: func(ctx context.Context, c *gitlabclient.Client) (URLConfigOutput, error) {
			return CreateURLConfig(ctx, c, URLConfigCreateInput{ProjectID: "1", AgentID: 5, URL: "grpcs://agent.example.com:443", TLSHost: "agent.example.com"})
		}, want: urlRequest{
			method: http.MethodPost, path: "/api/v4/projects/1/cluster_agents/5/url_configurations",
			body: `{"url":"grpcs://agent.example.com:443","tls_host":"agent.example.com"}`,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			out, err := tt.call(t.Context(), urlConfigClient(t, tt.status, tt.answer, &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			sent := got.Load().(urlRequest)
			if sent.method != tt.want.method || sent.path != tt.want.path || strings.TrimSpace(sent.body) != tt.want.body {
				t.Errorf("request = %+v, want %+v", sent, tt.want)
			}
			if out.ID != 3 || out.AgentID != 5 || out.PublicKey != "cHVi" || out.TLSHost != "agent.example.com" || out.ClientCert != "" {
				t.Errorf("output = %+v, want the configuration GitLab answered", out)
			}
		})
	}
}

// TestURLConfig_Create_SendsTheClientKeyAndNeverPublishesIt holds the mTLS
// create to sending the key it was given, while the output has no field that
// could carry it.
func TestURLConfig_Create_SendsTheClientKeyAndNeverPublishesIt(t *testing.T) {
	var got atomic.Value
	out, err := CreateURLConfig(t.Context(), urlConfigClient(t, http.StatusCreated, urlConfigBodyJSON, &got), URLConfigCreateInput{
		ProjectID: "1", AgentID: 5, URL: "grpcs://a", ClientCert: "CERT", ClientKey: "PRIVATE-KEY", CACert: "CA", TLSHost: "a",
	})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if sent := got.Load().(urlRequest); !strings.Contains(sent.body, `"client_key":"PRIVATE-KEY"`) || !strings.Contains(sent.body, `"client_cert":"CERT"`) ||
		!strings.Contains(sent.body, `"ca_cert":"CA"`) || !strings.Contains(sent.body, `"tls_host":"a"`) {
		t.Errorf("body = %s, want the certificates, the key and the TLS host", sent.body)
	}
	if md := FormatURLConfigMarkdown(out); strings.Contains(md, "PRIVATE-KEY") {
		t.Errorf("markdown shows the client key:\n%s", md)
	}
}

// TestURLConfig_Delete_ReportsTheDelete holds the delete to its route and the
// outcome it reports for GitLab's 204.
func TestURLConfig_Delete_ReportsTheDelete(t *testing.T) {
	var got atomic.Value
	out, err := DeleteURLConfig(t.Context(), urlConfigClient(t, http.StatusNoContent, "", &got), URLConfigInput{ProjectID: "1", AgentID: 5, URLConfigurationID: 3})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if sent := got.Load().(urlRequest); sent.method != http.MethodDelete || sent.path != "/api/v4/projects/1/cluster_agents/5/url_configurations/3" {
		t.Errorf("request = %+v", sent)
	}
	if !out.Success || !strings.Contains(out.Message, "URL configuration 3 of agent 5") {
		t.Errorf("output = %+v", out)
	}
}

// TestURLConfig_List_Empty_PublishesAnEmptyList holds an empty answer, and one
// that names no list, to an empty list rather than a null one.
func TestURLConfig_List_Empty_PublishesAnEmptyList(t *testing.T) {
	for _, body := range []string{"[]", "null"} {
		t.Run(body, func(t *testing.T) {
			var got atomic.Value
			out, err := ListURLConfigs(t.Context(), urlConfigClient(t, http.StatusOK, body, &got), URLConfigListInput{ProjectID: "1", AgentID: 5})
			if err != nil || out.URLConfigurations == nil || len(out.URLConfigurations) != 0 {
				t.Errorf("output = %+v, error = %v, want an empty list", out, err)
			}
		})
	}
}

// TestURLConfig_RequestNotBuilt_EndsTheAction verifies a request the client
// refuses to build ends each action with that error under its own operation,
// the action's one request being the refused one.
func TestURLConfig_RequestNotBuilt_EndsTheAction(t *testing.T) {
	const listPath = "/api/v4/projects/1/cluster_agents/5/url_configurations"
	one := URLConfigInput{ProjectID: "1", AgentID: 5, URLConfigurationID: 3}
	tests := []struct {
		op, method, path string
		call             func(context.Context, *gitlabclient.Client) error
	}{
		{op: opURLConfigList, method: http.MethodGet, path: listPath, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListURLConfigs(ctx, c, URLConfigListInput{ProjectID: "1", AgentID: 5})
			return err
		}},
		{op: opURLConfigGet, method: http.MethodGet, path: listPath + "/3", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetURLConfig(ctx, c, one)
			return err
		}},
		{op: opURLConfigCreate, method: http.MethodPost, path: listPath, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateURLConfig(ctx, c, URLConfigCreateInput{ProjectID: "1", AgentID: 5, URL: "grpcs://a"})
			return err
		}},
		{op: opURLConfigDelete, method: http.MethodDelete, path: listPath + "/3", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeleteURLConfig(ctx, c, one)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.op, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, tt.method, tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want it under %q", err, tt.op)
			}
		})
	}
}

// TestURLConfig_Refusals_CarryTheirHints holds the 404 GitLab answers while
// receptive agents are off, and a refused body, to their hints.
func TestURLConfig_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		name   string
		status int
		want   string
	}{
		{name: "not served", status: http.StatusNotFound, want: "receptive_cluster_agents_enabled"},
		{name: "refused body", status: http.StatusBadRequest, want: "never both"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			_, err := CreateURLConfig(t.Context(), urlConfigClient(t, tt.status, `{"message":"refused"}`, &got), URLConfigCreateInput{ProjectID: "1", AgentID: 5, URL: "grpcs://a"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestURLConfig_Refusals_SendNothing holds every refusal before a request to
// the parameter it names.
func TestURLConfig_Refusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	}))
	tests := []struct {
		name, want string
		call       func(context.Context) error
	}{
		{name: "list without agent", want: "agent_id", call: func(ctx context.Context) error {
			_, err := ListURLConfigs(ctx, client, URLConfigListInput{ProjectID: "1"})
			return err
		}},
		{name: "get without configuration", want: "url_configuration_id", call: func(ctx context.Context) error {
			_, err := GetURLConfig(ctx, client, URLConfigInput{ProjectID: "1", AgentID: 5})
			return err
		}},
		{name: "delete without agent", want: "agent_id", call: func(ctx context.Context) error {
			_, err := DeleteURLConfig(ctx, client, URLConfigInput{ProjectID: "1", URLConfigurationID: 3})
			return err
		}},
		{name: "create without url", want: "url", call: func(ctx context.Context) error {
			_, err := CreateURLConfig(ctx, client, URLConfigCreateInput{ProjectID: "1", AgentID: 5})
			return err
		}},
		{name: "create without project", want: "project_id", call: func(ctx context.Context) error {
			_, err := CreateURLConfig(ctx, client, URLConfigCreateInput{AgentID: 5, URL: "grpcs://a"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(t.Context()); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %s", err, tt.want)
			}
		})
	}
}

// TestURLConfig_Requests_CarryTheCallersContext proves each action hands its
// context to the request it sends.
func TestURLConfig_Requests_CarryTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{name: "list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListURLConfigs(ctx, c, URLConfigListInput{ProjectID: "1", AgentID: 5})
			return err
		}},
		{name: "get", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetURLConfig(ctx, c, URLConfigInput{ProjectID: "1", AgentID: 5, URLConfigurationID: 3})
			return err
		}},
		{name: "create", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateURLConfig(ctx, c, URLConfigCreateInput{ProjectID: "1", AgentID: 5, URL: "grpcs://a"})
			return err
		}},
		{name: "delete", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeleteURLConfig(ctx, c, URLConfigInput{ProjectID: "1", AgentID: 5, URLConfigurationID: 3})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}
