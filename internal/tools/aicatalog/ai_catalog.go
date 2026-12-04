// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package aicatalog

import (
	"context"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// seedPath is the route that seeds the external agents.
const seedPath = "admin/ai_catalog/seed_external_agents"

// opSeed is the operation the seed wraps its errors with.
const opSeed = "gitlab_admin_ai_catalog_seed_external_agents"

// The hints of a refused seed. GitLab answers 422 with the reason the seeder
// raised, 403 to a caller who is not an administrator, and 404 on an
// instance whose codebase does not mount the route.
const (
	hintSeedFailed   = "GitLab could not seed the external agents, and the message says why. The seeder reads the agent definitions GitLab ships, so a retry after the cause is fixed seeds them again"
	hintSeedRefused  = "seeding the AI catalog needs an administrator token"
	hintSeedNotFound = "the AI catalog administration API is mounted only by GitLab's Enterprise Edition codebase"
)

// SeedInput takes no parameter: the seed reads the agents GitLab ships.
type SeedInput struct{}

// SeedOutput is GitLab's answer to the seed.
type SeedOutput struct {
	toolutil.HintableOutput
	Message string `json:"message"`
}

// SeedExternalAgents seeds the AI catalog with the external agents GitLab
// manages, through POST /admin/ai_catalog/seed_external_agents.
func SeedExternalAgents(ctx context.Context, client *gitlabclient.Client, _ SeedInput) (SeedOutput, error) {
	if err := ctx.Err(); err != nil {
		return SeedOutput{}, err
	}
	req, err := client.GL().NewRequest(http.MethodPost, seedPath, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return SeedOutput{}, toolutil.WrapErr(opSeed, err)
	}
	var out SeedOutput
	if _, err = client.GL().Do(req, &out); err != nil {
		return SeedOutput{}, refusal(err)
	}
	return out, nil
}

// refusal wraps what GitLab refused the seed with, adding the way out its
// status names. The administrator hint follows a permission refusal rather
// than a 403, since GitLab refuses a missing permission with 401 at a family
// of REST routes.
func refusal(err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity):
		return toolutil.WrapErrWithHint(opSeed, err, hintSeedFailed)
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(opSeed, err, hintSeedNotFound)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(opSeed, err, hintSeedRefused)
	default:
		return toolutil.WrapErrWithMessage(opSeed, err)
	}
}
