// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build orbitlive

// Package orbit contains live integration tests against the GitLab Orbit
// Knowledge Graph on GitLab.com. The tests reach the real sources each of the
// fifteen handlers in internal/tools/orbit reads (no httptest mocks): GitLab's
// GraphQL API for the status, the schema, a namespace's indexing status and the
// query templates; the Orbit MCP endpoint at
// https://gitlab.com/api/v4/orbit/mcp for the tool list, the query language,
// the schema's compact text, the response format and the command list; and the
// Orbit REST routes for the rest. Those are POST /api/v4/orbit/query, the one
// route of the six the first six handlers used that GitLab.com still serves
// after removing the others on 2026-10-27 and -28, and the ones the nine reads
// added after them send: POST /orbit/query/:name, POST /orbit/context, GET
// /orbit/grep and GET /orbit/skills with the routes of one skill and one of its
// files below it.
//
// # Access
//
// Since Orbit's general availability on 2026-10-29, GitLab.com answers a
// namespace's indexing status and a query only for a top-level group with the
// orbit_promo add-on or a running Orbit trial; the plan no longer counts. The
// fixture namespace lost it at 09:22 UTC that day. The service status, the
// schema, the tool list and the query language answered the account without
// it until about 09:32 UTC, and by 09:51 UTC GitLab.com answered the service
// status null and the Orbit MCP endpoint 403 as well. So every subtest skips
// with GitLab's answer when GitLab.com does not serve Orbit to the token, and
// fails on any other error, which says something about the handler: one that
// needs the fixture namespace runs under [requireOrbitServed], which skips on
// an index the handler does not report only when GitLab, asked for the
// namespace's index again outside the handler, answers it null too, and one
// that needs only the account (the status, the schema, the tool list and the
// query language) under [skipUnlessServed], which skips on a null the handler
// reports only when GitLab, asked for the same field again outside the
// handler, answers it null too. The nine reads
// [TestOrbitLiveGitLabCom_CatalogSearchAndContext] runs all sit under
// [requireOrbitServed], the ones that name no namespace included: GitLab.com
// answers the skills, the named queries, the context and the search only to a
// user with an Orbit-enabled namespace. The top-level group's Orbit access and
// trial answer either way, since they are what says which, so
// [testOrbitLiveAccess] always runs; GitLab answers them to the group's Owner
// alone, so it skips, naming the token's role, when GitLab answers them null
// to a token below Owner that it serves Orbit to through a subgroup, as
// gitlab-community does the fixture account since 2026-12-07.
//
// Under gitlab-community the fixture account is a Developer of projects
// somebody else created, and cmd/orbit_fixtures setup makes the fixture merge
// request only when main lets Developers push (the commit of the fixture
// tree) and merge (the squash merge); a step GitLab refuses it is listed as
// undone. So the four subtests that read that merge request run under
// [mergedFixtureRun], which skips on an answer with no row only when GitLab,
// asked outside the handlers, holds no such merge request, reports the
// token's role there as Developer and reports a main that withholds the push
// or the merge from Developers; every other empty answer still fails.
//
// # Build tag
//
// All tests are gated behind the `orbitlive` build tag so they never run
// in the default `go test ./...` sweep. Run them explicitly with:
//
//	set -a && . ./.env && set +a && \
//	  go test -tags orbitlive -count=1 -v -timeout 240s ./test/e2e/orbit/
//
// Or end-to-end (provisions fixtures, waits for the indexer, runs the
// tests) via the project Make target:
//
//	set -a && . ./.env && set +a && \
//	  make test-e2e-gitlab-com
//
// # Required environment
//
//   - GITLAB_COM_TOKEN — a GitLab.com personal access token with api scope,
//     used to authenticate every request.
//   - GITLAB_COM_READ_API_TOKEN: optional. A GitLab.com personal access
//     token carrying read_api and not api; with it, one more test measures
//     that the query route accepts that scope.
//   - ORBIT_FIXTURES_NAMESPACE: optional. Overrides the default
//     `gitlab-community/community-projects/jmrp` namespace against which the
//     fixture-driven subtests run. Set this when developing against your
//     own GitLab.com namespace.
//
// # The query language
//
// Every query here is written in GQL, the read-only openCypher 9 based
// language GitLab.com compiles every query in since it turned
// orbit_gql_queries on for everyone at 01:06 UTC on 2026-10-15, and which
// orbit.dsl describes from the query_graph command GitLab.com publishes: one
// MATCH ... RETURN statement, every node labeled and at least one bounded by
// its id or a literal property, a relationship type after a colon, WHERE with
// AND and NOT, aggregates aliased to be sorted by, SKIP and LIMIT for a page,
// and ANY SHORTEST over named relationship types for a path. Each was answered
// 200 by GitLab.com against jmrp-oss/orbit-fixtures on 2026-10-26, or on
// 2026-10-29 for the two GitLab.com changed in between: PAGE gave way to SKIP
// and LIMIT (issue 1527), and a shortest path must name its relationship types
// (issue 1528). A query GitLab cannot compile fails its subtest by name
// ([liveQuery]), and TestOrbitLiveGitLabCom_DSL fails when GitLab.com stops
// describing the query command as GQL (issue 1414). A query written in the
// JSON DSL this suite used until then, which GitLab.com removed on
// 2026-10-27, is refused, and a subtest holds what a caller is told about it.
//
// No project, user or namespace id is written down: each is found by its
// path in the fixture namespace, since re-provisioning the fixtures gives
// them new ids. A path is written into a query between single quotes as it
// is: a GitLab path holds letters, digits, dots, dashes, underscores and
// slashes, none of which a GQL string literal has to escape.
//
// # Layout
//
// The test file uses the external `orbit_test` package so it is
// co-located with the rest of the e2e surface and can be run or evolved
// independently of the GitLab suite in test/e2e/gitlab/.
// See docs/development/orbit-fixtures.md for the fixture layout, the
// data the fixture-driven subtests expect, and the Orbit indexer
// eventually-consistent caveat.
package orbit_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/e2erelease"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actiongrants"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/files"
	orbit "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/orbit" // the package under test, imported from outside it (see Layout above)
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// liveGitLabComURL is the base URL for the real GitLab.com REST API
// exercised by every handler test in this file. Pinned to gitlab.com
// (no override) because GitLab.com is where this server serves the Orbit
// reads: a self-managed instance serves the Knowledge Graph API only once its
// Orbit service is configured, and this server offers one none of them.
const liveGitLabComURL = "https://gitlab.com"

// queryCommand is the Orbit command a graph query runs as, whose description
// orbit.dsl publishes as the query language. TestOrbitLiveGitLabCom_DSL holds
// that description to GQL, so GitLab.com describing another language fails
// the suite rather than the guidance going stale in silence.
const queryCommand = "query_graph"

// Fixture project names created under <namespace>/ by
// cmd/orbit_fixtures. kg-fixtures populates the Project,
// MergeRequest, File, Milestone and Pipeline entities; security-fixtures
// populates the Vulnerability and Finding entities. See
// docs/development/orbit-fixtures.md for the full layout.
const (
	kgFixturesProjectPath       = "kg-fixtures"
	securityFixturesProjectPath = "security-fixtures"
	// fixtureBranch is the source branch of the squash-merged merge
	// request the setup script creates in kg-fixtures.
	fixtureBranch = "feature/restock-helper"
	// seedIssueTitle is the title of the kg-fixtures issue that says
	// "seed", the first of fixtureIssues in cmd/orbit_fixtures, which finds
	// it by title and creates it when it is missing, under whatever number
	// GitLab gives it.
	seedIssueTitle = "Add reserve_stock seed helper"
)

// commandActionsWanted is the action of this server each command GitLab's
// Orbit MCP endpoint served on 2026-10-29 is run by, as orbit.command_list
// publishes it.
var commandActionsWanted = map[string]string{
	queryCommand:          "orbit.query",
	"get_graph_schema":    "orbit.schema",
	"get_response_format": "orbit.response_format",
}

// fixtureIssueToken returns the reference of the kg-fixtures issue titled
// [seedIssueTitle], read by its title, since the setup creates a missing one
// without choosing its number.
func fixtureIssueToken(ctx context.Context, client *gitlabclient.Client, namespace string) (string, error) {
	project := projectPath(namespace, kgFixturesProjectPath)
	issues, _, err := client.GL().Issues.ListProjectIssues(project, &gl.ListProjectIssuesOptions{
		Search: new(seedIssueTitle),
		In:     new("title"),
	}, gl.WithContext(ctx))
	if err != nil {
		return "", fmt.Errorf("list the issues of %s titled %q: %w", project, seedIssueTitle, err)
	}
	for _, issue := range issues {
		if issue.Title == seedIssueTitle {
			return fmt.Sprintf("%s#%d", project, issue.IID), nil
		}
	}
	return "", fmt.Errorf("%s holds no issue titled %q: run make orbit-setup-fixtures", project, seedIssueTitle)
}

// newLiveClient creates a GitLab.com client using the GITLAB_COM_TOKEN
// environment variable, skipping the test when the token is unset.
// Used as the shared client for every handler exercised in this file.
func newLiveClient(t *testing.T) *gitlabclient.Client {
	t.Helper()
	token := os.Getenv("GITLAB_COM_TOKEN")
	if token == "" {
		t.Skip("GITLAB_COM_TOKEN not set; skipping live test against gitlab.com")
	}
	client, err := gitlabclient.NewClientWithToken(liveGitLabComURL, token, false)
	if err != nil {
		t.Fatalf("NewClientWithToken: %v", err)
	}
	return client
}

// summarize runs a single live check under a 60s timeout, logs a
// short PASS/FAIL summary, and records the result as a subtest of t.
// The fn is expected to return a JSON-marshalable value or an error. An
// error wrapping [errNotServed], which only [skipUnlessServed] returns,
// [errNotOwner], which only [topLevelAccess] returns, or [errSetupWithheld],
// which only [mergedFixtureRun] returns, skips the subtest with GitLab's
// answer instead of failing it.
//
// The 60s budget is wide enough to absorb a slow /api/v4/orbit/query
// response (a shortest path can scan a non-trivial slice of the graph
// even bounded at three hops); the Orbit knowledge graph service is the
// slowest of the sources read. Tighter budgets (e.g. 30s) produced flaky
// CI on a re-run right after setup, when the indexer had only just
// finished catching up.
func summarize(t *testing.T, name string, fn func(context.Context) (any, error)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		out, err := fn(ctx)
		if errors.Is(err, errNotServed) || errors.Is(err, errNotOwner) || errors.Is(err, errSetupWithheld) {
			t.Skipf("SKIP %s: %v", name, err)
		}
		if err != nil {
			t.Errorf("FAIL %s: %v", name, err)
			return
		}
		b, mErr := json.Marshal(out)
		if mErr != nil {
			t.Logf("OK %s (non-JSON output): %T", name, out)
			return
		}
		preview := string(b)
		if len(preview) > 400 {
			preview = preview[:400] + "...(truncated)"
		}
		t.Logf("OK %s: %s", name, preview)
	})
}

// refusalCodes are the codes Workhorse answers a query it would not run with
// for a fault in the query itself, which orbit.query passes on as GitLab's
// own words (internal/toolutil, the Workhorse query refusal).
var refusalCodes = []string{"{code: compile_error}", "{code: validation_error}"}

// errQueryRefused is what [liveQuery] wraps a refused query in.
var errQueryRefused = errors.New("GitLab refused to compile a query this suite asks, so it is written in a shape the GQL GitLab.com compiles does not accept: read orbit.dsl and correct it")

// liveQuery runs one GQL statement through the handler. Every query here is
// one GitLab.com ran, so a refusal GitLab writes for a fault in the query is
// not an answer to log: it means the language moved or a query here is
// wrong, and the subtest fails saying which (issue 1031, where the suite's
// queries had been refused this way while the handler's own checks passed
// them, and issue 1414, where GitLab.com stopped reading the language they
// were written in).
func liveQuery(ctx context.Context, client *gitlabclient.Client, query string) (orbit.QueryOutput, error) {
	return liveQueryAs(ctx, client, orbit.QueryInput{Query: query})
}

// liveQueryAs is [liveQuery] with the whole input, for a query that asks for
// a response format of its own.
func liveQueryAs(ctx context.Context, client *gitlabclient.Client, input orbit.QueryInput) (orbit.QueryOutput, error) {
	out, err := orbit.Query(ctx, client, input)
	if err != nil {
		for _, code := range refusalCodes {
			if strings.Contains(err.Error(), code) {
				return out, fmt.Errorf("%w: %w", errQueryRefused, err)
			}
		}
	}
	return out, err
}

// queryRun returns the subtest body that runs one GQL statement and logs
// what came back.
func queryRun(client *gitlabclient.Client, query string) func(context.Context) (any, error) {
	return func(ctx context.Context) (any, error) {
		out, err := liveQuery(ctx, client, query)
		if err != nil {
			return nil, err
		}
		return rowSummary(out), nil
	}
}

// rowSummary is the one-line summary a query subtest logs.
func rowSummary(out orbit.QueryOutput) string {
	return fmt.Sprintf("query_type=%s row_count=%d", out.QueryType, rowCount(out))
}

// rowCount is the query's row count, or -1 when the answer carries none. A raw
// query, the only kind this suite sends, answers a count on every call, so -1
// marks an unexpected shape in a log line or a comparison.
func rowCount(out orbit.QueryOutput) int64 {
	if out.RowCount == nil {
		return -1
	}
	return *out.RowCount
}

// errNoRow is what [provisionedRun] wraps an answer with no row in.
var errNoRow = errors.New("GitLab answered no row for what cmd/orbit_fixtures provisions: the index has not caught up with it (make orbit-wait-indexer goes on with a warning once its timeout passes, and the suite can run without it) or the graph has lost it, as it lost the fixture merge request and the issues (issue 1588); ask GraphQL for the namespace's orbit indexing state to tell which")

// provisionedRun is [queryRun] for a statement that reads what
// cmd/orbit_fixtures provisions: the two fixture projects, the merge request
// and the issues of kg-fixtures, the detected vulnerabilities of
// security-fixtures, and what joins them. An answer with no row
// fails it naming the statement, where [queryRun] logs row_count=0 and
// passes, which is right for a statement that reads what a namespace may or
// may not hold and is how the graph losing the fixture merge request and the
// issues went unnoticed (issue 1588).
func provisionedRun(client *gitlabclient.Client, query string) func(context.Context) (any, error) {
	return func(ctx context.Context) (any, error) {
		out, err := liveQuery(ctx, client, query)
		if err != nil {
			return nil, err
		}
		if rowCount(out) <= 0 {
			return nil, fmt.Errorf("%w: %s", errNoRow, query)
		}
		return rowSummary(out), nil
	}
}

// errSetupWithheld is what [mergeRequestWithheld] wraps its answer in when
// cmd/orbit_fixtures setup could not make the fixture merge request because
// GitLab withholds a step of it from the token's role in kg-fixtures, which
// [summarize] skips on.
var errSetupWithheld = errors.New("cmd/orbit_fixtures setup could not make what this subtest reads, since GitLab withholds a step of it from this token's role, and it lists that step as undone")

// mergedFixtureRun is [provisionedRun] for a statement that reads the fixture
// merge request, which cmd/orbit_fixtures setup makes by committing the
// fixture tree to main of kg-fixtures and squash-merging a merge request from
// [fixtureBranch] into it. A Developer on projects somebody else created
// makes it only when main's protection lets Developers push and merge, so an
// answer with no row is handed to [mergeRequestWithheld], which skips the
// subtest only when GitLab holds no such merge request and withholds a step
// of it from the token's role, and otherwise fails it with both answers.
// TestMergedFixtureRun_AnAnswerWithNoRow_SkipsOnlyWhenGitLabWithheldTheMergeRequest
// holds it able to fail.
func mergedFixtureRun(client *gitlabclient.Client, namespace, query string) func(context.Context) (any, error) {
	return func(ctx context.Context) (any, error) {
		out, err := provisionedRun(client, query)(ctx)
		if !errors.Is(err, errNoRow) {
			return out, err
		}
		withheld := mergeRequestWithheld(ctx, client, namespace)
		if errors.Is(withheld, errSetupWithheld) {
			return nil, fmt.Errorf("%w; the statement found no row: %s", withheld, query)
		}
		return nil, fmt.Errorf("%w; %w", err, withheld)
	}
}

// developerAccessLevel and maintainerAccessLevel are the integers GitLab gives
// the Developer and Maintainer roles in AccessLevel.integerValue.
const (
	developerAccessLevel  = 30
	maintainerAccessLevel = 40
)

// fixtureRoleDocument asks GitLab for the token's role in a project, the one
// that decides what the setup may do in kg-fixtures: GitLab counts a
// membership of the project, of a group above it and a share alike.
const fixtureRoleDocument = `query OrbitLiveFixtureRole($fullPath: ID!) {
  project(fullPath: $fullPath) { maxAccessLevel { integerValue stringValue } }
}`

