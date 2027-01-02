// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// token_exchange_test.go covers the exchange of the request's credential for
// a short-lived JWT, POST /token_exchange: the body it sends and what it
// leaves out, every field it publishes, the refusals before any request and
// the hints a GitLab refusal carries, the context the request carries, the
// card it renders and the tier its spec declares.
package accesstokens

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// tokenExchangeJSON is the API::Entities::Authn::TokenExchange GitLab answers.
const tokenExchangeJSON = `{"access_token":"eyJhbGciOi.jwt","issued_token_type":"urn:ietf:params:oauth:token-type:jwt",` +
	`"token_type":"Bearer","expires_in":600,"scope":"read write","token":"eyJhbGciOi.jwt"}`

// TestTokenExchange_SendsThePostAndPublishesTheToken holds the exchange to its
// route, to a body naming exactly what the caller set, and to every field of
// the entity.
func TestTokenExchange_SendsThePostAndPublishesTheToken(t *testing.T) {
	tests := []struct {
		name     string
		input    TokenExchangeInput
		wantBody map[string]any
	}{
		{
			name: "audience alone", input: TokenExchangeInput{Audience: " gitlab-artifact-registry "},
			wantBody: map[string]any{"audience": "gitlab-artifact-registry"},
		},
		{
			name: "every field", input: TokenExchangeInput{
				Audience: "gitlab-repositories", ExpiresIn: 600, OrganizationID: 2, Resource: "gid://gitlab/Project/1", Scope: "read write",
			},
			wantBody: map[string]any{
				"audience": "gitlab-repositories", "expires_in": float64(600), "organization_id": float64(2),
				"resource": "gid://gitlab/Project/1", "scope": "read write",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotMethod, gotPath string
			var gotBody map[string]any
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod, gotPath = r.Method, r.URL.Path
				raw, _ := io.ReadAll(r.Body)
				if err := json.Unmarshal(raw, &gotBody); err != nil {
					t.Errorf("decode body %q: %v", raw, err)
				}
				testutil.RespondJSON(w, http.StatusCreated, tokenExchangeJSON)
			}))
			out, err := TokenExchange(t.Context(), client, tt.input)
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if gotMethod != http.MethodPost || gotPath != "/api/v4/token_exchange" {
				t.Errorf("request = %s %s, want POST /api/v4/token_exchange", gotMethod, gotPath)
			}
			if !reflect.DeepEqual(gotBody, tt.wantBody) {
				t.Errorf("body = %v, want %v", gotBody, tt.wantBody)
			}
			want := TokenExchangeOutput{
				AccessToken: "eyJhbGciOi.jwt", IssuedTokenType: "urn:ietf:params:oauth:token-type:jwt",
				TokenType: "Bearer", ExpiresIn: 600, Scope: "read write", Token: "eyJhbGciOi.jwt",
			}
			if !reflect.DeepEqual(out, want) {
				t.Errorf("output = %+v, want %+v", out, want)
			}
		})
	}
}

