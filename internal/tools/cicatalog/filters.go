// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package cicatalog

import (
	"errors"
	"fmt"
	"maps"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The listing's filters.
//
// ciCatalogResources gained its filters over several releases, and GitLab
// refuses a whole document that names an argument it does not have, so a
// listing is sent the oldest document that names every filter the caller set:
// queryListResources for the search, the scope, the sort, the topics and the
// verification level (18.1, which the selection already needs), and one of the
// three below for a newer filter. The releases were read from GitLab's
// resolver at each tag. A caller who sets no filter is sent queryListResources,
// which names topics and verificationLevel with no value for either, and GitLab
// reads an argument whose variable is absent as one that was not given.

// queryListResourcesByAccess is queryListResources with the minimum role the
// caller holds on the resource's project, which GitLab has from 18.8.
const queryListResourcesByAccess = `
query($search: String, $scope: CiCatalogResourceScope, $sort: CiCatalogResourceSort, $topics: [String!], $verificationLevel: CiCatalogResourceVerificationLevel, $minAccessLevel: AccessLevelEnum, $first: Int, $after: String, $last: Int, $before: String) {
  ciCatalogResources(
    search: $search
    scope: $scope
    sort: $sort
    topics: $topics
    verificationLevel: $verificationLevel
    minAccessLevel: $minAccessLevel
    first: $first
    after: $after
    last: $last
    before: $before
  ) {` + listResourcesSelection

// queryListResourcesByGroup adds the groups the resource's project is in,
// which GitLab has from 19.0.
const queryListResourcesByGroup = `
query($search: String, $scope: CiCatalogResourceScope, $sort: CiCatalogResourceSort, $topics: [String!], $verificationLevel: CiCatalogResourceVerificationLevel, $minAccessLevel: AccessLevelEnum, $groupIds: [GroupID!], $first: Int, $after: String, $last: Int, $before: String) {
  ciCatalogResources(
    search: $search
    scope: $scope
    sort: $sort
    topics: $topics
    verificationLevel: $verificationLevel
    minAccessLevel: $minAccessLevel
    groupIds: $groupIds
    first: $first
    after: $after
    last: $last
    before: $before
  ) {` + listResourcesSelection

// queryListResourcesExcluding adds the verification level to leave out, which
// GitLab has from 19.7.
const queryListResourcesExcluding = `
query($search: String, $scope: CiCatalogResourceScope, $sort: CiCatalogResourceSort, $topics: [String!], $verificationLevel: CiCatalogResourceVerificationLevel, $minAccessLevel: AccessLevelEnum, $groupIds: [GroupID!], $excludeVerificationLevel: CiCatalogResourceVerificationLevel, $first: Int, $after: String, $last: Int, $before: String) {
  ciCatalogResources(
    search: $search
    scope: $scope
    sort: $sort
    topics: $topics
    verificationLevel: $verificationLevel
    minAccessLevel: $minAccessLevel
    groupIds: $groupIds
    excludeVerificationLevel: $excludeVerificationLevel
    first: $first
    after: $after
    last: $last
    before: $before
  ) {` + listResourcesSelection

// queryGetResourceSearching is queryGetResource with both version connections
// narrowed to the versions whose number contains a text, which GitLab has from
// 18.11. GitLab matches the parsed number, 1.2.0-rc1 for the tag v1.2.0-rc1
// (Ci::Catalog::Resources::Version.search_by_version), and answers both
// connections in one order, so the README is the first version's.
const queryGetResourceSearching = `
query($id: CiCatalogResourceID, $fullPath: ID, $versionSearch: String) {
  ciCatalogResource(id: $id, fullPath: $fullPath) {` + getResourceFields + `
    versions(first: 10, search: $versionSearch) {` + getVersionSelection + `
    latestVersion: versions(first: 1, search: $versionSearch) {` + getReadmeSelection

// scopeNamespaces is the scope minAccessLevel is read in.
const scopeNamespaces = "NAMESPACES"

// filterVariables is the variables of the filters the input sets, or a refusal
// of one GitLab would read past. minAccessLevel is the one that needs it:
// Ci::Catalog::Listing#by_scope applies it in the NAMESPACES scope alone, so in
// the other the caller would be handed the whole catalog as if it were theirs.
func (i ListInput) filterVariables() (map[string]any, error) {
	if i.MinAccessLevel != "" && i.Scope != scopeNamespaces {
		return nil, errors.New("min_access_level filters the resources of your own namespaces and GitLab ignores it in any other scope. To use it, set scope to NAMESPACES")
	}
	if i.VerificationLevel != "" && i.VerificationLevel == i.ExcludeVerificationLevel {
		return nil, fmt.Errorf("verification_level and exclude_verification_level both name %s, which no resource satisfies. Keep one of them", i.VerificationLevel)
	}
	vars := map[string]any{}
	for name, value := range map[string]string{
		"search":                   i.Search,
		"scope":                    i.Scope,
		"sort":                     i.Sort,
		"verificationLevel":        i.VerificationLevel,
		"excludeVerificationLevel": i.ExcludeVerificationLevel,
		"minAccessLevel":           i.MinAccessLevel,
	} {
		if value != "" {
			vars[name] = value
		}
	}
	if len(i.Topics) > 0 {
		vars["topics"] = i.Topics
	}
	if len(i.GroupIDs) > 0 {
		groups := make([]string, 0, len(i.GroupIDs))
		for _, id := range i.GroupIDs {
			if id <= 0 {
				return nil, fmt.Errorf("group_ids holds %d, and a group's numeric ID is a positive number, as the group reads report it", id)
			}
			groups = append(groups, toolutil.FormatGID("Group", id))
		}
		vars["groupIds"] = groups
	}
	return vars, nil
}

// listVariables is every variable of a listing: its page and its filters.
func (i ListInput) listVariables(document string) (map[string]any, error) {
	vars, err := i.Variables(document)
	if err != nil {
		return nil, err
	}
	filters, err := i.filterVariables()
	if err != nil {
		return nil, err
	}
	maps.Copy(vars, filters)
	return vars, nil
}
