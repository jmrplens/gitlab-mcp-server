// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// ssh_certificates_test.go covers the three instance SSH certificate
// actions: the route, query and body each sends, what they publish, the
// table and card, the refusals before any request, the hints of GitLab's
// refusals and the context each request carries.
package instancesshcerts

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

// certificateBody is one API::Entities::SshCertificate.
const certificateBody = `{"id":3,"title":"Corp CA","key":"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleExampleExampleExampleExampleExample ca","fingerprint":"SHA256:abc","created_at":"2026-12-04T10:00:00Z"}`

// request is what one request carried.
type request struct {
	method, path, query, body string
}

// recordingClient answers every request with status and body and stores what
// the request carried.
func recordingClient(t *testing.T, status int, body string, headers map[string]string, got *atomic.Value) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		got.Store(request{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, body: strings.TrimSpace(string(payload))})
		for name, value := range headers {
			w.Header().Set(name, value)
		}
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
}

// TestList_SendsThePageAndPublishesTheCertificates holds the list to its
// route and page and to the certificates and pagination it publishes.
func TestList_SendsThePageAndPublishesTheCertificates(t *testing.T) {
	var got atomic.Value
	client := recordingClient(t, http.StatusOK, "["+certificateBody+"]", map[string]string{"X-Page": "2", "X-Per-Page": "1", "X-Next-Page": "3"}, &got)
	out, err := List(t.Context(), client, ListInput{Page: 2, PerPage: 1})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(request); req.method != http.MethodGet || req.path != "/api/v4/admin/ssh_certificates" || req.query != "page=2&per_page=1" {
		t.Errorf("request = %+v", req)
	}
	if len(out.Certificates) != 1 || out.Certificates[0].Fingerprint != "SHA256:abc" || out.Pagination.NextPage != 3 {
		t.Errorf("output = %+v", out)
	}
	md := FormatListMarkdown(out)
	if !strings.Contains(md, "| 3 | Corp CA | SHA256:abc |") || !strings.Contains(md, actionCreate) {
		t.Errorf("markdown = %s", md)
	}
	if empty := FormatListMarkdown(ListOutput{}); empty != toolutil.EmptyMessage("instance SSH certificates") {
		t.Errorf("empty = %q", empty)
	}
}

// TestList_ANullAnswer_IsPublishedEmpty holds the list to publishing an empty
// one, never null, when GitLab answers null.
func TestList_ANullAnswer_IsPublishedEmpty(t *testing.T) {
	var got atomic.Value
	out, err := List(t.Context(), recordingClient(t, http.StatusOK, "null", nil, &got), ListInput{})
	if err != nil || out.Certificates == nil || len(out.Certificates) != 0 {
		t.Errorf("certificates = %#v, %v, want an empty list", out.Certificates, err)
	}
}

// TestTruncateKey_ShortensOnlyWhatTheEllipsisWouldShorten holds the key shown
// on a card to its head only when the head and its ellipsis are shorter than
// the key: a key as long as the two together is shown whole.
func TestTruncateKey_ShortensOnlyWhatTheEllipsisWouldShorten(t *testing.T) {
	whole := strings.Repeat("k", keyHead+3)
	if got := truncateKey(whole); got != whole {
		t.Errorf("a key of %d characters is shown as %q, want it whole", len(whole), got)
	}
	if got, want := truncateKey(whole+"k"), strings.Repeat("k", keyHead)+"..."; got != want {
		t.Errorf("a key one character longer is shown as %q, want %q", got, want)
	}
}

