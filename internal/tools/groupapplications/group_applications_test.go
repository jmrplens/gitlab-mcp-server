// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// group_applications_test.go covers the five group application handlers:
// the route, verb and body each sends, the application it publishes with the
// secret on the create alone, the refusals before any request, the hints
// GitLab's refusals carry, the context each request carries, and the
// renderings.
package groupapplications

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// appBody is one API::Entities::Application, and createdBody the
// ApplicationWithSecret a create answers.
const (
	appBody     = `{"id":3,"application_id":"abc123","application_name":"CI","callback_url":"https://ci.example/cb","confidential":true,"scopes":["api"]}`
	createdBody = `{"id":3,"application_id":"abc123","application_name":"CI","secret":"gloas-secret","callback_url":"https://ci.example/cb","confidential":true,"scopes":["api"]}`
)

// appRequest is what one request carried.
type appRequest struct {
	method, path, query, body string
}

// appClient answers every request with status and body and stores what the
// request carried.
func appClient(t *testing.T, status int, body string, got *atomic.Value) *gitlab.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		got.Store(appRequest{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: string(sent)})
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
}

// TestApplications_Routes_SendTheVerbPathAndBody holds each handler to its
// route and body.
func TestApplications_Routes_SendTheVerbPathAndBody(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		response string
		call     func(context.Context, *gitlab.Client) error
		want     appRequest
	}{
		{name: "list", status: http.StatusOK, response: "[" + appBody + "]", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := List(ctx, c, ListInput{GroupID: "acme/sub"})
			return err
		}, want: appRequest{method: http.MethodGet, path: "/api/v4/groups/acme%2Fsub/applications"}},
		{name: "list a page", status: http.StatusOK, response: "[" + appBody + "]", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := List(ctx, c, ListInput{GroupID: "7", Page: 2, PerPage: 50})
			return err
		}, want: appRequest{method: http.MethodGet, path: "/api/v4/groups/7/applications", query: "page=2&per_page=50"}},
		{name: "get", status: http.StatusOK, response: appBody, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Get(ctx, c, GetInput{GroupID: "7", ApplicationID: 3})
			return err
		}, want: appRequest{method: http.MethodGet, path: "/api/v4/groups/7/applications/3"}},
		{name: "create", status: http.StatusCreated, response: createdBody, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{GroupID: "7", Name: "CI", RedirectURI: "https://ci.example/cb", Scopes: "api"})
			return err
		}, want: appRequest{method: http.MethodPost, path: "/api/v4/groups/7/applications", body: `{"name":"CI","redirect_uri":"https://ci.example/cb","scopes":"api"}`}},
		{name: "create a public client", status: http.StatusCreated, response: createdBody, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{GroupID: "7", Name: "CLI", RedirectURI: "http://localhost/cb", Scopes: "read_api", Confidential: new(false)})
			return err
		}, want: appRequest{
			method: http.MethodPost, path: "/api/v4/groups/7/applications",
			body: `{"name":"CLI","redirect_uri":"http://localhost/cb","scopes":"read_api","confidential":false}`,
		}},
		{name: "update", status: http.StatusOK, response: appBody, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Update(ctx, c, UpdateInput{GroupID: "7", ApplicationID: 3, Name: "CI2"})
			return err
		}, want: appRequest{method: http.MethodPut, path: "/api/v4/groups/7/applications/3", body: `{"name":"CI2"}`}},
		{name: "update every field", status: http.StatusOK, response: appBody, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Update(ctx, c, UpdateInput{GroupID: "7", ApplicationID: 3, Name: "CI3", Scopes: "api read_user"})
			return err
		}, want: appRequest{method: http.MethodPut, path: "/api/v4/groups/7/applications/3", body: `{"name":"CI3","scopes":"api read_user"}`}},
		{name: "update the scopes alone", status: http.StatusOK, response: appBody, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Update(ctx, c, UpdateInput{GroupID: "7", ApplicationID: 3, Name: " ", Scopes: "read_api"})
			return err
		}, want: appRequest{method: http.MethodPut, path: "/api/v4/groups/7/applications/3", body: `{"scopes":"read_api"}`}},
		{name: "delete", status: http.StatusNoContent, call: func(ctx context.Context, c *gitlab.Client) error {
			return Delete(ctx, c, GetInput{GroupID: "7", ApplicationID: 3})
		}, want: appRequest{method: http.MethodDelete, path: "/api/v4/groups/7/applications/3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			if err := tt.call(t.Context(), appClient(t, tt.status, tt.response, &got)); err != nil {
				t.Fatalf("error: %v", err)
			}
			if sent := got.Load().(appRequest); sent.method != tt.want.method || sent.path != tt.want.path || sent.query != tt.want.query ||
				strings.TrimSpace(sent.body) != tt.want.body {
				t.Errorf("request = %+v, want %+v", sent, tt.want)
			}
		})
	}
}

