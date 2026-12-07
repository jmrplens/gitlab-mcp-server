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

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// resourceTokenBody is one API::Entities::ResourceAccessToken.
const resourceTokenBody = `{"id":11,"name":"ci bot","description":"","scopes":["api"],"active":true,"revoked":false,"user_id":90,` +
	`"access_level":40,"resource_type":"project","resource_id":5,"created_at":"2026-11-01T10:00:00Z","expires_at":"2027-01-01","last_used_at":null}`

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
// listing to its route, its filters in the query and the tokens answered.
func TestListResourceTokens_Filters_SendTheQueryAndPublishTheTokens(t *testing.T) {
	var got atomic.Value
	revoked := false
	out, err := ListResourceTokens(t.Context(), credentialClient(t, http.StatusOK, "["+resourceTokenBody+"]", &got), ListResourceTokensInput{
		GroupID: "acme", Search: "bot", State: "active", Revoked: &revoked, ExpiresBefore: "2027-06-01",
		CreatedAfter: "2026-01-01T00:00:00Z", Sort: "created_desc",
	})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	sent := got.Load().(credentialRequest)
	if sent.method != http.MethodGet || sent.path != "/api/v4/groups/acme/manage/resource_access_tokens" {
		t.Errorf("request = %+v", sent)
	}
	for _, want := range []string{"search=bot", "state=active", "revoked=false", "expires_before=2027-06-01", "created_after=2026-01-01", "sort=created_desc"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(sent.query, want) {
				t.Errorf("query %q lacks %q", sent.query, want)
			}
		})
	}
	if len(out.Tokens) != 1 || out.Tokens[0].AccessLevel != 40 || out.Tokens[0].ResourceType != "project" || out.Tokens[0].ExpiresAt != "2027-01-01" || out.Tokens[0].Token != "" {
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
		call func(context.Context, *gitlab.Client) error
		want string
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, http.StatusOK, `[]`)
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

// TestResourceTokens_SelfManaged_RefusalNamesGitLabCom holds the 404 a
// self-managed instance answers to the hint naming GitLab.com.
func TestResourceTokens_SelfManaged_RefusalNamesGitLabCom(t *testing.T) {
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
		{name: "rotate a personal token", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RotatePersonalToken(ctx, c, RotateTokenInput{GroupID: "acme", TokenID: 1})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			err := tt.call(t.Context(), credentialClient(t, http.StatusNotFound, `{"error":"404 Not Found"}`, &got))
			if err == nil || !strings.Contains(err.Error(), "GitLab.com only") {
				t.Errorf("error = %v, want the GitLab.com hint", err)
			}
		})
	}
}

// TestResourceTokens_Refusals_NameTheLicenseAndRoleOnlyForAPermissionRefusal
// holds the license and role clause to an answer that leaves a missing
// permission open: a 403 and a 401 that carries no RFC 6750 error code carry
// it, since GitLab refuses a missing permission with 401 at a family of REST
// routes, while a 404, a 401 GitLab said was about the token and a conflict
// do not.
func TestResourceTokens_Refusals_NameTheLicenseAndRoleOnlyForAPermissionRefusal(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      string
		wantOwner bool
	}{
		{name: "forbidden", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, wantOwner: true},
		{name: "unauthorized without a token error", status: http.StatusUnauthorized, body: `{"message":"401 Unauthorized"}`, wantOwner: true},
		{name: "not found", status: http.StatusNotFound, body: `{"error":"404 Not Found"}`},
		{name: "rejected token", status: http.StatusUnauthorized, body: `{"error":"invalid_token","error_description":"Token is expired."}`},
		{name: "conflict", status: http.StatusConflict, body: `{"message":"409 Conflict"}`},
	}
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
	for _, tt := range tests {
		for action, call := range calls {
			t.Run(tt.name+"/"+action, func(t *testing.T) {
				var got atomic.Value
				err := call(t.Context(), credentialClient(t, tt.status, tt.body, &got))
				if err == nil {
					t.Fatal("error = nil, want GitLab's refusal")
				}
				if named := strings.Contains(err.Error(), inventoryPermissionHint); named != tt.wantOwner {
					t.Errorf("error = %v, names the license and role: %v, want %v", err, named, tt.wantOwner)
				}
			})
		}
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
	cases := map[string]struct {
		text    string
		want    []string
		notWant string
	}{
		"listed card":      {text: FormatResourceTokenMarkdown(listed), want: []string{"Access Token", "project 5", actionListResourceTokens}, notWant: "glpat"},
		"rotated card":     {text: FormatResourceTokenMarkdown(rotated), want: []string{"glpat-new-secret", actionListResourceTokens}, notWant: actionListPATs},
		"rotated personal": {text: FormatResourceTokenMarkdown(personal), want: []string{"glpat-new-secret", actionListPATs}, notWant: actionListResourceTokens},
		"table":            {text: FormatResourceTokenListMarkdown(ResourceTokenListOutput{Tokens: []ResourceTokenOutput{listed}}), want: []string{"ci&#124;bot", "project 5", actionRotateResourceToken}},
		"empty":            {text: FormatResourceTokenListMarkdown(ResourceTokenListOutput{}), want: []string{"No group or project access tokens"}},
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
