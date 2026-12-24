// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// scopes_test.go covers what the lists and counts over a group and over the
// caller's instance Security Dashboard answer; the filters they take are
// filters_test.go's.
package vulnerabilities

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// answering returns a client whose GitLab answers every request with status
// and body.
func answering(t *testing.T, status int, body string) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, status, body)
	}))
}

// TestScopeLists_AnswerThePageGitLabSent reads one vulnerability and its page
// out of the place each scope's document answers it at.
func TestScopeLists_AnswerThePageGitLabSent(t *testing.T) {
	const connection = `{"nodes": [` + sampleVulnNode + `], "pageInfo": {"hasNextPage": true, "hasPreviousPage": false, "endCursor": "next", "startCursor": "first"}}`
	tests := []struct {
		name, body string
		call       func(*gitlabclient.Client) (ListOutput, error)
	}{
		{"group", `{"data": {"group": {"vulnerabilities": ` + connection + `}}}`, func(c *gitlabclient.Client) (ListOutput, error) {
			return GroupList(t.Context(), c, GroupListInput{GroupPath: "g"})
		}},
		{"instance", `{"data": {"vulnerabilities": ` + connection + `}}`, func(c *gitlabclient.Client) (ListOutput, error) {
			return InstanceList(t.Context(), c, InstanceListInput{})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := tt.call(answering(t, http.StatusOK, tt.body))
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if len(out.Vulnerabilities) != 1 || out.Vulnerabilities[0].ID != "gid://gitlab/Vulnerability/42" {
				t.Errorf("vulnerabilities = %+v, want vulnerability 42 alone", out.Vulnerabilities)
			}
			if !out.Pagination.HasNextPage || out.Pagination.EndCursor != "next" {
				t.Errorf("pagination = %+v, want the next page after the cursor GitLab sent", out.Pagination)
			}
		})
	}
}

// TestScopeCounts_AnswerEverySeverityAndTheTotal reads the counts out of the
// place each scope's document answers them at.
func TestScopeCounts_AnswerEverySeverityAndTheTotal(t *testing.T) {
	want := SeverityCountOutput{Critical: 1, High: 2, Medium: 3, Low: 4, Info: 5, Unknown: 6, Total: 21}
	tests := []struct {
		name, body string
		call       func(*gitlabclient.Client) (SeverityCountOutput, error)
	}{
		{"group", `{"data": {"group": {"vulnerabilitySeveritiesCount": ` + countsAnswer + `}}}`, func(c *gitlabclient.Client) (SeverityCountOutput, error) {
			return GroupSeverityCount(t.Context(), c, GroupSeverityCountInput{GroupPath: "g"})
		}},
		{"instance", `{"data": {"instanceSecurityDashboard": {"vulnerabilitySeveritiesCount": ` + countsAnswer + `}}}`, func(c *gitlabclient.Client) (SeverityCountOutput, error) {
			return InstanceSeverityCount(t.Context(), c, InstanceSeverityCountInput{})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := tt.call(answering(t, http.StatusOK, tt.body))
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if out.Critical != want.Critical || out.High != want.High || out.Medium != want.Medium || out.Low != want.Low ||
				out.Info != want.Info || out.Unknown != want.Unknown || out.Total != want.Total {
				t.Errorf("counts = %+v, want %+v", out, want)
			}
		})
	}
}

