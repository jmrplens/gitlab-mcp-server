// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// resource_tokens_test.go covers the four credentials inventory handlers
// client-go does not model: the listing of a group's resource access tokens
// with its filters, their revocation and rotation, and the rotation of an
// enterprise user's personal access token, with the refusals before any
// request, the hints GitLab's refusals carry, the context each request
// carries and the renderings, the rotated token among them.
package groupcredentials

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// resourceTokenBody is one API::Entities::ResourceAccessToken.
const resourceTokenBody = `{"id":11,"name":"ci bot","description":"","scopes":["api"],"active":true,"revoked":false,"user_id":90,` +
	`"access_level":40,"role":"Maintainer","resource_type":"project","resource_id":5,"created_at":"2026-11-01T10:00:00Z","expires_at":"2027-01-01","last_used_at":null}`

// rotatedTokenBody is the answer of a rotation, the token included.
const rotatedTokenBody = `{"id":12,"name":"ci bot","scopes":["api"],"active":true,"user_id":90,"expires_at":"2027-02-01","token":"glpat-new-secret"}`

// credentialRequest is what one request carried.
type credentialRequest struct {
	method, path, query, body string
}

// credentialClient answers every request with status and body and stores
// what the request carried.
func credentialClient(t *testing.T, status int, body string, got *atomic.Value) *gitlab.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		got.Store(credentialRequest{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: string(sent)})
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
}

// TestListResourceTokens_Filters_SendTheQueryAndPublishTheTokens holds the
// listing to its route, every filter and the page it offers in the query,
// and the tokens answered.
func TestListResourceTokens_Filters_SendTheQueryAndPublishTheTokens(t *testing.T) {
	var got atomic.Value
	revoked := false
	out, err := ListResourceTokens(t.Context(), credentialClient(t, http.StatusOK, "["+resourceTokenBody+"]", &got), ListResourceTokensInput{
		GroupID: "acme", Search: "bot", State: "active", Revoked: &revoked,
		CreatedAfter: "2026-01-01T00:00:00Z", CreatedBefore: "2026-06-01T00:00:00Z",
		LastUsedAfter: "2026-02-01T00:00:00Z", LastUsedBefore: "2026-07-01T00:00:00Z",
		ExpiresAfter: "2026-12-01", ExpiresBefore: "2027-06-01", Sort: "created_desc", Page: 2, PerPage: 50,
	})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	sent := got.Load().(credentialRequest)
	if sent.method != http.MethodGet || sent.path != "/api/v4/groups/acme/manage/resource_access_tokens" {
		t.Errorf("request = %+v", sent)
	}
	for _, want := range []string{
		"search=bot", "state=active", "revoked=false", "created_after=2026-01-01", "created_before=2026-06-01",
		"last_used_after=2026-02-01", "last_used_before=2026-07-01", "expires_after=2026-12-01",
		"expires_before=2027-06-01", "sort=created_desc", "page=2", "per_page=50",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(sent.query, want) {
				t.Errorf("query %q lacks %q", sent.query, want)
			}
		})
	}
	if len(out.Tokens) != 1 || out.Tokens[0].AccessLevel != 40 || out.Tokens[0].Role != "Maintainer" || out.Tokens[0].ResourceType != "project" || out.Tokens[0].ExpiresAt != "2027-01-01" || out.Tokens[0].Token != "" {
		t.Errorf("tokens = %+v", out.Tokens)
	}
}

