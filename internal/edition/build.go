// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package edition

// Build says which of GitLab's two builds an instance runs, and whether it is
// GitLab.com, which runs the Enterprise Edition one with features no other
// instance is given (Gitlab::Saas in ee/lib/gitlab/saas.rb). It is a fact of
// the instance and not a licensing tier: an Enterprise Edition build without a
// license is served at the [Free] tier and still answers routes and accepts
// params that no Community Edition build has. The zero value is
// [BuildUnknown].
type Build uint8

const (
	// BuildUnknown is an instance that has not said which build it is. What
	// only an Enterprise Edition build has is withheld from it, since offering
	// it would offer a Community Edition instance what it does not have.
	BuildUnknown Build = iota
	// BuildCommunity is a GitLab Community Edition build. It takes no license,
	// so its tier is always [Free].
	BuildCommunity
	// BuildEnterprise is a GitLab Enterprise Edition build, licensed or not, of
	// an instance that is not GitLab.com: a self-managed or a Dedicated one.
	BuildEnterprise
	// BuildGitLabDotCom is the Enterprise Edition build GitLab.com runs.
	BuildGitLabDotCom
)

// String returns "ce", "ee", "gitlab.com" or "unknown", as the logs and the
// cache keys spell a build.
func (b Build) String() string {
	switch b {
	case BuildCommunity:
		return "ce"
	case BuildEnterprise:
		return "ee"
	case BuildGitLabDotCom:
		return "gitlab.com"
	default:
		return "unknown"
	}
}

// IsEnterprise reports whether b is an Enterprise Edition build, GitLab.com's
// among them.
func (b Build) IsEnterprise() bool {
	return b == BuildEnterprise || b == BuildGitLabDotCom
}

// Serving returns the build a surface at tier is built for on an instance
// whose build was read as b. Two instances are known without being asked:
// GitLab.com (dotcom), and one served at [Premium] or [Ultimate], which is
// Enterprise Edition, since no Community Edition build takes the license those
// tiers need and a pinned one is taken at its word until the build is read.
// Every other instance is what it answered.
//
// It is what every cache key and filter is given, so the build tells two
// surfaces apart only where they differ: GitLab.com from every other instance,
// and the two builds at the [Free] tier.
func (b Build) Serving(tier Tier, dotcom bool) Build {
	switch {
	case dotcom || b == BuildGitLabDotCom:
		return BuildGitLabDotCom
	case tier >= Premium:
		return BuildEnterprise
	default:
		return b
	}
}

// TierOn returns the tier an instance of this build is served at when tier
// was pinned or detected for it. It is tier itself, except on a Community
// Edition build, which has nothing of a higher tier than [Free].
func (b Build) TierOn(tier Tier) Tier {
	if b == BuildCommunity {
		return Free
	}
	return tier
}

// Served is what a session was built for: the licensing tier, whether an
// operator pinned it rather than the server detecting it, and the build of the
// instance. Every refusal of something the tier or the build withholds is
// worded with it.
type Served struct {
	Tier   Tier
	Pinned bool
	Build  Build
}

// DescribedBuild returns the build a catalog written down for a tier is read
// at, by the generators, the audits and the evaluation, which describe a tier
// with no instance to ask. Free is Community Edition, the smaller of the two
// catalogs a Free instance may be served and the one the published figures name
// "Free/CE"; what an Enterprise Edition build adds without a license is stated
// beside it. A paid tier runs on Enterprise Edition alone.
func DescribedBuild(tier Tier) Build {
	if tier.IsEnterprise() {
		return BuildEnterprise
	}
	return BuildCommunity
}
