// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// related_epics_test.go covers an epic's related epics and a group's related
// epic links: the routes they send, the body and query they carry, the
// fields they decode, the refusals before any request, the hints GitLab's
// refusals carry, the caller's context and the Markdown they render.
package epics

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// relatedEpicJSON is one RelatedEpic entity, an epic whose id (4) differs
// from its iid (2).
const relatedEpicJSON = `{"id":4,"iid":2,"group_id":8,"title":"Target","state":"opened","web_url":"https://gitlab.example.com/groups/g/-/epics/2",` +
	`"author":{"username":"alice"},"related_epic_link_id":11,"link_type":"blocks","link_created_at":"2026-01-02T03:04:05Z","link_updated_at":"2026-01-03T03:04:05Z"}`

// relatedEpicLinkJSON is one RelatedEpicLink entity with both ends.
const relatedEpicLinkJSON = `{"id":11,"link_type":"relates_to","created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-02T03:04:05Z",` +
	`"source_epic":{"id":3,"iid":1,"title":"Source | pipe","state":"opened","web_url":"https://gitlab.example.com/groups/g/-/epics/1"},` +
	`"target_epic":{"id":4,"iid":2,"title":"Target","state":"closed","web_url":"https://gitlab.example.com/groups/g/-/epics/2"}}`

// TestListRelated_Success_PublishesEachEpicWithItsLink holds the listing to
// its route and to the link fields beside each epic.
func TestListRelated_Success_PublishesEachEpicWithItsLink(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/my%2Fgroup/epics/1/related_epics", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+relatedEpicJSON+`,null]`)
	})
	client := testutil.NewTestClient(t, mux)
	out, err := ListRelated(t.Context(), client, RelatedListInput{FullPath: "my/group", IID: 1})
	if err != nil {
		t.Fatalf("ListRelated() error: %v", err)
	}
	if len(out.Epics) != 1 || out.EpicIID != 1 {
		t.Fatalf("ListRelated() = %+v, want one related epic of &1", out)
	}
	got := out.Epics[0]
	if got.ID != 4 || got.IID != 2 || got.RelatedEpicLinkID != 11 || got.LinkType != "blocks" ||
		got.LinkCreatedAt != "2026-01-02T03:04:05Z" || got.Author == nil || got.Author.Username != "alice" {
		t.Errorf("related epic = %+v, want epic 4 (&2) blocked through link 11", got)
	}
	md := FormatRelatedListMarkdown(out)
	if !strings.Contains(md, "&2") || !strings.Contains(md, "| 11 |") || !strings.Contains(md, "group.epic_related_delete") {
		t.Errorf("Markdown = %s, want the epic, its link ID and the delete hint", md)
	}
	empty := FormatRelatedListMarkdown(RelatedListOutput{EpicIID: 1})
	if !strings.Contains(empty, "group.epic_related_create") {
		t.Errorf("empty Markdown = %s, want the create hint", empty)
	}
}

// TestCreateRelated_Success_SendsTheTargetAndLinkType holds the create to its
// route and body and to the link it decodes.
func TestCreateRelated_Success_SendsTheTargetAndLinkType(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.EscapedPath() != "/api/v4/groups/g/epics/1/related_epics" {
			t.Errorf("request = %s %s", r.Method, r.URL.EscapedPath())
		}
		body, _ := io.ReadAll(r.Body)
		if sent := string(body); !strings.Contains(sent, `"target_group_id":"other/group"`) ||
			!strings.Contains(sent, `"target_epic_iid":2`) || !strings.Contains(sent, `"link_type":"blocks"`) {
			t.Errorf("body = %s, want the target group, the target epic and the link type", sent)
		}
		testutil.RespondJSON(w, http.StatusCreated, relatedEpicLinkJSON)
	}))
	out, err := CreateRelated(t.Context(), client, RelatedCreateInput{FullPath: "g", IID: 1, TargetGroupID: "other/group", TargetEpicIID: 2, LinkType: "blocks"})
	if err != nil {
		t.Fatalf("CreateRelated() error: %v", err)
	}
	if out.ID != 11 || out.SourceEpic == nil || out.SourceEpic.IID != 1 || out.TargetEpic == nil || out.TargetEpic.IID != 2 || out.CreatedAt == "" {
		t.Fatalf("CreateRelated() = %+v, want link 11 from &1 to &2", out)
	}
	md := FormatRelatedLinkMarkdown(out)
	if !strings.Contains(md, "Related Epic Link 11") || !strings.Contains(md, "Source epic") || !strings.Contains(md, "Source &#124; pipe") {
		t.Errorf("Markdown = %s, want the link with both ends, the title escaped", md)
	}
}

