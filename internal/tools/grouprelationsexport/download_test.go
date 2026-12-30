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

// TestDownload_NotFinished_CarriesTheHint holds an unfinished export to the
// hint naming the status listing.
func TestDownload_NotFinished_CarriesTheHint(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	}))
	if _, err := Download(t.Context(), client, DownloadInput{GroupID: "7", Relation: "labels"}); err == nil || !strings.Contains(err.Error(), "group.group_relations_list_status") {
		t.Errorf("error = %v, want the status listing named", err)
	}
}

// TestDownload_Ceiling_IsTheLargestExportReturned holds the download to the
// shared ceiling from both sides: an export of exactly that many bytes is
// returned whole, and one byte more is refused with the way out named.
func TestDownload_Ceiling_IsTheLargestExportReturned(t *testing.T) {
	serve := func(t *testing.T, size int) (DownloadOutput, error) {
		t.Helper()
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(make([]byte, size))
		}))
		return Download(t.Context(), client, DownloadInput{GroupID: "7", Relation: "labels"})
	}
	t.Run("at the ceiling", func(t *testing.T) {
		out, err := serve(t, toolutil.MaxDownloadBytes)
		if err != nil || out.SizeBytes != toolutil.MaxDownloadBytes || base64.StdEncoding.EncodedLen(out.SizeBytes) != len(out.ContentBase64) {
			t.Fatalf("got %d bytes, %v, want the %d of the whole export", out.SizeBytes, err, toolutil.MaxDownloadBytes)
		}
	})
	t.Run("one byte over", func(t *testing.T) {
		if _, err := serve(t, toolutil.MaxDownloadBytes+1); err == nil || !strings.Contains(err.Error(), hintDownloadTooLarge) {
			t.Fatalf("error = %v, want the ceiling's hint", err)
		}
	})
}

// TestDownload_WithoutABatch_NamesNone holds a download that named no batch to
// a query without one and to an output that names none.
func TestDownload_WithoutABatch_NamesNone(t *testing.T) {
	var query atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query.Store(r.URL.RawQuery)
		_, _ = w.Write([]byte("ndjson-gz"))
	}))
	out, err := Download(t.Context(), client, DownloadInput{GroupID: "7", Relation: "labels"})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if query.Load() != "relation=labels" || out.BatchNumber != 0 {
		t.Errorf("query = %v, output = %+v, want the relation alone", query.Load(), out)
	}
}

// TestDownload_OnAnEndedContext_AnswersItsErrorAlone verifies a download
// called after its context ended answers the context's error with nothing
// around it, and sends nothing.
func TestDownload_OnAnEndedContext_AnswersItsErrorAlone(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := Download(testutil.CancelledCtx(t), client, DownloadInput{GroupID: "7", Relation: "labels"}); err == nil || err.Error() != context.Canceled.Error() {
		t.Errorf("error = %v, want %q alone", err, context.Canceled)
	}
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
