// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mergerequests

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes the two dependency reads send, for merge request !7 of project
// 42 and its dependency 5.
const (
	blockeesPath   = "/api/v4/projects/42/merge_requests/7/blockees"
	dependencyPath = "/api/v4/projects/42/merge_requests/7/blocks/5"
)

// dependencyAnswer is one dependency as
// EE::API::Entities::MergeRequestDependency renders it: merge request !7
// blocks !9, whose title a Markdown table would break on.
const dependencyAnswer = `{
	"id":5,"project_id":42,
	"blocking_merge_request":{"id":700,"iid":7,"project_id":42,"title":"blocker","state":"opened","web_url":"https://gitlab.example.com/g/p/-/merge_requests/7"},
	"blocked_merge_request":{"id":900,"iid":9,"project_id":42,"title":"waits | here","state":"opened","web_url":"https://gitlab.example.com/g/p/-/merge_requests/9"}
}`

// TestListBlockees_SendsTheRouteAndDecodesThePage asserts that the list
// sends GET .../blockees with the page params the caller gave and none it did
// not, and that each dependency reaches the output with its blocked end,
// which client-go's struct does not model, and GitLab's pagination.
func TestListBlockees_SendsTheRouteAndDecodesThePage(t *testing.T) {
	cases := []struct {
		name  string
		input BlockeesInput
		want  url.Values
	}{
		{name: "no page given", input: BlockeesInput{ProjectID: "42", MRIID: 7}, want: url.Values{}},
		{name: "page and per_page", input: BlockeesInput{ProjectID: "42", MRIID: 7, PaginationInput: toolutil.PaginationInput{Page: 2, PerPage: 1}}, want: url.Values{"page": {"2"}, "per_page": {"1"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotQuery url.Values
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != blockeesPath {
					testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
					return
				}
				gotQuery = r.URL.Query()
				testutil.RespondJSONWithPagination(w, http.StatusOK, "["+dependencyAnswer+"]",
					testutil.PaginationHeaders{Page: "2", PerPage: "1", Total: "2", TotalPages: "2", PrevPage: "1"})
			}))
			out, err := ListBlockees(context.Background(), client, tc.input)
			if err != nil {
				t.Fatalf("ListBlockees() unexpected error: %v", err)
			}
			assertExactQuery(t, gotQuery, tc.want)
			if len(out.Blockees) != 1 {
				t.Fatalf("Blockees = %+v, want one", out.Blockees)
			}
			d := out.Blockees[0]
			if d.ID != 5 || d.BlockedMergeRequest == nil || d.BlockedMergeRequest.IID != 9 || d.BlockingMergeRequest == nil || d.BlockingMergeRequest.IID != 7 {
				t.Errorf("blockee = %+v, want dependency 5 with !7 blocking !9", d)
			}
			if out.Pagination.Page != 2 || out.Pagination.TotalItems != 2 || out.Pagination.HasMore {
				t.Errorf("Pagination = %+v, want page 2 of 2, no more", out.Pagination)
			}
		})
	}
}

// assertExactQuery holds a request's query to exactly the params want names,
// each with every value it lists, in order.
func assertExactQuery(t *testing.T, got, want url.Values) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("query = %v, want %v", got, want)
	}
	for key, values := range want {
		if strings.Join(got[key], ",") != strings.Join(values, ",") {
			t.Errorf("query %s = %q, want %q", key, got[key], values)
		}
	}
}

// TestGetDependency_SendsTheRouteAndDecodesBothEnds asserts that the read
// sends GET .../blocks/:block_id and publishes both merge requests.
func TestGetDependency_SendsTheRouteAndDecodesBothEnds(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != dependencyPath {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, dependencyAnswer)
	}))
	out, err := GetDependency(context.Background(), client, GetDependencyInput{ProjectID: "42", MRIID: 7, BlockID: 5})
	if err != nil {
		t.Fatalf("GetDependency() unexpected error: %v", err)
	}
	if out.ID != 5 || out.ProjectID != 42 || out.BlockingMergeRequest == nil || out.BlockingMergeRequest.Title != "blocker" ||
		out.BlockedMergeRequest == nil || out.BlockedMergeRequest.Title != "waits | here" {
		t.Errorf("dependency = %+v, want both ends GitLab sent", out)
	}
}

