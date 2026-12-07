// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package admintokens

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// actionRevoke is the action the card points to.
const actionRevoke = "admin.token_revoke"

// FormatOutputMarkdown renders the record of a token as the card of one
// object, with the fields the token's type has.
func FormatOutputMarkdown(o Output) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Token #"+strconv.FormatInt(o.ID, 10))
	c.Int("ID", o.ID)
	c.Field("Name", o.Name)
	c.Text("Description", o.Description)
	c.Field("Username", o.Username)
	c.Count("User ID", o.UserID)
	c.Count("Agent ID", o.AgentID)
	c.Field("Scopes", strings.Join(o.Scopes, ", "))
	c.Field("Status", o.Status)
	c.Field("Runner Type", o.RunnerType)
	if o.Revoked != nil {
		c.Warn("Revoked", *o.Revoked)
	}
	if o.Expired != nil {
		c.Warn("Expired", *o.Expired)
	}
	c.BoolPtr("Active", o.Active)
	c.Time("Created", o.CreatedAt)
	c.Time("Last Used", o.LastUsedAt)
	c.Time("Expires", o.ExpiresAt)
	c.Count("Created By User ID", o.CreatedByUserID)
	c.End(toolutil.HintAction(actionRevoke, "revoke this token"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatOutputMarkdown)
}
