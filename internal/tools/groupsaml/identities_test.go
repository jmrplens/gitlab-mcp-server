// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// identities_test.go covers the four SAML identity handlers of a group: the
// route, verb and body each sends, the identity it publishes, the refusals
// before any request, the hint a refusal carries, the context each request
// carries, and the two renderings.
package groupsaml

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// identityBody is one API::Entities::IdentityDetail.
const identityBody = `{"extern_uid":"jdoe@idp","user_id":7,"active":true}`

// identityRequest is what one request carried.
type identityRequest struct {
	method, path, body string
}

// identityClient answers every request with status and body and stores
// what the request carried.
func identityClient(t *testing.T, status int, body string, got *atomic.Value) *gitlab.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		got.Store(identityRequest{method: r.Method, path: r.URL.EscapedPath(), body: string(sent)})
		testutil.RespondJSON(w, status, body)
	}))
}

// TestIdentity_Routes_SendTheVerbPathAndBody holds each handler to its
// route, the external UID escaped as one segment.
func TestIdentity_Routes_SendTheVerbPathAndBody(t *testing.T) {
	tests := []struct {
		name     string
		response string
		call     func(context.Context, *gitlab.Client) error
		want     identityRequest
	}{
		{name: "list", response: "[" + identityBody + "]", call: func(ctx context.Context, c *gitlab.Client) error {
			out, err := ListIdentities(ctx, c, IdentityListInput{GroupID: "acme/sub"})
			if err == nil && (len(out.Identities) != 1 || out.Identities[0].UserID != 7) {
				err = errors.New("unexpected identities")
			}
			return err
		}, want: identityRequest{method: http.MethodGet, path: "/api/v4/groups/acme%2Fsub/saml/identities"}},
		{name: "get", response: identityBody, call: func(ctx context.Context, c *gitlab.Client) error {
			out, err := GetIdentity(ctx, c, IdentityInput{GroupID: "7", UID: "jdoe@idp/x"})
			if err == nil && (out.ExternUID != "jdoe@idp" || out.Active == nil || !*out.Active) {
				err = errors.New("unexpected identity")
			}
			return err
		}, want: identityRequest{method: http.MethodGet, path: "/api/v4/groups/7/saml/jdoe@idp%2Fx"}},
		{name: "update", response: identityBody, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateIdentity(ctx, c, IdentityUpdateInput{GroupID: "7", UID: "old", ExternUID: "new"})
			return err
		}, want: identityRequest{method: http.MethodPatch, path: "/api/v4/groups/7/saml/old", body: `{"extern_uid":"new"}`}},
		{name: "delete", response: identityBody, call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteIdentity(ctx, c, IdentityInput{GroupID: "7", UID: "old"})
		}, want: identityRequest{method: http.MethodDelete, path: "/api/v4/groups/7/saml/old"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			if err := tt.call(t.Context(), identityClient(t, http.StatusOK, tt.response, &got)); err != nil {
				t.Fatalf("error: %v", err)
			}
			if sent := got.Load().(identityRequest); sent.method != tt.want.method || sent.path != tt.want.path || strings.TrimSpace(sent.body) != tt.want.body {
				t.Errorf("request = %+v, want %+v", sent, tt.want)
			}
		})
	}
}

// TestIdentity_InvalidInput_IsRefusedBeforeAnyRequest holds every refusal
// the handlers make themselves to sending nothing.
func TestIdentity_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
		want string
	}{
		{name: "list without a group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListIdentities(ctx, c, IdentityListInput{})
			return err
		}, want: paramGroupID},
		{name: "get without a uid", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetIdentity(ctx, c, IdentityInput{GroupID: "7"})
			return err
		}, want: paramUID},
		{name: "get with a dot segment uid", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetIdentity(ctx, c, IdentityInput{GroupID: "7", UID: ".."})
			return err
		}, want: paramUID + ` has the segment ".."`},
		{name: "update with a dot segment uid", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateIdentity(ctx, c, IdentityUpdateInput{GroupID: "7", UID: ".", ExternUID: "new"})
			return err
		}, want: paramUID + ` has the segment "."`},
		{name: "update to a dot segment uid", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateIdentity(ctx, c, IdentityUpdateInput{GroupID: "7", UID: "old", ExternUID: ".."})
			return err
		}, want: paramExternUID + ` has the segment ".."`},
		{name: "delete with a dot segment uid", call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteIdentity(ctx, c, IdentityInput{GroupID: "7", UID: ".."})
		}, want: paramUID + ` has the segment ".."`},
		{name: "update without the new uid", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateIdentity(ctx, c, IdentityUpdateInput{GroupID: "7", UID: "old"})
			return err
		}, want: paramExternUID},
		{name: "delete without a group", call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteIdentity(ctx, c, IdentityInput{UID: "old"})
		}, want: paramGroupID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, http.StatusOK, identityBody)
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

