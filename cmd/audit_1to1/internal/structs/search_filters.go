// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package structs

import "slices"

// searchInputs are the inputs of the ten searches, every one of which fills
// client-go's one SearchOptions.
var searchInputs = []string{
	"CodeInput", "CommitsInput", "IssuesInput", "MergeRequestsInput", "MilestonesInput",
	"NotesInput", "ProjectsInput", "SnippetsInput", "UsersInput", "WikiInput",
}

// The reasons a search offers no filter of another scope. GitLab declares one
// param set on each search route and reads each filter in the scopes named
// here, so a filter another scope was sent did nothing or was refused.
const (
	// searchRefRepositoryScopes is the reason the searches of a scope that
	// reads no repository offer no ref.
	searchRefRepositoryScopes = "ref names the branch or tag a blobs, commits or wiki_blobs search reads (search.md, search within a project), and of the three search routes only GET /projects/:id/search declares it (gitlab-api-live.json, 19.6.1-ee); the issues, merge_requests, milestones, notes, projects, snippet_titles and users scopes read no repository"
	searchArchivedScopes      = "include_archived chooses whether the projects, issues, merge_requests, milestones, blobs, commits and wiki_blobs scopes search archived projects (lib/api/search.rb, the param's description in gitlab-api-live.json); the notes, snippet_titles and users scopes read none"
	searchCodeScope           = "num_context_lines, regex and exclude_forks are read by the blobs scope alone (ee/lib/ee/api/search.rb), and no other search answers with code"
	searchConfidentialScope   = "confidential filters the issues scope alone (lib/api/search.rb): no other result carries it"
	searchIssuableScopes      = "state, fields and the author and label filters are read by the issues and merge_requests scopes alone (lib/api/search.rb and FIELDS_SUPPORTED_SCOPES and MR_FILTER_SCOPES of ee/lib/ee/api/search.rb)"
	searchBranchScope         = "the source and target branch filters are read by the merge_requests scope alone (ee/lib/ee/api/search.rb): no other result has branches"
)

// searchFilter is a group of the filters of SearchOptions some searches offer
// and the others do not.
type searchFilter struct {
	tags    []string
	offered []string
	reason  string
}

// searchFilters are the filters of SearchOptions with the searches that offer
// each.
var searchFilters = []searchFilter{
	{tags: []string{"ref"}, offered: []string{"CodeInput", "CommitsInput", "WikiInput"}, reason: searchRefRepositoryScopes},
	{
		tags:    []string{"include_archived"},
		offered: []string{"CodeInput", "CommitsInput", "IssuesInput", "MergeRequestsInput", "MilestonesInput", "ProjectsInput", "WikiInput"},
		reason:  searchArchivedScopes,
	},
	{tags: []string{"num_context_lines", "regex", "exclude_forks"}, offered: []string{"CodeInput"}, reason: searchCodeScope},
	{tags: []string{"confidential"}, offered: []string{"IssuesInput"}, reason: searchConfidentialScope},
	{
		tags:    []string{"state", "fields", "author_username", "not[author_username]", "label_name"},
		offered: []string{"IssuesInput", "MergeRequestsInput"},
		reason:  searchIssuableScopes,
	},
	{
		tags:    []string{"source_branch", "not[source_branch]", "target_branch", "not[target_branch]"},
		offered: []string{"MergeRequestsInput"},
		reason:  searchBranchScope,
	},
}

// withSearchFilters adds to entries one declaration per filter and search
// that does not offer it, and returns entries.
func withSearchFilters(entries map[string]string) map[string]string {
	for _, filter := range searchFilters {
		for _, input := range searchInputs {
			if slices.Contains(filter.offered, input) {
				continue
			}
			for _, tag := range filter.tags {
				entries["search."+input+"."+tag] = filter.reason
			}
		}
	}
	return entries
}
