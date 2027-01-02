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
	"reflect"
	"slices"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/tokengrantdata"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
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
// no application reads as an empty list, never null, whichever GitLab sends.
func TestUserApplicationList_Empty_AnswersAnEmptyList(t *testing.T) {
	for _, body := range []string{`[]`, `null`} {
		t.Run(body, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, body)
			}))
			out, err := UserApplicationList(t.Context(), client, UserApplicationListInput{})
			if err != nil || out.Applications == nil || len(out.Applications) != 0 {
				t.Errorf("UserApplicationList() = %+v, %v; want an empty list", out, err)
			}
		})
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

// TestUserApplicationWrites_GranularScopes_ReachTheBody holds both writes to
// the grant the caller declared, to an empty array sent as one, which GitLab
// reads as an empty set rather than as a param left out, and to the grant and
// the warnings GitLab answers.
func TestUserApplicationWrites_GranularScopes_ReachTheBody(t *testing.T) {
	const answer = `{"id":9,"application_id":"abc123","application_name":"CLI","callback_url":"https://example.com/cb","confidential":true,"scopes":["api"],` +
		`"granular_scopes":[{"access":"selected_memberships","permissions":["read_project"],"project_id":42}],"warnings":["beta permission"]}`
	grant := []tokengrantdata.GranularScopeInput{{Access: "selected_memberships", Permissions: []string{"read_project"}, ProjectIDs: []int64{42}, GroupIDs: []int64{9}}}
	sent := []any{map[string]any{"access": "selected_memberships", "permissions": []any{"read_project"}, "project_ids": []any{float64(42)}, "group_ids": []any{float64(9)}}}
	calls := map[string]func(context.Context, *gitlabclient.Client, []tokengrantdata.GranularScopeInput) (UserApplicationOutput, error){
		"create": func(ctx context.Context, c *gitlabclient.Client, scopes []tokengrantdata.GranularScopeInput) (UserApplicationOutput, error) {
			return UserApplicationCreate(ctx, c, UserApplicationCreateInput{Name: "CLI", RedirectURI: "https://example.com/cb", Scopes: "api", GranularScopes: scopes})
		},
		"update": func(ctx context.Context, c *gitlabclient.Client, scopes []tokengrantdata.GranularScopeInput) (UserApplicationOutput, error) {
			return UserApplicationUpdate(ctx, c, UserApplicationUpdateInput{ID: 9, GranularScopes: scopes})
		},
	}
	for name, call := range calls {
		for _, tt := range []struct {
			name   string
			scopes []tokengrantdata.GranularScopeInput
			want   any
		}{
			{name: "a grant", scopes: grant, want: sent},
			{name: "an empty set", scopes: []tokengrantdata.GranularScopeInput{}, want: []any{}},
		} {
			t.Run(name+" with "+tt.name, func(t *testing.T) {
				var body map[string]any
				mux := http.NewServeMux()
				mux.HandleFunc("POST /api/v4/user/applications", recordBody(t, &body, http.StatusCreated, answer))
				mux.HandleFunc("PUT /api/v4/user/applications/9", recordBody(t, &body, http.StatusOK, answer))
				out, err := call(t.Context(), testutil.NewTestClient(t, mux), tt.scopes)
				if err != nil {
					t.Fatalf("error: %v", err)
				}
				if !reflect.DeepEqual(body["granular_scopes"], tt.want) {
					t.Errorf("granular_scopes sent = %v, want %v", body["granular_scopes"], tt.want)
				}
				if len(out.GranularScopes) != 1 || out.GranularScopes[0].ProjectID != 42 || !slices.Equal(out.Warnings, []string{"beta permission"}) {
					t.Errorf("output = %+v, want the grant and the warning GitLab answered", out)
				}
			})
		}
	}
}

// TestUserApplicationWrites_GranularScopesRefused_SayWhy verifies both writes
// refuse a grant GitLab would not take before any request, name the feature
// flag when GitLab answers 404 to one it was sent, and name what the fields
// take when GitLab refuses the request itself with 400.
func TestUserApplicationWrites_GranularScopesRefused_SayWhy(t *testing.T) {
	valid := []tokengrantdata.GranularScopeInput{{Access: "user", Permissions: []string{"read_user"}}}
	invalid := []tokengrantdata.GranularScopeInput{{Access: "user"}}
	notFound := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	badRequest := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"Redirect URI must be an absolute URI."}`)
	}))
	create := func(c *gitlabclient.Client, scopes []tokengrantdata.GranularScopeInput) error {
		_, err := UserApplicationCreate(t.Context(), c, UserApplicationCreateInput{Name: "CLI", RedirectURI: "https://example.com/cb", Scopes: "api", GranularScopes: scopes})
		return err
	}
	update := func(c *gitlabclient.Client, scopes []tokengrantdata.GranularScopeInput) error {
		_, err := UserApplicationUpdate(t.Context(), c, UserApplicationUpdateInput{ID: 9, GranularScopes: scopes})
		return err
	}
	tests := map[string]struct {
		err  error
		want string
	}{
		"create without permissions": {create(refusingClient(t), invalid), "granular_scopes[0].permissions"},
		"update without permissions": {update(refusingClient(t), invalid), "granular_scopes[0].permissions"},
		"create not found":           {create(notFound, valid), "granular_oauth_tokens"},
		"update not found":           {update(notFound, valid), "granular_oauth_tokens"},
		"create bad request":         {create(badRequest, valid), userApplicationInvalidHint},
		"update bad request":         {update(badRequest, valid), userApplicationInvalidHint},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if tt.err == nil || !strings.Contains(tt.err.Error(), tt.want) {
				t.Errorf("error = %v, want it to say %q", tt.err, tt.want)
			}
		})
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
	withSecret.GranularScopes = []toolutil.TokenGranularScopeOutput{{Access: "selected_memberships", Permissions: []string{"read_project", "read_job"}, ProjectID: 42}}
	tests := []struct {
		name  string
		md    string
		wants []string
	}{
		{name: "card", md: FormatUserApplicationMarkdownString(app), wants: []string{"OAuth Application", "`abc123`", actionUserApplicationList}},
		{name: "created", md: FormatUserApplicationMarkdownString(withSecret), wants: []string{"`gloas-secret`", "no MCP scope", "| selected_memberships | read_project, read_job | 42 | - |"}},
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
