// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// download_test.go covers the download of one relation's export: the route
// and query it sends, the bytes it publishes, the refusals before any
// request, the hints GitLab's refusals carry, the ceiling a body above the
// shared download limit meets, the context the request carries, and the
// card.
package grouprelationsexport

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestDownload_Query_SendsTheRelationAndPublishesTheBytes holds the download
// to its route, the relation and batch in its query, and the bytes.
func TestDownload_Query_SendsTheRelationAndPublishesTheBytes(t *testing.T) {
	var path, query atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path.Store(r.URL.EscapedPath())
		query.Store(r.URL.RawQuery)
		_, _ = w.Write([]byte("ndjson-gz"))
	}))
	batched, batch := true, int64(2)
	out, err := Download(t.Context(), client, DownloadInput{GroupID: "acme/sub", Relation: "labels", Batched: &batched, BatchNumber: &batch})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if path.Load() != "/api/v4/groups/acme%2Fsub/export_relations/download" {
		t.Errorf("path = %v", path.Load())
	}
	for _, want := range []string{"relation=labels", "batched=true", "batch_number=2"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(query.Load().(string), want) {
				t.Errorf("query %v lacks %q", query.Load(), want)
			}
		})
	}
	if decoded, _ := base64.StdEncoding.DecodeString(out.ContentBase64); string(decoded) != "ndjson-gz" || out.Relation != "labels" || out.BatchNumber != 2 {
		t.Errorf("output = %+v", out)
	}
}

// TestDownload_InvalidInput_IsRefusedBeforeAnyRequest holds a call naming no
// group or no relation to a refusal that sends nothing.
func TestDownload_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name  string
		input DownloadInput
		want  string
	}{
		{name: "no group", input: DownloadInput{Relation: "labels"}, want: "group_id"},
		{name: "no relation", input: DownloadInput{GroupID: "7", Relation: " "}, want: "relation"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.WriteHeader(http.StatusOK)
			}))
			if _, err := Download(t.Context(), client, tt.input); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
			if requests.Load() != 0 {
				t.Errorf("sent %d requests", requests.Load())
			}
		})
	}
}

// TestDownload_Refusals_CarryTheHint holds an unfinished export to the hint
// naming the status listing, and a body above the ceiling to the size.
func TestDownload_Refusals_CarryTheHint(t *testing.T) {
	t.Run("not finished", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
		}))
		if _, err := Download(t.Context(), client, DownloadInput{GroupID: "7", Relation: "labels"}); err == nil || !strings.Contains(err.Error(), "group.group_relations_list_status") {
			t.Errorf("error = %v, want the status listing named", err)
		}
	})
	t.Run("too large", func(t *testing.T) {
		big := strings.Repeat("x", toolutil.MaxDownloadBytes+1)
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(big))
		}))
		if _, err := Download(t.Context(), client, DownloadInput{GroupID: "7", Relation: "labels"}); err == nil || !strings.Contains(err.Error(), "too large") {
			t.Errorf("error = %v, want the size named", err)
		}
	})
}

// TestDownload_CarriesTheCallersContext holds the request to the handler's
// context.
func TestDownload_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("x"))
	})
	if _, err := Download(ctx, client, DownloadInput{GroupID: "7", Relation: "labels"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// TestFormatDownloadMarkdown covers the card, which leaves the bytes to the
// structured output.
func TestFormatDownloadMarkdown(t *testing.T) {
	got := FormatDownloadMarkdown(DownloadOutput{GroupID: "7", Relation: "labels", BatchNumber: 2, SizeBytes: 9, ContentBase64: "bmRqc29u"})
	for _, want := range []string{"Group Relation Export: labels", "9 bytes", "group.group_relations_list_status"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("card lacks %q:\n%s", want, got)
			}
		})
	}
	if strings.Contains(got, "bmRqc29u") {
		t.Errorf("the card carries the bytes:\n%s", got)
	}
}
