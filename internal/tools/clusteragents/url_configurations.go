// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package clusteragents

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of an agent's URL configurations
// (ee/lib/api/clusters/agent_url_configurations.rb), with the project's
// escaped ID or path, the agent's ID, and the configuration's ID where one is
// named, in their segments. client-go models none of them, so each request is
// built here.
const (
	urlConfigurationsPathFormat = "projects/%s/cluster_agents/%d/url_configurations"
	urlConfigurationPathFormat  = "projects/%s/cluster_agents/%d/url_configurations/%d"
)

// The operations the URL configuration actions wrap their errors with.
const (
	opURLConfigList   = "gitlab_admin_cluster_agent_url_config_list"
	opURLConfigGet    = "gitlab_admin_cluster_agent_url_config_get"
	opURLConfigCreate = "gitlab_admin_cluster_agent_url_config_create"
	opURLConfigDelete = "gitlab_admin_cluster_agent_url_config_delete"
)

// The parameters that name an agent and one of its URL configurations.
const (
	paramAgentID     = "agent_id"
	paramURLConfigID = "url_configuration_id"
)

// The hints a refused URL configuration action carries. GitLab answers 404
// for every route while the project's license lacks receptive agents
// (Ultimate) or the instance setting receptive_cluster_agents_enabled is off,
// which it is by default, as it does for an agent or a configuration it does
// not find.
const (
	hintURLConfigNotFound = "GitLab serves agent URL configurations only on Ultimate with the receptive_cluster_agents_enabled application setting on, which it is not by default; otherwise verify agent_id with admin.cluster_agent_list and url_configuration_id with admin.cluster_agent_url_config_list"
	hintURLConfigRefused  = "an agent holds one URL configuration at most and uses either an agent token or a URL configuration, never both; client_cert and client_key are given together or not at all"
)

// URLConfigListInput names the agent whose URL configurations are listed.
type URLConfigListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	AgentID   int64                `json:"agent_id"   jsonschema:"Agent ID, as admin.cluster_agent_list returns it,required"`
}

// URLConfigInput names one URL configuration of an agent.
type URLConfigInput struct {
	ProjectID          toolutil.StringOrInt `json:"project_id"           jsonschema:"Project ID or URL-encoded path,required"`
	AgentID            int64                `json:"agent_id"             jsonschema:"Agent ID, as admin.cluster_agent_list returns it,required"`
	URLConfigurationID int64                `json:"url_configuration_id" jsonschema:"URL configuration ID, as admin.cluster_agent_url_config_list returns it,required"`
}

// URLConfigCreateInput is a URL configuration to add to an agent, which makes
// it a receptive agent GitLab connects to rather than one that connects to
// GitLab.
type URLConfigCreateInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id"            jsonschema:"Project ID or URL-encoded path,required"`
	AgentID    int64                `json:"agent_id"              jsonschema:"Agent ID, as admin.cluster_agent_list returns it,required"`
	URL        string               `json:"url"                   jsonschema:"URL GitLab connects to the agent at, such as grpcs://agent.example.com:443,required"`
	ClientCert string               `json:"client_cert,omitempty" jsonschema:"Client certificate in PEM format for mTLS, given together with client_key. Leave both out for JWT authentication, for which GitLab generates a key pair and answers its public key"`
	ClientKey  string               `json:"client_key,omitempty"  jsonschema:"Client private key in PEM format for mTLS, given together with client_cert. GitLab stores it and never answers it back" secret:"true"`
	CACert     string               `json:"ca_cert,omitempty"     jsonschema:"CA certificate in PEM format that verifies the agent endpoint"`
	TLSHost    string               `json:"tls_host,omitempty"    jsonschema:"Host name to verify the agent endpoint's TLS certificate against"`
}

// URLConfigOutput is one URL configuration as API::Entities::Clusters::
// AgentUrlConfiguration renders it. GitLab never answers the client key.
type URLConfigOutput struct {
	toolutil.HintableOutput
	ID         int64  `json:"id"`
	AgentID    int64  `json:"agent_id"`
	URL        string `json:"url"`
	PublicKey  string `json:"public_key,omitempty"`
	ClientCert string `json:"client_cert,omitempty"`
	CACert     string `json:"ca_cert,omitempty"`
	TLSHost    string `json:"tls_host,omitempty"`
}

// URLConfigListOutput is an agent's URL configurations, of which GitLab
// keeps one at most, answered whole rather than by page.
type URLConfigListOutput struct {
	toolutil.HintableOutput
	URLConfigurations []URLConfigOutput `json:"url_configurations"`
}

