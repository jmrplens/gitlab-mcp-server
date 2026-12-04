// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_test.go covers the three renderings of the Debian distribution
// actions: the table of a page, the card of one distribution, and the key in
// a fence no backtick in it can close.
package debiandistributions

import (
	"strings"
	"testing"
)

// TestFormatListMarkdown covers the table, its escaping, and the empty page.
func TestFormatListMarkdown(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		if got := FormatListMarkdown(ListOutput{}); !strings.Contains(got, "No Debian distributions") {
			t.Errorf("empty page = %q", got)
		}
	})
	t.Run("rows", func(t *testing.T) {
		got := FormatListMarkdown(ListOutput{Distributions: []Output{{ID: 5, Codename: "sid|x", Suite: "unstable", Components: []string{"main"}, Architectures: []string{"all", "amd64"}}}})
		for _, want := range []string{"Debian Distributions", "sid&#124;x", "all, amd64", "package.debian_distribution_get"} {
			t.Run(want, func(t *testing.T) {
				if !strings.Contains(got, want) {
					t.Errorf("table lacks %q:\n%s", want, got)
				}
			})
		}
	})
}

// TestFormatMarkdown covers the card of one distribution.
func TestFormatMarkdown(t *testing.T) {
	got := FormatMarkdown(Output{ID: 5, Codename: "sid", Suite: "unstable", ValidTimeDurationSeconds: 604800, Components: []string{"main"}, Description: "line one\nline two"})
	for _, want := range []string{"Debian Distribution: sid", "unstable", "604800 seconds", "main", "line two", "package.debian_distribution_key_get"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("card lacks %q:\n%s", want, got)
			}
		})
	}
}

// TestFormat_GroupResults_NameTheGroupActions holds every rendering of a
// group's result to next steps that continue at the group: the project
// actions it used to name need a project the caller never gave. A project's
// result names the project actions and no group one. No project action ID is
// a substring of a group one, since those insert group_ after the domain.
func TestFormat_GroupResults_NameTheGroupActions(t *testing.T) {
	distribution := Output{ID: 5, Codename: "sid"}
	group := distribution
	group.Group = true
	cases := []struct {
		name      string
		rendering string
		want      []string
		notWant   []string
	}{
		{
			name:      "group list",
			rendering: FormatListMarkdown(ListOutput{Distributions: []Output{distribution}, Group: true}),
			want:      []string{actionGroupGet, actionGroupKeyGet},
			notWant:   []string{actionGet, actionKeyGet},
		},
		{
			name:      "group card",
			rendering: FormatMarkdown(group),
			want:      []string{actionGroupKeyGet, actionGroupUpdate},
			notWant:   []string{actionKeyGet, actionUpdate},
		},
		{
			name:      "group key",
			rendering: FormatKeyMarkdown(KeyOutput{Codename: "sid", PublicKey: "k", Group: true}),
			want:      []string{actionGroupGet},
			notWant:   []string{actionGet},
		},
		{
			name:      "project list",
			rendering: FormatListMarkdown(ListOutput{Distributions: []Output{distribution}}),
			want:      []string{actionGet, actionKeyGet},
			notWant:   []string{actionGroupGet, actionGroupKeyGet},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, want := range tc.want {
				if !strings.Contains(tc.rendering, want) {
					t.Errorf("rendering lacks %q:\n%s", want, tc.rendering)
				}
			}
			for _, notWant := range tc.notWant {
				if strings.Contains(tc.rendering, notWant) {
					t.Errorf("rendering names %q:\n%s", notWant, tc.rendering)
				}
			}
		})
	}
}

// TestFormatKeyMarkdown holds the key to a fence longer than any run of
// backticks it holds.
func TestFormatKeyMarkdown(t *testing.T) {
	got := FormatKeyMarkdown(KeyOutput{Codename: "sid", PublicKey: "-----BEGIN PGP PUBLIC KEY BLOCK-----\n```\n-----END-----"})
	if !strings.Contains(got, "````") || !strings.Contains(got, "BEGIN PGP PUBLIC KEY BLOCK") || !strings.Contains(got, "package.debian_distribution_get") {
		t.Errorf("key card = %s", got)
	}
}