// mergeRequestWithheld asks GitLab, outside the Orbit handlers, whether the
// absent fixture merge request is one cmd/orbit_fixtures setup could not make
// as this token. It returns an error wrapping [errSetupWithheld] only when
// GitLab holds no merge request from [fixtureBranch] of kg-fixtures itself
// into main, the token's role there is Developer, and main's protection does
// not let Developers push to it (the setup's commit of the fixture tree) or
// merge into it (the setup's squash merge): that is a step the setup names as
// refused and lists undone. Every other answer is an error the subtest fails
// on: a merge request GitLab holds, in any state, which the graph should then
// hold too; a role of Maintainer or above, or a Developer main lets push and
// merge, either of which the setup could have made it as; a role below
// Developer, which is not the role the fixtures are run with; no main, no
// role, and a failure to ask.
func mergeRequestWithheld(ctx context.Context, client *gitlabclient.Client, namespace string) error {
	project := projectPath(namespace, kgFixturesProjectPath)
	op := "asking GitLab why " + project + " holds no fixture merge request"
	held, found, err := fixtureMergeRequestHeld(ctx, client, project)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if found {
		return fmt.Errorf("GitLab holds the fixture merge request !%d of %s (%s), so the graph holding none is the index's: ask GraphQL for the namespace's orbit indexing state", held.IID, project, held.State)
	}

	var answer struct {
		Data struct {
			Project *struct {
				MaxAccessLevel *struct {
					// IntegerValue is a pointer because the schema declares it
					// nullable, and a null read as zero would be NO_ACCESS.
					IntegerValue *int   `json:"integerValue"`
					StringValue  string `json:"stringValue"`
				} `json:"maxAccessLevel"`
			} `json:"project"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	query := gl.GraphQLQuery{Query: fixtureRoleDocument, Variables: map[string]any{"fullPath": project}}
	if _, err = client.GL().GraphQL.Do(query, &answer, gl.WithContext(ctx)); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if err = toolutil.GraphQLTopLevelError(op, answer.Errors); err != nil {
		return err
	}
	if answer.Data.Project == nil || answer.Data.Project.MaxAccessLevel == nil || answer.Data.Project.MaxAccessLevel.IntegerValue == nil {
		return fmt.Errorf("%s: GitLab answered no project, or no role in it", op)
	}
	level, role := *answer.Data.Project.MaxAccessLevel.IntegerValue, answer.Data.Project.MaxAccessLevel.StringValue
	switch {
	case level >= maintainerAccessLevel:
		return fmt.Errorf("this token's role in %s is %s, which may push to and merge into main, so the setup could have made the fixture merge request: run make orbit-setup-fixtures and read what it says", project, role)
	case level < developerAccessLevel:
		return fmt.Errorf("this token's role in %s is %s, below the Developer role the fixtures are provisioned with, which may push the fixture branch", project, role)
	}

	main, _, err := client.GL().Branches.GetBranch(project, "main", gl.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("%s: reading main: %w", op, err)
	}
	if main.DevelopersCanPush && main.DevelopersCanMerge {
		return fmt.Errorf("this token's role in %s is %s, and main lets Developers push and merge, so the setup could have made the fixture merge request: run make orbit-setup-fixtures and read what it says", project, role)
	}
	return fmt.Errorf("%w: this token's role in %s is %s, main there lets Developers push: %t and merge: %t, and GitLab holds no merge request from %s into it, so the setup could not commit the fixture tree to main or merge the fixture merge request (ask a Maintainer to let Developers push to and merge into main, or to merge it)",
		errSetupWithheld, project, role, main.DevelopersCanPush, main.DevelopersCanMerge, fixtureBranch)
}

// fixtureMergeRequestHeld returns the merge request from [fixtureBranch] of
// project itself into main that GitLab holds, in any state, and whether there
// is one, read a hundred at a time over every page, since merge requests from
// forks of the public project, which are passed over, can fill the first.
func fixtureMergeRequestHeld(ctx context.Context, client *gitlabclient.Client, project string) (*gl.BasicMergeRequest, bool, error) {
	options := &gl.ListProjectMergeRequestsOptions{
		PerPage:      100,
		Page:         1,
		State:        new("all"),
		SourceBranch: new(fixtureBranch),
		TargetBranch: new("main"),
	}
	for range 100 {
		requests, response, err := client.GL().MergeRequests.ListProjectMergeRequests(project, options, gl.WithContext(ctx))
		if err != nil {
			return nil, false, err
		}
		for _, request := range requests {
			if request.SourceProjectID == request.TargetProjectID {
				return request, true, nil
			}
		}
		if response.NextPage == 0 {
			return nil, false, nil
		}
		options.Page = response.NextPage
	}
	return nil, false, errors.New("the merge requests from " + fixtureBranch + " run past 100 pages")
}

// skipLimitProblem says what is wrong with the answer to the SKIP 1 LIMIT 1
// page of the fixture projects ordered by id, given the ids of the fixture
// projects, or "" when it is that page: exactly one row and one node, the
// second project by id, with a has_more GitLab sent as a boolean and set
// exactly when a project follows it.
func skipLimitProblem(out orbit.QueryOutput, ids []string) string {
	if len(ids) < 2 {
		return fmt.Sprintf("the page needs two fixture projects and the namespace holds %d", len(ids))
	}
	sorted := slices.Clone(ids)
	slices.SortFunc(sorted, func(a, b string) int {
		x, _ := strconv.ParseInt(a, 10, 64)
		y, _ := strconv.ParseInt(b, 10, 64)
		return cmp.Compare(x, y)
	})
	result, _ := out.Result.(map[string]any)
	nodes, _ := result["nodes"].([]any)
	if rowCount(out) != 1 || len(nodes) != 1 {
		return fmt.Sprintf("SKIP 1 LIMIT 1 answered row_count=%d with nodes=%d, and the page is one row", rowCount(out), len(nodes))
	}
	node, _ := nodes[0].(map[string]any)
	if got := fmt.Sprint(node["id"]); got != sorted[1] {
		return fmt.Sprintf("SKIP 1 LIMIT 1 answered project %s, and the second fixture project by id is %s", got, sorted[1])
	}
	pagination, _ := result["pagination"].(map[string]any)
	hasMore, ok := pagination["has_more"].(bool)
	if !ok {
		return fmt.Sprintf("SKIP 1 LIMIT 1 answered the pagination %v, with no boolean has_more", result["pagination"])
	}
	if want := len(sorted) > 2; hasMore != want {
		return fmt.Sprintf("SKIP 1 LIMIT 1 answered has_more=%t over %d fixture projects", hasMore, len(sorted))
	}
	return ""
}

// projectPath is the full path of a fixture project in namespace.
func projectPath(namespace, project string) string {
	return namespace + "/" + project
}

// orbitFixturesNamespace returns the namespace under which
// cmd/orbit_fixtures provisioned the fixtures. Defaults to
// "gitlab-community/community-projects/jmrp", the subgroup of
// gitlab-community that holds only the two fixture projects, so a query
// bounded by the namespace's path counts no other project. It can be
// overridden by the developer running the test against their own GitLab.com
// namespace via the ORBIT_FIXTURES_NAMESPACE environment variable.
func orbitFixturesNamespace() string {
	ns := os.Getenv("ORBIT_FIXTURES_NAMESPACE")
	if ns == "" {
		ns = "gitlab-community/community-projects/jmrp"
	}
	return ns
}

// projectByPath is the statement that matches one fixture project by its
// full path and returns the properties named.
func projectByPath(namespace, project, returns string) string {
	return "MATCH (p:Project {full_path: '" + projectPath(namespace, project) + "'}) RETURN " + returns
}

// underNamespace is the WHERE predicate that keeps the projects of the
// fixture namespace.
func underNamespace(namespace string) string {
	return "p.full_path STARTS WITH '" + namespace + "/'"
}

// fixtureProjectIDs returns the ids of the fixture namespace's projects, as
// the Knowledge Graph reports them, by a traversal of the projects under the
// namespace's path. The subtests that bound a node by its id ask for these
// rather than for ids written down here, which re-provisioning the fixtures
// replaces. Each is checked to be a decimal integer before a query carries
// it, since it is written into the statement as a number.
func fixtureProjectIDs(ctx context.Context, client *gitlabclient.Client, namespace string) ([]string, error) {
	out, err := liveQueryAs(ctx, client, orbit.QueryInput{
		ResponseFormat: "raw",
		Query:          "MATCH (p:Project) WHERE " + underNamespace(namespace) + " RETURN p.id, p.full_path",
	})
	if err != nil {
		return nil, err
	}
	result, _ := out.Result.(map[string]any)
	nodes, _ := result["nodes"].([]any)
	ids := make([]string, 0, len(nodes))
	for _, entry := range nodes {
		row, ok := entry.(map[string]any)
		if !ok || row["id"] == nil {
			continue
		}
		id := fmt.Sprint(row["id"])
		if _, parseErr := strconv.ParseInt(id, 10, 64); parseErr != nil {
			return nil, fmt.Errorf("the Knowledge Graph reported the project id %q, which is not a decimal integer a query can carry: %w", id, parseErr)
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("no project of %s is indexed yet: run make orbit-wait-indexer and try again", namespace)
	}
	return ids, nil
}

// TestOrbitLiveGitLabCom is the top-level live smoke test that exercises
// every public Orbit handler against GitLab.com. It verifies that each
// handler can be called with a real token, returns a non-error result,
// and decodes a representative payload. Subtests log a one-line PASS
// summary so a failure is easy to spot.
func TestOrbitLiveGitLabCom(t *testing.T) {
	testOrbitLiveGitLabComDiscovery(t)
}

// testOrbitLiveGitLabComDiscovery runs the four handler groups
// (read-only, dsl, query, graph_status) in sequence. It is split out
// of [TestOrbitLiveGitLabCom] so individual groups can be invoked
// from other live tests in this file.
func testOrbitLiveGitLabComDiscovery(t *testing.T) {
	t.Helper()
	client := newLiveClient(t)
	namespace := orbitFixturesNamespace()
	testOrbitLiveReadOnlyHandlers(t, client)
	testOrbitLiveDSLHandlers(t, client)
	testOrbitLiveAccess(t, client, namespace)
	t.Run("FixtureNamespace", func(t *testing.T) {
		requireOrbitServed(t, client, namespace)
		testOrbitLiveQueryHandlers(t, client, namespace)
		testOrbitLiveGraphStatusHandlers(t, client, namespace)
	})
}

// requireOrbitServed skips the test unless GitLab.com serves Orbit for the
// fixture namespace to this token, which since Orbit's general availability
// takes the orbit_promo add-on or a running trial on its top-level group. It
// skips only on GitLab's own answer that it does not, as
// [fixtureNamespaceServed] reads it, and fails the test on any other, since
// that says something about the handler.
func requireOrbitServed(t *testing.T, client *gitlabclient.Client, namespace string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	err := fixtureNamespaceServed(ctx, client, namespace)
	if errors.Is(err, errNotServed) {
		t.Skipf("SKIP %s: %v", namespace, err)
	}
	if err != nil {
		t.Fatalf("orbit.GraphStatus(%s): %v", namespace, err)
	}
}

// fixtureNamespaceServed asks the indexing status of namespace through the
// handler, the cheapest answer that needs the namespace. It returns nil when
// the handler reports an index, and an error wrapping [errNotServed] when the
// handler reports none and GitLab, asked for the namespace's index again with
// a document of the test's own ([indexAnsweredNull]), answers it null too. The
// handler reports none two ways: null where it reads
// ([orbit.ErrOrbitUnavailable]), which is how GitLab answered the subgroup
// jmrp-oss/orbit-fixtures from 09:22 UTC on 2026-10-29, and, for a namespace
// that is itself a top-level group, its Orbit access with no index beside it.
// Anything else is returned as it is, for the test to fail on: an index
// GitLab answers where the handler reported none, a refusal of any status
// (GitLab's GraphQL API answers a namespace Orbit is not served for with
// null, not with a 403, so a 403 says the token, its scope or the account is
// refused), a server fault or a GraphQL error.
// TestFixtureNamespaceServed_AnIndexTheHandlerDoesNotReport_IsAskedOfGitLabAgain
// holds it able to fail.
func fixtureNamespaceServed(ctx context.Context, client *gitlabclient.Client, namespace string) error {
	out, err := orbit.GraphStatus(ctx, client, orbit.GraphStatusInput{FullPath: namespace})
	var reported string
	switch {
	case err == nil && out.HasIndex():
		return nil
	case err == nil:
		reported = "no index beside the Orbit access " + accessState(out.Access)
	case errors.Is(err, orbit.ErrOrbitUnavailable):
		reported = err.Error()
	default:
		return err
	}
	if askedErr := indexAnsweredNull(ctx, client, namespace); askedErr != nil {
		return fmt.Errorf("%w; the handler reported %s", askedErr, reported)
	}
	return fmt.Errorf("%w: GitLab, asked again for the Orbit index of %s, answered it null; the handler reported %s", errNotServed, namespace, reported)
}

// orbitIndexDocument asks GitLab for the Orbit index of a full path again, as
// a group and as a project the way [orbit.GraphStatus] does, with the least of
// it that says whether GitLab serves it.
const orbitIndexDocument = `query OrbitLiveIndex($fullPath: ID!) {
  group(fullPath: $fullPath) { orbit { indexing { state } itemCounts { domains { name } } } }
  project(fullPath: $fullPath) { orbit { indexing { state } itemCounts { domains { name } } } }
}`

// indexAnsweredNull asks GitLab's GraphQL API for the Orbit index of fullPath
// again ([orbitIndexDocument]), decoded into no handler's types, and returns
// nil only when GitLab answered the group or the project the path names with
// its orbit null, or with both its indexing and its itemCounts null. Any other
// answer, an index there, no group or project at the path, or a failure to
// ask, is the error [fixtureNamespaceServed] returns, since the absent index
// the handler reported is then its own reading rather than GitLab's.
func indexAnsweredNull(ctx context.Context, client *gitlabclient.Client, fullPath string) error {
	op := "asking GitLab again for the Orbit index of " + fullPath
	var answer struct {
		Data struct {
			Group   map[string]any `json:"group"`
			Project map[string]any `json:"project"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	query := gl.GraphQLQuery{Query: orbitIndexDocument, Variables: map[string]any{"fullPath": fullPath}}
	if _, err := client.GL().GraphQL.Do(query, &answer, gl.WithContext(ctx)); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if err := toolutil.GraphQLTopLevelError(op, answer.Errors); err != nil {
		return err
	}
	holder := answer.Data.Group
	if holder == nil {
		holder = answer.Data.Project
	}
	if holder == nil {
		return fmt.Errorf("%s: GitLab answered no group or project at that path", op)
	}
	orbitAnswer, sent := holder["orbit"]
	if sent && orbitAnswer == nil {
		return nil
	}
	if fields, isObject := orbitAnswer.(map[string]any); isObject {
		indexing, indexingSent := fields["indexing"]
		itemCounts, itemCountsSent := fields["itemCounts"]
		if indexingSent && itemCountsSent && indexing == nil && itemCounts == nil {
			return nil
		}
	}
	return fmt.Errorf("%s: GitLab did not answer it null, so the absent index is the handler's reading", op)
}

// errNotServed is what [skipUnlessServed] wraps an answer in that says
// GitLab.com does not serve Orbit to the token, which [summarize] skips on.
// It names both causes GitLab answers null for: the top-level group's Orbit
// entitlement, and the token's role. GitLab builds the namespaces a token
// reaches in the graph from its group memberships at Reporter or above
// (Analytics::Orbit::MemberGroups reads Search::GroupsFinder with that
// minimum), so a Developer of the fixture projects alone, who is a Guest of
// their group, reaches neither their index nor their nodes, which is what
// gitlab-community/community-projects/jmrp answered the fixture account on
// 2026-12-09. Reporter is not enough for every subtest, though: the
// knowledge graph's security nodes (config/ontology/nodes/security in
// gitlab-org/orbit/knowledge-graph) declare required_role security_manager,
// level 25, so the vulnerability queries over security-fixtures need
// Security Manager or above, which is Developer in practice.
var errNotServed = errors.New("GitLab.com does not serve Orbit to this token; since 2026-10-29 that takes the orbit_promo add-on or an Orbit trial on a top-level group the token can read, and a role in the group or one of its ancestors (a project membership does not count): Reporter or above reaches the index and the kg-fixtures nodes, and the security nodes take Security Manager or above, so the fixture group needs Developer")

// skipUnlessServed wraps the body of a subtest that needs only the account,
// not the fixture namespace, so that it skips with GitLab's answer when
// GitLab.com does not serve Orbit to the token ([notServed]) and fails on any
// other error, as [requireOrbitServed] does for the subtests that need the
// fixture namespace. field is the field of GitLab's GraphQL API the subtest's
// handler reads, or [readsMCPOnly] for one that reads only the Orbit MCP
// endpoint: a null the handler reports is skipped on only when GitLab, asked
// for field again outside the handler's types, answers it null too
// ([answeredNull]), so a handler that reads null where GitLab sent a value
// fails its subtest. It is per subtest rather than one probe before them,
// since the subtests read two sources, GitLab's GraphQL API and the Orbit MCP
// endpoint, and nothing measured that the two decline an account together: by
// 09:51 UTC on 2026-10-29 both had, and what GraphQL answered for the schema
// then was not asked.
func skipUnlessServed(client *gitlabclient.Client, field *orbitField, fn func(context.Context) (any, error)) func(context.Context) (any, error) {
	return func(ctx context.Context) (any, error) {
		out, err := fn(ctx)
		if !notServed(err) {
			return out, err
		}
		if errors.Is(err, orbit.ErrOrbitUnavailable) {
			if askedErr := answeredNull(ctx, client, field); askedErr != nil {
				return nil, fmt.Errorf("%w; the handler's error: %w", askedErr, err)
			}
		}
		return nil, fmt.Errorf("%w: %w", errNotServed, err)
	}
}

// notServed reports whether err is GitLab.com declining to serve Orbit to the
// token rather than a fault of the handler: null where the handler reads
// ([orbit.ErrOrbitUnavailable]), which is how GitLab's GraphQL API answered
// the service status from 09:51 UTC on 2026-10-29 (what it answers for the
// schema then has not been measured, and [skipUnlessServed] asks GitLab again
// before it skips on a null), or the Orbit MCP endpoint's permission refusal,
// a 403 that carries no RFC 6750 code and does not refuse the account itself
// ([toolutil.IsPermissionRefusal]), which is how the endpoint that answers
// the tool list, the query language and the schema's text answered from then
// on. A 401, a scope or fine-grained grant refusal and a refusal of the
// account say the token is wrong rather than that Orbit is withheld, so they
// are not read as one, and neither is a 404, which a handler sending to a
// path GitLab does not serve gets, nor any other failure.
// TestNotServed_ThroughTheAccountLevelHandlers_ReadsGitLabsAnswer holds it
// able to fail.
func notServed(err error) bool {
	return errors.Is(err, orbit.ErrOrbitUnavailable) ||
		(toolutil.IsHTTPStatus(err, http.StatusForbidden) && toolutil.IsPermissionRefusal(err))
}

// orbitField is a field of Query.orbit an account-level handler reads, with
// the least document that asks GitLab for it again.
type orbitField struct {
	name     string
	document string
}

// The fields of Query.orbit the account-level subtests read, and
// readsMCPOnly, the field of a subtest whose handler reads only the Orbit MCP
// endpoint and so has no null to report.
var (
	readsServiceStatus = &orbitField{name: "serviceStatus", document: "query OrbitLiveServiceStatus { orbit { serviceStatus { version } } }"}
	readsSchema        = &orbitField{name: "schema", document: "query OrbitLiveSchema { orbit { schema { nodes(first: 1) { nodes { name } } } } }"}
	readsMCPOnly       *orbitField
)

// answeredNull asks GitLab's GraphQL API for field again, with a document of
// its own decoded into no handler's types, and returns nil only when GitLab
// answered field null, or Query.orbit itself null. Any other answer, a value
// there or a failure to ask, is the error [skipUnlessServed] fails the subtest
// with, since the null the handler reported is then its own reading rather
// than GitLab's.
func answeredNull(ctx context.Context, client *gitlabclient.Client, field *orbitField) error {
	if field == nil {
		return errors.New("the handler reported null, and it reads no field of GitLab's GraphQL API")
	}
	var answer struct {
		Data   map[string]any          `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	if _, err := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: field.document}, &answer, gl.WithContext(ctx)); err != nil {
		return fmt.Errorf("asking GitLab again for Query.orbit.%s: %w", field.name, err)
	}
	if err := toolutil.GraphQLTopLevelError("asking GitLab again for Query.orbit."+field.name, answer.Errors); err != nil {
		return err
	}
	orbitAnswer, sent := answer.Data["orbit"]
	if sent && orbitAnswer == nil {
		return nil
	}
	if fields, isObject := orbitAnswer.(map[string]any); isObject {
		if value, fieldSent := fields[field.name]; fieldSent && value == nil {
			return nil
		}
	}
	return fmt.Errorf("the handler reported null, and GitLab, asked again for Query.orbit.%s, did not answer it null: the null is the handler's reading", field.name)
}

// accessState names an Orbit access state for a skip or a summary, and what its
// absence means: GitLab reports access for a top-level group alone, to a token
// with the Owner role there.
func accessState(access *orbit.GraphStatusAccess) string {
	if access == nil {
		return "not reported, which GitLab does for a subgroup, a project, and a token below the Owner role"
	}
	if access.Reason == "" {
		return access.State
	}
	return access.State + " (" + access.Reason + ")"
}

// testOrbitLiveAccess exercises [GraphStatus] on the fixture namespace's
// top-level group, the one namespace GitLab answers Orbit access and trial for,
// through [topLevelAccess]. It runs whether or not GitLab.com serves Orbit
// there, since the access is the answer that says which: a group without
// access is answered with its access and no index rather than refused.
func testOrbitLiveAccess(t *testing.T, client *gitlabclient.Client, namespace string) {
	t.Helper()
	topLevel, _, _ := strings.Cut(namespace, "/")
	summarize(t, "GraphStatus_top_level_access", func(ctx context.Context) (any, error) {
		return topLevelAccess(ctx, client, topLevel)
	})
}

// topLevelAccess asks the graph status handler for the Orbit access and trial
// of the top-level group topLevel and returns the summary the subtest logs. It
// does not hold the index to the access state: GitLab decides the index from
// the add-on and the trial it recorded, and the state partly from
// CustomersDot, so an index can come under TRIAL_STATUS_UNAVAILABLE or a
// trial that has just ended, and the summary reports both.
//
// GitLab answers the access and the trial to the group's Owner alone
// (read_orbit_setting and read_orbit_trial), and the fixture account is not
// the Owner of every top-level group it can run the suite under: since
// 2026-12-07 the fixtures are read under gitlab-community, whose Orbit
// enablement GitLab.com serves the account through a membership below Owner.
// So an access the handler does not report, whether it reports an index
// beside it or answers null ([orbit.ErrOrbitUnavailable]), is handed to
// [accessWithheldBelowOwner], which asks GitLab for the token's role there and
// skips only below Owner. Any other error is returned for the subtest to fail
// on. TestTopLevelAccess_AnAccessTheHandlerDoesNotReport_SkipsOnlyBelowTheOwnerRole
// holds it able to fail.
func topLevelAccess(ctx context.Context, client *gitlabclient.Client, topLevel string) (any, error) {
	out, err := orbit.GraphStatus(ctx, client, orbit.GraphStatusInput{FullPath: topLevel})
	if err != nil && !errors.Is(err, orbit.ErrOrbitUnavailable) {
		return nil, err
	}
	if err != nil || out.Access == nil {
		return nil, accessWithheldBelowOwner(ctx, client, topLevel)
	}
	trial := "<nil>"
	if out.Trial != nil {
		trial = out.Trial.State
	}
	return fmt.Sprintf("group=%s access=%s turn_on_denial_reason=%s trial=%s indexed=%t",
		topLevel, accessState(out.Access), out.Access.TurnOnDenialReason, trial, out.HasIndex()), nil
}

// errNotOwner is what [accessWithheldBelowOwner] wraps its answer in when
// GitLab answered no Orbit access for a top-level group because the token is
// below the Owner role there, which [summarize] skips on.
var errNotOwner = errors.New("GitLab answers a top-level group's Orbit access and trial to its Owner alone")

// ownerAccessLevel is the integer GitLab gives the Owner role in
// AccessLevel.integerValue.
const ownerAccessLevel = 50

// topLevelRoleDocument asks GitLab for the token's role in a top-level group
// and for the part of the group's Orbit setting GitLab answers a member below
// the Owner role: whether Orbit is turned on, and the access, which it answers
// null there.
const topLevelRoleDocument = `query OrbitLiveTopLevelRole($fullPath: ID!) {
  group(fullPath: $fullPath) { maxAccessLevel { integerValue stringValue } orbit { enabled access { state } } }
}`

// accessWithheldBelowOwner asks GitLab's GraphQL API, with
// [topLevelRoleDocument] decoded into no handler's types, for the token's role
// in topLevel and its Orbit setting, after the handler reported no access
// there. It returns an error wrapping [errNotOwner] only when the role is below
// Owner, GitLab answers the access null too, and Orbit is turned on, which is
// what a member below Owner can see: the access is then withheld by GitLab's
// own rule rather than lost by the handler. Every other answer is an error the
// subtest fails on: no group or no role, no enabled, Orbit turned off, an
// access GitLab answers where the handler reported none, an Owner answered no
// access, or a failure to ask.
func accessWithheldBelowOwner(ctx context.Context, client *gitlabclient.Client, topLevel string) error {
	op := "asking GitLab for this token's role in " + topLevel
	var answer struct {
		Data struct {
			Group *struct {
				MaxAccessLevel *struct {
					// IntegerValue is a pointer because the schema declares it
					// nullable, and a null read as zero would be NO_ACCESS: an
					// unknown role must fail rather than skip as below Owner.
					IntegerValue *int   `json:"integerValue"`
					StringValue  string `json:"stringValue"`
				} `json:"maxAccessLevel"`
				Orbit *struct {
					Enabled *bool `json:"enabled"`
					Access  *struct {
						State string `json:"state"`
					} `json:"access"`
				} `json:"orbit"`
			} `json:"group"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	query := gl.GraphQLQuery{Query: topLevelRoleDocument, Variables: map[string]any{"fullPath": topLevel}}
	if _, err := client.GL().GraphQL.Do(query, &answer, gl.WithContext(ctx)); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if err := toolutil.GraphQLTopLevelError(op, answer.Errors); err != nil {
		return err
	}
	group := answer.Data.Group
	if group == nil || group.MaxAccessLevel == nil || group.MaxAccessLevel.IntegerValue == nil {
		return fmt.Errorf("%s: GitLab answered no group, or no role in it", op)
	}
	role := group.MaxAccessLevel.StringValue
	if group.Orbit == nil || group.Orbit.Enabled == nil {
		return fmt.Errorf("GitLab answered no Orbit enabled for the top-level group %s, which it answers to the role %s there", topLevel, role)
	}
	if !*group.Orbit.Enabled {
		return fmt.Errorf("GitLab answers Orbit turned off for the top-level group %s, so nothing under it is served", topLevel)
	}
	if group.Orbit.Access != nil {
		return fmt.Errorf("GitLab, asked again, answered the Orbit access %s for the top-level group %s where the handler reported none: the absent access is the handler's reading", group.Orbit.Access.State, topLevel)
	}
	if *group.MaxAccessLevel.IntegerValue >= ownerAccessLevel {
		return fmt.Errorf("GitLab.com answered no Orbit access for the top-level group %s to a token with the role %s there, which it reports the access to", topLevel, role)
	}
	return fmt.Errorf("%w: this token's role in %s is %s, and Orbit is turned on there", errNotOwner, topLevel, role)
}

// testOrbitLiveReadOnlyHandlers exercises [Status], [Schema], and
// [Tools] with the GitLab.com Orbit service. Each subtest logs the
// decoded fields as a one-line PASS summary, and skips when GitLab.com
// does not serve Orbit to the token ([skipUnlessServed]).
func testOrbitLiveReadOnlyHandlers(t *testing.T, client *gitlabclient.Client) {
	t.Helper()
	summarize(t, "Status", skipUnlessServed(client, readsServiceStatus, func(ctx context.Context) (any, error) {
		out, err := orbit.Status(ctx, client, orbit.StatusInput{})
		if err != nil {
			return nil, err
		}
		return fmt.Sprintf("status=%s version=%s components=%d",
			out.Status, out.Version, len(out.Components)), nil
	}))

	summarize(t, "Schema", skipUnlessServed(client, readsSchema, func(ctx context.Context) (any, error) {
		out, err := orbit.Schema(ctx, client, orbit.SchemaInput{})
		if err != nil {
			return nil, err
		}
		return fmt.Sprintf("domains=%d nodes=%d edges=%d", len(out.Domains), len(out.Nodes), len(out.Edges)), nil
	}))

	summarize(t, "Tools", skipUnlessServed(client, readsMCPOnly, func(ctx context.Context) (any, error) {
		out, err := orbit.Tools(ctx, client, orbit.ToolsInput{})
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(out.Tools))
		for _, tool := range out.Tools {
			names = append(names, tool.Name)
		}
		return fmt.Sprintf("tools=%d names=[%s]", len(out.Tools), strings.Join(names, ",")), nil
	}))
}

// testOrbitLiveDSLHandlers exercises [DSL] in default, llm, and raw
// response formats. The subtest names correspond to the response_format
// the handler is invoked with. The raw answer, asked for or left to
// GitLab's default, is the query command with its grammar and input schema,
// and the llm answer the same as compact text. Each subtest skips when
// GitLab.com does not serve Orbit to the token ([skipUnlessServed]).
func testOrbitLiveDSLHandlers(t *testing.T, client *gitlabclient.Client) {
	t.Helper()
	described := func(out orbit.DSLOutput) (any, error) {
		if out.Name != queryCommand || out.Description == "" || out.Parameters == nil {
			return nil, fmt.Errorf("query language = %+v, want the %s command with its grammar and input schema", out, queryCommand)
		}
		return fmt.Sprintf("format=%s command=%s grammar_bytes=%d", out.ResponseFormat, out.Name, len(out.Description)), nil
	}
	summarize(t, "DSL_default", skipUnlessServed(client, readsMCPOnly, func(ctx context.Context) (any, error) {
		out, err := orbit.DSL(ctx, client, orbit.DSLInput{})
		if err != nil {
			return nil, err
		}
		return described(out)
	}))

	summarize(t, "DSL_llm", skipUnlessServed(client, readsMCPOnly, func(ctx context.Context) (any, error) {
		out, err := orbit.DSL(ctx, client, orbit.DSLInput{ResponseFormat: "llm"})
		if err != nil {
			return nil, err
		}
		if !strings.Contains(out.FormattedText, queryCommand) {
			return nil, fmt.Errorf("llm query language = %.80q, want the compact text of the %s command", out.FormattedText, queryCommand)
		}
		return fmt.Sprintf("format=%s bytes=%d", out.ResponseFormat, len(out.FormattedText)), nil
	}))

	summarize(t, "DSL_raw", skipUnlessServed(client, readsMCPOnly, func(ctx context.Context) (any, error) {
		out, err := orbit.DSL(ctx, client, orbit.DSLInput{ResponseFormat: "raw"})
		if err != nil {
			return nil, err
		}
		return described(out)
	}))
}

// TestOrbitLiveGitLabCom_DSL holds the query language GitLab.com describes to
// the one orbit.query teaches: GQL, a MATCH ... RETURN statement sent as the
// query command's one string input. The guidance names GQL's rules, and the
// Orbit response record stamps the grammar it was taken against, so GitLab.com
// describing another language is a change somebody has to read the guidance
// against: this is where it fails first, on the next live run, instead of a
// model being taught a language GitLab no longer compiles, which is what
// issues 1031 and 1414 were. It skips when GitLab.com does not serve Orbit to
// the token ([skipUnlessServed]), since the command catalog is then refused.
func TestOrbitLiveGitLabCom_DSL(t *testing.T) {
	client := newLiveClient(t)
	summarize(t, "DSL_is_the_GQL_orbit_query_teaches", skipUnlessServed(client, readsMCPOnly, func(ctx context.Context) (any, error) {
		out, err := orbit.DSL(ctx, client, orbit.DSLInput{ResponseFormat: "raw"})
		if err != nil {
			return nil, err
		}
		if out.Name != queryCommand {
			return nil, fmt.Errorf("GitLab.com describes no %s command (got %q): orbit.dsl describes nothing, read what list_commands of the Orbit MCP endpoint, POST /api/v4/orbit/mcp, answers", queryCommand, out.Name)
		}
		if !strings.Contains(out.Description, "MATCH ... RETURN") {
			return nil, fmt.Errorf("GitLab.com describes the query command as %.120q, which is not the MATCH ... RETURN statement orbit.query teaches: read the new language and move the guidance, the examples and this test to it", out.Description)
		}
		var input struct {
			Required   []string `json:"required"`
			Properties map[string]struct {
				Type string `json:"type"`
			} `json:"properties"`
		}
		raw, err := json.Marshal(out.Parameters)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &input); err != nil {
			return nil, fmt.Errorf("the query command's input schema is not an object schema: %w", err)
		}
		if input.Properties["query"].Type != "string" {
			return nil, fmt.Errorf("the query command takes its query as %q, and orbit.query sends GQL text: read the input schema and move the handler to it", input.Properties["query"].Type)
		}
		return fmt.Sprintf("command=%s required=%v grammar_bytes=%d", out.Name, input.Required, len(out.Description)), nil
	}))
}

// testOrbitLiveQueryHandlers exercises [Query] against the live API with a
// representative statement for each query type GitLab infers from GQL:
// traversal (bounded by an id and by a literal property), aggregation, the
// llm response format, neighbors and a shortest path. Each subtest logs
// query_type and row_count to surface a successful decode. The last holds
// what a caller who sends the retired JSON DSL is told.
func testOrbitLiveQueryHandlers(t *testing.T, client *gitlabclient.Client, namespace string) {
	t.Helper()
	summarize(t, "Query_traversal_by_id", func(ctx context.Context) (any, error) {
		ids, err := fixtureProjectIDs(ctx, client, namespace)
		if err != nil {
			return nil, err
		}
		return queryRun(client, "MATCH (p:Project {id: "+ids[0]+"}) RETURN p.id")(ctx)
	})

	summarize(t, "Query_traversal_with_filter", queryRun(client,
		"MATCH (p:Project) WHERE "+underNamespace(namespace)+" RETURN p.id"))

	summarize(t, "Query_aggregation", queryRun(client,
		"MATCH (p:Project) WHERE "+underNamespace(namespace)+" RETURN count(p) AS project_count"))

	summarize(t, "Query_llm_format", func(ctx context.Context) (any, error) {
		out, err := liveQueryAs(ctx, client, orbit.QueryInput{
			ResponseFormat: "llm",
			Query:          "MATCH (p:Project) WHERE " + underNamespace(namespace) + " RETURN p.id",
		})
		if err != nil {
			return nil, err
		}
		preview := out.FormattedText
		if len(preview) > 200 {
			preview = preview[:200] + "...(truncated)"
		}
		return fmt.Sprintf("formatted_text=%q", preview), nil
	})

	// The gql format answers with the result as a graph pattern table, text/plain
	// like llm, so it arrives as formatted_text too.
	summarize(t, "Query_gql_format", func(ctx context.Context) (any, error) {
		out, err := liveQueryAs(ctx, client, orbit.QueryInput{
			ResponseFormat: "gql",
			Query:          "MATCH (p:Project) WHERE " + underNamespace(namespace) + " RETURN p.id",
		})
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(out.FormattedText) == "" {
			return nil, errors.New("the gql format answered no text")
		}
		preview := out.FormattedText
		if len(preview) > 200 {
			preview = preview[:200] + "...(truncated)"
		}
		return fmt.Sprintf("formatted_text=%q", preview), nil
	})

	// The neighbors of one node: the far end of the undirected pattern has a
	// variable and nothing else, so every relationship of the project, in
	// either direction, is reached.
	summarize(t, "Query_neighbors", queryRun(client,
		"MATCH (p:Project {full_path: '"+projectPath(namespace, kgFixturesProjectPath)+"'})--(n) RETURN n"))

	// A shortest path between two bounded ends, along the one relationship
	// type that joins them, followed in its defined direction: a merge
	// request is IN_PROJECT its project, not the other way round.
	summarize(t, "Query_path_finding", queryRun(client,
		"MATCH path = ANY SHORTEST (mr:MergeRequest {source_branch: '"+fixtureBranch+"'})-[:IN_PROJECT*1..2]->"+
			"(p:Project {full_path: '"+projectPath(namespace, kgFixturesProjectPath)+"'}) RETURN path"))

	summarize(t, "Query_as_JSON_DSL_text_is_refused_with_the_GQL_hint", func(ctx context.Context) (any, error) {
		// The JSON DSL this suite and orbit.query taught until issue 1414,
		// which gitlab-org/gitlab!261947 removed on 2026-10-27, written as the
		// text a client that serializes a nested object sends. orbit.query
		// takes text alone since then, so it reaches GitLab as written, and
		// GitLab.com parses it as GQL and answers compile_error; the caller is
		// told GitLab.com reads a query as GQL text, with an example. The
		// account is held by its code and by this server's hint, never by
		// GitLab's prose, which is the GQL parser's wording rather than
		// Workhorse's contract; the summary carries the prose to the run's log
		// instead.
		dsl, err := json.Marshal(map[string]any{
			"query_type": "traversal",
			"nodes": []any{map[string]any{
				"id": "p", "entity": "Project",
				"filters": map[string]any{"full_path": projectPath(namespace, kgFixturesProjectPath)},
			}},
		})
		if err != nil {
			return nil, err
		}
		_, err = orbit.Query(ctx, client, orbit.QueryInput{Query: string(dsl)})
		if err == nil {
			return nil, errors.New("GitLab.com ran a query written in the JSON DSL, which it removed on 2026-10-27: read orbit.dsl")
		}
		for _, want := range []string{"{code: compile_error}", "GitLab.com reads a query as GQL text, not as a JSON object"} {
			if !strings.Contains(err.Error(), want) {
				return nil, fmt.Errorf("refusal = %q, want it to carry %q", err.Error(), want)
			}
		}
		return "refused with GitLab's compile error and the GQL hint: " + err.Error(), nil
	})
}

// testOrbitLiveGraphStatusHandlers exercises [GraphStatus] with two
// of the three supported scopes (full_path and namespace_id). The
// project_id scope is omitted because it requires a project the
// fixture setup script does not provision.
func testOrbitLiveGraphStatusHandlers(t *testing.T, client *gitlabclient.Client, namespace string) {
	t.Helper()
	summarize(t, "GraphStatus_full_path", func(ctx context.Context) (any, error) {
		out, err := orbit.GraphStatus(ctx, client, orbit.GraphStatusInput{FullPath: namespace})
		if err != nil {
			return nil, err
		}
		projects := "<nil>"
		if out.Projects != nil {
			projects = fmt.Sprintf("indexed=%d total=%d gaps=%d", out.Projects.Indexed, out.Projects.TotalKnown, out.Projects.Gaps)
		}
		state := "<nil>"
		if out.Indexing != nil {
			state = out.Indexing.State
		}
		return fmt.Sprintf("projects=%s indexing.state=%s access=%s", projects, state, accessState(out.Access)), nil
	})

	summarize(t, "GraphStatus_namespace_id", func(ctx context.Context) (any, error) {
		group, _, err := client.GL().Namespaces.GetNamespace(namespace, gl.WithContext(ctx))
		if err != nil {
			return nil, fmt.Errorf("look up the fixture namespace %s: %w", namespace, err)
		}
		out, err := orbit.GraphStatus(ctx, client, orbit.GraphStatusInput{NamespaceID: group.ID})
		if err != nil {
			return nil, err
		}
		projects := "<nil>"
		if out.Projects != nil {
			projects = fmt.Sprintf("indexed=%d total=%d gaps=%d", out.Projects.Indexed, out.Projects.TotalKnown, out.Projects.Gaps)
		}
		return "projects=" + projects, nil
	})
}

// TestOrbitLiveGitLabCom_ShapeDiscovery keeps regression coverage of the
// smallest statement of each kind GitLab.com runs in GQL. If GitLab ever
// tightens the language, these subtests fail first, and the QueryInput
// documentation, the parameter guidance and the site's Orbit page should be
// moved to the new contract with them.
func TestOrbitLiveGitLabCom_ShapeDiscovery(t *testing.T) {
	client := newLiveClient(t)
	namespace := orbitFixturesNamespace()
	requireOrbitServed(t, client, namespace)

	summarize(t, "Aggregation_with_filter", queryRun(client,
		"MATCH (p:Project) WHERE "+underNamespace(namespace)+" RETURN count(p) AS count_projects"))

	summarize(t, "Aggregation_with_ids", func(ctx context.Context) (any, error) {
		ids, err := fixtureProjectIDs(ctx, client, namespace)
		if err != nil {
			return nil, err
		}
		return queryRun(client, "MATCH (p:Project) WHERE p.id IN ["+strings.Join(ids, ", ")+"] RETURN count(p) AS count_projects")(ctx)
	})

	summarize(t, "Neighbors_of_one_node_by_id", func(ctx context.Context) (any, error) {
		ids, err := fixtureProjectIDs(ctx, client, namespace)
		if err != nil {
			return nil, err
		}
		return queryRun(client, "MATCH (p:Project {id: "+ids[0]+"})--(n) RETURN n")(ctx)
	})

	// A shortest path names its relationship types since GitLab.com began
	// refusing a wildcard (issue 1528): "shortest paths require named
	// relationship types", measured 2026-10-29.
	summarize(t, "PathFinding_named_relationship", queryRun(client,
		"MATCH path = ANY SHORTEST (b:Branch {name: 'main'})-[:IN_PROJECT*1..2]->"+
			"(p:Project {full_path: '"+projectPath(namespace, kgFixturesProjectPath)+"'}) RETURN path"))
}

// TestOrbitLiveGitLabCom_SchemaFormats holds the schema to both of its
// sources: GitLab's GraphQL API for the structured answer, under either input
// name of the format and with none, and the get_graph_schema command of the
// Orbit MCP endpoint for the compact text. Neither needs the fixture
// namespace, so it does not wait on [requireOrbitServed]; each subtest skips
// instead when GitLab.com does not serve Orbit to the token at all
// ([skipUnlessServed]).
func TestOrbitLiveGitLabCom_SchemaFormats(t *testing.T) {
	client := newLiveClient(t)

	summarize(t, "Schema_default_format", skipUnlessServed(client, readsSchema, func(ctx context.Context) (any, error) {
		return liveRawSchema(ctx, client, orbit.SchemaInput{})
	}))
	summarize(t, "Schema_expand", skipUnlessServed(client, readsSchema, func(ctx context.Context) (any, error) {
		out, err := orbit.Schema(ctx, client, orbit.SchemaInput{Expand: []string{"Project"}})
		if err != nil {
			return nil, err
		}
		for _, node := range out.Nodes {
			if node.Name == "Project" && len(node.Properties) > 0 {
				return fmt.Sprintf("Project properties=%d", len(node.Properties)), nil
			}
		}
		return nil, fmt.Errorf("schema expanded on Project carried no Project properties: %+v", out.Nodes)
	}))
	summarize(t, "Schema_raw_via_format", skipUnlessServed(client, readsSchema, func(ctx context.Context) (any, error) {
		return liveRawSchema(ctx, client, orbit.SchemaInput{Format: "raw"})
	}))
	summarize(t, "Schema_raw_via_response_format", skipUnlessServed(client, readsSchema, func(ctx context.Context) (any, error) {
		return liveRawSchema(ctx, client, orbit.SchemaInput{ResponseFormat: "raw"})
	}))
	summarize(t, "Schema_llm_via_format", skipUnlessServed(client, readsMCPOnly, func(ctx context.Context) (any, error) {
		return liveLLMSchema(ctx, client, orbit.SchemaInput{Format: "llm"})
	}))
	summarize(t, "Schema_llm_via_response_format", skipUnlessServed(client, readsMCPOnly, func(ctx context.Context) (any, error) {
		return liveLLMSchema(ctx, client, orbit.SchemaInput{ResponseFormat: "llm"})
	}))
}

// liveRawSchema asks for the structured ontology and fails unless it came
// back structured.
func liveRawSchema(ctx context.Context, client *gitlabclient.Client, input orbit.SchemaInput) (any, error) {
	out, err := orbit.Schema(ctx, client, input)
	if err != nil {
		return nil, err
	}
	if len(out.Domains) == 0 || len(out.Nodes) == 0 || len(out.Edges) == 0 {
		return nil, fmt.Errorf("raw schema = %+v, want the structured schema", out)
	}
	return fmt.Sprintf("domains=%d nodes=%d edges=%d", len(out.Domains), len(out.Nodes), len(out.Edges)), nil
}

// liveLLMSchema asks for the compact text ontology and fails unless it came
// back as text.
func liveLLMSchema(ctx context.Context, client *gitlabclient.Client, input orbit.SchemaInput) (any, error) {
	out, err := orbit.Schema(ctx, client, input)
	if err != nil {
		return nil, err
	}
	if out.FormattedText == "" {
		return nil, fmt.Errorf("llm schema = %+v, want its compact text in formatted_text", out)
	}
	return fmt.Sprintf("formatted_text bytes=%d", len(out.FormattedText)), nil
}

// TestOrbitLiveGitLabCom_DetectTier_IsAtLeastTheFixtureGroupsPlan holds the
// tier detection to GitLab.com's own answer (issue 1224): the server resolves
// a token to at least the tier of the plan GitLab.com reports for a top-level
// group the token reaches, here the fixture namespace's top-level group, whose
// plan GET /namespaces/:id reports to a token that administers it (jmrp-oss
// read opensource, an Ultimate plan, on 2026-10-26). Orbit takes no part in
// it. Until Orbit's general availability this test took a token GitLab.com
// served Orbit to for a member of a paid group; since 2026-10-29 GitLab.com
// serves Orbit to a top-level group with the orbit_promo add-on or a running
// Orbit trial whatever its plan, so Orbit access says nothing about the tier,
// and the tier detection never read it. A token GitLab.com reports no plan to,
// or a free one, proves nothing either, and the test says so and skips. The
// case issue 1224 was found in, a Developer of a subgroup of a licensed group
// who administers no paid namespace, is held by
// TestDetectTier_GitLabDotComMember_ResolvesTheTopLevelGroupsPlan in
// internal/gitlab. It reads only: GET /namespaces/:id here, and the tier
// probe's GET /license, GET /namespaces and one GraphQL query per page of
// top-level groups.
func TestOrbitLiveGitLabCom_DetectTier_IsAtLeastTheFixtureGroupsPlan(t *testing.T) {
	client := newLiveClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	topLevel, _, _ := strings.Cut(orbitFixturesNamespace(), "/")
	group, _, err := client.GL().Namespaces.GetNamespace(topLevel, gl.WithContext(ctx))
	if err != nil {
		t.Fatalf("GET /namespaces/%s: %v", topLevel, err)
	}
	plan := edition.TierFromPlan(group.Plan)
	if plan < edition.Premium {
		t.Skipf("GitLab.com reports the plan %q of %s to this token, so it names no paid tier to hold the detection to: "+
			"it reports a plan only to a token that administers the namespace", group.Plan, topLevel)
	}
	if tier := client.DetectTier(ctx, ctx).Tier; tier < plan {
		t.Errorf("DetectTier() = %v for a token GitLab.com reports the plan %q of %s to, want %v or higher", tier, group.Plan, topLevel, plan)
	}
}

// TestOrbitLiveGitLabCom_Version_IsOneTheActionTableJudgesAGrantAt holds the
// release GitLab.com reports to the fine-grained action table this tree
// compiles in (issue 1023). A fine-grained session's grant is judged only at
// the table's own release, or for the listing alone at the prerelease of the
// release right after it, which is what GitLab.com reports between releases;
// anywhere else the session falls back to phase A, listed everything but what
// no fine-grained token reaches, with nothing in a run saying so. That is how
// GitLab.com moving from 19.5.0-pre to 19.6.0-pre put every fine-grained
// session there in phase A against the 19.4 table, found by reading by hand
// rather than by a test. The version is read the way the
// server reads the one it judges a grant at ([gitlabclient.Client.ReadVersion]),
// and the rule is internal/testutil/e2erelease's, the one -check-release and
// the e2e harness stop a run with ([gitLabComReleaseProblem]). It needs no
// fixture namespace and reads only GET /api/v4/version.
func TestOrbitLiveGitLabCom_Version_IsOneTheActionTableJudgesAGrantAt(t *testing.T) {
	client := newLiveClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	version, answered := client.ReadVersion(ctx)
	if !answered {
		t.Fatal("GitLab.com did not answer GET /api/v4/version, so nothing can say which phase its fine-grained sessions are in")
	}
	table := actiongrants.Table()
	if problem := gitLabComReleaseProblem(version, table); problem != "" {
		t.Fatal(problem)
	}
	t.Logf("GitLab.com reports %s: %s", version, e2erelease.Decide(version, table).Text())
}

// gitLabComReleaseProblem returns why a fine-grained session on an instance
// reporting version would not have its grant judged by table, or "" when it
// would: at the table's own release (phase B) or at the prerelease right after
// it (phase B for the listing). It is internal/testutil/e2erelease's rule held
// tighter in one place: an older release is a pin a Docker run may choose and
// so goes ahead there, while GitLab.com reporting one would put every
// fine-grained session on it in phase A just as a newer one does.
func gitLabComReleaseProblem(version string, table *finegrained.Table) string {
	decision := e2erelease.Decide(version, table)
	switch decision.Verdict {
	case e2erelease.Recorded, e2erelease.ListingOnly:
		return ""
	case e2erelease.Older:
		return fmt.Sprintf("GitLab.com reported %s, which is older than the release the fine-grained action table was recorded from (%s): "+
			"no fine-grained grant is judged on it, so every fine-grained session on GitLab.com runs in phase A. "+
			"The table was recorded from a release GitLab.com has not reached; record it from the newest release GitLab.com has passed "+
			"(go run ./cmd/gen_api_live/ -image gitlab/gitlab-ee:<release>-ee.0, then make gen-action-grants).",
			version, decision.Table)
	default:
		return "GitLab.com: " + decision.Text()
	}
}

// TestGitLabComReleaseProblem_AgainstARecordedTable_PassesItsReleaseAndTheNextPrerelease
// holds the rule the live version test applies able to fail, against a
// stand-in table recorded from 19.6.1, the release the committed table is
// recorded from: the table's own releases and the 19.7 prerelease pass, and
// an older release, a newer one, a prerelease two minors ahead and a version
// that does not parse are each refused with the reason a maintainer acts on.
// It needs no network and no token.
func TestGitLabComReleaseProblem_AgainstARecordedTable_PassesItsReleaseAndTheNextPrerelease(t *testing.T) {
	table := &finegrained.Table{Version: "19.6.1-ee", Bucket: "19.6"}
	tests := []struct {
		name    string
		version string
		want    string
	}{
		{name: "the release the table was recorded from", version: "19.6.1-ee"},
		{name: "a patch of that release", version: "19.6.3-ee"},
		{name: "the prerelease of that release", version: "19.6.0-pre"},
		{name: "the prerelease of the release right after it", version: "19.7.0-pre"},
		{name: "a prerelease two minors ahead", version: "19.8.0-pre", want: "make gen-action-grants"},
		{name: "the release right after it", version: "19.7.0-ee", want: "make gen-api-live"},
		{name: "an older release", version: "19.5.5-ee", want: "older than the release"},
		{name: "a version that does not parse", version: "", want: "does not start with a major.minor"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := gitLabComReleaseProblem(tt.version, table)
			if tt.want == "" {
				if got != "" {
					t.Errorf("gitLabComReleaseProblem(%q) = %q, want none", tt.version, got)
				}
				return
			}
			if !strings.Contains(got, tt.want) {
				t.Errorf("gitLabComReleaseProblem(%q) = %q, want it to contain %q", tt.version, got, tt.want)
			}
		})
	}
}

