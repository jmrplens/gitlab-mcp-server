// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dorametrics

import (
	"context"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opDeploymentFrequency labels the errors of [GetDeploymentFrequency].
const opDeploymentFrequency = "doraDeploymentFrequency"

// DeploymentFrequencyInput defines the parameters of a project's deployment
// frequency, GET /projects/:id/analytics/deployment_frequency.
type DeploymentFrequencyInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"         jsonschema:"Project ID or URL-encoded path,required"`
	Environment string               `json:"environment"        jsonschema:"Name of the environment whose successful deployments are counted (e.g. production),required"`
	From        string               `json:"from"               jsonschema:"Start of the window, inclusive: an ISO 8601 timestamp such as 2026-01-01T00:00:00Z or a date such as 2026-01-01 (read as midnight UTC),required"`
	To          string               `json:"to,omitempty"       jsonschema:"End of the window, exclusive, in the same forms as from. GitLab defaults to now and refuses a window longer than three months (91 days)"`
	Interval    string               `json:"interval,omitempty" jsonschema:"Bucket size: all (one bucket for the whole window, the default), monthly or daily"`
}

// deploymentFrequencyOptions is the query of the route, which client-go has
// no method or option struct for.
type deploymentFrequencyOptions struct {
	Environment string     `url:"environment"`
	From        *time.Time `url:"from"`
	To          *time.Time `url:"to,omitempty"`
	Interval    string     `url:"interval,omitempty"`
}

// DeploymentFrequencyOutput is one bucket of successful deployments: how many
// finished from its start, inclusive, to its end, exclusive. GitLab writes
// both as dates.
type DeploymentFrequencyOutput struct {
	Value int64  `json:"value"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// DeploymentFrequencyListOutput holds the buckets GitLab answered with. A
// daily or monthly window with no successful deployment answers no bucket at
// all, and interval=all always answers one, counting zero when nothing was
// deployed.
type DeploymentFrequencyListOutput struct {
	toolutil.HintableOutput
	Frequencies []DeploymentFrequencyOutput `json:"frequencies"`
}

// deploymentFrequencyHint is the correction a 400 of the route points at:
// GitLab refuses a window that ends before it starts or spans more than three
// months, and an interval it does not list.
const deploymentFrequencyHint = "keep to after from and the window within three months (91 days); interval is all, monthly or daily"

// GetDeploymentFrequency lists how many deployments to one environment of a
// project succeeded in each bucket of a window.
func GetDeploymentFrequency(ctx context.Context, client *gitlabclient.Client, input DeploymentFrequencyInput) (DeploymentFrequencyListOutput, error) {
	if err := ctx.Err(); err != nil {
		return DeploymentFrequencyListOutput{}, err
	}
	if input.ProjectID == "" {
		return DeploymentFrequencyListOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.Environment == "" {
		return DeploymentFrequencyListOutput{}, toolutil.ErrFieldRequired("environment")
	}
	if input.From == "" {
		return DeploymentFrequencyListOutput{}, toolutil.ErrFieldRequired("from")
	}
	opts := deploymentFrequencyOptions{Environment: input.Environment, Interval: input.Interval}
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "from", Value: input.From, Dest: &opts.From},
		toolutil.TimeInput{Field: "to", Value: input.To, Dest: &opts.To},
	); err != nil {
		return DeploymentFrequencyListOutput{}, err
	}
	path := fmt.Sprintf("projects/%s/analytics/deployment_frequency", gl.PathEscape(string(input.ProjectID)))
	rows, err := rawDeploymentFrequency(ctx, client, path, &opts)
	if err != nil {
		return DeploymentFrequencyListOutput{}, wrapDeploymentFrequencyError(err)
	}
	if rows == nil {
		// A body of null decodes to no slice at all, which the output
		// publishes as an empty list rather than as null.
		rows = []DeploymentFrequencyOutput{}
	}
	return DeploymentFrequencyListOutput{Frequencies: rows}, nil
}

// rawDeploymentFrequency sends the GET of path with opts as its query and
// decodes the buckets. It takes the path rather than the project, as the raw
// helpers of the other packages do, so the one way NewRequest refuses a GET,
// a path url.PathUnescape cannot read, can be driven by a test:
// [GetDeploymentFrequency] escapes the project, so no real input reaches it.
func rawDeploymentFrequency(ctx context.Context, client *gitlabclient.Client, path string, opts *deploymentFrequencyOptions) ([]DeploymentFrequencyOutput, error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, opts, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, err
	}
	var rows []DeploymentFrequencyOutput
	if _, err = client.GL().Do(req, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// wrapDeploymentFrequencyError names the correction each refusal of the
// route points at. The license and role hint follows a permission refusal
// rather than a status, since GitLab answers a project without the
// dora4_analytics feature, or a caller below Reporter, with 403 and a missing
// permission can come back as 401 too.
func wrapDeploymentFrequencyError(err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(opDeploymentFrequency, err, deploymentFrequencyHint)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(opDeploymentFrequency, err,
			"the deployment frequency needs an Ultimate license and at least the Reporter role in the project")
	}
	return toolutil.WrapErrWithStatusHint(opDeploymentFrequency, err, http.StatusNotFound,
		"verify project_id with project.get")
}
