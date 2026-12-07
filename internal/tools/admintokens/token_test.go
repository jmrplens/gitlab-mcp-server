// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// token_test.go covers the identification and revocation of a token: the
// token travels in the body of both requests and in no URL, the record
// published carries no token value whatever GitLab sends, the card, the
// refusals before any request, the hints of GitLab's refusals and the
// context each request carries.
package admintokens

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// secret is the token the tests hand GitLab, which must appear in no URL and
// in nothing an action returns.
const secret = "glpat-SecretValueThatMustNotLeak"

// request is what one request carried.
type request struct {
	method, url, contentType, body string
}

// recordingClient answers every request with status and body and stores what
// the request carried.
func recordingClient(t *testing.T, status int, body string, got *atomic.Value) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		got.Store(request{method: r.Method, url: r.URL.String(), contentType: r.Header.Get("Content-Type"), body: strings.TrimSpace(string(payload))})
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
}

// TestIdentify_SendsTheTokenInTheBodyAndDropsAnyValue holds the read to its
// route, to the token in the body and not the URL, and to a record that
// carries no token value even when GitLab's answer has one.
func TestIdentify_SendsTheTokenInTheBodyAndDropsAnyValue(t *testing.T) {
	var got atomic.Value
	answer := `{"id":5,"name":"ci","revoked":false,"active":true,"scopes":["api","read_user"],"user_id":2,` +
		`"created_at":"2026-12-01T00:00:00Z","expires_at":"2027-01-01","token":"` + secret + `"}`
	out, err := Identify(t.Context(), recordingClient(t, http.StatusOK, answer, &got), TokenInput{Token: secret})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	req := got.Load().(request)
	if req.method != http.MethodPost || req.url != "/api/v4/admin/token" || req.body != `{"token":"`+secret+`"}` {
		t.Errorf("request = %+v", req)
	}
	if out.ID != 5 || out.Name != "ci" || out.Active == nil || !*out.Active || len(out.Scopes) != 2 {
		t.Errorf("output = %+v", out)
	}
	published, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("encoding the output: %v", err)
	}
	if md := FormatOutputMarkdown(out); strings.Contains(string(published), secret) || strings.Contains(md, secret) {
		t.Errorf("the token value was published: %s\n%s", published, md)
	}
	if md := FormatOutputMarkdown(out); !strings.Contains(md, "api, read_user") || !strings.Contains(md, actionRevoke) {
		t.Errorf("card = %s", md)
	}
}

// TestRevoke_SendsTheTokenInTheBodyOfTheDelete holds the revocation to a
// DELETE whose JSON body, not its query, carries the token.
func TestRevoke_SendsTheTokenInTheBodyOfTheDelete(t *testing.T) {
	var got atomic.Value
	if err := Revoke(t.Context(), recordingClient(t, http.StatusNoContent, "", &got), TokenInput{Token: secret}); err != nil {
		t.Fatalf("error: %v", err)
	}
	req := got.Load().(request)
	if req.method != http.MethodDelete || req.url != "/api/v4/admin/token" || req.contentType != "application/json" || req.body != `{"token":"`+secret+`"}` {
		t.Errorf("request = %+v", req)
	}
}

// TestRefusals_CarryTheirHintsAndNoToken holds GitLab's 422, 404, 400, 403
// and 401 to the way out each names, the revocation hint to the revocation
// alone, and every error to leaving the token out.
func TestRefusals_CarryTheirHintsAndNoToken(t *testing.T) {
	revoke := func(ctx context.Context, client *gitlabclient.Client) error {
		return Revoke(ctx, client, TokenInput{Token: secret})
	}
	identify := func(ctx context.Context, client *gitlabclient.Client) error {
		_, err := Identify(ctx, client, TokenInput{Token: secret})
		return err
	}
	tests := []struct {
		name    string
		call    func(context.Context, *gitlabclient.Client) error
		status  int
		want    string
		notWant string
	}{
		{name: "revoke 422", call: revoke, status: http.StatusUnprocessableEntity, want: "prefix"},
		{name: "revoke 404", call: revoke, status: http.StatusNotFound, want: "holds no token"},
		{name: "revoke 400", call: revoke, status: http.StatusBadRequest, want: "could not revoke"},
		{name: "identify 400", call: identify, status: http.StatusBadRequest, want: "refused", notWant: "could not revoke"},
		{name: "revoke 403", call: revoke, status: http.StatusForbidden, want: "administrator"},
		{name: "identify 401", call: identify, status: http.StatusUnauthorized, want: "administrator"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			err := tt.call(t.Context(), recordingClient(t, tt.status, `{"message":"refused"}`, &got))
			if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), secret) {
				t.Errorf("error = %v, want one naming %q and not the token", err, tt.want)
			}
			if tt.notWant != "" && strings.Contains(err.Error(), tt.notWant) {
				t.Errorf("error = %v, want none naming %q", err, tt.notWant)
			}
		})
	}
}

// TestRefusals_SendNothing holds a missing token, and an ended context, to a
// refusal before any request.
func TestRefusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	}))
	if _, err := Identify(t.Context(), client, TokenInput{Token: " "}); err == nil || !strings.Contains(err.Error(), paramToken) {
		t.Errorf("identify without token = %v", err)
	}
	if err := Revoke(t.Context(), client, TokenInput{}); err == nil || !strings.Contains(err.Error(), paramToken) {
		t.Errorf("revoke without token = %v", err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Identify(ended, client, TokenInput{Token: secret}); !errors.Is(err, context.Canceled) {
		t.Errorf("error on an ended context = %v, want context.Canceled", err)
	}
}

// TestRequests_CarryTheCallersContext proves each action hands its context
// to the request it sends.
func TestRequests_CarryTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{name: "identify", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Identify(ctx, c, TokenInput{Token: secret})
			return err
		}},
		{name: "revoke", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return Revoke(ctx, c, TokenInput{Token: secret})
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
