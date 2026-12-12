// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// relations_test.go covers the twenty-seven list handlers: the route and the
// query each sends at its scope, a bare cursor and a next link a previous page
// published, the rows each decodes, the refusals before any request, the
// hints GitLab's refusals carry and the context each request carries.
package workitemrelations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemrest"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// cursor is a cursor as GitLab writes one, base64 of a JSON object.
const cursor = "eyJpZCI6IjE0In0"

// The rows each list answers with, one entity of each kind.
const (
	awardEmojiBody = `[{"id":7,"name":"thumbsup","user":{"id":1,"username":"root","name":"Administrator","state":"active","web_url":"https://gitlab.example.com/root"},` +
		`"created_at":"2026-12-01T10:00:00.000Z","updated_at":"2026-12-01T10:00:00.000Z","awardable_id":42,"awardable_type":"Issue","url":null}]`
	mergeRequestJSON = `{"id":31,"iid":3,"project_id":5,"title":"Fix the bug","state":"opened","draft":false,"source_branch":"fix","target_branch":"main",` +
		`"author":{"id":1,"username":"root"},"web_url":"https://gitlab.example.com/g/p/-/merge_requests/3","created_at":"2026-12-01T10:00:00.000Z"}`
	closingMRsBody     = `[{"id":9,"from_mr_description":true,"merge_request":` + mergeRequestJSON + `}]`
	relatedMRsBody     = `[` + mergeRequestJSON + `]`
	todosBody          = `[{"id":11,"project":{"id":5,"name":"p","path_with_namespace":"g/p"},"author":{"id":1,"username":"root"},"action_name":"marked","target_type":"Issue","target_url":"https://gitlab.example.com/g/p/-/issues/2","body":"Fix it","state":"pending","created_at":"2026-12-01T10:00:00.000Z"}]`
	emailParticipants  = `[{"id":13,"email":"user@example.com","created_at":"2026-12-01T10:00:00.000Z"}]`
	featureFlagsBody   = `[{"id":17,"name":"new_ui","active":true,"path":"/g/p/-/feature_flags/1/edit","reference":"[feature_flag:1]"}]`
	linkedItemsBody    = `[{"id":19,"global_id":"gid://gitlab/WorkItem/19","iid":4,"title":"Blocked task","state":"opened","link_id":23,"link_type":"blocks","link_created_at":"2026-12-01T10:00:00.000Z","features":{"labels":{"labels":[]}}}]`
	linkedResourceBody = `[{"url":"https://zoom.us/j/123456789"}]`
	relatedBranchBody  = `[{"name":"2-fix-the-bug","compare_path":"/g/p/-/compare/main...2-fix-the-bug","pipeline_status":{"text":"Passed","label":"passed","group":"success","icon":"status_success"}}]`
)

// listCase is one handler: how to call it, the route it must send and the
// body the mock answers with, and what the page it publishes must hold.
type listCase struct {
	name string
	call func(context.Context, *gitlab.Client, workitemrest.CursorPage) (int, toolutil.PaginationOutput, error)
	path string
	body string
}

// rows counts what a page published and passes its pagination and error on.
func rows[O any](n func(O) int) func(O, error) (int, toolutil.PaginationOutput, error) {
	return func(out O, err error) (int, toolutil.PaginationOutput, error) {
		return n(out), paginationOf(any(out)), err
	}
}

// paginationOf reads the pagination of any of the nine list outputs.
func paginationOf(out any) toolutil.PaginationOutput {
	switch o := out.(type) {
	case AwardEmojiListOutput:
		return o.Pagination
	case ClosingMergeRequestListOutput:
		return o.Pagination
	case RelatedMergeRequestListOutput:
		return o.Pagination
	case TodoListOutput:
		return o.Pagination
	case EmailParticipantListOutput:
		return o.Pagination
	case FeatureFlagListOutput:
		return o.Pagination
	case LinkedItemListOutput:
		return o.Pagination
	case LinkedResourceListOutput:
		return o.Pagination
	case RelatedBranchListOutput:
		return o.Pagination
	}
	return toolutil.PaginationOutput{}
}