// TestFormatRelatedLinkMarkdown_AnEndGitLabDidNotSend_IsLeftOut holds the card
// of a link to the ends it has.
func TestFormatRelatedLinkMarkdown_AnEndGitLabDidNotSend_IsLeftOut(t *testing.T) {
	source := &LinksItem{IID: 1, Title: "From"}
	target := &LinksItem{IID: 2, Title: "To"}
	for _, tt := range []struct {
		name       string
		link       RelatedEpicLinkOutput
		wantSource bool
		wantTarget bool
	}{
		{name: "both", link: RelatedEpicLinkOutput{ID: 11, SourceEpic: source, TargetEpic: target}, wantSource: true, wantTarget: true},
		{name: "source alone", link: RelatedEpicLinkOutput{ID: 11, SourceEpic: source}, wantSource: true},
		{name: "target alone", link: RelatedEpicLinkOutput{ID: 11, TargetEpic: target}, wantTarget: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			md := FormatRelatedLinkMarkdown(tt.link)
			if !strings.Contains(md, "Related Epic Link 11") {
				t.Errorf("Markdown = %s, want the link's card", md)
			}
			if got := strings.Contains(md, "Source epic"); got != tt.wantSource {
				t.Errorf("Markdown = %s, has a source epic row = %t, want %t", md, got, tt.wantSource)
			}
			if got := strings.Contains(md, "Target epic"); got != tt.wantTarget {
				t.Errorf("Markdown = %s, has a target epic row = %t, want %t", md, got, tt.wantTarget)
			}
		})
	}
}

// TestDeleteRelated_Success_AnswersTheRemovedLink holds the delete to its
// route and to the link GitLab answers.
func TestDeleteRelated_Success_AnswersTheRemovedLink(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v4/groups/g/epics/1/related_epics/11", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, relatedEpicLinkJSON)
	})
	client := testutil.NewTestClient(t, mux)
	out, err := DeleteRelated(t.Context(), client, RelatedDeleteInput{FullPath: "g", IID: 1, RelatedEpicLinkID: 11})
	if err != nil || out.ID != 11 {
		t.Fatalf("DeleteRelated() = %+v, %v; want link 11", out, err)
	}
}

// TestListRelatedLinks_Success_SendsTheTimeBoundsAndPage holds the group
// listing to its query, each of the four time bounds and the page and page
// size its input offers, and to the page it decodes.
func TestListRelatedLinks_Success_SendsTheTimeBoundsAndPage(t *testing.T) {
	var query url.Values
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/api/v4/groups/g/related_epic_links" {
			t.Errorf("path = %s", r.URL.EscapedPath())
		}
		query = r.URL.Query()
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+relatedEpicLinkJSON+`,null]`, testutil.PaginationHeaders{Page: "2", PerPage: "20", Total: "21", TotalPages: "2"})
	}))
	in := RelatedLinkListInput{
		FullPath: "g", CreatedAfter: "2026-01-01", CreatedBefore: "2026-03-01", UpdatedAfter: "2026-01-15T00:00:00Z", UpdatedBefore: "2026-02-01T00:00:00Z",
		Page: 2, PerPage: 20,
	}
	out, err := ListRelatedLinks(t.Context(), client, in)
	if err != nil {
		t.Fatalf("ListRelatedLinks() error: %v", err)
	}
	for key, prefix := range map[string]string{
		"created_after": "2026-01-01", "created_before": "2026-03-01", "updated_after": "2026-01-15", "updated_before": "2026-02-01",
		"page": "2", "per_page": "20",
	} {
		t.Run(key, func(t *testing.T) {
			if !strings.HasPrefix(query.Get(key), prefix) {
				t.Errorf("query %s = %q, want %s", key, query.Get(key), prefix)
			}
		})
	}
	if len(out.Links) != 1 || out.Pagination.TotalItems != 21 {
		t.Fatalf("ListRelatedLinks() = %+v, want one link on a page of 21", out)
	}
	md := FormatRelatedLinkListMarkdown(out)
	if !strings.Contains(md, "Related Epic Links") || !strings.Contains(md, "&1") || !strings.Contains(md, "&2") {
		t.Errorf("Markdown = %s, want both ends of the link", md)
	}
	if !strings.Contains(FormatRelatedLinkListMarkdown(RelatedLinkListOutput{}), "No related epic links") {
		t.Errorf("empty Markdown does not say there are none")
	}
	if relatedEndCell(nil) != "" {
		t.Errorf("relatedEndCell(nil) wrote something")
	}
}