// TestScopes_NothingFound_IsAnErrorAndNeverAnEmptyAnswer covers every way
// GitLab answers nothing for a scope: a transport failure, a null owner with
// and without a reason, and a null list or count with no reason. None of them
// may read as a group or a dashboard with nothing to triage.
func TestScopes_NothingFound_IsAnErrorAndNeverAnEmptyAnswer(t *testing.T) {
	groupList := func(c *gitlabclient.Client) error {
		_, err := GroupList(t.Context(), c, GroupListInput{GroupPath: "g"})
		return err
	}
	groupCount := func(c *gitlabclient.Client) error {
		_, err := GroupSeverityCount(t.Context(), c, GroupSeverityCountInput{GroupPath: "g"})
		return err
	}
	instanceList := func(c *gitlabclient.Client) error {
		_, err := InstanceList(t.Context(), c, InstanceListInput{})
		return err
	}
	instanceCount := func(c *gitlabclient.Client) error {
		_, err := InstanceSeverityCount(t.Context(), c, InstanceSeverityCountInput{})
		return err
	}
	projectCount := func(c *gitlabclient.Client) error {
		_, err := SeverityCount(t.Context(), c, SeverityCountInput{ProjectPath: "g/p"})
		return err
	}
	const boom = `"errors": [{"message": "boom"}]`
	tests := []struct {
		name   string
		status int
		body   string
		call   func(*gitlabclient.Client) error
		want   string
	}{
		{"group list, transport", http.StatusForbidden, `{"message": "403 Forbidden"}`, groupList, "403 Forbidden"},
		{"group list, no group", http.StatusOK, `{"data": {"group": null}}`, groupList, `group "g" not found, or this token cannot read it`},
		{"group list, no group and a reason", http.StatusOK, `{"data": {"group": null}, ` + boom + `}`, groupList, "boom"},
		{"group list, null list", http.StatusOK, `{"data": {"group": {"vulnerabilities": null}}}`, groupList, "unknown rather than none"},
		{"group count, transport", http.StatusForbidden, `{"message": "403 Forbidden"}`, groupCount, "403 Forbidden"},
		{"group count, no group", http.StatusOK, `{"data": {"group": null}}`, groupCount, `group "g" not found, or this token cannot read it`},
		{"group count, null count", http.StatusOK, `{"data": {"group": {"vulnerabilitySeveritiesCount": null}}}`, groupCount, "unknown rather than zero"},
		{"instance list, transport", http.StatusForbidden, `{"message": "403 Forbidden"}`, instanceList, "403 Forbidden"},
		{"instance list, null list", http.StatusOK, `{"data": {"vulnerabilities": null}}`, instanceList, "unknown rather than none"},
		{"instance count, transport", http.StatusForbidden, `{"message": "403 Forbidden"}`, instanceCount, "403 Forbidden"},
		{"instance count, no dashboard", http.StatusOK, `{"data": {"instanceSecurityDashboard": null}}`, instanceCount, "your instance Security Dashboard not found"},
		{"instance count, no dashboard and a reason", http.StatusOK, `{"data": {"instanceSecurityDashboard": null}, ` + boom + `}`, instanceCount, "boom"},
		{"project count, null count", http.StatusOK, `{"data": {"project": {"vulnerabilitySeveritiesCount": null}}}`, projectCount, "unknown rather than zero"},
		{"project count, a reason", http.StatusOK, `{"data": {"project": null}, ` + boom + `}`, projectCount, "boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call(answering(t, tt.status, tt.body))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one holding %q", err, tt.want)
			}
		})
	}
}

// TestScopes_FailedRequest_IsNotBlamedOnTheCallersAccess fails each list and
// count the ways a request fails, none of which says anything of the caller's
// role or of the license: GitLab's GraphQL endpoint answers a caller without
// them with HTTP 200. Naming them sent the caller of a GitLab that was down
// after access it had.
func TestScopes_FailedRequest_IsNotBlamedOnTheCallersAccess(t *testing.T) {
	failures := []struct {
		name, body string
		status     int
	}{
		{"an outage", `{"message": "500 Internal Server Error"}`, http.StatusInternalServerError},
		{"a refused token", `{"errors": [{"message": "Invalid token"}]}`, http.StatusUnauthorized},
		{"an account GitLab does not serve", `{"errors": [{"message": "API not accessible for user"}]}`, http.StatusForbidden},
	}
	for _, scope := range filterScopes() {
		for _, failure := range failures {
			t.Run(scope.action+", "+failure.name, func(t *testing.T) {
				specs := ActionSpecs(answering(t, failure.status, failure.body))
				called := slices.IndexFunc(specs, func(spec toolutil.ActionSpec) bool { return spec.Name == scope.action })
				if called < 0 {
					t.Fatalf("the package has no action %q", scope.action)
				}
				_, err := specs[called].Route.Handler(t.Context(), scope.base)
				if err == nil {
					t.Fatal("error = nil, want the failure reported")
				}
				for _, blamed := range []string{"Developer role", "Ultimate", "security features"} {
					if strings.Contains(err.Error(), blamed) {
						t.Errorf("error = %v, which blames %q for it", err, blamed)
					}
				}
			})
		}
	}
}

// TestSeverityCounts_NullCount_NamesTheRoleWhereOneIsNeeded holds the advice
// about a role and a license to the answer that means one is missing. Any
// user may count their own dashboard, so a null count of it is unexplained,
// and only a project has a security feature somebody can turn off, which an
// owner on Ultimate must not read as a role or a license they lack.
func TestSeverityCounts_NullCount_NamesTheRoleWhereOneIsNeeded(t *testing.T) {
	for _, scope := range filterScopes() {
		if scope.list {
			continue
		}
		t.Run(scope.action, func(t *testing.T) {
			scope.answer = strings.Replace(scope.answer, countsAnswer, "null", 1)
			_, _, err := runScope(t, scope, scope.base)
			if err == nil {
				t.Fatal("error = nil, want the count reported as unknown")
			}
			if named := strings.Contains(err.Error(), "Developer or Security Manager role"); named == scope.instance {
				t.Errorf("error = %v, naming the role is %v", err, named)
			}
			project := !scope.group && !scope.instance
			if named := strings.Contains(err.Error(), "Security and compliance feature is turned off"); named != project {
				t.Errorf("error = %v, naming the feature is %v", err, named)
			}
		})
	}
}