// The three containers the cases name, each in the form its scope accepts.
var (
	project   = ProjectWorkItem{ProjectID: "g/p", WorkItemIID: 2}
	namespace = NamespaceWorkItem{NamespaceID: "g/p", WorkItemIID: 2}
	group     = GroupWorkItem{GroupID: "7", WorkItemIID: 3}
)

// listCases are the twenty-seven handlers, nine lists at three scopes.
func listCases() []listCase {
	award := rows(func(o AwardEmojiListOutput) int { return len(o.AwardEmoji) })
	closing := rows(func(o ClosingMergeRequestListOutput) int { return len(o.ClosingMergeRequests) })
	todos := rows(func(o TodoListOutput) int { return len(o.Todos) })
	emails := rows(func(o EmailParticipantListOutput) int { return len(o.EmailParticipants) })
	flags := rows(func(o FeatureFlagListOutput) int { return len(o.FeatureFlags) })
	linked := rows(func(o LinkedItemListOutput) int { return len(o.LinkedItems) })
	resources := rows(func(o LinkedResourceListOutput) int { return len(o.LinkedResources) })
	branches := rows(func(o RelatedBranchListOutput) int { return len(o.Branches) })
	related := rows(func(o RelatedMergeRequestListOutput) int { return len(o.MergeRequests) })
	const (
		projectBase   = "/api/v4/projects/g%2Fp/-/work_items/2/"
		namespaceBase = "/api/v4/namespaces/g%2Fp/-/work_items/2/"
		groupBase     = "/api/v4/groups/7/-/work_items/3/"
	)
	return []listCase{
		{"project award emoji", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return award(ProjectAwardEmoji(ctx, c, ProjectListInput{project, p}))
		}, projectBase + "award_emoji", awardEmojiBody},
		{"namespace award emoji", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return award(NamespaceAwardEmoji(ctx, c, NamespaceListInput{namespace, p}))
		}, namespaceBase + "award_emoji", awardEmojiBody},
		{"group award emoji", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return award(GroupAwardEmoji(ctx, c, GroupListInput{group, p}))
		}, groupBase + "award_emoji", awardEmojiBody},
		{"project closing merge requests", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return closing(ProjectClosingMRs(ctx, c, ProjectListInput{project, p}))
		}, projectBase + "closing_merge_requests", closingMRsBody},
		{"namespace closing merge requests", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return closing(NamespaceClosingMRs(ctx, c, NamespaceListInput{namespace, p}))
		}, namespaceBase + "closing_merge_requests", closingMRsBody},
		{"group closing merge requests", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return closing(GroupClosingMRs(ctx, c, GroupListInput{group, p}))
		}, groupBase + "closing_merge_requests", closingMRsBody},
		{"project todos", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return todos(ProjectTodos(ctx, c, ProjectTodoListInput{ProjectWorkItem: project, CursorPage: p}))
		}, projectBase + "current_user_todos", todosBody},
		{"namespace todos", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return todos(NamespaceTodos(ctx, c, NamespaceTodoListInput{NamespaceWorkItem: namespace, CursorPage: p}))
		}, namespaceBase + "current_user_todos", todosBody},
		{"group todos", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return todos(GroupTodos(ctx, c, GroupTodoListInput{GroupWorkItem: group, CursorPage: p}))
		}, groupBase + "current_user_todos", todosBody},
		{"project email participants", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return emails(ProjectEmailParticipants(ctx, c, ProjectEmailParticipantListInput{ProjectWorkItem: project, CursorPage: p}))
		}, projectBase + "email_participants", emailParticipants},
		{"namespace email participants", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return emails(NamespaceEmailParticipants(ctx, c, NamespaceEmailParticipantListInput{NamespaceWorkItem: namespace, CursorPage: p}))
		}, namespaceBase + "email_participants", emailParticipants},
		{"group email participants", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return emails(GroupEmailParticipants(ctx, c, GroupEmailParticipantListInput{GroupWorkItem: group, CursorPage: p}))
		}, groupBase + "email_participants", emailParticipants},
		{"project feature flags", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return flags(ProjectFeatureFlags(ctx, c, ProjectListInput{project, p}))
		}, projectBase + "feature_flags", featureFlagsBody},
		{"namespace feature flags", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return flags(NamespaceFeatureFlags(ctx, c, NamespaceListInput{namespace, p}))
		}, namespaceBase + "feature_flags", featureFlagsBody},
		{"group feature flags", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return flags(GroupFeatureFlags(ctx, c, GroupListInput{group, p}))
		}, groupBase + "feature_flags", featureFlagsBody},
		{"project linked items", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return linked(ProjectLinkedItems(ctx, c, ProjectLinkedItemListInput{ProjectWorkItem: project, CursorPage: p}))
		}, projectBase + "linked_items", linkedItemsBody},
		{"namespace linked items", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return linked(NamespaceLinkedItems(ctx, c, NamespaceLinkedItemListInput{NamespaceWorkItem: namespace, CursorPage: p}))
		}, namespaceBase + "linked_items", linkedItemsBody},
		{"group linked items", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return linked(GroupLinkedItems(ctx, c, GroupLinkedItemListInput{GroupWorkItem: group, CursorPage: p}))
		}, groupBase + "linked_items", linkedItemsBody},
		{"project linked resources", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return resources(ProjectLinkedResources(ctx, c, ProjectListInput{project, p}))
		}, projectBase + "linked_resources", linkedResourceBody},
		{"namespace linked resources", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return resources(NamespaceLinkedResources(ctx, c, NamespaceListInput{namespace, p}))
		}, namespaceBase + "linked_resources", linkedResourceBody},
		{"group linked resources", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return resources(GroupLinkedResources(ctx, c, GroupListInput{group, p}))
		}, groupBase + "linked_resources", linkedResourceBody},
		{"project related branches", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return branches(ProjectRelatedBranches(ctx, c, ProjectListInput{project, p}))
		}, projectBase + "related_branches", relatedBranchBody},
		{"namespace related branches", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return branches(NamespaceRelatedBranches(ctx, c, NamespaceListInput{namespace, p}))
		}, namespaceBase + "related_branches", relatedBranchBody},
		{"group related branches", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return branches(GroupRelatedBranches(ctx, c, GroupListInput{group, p}))
		}, groupBase + "related_branches", relatedBranchBody},
		{"project related merge requests", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return related(ProjectRelatedMRs(ctx, c, ProjectListInput{project, p}))
		}, projectBase + "related_merge_requests", relatedMRsBody},
		{"namespace related merge requests", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return related(NamespaceRelatedMRs(ctx, c, NamespaceListInput{namespace, p}))
		}, namespaceBase + "related_merge_requests", relatedMRsBody},
		{"group related merge requests", func(ctx context.Context, c *gitlab.Client, p workitemrest.CursorPage) (int, toolutil.PaginationOutput, error) {
			return related(GroupRelatedMRs(ctx, c, GroupListInput{group, p}))
		}, groupBase + "related_merge_requests", relatedMRsBody},
	}
}