// TestRelatedEpics_Refusals holds each action to refusing an incomplete or
// unreadable input before any request.
func TestRelatedEpics_Refusals(t *testing.T) {
	tests := []struct {
		name string
		want string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{name: "list without group", want: "full_path", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListRelated(ctx, c, RelatedListInput{IID: 1})
			return err
		}},
		{name: "list without epic", want: "epic_iid", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListRelated(ctx, c, RelatedListInput{FullPath: "g"})
			return err
		}},
		{name: "create without target group", want: "target_group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateRelated(ctx, c, RelatedCreateInput{FullPath: "g", IID: 1, TargetEpicIID: 2})
			return err
		}},
		{name: "create without target epic", want: "target_epic_iid", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateRelated(ctx, c, RelatedCreateInput{FullPath: "g", IID: 1, TargetGroupID: "g"})
			return err
		}},
		{name: "create without epic", want: "epic_iid", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateRelated(ctx, c, RelatedCreateInput{FullPath: "g"})
			return err
		}},
		{name: "delete without link", want: "related_epic_link_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeleteRelated(ctx, c, RelatedDeleteInput{FullPath: "g", IID: 1})
			return err
		}},
		{name: "delete without group", want: "full_path", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeleteRelated(ctx, c, RelatedDeleteInput{IID: 1, RelatedEpicLinkID: 11})
			return err
		}},
		{name: "link list without group", want: "full_path", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListRelatedLinks(ctx, c, RelatedLinkListInput{})
			return err
		}},
		{name: "link list with an unreadable time", want: "created_before", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListRelatedLinks(ctx, c, RelatedLinkListInput{FullPath: "g", CreatedBefore: "yesterday"})
			return err
		}},
		{name: "todo without epic", want: "epic_iid", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateTodo(ctx, c, TodoInput{FullPath: "g"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if err := tt.call(t.Context(), client); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestRelatedEpics_GitLabRefusals holds each refusal GitLab answers to the
// hint that names its usual cause, and an answer that refuses nothing to no
// hint at all.
func TestRelatedEpics_GitLabRefusals(t *testing.T) {
	create := func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := CreateRelated(ctx, c, RelatedCreateInput{FullPath: "g", IID: 1, TargetGroupID: "g", TargetEpicIID: 2})
		return err
	}
	remove := func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := DeleteRelated(ctx, c, RelatedDeleteInput{FullPath: "g", IID: 1, RelatedEpicLinkID: 11})
		return err
	}
	tests := []struct {
		name    string
		status  int
		want    string
		notText string
		call    func(context.Context, *gitlabclient.Client) error
	}{
		{name: "list of a missing epic", status: http.StatusNotFound, want: "group.epic_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListRelated(ctx, c, RelatedListInput{FullPath: "g", IID: 1})
			return err
		}},
		{name: "create of a link that exists", status: http.StatusConflict, want: "already exists", call: create},
		{name: "create to a missing epic", status: http.StatusNotFound, want: relatedEpicCreateHint, call: create},
		{name: "create without the role", status: http.StatusForbidden, want: relatedEpicCreateHint, call: create},
		{name: "create of a link to itself", status: http.StatusUnprocessableEntity, want: relatedEpicCreateHint, call: create},
		{name: "create refused otherwise", status: http.StatusInternalServerError, want: "epic_related_create", notText: relatedEpicCreateHint, call: create},
		{name: "delete of a missing link", status: http.StatusNotFound, want: relatedEpicDeleteHint, call: remove},
		{name: "delete without the role", status: http.StatusForbidden, want: relatedEpicDeleteHint, call: remove},
		{name: "delete refused otherwise", status: http.StatusInternalServerError, want: "epic_related_delete", notText: relatedEpicDeleteHint, call: remove},
		{name: "link list of a missing group", status: http.StatusNotFound, want: "group.get", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListRelatedLinks(ctx, c, RelatedLinkListInput{FullPath: "g"})
			return err
		}},
		{name: "todo on a missing epic", status: http.StatusNotFound, want: "group.epic_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateTodo(ctx, c, TodoInput{FullPath: "g", IID: 1})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			err := tt.call(t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
			if tt.notText != "" && strings.Contains(err.Error(), tt.notText) {
				t.Errorf("error = %v, want none saying %q", err, tt.notText)
			}
		})
	}
}

