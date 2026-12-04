// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mergerequests

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// createCIConfigPathFormat is POST /projects/:id/create_ci_config, which only
// GitLab's EE codebase mounts (ee/lib/ee/api/merge_requests.rb). The service
// behind it (ComplianceManagement::Projects::CreateCiConfigService) branches
// add-ci-config-<hex> off the default branch, commits the Getting-Started
// .gitlab-ci.yml template to the project's CI configuration path and opens a
// merge request of that branch into the default branch, which the route
// answers with. client-go has no method for it, so the handler builds the
// POST through NewRequest with the caller's context.
const createCIConfigPathFormat = "projects/%s/create_ci_config"

// opCreateCIConfig is the operation the handler wraps its errors with.
const opCreateCIConfig = "mrCreateCIConfig"

// CreateCIConfigInput names the project to add a CI/CD configuration to. The
// route declares no parameter but the project.
type CreateCIConfigInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// CreateCIConfig opens the merge request that adds a CI/CD configuration to
// a project that has none on its default branch.
func CreateCIConfig(ctx context.Context, client *gitlabclient.Client, input CreateCIConfigInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New(opCreateCIConfig + ": project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(createCIConfigPathFormat, gl.PathEscape(string(input.ProjectID)))
	req, err := client.GL().NewRequest(http.MethodPost, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return Output{}, toolutil.WrapErrWithMessage(opCreateCIConfig, err)
	}
	var mr gl.MergeRequest
	if _, err = client.GL().Do(req, &mr); err != nil {
		return Output{}, createCIConfigError(err)
	}
	return mergeRequestOutput(opCreateCIConfig, &mr, captured)
}

// createCIConfigError names each refusal the route documents with what the
// caller can do about it.
func createCIConfigError(err error) error {
	switch {
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(opCreateCIConfig, err,
			"creating the CI configuration merge request needs permission to create merge requests in the project (Developer role or higher)")
	case toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity):
		return toolutil.WrapErrWithHint(opCreateCIConfig, err,
			"GitLab refuses a project with no default branch and one whose default branch already holds a CI configuration; read it with repository.file_get at the project's ci_config_path, or .gitlab-ci.yml")
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(opCreateCIConfig, err,
			"GitLab could not create the add-ci-config branch or commit the configuration to it; check the default branch's protection with branch.get")
	}
	return toolutil.WrapErrWithStatusHint(opCreateCIConfig, err, http.StatusNotFound,
		"verify project_id with project.get; only a GitLab Enterprise Edition instance mounts this route, so a Community Edition one answers 404 for every project")
}