// TestLists_BareCursor_SendTheRouteAndTheCursor holds every list to its route
// and method, to the bare cursor and page size it was given, sent as
// GitLab's cursor and per_page, and to the one row the mock answers with.
func TestLists_BareCursor_SendTheRouteAndTheCursor(t *testing.T) {
	for _, tc := range listCases() {
		t.Run(tc.name, func(t *testing.T) {
			var method, path atomic.Value
			var query atomic.Pointer[url.Values]
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				method.Store(r.Method)
				path.Store(r.URL.EscapedPath())
				q := r.URL.Query()
				query.Store(&q)
				testutil.RespondJSON(w, http.StatusOK, tc.body)
			}))
			n, page, err := tc.call(t.Context(), client, workitemrest.CursorPage{PerPage: 5, PageToken: cursor})
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if method.Load() != http.MethodGet || path.Load() != tc.path {
				t.Errorf("request = %v %v, want GET %s", method.Load(), path.Load(), tc.path)
			}
			want := url.Values{"cursor": {cursor}, "per_page": {"5"}}
			if got := *query.Load(); !maps.EqualFunc(got, want, slices.Equal) {
				t.Errorf("query = %v, want %v", got, want)
			}
			if n != 1 || page.HasMore {
				t.Errorf("page = %d rows, pagination %+v; want one row and no successor", n, page)
			}
		})
	}
}