// TestTokenExchange_Errors covers the refusals: a blank audience and a
// lifetime out of range before any request, each status the route documents
// with its own hint, a request that could not be built, and a context already
// ended, which sends nothing and answers the context's error alone.
func TestTokenExchange_Errors(t *testing.T) {
	tests := []struct {
		name     string
		input    TokenExchangeInput
		status   int
		body     string
		wantText string
		notText  string
	}{
		{name: "blank audience", input: TokenExchangeInput{Audience: "  "}, wantText: "audience"},
		{name: "negative lifetime", input: TokenExchangeInput{Audience: "a", ExpiresIn: -1}, wantText: "expires_in must be from 1 to 43200"},
		{name: "lifetime too long", input: TokenExchangeInput{Audience: "a", ExpiresIn: 43201}, wantText: "expires_in must be from 1 to 43200"},
		{name: "bad request", input: TokenExchangeInput{Audience: "nope"}, status: http.StatusBadRequest, wantText: "gitlab-artifact-registry"},
		{name: "conflict", input: TokenExchangeInput{Audience: "a"}, status: http.StatusConflict, wantText: "pass organization_id"},
		{name: "not found", input: TokenExchangeInput{Audience: "a"}, status: http.StatusNotFound, wantText: "Enterprise Edition"},
		{
			name: "forbidden, credential cannot grant", input: TokenExchangeInput{Audience: "a"}, status: http.StatusForbidden,
			body: `{"message":"403 Forbidden - This credential cannot grant read access."}`, wantText: "allow every action in scope",
		},
		{
			name: "forbidden, audience needs api", input: TokenExchangeInput{Audience: "a"}, status: http.StatusForbidden,
			body: `{"message":"403 Forbidden - This audience needs a token with the api scope."}`, wantText: "allow every action in scope",
		},
		{
			name: "forbidden, job past its timeout", input: TokenExchangeInput{Audience: "a"}, status: http.StatusForbidden,
			body:     `{"message":"403 Forbidden - The job that requested this token has exceeded its timeout."}`,
			wantText: "exceeded its timeout", notText: "allow every action in scope",
		},
		{
			name: "forbidden, bots refused", input: TokenExchangeInput{Audience: "a"}, status: http.StatusForbidden,
			body:     `{"message":"403 Forbidden - This audience does not accept bots or service accounts."}`,
			wantText: "does not accept bots", notText: "allow every action in scope",
		},
		{
			// An answer with an error code is not about what the caller may
			// do, whatever words its message uses.
			name: "forbidden with an error code", input: TokenExchangeInput{Audience: "a"}, status: http.StatusForbidden,
			body:     `{"error":"restricted","message":"403 Forbidden - This credential cannot grant read access."}`,
			wantText: "cannot grant", notText: "allow every action in scope",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				body := tt.body
				if body == "" {
					body = `{"message":"refused"}`
				}
				testutil.RespondJSON(w, tt.status, body)
			}))
			_, err := TokenExchange(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.notText != "" && strings.Contains(err.Error(), tt.notText) {
				t.Errorf("error = %v, want none naming %q", err, tt.notText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("sent %d requests for an input the exchange refuses", requests.Load())
			}
		})
	}
	t.Run("request not built", func(t *testing.T) {
		client, refused := testutil.NewRefusingClient(t)
		_, err := TokenExchange(t.Context(), client, TokenExchangeInput{Audience: "a"})
		refused.AssertOnly(t, err, http.MethodPost, "/api/v4/token_exchange")
		if err == nil || !strings.HasPrefix(err.Error(), "token_exchange:") {
			t.Errorf("error = %v, want one under the exchange's own name", err)
		}
	})
	t.Run("already cancelled", func(t *testing.T) {
		var requests atomic.Int32
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			testutil.RespondJSON(w, http.StatusCreated, tokenExchangeJSON)
		}))
		if _, err := TokenExchange(testutil.CancelledCtx(t), client, TokenExchangeInput{Audience: "a"}); err == nil || err.Error() != context.Canceled.Error() {
			t.Fatalf("error = %v, want %v and nothing around it", err, context.Canceled)
		}
		if requests.Load() != 0 {
			t.Errorf("sent %d requests on a cancelled context", requests.Load())
		}
	})
}

// TestTokenExchange_CarriesTheCallersContext holds the request to the
// handler's context: a context that ends when the request arrives ends the
// call.
func TestTokenExchange_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, tokenExchangeJSON)
	})
	if _, err := TokenExchange(ctx, client, TokenExchangeInput{Audience: "gitlab-artifact-registry"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
	}
}

// TestFormatTokenExchangeMarkdown verifies the card: the token written once,
// as a secret with the hint to store it, and the lifetime in seconds.
func TestFormatTokenExchangeMarkdown(t *testing.T) {
	got := FormatTokenExchangeMarkdown(TokenExchangeOutput{
		AccessToken: "eyJ.jwt", Token: "eyJ.jwt", TokenType: "Bearer", IssuedTokenType: "urn:ietf:params:oauth:token-type:jwt", ExpiresIn: 600, Scope: "read write",
	})
	for _, want := range []string{"## Exchanged Token", "Bearer", "600 seconds", "read write", "`eyJ.jwt`"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("card lacks %q:\n%s", want, got)
			}
		})
	}
	if n := strings.Count(got, "eyJ.jwt"); n != 1 {
		t.Errorf("card writes the token %d times, want once:\n%s", n, got)
	}
	t.Run("no lifetime", func(t *testing.T) {
		if without := FormatTokenExchangeMarkdown(TokenExchangeOutput{AccessToken: "eyJ.jwt"}); strings.Contains(without, "Expires In") || !strings.Contains(without, "`eyJ.jwt`") {
			t.Errorf("card = %s, want the token and no lifetime, which a 0 would read as expired", without)
		}
	})
}

// TestTokenExchangeSpec_IsACreateOfTheEnterpriseBuild holds the spec to what
// the route needs, the Enterprise Edition build alone since GitLab checks no
// license on it, and to a create that is neither read-only nor destructive.
func TestTokenExchangeSpec_IsACreateOfTheEnterpriseBuild(t *testing.T) {
	byTool := accessTokenSpecsByTool(t, ActionSpecs(nil))
	spec, ok := byTool["gitlab_token_exchange"]
	if !ok {
		t.Fatal("no spec projects gitlab_token_exchange")
	}
	if spec.Name != "token_exchange" || spec.Edition != "" || !spec.EnterpriseBuildOnly || spec.ReadOnly || spec.Destructive {
		t.Errorf("spec = %s edition %q enterprise build %t read-only %t destructive %t, want token_exchange, Free, that build, neither", spec.Name, spec.Edition, spec.EnterpriseBuildOnly, spec.ReadOnly, spec.Destructive)
	}
	associations := byTool["gitlab_personal_access_token_self_associations"]
	if associations.Name != "token_personal_self_associations" || associations.Edition != "" || associations.EnterpriseBuildOnly || !associations.ReadOnly {
		t.Errorf("associations spec = %s edition %q read-only %t, want a Free read", associations.Name, associations.Edition, associations.ReadOnly)
	}
}
