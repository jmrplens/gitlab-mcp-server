// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

// contentDeclarations answers the findings of lot L12 of issue 1599, on the
// routes the actions of snippets, the wikis, pages, milestones, the labels,
// epics, the boards, the iterations, badges, deploykeys and projectmirrors
// reach. paramDeclarations appends it after its own rows, in the order
// lotDeclarations names the lots.
func contentDeclarations() []paramDeclaration {
	// Reasons, local so the coverage profile, which marks function bodies
	// only, sees them. Every GitLab path and line is read at v19.6.1-ee unless
	// its reason names 19.7, and every client-go struct at v3.72.0.
	const (
		reasonWikiNoteConfidential = "lib/api/notes.rb:158 declares confidential on the creation of a note of every noteable, a wiki " +
			"page's included (Helpers::NotesHelpers.noteable_types names WikiPage::Meta), as the deprecated name of internal, " +
			"and reads internal: params[:internal] || params[:confidential] (lib/api/notes.rb:177); a wiki page may hold an " +
			"internal note (Note#noteable_can_have_confidential_note?, app/models/note.rb:1001-1003), and the wiki note " +
			"creations offer internal"
		reasonWikiNoteConfidentialUpdate = "lib/api/notes.rb:203 declares confidential on the update of a note as a deprecated flag " +
			"that cannot change anything: Note#ensure_confidentiality_not_changed refuses any change of it on a saved note, " +
			"so the update of a wiki page's note applies none"
		reasonWikiNoteDiffHeadSHA = "lib/api/notes.rb:161 declares merge_request_diff_head_sha for every noteable, and only the " +
			"/merge quick action reads it (Notes::CreateService#quick_action_options, lib/gitlab/quick_actions/" +
			"merge_request_actions.rb, types MergeRequest), which a wiki page's note never runs, so the creation applies none"
		reasonWikiFrontMatter = "CreateWikiPageOptions, EditWikiPageOptions, CreateGroupWikiPageOptions and EditGroupWikiPageOptions " +
			"lack front_matter, the hash with the page's front matter title, which lib/api/wikis.rb:122 declares on the " +
			"creation and lib/api/wikis.rb:157 on the update of a project's and a group's wiki page"
		reasonSnippetListDates = "ListSnippetsOptions and ExploreSnippetsOptions embed ListOptions alone and lack created_after " +
			"and created_before, which lib/api/snippets.rb:39-40 declares on the list of the user's snippets and " +
			"lib/api/snippets.rb:63-64 on the list of public snippets"
		reasonPagesDomainFilter = "ListAllPagesDomains takes no option struct, so it cannot send domain, which " +
			"lib/api/pages_domains.rb:53 declares on the instance list of Pages domains and lib/api/pages_domains.rb:58-61 " +
			"applies as a lookup of that one domain"
		reasonPagesDomainRename = "lib/api/pages_domains.rb:119-120 declares certificate and key with as: :user_provided_certificate " +
			"and as: :user_provided_key and names those targets in all_or_none_of (lib/api/pages_domains.rb:124), which " +
			"is why the live record lists them; declared(params) at lib/api/pages_domains.rb:130 fills them from certificate " +
			"and key alone, so a request naming them is never read, and pages.domain_create sends certificate and key"
		reasonGroupLabelGet = "GetGroupLabel takes no option struct, so it cannot send include_ancestor_groups, " +
			"include_descendant_groups or only_group_labels, which lib/api/group_labels.rb:61-69 declares on the read of " +
			"one group label"
		reasonProjectLabelGet = "GetLabel takes no option struct, so it cannot send include_ancestor_groups, which " +
			"lib/api/labels.rb:57 declares on the read of one project label"
		reasonIterationListFilters = "ListGroupIterationsOptions and ListProjectIterationsOptions lack in, include_descendants, " +
			"updated_after and updated_before, which ee/lib/api/iterations.rb:27-48 declares in list_params on the list of " +
			"a group's and a project's iterations"
	)
	declared := []paramDeclaration{}
	add := func(category, reason, route string, params ...string) {
		for _, param := range params {
			declared = append(declared, paramDeclaration{Route: route, Param: param, Category: category, Reason: reason})
		}
	}

	for _, scope := range []string{"projects", "groups"} {
		notes := "/" + scope + "/:id/wiki_pages/:noteable_id/notes"
		add(categoryDeprecatedAlias, reasonWikiNoteConfidential, "POST "+notes, "confidential")
		add(categoryDeclaredNotApplied, reasonWikiNoteDiffHeadSHA, "POST "+notes, "merge_request_diff_head_sha")
		add(categoryDeclaredNotApplied, reasonWikiNoteConfidentialUpdate, "PUT "+notes+"/:note_id", "confidential")
		declared = append(declared, awaiting("POST /"+scope+"/:id/wikis", reasonWikiFrontMatter, "front_matter")...)
		declared = append(declared, awaiting("PUT /"+scope+"/:id/wikis/:slug", reasonWikiFrontMatter, "front_matter")...)
		declared = append(declared, awaiting("GET /"+scope+"/:id/iterations", reasonIterationListFilters, "in", "include_descendants", "updated_after", "updated_before")...)
	}
	for _, route := range []string{"GET /snippets", "GET /snippets/public"} {
		declared = append(declared, awaiting(route, reasonSnippetListDates, "created_after", "created_before")...)
	}
	declared = append(declared, awaiting("GET /pages/domains", reasonPagesDomainFilter, "domain")...)
	add(categoryDeclaredNotApplied, reasonPagesDomainRename, "POST /projects/:id/pages/domains", "user_provided_certificate", "user_provided_key")
	declared = append(declared, awaiting("GET /groups/:id/labels/:name", reasonGroupLabelGet, "include_ancestor_groups", "include_descendant_groups", "only_group_labels")...)
	declared = append(declared, awaiting("GET /projects/:id/labels/:name", reasonProjectLabelGet, "include_ancestor_groups")...)
	return declared
}