// TestListResourceTokens_TokenInAnswer_IsNeverPublished holds a listing
// whose answer carries a token to an output, structured and Markdown, that
// holds none: the rotation is the only action that echoes a token.
func TestListResourceTokens_TokenInAnswer_IsNeverPublished(t *testing.T) {
	var got atomic.Value
	leaking := `[{"id":11,"name":"ci bot","scopes":["api"],"active":true,"user_id":90,"token":"glpat-listed-secret"}]`
	out, err := ListResourceTokens(t.Context(), credentialClient(t, http.StatusOK, leaking, &got), ListResourceTokensInput{GroupID: "acme"})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if len(out.Tokens) != 1 || out.Tokens[0].ID != 11 {
		t.Fatalf("tokens = %+v, want the one row", out.Tokens)
	}
	if out.Tokens[0].Token != "" {
		t.Errorf("listed row publishes token %q, want none", out.Tokens[0].Token)
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.Contains(string(encoded), "glpat-listed-secret") {
		t.Errorf("structured output carries the token: %s", encoded)
	}
	if md := FormatResourceTokenListMarkdown(out); strings.Contains(md, "glpat-listed-secret") {
		t.Errorf("Markdown carries the token:\n%s", md)
	}
}

// TestResourceTokens_Writes_SendTheRouteAndBody holds the revocation and
// both rotations to their route and body, and the rotations to the new
// token they answer.
func TestResourceTokens_Writes_SendTheRouteAndBody(t *testing.T) {
	tests := []struct {
		name      string
		call      func(context.Context, *gitlab.Client) (string, error)
		method    string
		path      string
		body      string
		wantToken string
	}{
		{name: "revoke", call: func(ctx context.Context, c *gitlab.Client) (string, error) {
			return "", RevokeResourceToken(ctx, c, ResourceTokenInput{GroupID: "acme", TokenID: 11})
		}, method: http.MethodDelete, path: "/api/v4/groups/acme/manage/resource_access_tokens/11"},
		{name: "rotate a resource token", call: func(ctx context.Context, c *gitlab.Client) (string, error) {
			out, err := RotateResourceToken(ctx, c, RotateTokenInput{GroupID: "acme", TokenID: 11, ExpiresAt: "2027-02-01"})
			return out.Token, err
		}, method: http.MethodPost, path: "/api/v4/groups/acme/manage/resource_access_tokens/11/rotate", body: `{"expires_at":"2027-02-01"}`, wantToken: "glpat-new-secret"},
		{name: "rotate a personal token", call: func(ctx context.Context, c *gitlab.Client) (string, error) {
			out, err := RotatePersonalToken(ctx, c, RotateTokenInput{GroupID: "acme", TokenID: 3})
			return out.Token, err
		}, method: http.MethodPost, path: "/api/v4/groups/acme/manage/personal_access_tokens/3/rotate", body: `{}`, wantToken: "glpat-new-secret"},
		{name: "rotate a personal token with an expiry", call: func(ctx context.Context, c *gitlab.Client) (string, error) {
			out, err := RotatePersonalToken(ctx, c, RotateTokenInput{GroupID: "acme", TokenID: 3, ExpiresAt: "2027-03-01"})
			return out.Token, err
		}, method: http.MethodPost, path: "/api/v4/groups/acme/manage/personal_access_tokens/3/rotate", body: `{"expires_at":"2027-03-01"}`, wantToken: "glpat-new-secret"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			status := http.StatusOK
			if tt.wantToken == "" {
				status = http.StatusNoContent
			}
			token, err := tt.call(t.Context(), credentialClient(t, status, rotatedTokenBody, &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if sent := got.Load().(credentialRequest); sent.method != tt.method || sent.path != tt.path || strings.TrimSpace(sent.body) != tt.body {
				t.Errorf("request = %+v, want %s %s %s", sent, tt.method, tt.path, tt.body)
			}
			if token != tt.wantToken {
				t.Errorf("token = %q, want %q", token, tt.wantToken)
			}
		})
	}
}

// TestResourceTokens_InvalidInput_IsRefusedBeforeAnyRequest holds every
// refusal the handlers make themselves to sending nothing.
func TestResourceTokens_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name string
		// ended runs the call under a context already cancelled.
		ended bool
		call  func(context.Context, *gitlab.Client) error
		want  string
	}{
		{name: "list without a group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListResourceTokens(ctx, c, ListResourceTokensInput{})
			return err
		}, want: paramGroupID},
		{name: "list with a time that does not parse", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListResourceTokens(ctx, c, ListResourceTokensInput{GroupID: "acme", LastUsedBefore: "yesterday"})
			return err
		}, want: "last_used_before"},
		{name: "list with a date that does not parse", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListResourceTokens(ctx, c, ListResourceTokensInput{GroupID: "acme", ExpiresAfter: "soon"})
			return err
		}, want: opListResourceTokens + ": expires_after"},
		{name: "revoke without a token", call: func(ctx context.Context, c *gitlab.Client) error {
			return RevokeResourceToken(ctx, c, ResourceTokenInput{GroupID: "acme"})
		}, want: paramTokenID},
		{name: "rotate with an expiry that does not parse", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RotatePersonalToken(ctx, c, RotateTokenInput{GroupID: "acme", TokenID: 3, ExpiresAt: "next week"})
			return err
		}, want: opRotatePAT + ": expires_at"},
		{name: "rotate a resource token without a group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RotateResourceToken(ctx, c, RotateTokenInput{TokenID: 3})
			return err
		}, want: opRotateResourceToken + ": " + paramGroupID},
		{name: "rotate a resource token without a token", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RotateResourceToken(ctx, c, RotateTokenInput{GroupID: "acme", TokenID: 0})
			return err
		}, want: opRotateResourceToken + ": " + paramTokenID},
		{name: "rotate a personal token without a group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RotatePersonalToken(ctx, c, RotateTokenInput{TokenID: 3})
			return err
		}, want: opRotatePAT + ": " + paramGroupID},
		{name: "rotate a personal token with a negative token", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RotatePersonalToken(ctx, c, RotateTokenInput{GroupID: "acme", TokenID: -1})
			return err
		}, want: opRotatePAT + ": " + paramTokenID},
		{name: "list after the call ended", ended: true, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListResourceTokens(ctx, c, ListResourceTokensInput{GroupID: "acme"})
			return err
		}, want: context.Canceled.Error()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))
			ctx := t.Context()
			if tt.ended {
				ended, cancel := context.WithCancel(ctx)
				cancel()
				ctx = ended
			}
			if err := tt.call(ctx, client); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
			if requests.Load() != 0 {
				t.Errorf("sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestResourceTokens_GitLabComNotFound_NamesWhatToVerify holds the 404 a
// session sees, which comes from GitLab.com since the catalog withholds these
// actions from a self-managed instance, to a hint that sends the caller to
// verify the group or token it named, and still says the inventory is
// GitLab.com's alone.
func TestResourceTokens_GitLabComNotFound_NamesWhatToVerify(t *testing.T) {
	tests := []struct {
		name   string
		call   func(context.Context, *gitlab.Client) error
		verify string
	}{
		{name: "list", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListResourceTokens(ctx, c, ListResourceTokensInput{GroupID: "acme"})
			return err
		}, verify: "verify group_id with group.get"},
		{name: "revoke", call: func(ctx context.Context, c *gitlab.Client) error {
			return RevokeResourceToken(ctx, c, ResourceTokenInput{GroupID: "acme", TokenID: 1})
		}, verify: "verify token_id with group.credential_list_resource_tokens"},
		{name: "rotate a resource token", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RotateResourceToken(ctx, c, RotateTokenInput{GroupID: "acme", TokenID: 1})
			return err
		}, verify: "verify token_id with group.credential_list_resource_tokens"},
		{name: "rotate a personal token", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RotatePersonalToken(ctx, c, RotateTokenInput{GroupID: "acme", TokenID: 1})
			return err
		}, verify: "verify token_id with group.credential_list_pats"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			err := tt.call(t.Context(), credentialClient(t, http.StatusNotFound, `{"message":"404 Group Not Found"}`, &got))
			if err == nil {
				t.Fatal("a 404 was answered without an error")
			}
			msg := err.Error()
			for _, want := range []string{tt.verify, "GitLab.com only"} {
				if !strings.Contains(msg, want) {
					t.Errorf("error = %v, want it to name %q", err, want)
				}
			}
			if strings.Contains(msg, "self-managed") {
				t.Errorf("error = %v, names a self-managed instance no session of these actions talks to", err)
			}
		})
	}
}