// relatedEpicCalls is one valid call of each REST action of this file and of
// the to-do.
func relatedEpicCalls() map[string]func(context.Context, *gitlabclient.Client) error {
	return map[string]func(context.Context, *gitlabclient.Client) error{
		"list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListRelated(ctx, c, RelatedListInput{FullPath: "g", IID: 1})
			return err
		},
		"create": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateRelated(ctx, c, RelatedCreateInput{FullPath: "g", IID: 1, TargetGroupID: "g", TargetEpicIID: 2})
			return err
		},
		"delete": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := DeleteRelated(ctx, c, RelatedDeleteInput{FullPath: "g", IID: 1, RelatedEpicLinkID: 11})
			return err
		},
		"link list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListRelatedLinks(ctx, c, RelatedLinkListInput{FullPath: "g"})
			return err
		},
		"todo": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateTodo(ctx, c, TodoInput{FullPath: "g", IID: 1})
			return err
		},
	}
}

// TestRelatedEpics_RequestNotBuilt_ReturnsTheError verifies each action
// returns the error client-go reports when it cannot build the request, and
// sends nothing. A default request option of the client is what fails here:
// the paths are joined from escaped segments and always parse.
func TestRelatedEpics_RequestNotBuilt_ReturnsTheError(t *testing.T) {
	errRefused := errors.New("request option refused")
	refuse := func(*retryablehttp.Request) error { return errRefused }
	for name, call := range relatedEpicCalls() {
		t.Run(name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if err := gl.WithRequestOptions(refuse)(client.GL()); err != nil {
				t.Fatalf("installing the refusing request option: %v", err)
			}
			if err := call(t.Context(), client); !errors.Is(err, errRefused) {
				t.Errorf("error = %v, want it to wrap %v", err, errRefused)
			}
		})
	}
}

// TestRelatedEpicLinkItem_MissingEnd_LeavesItOut verifies a link GitLab
// answers without one of its epics keeps the other and carries nil for it.
func TestRelatedEpicLinkItem_MissingEnd_LeavesItOut(t *testing.T) {
	item := relatedEpicLinkItem(&relatedEpicLinkAPI{ID: 11, SourceEpic: &epicAPI{IID: 1}})
	if item.TargetEpic != nil || item.SourceEpic == nil || item.SourceEpic.IID != 1 {
		t.Errorf("item = %+v, want the source epic alone", item)
	}
}

// TestRelatedEpics_CarriesTheCallersContext holds every REST action of this
// file and of the to-do to sending its request with the caller's context.
func TestRelatedEpics_CarriesTheCallersContext(t *testing.T) {
	for name, call := range relatedEpicCalls() {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
		t.Run(name+" after the context ended", func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if err := call(testutil.CancelledCtx(t), client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}
