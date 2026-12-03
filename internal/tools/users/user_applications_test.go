// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// user_applications_test.go covers the OAuth applications the caller owns:
// the routes of the list, read, create, update and delete, the bodies the
// writes send, the secret the create reads back, the refusals before and
// after sending, the context each request carries, and the Markdown.
package users

import (
	"context"
	"net/http"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestUserApplicationList_ReadsThePage holds the list to its route, the page
// it sends and the applications GitLab answers.
func TestUserApplicationList_ReadsThePage(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/user/applications", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("per_page") != "5" {
			t.Errorf("query = %q, want per_page 5", r.URL.RawQuery)
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+accountApplicationJSON+`]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "5", Total: "1", TotalPages: "1"})
	})
	out, err := UserApplicationList(t.Context(), testutil.NewTestClient(t, mux), UserApplicationListInput{PerPage: 5})
	if err != nil {
		t.Fatalf("UserApplicationList() error: %v", err)
	}
	if len(out.Applications) != 1 || out.Applications[0].ApplicationID != "abc123" || out.Pagination.TotalItems != 1 {
		t.Errorf("output = %+v, want application abc123", out)
	}
}

// TestUserApplicationList_Empty_AnswersAnEmptyList verifies an account with
// no application reads as an empty list.
func TestUserApplicationList_Empty_AnswersAnEmptyList(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	out, err := UserApplicationList(t.Context(), client, UserApplicationListInput{})
	if err != nil || out.Applications == nil || len(out.Applications) != 0 {
		t.Errorf("UserApplicationList() = %+v, %v; want an empty list", out, err)
	}
}

// TestUserApplicationCreate_SendsEveryParamAndReadsTheSecret holds the create
// to its body and to the secret API::Entities::ApplicationWithSecret adds.
func TestUserApplicationCreate_SendsEveryParamAndReadsTheSecret(t *testing.T) {
	var body map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/user/applications", recordBody(t, &body, http.StatusCreated, accountAppSecretJSON))
	out, err := UserApplicationCreate(t.Context(), testutil.NewTestClient(t, mux), UserApplicationCreateInput{
		Name: "CLI", RedirectURI: "https://example.com/cb", Scopes: "api", Confidential: new(false),
	})
	if err != nil {
		t.Fatalf("UserApplicationCreate() error: %v", err)
	}
	if body["name"] != "CLI" || body["redirect_uri"] != "https://example.com/cb" || body["scopes"] != "api" || body["confidential"] != false {
		t.Errorf("body = %v, want every param given", body)
	}
	if out.Secret != "gloas-secret" || out.ID != 9 {
		t.Errorf("output = %+v, want application 9 with its secret", out)
	}
}

// TestUserApplicationCreate_MissingField_SendsNothing verifies the create
// refuses each missing required field before any request.
func TestUserApplicationCreate_MissingField_SendsNothing(t *testing.T) {
	client := refusingClient(t)
	full := UserApplicationCreateInput{Name: "CLI", RedirectURI: "https://example.com/cb", Scopes: "api"}
	for field, input := range map[string]UserApplicationCreateInput{
		"name":         {RedirectURI: full.RedirectURI, Scopes: full.Scopes},
		"redirect_uri": {Name: full.Name, Scopes: full.Scopes},
		"scopes":       {Name: full.Name, RedirectURI: full.RedirectURI},
	} {
		t.Run(field, func(t *testing.T) {
			if _, err := UserApplicationCreate(t.Context(), client, input); err == nil || !strings.Contains(err.Error(), field) {
				t.Errorf("error = %v, want one naming %s", err, field)
			}
		})
	}
}

// TestUserApplicationUpdate_SendsOnlyWhatTheCallerGave holds the update to a
// body of the fields given.
func TestUserApplicationUpdate_SendsOnlyWhatTheCallerGave(t *testing.T) {
	var body map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v4/user/applications/9", recordBody(t, &body, http.StatusOK, accountApplicationJSON))
	if _, err := UserApplicationUpdate(t.Context(), testutil.NewTestClient(t, mux), UserApplicationUpdateInput{ID: 9, Scopes: new("read_user")}); err != nil {
		t.Fatalf("UserApplicationUpdate() error: %v", err)
	}
	if len(body) != 1 || body["scopes"] != "read_user" {
		t.Errorf("body = %v, want only scopes", body)
	}
}

// TestUserApplication_InvalidInput_SendsNothing verifies the actions that
// name an application refuse a missing id, and the update one with nothing
// to change, before any request.
func TestUserApplication_InvalidInput_SendsNothing(t *testing.T) {
	client := refusingClient(t)
	tests := map[string]struct {
		call func() error
		want string
	}{
		"get without id": {func() error { _, err := UserApplicationGet(t.Context(), client, UserApplicationIDInput{}); return err }, "id"},
		"delete without id": {func() error {
			_, err := UserApplicationDelete(t.Context(), client, UserApplicationIDInput{})
			return err
		}, "id"},
		"update without id": {func() error {
			_, err := UserApplicationUpdate(t.Context(), client, UserApplicationUpdateInput{Name: new("n")})
			return err
		}, "id"},
		"update with nothing": {func() error {
			_, err := UserApplicationUpdate(t.Context(), client, UserApplicationUpdateInput{ID: 9})
			return err
		}, "nothing to update"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if err := tt.call(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one saying %q", err, tt.want)
			}
		})
	}
}

// TestUserApplication_Refusals_CarryTheirHints drives the actions against
// the refusals they name a hint for.
func TestUserApplication_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		name   string
		call   func(context.Context, *gitlabclient.Client) error
		status int
		want   string
	}{
		{name: "get not found", call: userApplicationCalls()["get"], status: http.StatusNotFound, want: "user.application_list"},
		{name: "create bad request", call: userApplicationCalls()["create"], status: http.StatusBadRequest, want: "redirect_uri must be"},
		{name: "update bad request", call: userApplicationCalls()["update"], status: http.StatusBadRequest, want: "redirect_uri must be"},
		{name: "update not found", call: userApplicationCalls()["update"], status: http.StatusNotFound, want: "user.application_list"},
		{name: "delete not found", call: userApplicationCalls()["delete"], status: http.StatusNotFound, want: "user.application_list"},
		{name: "list server error", call: userApplicationCalls()["list"], status: http.StatusInternalServerError, want: opUserApplicationList},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			if err := tt.call(t.Context(), client); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to say %q", err, tt.want)
			}
		})
	}
}

// userApplicationCalls calls every application action with valid input.
func userApplicationCalls() map[string]func(context.Context, *gitlabclient.Client) error {
	return map[string]func(context.Context, *gitlabclient.Client) error{
		"list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UserApplicationList(ctx, c, UserApplicationListInput{})
			return err
		},
		"get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UserApplicationGet(ctx, c, UserApplicationIDInput{ID: 9})
			return err
		},
		"create": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UserApplicationCreate(ctx, c, UserApplicationCreateInput{Name: "n", RedirectURI: "https://e.com", Scopes: "api"})
			return err
		},
		"update": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UserApplicationUpdate(ctx, c, UserApplicationUpdateInput{ID: 9, Name: new("n")})
			return err
		},
		"delete": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UserApplicationDelete(ctx, c, UserApplicationIDInput{ID: 9})
			return err
		},
	}
}

// TestUserApplications_Requests_CarryTheHandlersContext proves every action
// sends its request with the caller's context.
func TestUserApplications_Requests_CarryTheHandlersContext(t *testing.T) {
	assertCallsCarryContext(t, userApplicationCalls())
}

// TestUserApplications_CancelledContext_SendsNothing verifies every action
// honors a context already cancelled.
func TestUserApplications_CancelledContext_SendsNothing(t *testing.T) {
	assertCallsHonourCancel(t, userApplicationCalls())
}

// TestUserApplicationDelete_NamesTheApplication verifies the delete's
// confirmation names the application deleted.
func TestUserApplicationDelete_NamesTheApplication(t *testing.T) {
	out, err := UserApplicationDelete(t.Context(), newAccountClient(t), UserApplicationIDInput{ID: 9})
	if err != nil || !strings.Contains(out.Message, "OAuth application 9") {
		t.Errorf("UserApplicationDelete() = %+v, %v; want a message naming application 9", out, err)
	}
}

// TestFormatUserApplicationMarkdown_RendersEachOutput verifies the card of an
// application, its secret and warnings, and the list with escaped cells.
func TestFormatUserApplicationMarkdown_RendersEachOutput(t *testing.T) {
	app := UserApplicationOutput{ID: 9, ApplicationID: "abc123", ApplicationName: "CLI | tool", CallbackURL: "https://example.com/cb", Scopes: []string{"api"}}
	withSecret := app
	withSecret.Secret, withSecret.Warnings = "gloas-secret", []string{"no MCP scope"}
	tests := []struct {
		name  string
		md    string
		wants []string
	}{
		{name: "card", md: FormatUserApplicationMarkdownString(app), wants: []string{"OAuth Application", "`abc123`", actionUserApplicationList}},
		{name: "created", md: FormatUserApplicationMarkdownString(withSecret), wants: []string{"`gloas-secret`", "no MCP scope"}},
		{name: "list", md: FormatUserApplicationListMarkdownString(UserApplicationListOutput{Applications: []UserApplicationOutput{app}}), wants: []string{"Your OAuth Applications", "CLI &#124; tool", actionUserApplicationGet}},
		{name: "empty", md: FormatUserApplicationListMarkdownString(UserApplicationListOutput{}), wants: []string{"OAuth applications"}},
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