// TestResourceTokens_Refusals_NameTheLicenseAndRoleOnlyForAPermissionRefusal
// holds the license and role clause to an answer that leaves a missing
// permission open: a 403 and a 401 that carries no RFC 6750 error code carry
// it, since GitLab refuses a missing permission with 401 at a family of REST
// routes, while a 404, a 401 GitLab said was about the token, a 403 that
// refuses the account itself and a conflict do not. On a route that names a
// token a 403 is also GitLab's answer to the group's owner for a token the
// inventory does not hold, so there the hint names that cause first.
func TestResourceTokens_Refusals_NameTheLicenseAndRoleOnlyForAPermissionRefusal(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      string
		wantRole  bool
		wantToken bool
	}{
		{name: "forbidden", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, wantRole: true, wantToken: true},
		{name: "forbidden for the account", status: http.StatusForbidden, body: `{"message":"403 Forbidden - Your account has been blocked."}`},
		{name: "unauthorized without a token error", status: http.StatusUnauthorized, body: `{"message":"401 Unauthorized"}`, wantRole: true},
		{name: "not found", status: http.StatusNotFound, body: `{"error":"404 Not Found"}`},
		{name: "rejected token", status: http.StatusUnauthorized, body: `{"error":"invalid_token","error_description":"Token is expired."}`},
		{name: "conflict", status: http.StatusConflict, body: `{"message":"409 Conflict"}`},
	}
	calls := map[string]struct {
		call func(context.Context, *gitlab.Client) error
		// ownerHint is the second meaning the route's 403 has, empty for the
		// listing, whose 403 means a missing permission alone.
		ownerHint string
	}{
		"list": {call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListResourceTokens(ctx, c, ListResourceTokensInput{GroupID: "acme"})
			return err
		}},
		"revoke": {call: func(ctx context.Context, c *gitlab.Client) error {
			return RevokeResourceToken(ctx, c, ResourceTokenInput{GroupID: "acme", TokenID: 1})
		}, ownerHint: resourceTokenOwnerHint},
		"rotate": {call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RotateResourceToken(ctx, c, RotateTokenInput{GroupID: "acme", TokenID: 1})
			return err
		}, ownerHint: resourceTokenOwnerHint},
		"rotate PAT": {call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RotatePersonalToken(ctx, c, RotateTokenInput{GroupID: "acme", TokenID: 1})
			return err
		}, ownerHint: personalTokenOwnerHint},
	}
	for _, tt := range tests {
		for action, route := range calls {
			t.Run(tt.name+"/"+action, func(t *testing.T) {
				var got atomic.Value
				err := route.call(t.Context(), credentialClient(t, tt.status, tt.body, &got))
				if err == nil {
					t.Fatal("error = nil, want GitLab's refusal")
				}
				msg := err.Error()
				if named := strings.Contains(msg, inventoryPermissionHint); named != tt.wantRole {
					t.Errorf("error = %v, names the license and role: %v, want %v", err, named, tt.wantRole)
				}
				wantToken := tt.wantToken && route.ownerHint != ""
				if named := strings.Contains(msg, "even to the group's owner"); named != wantToken {
					t.Errorf("error = %v, names the token GitLab refuses to touch: %v, want %v", err, named, wantToken)
				}
				if wantToken && !strings.Contains(msg, route.ownerHint) {
					t.Errorf("error = %v, want the hint %q", err, route.ownerHint)
				}
			})
		}
	}
}