// TestOrbitLiveGitLabCom_Fixtures exercises the query types GitLab infers
// from GQL against the live fixture data the setup script provisions in any
// GitLab namespace (defaults to gitlab-community/community-projects/jmrp,
// configurable via ORBIT_FIXTURES_NAMESPACE). All subtests bound their nodes by path or by a
// literal property instead of hardcoded project ids so the test is portable
// across namespaces: any developer who runs `make orbit-setup-fixtures`
// with their own token gets a working test surface.
//
// The subtests that read what the setup provisions (the two projects, the
// merge request, the issues, the project's neighbors and the detected
// vulnerabilities of security-fixtures) fail on an answer with no row,
// through [provisionedRun]: such an answer means the index has not caught up
// with what the setup made (make orbit-wait-indexer goes on
// with a warning once its timeout passes) or the graph lost it, as it lost
// the merge request and the issues after the move of 2026-10-26 (issue
// 1588). The merge request's subtest skips instead when the setup could not
// make it as the token's role ([mergedFixtureRun]). The counts of milestones
// and Python files answer one row whatever they count, and stay
// informational.
func TestOrbitLiveGitLabCom_Fixtures(t *testing.T) {
	testOrbitLiveFixtures(t)
}

// TestOrbitLiveGitLabCom_ReadAPIToken_PassesTheQueryScopeCheck measures what
// the server's classic scope derivation declares without a GitLab.com
// measurement: that the POST /orbit/query route accepts a token carrying
// read_api alone, as ee/lib/api/orbit/data.rb grants it at v19.4.1-ee
// (ADR-0026). It runs only with GITLAB_COM_READ_API_TOKEN, a developer's
// GitLab.com token carrying read_api and not api, since nothing mints one
// and GITLAB_COM_TOKEN carries api. GitLab's scope check runs before the
// route does anything, so an answer that is not insufficient_scope, an
// answer or a refusal for any other reason, is the scope check passed.
// [refusedForScope] tells the two apart, and
// TestRefusedForScope_ThroughTheQueryHandler_ReadsGitLabsAnswer holds it able
// to fail.
func TestOrbitLiveGitLabCom_ReadAPIToken_PassesTheQueryScopeCheck(t *testing.T) {
	token := os.Getenv("GITLAB_COM_READ_API_TOKEN")
	if token == "" {
		t.Skip("GITLAB_COM_READ_API_TOKEN not set; skipping the read_api measurement of the query route")
	}
	client, err := gitlabclient.NewClientWithToken(liveGitLabComURL, token, false)
	if err != nil {
		t.Fatalf("NewClientWithToken: %v", err)
	}
	requireOrbitServed(t, client, orbitFixturesNamespace())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := orbit.Query(ctx, client, readAPIQuery())
	if refusedForScope(err) {
		t.Fatalf("GitLab.com refused POST /orbit/query to a read_api token for its scope, which the derivation declares it accepts: %v", err)
	}
	if err != nil {
		t.Logf("the scope check passed and the route answered otherwise: %v", err)
		return
	}
	t.Logf("a read_api token queried the graph: query_type=%s row_count=%d", out.QueryType, rowCount(out))
}

