// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// token_test.go covers the identification and revocation of a token: the
// token travels in the body of both requests and in no URL, the record
// published carries no token value whatever GitLab sends, the card, the
// refusals before any request, the hints of GitLab's refusals, a request or
// a body that cannot be built, and the context each request carries.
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

// TestFormatOutputMarkdown_Expired_IsShownOnlyWhenGitLabSaysIt holds the card
// to the expiry of the token types that report one, and to silence about it
// for a type that does not.
func TestFormatOutputMarkdown_Expired_IsShownOnlyWhenGitLabSaysIt(t *testing.T) {
	tests := []struct {
		name    string
		expired *bool
		want    bool
	}{
		{name: "expired", expired: new(true), want: true},
		{name: "not expired", expired: new(false)},
		{name: "not reported"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := FormatOutputMarkdown(Output{ID: 5, Expired: tt.expired})
			if got := strings.Contains(md, "Expired"); got != tt.want {
				t.Errorf("card says it is expired: %t, want %t:\n%s", got, tt.want, md)
			}
		})
	}
}

// TestSetJSONBody_ABodyThatDoesNotEncode_IsAnError holds the body helper to
// reporting a value JSON cannot carry, and to leaving the request as it was.
func TestSetJSONBody_ABodyThatDoesNotEncode_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	req, err := client.GL().NewRequest(http.MethodDelete, tokenPath, nil, nil)
	if err != nil {
		t.Fatalf("building the request: %v", err)
	}
	var unsupported *json.UnsupportedTypeError
	if err = setJSONBody(req, make(chan int)); !errors.As(err, &unsupported) {
		t.Errorf("setJSONBody() = %v, want the encoder's refusal of a channel", err)
	}
	if body, bodyErr := req.BodyBytes(); bodyErr != nil || len(body) != 0 || req.Header.Get("Content-Type") != "" {
		t.Errorf("body = %q, %v, content type %q, want the request untouched", body, bodyErr, req.Header.Get("Content-Type"))
	}
}

// TestRefusals_SendNothing holds a missing token to a refusal before any
// request.
func TestRefusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := Identify(t.Context(), client, TokenInput{Token: " "}); err == nil || !strings.Contains(err.Error(), paramToken) {
		t.Errorf("identify without token = %v", err)
	}
	if err := Revoke(t.Context(), client, TokenInput{}); err == nil || !strings.Contains(err.Error(), paramToken) {
		t.Errorf("revoke without token = %v", err)
	}
}

// tokenAction is one action called with the token it needs, the operation
// its errors are under and the method it asks GitLab with.
type tokenAction struct {
	name, op, method string
	call             func(context.Context, *gitlabclient.Client) error
}

// tokenActions are both actions.
func tokenActions() []tokenAction {
	return []tokenAction{
		{name: "identify", op: opIdentify, method: http.MethodPost, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Identify(ctx, c, TokenInput{Token: secret})
			return err
		}},
		{name: "revoke", op: opRevoke, method: http.MethodDelete, call: func(ctx context.Context, c *gitlabclient.Client) error {
			return Revoke(ctx, c, TokenInput{Token: secret})
		}},
	}
}

// TestRequests_NotBuilt_EndTheAction holds each action to a request that
// could not be built: it ends in that failure under its own operation, having
// asked for that one request.
func TestRequests_NotBuilt_EndTheAction(t *testing.T) {
	for _, tt := range tokenActions() {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, tt.method, "/api/v4/admin/token")
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want one under %s", err, tt.op)
			}
		})
	}
}

// TestActions_OnAnEndedContext_AnswerItsErrorAlone holds each action to
// stopping before it builds a request when its context has already ended:
// the error is the context's own, with no operation around it.
func TestActions_OnAnEndedContext_AnswerItsErrorAlone(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	for _, tt := range tokenActions() {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(testutil.CancelledCtx(t), client); err == nil || err.Error() != context.Canceled.Error() {
				t.Errorf("error = %v, want %v and nothing around it", err, context.Canceled)
			}
		})
	}
}

// TestRequests_CarryTheCallersContext proves each action hands its context
// to the request it sends.
func TestRequests_CarryTheCallersContext(t *testing.T) {
	for _, tt := range tokenActions() {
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
