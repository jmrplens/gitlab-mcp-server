// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// merge_test.go covers the merge of two topics: the route and body it
// sends, the target topic it publishes, the refusals before any request, the
// hints of GitLab's refusals and the context the request carries.
package topics

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestMerge_SendsBothTopicsAndPublishesTheTarget holds the merge to its
// route and body and to the target topic it answers with.
func TestMerge_SendsBothTopicsAndPublishesTheTarget(t *testing.T) {
	var method, path, body atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		method.Store(r.Method)
		path.Store(r.URL.Path)
		body.Store(strings.TrimSpace(string(payload)))
		testutil.RespondJSON(w, http.StatusCreated, `{"id":2,"name":"go","title":"Go","total_projects_count":5,"organization_id":1}`)
	}))
	out, err := Merge(t.Context(), client, MergeInput{SourceTopicID: 1, TargetTopicID: 2})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if method.Load() != http.MethodPost || path.Load() != "/api/v4/topics/merge" || body.Load() != `{"source_topic_id":1,"target_topic_id":2}` {
		t.Errorf("request = %v %v %v", method.Load(), path.Load(), body.Load())
	}
	if out.Topic.ID != 2 || out.Topic.TotalProjectsCount != 5 {
		t.Errorf("output = %+v", out)
	}
	if md := topicText(t, FormatMergeMarkdown(out)); !strings.Contains(md, "Topic: go") {
		t.Errorf("markdown = %s", md)
	}
}

// TestMerge_Refusals_CarryTheirHints holds GitLab's 400 and 404 to the way
// out each names.
func TestMerge_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		status int
		want   string
	}{
		{status: http.StatusBadRequest, want: "same organization"},
		{status: http.StatusNotFound, want: "admin.topic_list"},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			if _, err := Merge(t.Context(), client, MergeInput{SourceTopicID: 1, TargetTopicID: 2}); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestMerge_Refusals_SendNothing holds a missing topic, and an ended
// context, to a refusal before any request.
func TestMerge_Refusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := Merge(t.Context(), client, MergeInput{TargetTopicID: 2}); err == nil || !strings.Contains(err.Error(), "source_topic_id") {
		t.Errorf("without source = %v", err)
	}
	if _, err := Merge(t.Context(), client, MergeInput{SourceTopicID: 1}); err == nil || !strings.Contains(err.Error(), "target_topic_id") {
		t.Errorf("without target = %v", err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Merge(ended, client, MergeInput{SourceTopicID: 1, TargetTopicID: 2}); !errors.Is(err, context.Canceled) {
		t.Errorf("error on an ended context = %v, want context.Canceled", err)
	}
}

// TestMerge_RequestNotBuilt_EndsTheMerge verifies a request the client refuses
// to build ends the merge with that error under its operation, the merge's one
// request being the refused one.
func TestMerge_RequestNotBuilt_EndsTheMerge(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := Merge(t.Context(), client, MergeInput{SourceTopicID: 1, TargetTopicID: 2})
	refused.AssertOnly(t, err, http.MethodPost, "/api/v4/topics/merge")
	if err == nil || !strings.HasPrefix(err.Error(), opMerge+":") {
		t.Errorf("error = %v, want it under %q", err, opMerge)
	}
}

// TestMerge_CarriesTheCallersContext proves the merge hands its context to
// the request it sends.
func TestMerge_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	})
	if _, err := Merge(ctx, client, MergeInput{SourceTopicID: 1, TargetTopicID: 2}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}