// readAPIQuery is the query the read_api measurement sends: the id of the
// fixture project, found by its path as every query here finds one, which is
// about the least the route can be asked, in GQL.
func readAPIQuery() orbit.QueryInput {
	return orbit.QueryInput{Query: projectByPath(orbitFixturesNamespace(), kgFixturesProjectPath, "p.id")}
}

// refusedForScope reports whether err carries GitLab's refusal of the calling
// token for its scopes: a 403 whose body carries the RFC 6750 code
// insufficient_scope, or whose challenge does. The rendered error cannot be
// read for it, because the handler's error bounds and sanitizes GitLab's body
// and leaves out one that names the scope it wanted, which is exactly the
// body GitLab answers this refusal with; the answer is read from the response
// the error wraps instead.
func refusedForScope(err error) bool {
	var response *gl.ErrorResponse
	if !errors.As(err, &response) || response.Response == nil || response.Response.StatusCode != http.StatusForbidden {
		return false
	}
	if strings.Contains(response.Response.Header.Get("WWW-Authenticate"), `error="insufficient_scope"`) {
		return true
	}
	var body struct {
		Error string `json:"error"`
	}
	return json.Unmarshal(response.Body, &body) == nil && body.Error == "insufficient_scope"
}

// TestRefusedForScope_ThroughTheQueryHandler_ReadsGitLabsAnswer holds the
// discriminator of the read_api measurement able to fail: the query handler
// is run against a stand-in answering POST /orbit/query the way GitLab
// answers a token whose scopes do not reach a route, with the body this
// repository records for that refusal and with the challenge alone, and with
// the answers that are not that refusal. It needs no network and no token.
func TestRefusedForScope_ThroughTheQueryHandler_ReadsGitLabsAnswer(t *testing.T) {
	const scopeBody = `{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token.","scope":"api"}`
	tests := []struct {
		name      string
		status    int
		challenge string
		body      string
		want      bool
	}{
		{name: "the body GitLab refuses a scope with", status: http.StatusForbidden, body: scopeBody, want: true},
		{name: "the challenge alone", status: http.StatusForbidden, challenge: `Bearer realm="", error="insufficient_scope"`, body: `{"message":"403 Forbidden"}`, want: true},
		{name: "a permission refusal", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`},
		{name: "a fine-grained refusal", status: http.StatusForbidden, body: `{"error":"insufficient_granular_scope","error_description":"Access denied"}`},
		{name: "the code on another status", status: http.StatusBadRequest, body: scopeBody},
		{name: "a route GitLab does not serve", status: http.StatusNotFound, body: `{"message":"404 Not Found"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/orbit/query") {
					t.Errorf("request = %s %s, want POST /orbit/query", r.Method, r.URL.Path)
				}
				if tt.challenge != "" {
					w.Header().Set("WWW-Authenticate", tt.challenge)
				}
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := orbit.Query(context.Background(), client, readAPIQuery())
			if err == nil {
				t.Fatal("orbit.Query() error = nil, want the stand-in's refusal")
			}
			if got := refusedForScope(err); got != tt.want {
				t.Errorf("refusedForScope(%v) = %t, want %t", err, got, tt.want)
			}
		})
	}
	t.Run("an error that wraps no response", func(t *testing.T) {
		if refusedForScope(errors.New("dial tcp: connection refused")) || refusedForScope(nil) {
			t.Error("refusedForScope() = true for an error that carries no answer from GitLab")
		}
	})
}