// URLConfigDeleteOutput is the outcome of a delete, which GitLab answers with
// 204 and no body.
type URLConfigDeleteOutput struct {
	toolutil.HintableOutput
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// urlConfigBody is the body of a create, the optional fields left out when
// empty.
type urlConfigBody struct {
	URL        string `json:"url"`
	ClientCert string `json:"client_cert,omitempty"`
	ClientKey  string `json:"client_key,omitempty"`
	CACert     string `json:"ca_cert,omitempty"`
	TLSHost    string `json:"tls_host,omitempty"`
}

// ListURLConfigs lists an agent's URL configurations, through GET
// /projects/:id/cluster_agents/:agent_id/url_configurations.
func ListURLConfigs(ctx context.Context, client *gitlabclient.Client, input URLConfigListInput) (URLConfigListOutput, error) {
	if err := toolutil.RequireProjectItem(ctx, opURLConfigList, input.ProjectID, paramAgentID, input.AgentID); err != nil {
		return URLConfigListOutput{}, err
	}
	path := fmt.Sprintf(urlConfigurationsPathFormat, gl.PathEscape(input.ProjectID.String()), input.AgentID)
	var configs []URLConfigOutput
	if err := sendURLConfig(ctx, client, opURLConfigList, http.MethodGet, path, nil, &configs); err != nil {
		return URLConfigListOutput{}, err
	}
	if configs == nil {
		configs = []URLConfigOutput{}
	}
	return URLConfigListOutput{URLConfigurations: configs}, nil
}

// GetURLConfig reads one URL configuration, through GET
// /projects/:id/cluster_agents/:agent_id/url_configurations/:url_configuration_id.
func GetURLConfig(ctx context.Context, client *gitlabclient.Client, input URLConfigInput) (URLConfigOutput, error) {
	if err := requireURLConfig(ctx, opURLConfigGet, input); err != nil {
		return URLConfigOutput{}, err
	}
	path := fmt.Sprintf(urlConfigurationPathFormat, gl.PathEscape(input.ProjectID.String()), input.AgentID, input.URLConfigurationID)
	var config URLConfigOutput
	err := sendURLConfig(ctx, client, opURLConfigGet, http.MethodGet, path, nil, &config)
	return config, err
}

// CreateURLConfig adds a URL configuration to an agent, through POST
// /projects/:id/cluster_agents/:agent_id/url_configurations. The client key is
// sent and never published: GitLab's answer does not carry it.
func CreateURLConfig(ctx context.Context, client *gitlabclient.Client, input URLConfigCreateInput) (URLConfigOutput, error) {
	if err := toolutil.RequireProjectItem(ctx, opURLConfigCreate, input.ProjectID, paramAgentID, input.AgentID); err != nil {
		return URLConfigOutput{}, err
	}
	if input.URL == "" {
		return URLConfigOutput{}, toolutil.ErrRequiredString(opURLConfigCreate, "url")
	}
	path := fmt.Sprintf(urlConfigurationsPathFormat, gl.PathEscape(input.ProjectID.String()), input.AgentID)
	body := urlConfigBody{URL: input.URL, ClientCert: input.ClientCert, ClientKey: input.ClientKey, CACert: input.CACert, TLSHost: input.TLSHost}
	var config URLConfigOutput
	err := sendURLConfig(ctx, client, opURLConfigCreate, http.MethodPost, path, body, &config)
	return config, err
}

// DeleteURLConfig deletes a URL configuration, through DELETE
// /projects/:id/cluster_agents/:agent_id/url_configurations/:url_configuration_id.
func DeleteURLConfig(ctx context.Context, client *gitlabclient.Client, input URLConfigInput) (URLConfigDeleteOutput, error) {
	if err := requireURLConfig(ctx, opURLConfigDelete, input); err != nil {
		return URLConfigDeleteOutput{}, err
	}
	path := fmt.Sprintf(urlConfigurationPathFormat, gl.PathEscape(input.ProjectID.String()), input.AgentID, input.URLConfigurationID)
	if err := sendURLConfig(ctx, client, opURLConfigDelete, http.MethodDelete, path, nil, nil); err != nil {
		return URLConfigDeleteOutput{}, err
	}
	return URLConfigDeleteOutput{Success: true, Message: fmt.Sprintf("URL configuration %d of agent %d deleted", input.URLConfigurationID, input.AgentID)}, nil
}

// requireURLConfig refuses, before any request, a call that names no project,
// no agent or no URL configuration.
func requireURLConfig(ctx context.Context, op string, input URLConfigInput) error {
	if err := toolutil.RequireProjectItem(ctx, op, input.ProjectID, paramAgentID, input.AgentID); err != nil {
		return err
	}
	if input.URLConfigurationID <= 0 {
		return toolutil.ErrRequiredInt64(op, paramURLConfigID)
	}
	return nil
}

// sendURLConfig sends one URL configuration request and decodes its answer
// into out, when out is not nil.
func sendURLConfig(ctx context.Context, client *gitlabclient.Client, op, method, path string, body, out any) error {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(op, err)
	}
	if _, err = client.GL().Do(req, out); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return toolutil.WrapErrWithHint(op, err, hintURLConfigNotFound)
		}
		return toolutil.WrapErrWithStatusHint(op, err, http.StatusBadRequest, hintURLConfigRefused)
	}
	return nil
}
