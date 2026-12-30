// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// accesstokens_test.go covers the token exchange, the experimental route
// only GitLab's EE codebase mounts: the run's personal access token is
// exchanged for a short-lived JWT of the Artifact Registry's audience, which
// a fresh EE instance signs with the Cloud Connector key its seed creates,
// and an audience GitLab does not know is refused with the hint naming the
// one it does.

package eebuild

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/accesstokens"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The exchange the scenario asks for: the audience GitLab 19.6 serves every
// caller, and a lifetime under its default so the granted one can be told
// from it.
const (
	tokenExchangeAudience  = "gitlab-artifact-registry"
	tokenExchangeExpiresIn = 120
)

// TestTokenExchange_ArtifactRegistryAudience_MintsAShortLivedJWT exchanges
// the run's token on every surface and holds the answer to a Bearer JWT,
// written under both of the names GitLab sends it under, living no longer
// than was asked; an unknown audience is GitLab's 400 on the surfaces that
// send it, answered with the audience it serves, and on the individual one
// the refusal of the tool's own schema, which lists that audience.
func TestTokenExchange_ArtifactRegistryAudience_MintsAShortLivedJWT(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)

		minted := harness.Do[accesstokens.TokenExchangeOutput](s, actionAccessTokenExchange, map[string]any{
			"audience": tokenExchangeAudience, "expires_in": tokenExchangeExpiresIn,
		})
		if minted.AccessToken == "" || minted.Token != minted.AccessToken || minted.TokenType != "Bearer" {
			e.T.Errorf("token_exchange answered type %q with access_token set %t and token equal %t, want a Bearer JWT under both names",
				minted.TokenType, minted.AccessToken != "", minted.Token == minted.AccessToken)
		}
		if minted.ExpiresIn <= 0 || minted.ExpiresIn > tokenExchangeExpiresIn {
			e.T.Errorf("token_exchange granted %d seconds, want from 1 to the %d asked", minted.ExpiresIn, tokenExchangeExpiresIn)
		}

		class := harness.FailureToolError
		if surface == harness.SurfaceIndividual {
			class = harness.FailureInvalidParams
		}
		refused := harness.Refused(s, actionAccessTokenExchange, map[string]any{"audience": "e2e-unknown-audience"}, class)
		assertMentions(e, "an audience GitLab does not know", refused, tokenExchangeAudience)
	})
}