// TestLists_NextLink_IsFollowedWhole reads every list past its first page:
// the first page publishes GitLab's next link as next_page_token, and the
// second request carries exactly that link's query, its cursor included.
func TestLists_NextLink_IsFollowedWhole(t *testing.T) {
	for _, tc := range listCases() {
		t.Run(tc.name, func(t *testing.T) {
			// The listing compares the path as the mock reads it, unescaped.
			unescaped, err := url.PathUnescape(tc.path)
			if err != nil {
				t.Fatalf("unescape %s: %v", tc.path, err)
			}
			listing := &testutil.KeysetListing{Path: unescaped, Param: "cursor", Value: cursor, First: tc.body, Second: `[]`}
			client := testutil.NewTestClient(t, listing)
			_, first, err := tc.call(t.Context(), client, workitemrest.CursorPage{PerPage: 1})
			if err != nil {
				t.Fatalf("first page: %v", err)
			}
			if !first.HasMore || first.NextPageToken != listing.NextLink() {
				t.Fatalf("first page pagination = %+v, want the next link %s", first, listing.NextLink())
			}
			n, second, err := tc.call(t.Context(), client, workitemrest.CursorPage{PageToken: first.NextPageToken})
			if err != nil {
				t.Fatalf("second page: %v", err)
			}
			if n != 0 || second.HasMore || second.NextPageToken != "" {
				t.Errorf("second page = %d rows, pagination %+v; want none and no successor", n, second)
			}
			queries := listing.Queries()
			want := url.Values{"per_page": {"1"}, "cursor": {cursor}}
			if len(queries) != 2 || !maps.EqualFunc(queries[1], want, slices.Equal) {
				t.Errorf("queries = %v, want the second to be exactly %v", queries, want)
			}
		})
	}
}

// TestLists_TokenThatIsNoLink_IsSentAsTheCursor holds every list handed a
// page_token that holds a '?' but does not parse as a link with a query to
// the cursor it is: sent as one, so GitLab refuses it, rather than dropped,
// which would bring back the first page as if it were the page asked for.
func TestLists_TokenThatIsNoLink_IsSentAsTheCursor(t *testing.T) {
	for _, token := range []string{"abc?", "%zz?cursor=x"} {
		for _, tc := range listCases() {
			t.Run(tc.name+" "+token, func(t *testing.T) {
				var query atomic.Pointer[url.Values]
				client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					q := r.URL.Query()
					query.Store(&q)
					testutil.RespondJSON(w, http.StatusOK, `[]`)
				}))
				if _, _, err := tc.call(t.Context(), client, workitemrest.CursorPage{PageToken: token}); err != nil {
					t.Fatalf("error: %v", err)
				}
				want := url.Values{"cursor": {token}}
				if got := query.Load(); got == nil || !maps.EqualFunc(*got, want, slices.Equal) {
					t.Errorf("query = %v, want exactly %v", got, want)
				}
			})
		}
	}
}

// TestLists_PerPageOutOfRange_IsRefusedBeforeAnyRequest holds every list to
// refusing, with nothing sent, a per_page GitLab would answer with 400.
func TestLists_PerPageOutOfRange_IsRefusedBeforeAnyRequest(t *testing.T) {
	for _, perPage := range []int{-1, 101, 500} {
		for _, tc := range listCases() {
			t.Run(fmt.Sprintf("%s %d", tc.name, perPage), func(t *testing.T) {
				client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
				_, _, err := tc.call(t.Context(), client, workitemrest.CursorPage{PerPage: perPage})
				want := fmt.Sprintf("per_page must be between 1 and 100, got %d", perPage)
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want %q", err, want)
				}
			})
		}
	}
}