// TestIdentity_Refusal_CarriesTheSAMLHint holds a refusal of each kind of
// request to the hint naming what the identities need.
func TestIdentity_Refusal_CarriesTheSAMLHint(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
	}{
		{name: "list", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListIdentities(ctx, c, IdentityListInput{GroupID: "7"})
			return err
		}},
		{name: "update", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateIdentity(ctx, c, IdentityUpdateInput{GroupID: "7", UID: "old", ExternUID: "new"})
			return err
		}},
		{name: "delete", call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteIdentity(ctx, c, IdentityInput{GroupID: "7", UID: "old"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			err := tt.call(t.Context(), identityClient(t, http.StatusNotFound, `{"message":"404 Not found"}`, &got))
			if err == nil || !strings.Contains(err.Error(), "SAML SSO configured") {
				t.Errorf("error = %v, want the SAML hint", err)
			}
		})
	}
}

// TestIdentity_CarriesTheCallersContext holds each kind of request to the
// handler's context.
func TestIdentity_CarriesTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
	}{
		{name: "list", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListIdentities(ctx, c, IdentityListInput{GroupID: "7"})
			return err
		}},
		{name: "get", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetIdentity(ctx, c, IdentityInput{GroupID: "7", UID: "old"})
			return err
		}},
		{name: "update", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateIdentity(ctx, c, IdentityUpdateInput{GroupID: "7", UID: "old", ExternUID: "new"})
			return err
		}},
		{name: "delete", call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteIdentity(ctx, c, IdentityInput{GroupID: "7", UID: "old"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, identityBody)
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

// TestIdentity_RequestNotBuilt_EndsTheAction verifies a request the client
// refuses to build ends each action with that error under its own operation,
// the action's one request being the refused one.
func TestIdentity_RequestNotBuilt_EndsTheAction(t *testing.T) {
	tests := []struct {
		op, method, path string
		call             func(context.Context, *gitlab.Client) error
	}{
		{op: opIdentityList, method: http.MethodGet, path: "/api/v4/groups/7/saml/identities", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListIdentities(ctx, c, IdentityListInput{GroupID: "7"})
			return err
		}},
		{op: opIdentityGet, method: http.MethodGet, path: "/api/v4/groups/7/saml/old", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetIdentity(ctx, c, IdentityInput{GroupID: "7", UID: "old"})
			return err
		}},
		{op: opIdentityUpdate, method: http.MethodPatch, path: "/api/v4/groups/7/saml/old", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateIdentity(ctx, c, IdentityUpdateInput{GroupID: "7", UID: "old", ExternUID: "new"})
			return err
		}},
		{op: opIdentityDelete, method: http.MethodDelete, path: "/api/v4/groups/7/saml/old", call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteIdentity(ctx, c, IdentityInput{GroupID: "7", UID: "old"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.op, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, tt.method, tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want it under %q", err, tt.op)
			}
		})
	}
}

// TestFormatIdentityMarkdown covers the card and the table, the external
// UID as code in both, and the empty table.
func TestFormatIdentityMarkdown(t *testing.T) {
	active := true
	card := FormatIdentityMarkdown(IdentityOutput{ExternUID: "jdoe|x", UserID: 7, Active: &active})
	table := FormatIdentityListMarkdown(IdentityListOutput{Identities: []IdentityOutput{
		{ExternUID: "jdoe|x", UserID: 7},
		{ExternUID: "asmith", UserID: 8, Active: &active},
	}})
	for name, check := range map[string]struct {
		text string
		want []string
	}{
		"card":  {card, []string{"SAML Identity", "jdoe|x", "group.saml_identity_update"}},
		"table": {table, []string{"SAML Identities", "jdoe", "| 7 | - |", "| 8 | " + toolutil.BoolEmoji(true) + " |", "group.saml_identity_get"}},
		"empty": {FormatIdentityListMarkdown(IdentityListOutput{}), []string{"No SAML identities"}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, want := range check.want {
				t.Run(want, func(t *testing.T) {
					if !strings.Contains(check.text, want) {
						t.Errorf("%s lacks %q:\n%s", name, want, check.text)
					}
				})
			}
		})
	}
}