// TestDependencyReads_RefusedBeforeAnyRequest asserts that a call missing an
// identifier, or with a context already canceled, is refused without
// anything reaching GitLab, which the forbidding mock checks.
func TestDependencyReads_RefusedBeforeAnyRequest(t *testing.T) {
	cases := []struct {
		name string
		ctx  func(*testing.T) context.Context
		call func(context.Context, *gitlabclient.Client) error
		want string
	}{
		{name: "blockees without project", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := ListBlockees(ctx, client, BlockeesInput{MRIID: 7})
			return err
		}, want: "project_id is required"},
		{name: "blockees without merge request", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := ListBlockees(ctx, client, BlockeesInput{ProjectID: "42"})
			return err
		}, want: "merge_request_iid"},
		{name: "dependency without block", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := GetDependency(ctx, client, GetDependencyInput{ProjectID: "42", MRIID: 7})
			return err
		}, want: "block_id"},
		{name: "dependency canceled", ctx: testutil.CancelledCtx, call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := GetDependency(ctx, client, GetDependencyInput{ProjectID: "42", MRIID: 7, BlockID: 5})
			return err
		}, want: context.Canceled.Error()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.ctx != nil {
				ctx = tc.ctx(t)
			}
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if err := tc.call(ctx, client); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one naming %q", err, tc.want)
			}
		})
	}
}

// TestDependencyReads_Refusals_CarryTheirHint asserts that a dependency GitLab
// does not know names the dependency's own ID, a refusal names the license,
// and a server error carries neither.
func TestDependencyReads_Refusals_CarryTheirHint(t *testing.T) {
	cases := []struct {
		name   string
		status int
		want   string
		absent string
	}{
		{name: "unknown dependency", status: http.StatusNotFound, want: hintDependencyID, absent: hintDependenciesPremium},
		{name: "refused", status: http.StatusForbidden, want: hintDependenciesPremium, absent: hintDependencyID},
		{name: "server error", status: http.StatusInternalServerError, want: opGetDependency, absent: hintDependencyID},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, `{"message":"refused"}`)
			}))
			_, err := GetDependency(context.Background(), client, GetDependencyInput{ProjectID: "42", MRIID: 7, BlockID: 5})
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), tc.absent) {
				t.Errorf("error = %v, want one carrying %q and not %q", err, tc.want, tc.absent)
			}
		})
	}
}

// TestListBlockees_NotFound_NamesTheMergeRequest asserts that a 404 of the
// list sends the caller to verify the merge request.
func TestListBlockees_NotFound_NamesTheMergeRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	_, err := ListBlockees(context.Background(), client, BlockeesInput{ProjectID: "42", MRIID: 7})
	if err == nil || !strings.Contains(err.Error(), hintVerifyMR) {
		t.Errorf("error = %v, want one carrying %q", err, hintVerifyMR)
	}
}

// TestDependencyReads_PassTheCallersContext asserts that both requests carry
// the caller's context: the mock cancels it on arrival, so only a request
// that carried it returns promptly with the cancellation.
func TestDependencyReads_PassTheCallersContext(t *testing.T) {
	t.Run("blockees", func(t *testing.T) {
		ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
		})
		if _, err := ListBlockees(ctx, client, BlockeesInput{ProjectID: "42", MRIID: 7}); !errors.Is(err, context.Canceled) {
			t.Errorf("ListBlockees error = %v, want context.Canceled", err)
		}
	})
	t.Run("dependency", func(t *testing.T) {
		ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, dependencyAnswer)
		})
		if _, err := GetDependency(ctx, client, GetDependencyInput{ProjectID: "42", MRIID: 7, BlockID: 5}); !errors.Is(err, context.Canceled) {
			t.Errorf("GetDependency error = %v, want context.Canceled", err)
		}
	})
}

// TestFormatBlockeesMarkdown_RendersTheBlockedEnd asserts that the table
// links the blocked merge request, escapes its title, names the dependency
// read in its footer, and that an empty page says so.
func TestFormatBlockeesMarkdown_RendersTheBlockedEnd(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "["+dependencyAnswer+"]")
	}))
	out, err := ListBlockees(context.Background(), client, BlockeesInput{ProjectID: "42", MRIID: 7})
	if err != nil {
		t.Fatalf("ListBlockees() unexpected error: %v", err)
	}
	md := FormatBlockeesMarkdown(out)
	for _, want := range []string{"Blocked MRs", "[!9](https://gitlab.example.com/g/p/-/merge_requests/9)", "waits &#124; here", actionMRDependencyGet} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown does not hold %q:\n%s", want, md)
			}
		})
	}
	if got := FormatBlockeesMarkdown(BlockeesOutput{}); !strings.Contains(got, "No merge requests blocked by this one found") {
		t.Errorf("empty markdown = %q", got)
	}
}