// TestApplications_Secret_IsPublishedByTheCreateAlone holds the create to
// the secret GitLab answered and a read to none, even when GitLab sent one.
func TestApplications_Secret_IsPublishedByTheCreateAlone(t *testing.T) {
	var got atomic.Value
	created, err := Create(t.Context(), appClient(t, http.StatusCreated, createdBody, &got), CreateInput{GroupID: "7", Name: "CI", RedirectURI: "https://ci.example/cb", Scopes: "api"})
	if err != nil || created.Secret != "gloas-secret" || created.ApplicationID != "abc123" {
		t.Errorf("create answered %+v, %v; want the secret", created, err)
	}
	read, err := Get(t.Context(), appClient(t, http.StatusOK, createdBody, &got), GetInput{GroupID: "7", ApplicationID: 3})
	if err != nil || read.Secret != "" {
		t.Errorf("get answered %+v, %v; want no secret", read, err)
	}
	listed, err := List(t.Context(), appClient(t, http.StatusOK, "["+createdBody+"]", &got), ListInput{GroupID: "7"})
	if err != nil || len(listed.Applications) != 1 || listed.Applications[0].Secret != "" {
		t.Errorf("list answered %+v, %v; want no secret", listed, err)
	}
}

// TestApplications_InvalidInput_IsRefusedBeforeAnyRequest holds every
// refusal the handlers make themselves to sending nothing.
func TestApplications_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
		want string
	}{
		{name: "list without a group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := List(ctx, c, ListInput{})
			return err
		}, want: paramGroupID},
		{name: "get without an application", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Get(ctx, c, GetInput{GroupID: "7"})
			return err
		}, want: paramAppID},
		{name: "create without a group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{Name: "CI", RedirectURI: "https://ci.example/cb", Scopes: "api"})
			return err
		}, want: paramGroupID},
		{name: "create without scopes", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{GroupID: "7", Name: "CI", RedirectURI: "https://ci.example/cb"})
			return err
		}, want: "scopes"},
		{name: "create without a redirect", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{GroupID: "7", Name: "CI", Scopes: "api"})
			return err
		}, want: "redirect_uri"},
		// Three blank fields name the first one every time, because the
		// handler checks them in a fixed order. The quotes keep "name" from
		// matching the words "parameter name" every refusal carries.
		{name: "create without any required field", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{GroupID: "7"})
			return err
		}, want: "'name'"},
		{name: "update without an application", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Update(ctx, c, UpdateInput{GroupID: "7", Name: "CI"})
			return err
		}, want: paramAppID},
		{name: "update that changes nothing", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Update(ctx, c, UpdateInput{GroupID: "7", ApplicationID: 3, Name: " "})
			return err
		}, want: "name or scopes"},
		{name: "delete without a group", call: func(ctx context.Context, c *gitlab.Client) error {
			return Delete(ctx, c, GetInput{ApplicationID: 3})
		}, want: paramGroupID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, http.StatusOK, appBody)
			}))
			if err := tt.call(t.Context(), client); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
			if requests.Load() != 0 {
				t.Errorf("sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestApplications_Refusals_CarryTheHint holds each refusal to its hint: the
// identifiers on every application request, the fields on an invalid create,
// and the Owner role only where GitLab's answer leaves a missing permission
// open, never after a 404 or a 400. A 401 GitLab said was about the token gets
// no hint at all.
func TestApplications_Refusals_CarryTheHint(t *testing.T) {
	const (
		notFound     = `{"message":"404 Not found"}`
		forbidden    = `{"message":"403 Forbidden"}`
		invalidToken = `{"error":"invalid_token","error_description":"Token is expired."}`
	)
	get := func(ctx context.Context, c *gitlab.Client) error {
		_, err := Get(ctx, c, GetInput{GroupID: "7", ApplicationID: 3})
		return err
	}
	create := func(ctx context.Context, c *gitlab.Client) error {
		_, err := Create(ctx, c, CreateInput{GroupID: "7", Name: "CI", RedirectURI: "x", Scopes: "api"})
		return err
	}
	tests := []struct {
		name      string
		status    int
		body      string
		call      func(context.Context, *gitlab.Client) error
		want      string
		wantOwner bool
	}{
		{name: "get missing", status: http.StatusNotFound, body: notFound, call: get, want: "group.application_list"},
		{name: "get forbidden", status: http.StatusForbidden, body: forbidden, call: get, want: "Owner role", wantOwner: true},
		{name: "get rate limited", status: http.StatusTooManyRequests, body: `{"message":"Retry later"}`, call: get, want: "before retrying ({message: Retry later}): GET"},
		{name: "get rejected token", status: http.StatusUnauthorized, body: invalidToken, call: get, want: "GitLab rejected the token"},
		{name: "list forbidden", status: http.StatusForbidden, body: forbidden, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := List(ctx, c, ListInput{GroupID: "7"})
			return err
		}, want: "Owner role", wantOwner: true},
		{name: "update forbidden", status: http.StatusForbidden, body: forbidden, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Update(ctx, c, UpdateInput{GroupID: "7", ApplicationID: 3, Name: "CI"})
			return err
		}, want: "Owner role", wantOwner: true},
		{name: "delete missing", status: http.StatusNotFound, body: notFound, call: func(ctx context.Context, c *gitlab.Client) error {
			return Delete(ctx, c, GetInput{GroupID: "7", ApplicationID: 3})
		}, want: "group.application_list"},
		{name: "create invalid", status: http.StatusBadRequest, body: `{"message":"redirect_uri is invalid"}`, call: create, want: "absolute URL"},
		{name: "create forbidden", status: http.StatusForbidden, body: forbidden, call: create, want: "Owner role", wantOwner: true},
		{name: "create rejected token", status: http.StatusUnauthorized, body: invalidToken, call: create, want: "create"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			err := tt.call(t.Context(), appClient(t, tt.status, tt.body, &got))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
			if got := strings.Contains(err.Error(), "Owner role"); got != tt.wantOwner {
				t.Errorf("error = %v, names the Owner role: %v, want %v", err, got, tt.wantOwner)
			}
		})
	}
}

