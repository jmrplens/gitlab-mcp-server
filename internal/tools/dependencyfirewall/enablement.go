// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dependencyfirewall

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// EnablementFeatureFlag gates the enablement read: while it is off for the
// project's top-level group, GitLab answers 404 for every project
// (ee/lib/api/dependency_firewall/enablement.rb).
const EnablementFeatureFlag = "dependency_firewall_access"

// The enablement route, which client-go does not model, and the operation
// its errors are wrapped with.
const (
	enablementPath      = "projects/%s/dependency_firewall/enablement"
	enablementOperation = "read dependency firewall enablement"
)

// hintEnablement is what a refused read carries. The flag comes first: while
// it is off every project answers 404, and a caller told only "not found"
// would conclude the project is wrong.
const hintEnablement = "GitLab answers 404 for every project while the " + EnablementFeatureFlag + " feature flag is off for the project's top-level group, " +
	"which it is by default, and for a project the caller cannot read (verify it with project.get); the read needs GitLab Premium or Ultimate"

// EnablementInput names the project whose Dependency Firewall status is read.
type EnablementInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// EnablementOutput is whether the Dependency Firewall is on for a project.
type EnablementOutput struct {
	toolutil.HintableOutput
	ProjectID string `json:"project_id"`
	Enabled   bool   `json:"enabled"`
}

// GetEnablement reads whether the Dependency Firewall is on for a project,
// through GET /projects/:id/dependency_firewall/enablement.
func GetEnablement(ctx context.Context, client *gitlabclient.Client, input EnablementInput) (EnablementOutput, error) {
	if err := ctx.Err(); err != nil {
		return EnablementOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return EnablementOutput{}, toolutil.ErrRequiredString(enablementOperation, "project_id")
	}
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(enablementPath, gl.PathEscape(string(input.ProjectID))), nil,
		[]gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return EnablementOutput{}, toolutil.WrapErr(enablementOperation, err)
	}
	var answer struct {
		Enabled bool `json:"enabled"`
	}
	if _, err = client.GL().Do(req, &answer); err != nil {
		return EnablementOutput{}, toolutil.WrapErrWithStatusHint(enablementOperation, err, http.StatusNotFound, hintEnablement)
	}
	return EnablementOutput{ProjectID: string(input.ProjectID), Enabled: answer.Enabled}, nil
}

// FormatEnablementMarkdown renders whether the Dependency Firewall is on.
func FormatEnablementMarkdown(out EnablementOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Dependency Firewall Enablement")
	c.Field("Project", out.ProjectID)
	c.Bool("Enabled", out.Enabled)
	c.End(toolutil.HintAction(ActionEvaluate, "evaluate a package against the project's policies"))
	return b.String()
}