// TestDependencies_EmbeddedUsers_ArePublishedWhole pins that the author of
// either end of a merge request dependency, which GitLab renders with
// MergeRequestAuthor as on every MergeRequestBasic, carries the public_email,
// locked and bot client-go's BasicUser does not model, on every handler that
// answers with a dependency.
func TestDependencies_EmbeddedUsers_ArePublishedWhole(t *testing.T) {
	end := `{"id":2,"iid":2,"project_id":42,"author":` + testutil.EmbeddedUserJSON + `}`
	dependency := `{"id":5,"blocking_merge_request":` + end + `,"blocked_merge_request":` + end + `,"project_id":42}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v4/projects/42/merge_requests/1/blockees", "GET /api/v4/projects/42/merge_requests/1/blocks":
			testutil.RespondJSON(w, http.StatusOK, "["+dependency+"]")
		case "POST /api/v4/projects/42/merge_requests/1/blocks":
			testutil.RespondJSON(w, http.StatusCreated, dependency)
		case "GET /api/v4/projects/42/merge_requests/1/blocks/5":
			testutil.RespondJSON(w, http.StatusOK, dependency)
		default:
			http.NotFound(w, r)
		}
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "blockees", Users: 2, Bots: 2, Call: func() (any, error) {
			return ListBlockees(t.Context(), client, BlockeesInput{ProjectID: "42", MRIID: 1})
		}},
		{Name: "dependency", Users: 2, Bots: 2, Call: func() (any, error) {
			return GetDependency(t.Context(), client, GetDependencyInput{ProjectID: "42", MRIID: 1, BlockID: 5})
		}},
		{Name: "dependencies", Users: 2, Bots: 2, Call: func() (any, error) {
			return GetDependencies(t.Context(), client, GetDependenciesInput{ProjectID: "42", MRIID: 1})
		}},
		{Name: "create dependency", Users: 2, Bots: 2, Call: func() (any, error) {
			return CreateDependency(t.Context(), client, DependencyInput{ProjectID: "42", MRIID: 1, BlockingMergeRequestID: 2})
		}},
	})
}

// TestDependencies_ForkCollaborationKeys_AreReadFromTheCapture pins that
// allow_collaboration and allow_maintainer_to_push, which MergeRequestBasic
// sends only for a merge request from a fork and client-go's
// BlockingMergeRequest does not model, reach each end of a dependency that
// carries them, and stay absent on an end that does not.
func TestDependencies_ForkCollaborationKeys_AreReadFromTheCapture(t *testing.T) {
	const dependency = `{"id":5,"project_id":42,` +
		`"blocking_merge_request":{"id":700,"iid":7,"allow_collaboration":true,"allow_maintainer_to_push":true},` +
		`"blocked_merge_request":{"id":900,"iid":9,"allow_collaboration":false,"allow_maintainer_to_push":false}}`
	const sameProject = `{"id":6,"project_id":42,"blocking_merge_request":{"id":701,"iid":8},"blocked_merge_request":{"id":901,"iid":10}}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case dependencyPath:
			testutil.RespondJSON(w, http.StatusOK, dependency)
		case blockeesPath:
			testutil.RespondJSON(w, http.StatusOK, "["+dependency+","+sameProject+"]")
		default:
			http.NotFound(w, r)
		}
	}))
	isBool := func(got *bool, want bool) bool { return got != nil && *got == want }
	assertFork := func(t *testing.T, d DependencyOutput) {
		t.Helper()
		blocking, blocked := d.BlockingMergeRequest, d.BlockedMergeRequest
		if !isBool(blocking.AllowCollaboration, true) || !isBool(blocking.AllowMaintainerToPush, true) {
			t.Errorf("blocking = %+v, want both fork keys true", blocking)
		}
		if blocked == nil || !isBool(blocked.AllowCollaboration, false) || !isBool(blocked.AllowMaintainerToPush, false) {
			t.Errorf("blocked = %+v, want both fork keys false", blocked)
		}
	}
	t.Run("get", func(t *testing.T) {
		out, err := GetDependency(t.Context(), client, GetDependencyInput{ProjectID: "42", MRIID: 7, BlockID: 5})
		if err != nil {
			t.Fatalf("GetDependency() error = %v", err)
		}
		assertFork(t, out)
	})
	t.Run("list", func(t *testing.T) {
		out, err := ListBlockees(t.Context(), client, BlockeesInput{ProjectID: "42", MRIID: 7})
		if err != nil {
			t.Fatalf("ListBlockees() error = %v", err)
		}
		if len(out.Blockees) != 2 {
			t.Fatalf("blockees = %d, want 2", len(out.Blockees))
		}
		assertFork(t, out.Blockees[0])
		other := out.Blockees[1]
		if other.BlockingMergeRequest.AllowCollaboration != nil || other.BlockedMergeRequest.AllowMaintainerToPush != nil {
			t.Errorf("same-project dependency = %+v, want no fork keys", other)
		}
	})
}