// TestFormatListMarkdown_ProjectColumn_IsWhereProjectsMix lists two projects'
// vulnerabilities of one title at each scope. Only a project's own list can
// leave the project out: at the other two, rows from different projects
// would read alike.
func TestFormatListMarkdown_ProjectColumn_IsWhereProjectsMix(t *testing.T) {
	const (
		nodes = `"nodes": [
			{"id": "gid://gitlab/Vulnerability/1", "title": "XSS", "project": {"id": "gid://gitlab/Project/1", "name": "App", "fullPath": "g/app"}},
			{"id": "gid://gitlab/Vulnerability/2", "title": "XSS", "project": {"id": "gid://gitlab/Project/2", "name": "Web", "fullPath": "g/a|b"}},
			{"id": "gid://gitlab/Vulnerability/3", "title": "XSS", "severity": "LOW", "project": null}]`
		header = "| ID | Project | Severity | Title | State |"
	)
	for _, scope := range filterScopes() {
		if !scope.list {
			continue
		}
		t.Run(scope.action, func(t *testing.T) {
			scope.answer = strings.Replace(scope.answer, `"nodes": []`, nodes, 1)
			out, _, err := runScope(t, scope, scope.base)
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			card := FormatListMarkdown(out.(ListOutput))
			mixed := scope.group || scope.instance
			for _, want := range []string{
				header,
				"| `gid://gitlab/Vulnerability/1` | g/app |",
				"| `gid://gitlab/Vulnerability/2` | g/a&#124;b |",
				"| `gid://gitlab/Vulnerability/3` |  |",
			} {
				t.Run(want, func(t *testing.T) {
					if got := strings.Contains(card, want); got != mixed {
						t.Errorf("the list holding %q is %v, want %v:\n%s", want, got, mixed, card)
					}
				})
			}
		})
	}
}

// TestLists_ComplexityAtTheLargestPage_StaysWithinWhatGitLabAllows holds every
// list to the 250 GitLab refuses an authenticated query beyond, at the
// largest page this server asks for and with every filter given. The figure
// is pinned rather than bounded: GitLab.com measured the project's list at
// 235, scanner.id adds one to each of its nodes and so two to the page, and a
// selection that moves the figure has to be measured again. The instance's
// list has no project around it, which is the one it costs less.
func TestLists_ComplexityAtTheLargestPage_StaysWithinWhatGitLabAllows(t *testing.T) {
	want := map[string]int{"list": 237, specGroupList: 237, specInstanceList: 236}
	for _, scope := range filterScopes() {
		if !scope.list {
			continue
		}
		t.Run(scope.action, func(t *testing.T) {
			params := maps.Clone(scope.base)
			params["first"] = float64(100)
			for _, filter := range scope.filters() {
				if filter.param != "due_date_wildcard" && filter.param != "tracked_refs_scope" {
					params[filter.param] = filter.value
				}
			}
			_, sent, err := runScope(t, scope, params)
			if err != nil {
				t.Fatalf("%s() error = %v", scope.action, err)
			}
			got, err := testutil.GitLabQueryComplexity(sent.Query, sent.Variables)
			if err != nil {
				t.Fatalf("GitLabQueryComplexity() error = %v", err)
			}
			if got != want[scope.action] || got > testutil.GitLabAuthenticatedMaxComplexity {
				t.Errorf("a page of 100 costs %d, want the %d measured, within the %d GitLab allows", got, want[scope.action], testutil.GitLabAuthenticatedMaxComplexity)
			}
		})
	}
}

// TestScopes_NoGroupPath_IsRefusedBeforeAnyRequest covers the one input the
// group actions require.
func TestScopes_NoGroupPath_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a call with no group_path sent a request")
	}))
	if _, err := GroupList(t.Context(), client, GroupListInput{}); err == nil || !strings.Contains(err.Error(), "group_path") {
		t.Errorf("GroupList() error = %v, want group_path required", err)
	}
	if _, err := GroupSeverityCount(t.Context(), client, GroupSeverityCountInput{}); err == nil || !strings.Contains(err.Error(), "group_path") {
		t.Errorf("GroupSeverityCount() error = %v, want group_path required", err)
	}
}

// TestScopes_HandlerContext_IsTheRequests holds each of the four to the
// context its caller gave.
func TestScopes_HandlerContext_IsTheRequests(t *testing.T) {
	for _, scope := range filterScopes() {
		if !scope.group && !scope.instance {
			continue
		}
		t.Run(scope.action, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, scope.answer)
			})
			for _, spec := range ActionSpecs(client) {
				if spec.Name != scope.action {
					continue
				}
				if _, err := spec.Route.Handler(ctx, scope.base); err == nil {
					t.Error("error = nil, want the cancellation")
				}
			}
		})
	}
}