// notServedBody is the body GitLab.com refuses an Orbit route with to an
// account it does not serve Orbit to, as this repository records it.
const notServedBody = `{"message":"403 Forbidden - No Orbit enabled namespaces available"}`

// TestNotServed_ThroughTheAccountLevelHandlers_ReadsGitLabsAnswer holds the
// gate of the subtests that need only the account able to fail: the status
// and the tool list are run against a stand-in answering the two ways
// GitLab.com declined Orbit to the fixture account on 2026-10-29 (the service
// status null, the Orbit MCP endpoint's 403) and ways that say something else
// is wrong (the token refused, its scope or its fine-grained grant, the
// account blocked, a path GitLab does not serve, a server fault, a GraphQL
// error), and only the first two are read as Orbit not being served, so a
// fault of the handler still fails its subtest. It needs no network and no
// token.
func TestNotServed_ThroughTheAccountLevelHandlers_ReadsGitLabsAnswer(t *testing.T) {
	status := func(ctx context.Context, client *gitlabclient.Client) error {
		_, err := orbit.Status(ctx, client, orbit.StatusInput{})
		return err
	}
	tools := func(ctx context.Context, client *gitlabclient.Client) error {
		_, err := orbit.Tools(ctx, client, orbit.ToolsInput{})
		return err
	}
	tests := []struct {
		name   string
		call   func(context.Context, *gitlabclient.Client) error
		status int
		body   string
		want   bool
	}{
		{name: "the service status answered null", call: status, status: http.StatusOK, body: `{"data":{"orbit":{"serviceStatus":null}}}`, want: true},
		{name: "the Orbit MCP endpoint's permission refusal", call: tools, status: http.StatusForbidden, body: notServedBody, want: true},
		{name: "the token refused", call: tools, status: http.StatusUnauthorized, body: `{"message":"401 Unauthorized"}`},
		{name: "a scope refusal", call: tools, status: http.StatusForbidden, body: `{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token.","scope":"api"}`},
		{name: "a fine-grained grant refusal", call: tools, status: http.StatusForbidden, body: `{"error":"insufficient_granular_scope","error_description":"Access denied"}`},
		{name: "the account blocked", call: tools, status: http.StatusForbidden, body: `{"message":"403 Forbidden - Your account has been blocked."}`},
		{name: "a path GitLab does not serve", call: tools, status: http.StatusNotFound, body: `{"message":"404 Not Found"}`},
		{name: "a server fault", call: tools, status: http.StatusInternalServerError, body: `{"message":"500 Internal Server Error"}`},
		{name: "a GraphQL error", call: status, status: http.StatusOK, body: `{"data":null,"errors":[{"message":"Internal server error"}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			err := tt.call(context.Background(), client)
			if err == nil {
				t.Fatal("handler error = nil, want the stand-in's answer")
			}
			if got := notServed(err); got != tt.want {
				t.Errorf("notServed(%v) = %t, want %t", err, got, tt.want)
			}
		})
	}
	t.Run("an error that wraps no response", func(t *testing.T) {
		if notServed(errors.New("dial tcp: connection refused")) || notServed(nil) {
			t.Error("notServed() = true for an error that carries no answer from GitLab")
		}
	})
}

// TestSkipUnlessServed_ANullTheHandlerReports_IsAskedOfGitLabAgain holds the
// gate able to tell GitLab's null from a handler's: the status and the schema
// handlers are run against a stand-in that answers their own documents with
// null, and the gate's document for the same field with null, with
// Query.orbit null, with a value, with a server fault or with a GraphQL error.
// Only the two nulls skip the subtest, so a handler that reads null where
// GitLab sent a value fails it. The Orbit MCP endpoint's permission refusal is
// skipped on without asking GitLab again, and a null reported by a subtest
// that reads only that endpoint fails. It needs no network and no token.
func TestSkipUnlessServed_ANullTheHandlerReports_IsAskedOfGitLabAgain(t *testing.T) {
	const (
		statusNull = `{"data":{"orbit":{"serviceStatus":null}}}`
		schemaNull = `{"data":{"orbit":{"schema":null}}}`
	)
	status := func(client *gitlabclient.Client) func(context.Context) (any, error) {
		return func(ctx context.Context) (any, error) { return orbit.Status(ctx, client, orbit.StatusInput{}) }
	}
	schema := func(client *gitlabclient.Client) func(context.Context) (any, error) {
		return func(ctx context.Context) (any, error) { return orbit.Schema(ctx, client, orbit.SchemaInput{}) }
	}
	tools := func(client *gitlabclient.Client) func(context.Context) (any, error) {
		return func(ctx context.Context) (any, error) { return orbit.Tools(ctx, client, orbit.ToolsInput{}) }
	}
	tests := []struct {
		name        string
		run         func(*gitlabclient.Client) func(context.Context) (any, error)
		field       *orbitField
		handler     string
		againStatus int
		again       string
		wantSkip    bool
		wantAsked   bool
	}{
		{name: "GitLab answers the status null again", run: status, field: readsServiceStatus, handler: statusNull, again: statusNull, wantSkip: true, wantAsked: true},
		{name: "GitLab answers Query.orbit null", run: status, field: readsServiceStatus, handler: statusNull, again: `{"data":{"orbit":null}}`, wantSkip: true, wantAsked: true},
		{name: "GitLab answers the status with a value", run: status, field: readsServiceStatus, handler: statusNull, again: `{"data":{"orbit":{"serviceStatus":{"version":"0.163.0"}}}}`, wantAsked: true},
		{name: "GitLab answers the schema null again", run: schema, field: readsSchema, handler: schemaNull, again: schemaNull, wantSkip: true, wantAsked: true},
		{name: "GitLab answers the schema with a value", run: schema, field: readsSchema, handler: schemaNull, again: `{"data":{"orbit":{"schema":{"nodes":{"nodes":[{"name":"Project"}]}}}}}`, wantAsked: true},
		{name: "asking GitLab again meets a server fault", run: status, field: readsServiceStatus, handler: statusNull, againStatus: http.StatusInternalServerError, again: `{"message":"500 Internal Server Error"}`, wantAsked: true},
		{name: "asking GitLab again meets a GraphQL error", run: status, field: readsServiceStatus, handler: statusNull, again: `{"data":null,"errors":[{"message":"Internal server error"}]}`, wantAsked: true},
		{name: "the Orbit MCP endpoint's permission refusal is not asked again", run: tools, field: readsMCPOnly, wantSkip: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			againStatus := http.StatusOK
			if tt.againStatus != 0 {
				againStatus = tt.againStatus
			}
			var asked atomic.Int32
			client := testutil.NewTestClient(t, askedAgainStandIn(t, http.StatusOK, tt.handler, againStatus, tt.again, &asked))
			_, err := skipUnlessServed(client, tt.field, tt.run(client))(context.Background())
			if err == nil {
				t.Fatal("skipUnlessServed() error = nil, want the stand-in's answer")
			}
			if got := errors.Is(err, errNotServed); got != tt.wantSkip {
				t.Errorf("skipUnlessServed() error = %v, wraps errNotServed = %t, want %t", err, got, tt.wantSkip)
			}
			if got := asked.Load() > 0; got != tt.wantAsked {
				t.Errorf("GitLab asked again = %t, want %t", got, tt.wantAsked)
			}
		})
	}
	t.Run("a null from a subtest that reads only the Orbit MCP endpoint", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("request = %s %s, want none", r.Method, r.URL.Path)
			testutil.RespondJSON(w, http.StatusInternalServerError, `{"message":"500 Internal Server Error"}`)
		}))
		reportsNull := func(context.Context) (any, error) {
			return nil, fmt.Errorf("orbit_tools: %w", orbit.ErrOrbitUnavailable)
		}
		_, err := skipUnlessServed(client, readsMCPOnly, reportsNull)(context.Background())
		if err == nil || errors.Is(err, errNotServed) {
			t.Errorf("skipUnlessServed() error = %v, want a failure that does not wrap errNotServed", err)
		}
	})
}

// TestFixtureNamespaceServed_AnIndexTheHandlerDoesNotReport_IsAskedOfGitLabAgain
// holds the gate of the subtests that need the fixture namespace able to
// fail: the graph status handler is run against a stand-in that answers its
// document with no index (a subgroup's or a project's orbit null, a
// subgroup's index null, a top-level group's access with no index beside it)
// and the gate's document for the same index with null, with an index, with
// no group or project, with a server fault or with a GraphQL error. Only the
// nulls skip the test, so a handler that reads no index where GitLab sent one
// fails it. A refusal of the handler's document is not asked again and fails
// the test whatever it is, the 403 GitLab.com refused Orbit's REST routes
// with included, and an index the handler reports is served. It needs no
// network and no token.
func TestFixtureNamespaceServed_AnIndexTheHandlerDoesNotReport_IsAskedOfGitLabAgain(t *testing.T) {
	const (
		subgroupOrbitNull = `{"data":{"group":{"orbit":null},"project":null}}`
		subgroupIndexNull = `{"data":{"group":{"orbit":{"enabled":true,"access":null,"trial":null,"indexing":null,"itemCounts":null}},"project":null}}`
		projectOrbitNull  = `{"data":{"group":null,"project":{"orbit":null}}}`
		topLevelNoIndex   = `{"data":{"group":{"orbit":{"enabled":false,"access":{"state":"TRIAL_NOT_ELIGIBLE","reason":null,"turn_on_denial_reason":"PURCHASE_REQUIRED"},"trial":null,"indexing":null,"itemCounts":null}},"project":null}}`
		indexNull         = `{"data":{"group":{"orbit":{"indexing":null,"itemCounts":null}},"project":null}}`
		indexed           = `{"data":{"group":{"orbit":{"indexing":{"state":"READY"},"itemCounts":{"domains":[{"name":"code_review"}]}}},"project":null}}`
		scopeBody         = `{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token.","scope":"api"}`
	)
	// What the gate makes of an answer: the test runs, skips or fails.
	const (
		served = "served"
		skip   = "skip"
		fail   = "fail"
	)
	tests := []struct {
		name          string
		handlerStatus int
		handler       string
		againStatus   int
		again         string
		want          string
		wantAsked     bool
	}{
		{name: "GitLab answers the subgroup's orbit null again", handler: subgroupOrbitNull, again: subgroupOrbitNull, want: skip, wantAsked: true},
		{name: "GitLab answers the subgroup's index null again", handler: subgroupIndexNull, again: indexNull, want: skip, wantAsked: true},
		{name: "GitLab answers the project's orbit null again", handler: projectOrbitNull, again: projectOrbitNull, want: skip, wantAsked: true},
		{name: "GitLab answers the top-level group's index null again", handler: topLevelNoIndex, again: indexNull, want: skip, wantAsked: true},
		{name: "GitLab answers an index where the handler read null", handler: subgroupOrbitNull, again: indexed, want: fail, wantAsked: true},
		{name: "GitLab answers an index beside the top-level group's access", handler: topLevelNoIndex, again: indexed, want: fail, wantAsked: true},
		{name: "GitLab answers no group or project at the path", handler: subgroupOrbitNull, again: `{"data":{"group":null,"project":null}}`, want: fail, wantAsked: true},
		{name: "asking GitLab again meets a server fault", handler: subgroupOrbitNull, againStatus: http.StatusInternalServerError, again: `{"message":"500 Internal Server Error"}`, want: fail, wantAsked: true},
		{name: "asking GitLab again meets a GraphQL error", handler: subgroupOrbitNull, again: `{"data":null,"errors":[{"message":"Internal server error"}]}`, want: fail, wantAsked: true},
		{name: "the 403 GitLab.com refused Orbit's REST routes with", handlerStatus: http.StatusForbidden, handler: notServedBody, want: fail},
		{name: "a scope refusal", handlerStatus: http.StatusForbidden, handler: scopeBody, want: fail},
		{name: "the token refused", handlerStatus: http.StatusUnauthorized, handler: `{"message":"401 Unauthorized"}`, want: fail},
		{name: "the index the handler reports", handler: `{"data":{"group":{"orbit":{"enabled":true,"access":null,"trial":null,"indexing":{"state":"READY"},"itemCounts":null}},"project":null}}`, want: served},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handlerStatus, againStatus := http.StatusOK, http.StatusOK
			if tt.handlerStatus != 0 {
				handlerStatus = tt.handlerStatus
			}
			if tt.againStatus != 0 {
				againStatus = tt.againStatus
			}
			var asked atomic.Int32
			client := testutil.NewTestClient(t, askedAgainStandIn(t, handlerStatus, tt.handler, againStatus, tt.again, &asked))
			err := fixtureNamespaceServed(context.Background(), client, "jmrp-oss/orbit-fixtures")
			got := fail
			switch {
			case err == nil:
				got = served
			case errors.Is(err, errNotServed):
				got = skip
			}
			if got != tt.want {
				t.Errorf("fixtureNamespaceServed() error = %v, read as %s, want %s", err, got, tt.want)
			}
			if gotAsked := asked.Load() > 0; gotAsked != tt.wantAsked {
				t.Errorf("GitLab asked again = %t, want %t", gotAsked, tt.wantAsked)
			}
		})
	}
}

