// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// secretsmanager_test.go covers a group's Secrets Manager token on the
// Docker stack, which provisions no OpenBao server: GitLab answers 404, and
// the refusal is held to the hint naming the feature flag and OpenBao.

package ee

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestSecretsManager_GroupToken_NotProvisioned_IsNotFound asks for a fresh
// group's Secrets Manager token on every surface and holds the answer to
// GitLab's 404 and the hint.
func TestSecretsManager_GroupToken_NotProvisioned_IsNotFound(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("secmgr"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		refused := harness.Refused(s, actionGroupSecretsManagerTokenCreate, map[string]any{"group_id": group.IDParam()}, harness.FailureNotFound)
		assertMentions(e, "the Secrets Manager token", refused, "secrets_manager_api_access", "OpenBao")
	})
}
