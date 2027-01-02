// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// search_filters_test.go holds the filters a search is narrowed by to what
// GitLab declares for them: each reaches the query of every route that
// declares it exactly as the caller set it, is absent when the caller did not,
// and is left out of the project route when only the group and instance ones
// declare it. It also holds the refusals: more labels than GitLab takes before
// any request, and GitLab's own refusal of a filter only advanced search takes
// with the backend it needs.
package search

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// baseKeys are the keys every search sends whatever filters it carries.
var baseKeys = []string{"scope", "search"}

// filterOf keeps the filters of a query: every key but the scope and the
// text every search sends.
func filterOf(query url.Values) url.Values {
	filters := maps.Clone(query)
	for _, key := range baseKeys {
		delete(filters, key)
	}
	return filters
}

// filteredSearch is one search run with every filter it takes, on each route
// it reaches.
type filteredSearch struct {
	routes []searchedIn
	// all runs the search with every filter set, and none with none.
	all, none func(ctx context.Context, client *gitlabclient.Client, in searchedIn) error
	// want is what all sends, and groupOnly the keys of it a project search
	// is sent without.
	want      url.Values
	groupOnly []string
}

// filteredSearches returns the searches that take a filter, by the scope they
// send.
func filteredSearches() map[string]filteredSearch {
	inProject := searchedIn{project: "42", path: pathSearchProject}
	inGroup := searchedIn{group: "7", path: pathSearchGroup}
	inInstance := searchedIn{path: pathSearchGlobal}
	everywhere := []searchedIn{inProject, inGroup, inInstance}
	archived := ArchivedInput{IncludeArchived: new(true)}
	issuable := IssuableFiltersInput{
		Fields: []string{"title"}, AuthorUsername: "ana", NotAuthorUsername: "bot", LabelName: []string{"bug", "ui"},
	}
	issues := func(input IssuesInput) func(context.Context, *gitlabclient.Client, searchedIn) error {
		return func(ctx context.Context, client *gitlabclient.Client, in searchedIn) error {
			input.ProjectID, input.GroupID, input.Query = in.project, in.group, "alpha"
			_, err := Issues(ctx, client, input)
			return err
		}
	}
	mergeRequests := func(input MergeRequestsInput) func(context.Context, *gitlabclient.Client, searchedIn) error {
		return func(ctx context.Context, client *gitlabclient.Client, in searchedIn) error {
			input.ProjectID, input.GroupID, input.Query = in.project, in.group, "alpha"
			_, err := MergeRequests(ctx, client, input)
			return err
		}
	}
	code := func(input CodeInput) func(context.Context, *gitlabclient.Client, searchedIn) error {
		return func(ctx context.Context, client *gitlabclient.Client, in searchedIn) error {
			input.ProjectID, input.GroupID, input.Query = in.project, in.group, "alpha"
			_, err := Code(ctx, client, input)
			return err
		}
	}
	commits := func(input ArchivedInput) func(context.Context, *gitlabclient.Client, searchedIn) error {
		return func(ctx context.Context, client *gitlabclient.Client, in searchedIn) error {
			_, err := Commits(ctx, client, CommitsInput{ProjectID: in.project, GroupID: in.group, Query: "alpha", ArchivedInput: input})
			return err
		}
	}
	milestones := func(input ArchivedInput) func(context.Context, *gitlabclient.Client, searchedIn) error {
		return func(ctx context.Context, client *gitlabclient.Client, in searchedIn) error {
			_, err := Milestones(ctx, client, MilestonesInput{ProjectID: in.project, GroupID: in.group, Query: "alpha", ArchivedInput: input})
			return err
		}
	}
	wiki := func(input ArchivedInput) func(context.Context, *gitlabclient.Client, searchedIn) error {
		return func(ctx context.Context, client *gitlabclient.Client, in searchedIn) error {
			_, err := Wiki(ctx, client, WikiInput{ProjectID: in.project, GroupID: in.group, Query: "alpha", ArchivedInput: input})
			return err
		}
	}
	projects := func(input ArchivedInput) func(context.Context, *gitlabclient.Client, searchedIn) error {
		return func(ctx context.Context, client *gitlabclient.Client, in searchedIn) error {
			_, err := Projects(ctx, client, ProjectsInput{GroupID: in.group, Query: "alpha", ArchivedInput: input})
			return err
		}
	}
	onlyArchived := url.Values{"include_archived": {"true"}}
	archivedKey := []string{"include_archived"}
	return map[string]filteredSearch{
		"issues": {
			routes: everywhere, groupOnly: archivedKey, none: issues(IssuesInput{}),
			all: issues(IssuesInput{State: "opened", Confidential: new(false), IssuableFiltersInput: issuable, ArchivedInput: archived}),
			want: url.Values{
				"state": {"opened"}, "confidential": {"false"}, "include_archived": {"true"}, "fields": {"title"},
				"author_username": {"ana"}, "not[author_username]": {"bot"}, "label_name": {"bug,ui"},
			},
		},
		"merge_requests": {
			routes: everywhere, groupOnly: archivedKey, none: mergeRequests(MergeRequestsInput{}),
			all: mergeRequests(MergeRequestsInput{
				State: "merged", SourceBranch: "feature", NotSourceBranch: "wip", TargetBranch: "main", NotTargetBranch: "legacy",
				IssuableFiltersInput: issuable, ArchivedInput: archived,
			}),
			want: url.Values{
				"state": {"merged"}, "include_archived": {"true"}, "fields": {"title"},
				"source_branch": {"feature"}, "not[source_branch]": {"wip"}, "target_branch": {"main"}, "not[target_branch]": {"legacy"},
				"author_username": {"ana"}, "not[author_username]": {"bot"}, "label_name": {"bug,ui"},
			},
		},
		"blobs": {
			routes: everywhere, groupOnly: []string{"include_archived", "exclude_forks"}, none: code(CodeInput{}),
			all:  code(CodeInput{ExcludeForks: new(false), ArchivedInput: archived}),
			want: url.Values{"exclude_forks": {"false"}, "include_archived": {"true"}},
		},
		"commits": {
			routes: everywhere, groupOnly: archivedKey, none: commits(ArchivedInput{}), all: commits(archived), want: onlyArchived,
		},
		"milestones": {
			routes: everywhere, groupOnly: archivedKey, none: milestones(ArchivedInput{}), all: milestones(archived), want: onlyArchived,
		},
		"wiki_blobs": {
			routes: everywhere, groupOnly: archivedKey, none: wiki(ArchivedInput{}), all: wiki(archived), want: onlyArchived,
		},
		"projects": {
			routes: []searchedIn{inGroup, inInstance}, none: projects(ArchivedInput{}), all: projects(archived), want: onlyArchived,
		},
	}
}

