// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projects

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opClearRunnerCache is the operation the runner cache handler names in its
// errors.
const opClearRunnerCache = "projectClearRunnerCache"

// hintClearRunnerCacheRole is what a refusal of the mutation is told: GitLab
// authorizes runnerCacheClear with admin_pipeline, which the Maintainer role
// is the first to hold.
const hintClearRunnerCacheRole = "clearing a project's runner caches requires the Maintainer or Owner role on the project"

// ClearRunnerCacheInput defines parameters for clearing a project's CI/CD
// runner caches.
type ClearRunnerCacheInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// ClearRunnerCache clears the CI/CD runner caches of a project, the "Clear
// runner caches" button of its pipelines page. GitLab moves the project to a
// new cache index rather than deleting anything: jobs stop using the caches
// saved before the clear and save new ones under the new index, and the old
// ones expire on the runners' own schedule. Each call moves the index again.
//
// client-go's Projects.ClearRunnerCache sends GitLab's runnerCacheClear
// mutation and takes the project's numeric ID, so a path is read into its ID
// first.
func ClearRunnerCache(ctx context.Context, client *gitlabclient.Client, input ClearRunnerCacheInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	pid, err := runnerCacheProjectID(ctx, client, input.ProjectID)
	if err != nil {
		return err
	}
	if _, err = client.GL().Projects.ClearRunnerCache(pid, gl.WithContext(ctx)); err != nil {
		// client-go answers GitLab's refusal of the mutation, which arrives
		// among the top-level errors with the payload null, as a plain error
		// carrying GitLab's message, so the refusal is told by that message.
		// No status tells it: a 401 or 403 from the GraphQL endpoint refuses
		// the credential before any role is read.
		if toolutil.ContainsAny(err, "don't have permission") {
			return toolutil.WrapErrWithHint(opClearRunnerCache, err, hintClearRunnerCacheRole)
		}
		return toolutil.WrapErrWithMessage(opClearRunnerCache, err)
	}
	return nil
}

// runnerCacheProjectID answers the integer client-go's ClearRunnerCache takes.
// A positive number sends nothing; any other value is the project's path and
// is read into its ID.
func runnerCacheProjectID(ctx context.Context, client *gitlabclient.Client, value toolutil.StringOrInt) (int64, error) {
	id, err := value.Int64()
	if err == nil && id > 0 {
		return id, nil
	}
	if err == nil || value == "" {
		return 0, toolutil.ErrFieldRequired(paramProjectID)
	}
	//gitlab:request optional: a path is read into its ID only when the caller names the project by it, since client-go's ClearRunnerCache takes an integer
	project, _, err := client.GL().Projects.GetProject(string(value), nil, gl.WithContext(ctx))
	if err != nil {
		return 0, toolutil.WrapErrWithStatusHint(opClearRunnerCache, err, http.StatusNotFound,
			"no project with this path is visible to the token; check project_id, or pass the project's numeric ID")
	}
	return project.ID, nil
}

// ClearRunnerCacheOutput clears a project's runner caches and returns the
// success message shape the other project triggers answer with.
func ClearRunnerCacheOutput(ctx context.Context, client *gitlabclient.Client, input ClearRunnerCacheInput) (toolutil.VoidOutput, error) {
	if err := ClearRunnerCache(ctx, client, input); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: statusSuccess, Message: fmt.Sprintf("Runner caches cleared for project %s", input.ProjectID)}, nil
}