// TestResourceTokens_RequestCannotBeBuilt_IsRefusedBeforeGitLabIsAsked
// holds the three handlers that build their own request to the construction
// error, returned before anything is sent. No input reaches it, since every
// path escapes the group it names and the query and body always encode, so
// the construction is replaced for the test, which therefore runs alone.
func TestResourceTokens_RequestCannotBeBuilt_IsRefusedBeforeGitLabIsAsked(t *testing.T) {
	original := newInventoryRequest
	newInventoryRequest = func(*gl.Client, string, string, any, []gl.RequestOptionFunc) (*retryablehttp.Request, error) {
		return nil, errors.New("malformed request path")
	}
	t.Cleanup(func() { newInventoryRequest = original })

	calls := map[string]func(context.Context, *gitlab.Client) error{
		"list": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListResourceTokens(ctx, c, ListResourceTokensInput{GroupID: "acme"})
			return err
		},
		"revoke": func(ctx context.Context, c *gitlab.Client) error {
			return RevokeResourceToken(ctx, c, ResourceTokenInput{GroupID: "acme", TokenID: 1})
		},
		"rotate": func(ctx context.Context, c *gitlab.Client) error {
			_, err := RotateResourceToken(ctx, c, RotateTokenInput{GroupID: "acme", TokenID: 1})
			return err
		},
	}
	for action, call := range calls {
		t.Run(action, func(t *testing.T) {
			err := call(t.Context(), testutil.NewTestClient(t, testutil.ForbiddenHandler(t)))
			if err == nil || !strings.Contains(err.Error(), "malformed request path") {
				t.Errorf("error = %v, want the construction error", err)
			}
		})
	}
}

