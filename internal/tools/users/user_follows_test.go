// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// user_follows_test.go covers following and unfollowing a user and the two
// follow lists: the routes, the 304 GitLab answers when nothing changes, the
// page a list sends and reads back, the refusals, the context each request
// carries, and the Markdown of both outputs.
package users

import (
	"context"
	"net/http"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestFollow_Changed_ReadsTheUserFollowed holds the follow to its route and
// to the UserBasic GitLab answers.
func TestFollow_Changed_ReadsTheUserFollowed(t *testing.T) {
	out, err := Follow(t.Context(), newAccountClient(t), FollowInput{UserID: 7})
	if err != nil {
		t.Fatalf("Follow() error: %v", err)
	}
	if !out.Following || !out.Changed || out.User.ID != 7 || out.User.Username != "alice" {
		t.Errorf("output = %+v, want alice followed", out)
	}
}

// TestFollow_NotModified_SaysNothingChanged verifies the 304 GitLab answers
// to a follow of a user already followed, and to an unfollow of one not
// followed, reads as no change rather than an error.
func TestFollow_NotModified_SaysNothingChanged(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotModified)
	}))
	for name, call := range map[string]func() (FollowOutput, error){
		"follow":   func() (FollowOutput, error) { return Follow(t.Context(), client, FollowInput{UserID: 7}) },
		"unfollow": func() (FollowOutput, error) { return Unfollow(t.Context(), client, FollowInput{UserID: 7}) },
	} {
		t.Run(name, func(t *testing.T) {
			out, err := call()
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if out.Changed || out.User.ID != 7 {
				t.Errorf("output = %+v, want no change for user 7", out)
			}
		})
	}
}

// TestUnfollow_Changed_ReadsTheUser holds the unfollow to its route.
func TestUnfollow_Changed_ReadsTheUser(t *testing.T) {
	out, err := Unfollow(t.Context(), newAccountClient(t), FollowInput{UserID: 7})
	if err != nil {
		t.Fatalf("Unfollow() error: %v", err)
	}
	if out.Following || !out.Changed || out.User.ID != 7 {
		t.Errorf("output = %+v, want alice unfollowed", out)
	}
}

// TestFollowLists_SendThePageAndReadItBack holds both lists to their routes,
// the page they send and the pagination GitLab answers.
func TestFollowLists_SendThePageAndReadItBack(t *testing.T) {
	for _, relation := range []string{relationFollowers, relationFollowing} {
		t.Run(relation, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v4/users/7/"+relation, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("page") != "2" || r.URL.Query().Get("per_page") != "1" {
					t.Errorf("query = %q, want page 2 of one", r.URL.RawQuery)
				}
				testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+accountUserBasicJSON+`]`,
					testutil.PaginationHeaders{Page: "2", PerPage: "1", Total: "3", TotalPages: "3", NextPage: "3", PrevPage: "1"})
			})
			client := testutil.NewTestClient(t, mux)
			input := FollowListInput{UserID: 7}
			input.Page, input.PerPage = 2, 1
			call := Followers
			if relation == relationFollowing {
				call = Following
			}
			out, err := call(t.Context(), client, input)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if out.Relation != relation || out.UserID != 7 || len(out.Users) != 1 || out.Pagination.TotalItems != 3 {
				t.Errorf("output = %+v, want one user of three", out)
			}
		})
	}
}

// TestFollowLists_Empty_AnswersAnEmptyList verifies an empty page reads as an
// empty list, never null, whichever GitLab sends.
func TestFollowLists_Empty_AnswersAnEmptyList(t *testing.T) {
	for _, body := range []string{`[]`, `null`} {
		t.Run(body, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, body)
			}))
			out, err := Followers(t.Context(), client, FollowListInput{UserID: 7})
			if err != nil || out.Users == nil || len(out.Users) != 0 {
				t.Errorf("Followers() = %+v, %v; want an empty list", out, err)
			}
		})
	}
}