// TestLists_Filters_AreSentAsGitLabNamesThem holds the three lists that take
// filters, in each of the three scopes, to the names GitLab reads them by, a
// list of fields or features comma-separated.
func TestLists_Filters_AreSentAsGitLabNamesThem(t *testing.T) {
	linked := LinkedItemFilter{State: "opened", LinkType: "blocks", Fields: []string{"state", "web_url"}, Features: []string{"labels", "assignees"}}
	linkedQuery := url.Values{"state": {"opened"}, "link_type": {"blocks"}, "fields": {"state,web_url"}, "features": {"labels,assignees"}}
	participants := EmailParticipantFields{Fields: []string{"id", "email", "created_at"}}
	participantsQuery := url.Values{"fields": {"id,email,created_at"}}
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
		want url.Values
	}{
		{name: "project todos", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ProjectTodos(ctx, c, ProjectTodoListInput{ProjectWorkItem: project, State: "done"})
			return err
		}, want: url.Values{"state": {"done"}}},
		{name: "namespace todos", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := NamespaceTodos(ctx, c, NamespaceTodoListInput{NamespaceWorkItem: namespace, State: "pending"})
			return err
		}, want: url.Values{"state": {"pending"}}},
		{name: "group todos", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GroupTodos(ctx, c, GroupTodoListInput{GroupWorkItem: group, State: "done"})
			return err
		}, want: url.Values{"state": {"done"}}},
		{name: "project email participants", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ProjectEmailParticipants(ctx, c, ProjectEmailParticipantListInput{ProjectWorkItem: project, EmailParticipantFields: participants})
			return err
		}, want: participantsQuery},
		{name: "namespace email participants", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := NamespaceEmailParticipants(ctx, c, NamespaceEmailParticipantListInput{NamespaceWorkItem: namespace, EmailParticipantFields: participants})
			return err
		}, want: participantsQuery},
		{name: "group email participants", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GroupEmailParticipants(ctx, c, GroupEmailParticipantListInput{GroupWorkItem: group, EmailParticipantFields: participants})
			return err
		}, want: participantsQuery},
		{name: "project linked items", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ProjectLinkedItems(ctx, c, ProjectLinkedItemListInput{ProjectWorkItem: project, LinkedItemFilter: linked})
			return err
		}, want: linkedQuery},
		{name: "namespace linked items", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := NamespaceLinkedItems(ctx, c, NamespaceLinkedItemListInput{NamespaceWorkItem: namespace, LinkedItemFilter: linked})
			return err
		}, want: linkedQuery},
		{name: "group linked items", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GroupLinkedItems(ctx, c, GroupLinkedItemListInput{GroupWorkItem: group, LinkedItemFilter: linked})
			return err
		}, want: linkedQuery},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var query atomic.Pointer[url.Values]
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				query.Store(&q)
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))
			if err := tt.call(t.Context(), client); err != nil {
				t.Fatalf("error: %v", err)
			}
			if got := *query.Load(); !maps.EqualFunc(got, tt.want, slices.Equal) {
				t.Errorf("query = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestLists_Rows_PublishEveryKeyOfTheEntity holds one row of each kind to
// the keys GitLab sent for it.
func TestLists_Rows_PublishEveryKeyOfTheEntity(t *testing.T) {
	tests := []struct {
		name string
		body string
		// published reads the one row the page carries and reports whether
		// it holds every key the body sent, with the row to print.
		published func(context.Context, *gitlab.Client) (any, bool, error)
	}{
		{name: "award emoji", body: awardEmojiBody, published: awardRowComplete},
		{name: "closing merge requests", body: closingMRsBody, published: closingRowComplete},
		{name: "todos", body: todosBody, published: todoRowComplete},
		{name: "feature flags", body: featureFlagsBody, published: featureFlagRowComplete},
		{name: "linked items", body: linkedItemsBody, published: linkedItemRowComplete},
		{name: "related branches", body: relatedBranchBody, published: branchRowComplete},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tt.body)
			}))
			row, complete, err := tt.published(t.Context(), client)
			if err != nil || !complete {
				t.Errorf("row = %+v, err = %v; want one row with every key of the entity", row, err)
			}
		})
	}
}

