// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// epic_award_emoji_test.go covers the award emoji of a group epic and of its
// notes: the routes they send, the escaping of the group, the page they read,
// the refusals before any request, the hints GitLab's refusals carry and the
// caller's context.
package awardemoji

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// epicAwardJSON is one award on an epic as GitLab answers it, a custom emoji
// with its image.
const epicAwardJSON = `{"id":7,"name":"party","user":{"id":1,"username":"alice"},"awardable_id":4,"awardable_type":"Epic",` +
	`"created_at":"2026-01-02T03:04:05Z","url":"https://gitlab.example.com/custom/party.png"}`

// TestEpicAwardEmoji_Routes holds every epic award action to its method, its
// path with the group escaped, the body it sends and what it decodes.
func TestEpicAwardEmoji_Routes(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		body   string
		call   func(context.Context, *gitlabclient.Client) (any, error)
	}{
		{name: "list", method: http.MethodGet, path: "/api/v4/groups/my%2Fgroup/epics/2/award_emoji", call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return ListEpicAwardEmoji(ctx, c, EpicListInput{FullPath: "my/group", EpicIID: 2})
		}},
		{name: "get", method: http.MethodGet, path: "/api/v4/groups/my%2Fgroup/epics/2/award_emoji/7", call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return GetEpicAwardEmoji(ctx, c, EpicAwardInput{FullPath: "my/group", EpicIID: 2, AwardID: 7})
		}},
		{name: "create", method: http.MethodPost, path: "/api/v4/groups/my%2Fgroup/epics/2/award_emoji", body: `"name":"party"`, call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return CreateEpicAwardEmoji(ctx, c, EpicCreateInput{FullPath: "my/group", EpicIID: 2, Name: "party"})
		}},
		{name: "delete", method: http.MethodDelete, path: "/api/v4/groups/my%2Fgroup/epics/2/award_emoji/7", call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return nil, DeleteEpicAwardEmoji(ctx, c, EpicAwardInput{FullPath: "my/group", EpicIID: 2, AwardID: 7})
		}},
		{name: "note list", method: http.MethodGet, path: "/api/v4/groups/my%2Fgroup/epics/2/notes/9/award_emoji", call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return ListEpicNoteAwardEmoji(ctx, c, EpicNoteListInput{FullPath: "my/group", EpicIID: 2, NoteID: 9})
		}},
		{name: "note get", method: http.MethodGet, path: "/api/v4/groups/my%2Fgroup/epics/2/notes/9/award_emoji/7", call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return GetEpicNoteAwardEmoji(ctx, c, EpicNoteAwardInput{FullPath: "my/group", EpicIID: 2, NoteID: 9, AwardID: 7})
		}},
		{name: "note create", method: http.MethodPost, path: "/api/v4/groups/my%2Fgroup/epics/2/notes/9/award_emoji", body: `"name":"party"`, call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return CreateEpicNoteAwardEmoji(ctx, c, EpicNoteCreateInput{FullPath: "my/group", EpicIID: 2, NoteID: 9, Name: "party"})
		}},
		{name: "note delete", method: http.MethodDelete, path: "/api/v4/groups/my%2Fgroup/epics/2/notes/9/award_emoji/7", call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return nil, DeleteEpicNoteAwardEmoji(ctx, c, EpicNoteAwardInput{FullPath: "my/group", EpicIID: 2, NoteID: 9, AwardID: 7})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var seen atomic.Int32
			client := testutil.NewTestClient(t, epicAwardHandler(t, &seen, tt.method, tt.path, tt.body))
			out, err := tt.call(t.Context(), client)
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if seen.Load() != 1 {
				t.Fatalf("sent %d requests, want 1", seen.Load())
			}
			assertEpicAwardAnswer(t, out)
		})
	}
}

