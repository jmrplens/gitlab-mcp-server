// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// comparisons_test.go covers the three comparison reads GitLab serves behind
// feature flags: changed paths, diff statistics and diverging commits. Each
// is held to the route and query it sends, what it answers with, the
// refusals before any request, the hint a 404 carries (which names the
// route's flag), and the context the request carries; the Markdown each
// renders is checked too.
package repository

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestChangedPaths_Success_SendsTheQueryAndPagesTheAnswer holds the read to
// its route, to from, to and the page in the query, find_renames only when
// asked for, and to the paths and pagination GitLab answers.
func TestChangedPaths_Success_SendsTheQueryAndPagesTheAnswer(t *testing.T) {
	for _, tc := range []struct {
		name        string
		findRenames bool
		wantQuery   string
	}{
		{"without renames", false, "from=main&page=2&per_page=5&to=feature%2Fx"},
		{"with renames", true, "find_renames=true&from=main&page=2&per_page=5&to=feature%2Fx"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.EscapedPath() != "/api/v4/projects/group%2Fproject/repository/changed_paths" {
					t.Errorf("request = %s %s, want GET changed_paths", r.Method, r.URL.EscapedPath())
				}
				if r.URL.Query().Encode() != tc.wantQuery {
					t.Errorf("query = %q, want %q", r.URL.Query().Encode(), tc.wantQuery)
				}
				testutil.RespondJSONWithPagination(w, http.StatusOK,
					`[{"status":"RENAMED","path":"b.go","old_path":"a.go","old_mode":"100644","new_mode":"100755"}]`,
					testutil.PaginationHeaders{Page: "2", PerPage: "5", Total: "6", TotalPages: "2"})
			}))
			out, err := ChangedPaths(t.Context(), client, ChangedPathsInput{
				ProjectID: "group/project", From: "main", To: "feature/x", FindRenames: tc.findRenames,
				Page: 2, PerPage: 5,
			})
			if err != nil {
				t.Fatalf("ChangedPaths() error: %v", err)
			}
			want := ChangedPathOutput{Status: "RENAMED", Path: "b.go", OldPath: "a.go", OldMode: "100644", NewMode: "100755"}
			if len(out.ChangedPaths) != 1 || out.ChangedPaths[0] != want || out.Pagination.Page != 2 || out.Pagination.TotalItems != 6 {
				t.Errorf("ChangedPaths() = %+v, want the one rename on page 2 of 6 items", out)
			}
		})
	}
}

// TestDiffStats_Success_SendsTheQueryAndPagesTheAnswer holds the read to its
// route and query and to the statistics GitLab answers, an empty answer as
// an empty list rather than null.
func TestDiffStats_Success_SendsTheQueryAndPagesTheAnswer(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want []DiffStatOutput
	}{
		{"one file", `[{"path":"a.go","old_path":"a.go","additions":3,"deletions":1}]`, []DiffStatOutput{{Path: "a.go", OldPath: "a.go", Additions: 3, Deletions: 1}}},
		{"no difference", `[]`, []DiffStatOutput{}},
		{"null", `null`, []DiffStatOutput{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.EscapedPath() != "/api/v4/projects/42/repository/diff_stats" || r.URL.Query().Encode() != "from=a&to=b" {
					t.Errorf("request = %s?%s, want diff_stats?from=a&to=b", r.URL.EscapedPath(), r.URL.RawQuery)
				}
				testutil.RespondJSON(w, http.StatusOK, tc.body)
			}))
			out, err := DiffStats(t.Context(), client, DiffStatsInput{ProjectID: "42", From: "a", To: "b"})
			if err != nil {
				t.Fatalf("DiffStats() error: %v", err)
			}
			if out.DiffStats == nil || len(out.DiffStats) != len(tc.want) || (len(tc.want) > 0 && out.DiffStats[0] != tc.want[0]) {
				t.Errorf("DiffStats() = %#v, want %#v", out.DiffStats, tc.want)
			}
		})
	}
}

// TestDiffStats_PageAndPerPage_ReachTheQuery holds the page and the page size
// repository.diff_stats offers to the query GitLab reads them from, beside
// the two refs.
func TestDiffStats_PageAndPerPage_ReachTheQuery(t *testing.T) {
	client, recorder := testutil.RecordQueries(t, `[]`)
	if _, err := DiffStats(t.Context(), client, DiffStatsInput{
		ProjectID: "42", From: "a", To: "b", Page: 3, PerPage: 25,
	}); err != nil {
		t.Fatalf("DiffStats() error: %v", err)
	}
	for key, want := range map[string]string{"from": "a", "to": "b", "page": "3", "per_page": "25"} {
		t.Run(key, func(t *testing.T) {
			if got, sent := recorder.Param(key); !sent || got != want {
				t.Errorf("query %s = %q (sent %t), want %q", key, got, sent, want)
			}
		})
	}
}