// TestSearch_Filters_ReachEveryRouteThatDeclaresThem verifies that each search
// sends the filters it takes as the caller set them, a false included, on the
// three routes, that a project search is sent without the two only the group
// and instance routes declare, and that a search given no filter sends none,
// not even as an empty value.
func TestSearch_Filters_ReachEveryRouteThatDeclaresThem(t *testing.T) {
	for scope, search := range filteredSearches() {
		for _, in := range search.routes {
			onRoute := maps.Clone(search.want)
			if in.project != "" {
				for _, key := range search.groupOnly {
					delete(onRoute, key)
				}
			}
			for name, tt := range map[string]struct {
				run  func(context.Context, *gitlabclient.Client, searchedIn) error
				want url.Values
			}{
				"every filter": {search.all, onRoute},
				"no filter":    {search.none, url.Values{}},
			} {
				t.Run(scope+in.path+"/"+name, func(t *testing.T) {
					client := testutil.NewTestClient(t, answerSearch(t, in.path, scope, tt.want))
					if err := tt.run(t.Context(), client, in); err != nil {
						t.Fatalf("%s error = %v", scope, err)
					}
				})
			}
		}
	}
}

// answerSearch answers a search with an empty page and reports one that is not
// sent to path in scope with exactly the filters of want.
func answerSearch(t *testing.T, path, scope string, want url.Values) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.URL.Path != path || query.Get("scope") != scope {
			t.Errorf("search sent to %s in scope %q, want %s in scope %q", r.URL.Path, query.Get("scope"), path, scope)
		}
		if got := filterOf(query); !maps.EqualFunc(got, want, slices.Equal) {
			t.Errorf("filters sent = %v, want %v", got, want)
		}
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	})
}

// issuableSearches are the two searches that take the filters of advanced
// search, each run with input, by the name its errors carry.
func issuableSearches(filters IssuableFiltersInput) map[string]func(context.Context, *gitlabclient.Client) error {
	return map[string]func(context.Context, *gitlabclient.Client) error{
		"searchIssues": func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := Issues(ctx, client, IssuesInput{Query: "alpha", IssuableFiltersInput: filters})
			return err
		},
		"searchMergeRequests": func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := MergeRequests(ctx, client, MergeRequestsInput{Query: "alpha", IssuableFiltersInput: filters})
			return err
		},
	}
}

