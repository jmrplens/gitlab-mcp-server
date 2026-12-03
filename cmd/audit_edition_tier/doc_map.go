// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import "strings"

// docAreaForPackage maps an owner package name to the GitLab API doc area
// (the doc/api/<area>.md basename). Returns ok=false when no mapping exists so
// the domain is reported as needing manual triage.
//
// The map is intentionally explicit rather than heuristic: GitLab doc filenames
// do not follow a single rule from the Go package name, and a wrong mapping
// would silently grade an action against the wrong tier.
func docAreaForPackage(pkg string) (area string, ok bool) {
	area, ok = docAreaByPackage[pkg]
	return area, ok
}

// docAreaByPackage is populated in doc_map_data.go.
var docAreaByPackage = map[string]string{}

// docRef identifies one documentation page. Area is relative to doc/api/ by
// default; when userDoc is set it is relative to doc/, for endpoint families
// whose only tier badge lives on a user-facing page.
type docRef struct {
	area    string
	userDoc bool
}

// docPath returns the repo-relative markdown path, for report notes.
func (r docRef) docPath() string {
	if r.userDoc {
		return "doc/" + r.area + ".md"
	}
	return "doc/api/" + r.area + ".md"
}

// actionDocOverrides maps canonical action-ID prefixes to the page that
// actually documents that endpoint family when the owner package's page does
// not. Two documentation gaps require this indirection:
//
//   - cross-page families: the owner package's page omits the endpoints
//     entirely (group webhooks are absent from groups.md and live on
//     group_webhooks.md);
//   - badge-less API sections: the API page documents the endpoints but the
//     tier badge exists only on a user-facing page (merge request dependencies
//     have no badge in merge_requests.md; the tier is stated in
//     doc/user/project/merge_requests/dependencies.md).
//
// mrDependenciesDoc is the user page that states the tier of merge request
// dependencies, from either end of one.
var mrDependenciesDoc = docRef{area: "user/project/merge_requests/dependencies", userDoc: true}

// Unlike acceptedTierExceptions, no tier is hardcoded here: the expected tier
// is parsed from the referenced page's own badge, keeping the audit
// doc-grounded.
var actionDocOverrides = []struct {
	prefix string
	ref    docRef
}{
	{prefix: "group.hook_", ref: docRef{area: "group_webhooks"}},
	{prefix: "merge_request.dependencies_", ref: mrDependenciesDoc},
	{prefix: "merge_request.dependency_", ref: mrDependenciesDoc},
	// The merge requests one blocks are the other end of the same dependencies.
	{prefix: "merge_request.blockees_", ref: mrDependenciesDoc},
	// Code Review Analytics has no API page; its feature page carries the badge.
	{prefix: "merge_request.code_review_analytics", ref: docRef{area: "user/analytics/code_review_analytics", userDoc: true}},
	// The policy store is documented on its own page, which the owner
	// package's compliance_policy_settings page does not mention.
	{prefix: "compliance_policy.store_", ref: docRef{area: "policy_store"}},
	// The virtual registry package's page is the Maven one; the container
	// registries and the cleanup policy have pages of their own. The npm
	// registries have none yet and are graded by the Maven page, whose
	// license, packages_virtual_registry, gates them too
	// (ee/lib/api/concerns/virtual_registries/packages/npm/shared_setup.rb).
	{prefix: "virtual_registry.container_", ref: docRef{area: "container_virtual_registries"}},
	{prefix: "virtual_registry.cleanup_policy_", ref: docRef{area: "virtual_registries_cleanup_policies"}},
}

// docOverrideForAction returns the doc page override for a canonical action ID,
// if one is declared.
func docOverrideForAction(id string) (docRef, bool) {
	for _, o := range actionDocOverrides {
		if strings.HasPrefix(id, o.prefix) {
			return o.ref, true
		}
	}
	return docRef{}, false
}
