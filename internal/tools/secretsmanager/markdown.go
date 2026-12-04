// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package secretsmanager

import (
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatAccessTokenMarkdown renders a Secrets Manager access token: where the
// secrets are and the JWT, written once as a secret so the card adds the
// hint to store it.
func FormatAccessTokenMarkdown(out AccessTokenOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Secrets Manager Access Token")
	c.Field("Server", out.Server)
	c.Field("Namespace", out.Namespace)
	c.Field("KV mount", out.Path)
	c.Field("Secrets path", out.SecretsPath)
	c.Field("JWT auth mount", out.AuthPath)
	c.Field("JWT auth role", out.AuthRole)
	c.Time("Expires", out.ExpiresAt)
	c.Secret("Token", out.Token)
	c.End()
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatAccessTokenMarkdown)
}