// TestTopLevelAccess_AnAccessTheHandlerDoesNotReport_SkipsOnlyBelowTheOwnerRole
// holds the top-level access subtest able to fail: the graph status handler is
// run against a stand-in that answers its document for the top-level group
// with GitLab's answer to a member below Owner (Orbit turned on, the access,
// the trial and the index null), with the index and no access beside it, with
// an access, or with a refusal, and answers the subtest's own role document
// ([topLevelRoleDocument]) with a role, Orbit's enabled and the access. Only a
// role below Owner with Orbit turned on and the access null again skips, as
// gitlab-community answered the fixture account on 2026-12-07 (NO_ACCESS at the
// root, which a share from a subgroup does not count); an Owner answered no
// access, an access GitLab answers where the handler reported none, no enabled,
// Orbit turned off, no group, a role answered without its integer (which read
// as zero would pass for NO_ACCESS), a server fault and a GraphQL error fail, and an
// access the handler reports passes without a second ask. It needs no network
// and no token.
func TestTopLevelAccess_AnAccessTheHandlerDoesNotReport_SkipsOnlyBelowTheOwnerRole(t *testing.T) {
	const (
		belowOwner  = `{"data":{"group":{"orbit":{"enabled":true,"enabledAt":null,"access":null,"trial":null,"indexing":null,"itemCounts":null}},"project":null}}`
		indexNoAcc  = `{"data":{"group":{"orbit":{"enabled":true,"enabledAt":null,"access":null,"trial":null,"indexing":{"state":"READY"},"itemCounts":null}},"project":null}}`
		withAccess  = `{"data":{"group":{"orbit":{"enabled":false,"access":{"state":"TRIAL_NOT_ELIGIBLE","reason":null,"turn_on_denial_reason":"PURCHASE_REQUIRED"},"trial":null,"indexing":null,"itemCounts":null}},"project":null}}`
		noAccess    = `{"data":{"group":{"maxAccessLevel":{"integerValue":0,"stringValue":"NO_ACCESS"},"orbit":{"enabled":true,"access":null}}}}`
		developer   = `{"data":{"group":{"maxAccessLevel":{"integerValue":30,"stringValue":"DEVELOPER"},"orbit":{"enabled":true,"access":null}}}}`
		owner       = `{"data":{"group":{"maxAccessLevel":{"integerValue":50,"stringValue":"OWNER"},"orbit":{"enabled":true,"access":null}}}}`
		accessAgain = `{"data":{"group":{"maxAccessLevel":{"integerValue":30,"stringValue":"DEVELOPER"},"orbit":{"enabled":true,"access":{"state":"LICENSED"}}}}}`
		noEnabled   = `{"data":{"group":{"maxAccessLevel":{"integerValue":30,"stringValue":"DEVELOPER"},"orbit":{"enabled":null,"access":null}}}}`
		orbitNull   = `{"data":{"group":{"maxAccessLevel":{"integerValue":30,"stringValue":"DEVELOPER"},"orbit":null}}}`
		turnedOff   = `{"data":{"group":{"maxAccessLevel":{"integerValue":30,"stringValue":"DEVELOPER"},"orbit":{"enabled":false,"access":null}}}}`
		roleNull    = `{"data":{"group":{"maxAccessLevel":{"integerValue":null,"stringValue":"DEVELOPER"},"orbit":{"enabled":true,"access":null}}}}`
	)
	// What the subtest makes of an answer: it passes, skips or fails.
	const (
		pass = "pass"
		skip = "skip"
		fail = "fail"
	)
	tests := []struct {
		name          string
		handlerStatus int
		handler       string
		againStatus   int
		again         string
		want          string
		wantAsked     bool
	}{
		{name: "a token with no role at the root, as gitlab-community answers", handler: belowOwner, again: noAccess, want: skip, wantAsked: true},
		{name: "a Developer of the top-level group", handler: belowOwner, again: developer, want: skip, wantAsked: true},
		{name: "an index the handler reports with no access beside it", handler: indexNoAcc, again: developer, want: skip, wantAsked: true},
		{name: "an Owner answered no access", handler: belowOwner, again: owner, want: fail, wantAsked: true},
		{name: "an access GitLab answers where the handler reported none", handler: belowOwner, again: accessAgain, want: fail, wantAsked: true},
		{name: "no enabled", handler: belowOwner, again: noEnabled, want: fail, wantAsked: true},
		{name: "no Orbit setting", handler: belowOwner, again: orbitNull, want: fail, wantAsked: true},
		{name: "Orbit turned off", handler: belowOwner, again: turnedOff, want: fail, wantAsked: true},
		{name: "no group", handler: belowOwner, again: `{"data":{"group":null}}`, want: fail, wantAsked: true},
		{name: "a role GitLab answers no integer for", handler: belowOwner, again: roleNull, want: fail, wantAsked: true},
		{name: "asking GitLab again meets a server fault", handler: belowOwner, againStatus: http.StatusInternalServerError, again: `{"message":"500 Internal Server Error"}`, want: fail, wantAsked: true},
		{name: "asking GitLab again meets a GraphQL error", handler: belowOwner, again: `{"data":null,"errors":[{"message":"Internal server error"}]}`, want: fail, wantAsked: true},
		{name: "the access the handler reports to an Owner", handler: withAccess, want: pass},
		{name: "the token refused", handlerStatus: http.StatusUnauthorized, handler: `{"message":"401 Unauthorized"}`, want: fail},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handlerStatus, againStatus := http.StatusOK, http.StatusOK
			if tt.handlerStatus != 0 {
				handlerStatus = tt.handlerStatus
			}
			if tt.againStatus != 0 {
				againStatus = tt.againStatus
			}
			var asked atomic.Int32
			client := testutil.NewTestClient(t, askedAgainStandIn(t, handlerStatus, tt.handler, againStatus, tt.again, &asked))
			_, err := topLevelAccess(context.Background(), client, "gitlab-community")
			got := fail
			switch {
			case err == nil:
				got = pass
			case errors.Is(err, errNotOwner):
				got = skip
			}
			if got != tt.want {
				t.Errorf("topLevelAccess() error = %v, read as %s, want %s", err, got, tt.want)
			}
			if gotAsked := asked.Load() > 0; gotAsked != tt.wantAsked {
				t.Errorf("GitLab asked again = %t, want %t", gotAsked, tt.wantAsked)
			}
		})
	}
}

// askedAgainStandIn is the GitLab of
// TestSkipUnlessServed_ANullTheHandlerReports_IsAskedOfGitLabAgain,
// TestFixtureNamespaceServed_AnIndexTheHandlerDoesNotReport_IsAskedOfGitLabAgain
// and TestTopLevelAccess_AnAccessTheHandlerDoesNotReport_SkipsOnlyBelowTheOwnerRole:
// it refuses the Orbit MCP endpoint as GitLab.com refuses an account it does
// not serve, answers a handler's GraphQL document with handlerStatus and
// handlerAnswer, and answers the gate's own document ([orbitField],
// [orbitIndexDocument] and [topLevelRoleDocument]), counted in asked, with
// againStatus and again.
func askedAgainStandIn(t *testing.T, handlerStatus int, handlerAnswer string, againStatus int, again string, asked *atomic.Int32) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/orbit/mcp") {
			testutil.RespondJSON(w, http.StatusForbidden, notServedBody)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read the request body: %v", err)
			return
		}
		if !strings.Contains(string(body), "OrbitLive") {
			testutil.RespondJSON(w, handlerStatus, handlerAnswer)
			return
		}
		asked.Add(1)
		testutil.RespondJSON(w, againStatus, again)
	})
}

// queryAnswer is the raw answer a stand-in gives POST /orbit/query: the
// envelope GitLab.com answered on 2026-10-29 (41l in the capture), with the
// nodes, the has_more and the row count a test names.
func queryAnswer(nodes string, hasMore bool, rows int) string {
	return fmt.Sprintf(`{"result":{"format_version":"6.0.0","query_type":"traversal","nodes":[%s],"edges":[],"pagination":{"has_more":%t,"truncated":false}},"query_type":"traversal","row_count":%d}`, nodes, hasMore, rows)
}

// TestProvisionedRun_AnAnswerWithNoRow_FailsNamingTheStatement holds the
// subtests that read what cmd/orbit_fixtures provisions able to fail: a
// statement GitLab answers with no row is an error that names it, since the
// setup made what it reads and an empty answer means the index has not
// caught up with it or the graph lost it (issue 1588), and one GitLab answers
// with a row is the summary queryRun logs. It needs no network and no token.
func TestProvisionedRun_AnAnswerWithNoRow_FailsNamingTheStatement(t *testing.T) {
	const statement = "MATCH (w:WorkItem)-[:IN_PROJECT]->(p:Project {full_path: 'ns/kg-fixtures'}) RETURN w.id"
	tests := []struct {
		name    string
		answer  string
		wantErr bool
	}{
		{name: "no row", answer: queryAnswer("", false, 0), wantErr: true},
		{name: "one row", answer: queryAnswer(`{"type":"WorkItem","id":"1"}`, false, 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/orbit/query") {
					t.Errorf("request = %s %s, want POST /orbit/query", r.Method, r.URL.Path)
				}
				testutil.RespondJSON(w, http.StatusOK, tt.answer)
			}))
			out, err := provisionedRun(client, statement)(context.Background())
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("provisionedRun() error = %v, want the summary of one row", err)
				}
				if out != "query_type=traversal row_count=1" {
					t.Errorf("provisionedRun() = %v, want the row summary queryRun logs", out)
				}
				return
			}
			if !errors.Is(err, errNoRow) {
				t.Fatalf("provisionedRun() error = %v, want errNoRow", err)
			}
			if !strings.Contains(err.Error(), statement) {
				t.Errorf("provisionedRun() error = %q, want it to name the statement", err)
			}
		})
	}
}

// TestMergedFixtureRun_AnAnswerWithNoRow_SkipsOnlyWhenGitLabWithheldTheMergeRequest
// holds the subtests that read the fixture merge request able to fail, the
// way TestTopLevelAccess_AnAccessTheHandlerDoesNotReport_SkipsOnlyBelowTheOwnerRole
// holds the access subtest: a stand-in answers the query with no row, or with
// one, and answers the merge requests of kg-fixtures, the token's role there
// ([fixtureRoleDocument]) and main as each case says. Only no merge request
// from kg-fixtures itself (one from a fork is passed over, on whatever page),
// the Developer role, and a main that does not let Developers push or merge
// skips, naming the role and what main withholds; a merge request GitLab
// holds, a Maintainer, a Reporter, a Developer main lets push and merge, no
// role, no main, and a failure to ask each fail with GitLab's answer beside
// the empty one, and an answer with a row passes without asking anything. It
// needs no network and no token.
func TestMergedFixtureRun_AnAnswerWithNoRow_SkipsOnlyWhenGitLabWithheldTheMergeRequest(t *testing.T) {
	const (
		statement  = "MATCH (mr:MergeRequest {source_branch: 'feature/restock-helper'}) RETURN mr.id"
		developer  = `{"data":{"project":{"maxAccessLevel":{"integerValue":30,"stringValue":"DEVELOPER"}}}}`
		ownMerged  = `[{"iid":1,"state":"merged","source_project_id":10,"target_project_id":10,"target_branch":"main"}]`
		fromFork   = `[{"iid":7,"state":"opened","source_project_id":99,"target_project_id":10,"target_branch":"main"}]`
		mainClosed = `{"name":"main","developers_can_push":false,"developers_can_merge":false}`
		mainOpen   = `{"name":"main","developers_can_push":true,"developers_can_merge":true}`
		mergeOnly  = `{"name":"main","developers_can_push":true,"developers_can_merge":false}`
		pushOnly   = `{"name":"main","developers_can_push":false,"developers_can_merge":true}`
	)
	const (
		pass = iota
		skip
		fail
	)
	tests := []struct {
		mergedFixtureStandIn
		name      string
		want      int
		wantSays  string
		wantAsked bool
	}{
		{name: "a row", rows: 1, want: pass},
		{name: "a Developer main lets neither push nor merge", requests: []string{"[]"}, role: developer, branch: mainClosed, want: skip, wantSays: "role in ns/kg-fixtures is DEVELOPER, main there lets Developers push: false and merge: false", wantAsked: true},
		{name: "a Developer main lets push and not merge", requests: []string{"[]"}, role: developer, branch: mergeOnly, want: skip, wantSays: "push: true and merge: false", wantAsked: true},
		{name: "a Developer main lets merge and not push", requests: []string{"[]"}, role: developer, branch: pushOnly, want: skip, wantSays: "push: false and merge: true", wantAsked: true},
		{name: "a merge request from a fork alone, on two pages", requests: []string{fromFork, fromFork}, role: developer, branch: mainClosed, want: skip, wantSays: "DEVELOPER", wantAsked: true},
		{name: "a merge request GitLab holds", requests: []string{ownMerged}, want: fail, wantSays: "GitLab holds the fixture merge request !1 of ns/kg-fixtures (merged)"},
		{name: "a Developer main lets push and merge", requests: []string{"[]"}, role: developer, branch: mainOpen, want: fail, wantSays: "main lets Developers push and merge", wantAsked: true},
		{name: "a Maintainer", requests: []string{"[]"}, role: `{"data":{"project":{"maxAccessLevel":{"integerValue":40,"stringValue":"MAINTAINER"}}}}`, want: fail, wantSays: "is MAINTAINER, which may push to and merge into main", wantAsked: true},
		{name: "a Reporter", requests: []string{"[]"}, role: `{"data":{"project":{"maxAccessLevel":{"integerValue":20,"stringValue":"REPORTER"}}}}`, want: fail, wantSays: "is REPORTER, below the Developer role", wantAsked: true},
		{name: "no role", requests: []string{"[]"}, role: `{"data":{"project":{"maxAccessLevel":{"integerValue":null,"stringValue":"DEVELOPER"}}}}`, want: fail, wantSays: "no project, or no role in it", wantAsked: true},
		{name: "no project", requests: []string{"[]"}, role: `{"data":{"project":null}}`, want: fail, wantSays: "no project, or no role in it", wantAsked: true},
		{name: "a GraphQL error", requests: []string{"[]"}, role: `{"data":null,"errors":[{"message":"Internal server error"}]}`, want: fail, wantSays: "Internal server error", wantAsked: true},
		{name: "a role GitLab fails to answer", requests: []string{"[]"}, role: `{"message":"500 Internal Server Error"}`, roleStatus: http.StatusInternalServerError, want: fail, wantSays: "asking GitLab why ns/kg-fixtures holds no fixture merge request", wantAsked: true},
		{name: "no main", requests: []string{"[]"}, role: developer, branch: `{"message":"404 Branch Not Found"}`, branchStatus: http.StatusNotFound, want: fail, wantSays: "reading main", wantAsked: true},
		{name: "merge requests GitLab fails to list", requests: []string{`{"message":"500 Internal Server Error"}`}, want: fail, wantSays: "asking GitLab why ns/kg-fixtures holds no fixture merge request"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var asked atomic.Int32
			client := testutil.NewTestClient(t, tt.handler(t, &asked))

			_, err := mergedFixtureRun(client, "ns", statement)(context.Background())

			got := fail
			switch {
			case err == nil:
				got = pass
			case errors.Is(err, errSetupWithheld):
				got = skip
			}
			if got != tt.want {
				t.Fatalf("mergedFixtureRun() error = %v, outcome %d, want %d (0 pass, 1 skip, 2 fail)", err, got, tt.want)
			}
			if err != nil && !strings.Contains(err.Error(), tt.wantSays) {
				t.Errorf("mergedFixtureRun() error = %q, want it to say %q", err, tt.wantSays)
			}
			if tt.want == fail && !errors.Is(err, errNoRow) {
				t.Errorf("mergedFixtureRun() error = %v, want the empty answer kept beside GitLab's", err)
			}
			if tt.want == skip && !strings.Contains(err.Error(), statement) {
				t.Errorf("mergedFixtureRun() error = %q, want the skip to name the statement", err)
			}
			if (asked.Load() > 0) != tt.wantAsked {
				t.Errorf("the token's role was asked %d times, want asked %t", asked.Load(), tt.wantAsked)
			}
		})
	}
}

