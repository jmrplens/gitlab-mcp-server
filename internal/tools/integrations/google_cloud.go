// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package integrations

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two setup scripts of the Google Cloud integration
// (ee/lib/api/project_google_cloud_integration.rb, whose before blocks
// authorize admin_project and answer not_found! unless the GitLab.com SaaS
// feature google_cloud_support is available), which GitLab.com serves and a
// self-managed instance answers 404, and client-go does not model.
const (
	googleCloudIntegrationScriptPath = "projects/%s/google_cloud/setup/integrations.sh"
	googleCloudRunnerScriptPath      = "projects/%s/google_cloud/setup/runner_deployment_project.sh"
	opGoogleCloudIntegrationScript   = "google_cloud_integration_script"
	opGoogleCloudRunnerScript        = "google_cloud_runner_script"
)

// The hints a refused script download carries.
const (
	hintGoogleCloudScript = "the Google Cloud setup scripts are served on GitLab.com only, to the Maintainer role; " +
		"a self-managed instance answers 404"
	hintGoogleCloudScriptTooLarge = "the script is larger than the server downloads; read it from GitLab directly"
)

// GoogleCloudIntegrationScriptInput names the project and the Artifact
// Registry settings the integration script is written for. GitLab's route
// declares enable_google_cloud_artifact_registry optional, but also
// at_least_one_of it alone (ee/lib/api/project_google_cloud_integration.rb),
// which makes Grape refuse a request without it with 400; the handler
// therefore always sends it, false when the caller leaves it out. The route
// declares the Artifact Registry project optional, but the script it writes
// (ee/lib/api/templates/google_cloud_integration_setup_integration.sh.erb)
// grants its roles in that project whatever the flag says, so a script asked
// without it targets an empty project ID; the handler refuses that call.
type GoogleCloudIntegrationScriptInput struct {
	ProjectID                            toolutil.StringOrInt `json:"project_id"                                         jsonschema:"Project ID or URL-encoded path,required"`
	EnableGoogleCloudArtifactRegistry    *bool                `json:"enable_google_cloud_artifact_registry,omitempty"    jsonschema:"Have the script enable the Google Artifact Management integration as well. GitLab requires the parameter, so false is sent when it is left out"`
	GoogleCloudArtifactRegistryProjectID string               `json:"google_cloud_artifact_registry_project_id,omitempty" jsonschema:"Google Cloud project ID of the Artifact Registry, the project the script grants the reader and writer roles in. Needed for a usable script: GitLab writes it into every grant whatever enable_google_cloud_artifact_registry says, so the call is refused without it,required"`
}

// GoogleCloudRunnerScriptInput names the project and the Google Cloud
// project runners are provisioned in.
type GoogleCloudRunnerScriptInput struct {
	ProjectID            toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	GoogleCloudProjectID string               `json:"google_cloud_project_id" jsonschema:"ID of the Google Cloud project runners are provisioned in,required"`
}

// GoogleCloudScriptOutput is a setup script GitLab wrote for the project.
type GoogleCloudScriptOutput struct {
	toolutil.HintableOutput
	ProjectID string `json:"project_id"`
	Script    string `json:"script"`
	SizeBytes int    `json:"size_bytes"`
}

