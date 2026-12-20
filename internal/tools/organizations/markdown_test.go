// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_test.go covers the three renderings of the organization
// actions: the card of an organization, the card of one of its users and the
// table of a page of users, with the escaping each owes the values a creator
// typed.
package organizations

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestFormatOutputMarkdown covers the organization card, its escaped
// heading and the card of an organization GitLab sent no name for.
func TestFormatOutputMarkdown(t *testing.T) {
	got := FormatOutputMarkdown(Output{ID: 2, UUID: "0b5c", Name: "Acme # [x](y)", Path: "acme", Visibility: "private", Description: "line one\n# not a heading", WebURL: "https://gitlab.example/-/organizations/acme"})
	for _, want := range []string{"Organization: Acme", "0b5c", "acme", "private", "line one", actionUserList, actionDelete} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("card lacks %q:\n%s", want, got)
			}
		})
	}
	if strings.Contains(got, "\n# not a heading") {
		t.Errorf("the description wrote a heading of its own:\n%s", got)
	}
	if unnamed := FormatOutputMarkdown(Output{ID: 3}); !strings.Contains(unnamed, "Organization") || strings.Contains(unnamed, "Organization: ") {
		t.Errorf("unnamed card = %q", unnamed)
	}
}

// TestFormatUserMarkdown covers the card of one organization user.
func TestFormatUserMarkdown(t *testing.T) {
	got := FormatUserMarkdown(UserOutput{UserID: 7, Username: "jdoe", AccessLevel: "owner", OrganizationID: 1})
	for _, want := range []string{"Organization User: jdoe", "owner", actionUserUpdate} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("card lacks %q:\n%s", want, got)
			}
		})
	}
}

// TestFormatArtifactCentralMarkdown covers the card of an organization's
// Artifact Central.
func TestFormatArtifactCentralMarkdown(t *testing.T) {
	got := FormatArtifactCentralMarkdown(ArtifactCentralOutput{
		OrganizationID: 3, ID: "0b5c", Slug: "acme", Status: "active", CreatedAt: "2026-12-01T10:00:00Z",
	})
	for _, want := range []string{"Artifact Central", "`0b5c`", "`acme`", "active", actionUserList} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("card lacks %q:\n%s", want, got)
			}
		})
	}
}

// TestFormatUserListMarkdown covers the table, its escaping, the next page
// it names and the empty page.
func TestFormatUserListMarkdown(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		if got := FormatUserListMarkdown(UserListOutput{OrganizationID: 1}); !strings.Contains(got, "No organization users") {
			t.Errorf("empty page = %q", got)
		}
	})
	t.Run("rows", func(t *testing.T) {
		got := FormatUserListMarkdown(UserListOutput{
			OrganizationID: 1,
			Users:          []UserOutput{{UserID: 7, Username: "jd|oe", AccessLevel: "owner"}, {UserID: 8, Username: "bot", Bot: true, AccessLevel: "default"}},
			Pagination:     toolutil.PaginationOutput{NextPageToken: "https://gitlab.example/api/v4/organizations/1/users?cursor=abc", HasMore: true},
		})
		for _, want := range []string{"Organization 1 Users", "jd&#124;oe", "owner", "default", actionUserUpdate} {
			t.Run(want, func(t *testing.T) {
				if !strings.Contains(got, want) {
					t.Errorf("table lacks %q:\n%s", want, got)
				}
			})
		}
	})
}