// awardRowComplete reads a page of a project work item's emoji reactions.
func awardRowComplete(ctx context.Context, c *gitlab.Client) (any, bool, error) {
	out, err := ProjectAwardEmoji(ctx, c, ProjectListInput{ProjectWorkItem: project})
	if err != nil || len(out.AwardEmoji) != 1 {
		return out, false, err
	}
	a := out.AwardEmoji[0]
	return a, a.ID == 7 && a.Name == "thumbsup" && a.User != nil && a.User.Username == "root" && a.AwardableID == 42 && a.AwardableType == "Issue", nil
}

// closingRowComplete reads a page of the merge requests closing a project
// work item.
func closingRowComplete(ctx context.Context, c *gitlab.Client) (any, bool, error) {
	out, err := ProjectClosingMRs(ctx, c, ProjectListInput{ProjectWorkItem: project})
	if err != nil || len(out.ClosingMergeRequests) != 1 {
		return out, false, err
	}
	cl := out.ClosingMergeRequests[0]
	return cl, cl.ID == 9 && cl.FromMRDescription && cl.MergeRequest != nil && cl.MergeRequest.IID == 3 && cl.MergeRequest.ProjectID == 5, nil
}

// todoRowComplete reads a page of the caller's to-do items on a project
// work item.
func todoRowComplete(ctx context.Context, c *gitlab.Client) (any, bool, error) {
	out, err := ProjectTodos(ctx, c, ProjectTodoListInput{ProjectWorkItem: project})
	if err != nil || len(out.Todos) != 1 {
		return out, false, err
	}
	td := out.Todos[0]
	return td, td.ID == 11 && td.ActionName == "marked" && td.State == "pending" && td.Project != nil && td.Project.PathWithNamespace == "g/p", nil
}

// featureFlagRowComplete reads a page of the feature flags linked to a
// project work item.
func featureFlagRowComplete(ctx context.Context, c *gitlab.Client) (any, bool, error) {
	out, err := ProjectFeatureFlags(ctx, c, ProjectListInput{ProjectWorkItem: project})
	if err != nil || len(out.FeatureFlags) != 1 {
		return out, false, err
	}
	f := out.FeatureFlags[0]
	return f, f.ID == 17 && f.Name == "new_ui" && f.Active && f.Reference == "[feature_flag:1]", nil
}

// linkedItemRowComplete reads a page of the items linked to a project work
// item.
func linkedItemRowComplete(ctx context.Context, c *gitlab.Client) (any, bool, error) {
	out, err := ProjectLinkedItems(ctx, c, ProjectLinkedItemListInput{ProjectWorkItem: project})
	if err != nil || len(out.LinkedItems) != 1 {
		return out, false, err
	}
	l := out.LinkedItems[0]
	return l, l.ID == 19 && l.IID == 4 && l.LinkID == 23 && l.LinkType == "blocks" && l.Features["labels"] != nil, nil
}

// branchRowComplete reads a page of the branches named after a project work
// item.
func branchRowComplete(ctx context.Context, c *gitlab.Client) (any, bool, error) {
	out, err := ProjectRelatedBranches(ctx, c, ProjectListInput{ProjectWorkItem: project})
	if err != nil || len(out.Branches) != 1 {
		return out, false, err
	}
	b := out.Branches[0]
	return b, b.Name == "2-fix-the-bug" && b.PipelineStatus != nil && b.PipelineStatus.Group == "success", nil
}

// TestLinkedItems_CreateNoteEmail_IsNotPublished holds a linked item whose
// answer carries create_note_email, which GitLab sends when fields names it,
// to an output that does not repeat it: the address is minted for the token's
// own user and lets whoever holds it comment as that user.
func TestLinkedItems_CreateNoteEmail_IsNotPublished(t *testing.T) {
	const address = "incoming+g-p-5-reply-token-issue-4@gitlab.example.com"
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":19,"iid":4,"title":"Blocked","create_note_email":"`+address+`","link_id":23,"link_type":"blocks"}]`)
	}))
	out, err := ProjectLinkedItems(t.Context(), client, ProjectLinkedItemListInput{
		ProjectWorkItem: project, Fields: []string{"create_note_email"},
	})
	if err != nil || len(out.LinkedItems) != 1 {
		t.Fatalf("out = %+v, err = %v; want one linked item", out, err)
	}
	published, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(published), "create_note_email") || strings.Contains(string(published), address) {
		t.Errorf("output = %s, want no create_note_email", published)
	}
}

