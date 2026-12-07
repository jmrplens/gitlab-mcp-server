// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package aicatalog

import (
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatSeedMarkdown renders GitLab's answer to the seed as the card of one
// object.
func FormatSeedMarkdown(out SeedOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "AI Catalog Seed")
	c.Text("Message", out.Message)
	c.End()
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatSeedMarkdown)
}