// mergedFixtureStandIn is what the stand-in of
// TestMergedFixtureRun_AnAnswerWithNoRow_SkipsOnlyWhenGitLabWithheldTheMergeRequest
// answers: rows rows to the query, one page of requests per entry to the
// merge requests of ns/kg-fixtures (an entry holding a message is answered
// 500), role to the token's role with roleStatus (200 when zero), and branch
// to main with branchStatus (200 when zero).
type mergedFixtureStandIn struct {
	rows         int
	requests     []string
	role         string
	roleStatus   int
	branch       string
	branchStatus int
}

// handler answers each request as the stand-in says, counting the questions
// for the token's role in asked, and reports any other request.
func (s mergedFixtureStandIn) handler(t *testing.T, asked *atomic.Int32) http.Handler {
	t.Helper()
	const (
		mrPath     = "/api/v4/projects/ns%2Fkg-fixtures/merge_requests"
		branchPath = "/api/v4/projects/ns%2Fkg-fixtures/repository/branches/main"
	)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/orbit/query"):
			nodes := ""
			if s.rows > 0 {
				nodes = `{"type":"MergeRequest","id":"1"}`
			}
			testutil.RespondJSON(w, http.StatusOK, queryAnswer(nodes, false, s.rows))
		case r.URL.EscapedPath() == mrPath:
			s.answerPage(t, w, r)
		case strings.HasSuffix(r.URL.Path, "/graphql"):
			asked.Add(1)
			testutil.RespondJSON(w, cmp.Or(s.roleStatus, http.StatusOK), s.role)
		case r.URL.EscapedPath() == branchPath:
			testutil.RespondJSON(w, cmp.Or(s.branchStatus, http.StatusOK), s.branch)
		default:
			t.Errorf("request %s %s, which the stand-in does not answer", r.Method, r.URL.EscapedPath())
		}
	})
}

// answerPage answers the page of merge requests r asks for, with the next
// page's number while there is one.
func (s mergedFixtureStandIn) answerPage(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	page, _ := strconv.Atoi(cmp.Or(r.URL.Query().Get("page"), "1"))
	if page < 1 || page > len(s.requests) {
		t.Errorf("page %d of the merge requests asked, and the stand-in has %d", page, len(s.requests))
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
		return
	}
	if page < len(s.requests) {
		w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
	}
	status := http.StatusOK
	if strings.HasPrefix(s.requests[page-1], `{"message"`) {
		status = http.StatusInternalServerError
	}
	testutil.RespondJSON(w, status, s.requests[page-1])
}