// TestCreate_SendsTheKeyAndPublishesTheCertificate holds the creation to its
// body and to the certificate it publishes, and its card to the head of the
// key.
func TestCreate_SendsTheKeyAndPublishesTheCertificate(t *testing.T) {
	var got atomic.Value
	client := recordingClient(t, http.StatusCreated, certificateBody, nil, &got)
	out, err := Create(t.Context(), client, CreateInput{Title: "Corp CA", Key: "ssh-ed25519 AAAA ca"})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(request); req.method != http.MethodPost || req.path != "/api/v4/admin/ssh_certificates" ||
		req.body != `{"title":"Corp CA","key":"ssh-ed25519 AAAA ca"}` {
		t.Errorf("request = %+v", req)
	}
	if out.ID != 3 || out.Title != "Corp CA" {
		t.Errorf("output = %+v", out)
	}
	md := FormatOutputMarkdown(out)
	if !strings.Contains(md, "...") || strings.Contains(md, "ExampleExample ca") || !strings.Contains(md, actionDelete) {
		t.Errorf("card = %s", md)
	}
}

// TestDelete_SendsTheID holds the deletion to its route.
func TestDelete_SendsTheID(t *testing.T) {
	var got atomic.Value
	if err := Delete(t.Context(), recordingClient(t, http.StatusNoContent, "", nil, &got), DeleteInput{ID: 3}); err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(request); req.method != http.MethodDelete || req.path != "/api/v4/admin/ssh_certificates/3" {
		t.Errorf("request = %+v", req)
	}
}

// TestRefusals_CarryTheirHints holds GitLab's 404, 422, 400, 403 and 401 to
// the way out each names, and a status no hint is about to GitLab's message
// alone.
func TestRefusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		status int
		want   string
	}{
		{status: http.StatusNotFound, want: "instance_ssh_certificates"},
		{status: http.StatusUnprocessableEntity, want: "OpenSSH"},
		{status: http.StatusBadRequest, want: "OpenSSH"},
		{status: http.StatusForbidden, want: "administrator"},
		{status: http.StatusUnauthorized, want: "administrator"},
		{status: http.StatusConflict, want: "refused"},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			var got atomic.Value
			_, err := Create(t.Context(), recordingClient(t, tt.status, `{"message":"refused"}`, nil, &got), CreateInput{Title: "t", Key: "k"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestRefusals_SendNothing holds every missing parameter to a refusal before
// any request.
func TestRefusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	}))
	tests := []struct {
		name, want string
		call       func(context.Context) error
	}{
		{name: "create without title", want: "title", call: func(ctx context.Context) error {
			_, err := Create(ctx, client, CreateInput{Key: "k"})
			return err
		}},
		{name: "create without key", want: "key", call: func(ctx context.Context) error {
			_, err := Create(ctx, client, CreateInput{Title: "t", Key: " "})
			return err
		}},
		{name: "delete without id", want: "id", call: func(ctx context.Context) error {
			return Delete(ctx, client, DeleteInput{})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(t.Context()); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %s", err, tt.want)
			}
		})
	}
}

// certificateAction is one action called with everything it requires, the
// operation its errors are under and the one request it sends.
type certificateAction struct {
	name, op, method, path string
	call                   func(context.Context, *gitlabclient.Client) error
}

// certificateActions are the three actions.
func certificateActions() []certificateAction {
	const certificates = "/api/v4/admin/ssh_certificates"
	return []certificateAction{
		{name: "list", op: opList, method: http.MethodGet, path: certificates, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := List(ctx, c, ListInput{})
			return err
		}},
		{name: "create", op: opCreate, method: http.MethodPost, path: certificates, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Create(ctx, c, CreateInput{Title: "t", Key: "k"})
			return err
		}},
		{name: "delete", op: opDelete, method: http.MethodDelete, path: certificates + "/1", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return Delete(ctx, c, DeleteInput{ID: 1})
		}},
	}
}

// TestRequests_NotBuilt_EndTheAction holds each action to a request that
// could not be built: it ends in that failure under its own operation, having
// asked for that one request.
func TestRequests_NotBuilt_EndTheAction(t *testing.T) {
	for _, tt := range certificateActions() {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, tt.method, tt.path)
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
	for _, tt := range certificateActions() {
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
	for _, tt := range certificateActions() {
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