// TestApplications_CarryTheCallersContext holds each kind of request to the
// handler's context.
func TestApplications_CarryTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
	}{
		{name: "list", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := List(ctx, c, ListInput{GroupID: "7"})
			return err
		}},
		{name: "create", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{GroupID: "7", Name: "CI", RedirectURI: "https://ci.example/cb", Scopes: "api"})
			return err
		}},
		{name: "delete", call: func(ctx context.Context, c *gitlab.Client) error {
			return Delete(ctx, c, GetInput{GroupID: "7", ApplicationID: 3})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, appBody)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
		t.Run(tt.name+" after the context ended", func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if err := tt.call(testutil.CancelledCtx(t), client); err == nil || err.Error() != context.Canceled.Error() {
				t.Errorf("error = %v, want %q alone", err, context.Canceled)
			}
		})
	}
}

// TestActionSpecs_GetMissing_AnswersTheApplicationNotFound holds the get
// action to answering GitLab's 404 with an output naming the application, and
// what to verify, rather than with an error.
func TestActionSpecs_GetMissing_AnswersTheApplicationNotFound(t *testing.T) {
	var got atomic.Value
	for _, spec := range ActionSpecs(appClient(t, http.StatusNotFound, `{"message":"404 Not found"}`, &got)) {
		if spec.Name != nameGet {
			continue
		}
		out, err := spec.Route.Handler(t.Context(), map[string]any{paramGroupID: "acme", paramAppID: 3})
		if err != nil {
			t.Fatalf("Handler() error = %v, want the not-found output", err)
		}
		missing, ok := out.(toolutil.NamedNotFound)
		if !ok || missing.Resource != "Group Application" || missing.Identifier != "group_id acme, application_id 3" || !slices.Equal(missing.Hints, []string{hintApplication}) {
			t.Errorf("Handler() = %#v, want the application named with its hint", out)
		}
		return
	}
	t.Fatalf("no spec is named %s", nameGet)
}