// epicAwardHandler answers one epic award request after holding it to its
// method, its escaped path and, when set, a fragment of its body, counting
// what arrived.
func epicAwardHandler(t *testing.T, seen *atomic.Int32, method, path, wantBody string) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Add(1)
		if r.Method != method || r.URL.EscapedPath() != path {
			t.Errorf("request = %s %s, want %s %s", r.Method, r.URL.EscapedPath(), method, path)
		}
		body, _ := io.ReadAll(r.Body)
		if wantBody != "" && !strings.Contains(string(body), wantBody) {
			t.Errorf("body = %s, want it to carry %s", body, wantBody)
		}
		switch {
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "award_emoji") && r.Method == http.MethodGet:
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+epicAwardJSON+`]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
		default:
			testutil.RespondJSON(w, http.StatusOK, epicAwardJSON)
		}
	})
}

// assertEpicAwardAnswer holds a listing to its one award with its image and
// page, and a single award to award 7 with its image and awarder.
func assertEpicAwardAnswer(t *testing.T, out any) {
	t.Helper()
	switch got := out.(type) {
	case ListOutput:
		if len(got.AwardEmoji) != 1 || got.AwardEmoji[0].URL == "" || got.AwardEmoji[0].AwardableType != "Epic" || got.Pagination.TotalItems != 1 {
			t.Errorf("list = %+v, want the one award with its image and the page", got)
		}
	case Output:
		if got.ID != 7 || got.Name != "party" || got.URL == "" || got.User == nil || got.User.Username != "alice" {
			t.Errorf("award = %+v, want award 7 with its image and awarder", got)
		}
	}
}

// TestEpicAwardEmoji_Refusals holds each action to refusing an incomplete
// input before any request, naming the missing field.
func TestEpicAwardEmoji_Refusals(t *testing.T) {
	tests := []struct {
		name string
		want string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{name: "list without group", want: "full_path", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListEpicAwardEmoji(ctx, c, EpicListInput{EpicIID: 2})
			return err
		}},
		{name: "list without epic", want: "epic_iid", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListEpicAwardEmoji(ctx, c, EpicListInput{FullPath: "g"})
			return err
		}},
		{name: "get without award", want: "award_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetEpicAwardEmoji(ctx, c, EpicAwardInput{FullPath: "g", EpicIID: 2})
			return err
		}},
		{name: "create without name", want: "name", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateEpicAwardEmoji(ctx, c, EpicCreateInput{FullPath: "g", EpicIID: 2})
			return err
		}},
		{name: "delete without award", want: "award_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteEpicAwardEmoji(ctx, c, EpicAwardInput{FullPath: "g", EpicIID: 2})
		}},
		{name: "delete without epic", want: "epic_iid", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteEpicAwardEmoji(ctx, c, EpicAwardInput{FullPath: "g", AwardID: 7})
		}},
		{name: "note list without note", want: "note_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListEpicNoteAwardEmoji(ctx, c, EpicNoteListInput{FullPath: "g", EpicIID: 2})
			return err
		}},
		{name: "note get without award", want: "award_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetEpicNoteAwardEmoji(ctx, c, EpicNoteAwardInput{FullPath: "g", EpicIID: 2, NoteID: 9})
			return err
		}},
		{name: "note get without note", want: "note_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetEpicNoteAwardEmoji(ctx, c, EpicNoteAwardInput{FullPath: "g", EpicIID: 2, AwardID: 7})
			return err
		}},
		{name: "note create without name", want: "name", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateEpicNoteAwardEmoji(ctx, c, EpicNoteCreateInput{FullPath: "g", EpicIID: 2, NoteID: 9})
			return err
		}},
		{name: "note create without note", want: "note_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateEpicNoteAwardEmoji(ctx, c, EpicNoteCreateInput{FullPath: "g", EpicIID: 2, Name: "x"})
			return err
		}},
		{name: "note delete without award", want: "award_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteEpicNoteAwardEmoji(ctx, c, EpicNoteAwardInput{FullPath: "g", EpicIID: 2, NoteID: 9})
		}},
		{name: "note delete without note", want: "note_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteEpicNoteAwardEmoji(ctx, c, EpicNoteAwardInput{FullPath: "g", EpicIID: 2, AwardID: 7})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			err := tt.call(t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestEpicAwardEmoji_GitLabRefusals holds each refusal GitLab answers to the
// hint that names its usual cause. A refused award create is answered with
// 404 whatever the cause (lib/api/award_emoji.rb), its reason folded into the
// message, so the create cases carry the bodies GitLab writes.
func TestEpicAwardEmoji_GitLabRefusals(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
		call   func(context.Context, *gitlabclient.Client) error
	}{
		{name: "list of a missing epic", status: http.StatusNotFound, want: "group.epic_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListEpicAwardEmoji(ctx, c, EpicListInput{FullPath: "g", EpicIID: 2})
			return err
		}},
		{name: "note list of a missing note", status: http.StatusNotFound, want: "group.epic_note_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListEpicNoteAwardEmoji(ctx, c, EpicNoteListInput{FullPath: "g", EpicIID: 2, NoteID: 9})
			return err
		}},
		{name: "create on a missing epic", status: http.StatusNotFound, want: "group.epic_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateEpicAwardEmoji(ctx, c, EpicCreateInput{FullPath: "g", EpicIID: 2, Name: "x"})
			return err
		}},
		{name: "create refused names the emoji name too", status: http.StatusNotFound, body: `{"message":"404 Award Emoji Not Found"}`, want: "shortname", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateEpicAwardEmoji(ctx, c, EpicCreateInput{FullPath: "g", EpicIID: 2, Name: "x"})
			return err
		}},
		{name: "create of an emoji already awarded", status: http.StatusNotFound, body: `{"message":"404 Award Emoji Name has already been taken Not Found"}`, want: "already awarded this emoji here; list the awards with group.emoji_epic_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateEpicAwardEmoji(ctx, c, EpicCreateInput{FullPath: "g", EpicIID: 2, Name: "thumbsup"})
			return err
		}},
		{name: "note create of an emoji already awarded", status: http.StatusNotFound, body: `{"message":"404 Award Emoji Name has already been taken Not Found"}`, want: "list the awards with group.emoji_epic_note_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateEpicNoteAwardEmoji(ctx, c, EpicNoteCreateInput{FullPath: "g", EpicIID: 2, NoteID: 9, Name: "thumbsup"})
			return err
		}},
		{name: "create refused with a body that is not JSON", status: http.StatusInternalServerError, body: `<html>server error</html>`, want: "epic_emoji_create", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateEpicAwardEmoji(ctx, c, EpicCreateInput{FullPath: "g", EpicIID: 2, Name: "x"})
			return err
		}},
		{name: "note create on a missing note", status: http.StatusNotFound, body: `{"message":"404 Award Emoji Not Found"}`, want: "group.epic_note_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateEpicNoteAwardEmoji(ctx, c, EpicNoteCreateInput{FullPath: "g", EpicIID: 2, NoteID: 9, Name: "x"})
			return err
		}},
		{name: "note create refused otherwise", status: http.StatusInternalServerError, want: "epic_note_emoji_create", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateEpicNoteAwardEmoji(ctx, c, EpicNoteCreateInput{FullPath: "g", EpicIID: 2, NoteID: 9, Name: "x"})
			return err
		}},
		{name: "get refused", status: http.StatusNotFound, want: "epic_emoji_get", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetEpicAwardEmoji(ctx, c, EpicAwardInput{FullPath: "g", EpicIID: 2, AwardID: 7})
			return err
		}},
		{name: "note get refused", status: http.StatusNotFound, want: "epic_note_emoji_get", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetEpicNoteAwardEmoji(ctx, c, EpicNoteAwardInput{FullPath: "g", EpicIID: 2, NoteID: 9, AwardID: 7})
			return err
		}},
		{name: "delete by someone else", status: http.StatusUnauthorized, want: "only the user who awarded", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteEpicAwardEmoji(ctx, c, EpicAwardInput{FullPath: "g", EpicIID: 2, AwardID: 7})
		}},
		{name: "delete of a missing award", status: http.StatusNotFound, want: "group.emoji_epic_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteEpicAwardEmoji(ctx, c, EpicAwardInput{FullPath: "g", EpicIID: 2, AwardID: 7})
		}},
		{name: "note delete of a missing award", status: http.StatusNotFound, want: "group.emoji_epic_note_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteEpicNoteAwardEmoji(ctx, c, EpicNoteAwardInput{FullPath: "g", EpicIID: 2, NoteID: 9, AwardID: 7})
		}},
		{name: "note delete refused otherwise", status: http.StatusInternalServerError, want: "epic_note_emoji_delete", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteEpicNoteAwardEmoji(ctx, c, EpicNoteAwardInput{FullPath: "g", EpicIID: 2, NoteID: 9, AwardID: 7})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := tt.body
			if body == "" {
				body = `{"message":"refused"}`
			}
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, body)
			}))
			err := tt.call(t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestEpicAwardEmoji_UndecodableImage_IsAnError holds an award whose image
// URL the captured answer cannot give, on a read and in a listing, to an
// error rather than to an award without it.
func TestEpicAwardEmoji_UndecodableImage_IsAnError(t *testing.T) {
	tests := []struct {
		name string
		body string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{name: "get", body: `{"id":7,"url":7}`, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetEpicAwardEmoji(ctx, c, EpicAwardInput{FullPath: "g", EpicIID: 2, AwardID: 7})
			return err
		}},
		{name: "list", body: `[{"id":7,"url":7}]`, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListEpicAwardEmoji(ctx, c, EpicListInput{FullPath: "g", EpicIID: 2})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tt.body)
			}))
			if err := tt.call(t.Context(), client); err == nil {
				t.Fatal("error = nil, want the undecodable image URL refused")
			}
		})
	}
}

// TestEpicAwardEmoji_RequestThatCannotBeBuilt_ReturnsTheError holds every
// action to the failure that refuses its request before it is sent.
func TestEpicAwardEmoji_RequestThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	const (
		epicPath = "/api/v4/groups/g/epics/2/award_emoji"
		notePath = "/api/v4/groups/g/epics/2/notes/9/award_emoji"
	)
	tests := []struct {
		name         string
		method, path string
		call         func(context.Context, *gitlabclient.Client) error
	}{
		{name: "list", method: http.MethodGet, path: epicPath, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListEpicAwardEmoji(ctx, c, EpicListInput{FullPath: "g", EpicIID: 2})
			return err
		}},
		{name: "get", method: http.MethodGet, path: epicPath + "/7", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetEpicAwardEmoji(ctx, c, EpicAwardInput{FullPath: "g", EpicIID: 2, AwardID: 7})
			return err
		}},
		{name: "create", method: http.MethodPost, path: epicPath, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateEpicAwardEmoji(ctx, c, EpicCreateInput{FullPath: "g", EpicIID: 2, Name: "x"})
			return err
		}},
		{name: "delete", method: http.MethodDelete, path: epicPath + "/7", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteEpicAwardEmoji(ctx, c, EpicAwardInput{FullPath: "g", EpicIID: 2, AwardID: 7})
		}},
		{name: "note list", method: http.MethodGet, path: notePath, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListEpicNoteAwardEmoji(ctx, c, EpicNoteListInput{FullPath: "g", EpicIID: 2, NoteID: 9})
			return err
		}},
		{name: "note get", method: http.MethodGet, path: notePath + "/7", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetEpicNoteAwardEmoji(ctx, c, EpicNoteAwardInput{FullPath: "g", EpicIID: 2, NoteID: 9, AwardID: 7})
			return err
		}},
		{name: "note create", method: http.MethodPost, path: notePath, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateEpicNoteAwardEmoji(ctx, c, EpicNoteCreateInput{FullPath: "g", EpicIID: 2, NoteID: 9, Name: "x"})
			return err
		}},
		{name: "note delete", method: http.MethodDelete, path: notePath + "/7", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteEpicNoteAwardEmoji(ctx, c, EpicNoteAwardInput{FullPath: "g", EpicIID: 2, NoteID: 9, AwardID: 7})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			refused.AssertOnly(t, tt.call(t.Context(), client), tt.method, tt.path)
		})
	}
}

// TestEpicAwardEmoji_CarriesTheCallersContext holds every action to sending
// its request with the caller's context, and to sending nothing under one
// that already ended.
func TestEpicAwardEmoji_CarriesTheCallersContext(t *testing.T) {
	calls := map[string]func(context.Context, *gitlabclient.Client) error{
		"list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListEpicAwardEmoji(ctx, c, EpicListInput{FullPath: "g", EpicIID: 2})
			return err
		},
		"get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetEpicAwardEmoji(ctx, c, EpicAwardInput{FullPath: "g", EpicIID: 2, AwardID: 7})
			return err
		},
		"create": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateEpicAwardEmoji(ctx, c, EpicCreateInput{FullPath: "g", EpicIID: 2, Name: "x"})
			return err
		},
		"delete": func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteEpicAwardEmoji(ctx, c, EpicAwardInput{FullPath: "g", EpicIID: 2, AwardID: 7})
		},
		"note list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListEpicNoteAwardEmoji(ctx, c, EpicNoteListInput{FullPath: "g", EpicIID: 2, NoteID: 9})
			return err
		},
		"note get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetEpicNoteAwardEmoji(ctx, c, EpicNoteAwardInput{FullPath: "g", EpicIID: 2, NoteID: 9, AwardID: 7})
			return err
		},
		"note create": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateEpicNoteAwardEmoji(ctx, c, EpicNoteCreateInput{FullPath: "g", EpicIID: 2, NoteID: 9, Name: "x"})
			return err
		},
		"note delete": func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteEpicNoteAwardEmoji(ctx, c, EpicNoteAwardInput{FullPath: "g", EpicIID: 2, NoteID: 9, AwardID: 7})
		},
	}
	for name, call := range calls {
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

// TestEpicActionSpecs_Metadata holds the eight epic award specs to the group
// domain's Premium tier, their owner package and their metadata table.
func TestEpicActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	specs := EpicActionSpecs(client)
	if len(specs) != 8 {
		t.Fatalf("len(EpicActionSpecs) = %d, want 8", len(specs))
	}
	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			meta, ok := epicEmojiActionMeta[spec.IndividualTool.Name]
			if !ok {
				t.Fatalf("no metadata for %s", spec.IndividualTool.Name)
			}
			if spec.Edition != "premium" || spec.OwnerPackage != "awardemoji" || spec.Usage != meta.usage ||
				spec.IndividualTool.Description != meta.description || len(spec.RelatedActions) == 0 {
				t.Errorf("spec %s = %+v, want the Premium awardemoji spec its table entry describes", spec.Name, spec)
			}
			if strings.HasSuffix(spec.Name, "_delete") != spec.Destructive {
				t.Errorf("%s destructive = %t", spec.Name, spec.Destructive)
			}
		})
	}
	identifier := epicEmojiNotFound(map[string]any{"award_id": 7, "epic_iid": 2, "full_path": "g"}).Identifier
	noteIdentifier := epicNoteEmojiNotFound(map[string]any{"award_id": 7, "note_id": 9, "epic_iid": 2, "full_path": "g"}).Identifier
	if !strings.Contains(identifier, "epic IID 2") || !strings.Contains(noteIdentifier, "note 9") {
		t.Errorf("not-found identifiers = %q, %q", identifier, noteIdentifier)
	}
}

// TestEpicAwardEmoji_Lists_SendThePageAndPerPage holds both epic award lists
// to sending the page and the page size the caller asked for, the only params
// their routes declare.
func TestEpicAwardEmoji_Lists_SendThePageAndPerPage(t *testing.T) {
	page := toolutil.PaginationInput{Page: 3, PerPage: 4}
	tests := []struct {
		name string
		path string
		call func(context.Context, *gitlabclient.Client) (ListOutput, error)
	}{
		{name: "epic", path: "/api/v4/groups/my%2Fgroup/epics/2/award_emoji", call: func(ctx context.Context, c *gitlabclient.Client) (ListOutput, error) {
			return ListEpicAwardEmoji(ctx, c, EpicListInput{FullPath: "my/group", EpicIID: 2, PaginationInput: page})
		}},
		{name: "epic note", path: "/api/v4/groups/my%2Fgroup/epics/2/notes/9/award_emoji", call: func(ctx context.Context, c *gitlabclient.Client) (ListOutput, error) {
			return ListEpicNoteAwardEmoji(ctx, c, EpicNoteListInput{FullPath: "my/group", EpicIID: 2, NoteID: 9, PaginationInput: page})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent.Store(r.URL.EscapedPath() + "?" + r.URL.RawQuery)
				testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+epicAwardJSON+`]`, testutil.PaginationHeaders{Page: "3", PerPage: "4", Total: "9", TotalPages: "3"})
			}))
			if _, err := tt.call(t.Context(), client); err != nil {
				t.Fatalf("error = %v", err)
			}
			if got, want := sent.Load(), tt.path+"?page=3&per_page=4"; got != want {
				t.Errorf("request = %v, want %s", got, want)
			}
		})
	}
}