// TestLists_EmptyPage_PublishesAnEmptyList holds a page with no rows to an
// empty, non-nil list, which the output schema reads as an array.
func TestLists_EmptyPage_PublishesAnEmptyList(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	out, err := GroupLinkedResources(t.Context(), client, GroupListInput{GroupWorkItem: group})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if out.LinkedResources == nil || len(out.LinkedResources) != 0 {
		t.Errorf("linked resources = %#v, want an empty, non-nil list", out.LinkedResources)
	}
}

// TestLists_MissingScope_IsRefusedBeforeAnyRequest holds each scope's check
// to the parameter it names, with nothing sent.
func TestLists_MissingScope_IsRefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name  string
		call  func(context.Context, *gitlab.Client) error
		field string
	}{
		{name: "no project", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ProjectAwardEmoji(ctx, c, ProjectListInput{WorkItemIID: 2})
			return err
		}, field: workitemrest.ParamProjectID},
		{name: "no project work item", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ProjectTodos(ctx, c, ProjectTodoListInput{ProjectID: "5"})
			return err
		}, field: workitemrest.ParamWorkItemIID},
		{name: "no namespace", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := NamespaceLinkedItems(ctx, c, NamespaceLinkedItemListInput{NamespaceID: " ", WorkItemIID: 2})
			return err
		}, field: workitemrest.ParamNamespaceID},
		{name: "no namespace work item", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := NamespaceEmailParticipants(ctx, c, NamespaceEmailParticipantListInput{NamespaceID: "g"})
			return err
		}, field: workitemrest.ParamWorkItemIID},
		{name: "no group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GroupRelatedMRs(ctx, c, GroupListInput{WorkItemIID: 3})
			return err
		}, field: workitemrest.ParamGroupID},
		{name: "no group work item", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GroupFeatureFlags(ctx, c, GroupListInput{GroupID: "7", WorkItemIID: -1})
			return err
		}, field: workitemrest.ParamWorkItemIID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			err := tt.call(t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), tt.field) {
				t.Errorf("error = %v, want a refusal naming %s", err, tt.field)
			}
		})
	}
}

// TestLists_Refusals_CarryTheWayOut holds the hint each status GitLab refuses
// a list with carries: the flag on a 404, the cursor and filter rules on a
// 400, and none on a 403.
func TestLists_Refusals_CarryTheWayOut(t *testing.T) {
	tests := []struct {
		name   string
		status int
		hint   string
	}{
		{name: "not found or flag off", status: http.StatusNotFound, hint: "work_item_rest_api"},
		{name: "unreadable cursor", status: http.StatusBadRequest, hint: "page_token"},
		{name: "forbidden", status: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			_, err := ProjectLinkedItems(t.Context(), client, ProjectLinkedItemListInput{ProjectWorkItem: project})
			if err == nil || !strings.Contains(err.Error(), opLinkedItems) {
				t.Fatalf("error = %v, want a refusal under %s", err, opLinkedItems)
			}
			if tt.hint != "" && !strings.Contains(err.Error(), tt.hint) {
				t.Errorf("error = %v, want the hint naming %s", err, tt.hint)
			}
			if tt.hint == "" && (strings.Contains(err.Error(), "work_item_rest_api") || strings.Contains(err.Error(), "page_token")) {
				t.Errorf("error = %v, want no hint of another status", err)
			}
		})
	}
}