// TestSearch_LabelNames_MoreThanGitLabTakesAreRefusedBeforeAnyRequest verifies
// that the issue and merge request searches take the 30 labels GitLab declares
// and refuse one more, naming both numbers, with nothing sent.
func TestSearch_LabelNames_MoreThanGitLabTakesAreRefusedBeforeAnyRequest(t *testing.T) {
	labels := slices.Repeat([]string{"bug"}, 31)
	for operation, run := range issuableSearches(IssuableFiltersInput{LabelName: labels}) {
		t.Run(operation+"/31 labels", func(t *testing.T) {
			err := run(t.Context(), testutil.NewTestClient(t, testutil.ForbiddenHandler(t)))
			if want := operation + ": label_name takes at most 30 labels, got 31"; err == nil || err.Error() != want {
				t.Errorf("error = %v, want %q", err, want)
			}
		})
	}
	for operation, run := range issuableSearches(IssuableFiltersInput{LabelName: labels[:30]}) {
		t.Run(operation+"/30 labels", func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))
			if err := run(t.Context(), client); err != nil {
				t.Errorf("30 labels refused: %v", err)
			}
		})
	}
}

// TestSearch_AdvancedFilterRefused_HintNamesAdvancedSearch verifies that
// GitLab's refusal of a filter only advanced search takes reaches the caller
// with GitLab's message and a hint naming that backend and the two lists that
// filter with none, and that any other 400 keeps the hint every search shares.
func TestSearch_AdvancedFilterRefused_HintNamesAdvancedSearch(t *testing.T) {
	const sharedHint = "check query and scope parameters"
	for operation, run := range issuableSearches(IssuableFiltersInput{AuthorUsername: "ana"}) {
		for name, tt := range map[string]struct {
			message, want, notWant string
		}{
			"a filter on basic search": {"author_username is supported only for advanced search", advancedFilterHint, sharedHint},
			"another refusal":          {"scope is invalid", sharedHint, advancedFilterHint},
		} {
			t.Run(operation+"/"+name, func(t *testing.T) {
				client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"`+tt.message+`"}`)
				}))
				err := run(t.Context(), client)
				if err == nil {
					t.Fatal("a refused search returned no error")
				}
				if !strings.Contains(err.Error(), tt.message) || !strings.Contains(err.Error(), tt.want) {
					t.Errorf("error %q, want GitLab's %q and the hint %q", err, tt.message, tt.want)
				}
				if strings.Contains(err.Error(), tt.notWant) {
					t.Errorf("error %q carries the hint %q", err, tt.notWant)
				}
			})
		}
	}
}

// TestSearch_Filters_PublishWhatEachScopeTakes verifies the input schema of
// every search: the states an issue and a merge request search is filtered by,
// the one field and the 30 labels both take, include_archived on every scope
// GitLab leaves archived projects out of, and none of them on a search GitLab
// would ignore them on.
func TestSearch_Filters_PublishWhatEachScopeTakes(t *testing.T) {
	issuable := []string{"author_username", "fields", "include_archived", "label_name", "not_author_username", "state"}
	branches := []string{"not_source_branch", "not_target_branch", "source_branch", "target_branch"}
	takes := map[string][]string{
		"issues":         append([]string{"confidential"}, issuable...),
		"merge_requests": append(slices.Clone(branches), issuable...),
		"code":           {"exclude_forks", "include_archived"},
		"commits":        {"include_archived"},
		"milestones":     {"include_archived"},
		"projects":       {"include_archived"},
		"wiki":           {"include_archived"},
	}
	filters := append(append([]string{"confidential", "exclude_forks"}, issuable...), branches...)
	states := map[string][]any{
		"issues":         {"all", "opened", "closed"},
		"merge_requests": {"all", "opened", "closed", "merged"},
	}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, http.NotFoundHandler())) {
		if strings.HasPrefix(spec.Name, "glql") || spec.Name == specSemanticCode {
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
			for _, filter := range filters {
				if _, offered := properties[filter]; offered != slices.Contains(takes[spec.Name], filter) {
					t.Errorf("%s offered = %v, want %v", filter, offered, !offered)
				}
			}
			if want, stated := states[spec.Name]; stated {
				checkIssuableOverrides(t, spec.InputSchemaOverrides, want)
			}
		})
	}
}

// checkIssuableOverrides reports an issue or merge request search that does
// not publish states, the one field and the 30 labels GitLab takes.
func checkIssuableOverrides(t *testing.T, overrides []toolutil.InputSchemaOverride, states []any) {
	t.Helper()
	published := map[string]map[string]any{}
	for _, override := range overrides {
		published[override.PropertyPath] = override.Values
	}
	if got, _ := published["state"]["enum"].([]any); !slices.Equal(got, states) {
		t.Errorf("state enum = %v, want %v", got, states)
	}
	if got, _ := published["fields"]["enum"].([]any); !slices.Equal(got, []any{"title"}) {
		t.Errorf("fields enum = %v, want title alone", got)
	}
	if got := published["label_name"]["maxItems"]; got != 30 {
		t.Errorf("label_name maxItems = %v, want 30", got)
	}
}