// TestChangedPaths_NullAnswer_IsAnEmptyList holds a null answer to an empty
// list rather than null.
func TestChangedPaths_NullAnswer_IsAnEmptyList(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `null`)
	}))
	out, err := ChangedPaths(t.Context(), client, ChangedPathsInput{ProjectID: "42", From: "a", To: "b"})
	if err != nil || out.ChangedPaths == nil || len(out.ChangedPaths) != 0 {
		t.Fatalf("ChangedPaths() = %#v, %v, want an empty list", out.ChangedPaths, err)
	}
}

// TestDivergingCommits_Success_SendsTheQueryAndAnswersTheCounts holds the
// read to its route, to max_count sent only when set, and to the counts.
func TestDivergingCommits_Success_SendsTheQueryAndAnswersTheCounts(t *testing.T) {
	for _, tc := range []struct {
		name      string
		maxCount  int64
		wantQuery string
	}{
		{"every commit", 0, "from=main&to=feature"},
		{"capped", 10, "from=main&max_count=10&to=feature"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.EscapedPath() != "/api/v4/projects/42/repository/diverging_commits" || r.URL.Query().Encode() != tc.wantQuery {
					t.Errorf("request = %s?%s, want diverging_commits?%s", r.URL.EscapedPath(), r.URL.RawQuery, tc.wantQuery)
				}
				testutil.RespondJSON(w, http.StatusOK, `{"behind":3,"ahead":5}`)
			}))
			out, err := DivergingCommits(t.Context(), client, DivergingCommitsInput{ProjectID: "42", From: "main", To: "feature", MaxCount: tc.maxCount})
			if err != nil {
				t.Fatalf("DivergingCommits() error: %v", err)
			}
			if out.Behind != 3 || out.Ahead != 5 || out.MaxCount != tc.maxCount || out.From != "main" || out.To != "feature" {
				t.Errorf("DivergingCommits() = %+v, want behind 3 and ahead 5", out)
			}
		})
	}
}

// comparisonCall runs one of the three comparisons with the given refs, so
// the refusal tests can drive the three alike.
type comparisonCall func(ctx context.Context, client *gitlabclient.Client, project, from, to string) error

// comparisons are the three reads under their labels and flags.
var comparisons = []struct {
	name, op, flag string
	call           comparisonCall
}{
	{"changed paths", opChangedPaths, "repository_changed_paths_api", func(ctx context.Context, c *gitlabclient.Client, p, f, to string) error {
		_, err := ChangedPaths(ctx, c, ChangedPathsInput{ProjectID: toolutil.StringOrInt(p), From: f, To: to})
		return err
	}},
	{"diff stats", opDiffStats, "repository_diff_stats_api", func(ctx context.Context, c *gitlabclient.Client, p, f, to string) error {
		_, err := DiffStats(ctx, c, DiffStatsInput{ProjectID: toolutil.StringOrInt(p), From: f, To: to})
		return err
	}},
	{"diverging commits", opDivergingCommits, "repository_diverging_commits_api", func(ctx context.Context, c *gitlabclient.Client, p, f, to string) error {
		_, err := DivergingCommits(ctx, c, DivergingCommitsInput{ProjectID: toolutil.StringOrInt(p), From: f, To: to})
		return err
	}},
}

// TestComparisons_MissingArguments_AreRefusedBeforeAnyRequest holds each
// comparison to refusing a missing project or ref, naming it, without a
// request reaching GitLab.
func TestComparisons_MissingArguments_AreRefusedBeforeAnyRequest(t *testing.T) {
	for _, cmp := range comparisons {
		for _, tc := range []struct {
			name           string
			project, f, to string
			want           string
		}{
			{"no project", "", "a", "b", "project_id"},
			{"no from", "42", "", "b", "from is required"},
			{"no to", "42", "a", "", "to is required"},
		} {
			t.Run(cmp.name+"/"+tc.name, func(t *testing.T) {
				client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
				if err := cmp.call(t.Context(), client, tc.project, tc.f, tc.to); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("error = %v, want one naming %q", err, tc.want)
				}
			})
		}
	}
}