// TestEmailParticipants_NotFound_NamesTheTypesThatHaveThem holds the 404 of
// an email participant list to the hint naming the work item types that have
// email participants, which GitLab refuses an epic for, beside the flag, and
// every other list's 404 to the flag alone.
func TestEmailParticipants_NotFound_NamesTheTypesThatHaveThem(t *testing.T) {
	const typeCause = "only issues, incidents, tasks and tickets have email participants"
	tests := []struct {
		name     string
		call     func(context.Context, *gitlab.Client) error
		wantType bool
	}{
		{name: "group email participants", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GroupEmailParticipants(ctx, c, GroupEmailParticipantListInput{GroupID: "g", WorkItemIID: 1})
			return err
		}, wantType: true},
		{name: "project email participants", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ProjectEmailParticipants(ctx, c, ProjectEmailParticipantListInput{ProjectWorkItem: project})
			return err
		}, wantType: true},
		{name: "project linked resources", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ProjectLinkedResources(ctx, c, ProjectListInput{ProjectWorkItem: project})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Email participants are not available for this work item type"}`)
			}))
			err := tt.call(t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), "work_item_rest_api") {
				t.Fatalf("error = %v, want the 404 with the flag hint", err)
			}
			if got := strings.Contains(err.Error(), typeCause); got != tt.wantType {
				t.Errorf("error = %v, naming the types with email participants = %t, want %t", err, got, tt.wantType)
			}
		})
	}
}

// TestLists_Context_IsCarriedByTheRequest proves every list sends its
// request with the caller's context: the context ends when the request
// reaches the mock, and the handler returns the cancellation.
func TestLists_Context_IsCarriedByTheRequest(t *testing.T) {
	for _, tc := range listCases() {
		t.Run(tc.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			})
			if _, _, err := tc.call(ctx, client, workitemrest.CursorPage{}); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestLists_EndedContext_SendsNothing holds every list whose context has
// ended to the cancellation, before any request.
func TestLists_EndedContext_SendsNothing(t *testing.T) {
	for _, tc := range listCases() {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if _, _, err := tc.call(testutil.CancelledCtx(t), client, workitemrest.CursorPage{}); !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestLists_CredentialInPageToken_IsRefusedBeforeAnyRequest holds a
// page_token that is a link carrying a credential to a refusal, so a token
// smuggled into the continuation never authenticates a request.
func TestLists_CredentialInPageToken_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ProjectRelatedMRs(t.Context(), client, ProjectListInput{
		ProjectWorkItem: project, PageToken: "https://gitlab.example.com/api/v4/x?cursor=y&private_token=secret",
	})
	if err == nil || !strings.Contains(err.Error(), "private_token") || !strings.Contains(err.Error(), opRelatedMRs) {
		t.Errorf("error = %v, want the refusal of the credential under %s", err, opRelatedMRs)
	}
}

// TestProjectRelatedMRs_ClosedMergeRequest_PublishesWhoClosedItAndWhen holds
// a closed merge request to the closing details API::Entities::MergeRequestBasic
// sends, and to its imported flag and short reference, so a caller needs no
// second request for them.
func TestProjectRelatedMRs_ClosedMergeRequest_PublishesWhoClosedItAndWhen(t *testing.T) {
	const closed = `[{"id":32,"iid":4,"project_id":5,"title":"Drop it","state":"closed","imported":true,"reference":"!4",` +
		`"closed_by":{"id":2,"username":"maintainer"},"closed_at":"2026-12-02T09:00:00.000Z",` +
		`"author":{"id":1,"username":"root"},"web_url":"https://gitlab.example.com/g/p/-/merge_requests/4"}]`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, closed)
	}))
	out, err := ProjectRelatedMRs(t.Context(), client, ProjectListInput{ProjectWorkItem: project})
	if err != nil || len(out.MergeRequests) != 1 {
		t.Fatalf("ProjectRelatedMRs() = %+v, %v, want the closed merge request", out, err)
	}
	mr := out.MergeRequests[0]
	if mr.ClosedBy == nil || mr.ClosedBy.Username != "maintainer" || mr.ClosedAt != "2026-12-02T09:00:00.000Z" || !mr.Imported || mr.Reference != "!4" {
		t.Errorf("merge request = %+v, want who closed it, when, the imported flag and the reference", mr)
	}
}
