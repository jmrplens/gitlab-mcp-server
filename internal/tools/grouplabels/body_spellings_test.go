// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// body_spellings_test.go covers the two group label routes that name the
// label in the body: the route and body each sends, the label the update
// publishes, the selector refusals before any request, the hints GitLab's
// refusals carry, and the context each request carries.
package grouplabels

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
)

// labelBody is one API::Entities::GroupLabel.
const labelBody = `{"id":5,"name":"bug","color":"#FF0000","text_color":"#FFFFFF","description":"broken","subscribed":false}`

// labelRequest is what one request carried.
type labelRequest struct {
	method, path, query, body string
}

// labelClient answers every request with status and body and stores what the
// request carried.
func labelClient(t *testing.T, status int, body string, got *atomic.Value) *gitlab.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		got.Store(labelRequest{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: string(sent)})
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
}

// TestUpdateByBody_Selector_SendsTheLabelInTheBody holds the update to PUT
// /groups/:id/labels with the label named by ID or by name in the body.
func TestUpdateByBody_Selector_SendsTheLabelInTheBody(t *testing.T) {
	id := int64(5)
	description, archived := "no longer used", true
	tests := []struct {
		name  string
		input UpdateByBodyInput
		want  []string
	}{
		{name: "by id", input: UpdateByBodyInput{GroupID: "acme", LabelID: &id, Color: "#00FF00"}, want: []string{`"label_id":5`, `"color":"#00FF00"`}},
		{name: "by name", input: UpdateByBodyInput{GroupID: "acme", Name: "bug", NewName: "defect"}, want: []string{`"name":"bug"`, `"new_name":"defect"`}},
		{
			name:  "every field",
			input: UpdateByBodyInput{GroupID: "acme", Name: "bug", NewName: "defect", Color: "#00FF00", Description: &description, Archived: &archived},
			want:  []string{`"name":"bug"`, `"new_name":"defect"`, `"color":"#00FF00"`, `"description":"no longer used"`, `"archived":true`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			out, err := UpdateByBody(t.Context(), labelClient(t, http.StatusOK, labelBody, &got), tt.input)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			sent := got.Load().(labelRequest)
			if sent.method != http.MethodPut || sent.path != "/api/v4/groups/acme/labels" {
				t.Errorf("request = %s %s", sent.method, sent.path)
			}
			for _, want := range tt.want {
				t.Run(want, func(t *testing.T) {
					if !strings.Contains(sent.body, want) {
						t.Errorf("body %s lacks %s", sent.body, want)
					}
				})
			}
			if out.ID != 5 || out.Name != "bug" {
				t.Errorf("output = %+v", out)
			}
		})
	}
}

// TestDeleteByName_SendsTheNameInTheQuery holds the delete to DELETE
// /groups/:id/labels with the name client-go sends.
func TestDeleteByName_SendsTheNameInTheQuery(t *testing.T) {
	var got atomic.Value
	if err := DeleteByName(t.Context(), labelClient(t, http.StatusNoContent, "", &got), DeleteByNameInput{GroupID: "acme", Name: "bug"}); err != nil {
		t.Fatalf("error: %v", err)
	}
	sent := got.Load().(labelRequest)
	if sent.method != http.MethodDelete || sent.path != "/api/v4/groups/acme/labels" || !strings.Contains(sent.query+sent.body, "bug") {
		t.Errorf("request = %+v", sent)
	}
}

// TestBodySpellings_InvalidInput_IsRefusedBeforeAnyRequest holds every
// refusal the handlers make themselves, the selector's among them, to
// sending nothing.
func TestBodySpellings_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	id := int64(5)
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
		want string
	}{
		{name: "update without a group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateByBody(ctx, c, UpdateByBodyInput{Name: "bug"})
			return err
		}, want: "group_id"},
		{name: "update naming both", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateByBody(ctx, c, UpdateByBodyInput{GroupID: "acme", LabelID: &id, Name: "bug"})
			return err
		}, want: "not both"},
		{name: "update naming an id and a blank name", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateByBody(ctx, c, UpdateByBodyInput{GroupID: "acme", LabelID: &id, Name: "  "})
			return err
		}, want: "not both"},
		{name: "update naming neither", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateByBody(ctx, c, UpdateByBodyInput{GroupID: "acme"})
			return err
		}, want: "exactly one of label_id or name"},
		{name: "update naming a blank name alone", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateByBody(ctx, c, UpdateByBodyInput{GroupID: "acme", Name: "  "})
			return err
		}, want: "exactly one of label_id or name"},
		{name: "delete without a group", call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteByName(ctx, c, DeleteByNameInput{Name: "bug"})
		}, want: "group_id"},
		{name: "delete without a name", call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteByName(ctx, c, DeleteByNameInput{GroupID: "acme"})
		}, want: "name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, http.StatusOK, labelBody)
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

// TestBodySpellings_Refusals_CarryTheHint holds each refusal to the hint
// naming its way out.
func TestBodySpellings_Refusals_CarryTheHint(t *testing.T) {
	tests := []struct {
		name   string
		status int
		call   func(context.Context, *gitlab.Client) error
		want   string
	}{
		{name: "update with nothing to change", status: http.StatusBadRequest, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateByBody(ctx, c, UpdateByBodyInput{GroupID: "acme", Name: "bug"})
			return err
		}, want: "at least one of new_name"},
		{name: "delete without the role", status: http.StatusForbidden, call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteByName(ctx, c, DeleteByNameInput{GroupID: "acme", Name: "bug"})
		}, want: "Maintainer or Owner"},
		{name: "delete of an unknown name", status: http.StatusNotFound, call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteByName(ctx, c, DeleteByNameInput{GroupID: "acme", Name: "nope"})
		}, want: "group.group_label_list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			err := tt.call(t.Context(), labelClient(t, tt.status, `{"message":"refused"}`, &got))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one carrying %q", err, tt.want)
			}
		})
	}
}

// TestBodySpellings_CarryTheCallersContext holds both requests to the
// handler's context.
func TestBodySpellings_CarryTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
	}{
		{name: "update", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateByBody(ctx, c, UpdateByBodyInput{GroupID: "acme", Name: "bug", Color: "#000000"})
			return err
		}},
		{name: "delete", call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteByName(ctx, c, DeleteByNameInput{GroupID: "acme", Name: "bug"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, labelBody)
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

// TestUpdateByBody_RequestNotBuilt_EndsTheAction verifies a request client-go
// does not build ends the update with that error under its name, and is the
// only one asked for.
func TestUpdateByBody_RequestNotBuilt_EndsTheAction(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := UpdateByBody(t.Context(), client, UpdateByBodyInput{GroupID: "acme", Name: "bug", Color: "#000000"})
	refused.AssertOnly(t, err, http.MethodPut, "/api/v4/groups/acme/labels")
	if err == nil || !strings.HasPrefix(err.Error(), opUpdateByBody+":") {
		t.Errorf("error = %v, want it under %q", err, opUpdateByBody)
	}
}