// followCalls calls every action of this file with valid input.
func followCalls() map[string]func(context.Context, *gitlabclient.Client) error {
	return map[string]func(context.Context, *gitlabclient.Client) error{
		"follow": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Follow(ctx, c, FollowInput{UserID: 7})
			return err
		},
		"unfollow": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Unfollow(ctx, c, FollowInput{UserID: 7})
			return err
		},
		"followers": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Followers(ctx, c, FollowListInput{UserID: 7})
			return err
		},
		"following": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Following(ctx, c, FollowListInput{UserID: 7})
			return err
		},
	}
}

// TestFollows_MissingUserID_SendsNothing verifies every action refuses a
// missing user_id before any request.
func TestFollows_MissingUserID_SendsNothing(t *testing.T) {
	client := refusingClient(t)
	calls := map[string]func() error{
		"follow":    func() error { _, err := Follow(t.Context(), client, FollowInput{}); return err },
		"unfollow":  func() error { _, err := Unfollow(t.Context(), client, FollowInput{}); return err },
		"followers": func() error { _, err := Followers(t.Context(), client, FollowListInput{}); return err },
		"following": func() error { _, err := Following(t.Context(), client, FollowListInput{}); return err },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			if err := call(); err == nil || !strings.Contains(err.Error(), "user_id") {
				t.Errorf("error = %v, want one naming user_id", err)
			}
		})
	}
}

// TestFollows_NotFound_PointsAtTheUserLookup verifies a 404 from every
// action names how to verify the user.
func TestFollows_NotFound_PointsAtTheUserLookup(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 User Not Found"}`)
	}))
	for name, call := range followCalls() {
		t.Run(name, func(t *testing.T) {
			if err := call(t.Context(), client); err == nil || !strings.Contains(err.Error(), "user.get") {
				t.Errorf("error = %v, want the hint naming user.get", err)
			}
		})
	}
}

// TestFollows_Requests_CarryTheHandlersContext proves every action sends its
// request with the caller's context.
func TestFollows_Requests_CarryTheHandlersContext(t *testing.T) {
	assertCallsCarryContext(t, followCalls())
}

// TestFollows_CancelledContext_SendsNothing verifies every action honors a
// context already cancelled.
func TestFollows_CancelledContext_SendsNothing(t *testing.T) {
	assertCallsHonourCancel(t, followCalls())
}

// TestFormatFollowMarkdown_RendersEachOutput verifies the cards of a follow,
// an unchanged unfollow, and both lists with the user's name escaped.
func TestFormatFollowMarkdown_RendersEachOutput(t *testing.T) {
	user := FollowUserOutput{ID: 7, Username: "alice", Name: "Alice | A", State: "active", WebURL: "https://gitlab.example.com/alice"}
	tests := []struct {
		name  string
		md    string
		wants []string
	}{
		{name: "follow", md: FormatFollowMarkdownString(FollowOutput{Following: true, Changed: true, User: user}), wants: []string{"Followed User", "alice", actionUserFollowing}},
		{name: "already followed", md: FormatFollowMarkdownString(FollowOutput{Following: true, User: user}), wants: []string{"already followed"}},
		{name: "not followed", md: FormatFollowMarkdownString(FollowOutput{User: user}), wants: []string{"Unfollowed User", "did not follow"}},
		{name: "followers", md: FormatFollowListMarkdownString(FollowListOutput{UserID: 3, Relation: relationFollowers, Users: []FollowUserOutput{user}}), wants: []string{"Followers of user 3", "Alice &#124; A"}},
		{name: "following", md: FormatFollowListMarkdownString(FollowListOutput{UserID: 3, Relation: relationFollowing, Users: []FollowUserOutput{user}}), wants: []string{"Accounts followed by user 3"}},
		{name: "empty", md: FormatFollowListMarkdownString(FollowListOutput{UserID: 3, Relation: relationFollowers}), wants: []string{"followers of user 3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, want := range tt.wants {
				if !strings.Contains(tt.md, want) {
					t.Errorf("markdown lacks %q:\n%s", want, tt.md)
				}
			}
		})
	}
}
