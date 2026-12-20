// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package accesstokens

import (
	"fmt"
	"strconv"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// granularScopeNamespace names what one granular scope reaches. GitLab sends
// project_id on a project scope and group_id on a group one, never both, so a
// scope that names neither renders as a dash rather than as an empty cell.
//
// It is written as two ifs rather than a tagless switch so the mutation run
// can measure both conditions: the coverage profile gremlins reads holds no
// block for a case expression, and reported both as not covered.
func granularScopeNamespace(scope toolutil.TokenGranularScopeOutput) string {
	if scope.ProjectID != 0 {
		return "project #" + strconv.FormatInt(scope.ProjectID, 10)
	}
	if scope.GroupID != 0 {
		return "group #" + strconv.FormatInt(scope.GroupID, 10)
	}
	return "-"
}

// writeGranularScopes writes the granular scopes a token carries as a nested
// collection under the card. A granular token whose scopes GitLab sent is the
// only thing that says what the token may actually do: the flat scope list
// says "api" for it and nothing about which project that reaches.
func writeGranularScopes(c *toolutil.Card, scopes []toolutil.TokenGranularScopeOutput) {
	if len(scopes) == 0 {
		return
	}
	table := c.Table("Granular Scopes", "Access", "Permissions", "Namespace")
	for _, scope := range scopes {
		table.Row(
			toolutil.EscapeMdTableCell(scope.Access),
			toolutil.EscapeMdTableCell(strings.Join(scope.Permissions, ", ")),
			toolutil.EscapeMdTableCell(granularScopeNamespace(scope)),
		)
	}
}

// FormatOutputMarkdown renders an access token as a card.
func FormatOutputMarkdown(out Output) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Access Token #%d", out.ID))
	c.Int("ID", out.ID)
	c.Field("Name", out.Name)
	c.Text("Description", out.Description)
	c.Bool("Active", out.Active)
	c.Warn("Revoked", out.Revoked)
	c.Field("Scopes", strings.Join(out.Scopes, ", "))
	c.Bool("Granular", out.Granular)
	if out.AccessLevel != 0 {
		c.Field("Access Level", fmt.Sprintf("%s (%d)",
			toolutil.AccessLevelDescription(gl.AccessLevelValue(out.AccessLevel)), out.AccessLevel))
	}
	c.Field("Role", out.Role)
	c.Time("Created", out.CreatedAt)
	c.Time("Last Used", out.LastUsedAt)
	c.Time("Expires", out.ExpiresAt)
	c.Secret("Token", out.Token)
	writeGranularScopes(c, out.GranularScopes)
	c.End(
		"Use `access.token_project_revoke`, `access.token_group_revoke`, or `access.token_personal_revoke` to revoke this token from the matching scope",
		"Use `access.token_project_rotate`, `access.token_group_rotate`, or `access.token_personal_rotate` to rotate this token from the matching scope",
	)
	return b.String()
}

// FormatListMarkdown renders a list of access tokens as a table.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Tokens) == 0 {
		return toolutil.EmptyMessage("access tokens")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Access Tokens", len(out.Tokens), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Active", "Revoked", "Scopes", "Expires"))
	for _, t := range out.Tokens {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(t.ID, 10),
			toolutil.EscapeMdTableCell(t.Name),
			toolutil.BoolEmoji(t.Active),
			toolutil.BoolEmoji(t.Revoked),
			toolutil.EscapeMdTableCell(strings.Join(t.Scopes, ", ")),
			expiryCell(t.ExpiresAt),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		"Use `access.token_project_get`, `access.token_group_get` or `access.token_personal_get`, matching the token's scope, to read one in full given its token_id",
		"Use `access.token_project_create` or `access.token_group_create` to generate a new project or group access token",
	)
	return b.String()
}

// expiryCell renders a token's expiry, or "never" for the token GitLab sent no
// expiry for, which is a fact about the token rather than a missing value.
func expiryCell(expiresAt string) string {
	if expiresAt == "" {
		return "never"
	}
	return toolutil.FormatTime(expiresAt)
}

// FormatSelfAssociationsMarkdown renders the groups and projects a token
// reaches as two linked tables under one heading. The heading counts both
// lists, with no total beside them, since the pagination carries none (the
// totals GitLab sends count the projects alone), and that pagination, which
// names a next page when either list has one, closes the result.
func FormatSelfAssociationsMarkdown(out PersonalSelfAssociationsOutput) string {
	if len(out.Groups) == 0 && len(out.Projects) == 0 {
		return toolutil.EmptyMessage("groups or projects this token reaches")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Token Associations", len(out.Groups)+len(out.Projects), out.Pagination)
	if len(out.Groups) > 0 {
		fmt.Fprintf(&b, "### Groups (%d)\n\n", len(out.Groups))
		b.WriteString(toolutil.MarkdownTableHeader("ID", "Group", "Access Level", "Visibility"))
		for _, group := range out.Groups {
			b.WriteString(toolutil.MarkdownTableRow(
				strconv.FormatInt(group.ID, 10),
				toolutil.MdTitleLink(group.Name, group.WebURL),
				accessLevelCell(group.AccessLevels),
				toolutil.EscapeMdTableCell(group.Visibility),
			))
		}
		b.WriteString("\n")
	}
	if len(out.Projects) > 0 {
		fmt.Fprintf(&b, "### Projects (%d)\n\n", len(out.Projects))
		b.WriteString(toolutil.MarkdownTableHeader("ID", "Project", "Project Access", "Group Access", "Visibility"))
		for _, project := range out.Projects {
			b.WriteString(toolutil.MarkdownTableRow(
				strconv.FormatInt(project.ID, 10),
				toolutil.MdTitleLink(project.PathWithNamespace, project.WebURL),
				accessLevelCell(project.AccessLevels.ProjectAccessLevel),
				accessLevelCell(project.AccessLevels.GroupAccessLevel),
				toolutil.EscapeMdTableCell(project.Visibility),
			))
		}
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintPreserveLinks,
		"Use `project.get` or `group.get` with an ID listed here to read the project or group in full",
	)
	return b.String()
}

// FormatTokenExchangeMarkdown renders the minted JWT as a card, the token
// written once as a secret, since GitLab hands it out only in this answer.
func FormatTokenExchangeMarkdown(out TokenExchangeOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Exchanged Token")
	c.Field("Token Type", out.TokenType)
	c.Field("Issued Token Type", out.IssuedTokenType)
	if out.ExpiresIn > 0 {
		c.Field("Expires In", strconv.Itoa(out.ExpiresIn)+" seconds")
	}
	c.Field("Scope", out.Scope)
	c.Secret("Access Token", out.AccessToken)
	c.End("Present the access token as a Bearer token to the service its audience names, before it expires")
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatOutputMarkdown)
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatSelfAssociationsMarkdown)
	toolutil.RegisterMarkdown(FormatTokenExchangeMarkdown)
}
