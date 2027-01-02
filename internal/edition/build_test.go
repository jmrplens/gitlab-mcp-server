// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package edition

import "testing"

// TestBuild_String_SpellsEachBuild pins the spelling the logs and the cache
// keys use, a value outside the four included.
func TestBuild_String_SpellsEachBuild(t *testing.T) {
	cases := map[Build]string{
		BuildUnknown:      "unknown",
		BuildCommunity:    "ce",
		BuildEnterprise:   "ee",
		BuildGitLabDotCom: "gitlab.com",
		Build(9):          "unknown",
	}
	for build, want := range cases {
		t.Run(want, func(t *testing.T) {
			if got := build.String(); got != want {
				t.Errorf("Build(%d).String() = %q, want %q", build, got, want)
			}
		})
	}
}

// TestBuild_IsEnterprise_GitLabComRunsThatBuild verifies which builds have what
// Enterprise Edition alone has.
func TestBuild_IsEnterprise_GitLabComRunsThatBuild(t *testing.T) {
	for build, want := range map[Build]bool{BuildUnknown: false, BuildCommunity: false, BuildEnterprise: true, BuildGitLabDotCom: true} {
		t.Run(build.String(), func(t *testing.T) {
			if got := build.IsEnterprise(); got != want {
				t.Errorf("%s.IsEnterprise() = %t, want %t", build, got, want)
			}
		})
	}
}

// TestBuild_Serving_PaidTiersAndGitLabComAreKnown verifies that the build read
// decides only at the Free tier of an instance that is not GitLab.com, which is
// itself at every tier.
func TestBuild_Serving_PaidTiersAndGitLabComAreKnown(t *testing.T) {
	cases := []struct {
		name   string
		build  Build
		tier   Tier
		dotcom bool
		want   Build
	}{
		{"free self-managed unread", BuildUnknown, Free, false, BuildUnknown},
		{"free self-managed community", BuildCommunity, Free, false, BuildCommunity},
		{"free self-managed enterprise", BuildEnterprise, Free, false, BuildEnterprise},
		{"free on GitLab.com", BuildUnknown, Free, true, BuildGitLabDotCom},
		{"ultimate on GitLab.com", BuildEnterprise, Ultimate, true, BuildGitLabDotCom},
		{"premium on an instance read as GitLab.com", BuildGitLabDotCom, Premium, false, BuildGitLabDotCom},
		{"premium unread", BuildUnknown, Premium, false, BuildEnterprise},
		{"ultimate unread", BuildUnknown, Ultimate, false, BuildEnterprise},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.build.Serving(tc.tier, tc.dotcom); got != tc.want {
				t.Errorf("%s.Serving(%s, %t) = %s, want %s", tc.build, tc.tier, tc.dotcom, got, tc.want)
			}
		})
	}
}

// TestBuild_TierOn_CommunityEditionIsFree verifies that no tier above Free is
// served on a Community Edition build, and that every other build keeps the
// tier it was given.
func TestBuild_TierOn_CommunityEditionIsFree(t *testing.T) {
	cases := []struct {
		name  string
		build Build
		tier  Tier
		want  Tier
	}{
		{"ultimate on community", BuildCommunity, Ultimate, Free},
		{"free on community", BuildCommunity, Free, Free},
		{"premium on enterprise", BuildEnterprise, Premium, Premium},
		{"ultimate unread", BuildUnknown, Ultimate, Ultimate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.build.TierOn(tc.tier); got != tc.want {
				t.Errorf("%s.TierOn(%s) = %s, want %s", tc.build, tc.tier, got, tc.want)
			}
		})
	}
}

// TestDescribedBuild_FreeIsCommunityEdition verifies the build a tier is
// written down at where there is no instance to ask.
func TestDescribedBuild_FreeIsCommunityEdition(t *testing.T) {
	for tier, want := range map[Tier]Build{Free: BuildCommunity, Premium: BuildEnterprise, Ultimate: BuildEnterprise} {
		t.Run(tier.String(), func(t *testing.T) {
			if got := DescribedBuild(tier); got != want {
				t.Errorf("DescribedBuild(%s) = %s, want %s", tier, got, want)
			}
		})
	}
}
