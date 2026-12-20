// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dependencyfirewall

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// EnablementFeatureFlag gates the enablement read: while it is off for the
// project's top-level group, GitLab answers 404 for every project
// (ee/lib/api/security/dependency_firewall/enablement.rb, which asks
// ee/lib/security/dependency_firewall/availability.rb for the flag on the
// project's root ancestor).
const EnablementFeatureFlag = "dependency_firewall_access"

// The enablement route, which client-go does not model, and the operation
// its errors are wrapped with.
const (
	enablementPath      = "projects/%s/dependency_firewall/enablement"
	enablementOperation = "read dependency firewall enablement"
)

// EnablementEntityAnswer is how a refused read says GitLab answered 404 with
// the route's own entity, which only the mounted route writes, and does
// while the feature flag is off.
const EnablementEntityAnswer = "GitLab answered 404 with the route's entity, enabled false"

// The hints a 404 carries. GitLab answers the route's entity with its 404
// for every project while the flag is off, so that answer names the flag
// first: a caller told only "not found" would conclude the project is wrong.
// A 404 without the entity is a project GitLab does not find for the caller,
// or an instance that does not serve the route, and names no flag.
const (
	hintEnablementFlagOff = EnablementEntityAnswer + ", which it does for every project while the " + EnablementFeatureFlag +
		" feature flag is off for the project's top-level group, as it is by default; the read needs GitLab Premium or Ultimate"
	hintEnablementNotFound = "GitLab found no project of that ID or path the caller can read (verify it with project.get), " +
		"or the instance does not serve the route, which needs GitLab Premium or Ultimate"
)

// EnablementInput names the project whose Dependency Firewall status is read.
type EnablementInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// EnablementOutput is whether the Dependency Firewall is on for a project,
// and what a client does with a package it cannot evaluate because GitLab is
// unreachable: allow, warn or block, and until when it may reuse that answer.
// GitLab 19.7 sends those two only for a firewall that is on and to a caller
// who may evaluate packages.
type EnablementOutput struct {
	toolutil.HintableOutput
	ProjectID           string `json:"project_id"`
	Enabled             bool   `json:"enabled"`
	UnreachableFallback string `json:"unreachable_fallback,omitempty"`
	ExpiresAt           string `json:"expires_at,omitempty"`
}

// GetEnablement reads whether the Dependency Firewall is on for a project,
// through GET /projects/:id/dependency_firewall/enablement. The response is
// captured because client-go answers a 404 with its shared not-found error
// and drops the body, and the body is what tells the route's own 404 apart.
func GetEnablement(ctx context.Context, client *gitlabclient.Client, input EnablementInput) (EnablementOutput, error) {
	if err := ctx.Err(); err != nil {
		return EnablementOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return EnablementOutput{}, toolutil.ErrRequiredString(enablementOperation, "project_id")
	}
	captureCtx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(enablementPath, gl.PathEscape(string(input.ProjectID))), nil,
		[]gl.RequestOptionFunc{gl.WithContext(captureCtx)})
	if err != nil {
		return EnablementOutput{}, toolutil.WrapErr(enablementOperation, err)
	}
	var answer struct {
		Enabled             bool   `json:"enabled"`
		UnreachableFallback string `json:"unreachable_fallback"`
		ExpiresAt           string `json:"expires_at"`
	}
	if _, err = client.GL().Do(req, &answer); err != nil {
		if !toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return EnablementOutput{}, toolutil.WrapErr(enablementOperation, err)
		}
		if answersEntity(captured) {
			return EnablementOutput{}, toolutil.WrapErrWithHint(enablementOperation, err, hintEnablementFlagOff)
		}
		return EnablementOutput{}, toolutil.WrapErrWithHint(enablementOperation, err, hintEnablementNotFound)
	}
	return EnablementOutput{
		ProjectID: string(input.ProjectID), Enabled: answer.Enabled,
		UnreachableFallback: answer.UnreachableFallback, ExpiresAt: answer.ExpiresAt,
	}, nil
}

// answersEntity reports whether a captured 404 carries the route's entity,
// an object with the enabled key, rather than the {"message": ...} or
// {"error": ...} of a project GitLab does not find or a route it does not
// mount.
func answersEntity(captured *gitlabclient.ResponseCapture) bool {
	var body map[string]json.RawMessage
	if err := captured.Decode(&body); err != nil {
		return false
	}
	_, entity := body["enabled"]
	return entity
}

// FormatEnablementMarkdown renders whether the Dependency Firewall is on.
func FormatEnablementMarkdown(out EnablementOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Dependency Firewall Enablement")
	c.Field("Project", out.ProjectID)
	c.Bool("Enabled", out.Enabled)
	c.Field("When GitLab is unreachable", out.UnreachableFallback)
	c.Time("Fallback valid until", out.ExpiresAt)
	c.End(toolutil.HintAction(ActionEvaluate, "evaluate a package against the project's policies"))
	return b.String()
}
