// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// health_test.go covers a repository's health report, GET
// /projects/:id/repository/health: the route and query it sends, the report
// it decodes, the refusals before any request, the hints its refusals carry,
// the context the request carries, and the card it renders.
package repository

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// healthJSON is the report GitLab documents, with a bitmap and alternates
// absent as null.
const healthJSON = `{
	"size": 2619748827,
	"references": {"loose_count": 13, "packed_size": 333978, "reference_backend": "REFERENCE_BACKEND_FILES"},
	"objects": {"size": 2180475409, "recent_size": 2180453999, "stale_size": 21410, "keep_size": 0, "packfile_count": 1,
		"reverse_index_count": 1, "cruft_count": 0, "keep_count": 0, "loose_objects_count": 36,
		"stale_loose_objects_count": 36, "loose_objects_garbage_count": 0},
	"commit_graph": {"commit_graph_chain_length": 1, "has_bloom_filters": true, "has_generation_data": true, "has_generation_data_overflow": false},
	"bitmap": null,
	"multi_pack_index": {"packfile_count": 1, "version": 1},
	"multi_pack_index_bitmap": {"has_hash_cache": true, "has_lookup_table": true, "version": 1},
	"alternates": null,
	"is_object_pool": false,
	"last_full_repack": {"seconds": 1745892013, "nanos": 0},
	"updated_at": "2025-05-14T02:31:08.022Z"
}`

// TestHealth_Success_DecodesTheReport holds the read to its route, to
// generate sent only when asked for, and to every part of the report.
func TestHealth_Success_DecodesTheReport(t *testing.T) {
	for _, tc := range []struct {
		name      string
		generate  bool
		wantQuery string
	}{
		{"read", false, ""},
		{"generate", true, "generate=true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.EscapedPath() != "/api/v4/projects/group%2Fproject/repository/health" || r.URL.RawQuery != tc.wantQuery {
					t.Errorf("request = %s %s?%s, want GET health with %q", r.Method, r.URL.EscapedPath(), r.URL.RawQuery, tc.wantQuery)
				}
				testutil.RespondJSON(w, http.StatusOK, healthJSON)
			}))
			out, err := Health(t.Context(), client, HealthInput{ProjectID: "group/project", Generate: tc.generate})
			if err != nil {
				t.Fatalf("Health() error: %v", err)
			}
			if out.ProjectID != "group/project" || !documentedReport(out) {
				t.Errorf("Health() = %+v, want every part of the report", out)
			}
		})
	}
}

// documentedReport reports whether out holds what healthJSON documents: the
// parts it sends, and none for the two it sends as null.
func documentedReport(out HealthOutput) bool {
	parts := out.Size == 2619748827 &&
		out.References != nil && out.References.LooseCount == 13 &&
		out.Objects != nil && out.Objects.LooseObjectsCount == 36 &&
		out.CommitGraph != nil && out.CommitGraph.HasBloomFilters &&
		out.MultiPackIndexBitmap != nil && out.MultiPackIndexBitmap.HasLookupTable &&
		out.LastFullRepack != nil && out.LastFullRepack.Seconds == 1745892013 &&
		out.UpdatedAt != ""
	return parts && out.Bitmap == nil && out.Alternates == nil
}

// TestHealth_Refusals holds each refusal to its hint: no report yet (404
// without generate), a 404 with generate, the generation rate limit, a
// caller who cannot push, and another refusal.
func TestHealth_Refusals(t *testing.T) {
	for _, tc := range []struct {
		name     string
		generate bool
		status   int
		want     string
		not      string
	}{
		{"no report yet", false, http.StatusNotFound, "generate=true", ""},
		{"not found after generate", true, http.StatusNotFound, opHealth, "call again with generate=true"},
		{"rate limited", true, http.StatusTooManyRequests, "5 health reports per hour", ""},
		{"cannot push", false, http.StatusForbidden, "can push", ""},
		{"server error", false, http.StatusInternalServerError, opHealth, "generate=true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, `{"message":"refused"}`)
			}))
			_, err := Health(t.Context(), client, HealthInput{ProjectID: "42", Generate: tc.generate})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Health() error = %v, want one naming %q", err, tc.want)
			}
			if tc.not != "" && strings.Contains(err.Error(), tc.not) {
				t.Errorf("Health() error = %v, want no %q", err, tc.not)
			}
		})
	}
	t.Run("request not built", func(t *testing.T) {
		client, refused := testutil.NewRefusingClient(t)
		_, err := Health(t.Context(), client, HealthInput{ProjectID: "42"})
		refused.AssertOnly(t, err, http.MethodGet, "/api/v4/projects/42/repository/health")
		if err == nil || !strings.HasPrefix(err.Error(), opHealth+":") {
			t.Errorf("Health() error = %v, want it under %q", err, opHealth)
		}
	})
	t.Run("no project", func(t *testing.T) {
		client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
		if _, err := Health(t.Context(), client, HealthInput{}); err == nil || !strings.Contains(err.Error(), "project_id") {
			t.Fatalf("Health() error = %v, want one naming project_id", err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := Health(ctx, client, HealthInput{ProjectID: "42"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("Health() error = %v, want context.Canceled", err)
		}
	})
	t.Run("carries the context", func(t *testing.T) {
		ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, `{}`)
		})
		if _, err := Health(ctx, client, HealthInput{ProjectID: "42"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("Health() error = %v, want context.Canceled", err)
		}
	})
}

// TestFormatHealthMarkdown asserts the card carries a section for each part
// the report holds and none for a part it lacks.
func TestFormatHealthMarkdown(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, healthJSON)
	}))
	out, err := Health(t.Context(), client, HealthInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf("Health() error: %v", err)
	}
	md := FormatHealthMarkdown(out)
	for _, want := range []string{"## Repository Health: 42", "References", "REFERENCE_BACKEND_FILES", "Objects", "Commit Graph", "Multi-Pack Index", "Last Full Repack", actionHealth} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown lacks %q:\n%s", want, md)
			}
		})
	}
	if bare := FormatHealthMarkdown(HealthOutput{ProjectID: "42"}); strings.Contains(bare, "References") || strings.Contains(bare, "Last Full Repack") {
		t.Errorf("a report without parts rendered sections:\n%s", bare)
	}
	if unset := FormatHealthMarkdown(HealthOutput{ProjectID: "42", LastFullRepack: &HealthLastFullRepackOutput{}}); strings.Contains(unset, "Last Full Repack") {
		t.Errorf("a zero timestamp rendered as a repack:\n%s", unset)
	}
}