// TestActionSpecs_EveryAction_DeclaresItsMetadata holds the five specs to
// their names, to an individual tool and the owner of their own, and to a
// usage naming who may call them, aliases, related actions and a description
// each, with the delete alone destructive.
func TestActionSpecs_EveryAction_DeclaresItsMetadata(t *testing.T) {
	wantTools := map[string]string{nameList: toolList, nameGet: toolGet, nameCreate: toolCreate, nameUpdate: toolUpdate, nameDelete: toolDelete}
	specs := ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t)))
	if len(specs) != len(wantTools) {
		t.Fatalf("len(ActionSpecs()) = %d, want %d", len(specs), len(wantTools))
	}
	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			if want := wantTools[spec.Name]; want == "" || spec.IndividualTool.Name != want {
				t.Errorf("individual tool = %q, want %q", spec.IndividualTool.Name, want)
			}
			if spec.OwnerPackage != ownerPackage || spec.Destructive != (spec.Name == nameDelete) {
				t.Errorf("owner = %q, destructive = %t, want %q and the delete alone destructive", spec.OwnerPackage, spec.Destructive, ownerPackage)
			}
			if !strings.HasSuffix(spec.Usage, ownerNote) || spec.IndividualTool.Description == "" {
				t.Errorf("usage = %q, description = %q, want both, the usage naming the Owner role", spec.Usage, spec.IndividualTool.Description)
			}
			if len(spec.Aliases) < 2 || spec.Aliases[0] != spec.IndividualTool.Name || len(spec.RelatedActions) == 0 {
				t.Errorf("aliases = %q, related = %q, want the tool's name first and at least one of each", spec.Aliases, spec.RelatedActions)
			}
		})
	}
}

// TestFormatMarkdown covers the card with and without a secret and the
// table with its escaping and its empty page.
func TestFormatMarkdown(t *testing.T) {
	app := Output{ID: 3, ApplicationID: "abc123", ApplicationName: "C|I", CallbackURL: "https://ci.example/cb", Scopes: []string{"api"}}
	created := app
	created.Secret = "gloas-secret"
	cases := map[string]struct {
		text    string
		want    []string
		notWant string
	}{
		"read card":    {text: FormatOutputMarkdown(app), want: []string{"Group Application", "abc123", actionUpdate}, notWant: "gloas"},
		"created card": {text: FormatOutputMarkdown(created), want: []string{"gloas-secret"}},
		"table":        {text: FormatListMarkdown(ListOutput{Applications: []Output{app}}), want: []string{"Group Applications", "C&#124;I", actionGet}},
		"empty":        {text: FormatListMarkdown(ListOutput{}), want: []string{"No group applications"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			for _, want := range tc.want {
				t.Run(want, func(t *testing.T) {
					if !strings.Contains(tc.text, want) {
						t.Errorf("%s lacks %q:\n%s", name, want, tc.text)
					}
				})
			}
			if tc.notWant != "" && strings.Contains(tc.text, tc.notWant) {
				t.Errorf("%s carries %q:\n%s", name, tc.notWant, tc.text)
			}
		})
	}
}