// GetGoogleCloudIntegrationScript downloads the script that sets up the
// Google Cloud IAM integration for a project, through GET
// /projects/:id/google_cloud/setup/integrations.sh.
func GetGoogleCloudIntegrationScript(ctx context.Context, client *gitlabclient.Client, input GoogleCloudIntegrationScriptInput) (GoogleCloudScriptOutput, error) {
	if err := ctx.Err(); err != nil {
		return GoogleCloudScriptOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return GoogleCloudScriptOutput{}, toolutil.ErrRequiredString(opGoogleCloudIntegrationScript, "project_id")
	}
	if strings.TrimSpace(input.GoogleCloudArtifactRegistryProjectID) == "" {
		return GoogleCloudScriptOutput{}, toolutil.ErrRequiredString(opGoogleCloudIntegrationScript, "google_cloud_artifact_registry_project_id")
	}
	enable := input.EnableGoogleCloudArtifactRegistry != nil && *input.EnableGoogleCloudArtifactRegistry
	query := struct {
		EnableGoogleCloudArtifactRegistry    bool   `url:"enable_google_cloud_artifact_registry"`
		GoogleCloudArtifactRegistryProjectID string `url:"google_cloud_artifact_registry_project_id,omitempty"`
	}{EnableGoogleCloudArtifactRegistry: enable, GoogleCloudArtifactRegistryProjectID: input.GoogleCloudArtifactRegistryProjectID}
	return downloadGoogleCloudScript(ctx, client, opGoogleCloudIntegrationScript, input.ProjectID,
		fmt.Sprintf(googleCloudIntegrationScriptPath, gl.PathEscape(string(input.ProjectID))), query)
}

// GetGoogleCloudRunnerScript downloads the script that prepares a Google
// Cloud project for GitLab runner provisioning, through GET
// /projects/:id/google_cloud/setup/runner_deployment_project.sh.
func GetGoogleCloudRunnerScript(ctx context.Context, client *gitlabclient.Client, input GoogleCloudRunnerScriptInput) (GoogleCloudScriptOutput, error) {
	if err := ctx.Err(); err != nil {
		return GoogleCloudScriptOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return GoogleCloudScriptOutput{}, toolutil.ErrRequiredString(opGoogleCloudRunnerScript, "project_id")
	}
	if strings.TrimSpace(input.GoogleCloudProjectID) == "" {
		return GoogleCloudScriptOutput{}, toolutil.ErrRequiredString(opGoogleCloudRunnerScript, "google_cloud_project_id")
	}
	query := struct {
		GoogleCloudProjectID string `url:"google_cloud_project_id"`
	}{GoogleCloudProjectID: input.GoogleCloudProjectID}
	return downloadGoogleCloudScript(ctx, client, opGoogleCloudRunnerScript, input.ProjectID,
		fmt.Sprintf(googleCloudRunnerScriptPath, gl.PathEscape(string(input.ProjectID))), query)
}

// downloadGoogleCloudScript reads one setup script under the shared download
// ceiling.
func downloadGoogleCloudScript(ctx context.Context, client *gitlabclient.Client, op string, project toolutil.StringOrInt, path string, query any) (GoogleCloudScriptOutput, error) {
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	req, err := client.GL().NewRequest(http.MethodGet, path, query, []gl.RequestOptionFunc{gl.WithContext(limited)})
	if err != nil {
		return GoogleCloudScriptOutput{}, toolutil.WrapErr(op, err)
	}
	var body bytes.Buffer
	if _, err = client.GL().Do(req, &body); err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return GoogleCloudScriptOutput{}, toolutil.WrapErrWithHint(op, err, hintGoogleCloudScriptTooLarge)
		}
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return GoogleCloudScriptOutput{}, toolutil.WrapErrWithHint(op, err, hintGoogleCloudScript)
		}
		return GoogleCloudScriptOutput{}, toolutil.WrapErr(op, err)
	}
	data, err := toolutil.ReadDownload(op, &body, hintGoogleCloudScriptTooLarge)
	if err != nil {
		return GoogleCloudScriptOutput{}, err
	}
	return GoogleCloudScriptOutput{ProjectID: string(project), Script: string(data), SizeBytes: len(data)}, nil
}

// FormatGoogleCloudScriptMarkdown renders a setup script in a code block
// sized to its content.
func FormatGoogleCloudScriptMarkdown(out GoogleCloudScriptOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Google Cloud Setup Script")
	c.Field("Project", out.ProjectID)
	c.Int("Size (bytes)", int64(out.SizeBytes))
	c.Fence("Script", "sh", out.Script)
	c.End()
	return b.String()
}