// TestComparisons_GitLabRefusals_CarryTheirHints holds each comparison to a
// 404 hint that names its feature flag and to another refusal without it.
func TestComparisons_GitLabRefusals_CarryTheirHints(t *testing.T) {
	for _, cmp := range comparisons {
		t.Run(cmp.name+"/not found names the flag", func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
			}))
			err := cmp.call(t.Context(), client, "42", "a", "b")
			if err == nil || !strings.Contains(err.Error(), cmp.flag) || !strings.Contains(err.Error(), "branch.list") {
				t.Errorf("error = %v, want the hint naming %s and branch.list", err, cmp.flag)
			}
		})
		t.Run(cmp.name+"/server error", func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusInternalServerError, `{"message":"boom"}`)
			}))
			err := cmp.call(t.Context(), client, "42", "a", "b")
			if err == nil || !strings.Contains(err.Error(), cmp.op) || strings.Contains(err.Error(), cmp.flag) {
				t.Errorf("error = %v, want one labeled %s without the flag hint", err, cmp.op)
			}
		})
	}
}

// TestComparisons_RequestNotBuilt_EndsTheRead verifies a request the client
// refuses to build ends each comparison with that error under its own
// operation, the comparison's one request being the refused one.
func TestComparisons_RequestNotBuilt_EndsTheRead(t *testing.T) {
	paths := map[string]string{
		opChangedPaths:     "/api/v4/projects/42/repository/changed_paths",
		opDiffStats:        "/api/v4/projects/42/repository/diff_stats",
		opDivergingCommits: "/api/v4/projects/42/repository/diverging_commits",
	}
	for _, cmp := range comparisons {
		t.Run(cmp.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := cmp.call(t.Context(), client, "42", "a", "b")
			refused.AssertOnly(t, err, http.MethodGet, paths[cmp.op])
			if err == nil || !strings.HasPrefix(err.Error(), cmp.op+":") {
				t.Errorf("error = %v, want it under %q", err, cmp.op)
			}
		})
	}
}

// TestComparisons_Context holds each comparison to returning at once on a
// cancelled context and to carrying the caller's context on its request.
func TestComparisons_Context(t *testing.T) {
	for _, cmp := range comparisons {
		t.Run(cmp.name+"/cancelled", func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := cmp.call(ctx, client, "42", "a", "b"); !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
		})
		t.Run(cmp.name+"/carries the context", func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			})
			if err := cmp.call(ctx, client, "42", "a", "b"); !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestDivergingCommits_NegativeMaxCount_IsRefused holds a negative max_count
// to a refusal before any request.
func TestDivergingCommits_NegativeMaxCount_IsRefused(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := DivergingCommits(t.Context(), client, DivergingCommitsInput{ProjectID: "42", From: "a", To: "b", MaxCount: -1})
	if err == nil || !strings.Contains(err.Error(), "max_count") {
		t.Fatalf("DivergingCommits() error = %v, want one naming max_count", err)
	}
}

// TestFormatComparisonMarkdown covers the three renders: the empty lists,
// the tables with every GitLab-authored cell escaped, and the card of the
// counts, each pointing at the canonical next actions.
func TestFormatComparisonMarkdown(t *testing.T) {
	for _, tc := range []struct {
		name  string
		md    string
		wants []string
	}{
		{
			name:  "changed paths empty",
			md:    FormatChangedPathsMarkdown(ChangedPathsOutput{From: "a", To: "b"}),
			wants: []string{"No changed paths"},
		},
		{
			name:  "diff stats empty",
			md:    FormatDiffStatsMarkdown(DiffStatsOutput{From: "a", To: "b"}),
			wants: []string{"No diff statistics"},
		},
		{
			name: "changed paths",
			md: FormatChangedPathsMarkdown(ChangedPathsOutput{
				From: "main", To: "feat",
				ChangedPaths: []ChangedPathOutput{{Status: "ADDED", Path: "a|b.go", NewMode: "100644"}},
			}),
			wants: []string{"## Changed Paths: main..feat (1)", "ADDED", "a&#124;b.go", actionDiffStats, actionCompare},
		},
		{
			name: "diff stats",
			md: FormatDiffStatsMarkdown(DiffStatsOutput{
				From: "main", To: "feat",
				DiffStats: []DiffStatOutput{{Path: "x|y", OldPath: "x|y", Additions: 4, Deletions: 2}},
			}),
			wants: []string{"## Diff Statistics: main..feat (1)", "x&#124;y", "| 4 | 2 |", actionChangedPaths},
		},
		{
			name:  "diverging",
			md:    FormatDivergingCommitsMarkdown(DivergingCommitsOutput{From: "main", To: "feat", Behind: 3, Ahead: 0, MaxCount: 10}),
			wants: []string{"## Diverging Commits: main..feat", "**Behind**: 3", "**Ahead**: 0", "**Max Count**: 10", actionMergeBase},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, want := range tc.wants {
				if !strings.Contains(tc.md, want) {
					t.Errorf("markdown lacks %q:\n%s", want, tc.md)
				}
			}
		})
	}
}