// TestRotatePersonalToken_MarksTheAnswerPersonal holds a personal token's
// rotation to the mark its card reads, and a resource token's to none.
func TestRotatePersonalToken_MarksTheAnswerPersonal(t *testing.T) {
	var got atomic.Value
	personal, err := RotatePersonalToken(t.Context(), credentialClient(t, http.StatusOK, rotatedTokenBody, &got), RotateTokenInput{GroupID: "acme", TokenID: 3})
	if err != nil || !personal.Personal {
		t.Errorf("personal rotation = %+v, %v; want it marked personal", personal, err)
	}
	resource, err := RotateResourceToken(t.Context(), credentialClient(t, http.StatusOK, rotatedTokenBody, &got), RotateTokenInput{GroupID: "acme", TokenID: 3})
	if err != nil || resource.Personal {
		t.Errorf("resource rotation = %+v, %v; want it not marked personal", resource, err)
	}
}

// TestResourceTokens_CarryTheCallersContext holds each kind of request to
// the handler's context.
func TestResourceTokens_CarryTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
	}{
		{name: "list", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListResourceTokens(ctx, c, ListResourceTokensInput{GroupID: "acme"})
			return err
		}},
		{name: "revoke", call: func(ctx context.Context, c *gitlab.Client) error {
			return RevokeResourceToken(ctx, c, ResourceTokenInput{GroupID: "acme", TokenID: 1})
		}},
		{name: "rotate", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RotateResourceToken(ctx, c, RotateTokenInput{GroupID: "acme", TokenID: 1})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestFormatResourceTokenMarkdown covers the card with and without a
// rotated token, and the table with its escaping and its empty page.
func TestFormatResourceTokenMarkdown(t *testing.T) {
	listed := ResourceTokenOutput{ID: 11, Name: "ci|bot", ResourceType: "project", ResourceID: 5, AccessLevel: 40, Active: true}
	rotated := listed
	rotated.Token = "glpat-new-secret"
	personal := ResourceTokenOutput{ID: 3, Name: "laptop", Active: true, Token: "glpat-new-secret", Personal: true}
	unnumbered := ResourceTokenOutput{ID: 13, Name: "deploy bot", ResourceType: "group", Active: true}
	cases := map[string]struct {
		text    string
		want    []string
		notWant string
	}{
		"resource without an ID": {text: FormatResourceTokenMarkdown(unnumbered), want: []string{"- **Resource**: group\n"}, notWant: "group 0"},
		"listed card":            {text: FormatResourceTokenMarkdown(listed), want: []string{"Access Token", "project 5", actionListResourceTokens}, notWant: "glpat"},
		"rotated card":           {text: FormatResourceTokenMarkdown(rotated), want: []string{"glpat-new-secret", actionListResourceTokens}, notWant: actionListPATs},
		"rotated personal":       {text: FormatResourceTokenMarkdown(personal), want: []string{"glpat-new-secret", actionListPATs}, notWant: actionListResourceTokens},
		"table":                  {text: FormatResourceTokenListMarkdown(ResourceTokenListOutput{Tokens: []ResourceTokenOutput{listed}}), want: []string{"ci&#124;bot", "project 5", actionRotateResourceToken}},
		"empty":                  {text: FormatResourceTokenListMarkdown(ResourceTokenListOutput{}), want: []string{"No group or project access tokens"}},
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