// TestResponseFormatProblem_AnIncompleteAnswer_IsNamed holds the live
// response format subtest to a version and a schema object with properties,
// so an empty answer GitLab.com sends cannot pass it. It needs no network.
func TestResponseFormatProblem_AnIncompleteAnswer_IsNamed(t *testing.T) {
	schema := map[string]any{"type": "object", "properties": map[string]any{"result": map[string]any{}}}
	tests := []struct {
		name string
		out  orbit.QueryResponseFormatOutput
		want string
	}{
		{name: "version and schema", out: orbit.QueryResponseFormatOutput{Version: "6.0.0", Schema: schema}},
		{name: "empty", out: orbit.QueryResponseFormatOutput{}, want: "no version"},
		{name: "no schema", out: orbit.QueryResponseFormatOutput{Version: "6.0.0"}, want: "not a JSON Schema object"},
		{name: "a schema with no property", out: orbit.QueryResponseFormatOutput{Version: "6.0.0", Schema: map[string]any{"type": "object"}}, want: "no properties"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := responseFormatProblem(tt.out)
			if (tt.want == "") != (got == "") || !strings.Contains(got, tt.want) {
				t.Errorf("responseFormatProblem() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestCommandActionsProblem_ACommandLeftOutOrMisnamed_IsNamed holds the live
// command list subtest to the three commands and the action each is run by,
// so a list without one of them cannot pass it. It needs no network.
func TestCommandActionsProblem_ACommandLeftOutOrMisnamed_IsNamed(t *testing.T) {
	all := []orbit.Command{
		{Name: "query_graph", PerformedBy: "orbit.query"},
		{Name: "get_graph_schema", PerformedBy: "orbit.schema"},
		{Name: "get_response_format", PerformedBy: "orbit.response_format"},
		{Name: "a_new_command"},
	}
	tests := []struct {
		name     string
		commands []orbit.Command
		want     string
	}{
		{name: "all three, and one more", commands: all},
		{name: "no command", want: "get_graph_schema is not listed; get_response_format is not listed; query_graph is not listed"},
		{name: "the query command alone", commands: all[:1], want: "get_graph_schema is not listed; get_response_format is not listed"},
		{name: "the schema read by another action", commands: []orbit.Command{all[0], {Name: "get_graph_schema", PerformedBy: "orbit.query"}, all[2]}, want: `get_graph_schema is run by "orbit.query", want orbit.schema`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := commandActionsProblem(orbit.CommandListOutput{Commands: tt.commands}); got != tt.want {
				t.Errorf("commandActionsProblem() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestSkipLimitProblem_ThePageGitLabAnswers_IsTheSecondProjectByID holds the
// SKIP and LIMIT subtest to what it asks: the second fixture project by id,
// with has_more set exactly when the namespace holds a project after it. An
// answer that only ran used to pass it.
func TestSkipLimitProblem_ThePageGitLabAnswers_IsTheSecondProjectByID(t *testing.T) {
	second := `{"type":"Project","id":"83234232"}`
	tests := []struct {
		name    string
		answer  string
		ids     []string
		wantErr string
	}{
		{name: "the second of two", answer: queryAnswer(second, false, 1), ids: []string{"83234232", "83234203"}},
		{name: "the second of three, with one after it", answer: queryAnswer(second, true, 1), ids: []string{"83234203", "83234232", "83234999"}},
		{name: "the first project", answer: queryAnswer(`{"type":"Project","id":"83234203"}`, false, 1), ids: []string{"83234203", "83234232"}, wantErr: "answered project 83234203"},
		{name: "has_more with nothing after it", answer: queryAnswer(second, true, 1), ids: []string{"83234203", "83234232"}, wantErr: "has_more=true"},
		{name: "no has_more with one after it", answer: queryAnswer(second, false, 1), ids: []string{"83234203", "83234232", "83234999"}, wantErr: "has_more=false"},
		{name: "no row", answer: queryAnswer("", false, 0), ids: []string{"83234203", "83234232"}, wantErr: "answered row_count=0 with nodes=0"},
		{name: "two rows from the second on, as LIMIT 2 would answer", answer: queryAnswer(second+`,{"type":"Project","id":"83234300"}`, true, 2), ids: []string{"83234203", "83234232", "83234300", "83234400"}, wantErr: "answered row_count=2 with nodes=2"},
		{name: "one node counted as two rows", answer: queryAnswer(second, false, 2), ids: []string{"83234203", "83234232"}, wantErr: "answered row_count=2 with nodes=1"},
		{name: "no has_more", answer: `{"result":{"format_version":"6.0.0","query_type":"traversal","nodes":[` + second + `],"edges":[],"pagination":{"truncated":false}},"query_type":"traversal","row_count":1}`, ids: []string{"83234203", "83234232"}, wantErr: "no boolean has_more"},
		{name: "has_more as a string", answer: `{"result":{"format_version":"6.0.0","query_type":"traversal","nodes":[` + second + `],"edges":[],"pagination":{"has_more":"false"}},"query_type":"traversal","row_count":1}`, ids: []string{"83234203", "83234232"}, wantErr: "no boolean has_more"},
		{name: "one fixture project", answer: queryAnswer(second, false, 1), ids: []string{"83234232"}, wantErr: "needs two fixture projects"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out orbit.QueryOutput
			if err := json.Unmarshal([]byte(tt.answer), &out); err != nil {
				t.Fatalf("decode the stand-in answer: %v", err)
			}
			got := skipLimitProblem(out, tt.ids)
			if tt.wantErr == "" {
				if got != "" {
					t.Errorf("skipLimitProblem() = %q, want none", got)
				}
				return
			}
			if !strings.Contains(got, tt.wantErr) {
				t.Errorf("skipLimitProblem() = %q, want it to say %q", got, tt.wantErr)
			}
		})
	}
}

// testOrbitLiveFixtures exercises the query types GitLab infers from GQL
// against the live fixture data the setup script provisions in any GitLab
// namespace (defaults to gitlab-community/community-projects/jmrp,
// configurable via ORBIT_FIXTURES_NAMESPACE). All subtests bound their nodes by path or by a
// literal property instead of hardcoded project ids so the test is portable
// across namespaces. What the setup provisions is read through
// [provisionedRun], which fails on an answer with no row (issue 1588).
func testOrbitLiveFixtures(t *testing.T) {
	t.Helper()
	client := newLiveClient(t)
	namespace := orbitFixturesNamespace()
	requireOrbitServed(t, client, namespace)

	summarize(t, "Project_kg_fixtures_by_path", provisionedRun(client,
		projectByPath(namespace, kgFixturesProjectPath, "p.id, p.full_path, p.name")))

	summarize(t, "Project_security_fixtures_by_equality", provisionedRun(client,
		"MATCH (p:Project) WHERE p.full_path = '"+projectPath(namespace, securityFixturesProjectPath)+"' RETURN p.id, p.full_path"))

	// Count active milestones. The setup script provisions one active
	// milestone (the KG coverage one); other namespaces may hold more.
	summarize(t, "Milestone_count_active", queryRun(client,
		"MATCH (m:Milestone {state: 'active'}) RETURN count(m) AS active_milestones"))

	// Count Python source files. The File entity does not expose a project
	// property to bound by, so the count is by path suffix across every file
	// the caller may read. Each fixture project contributes 8-9 .py files.
	summarize(t, "File_count_python", queryRun(client,
		"MATCH (f:File) WHERE f.path ENDS WITH '.py' RETURN count(f) AS python_files"))

	// Fetch the squash-merged MR the setup script creates. The MR id is
	// dynamic per instance, so it is matched by its branches. It skips when
	// the setup could not make it as the token's role ([mergedFixtureRun]).
	summarize(t, "MergeRequest_in_kg_fixtures", mergedFixtureRun(client, namespace,
		"MATCH (mr:MergeRequest {source_branch: '"+fixtureBranch+"', target_branch: 'main'}) "+
			"RETURN mr.id, mr.iid, mr.title, mr.state, mr.source_branch"))

	// The issues the setup script creates in kg-fixtures, which the graph
	// holds as work items in the project: no subtest read one until the graph
	// was found to hold none (issue 1588).
	summarize(t, "WorkItem_in_kg_fixtures", provisionedRun(client,
		"MATCH (w:WorkItem)-[:IN_PROJECT]->(p:Project {full_path: '"+projectPath(namespace, kgFixturesProjectPath)+"'}) "+
			"RETURN w.id, w.iid, w.title, w.state LIMIT 10"))

	// Count the detected vulnerabilities of security-fixtures, where the setup
	// provisions 5 such findings (1 critical AWS key, 3 high SQLi/eval, 1
	// medium weak-hash) via the SAST and Secret Detection templates; the exact
	// number depends on how many analyzers have finished. The count is bound
	// to the project through IN_PROJECT, since unbound it counted every
	// vulnerability the token reads in gitlab-community, tens of thousands of
	// them (33,131 on 2026-12-14), and passed whatever the fixture held. It
	// is grouped by the project so that no vulnerability is no row, which
	// [provisionedRun] fails on, where a count alone answers one row of zero.
	summarize(t, "Vulnerability_count_detected", provisionedRun(client,
		"MATCH (v:Vulnerability {state: 'detected'})-[:IN_PROJECT]->(p:Project {full_path: '"+projectPath(namespace, securityFixturesProjectPath)+"'}) "+
			"RETURN p.full_path, count(v) AS open_vulnerabilities"))

	// What the kg-fixtures project is connected to, in both directions: its
	// group, creator and labels are reached by incoming relationships, which
	// the undirected pattern takes with the outgoing ones.
	summarize(t, "Neighbors_kg_fixtures", provisionedRun(client,
		"MATCH (p:Project {full_path: '"+projectPath(namespace, kgFixturesProjectPath)+"'})--(n) RETURN n"))
}

// responseFormatProblem says what is missing from the raw response format
// GitLab.com answered, or "" when it carries a version and a schema object
// with properties, so an empty answer cannot pass as one.
func responseFormatProblem(out orbit.QueryResponseFormatOutput) string {
	if out.Version == "" {
		return "the response format came back with no version"
	}
	schema, ok := out.Schema.(map[string]any)
	if !ok {
		return fmt.Sprintf("the response format came back with the schema %v, not a JSON Schema object", out.Schema)
	}
	if properties, _ := schema["properties"].(map[string]any); len(properties) == 0 {
		return "the response format's schema has no properties"
	}
	return ""
}

// commandActionsProblem says which command of [commandActionsWanted] the
// command list leaves out or names another action for, or "" when each is
// listed with its action, so a list without them cannot pass.
func commandActionsProblem(out orbit.CommandListOutput) string {
	performedBy := make(map[string]string, len(out.Commands))
	for _, command := range out.Commands {
		performedBy[command.Name] = command.PerformedBy
	}
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(commandActionsWanted)) {
		action, listed := performedBy[name]
		switch {
		case !listed:
			problems = append(problems, name+" is not listed")
		case action != commandActionsWanted[name]:
			problems = append(problems, fmt.Sprintf("%s is run by %q, want %s", name, action, commandActionsWanted[name]))
		}
	}
	return strings.Join(problems, "; ")
}

// firstSkill reads the first skill GitLab.com lists, with its files. Which
// skills GitLab.com deploys is its own business, so none is named here: one
// listed is one that can be read and holds a file.
func firstSkill(ctx context.Context, client *gitlabclient.Client) (orbit.SkillGetOutput, error) {
	list, err := orbit.SkillList(ctx, client, orbit.SkillListInput{})
	if err != nil {
		return orbit.SkillGetOutput{}, err
	}
	if len(list.Skills) == 0 {
		return orbit.SkillGetOutput{}, errors.New("GitLab.com lists no Orbit skill")
	}
	skill, err := orbit.SkillGet(ctx, client, orbit.SkillGetInput{Name: list.Skills[0].Name})
	if err != nil {
		return orbit.SkillGetOutput{}, err
	}
	if len(skill.Files) == 0 {
		return orbit.SkillGetOutput{}, fmt.Errorf("skill %s holds no file", skill.Name)
	}
	return skill, nil
}

// pricingFile is the fixture module whose outline the outline subtest reads,
// one cmd/orbit_fixtures commits to kg-fixtures.
const pricingFile = "src/acme/orders/pricing.py"

// pricingDefinitions are the functions pricingFile defines, which the indexer
// reads as definitions.
var pricingDefinitions = []string{"compute_subtotal", "apply_discount", "compute_total"}

// pricingFixture is pricingFile as this repository commits it, the bytes
// cmd/orbit_fixtures pushes to kg-fixtures' default branch, read from the
// package directory go test runs in.
const pricingFixture = "../../fixtures/orbit/kg-fixtures/" + pricingFile

// fixtureDefinition reads where the top-level function name lies in the
// committed pricingFixture and the lines it is made of, without asking Orbit:
// from its def line to the last line before the next top-level statement or
// the end of the file that is not blank. It is the definition a range Orbit
// answers is held to, so a range that stops inside the function or runs into
// the next one fails even when the lines it names read the way Orbit said.
func fixtureDefinition(name string) (lineRange, []string, error) {
	data, err := os.ReadFile(pricingFixture)
	if err != nil {
		return lineRange{}, nil, fmt.Errorf("read the committed fixture: %w", err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	start := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, "def "+name+"(") })
	if start < 0 {
		return lineRange{}, nil, fmt.Errorf("%s defines no top-level function %s", pricingFixture, name)
	}
	end := start
	for i := start + 1; i < len(lines); i++ {
		if lines[i] != "" && !strings.HasPrefix(lines[i], " ") && !strings.HasPrefix(lines[i], "\t") {
			break
		}
		if strings.TrimSpace(lines[i]) != "" {
			end = i
		}
	}
	return lineRange{Start: start + 1, End: end + 1}, lines[start : end+1], nil
}

// lineRange is where one definition lies in its file, 1-based and inclusive,
// named as repository.file_get takes it.
type lineRange struct {
	Start int `json:"start_line"`
	End   int `json:"end_line"`
}

// fileOutline reads the outline of pricingFile the way issue 1712 decided
// and repository.file_get's guidance says: file_definitions for each
// definition and the line it starts on, then orbit.query for the line it ends
// on, which the named query does not return. It returns the fixture project's
// id with the range of every function pricingDefinitions names, and fails
// unless both answer each of them, with an end at or after its start.
func fileOutline(ctx context.Context, client *gitlabclient.Client, namespace string) (int64, map[string]lineRange, error) {
	project, _, err := client.GL().Projects.GetProject(projectPath(namespace, kgFixturesProjectPath), nil, gl.WithContext(ctx))
	if err != nil {
		return 0, nil, fmt.Errorf("read the project %s: %w", projectPath(namespace, kgFixturesProjectPath), err)
	}
	named, err := orbit.NamedQuery(ctx, client, orbit.NamedQueryInput{
		Name:       "file_definitions",
		Parameters: map[string]any{"project_id": project.ID, "file_path": pricingFile},
	})
	if err != nil {
		return 0, nil, err
	}
	starts := definitionLines(named, "start_line")
	ranged, err := liveQueryAs(ctx, client, orbit.QueryInput{
		ResponseFormat: "raw",
		Query:          fmt.Sprintf("MATCH (d:Definition {project_id: %d, file_path: '%s'}) RETURN d.name, d.start_line, d.end_line", project.ID, pricingFile),
	})
	if err != nil {
		return 0, nil, err
	}
	rangedStarts, ends := definitionLines(ranged, "start_line"), definitionLines(ranged, "end_line")
	outline := make(map[string]lineRange, len(pricingDefinitions))
	for _, name := range pricingDefinitions {
		start, end := starts[name], ends[name]
		switch {
		case start < 1:
			return 0, nil, fmt.Errorf("file_definitions on %s answered %d definitions with a start_line and not %s: %w", pricingFile, len(starts), name, errNoRow)
		case rangedStarts[name] != start:
			return 0, nil, fmt.Errorf("%s starts on line %d in file_definitions and on line %d in orbit.query", name, start, rangedStarts[name])
		case end < start:
			return 0, nil, fmt.Errorf("orbit.query answered %s ending on line %d, before the line %d it starts on", name, end, start)
		}
		outline[name] = lineRange{Start: start, End: end}
	}
	return project.ID, outline, nil
}

// readOneDefinition takes the whole path issue 1712 decided a model takes: it
// reads the outline of pricingFile with fileOutline, then compute_subtotal's
// lines of it at the default branch Orbit indexes with repository.file_get's
// handler, and fails unless the range Orbit answered is the one the committed
// fixture puts the function on (fixtureDefinition), the lines read are that
// function and nothing else, and the answer states the range it was asked. It
// returns the outline.
func readOneDefinition(ctx context.Context, client *gitlabclient.Client, namespace string) (map[string]lineRange, error) {
	want, wantLines, err := fixtureDefinition("compute_subtotal")
	if err != nil {
		return nil, err
	}
	projectID, outline, err := fileOutline(ctx, client, namespace)
	if err != nil {
		return nil, err
	}
	subtotal := outline["compute_subtotal"]
	if subtotal != want {
		return nil, fmt.Errorf("Orbit puts compute_subtotal on lines %d to %d of %s, and the committed fixture on lines %d to %d", subtotal.Start, subtotal.End, pricingFile, want.Start, want.End)
	}
	file, err := files.Get(ctx, client, files.GetInput{
		ProjectID: toolutil.StringOrInt(strconv.FormatInt(projectID, 10)),
		FilePath:  pricingFile,
		Ref:       "main",
		StartLine: subtotal.Start,
		EndLine:   subtotal.End,
	})
	if err != nil {
		return nil, err
	}
	if strings.TrimRight(file.Content, "\n") != strings.Join(wantLines, "\n") || file.StartLine != subtotal.Start || file.EndLine != subtotal.End {
		return nil, fmt.Errorf("lines %d to %d of %s read %q (lines %d to %d), want compute_subtotal's definition", subtotal.Start, subtotal.End, pricingFile, file.Content, file.StartLine, file.EndLine)
	}
	return outline, nil
}

// definitionLines reads one line property of every Definition node a raw
// query answer holds, by the definition's name. A node of another type, or one
// whose property is not a whole number, is left out.
func definitionLines(out orbit.QueryOutput, property string) map[string]int {
	result, _ := out.Result.(map[string]any)
	nodes, _ := result["nodes"].([]any)
	lines := make(map[string]int, len(nodes))
	for _, entry := range nodes {
		node, _ := entry.(map[string]any)
		name, _ := node["name"].(string)
		line, isNumber := node[property].(float64)
		if node["type"] != "Definition" || name == "" || !isNumber || line != float64(int(line)) {
			continue
		}
		lines[name] = int(line)
	}
	return lines
}

// TestOrbitLiveGitLabCom_CatalogSearchAndContext runs the nine reads issues
// 1209, 1586 and 1587 added against GitLab.com: the query templates, the
// response format, the command list, the skills, one of them and one of its
// files, a named query, a search of the fixture namespace and the context of
// the issue the setup provisions. It also reads a fixture file's outline from
// file_definitions and orbit.query, and one definition's lines of it with
// repository.file_get, the path issue 1712 decided a model takes.
// They were built from the answers captured on 2026-10-29, the morning
// GitLab.com stopped serving Orbit to the fixture namespace, so the whole test
// skips with GitLab's answer while that lasts ([requireOrbitServed]), and its
// first run with access says whether GitLab still answers them that way.
func TestOrbitLiveGitLabCom_CatalogSearchAndContext(t *testing.T) {
	client := newLiveClient(t)
	namespace := orbitFixturesNamespace()
	requireOrbitServed(t, client, namespace)

	summarize(t, "QueryTemplates", func(ctx context.Context) (any, error) {
		return orbit.QueryTemplates(ctx, client, orbit.QueryTemplatesInput{})
	})
	summarize(t, "ResponseFormat", func(ctx context.Context) (any, error) {
		out, err := orbit.QueryResponseFormat(ctx, client, orbit.QueryResponseFormatInput{})
		if err != nil {
			return nil, err
		}
		if problem := responseFormatProblem(out); problem != "" {
			return nil, errors.New(problem)
		}
		return out, nil
	})
	summarize(t, "CommandList_names_the_action_of_each_command", func(ctx context.Context) (any, error) {
		out, err := orbit.CommandList(ctx, client, orbit.CommandListInput{})
		if err != nil {
			return nil, err
		}
		if problem := commandActionsProblem(out); problem != "" {
			return nil, errors.New(problem)
		}
		return out, nil
	})
	summarize(t, "SkillList", func(ctx context.Context) (any, error) {
		return orbit.SkillList(ctx, client, orbit.SkillListInput{})
	})
	summarize(t, "SkillGet_the_first_skill_listed", func(ctx context.Context) (any, error) {
		return firstSkill(ctx, client)
	})
	summarize(t, "SkillFile_the_first_file_of_that_skill", func(ctx context.Context) (any, error) {
		skill, err := firstSkill(ctx, client)
		if err != nil {
			return nil, err
		}
		file, err := orbit.SkillFile(ctx, client, orbit.SkillFileInput{Name: skill.Name, Path: skill.Files[0].Path})
		if err != nil {
			return nil, err
		}
		if len(file.Content) != skill.Files[0].Size {
			return nil, fmt.Errorf("%s of %s is %d bytes, and orbit.skill_get lists it with %d", file.Path, file.Name, len(file.Content), skill.Files[0].Size)
		}
		return file, nil
	})
	summarize(t, "NamedQuery_recent_merges", func(ctx context.Context) (any, error) {
		return orbit.NamedQuery(ctx, client, orbit.NamedQueryInput{Name: "recent_merges"})
	})
	summarize(t, "NamedQuery_file_definitions", func(ctx context.Context) (any, error) {
		return readOneDefinition(ctx, client, namespace)
	})
	summarize(t, "Grep_fixture_namespace", func(ctx context.Context) (any, error) {
		out, err := orbit.Grep(ctx, client, orbit.GrepInput{Search: "seed", FullPath: namespace})
		if err != nil {
			return nil, err
		}
		if out.ResultCount == 0 {
			return nil, fmt.Errorf("searching %s for seed found nothing, and the setup provisions an issue and a merge request that say it", namespace)
		}
		return out, nil
	})
	summarize(t, "Context_fixture_issue", func(ctx context.Context) (any, error) {
		token, err := fixtureIssueToken(ctx, client, namespace)
		if err != nil {
			return nil, err
		}
		out, err := orbit.EntityContext(ctx, client, orbit.EntityContextInput{Tokens: []string{token}})
		if err != nil {
			return nil, err
		}
		if len(out.Entities) != 1 || !out.Entities[0].Found {
			return nil, fmt.Errorf("the context of %s is %+v, want the issue the setup provisions", token, out.Entities)
		}
		return out, nil
	})
}

// TestOrbitLiveGitLabCom_FeatureCoverage exercises the GQL surface against
// the live fixture namespace: comparison and string predicates, a list
// membership, multi-node patterns with a relationship type, aggregations
// grouped by a property and by a node with their ORDER BY, sum, max and avg,
// ORDER BY on a property, the virtual diff and content properties, SKIP and
// LIMIT, an id range, the incoming neighbors of one relationship type, the
// properties of every neighbor, and the ontology procedure. A subtest that
// reads what a namespace may or may not hold is informational: it PASSes as
// long as the API accepts the statement and returns a valid envelope, even
// if row_count=0. One that reads what the setup provisions (the fixture
// merge request and what joins it to its project, and the project's incoming
// neighbors) fails on an answer with no row, unless the setup could not make
// the merge request as the token's role ([mergedFixtureRun]), and the SKIP
// and LIMIT page is held to the project it asks for (issue 1588). This is the comprehensive coverage test:
// every documented statement pattern the API supports is exercised at least
// once against real data.
func TestOrbitLiveGitLabCom_FeatureCoverage(t *testing.T) {
	testOrbitLiveFeatureCoverage(t)
}

// testOrbitLiveFeatureCoverage runs the three groups of
// [TestOrbitLiveGitLabCom_FeatureCoverage].
func testOrbitLiveFeatureCoverage(t *testing.T) {
	t.Helper()
	client := newLiveClient(t)
	namespace := orbitFixturesNamespace()
	requireOrbitServed(t, client, namespace)
	testOrbitLiveFeatureCoveragePredicatesAndTraversal(t, client, namespace)
	testOrbitLiveFeatureCoverageAggregation(t, client, namespace)
	testOrbitLiveFeatureCoverageVirtualAndMeta(t, client, namespace)
}

// testOrbitLiveFeatureCoveragePredicatesAndTraversal exercises IN, CONTAINS,
// a comparison, several predicates joined by AND, and a pattern that joins
// MergeRequest to Project through the IN_PROJECT relationship.
func testOrbitLiveFeatureCoveragePredicatesAndTraversal(t *testing.T, client *gitlabclient.Client, namespace string) {
	t.Helper()
	summarize(t, "Predicate_in_list_severity", queryRun(client,
		"MATCH (v:Vulnerability) WHERE v.severity IN ['critical', 'high'] RETURN v.id, v.severity"))

	summarize(t, "Predicate_contains_path", queryRun(client,
		"MATCH (f:File) WHERE f.path CONTAINS 'orders' RETURN f.id, f.path LIMIT 5"))

	summarize(t, "Predicate_greater_than", queryRun(client,
		"MATCH (p:Project) WHERE p.star_count > 0 RETURN p.id, p.full_path, p.star_count LIMIT 10"))

	// Several predicates AND-combine, two of them on one property.
	summarize(t, "Predicates_combined_with_AND", queryRun(client,
		"MATCH (p:Project) WHERE "+underNamespace(namespace)+" AND p.star_count >= 0 AND p.star_count < 1000 RETURN p.id, p.star_count"))

	// The classic "find MRs in a project" pattern: IN_PROJECT joins
	// MergeRequest to Project, and both nodes' properties are returned.
	summarize(t, "Traversal_project_to_merge_requests", mergedFixtureRun(client, namespace,
		"MATCH (mr:MergeRequest)-[:IN_PROJECT]->(p:Project {full_path: '"+projectPath(namespace, kgFixturesProjectPath)+"'}) "+
			"RETURN p.id, p.full_path, mr.id, mr.iid, mr.title, mr.state LIMIT 5"))
}

// testOrbitLiveFeatureCoverageAggregation exercises the aggregate functions
// (count, sum, max, avg) and both groupings: by a property (severity) and by
// a node joined through the IN_PROJECT relationship, each sorted by its
// aliased aggregate.
func testOrbitLiveFeatureCoverageAggregation(t *testing.T, client *gitlabclient.Client, namespace string) {
	t.Helper()
	// Bound to security-fixtures, whose detected vulnerabilities the setup
	// provisions, so that a grouping with no row fails rather than passing on
	// whatever gitlab-community holds.
	summarize(t, "Aggregation_grouped_by_severity", provisionedRun(client,
		"MATCH (v:Vulnerability {state: 'detected'})-[:IN_PROJECT]->(p:Project {full_path: '"+projectPath(namespace, securityFixturesProjectPath)+"'}) "+
			"RETURN v.severity, count(v) AS vuln_count ORDER BY vuln_count DESC"))

	summarize(t, "Aggregation_grouped_by_node_with_relationship", mergedFixtureRun(client, namespace,
		"MATCH (mr:MergeRequest)-[:IN_PROJECT]->(p:Project) WHERE "+underNamespace(namespace)+
			" RETURN p, count(mr) AS mr_count ORDER BY mr_count DESC"))

	starsOf := func(function, alias string) func(context.Context) (any, error) {
		return queryRun(client, "MATCH (p:Project) WHERE "+underNamespace(namespace)+" RETURN "+function+"(p.star_count) AS "+alias)
	}
	summarize(t, "Aggregation_sum_star_count", starsOf("sum", "total_stars"))
	summarize(t, "Aggregation_max_star_count", starsOf("max", "max_stars"))
	summarize(t, "Aggregation_avg_star_count", starsOf("avg", "avg_stars"))
}

// testOrbitLiveFeatureCoverageVirtualAndMeta exercises ORDER BY, the virtual
// diff and content properties, SKIP and LIMIT, an id range, the incoming neighbors of
// one relationship type, the properties of every neighbor, and the ontology
// procedure.
func testOrbitLiveFeatureCoverageVirtualAndMeta(t *testing.T, client *gitlabclient.Client, namespace string) {
	t.Helper()
	summarize(t, "Traversal_order_by_name_desc", queryRun(client,
		"MATCH (p:Project) WHERE "+underNamespace(namespace)+" RETURN p.id, p.full_path, p.name ORDER BY p.name DESC LIMIT 5"))

	summarize(t, "Traversal_merge_request_with_diff_property", mergedFixtureRun(client, namespace,
		"MATCH (mr:MergeRequest {source_branch: '"+fixtureBranch+"'}) RETURN mr.id, mr.iid, mr.title, mr.diff LIMIT 1"))

	summarize(t, "Traversal_file_with_content_property", queryRun(client,
		"MATCH (f:File) WHERE f.path ENDS WITH 'models.py' RETURN f.id, f.path, f.language, f.content LIMIT 1"))

	// A page is SKIP and LIMIT since GitLab.com retired PAGE and AFTER
	// (issue 1527): the second project of the namespace by id, with has_more
	// set exactly when a project follows it (issue 1588).
	summarize(t, "Traversal_skip_limit", func(ctx context.Context) (any, error) {
		ids, err := fixtureProjectIDs(ctx, client, namespace)
		if err != nil {
			return nil, err
		}
		out, err := liveQueryAs(ctx, client, orbit.QueryInput{
			ResponseFormat: "raw",
			Query:          "MATCH (p:Project) WHERE " + underNamespace(namespace) + " RETURN p.id, p.full_path ORDER BY p.id SKIP 1 LIMIT 1",
		})
		if err != nil {
			return nil, err
		}
		if problem := skipLimitProblem(out, ids); problem != "" {
			return nil, errors.New(problem)
		}
		return rowSummary(out), nil
	})

	summarize(t, "Traversal_id_range", func(ctx context.Context) (any, error) {
		ids, err := fixtureProjectIDs(ctx, client, namespace)
		if err != nil {
			return nil, err
		}
		return queryRun(client, "MATCH (p:Project) WHERE p.id >= "+ids[0]+" AND p.id <= "+ids[0]+" RETURN p.id, p.full_path LIMIT 5")(ctx)
	})

	summarize(t, "Neighbors_incoming_of_one_relationship_type", provisionedRun(client,
		"MATCH (p:Project {full_path: '"+projectPath(namespace, kgFixturesProjectPath)+"'})<-[:IN_PROJECT]-(n) RETURN n LIMIT 5"))

	summarize(t, "Neighbors_with_their_properties", queryRun(client,
		"MATCH (p:Project {full_path: '"+projectPath(namespace, kgFixturesProjectPath)+"'})--(n) RETURN properties(n) LIMIT 5"))

	// The ontology procedure GQL carries, answered like orbit.schema with
	// one entity named.
	summarize(t, "Schema_procedure_for_one_entity", func(ctx context.Context) (any, error) {
		out, err := liveQuery(ctx, client, "CALL db.schema('Project')")
		if err != nil {
			return nil, err
		}
		if out.Result == nil {
			return nil, errors.New("CALL db.schema('Project') answered no result")
		}
		return fmt.Sprintf("query_type=%q result=present", out.QueryType), nil
	})
}
