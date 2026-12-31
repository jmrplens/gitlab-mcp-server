// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// register_test.go contains unit tests for registering the dynamic tool surface with the MCP server.
package dynamic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/mcpotel"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncompat"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// dynamicSearchCorpusCase describes one dynamic search corpus fixture row.
type dynamicSearchCorpusCase struct {
	Category             string                     `json:"category"`
	Query                string                     `json:"query"`
	WantTop              string                     `json:"want_top"`
	WantTopN             []string                   `json:"want_top_n"`
	Limit                int                        `json:"limit"`
	Enterprise           bool                       `json:"enterprise"`
	CustomAliases        []dynamicSearchCorpusAlias `json:"custom_aliases"`
	ExpectZero           bool                       `json:"expect_zero"`
	ExpectAmbiguous      bool                       `json:"expect_ambiguous"`
	ExpectDestructiveTop bool                       `json:"expect_destructive_top"`
	ForbidDestructiveTop bool                       `json:"forbid_destructive_top"`
	Notes                string                     `json:"notes"`
}

// dynamicSearchCorpusAlias maps an ad hoc query alias to its canonical action.
type dynamicSearchCorpusAlias struct {
	Alias     string `json:"alias"`
	Canonical string `json:"canonical"`
}

// TestSearch_RanksMatchingActions verifies that Search prioritizes the most
// specific destructive action when query terms match both the domain and action.
func TestSearch_RanksMatchingActions(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: "project delete", Limit: 5})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Search() result = %+v, want non-error", result)
	}
	if output.Count == 0 {
		t.Fatal("Search() returned no matches")
	}
	if output.Results[0].ID != "project.delete" {
		t.Fatalf("top result ID = %q, want project.delete", output.Results[0].ID)
	}
	if !output.Results[0].Destructive {
		t.Fatal("top result Destructive = false, want true")
	}
}

// TestSearch_ExplainIsOptIn verifies that a search carries a scoring
// explanation and a Why column only when the caller asks for one: the default
// answer has neither, and the explained one has a total that equals the
// result's score, matched terms and a fully populated first reason.
func TestSearch_ExplainIsOptIn(t *testing.T) {
	registry := NewRegistry(testRoutes(t))
	defaultResult, defaultOutput, err := registry.Search(t.Context(), nil, SearchInput{Query: "project delete", Limit: 3})
	if err != nil {
		t.Fatalf("Search(default) error = %v", err)
	}
	assertSearchNonError(t, "default", defaultResult, defaultOutput)
	if defaultOutput.Results[0].Explanation != nil {
		t.Fatalf("Search(default) explanation = %+v, want nil", defaultOutput.Results[0].Explanation)
	}
	if strings.Contains(textContent(defaultResult), "| Why |") {
		t.Fatalf("Search(default) markdown includes Why column: %s", textContent(defaultResult))
	}

	explainResult, explainOutput, err := registry.Search(t.Context(), nil, SearchInput{Query: "project delete", Limit: 3, Explain: true})
	if err != nil {
		t.Fatalf("Search(explain) error = %v", err)
	}
	assertSearchNonError(t, "explain", explainResult, explainOutput)
	assertSearchExplanation(t, explainOutput)
	if !strings.Contains(textContent(explainResult), "| Why |") || !strings.Contains(textContent(explainResult), "matched") {
		t.Fatalf("Search(explain) markdown missing Why explanation: %s", textContent(explainResult))
	}
}

func assertSearchNonError(t *testing.T, label string, result *mcp.CallToolResult, output SearchOutput) {
	t.Helper()
	if result == nil || result.IsError {
		t.Fatalf("Search(%s) result = %+v, want non-error", label, result)
	}
	if output.Count == 0 {
		t.Fatalf("Search(%s) returned no matches", label)
	}
}

func assertSearchExplanation(t *testing.T, explainOutput SearchOutput) {
	t.Helper()
	explanation := explainOutput.Results[0].Explanation
	if explanation == nil {
		t.Fatal("Search(explain) explanation is nil")
	}
	if explanation.TotalScore != explainOutput.Results[0].Score {
		t.Fatalf("explanation TotalScore = %d, want result score %d", explanation.TotalScore, explainOutput.Results[0].Score)
	}
	if explanation.MatchedTerms == 0 || explanation.RequiredTerms == 0 || len(explanation.Reasons) == 0 {
		t.Fatalf("Search(explain) explanation = %+v, want matched terms and reasons", explanation)
	}
	if explanation.Reasons[0].Field == "" || explanation.Reasons[0].QueryTerm == "" || explanation.Reasons[0].MatchedValue == "" {
		t.Fatalf("Search(explain) first reason = %+v, want field, query term, and matched value", explanation.Reasons[0])
	}
}

// TestCompactParameterGuidance_PrioritizesRequiredParamsAndShowsTruncation
// verifies that the guidance cell names a required parameter before one that
// is merely confusing, drops what the limit leaves no room for, and says how
// many it dropped.
func TestCompactParameterGuidance_PrioritizesRequiredParamsAndShowsTruncation(t *testing.T) {
	guidance := map[string]toolutil.ParameterGuidance{
		"zeta":       {ValueSource: "generated by the server"},
		"branch":     {SemanticRole: "target branch name"},
		"project_id": {CommonConfusions: []string{"Use the project ID or URL-encoded path."}},
	}

	got := compactParameterGuidance(guidance, 2, "branch")
	if !strings.Contains(got, "`project_id`: Use the project ID or URL-encoded path.") {
		t.Fatalf("compactParameterGuidance() = %q, want common confusion included", got)
	}
	branchIdx := strings.Index(got, "`branch`")
	projectIDIdx := strings.Index(got, "`project_id`")
	if branchIdx == -1 || projectIDIdx == -1 || branchIdx > projectIDIdx {
		t.Fatalf("compactParameterGuidance() = %q, want required params before confused params", got)
	}
	if strings.Contains(got, "`zeta`") {
		t.Fatalf("compactParameterGuidance() = %q, want zeta truncated", got)
	}
	if !strings.Contains(got, "...and 1 more params.") {
		t.Fatalf("compactParameterGuidance() = %q, want truncation indicator", got)
	}
}

// TestCompactParameterGuidanceItem_FormatsAvailableHints verifies the exact
// text one guidance item renders to for each hint it may carry, and the
// fallback sentence for an item carrying none.
func TestCompactParameterGuidanceItem_FormatsAvailableHints(t *testing.T) {
	tests := []struct {
		name string
		item toolutil.ParameterGuidance
		want string
	}{
		{name: "example binding", item: toolutil.ParameterGuidance{ExampleBinding: "from `project_id`"}, want: "`param` example from `project_id`."},
		{name: "value source", item: toolutil.ParameterGuidance{ValueSource: "provided by GitLab"}, want: "`param`: provided by GitLab."},
		{name: "semantic role", item: toolutil.ParameterGuidance{SemanticRole: "target branch"}, want: "`param`: target branch."},
		{name: "common confusion", item: toolutil.ParameterGuidance{CommonConfusions: []string{"Use the URL-encoded path."}}, want: "`param`: Use the URL-encoded path."},
		{name: "fallback", item: toolutil.ParameterGuidance{}, want: "`param` has action-specific guidance."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := compactParameterGuidanceItem("param", tt.item); got != tt.want {
				t.Fatalf("compactParameterGuidanceItem() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestSearch_ReturnsNextStep verifies that a high-confidence search publishes
// a schema-aware next step, that the same sentence is lifted out of the
// Markdown as a hint, and that the card no longer demands extra discovery.
func TestSearch_ReturnsNextStep(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: "project delete", Limit: 1})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Search() result = %+v, want non-error", result)
	}
	if output.Count != 1 || output.Results[0].ID != "project.delete" {
		t.Fatalf("Search() output = %+v, want project.delete", output)
	}
	if !strings.Contains(output.NextStep, "Use its exact parameter schema before executing") {
		t.Fatalf("NextStep = %q, want schema-aware execution guidance", output.NextStep)
	}
	markdown := textContent(result)
	if hints := toolutil.ExtractHints(markdown); !slices.Contains(hints, output.NextStep) {
		t.Fatalf("Search() hints = %q, want the computed next step %q", hints, output.NextStep)
	}
	if strings.Contains(markdown, "extra discovery") {
		t.Fatalf("Search() markdown still forces extra discovery: %s", markdown)
	}
}

// TestSearch_NoMatchSuggestsNearbyTokens verifies that a query matching
// nothing in the real catalog answers zero results with between one and six
// suggestions, and that the Markdown offers them under "Try:".
func TestSearch_NoMatchSuggestsNearbyTokens(t *testing.T) {
	registry := realCatalogRegistry(t)

	result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: "nonsenseonlyzz", Limit: 5})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Search() result = %+v, want non-error", result)
	}
	if output.Count != 0 {
		t.Fatalf("Search() Count = %d, want 0", output.Count)
	}
	if len(output.Suggestions) == 0 || len(output.Suggestions) > 6 {
		t.Fatalf("Suggestions = %v, want 1..6 values", output.Suggestions)
	}
	if !strings.Contains(textContent(result), "Try:") {
		t.Fatalf("Search() markdown = %q, want no-match suggestions", textContent(result))
	}
}

// TestSearch_RequiresQuery verifies that an empty query is answered with a
// tool error rather than a Go error or an empty result set.
func TestSearch_RequiresQuery(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, _, err := registry.Search(t.Context(), nil, SearchInput{})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("Search() result = %+v, want tool error", result)
	}
}

// TestSearch_RanksAliasMatches verifies that a query which names an action
// only through its alias and tag vocabulary ("webhook create") ranks that
// action, project.hook_add, first.
func TestSearch_RanksAliasMatches(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: "webhook create", Limit: 3})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Search() result = %+v, want non-error", result)
	}
	if output.Count == 0 || output.Results[0].ID != "project.hook_add" {
		t.Fatalf("top result = %+v, want project.hook_add", output.Results)
	}
}

// TestSearch_UsesIntentSynonymsAndTags verifies the top result for four
// queries that reach their action only through a synonym or a tag: an
// abbreviation, a lifecycle verb, a secret and a metadata request.
func TestSearch_UsesIntentSynonymsAndTags(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	tests := []struct {
		name  string
		query string
		want  string
	}{
		{name: "merge request abbreviation", query: "mr approve", want: "merge_request.approve"},
		{name: "issue close intent", query: "close issue", want: "issue.update"},
		{name: "ci secret intent", query: "ci secret", want: "ci_variable.create"},
		{name: "project metadata intent", query: "project metadata", want: "project.get"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: tt.query, Limit: 3})
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			if result == nil || result.IsError {
				t.Fatalf("Search() result = %+v, want non-error", result)
			}
			if output.Count == 0 || output.Results[0].ID != tt.want {
				t.Fatalf("top result = %+v, want %s", output.Results, tt.want)
			}
		})
	}
}

// TestSearch_ExactCanonicalIDBeatsBroadText verifies that a query that is a
// canonical ID ranks that action first, ahead of every action whose text
// merely contains its words.
func TestSearch_ExactCanonicalIDBeatsBroadText(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: "project.list", Limit: 3})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Search() result = %+v, want non-error", result)
	}
	if output.Count == 0 || output.Results[0].ID != "project.list" {
		t.Fatalf("top result = %+v, want project.list", output.Results)
	}
}

// TestSearch_CurrentHighConfidenceQueriesRemainStable pins the top result of
// the queries against the real catalog that a scoring change must not move:
// the ones a model sends most, each with the action it has to reach.
//
// The list queries are pinned in the plural and in the singular, and in both
// word orders, because a model writes them every way and the plural is the
// one that used to break: "list issues" answered project.list and "list
// branches" pipeline.list, since nothing matched a plural to the singular the
// catalog spells (issue 1121). Those cases also require the top result to be
// high confidence, a margin over the next result and not only first place,
// so that a ranking decided by the tie-break fails here. "list branch" is the
// one that was: branch.list and pipeline.list scored alike and the action ID
// broke the tie. The release queries are pinned the same way because the
// boost release.list used to have to itself was retired for the plural rule.
//
// More shapes are pinned because the first form of the plural rule broke
// them: a read of the plural of merge request, whose first word is also a
// verb ("show merge requests" answered merge_request.get), a plural that an
// action's own name spells ("list ssh keys" answered the deploy key lists), a
// plural of a word an intent reads ("list service accounts" tied the group
// and project lists), a plural whose singular a compound tag of a write
// spells ("protected branches" answered branch.protect), and a plural
// downloaded, whose singular names the action for one artifact ("download job
// artifacts" answered job.download_single_artifact). The last keeps its first
// place without a confidence requirement: the download verb's own synonyms,
// single and artifact, spell the compound tag single artifact that
// job.download_single_artifact carries, the singular of artifacts reaches its
// name as well, and job.download_artifacts downloads the same archive by ref,
// so the three stay within a few points, as the first two did on the parent
// by exactly the margin. "artifacts" alone is pinned with confidence, since a
// plural with no verb must not lift job.delete_artifacts, which it names as
// well.
func TestSearch_CurrentHighConfidenceQueriesRemainStable(t *testing.T) {
	registry := realCatalogRegistry(t)

	tests := []pinnedQuery{
		{name: "merge request list", query: "merge request list open author project", wantTop: "merge_request.list"},
		{name: "open issues", query: "list open issues", limit: 10, wantTop: "issue.list", wantConfident: true},
		{name: "plural issues", query: "list issues", wantTop: "issue.list", wantConfident: true},
		{name: "plural issues noun first", query: "issues list", wantTop: "issue.list", wantConfident: true},
		{name: "plural issues shown", query: "show issues", wantTop: "issue.list", wantConfident: true},
		{name: "plural branches", query: "list branches", wantTop: "branch.list", wantConfident: true},
		{name: "plural branches noun first", query: "branches list", wantTop: "branch.list", wantConfident: true},
		{name: "plural pipelines", query: "list pipelines", wantTop: "pipeline.list", wantConfident: true},
		{name: "plural pipelines noun first", query: "pipelines list", wantTop: "pipeline.list", wantConfident: true},
		{name: "plural merge requests", query: "list merge requests", wantTop: "merge_request.list", wantConfident: true},
		{name: "plural merge requests noun first", query: "merge requests list", wantTop: "merge_request.list", wantConfident: true},
		{name: "plural merge requests shown", query: "show merge requests", wantTop: "merge_request.list", wantConfident: true},
		{name: "plural merged merge requests shown", query: "show merged merge requests", wantTop: "merge_request.list", wantConfident: true},
		{name: "plural mrs shown", query: "show mrs", wantTop: "merge_request.list", wantConfident: true},
		{name: "plural named by an action", query: "list ssh keys", wantTop: "user.ssh_keys", wantConfident: true},
		{name: "plural of a word an intent reads", query: "list service accounts", wantTop: "user.list_service_accounts", wantConfident: true},
		{name: "plural a compound tag spells in the singular", query: "protected branches", wantTop: "branch.list_protected", wantConfident: true},
		{name: "plural named by an action with no verb", query: "artifacts", wantTop: "job.artifacts", wantConfident: true},
		{name: "plural archive downloaded", query: "download job artifacts", wantTop: "job.artifacts"},
		{name: "singular issue", query: "list issue", wantTop: "issue.list", wantConfident: true},
		{name: "singular issue noun first", query: "issue list", wantTop: "issue.list", wantConfident: true},
		{name: "singular branch", query: "list branch", wantTop: "branch.list", wantConfident: true},
		{name: "singular branch noun first", query: "branch list", wantTop: "branch.list", wantConfident: true},
		{name: "singular pipeline", query: "list pipeline", wantTop: "pipeline.list", wantConfident: true},
		{name: "singular pipeline noun first", query: "pipeline list", wantTop: "pipeline.list", wantConfident: true},
		{name: "plural releases", query: "list releases", wantTop: "release.list", wantConfident: true},
		{name: "singular release noun first", query: "release list", wantTop: "release.list", wantConfident: true},
		{name: "pipeline trigger", query: "pipeline run trigger", wantContains: "pipeline.trigger_create"},
		{name: "ci variable secret", query: "ci variable secret", wantTop: "ci_variable.create"},
		{name: "project access token list", query: "project access tokens", wantTop: "access.token_project_list"},
		{name: "project access token create", query: "project access token create eval-token read_api expires_at 2026-12-31 for project my-org/tools/gitlab-mcp-server", wantTop: "access.token_project_create"},
		{name: "project deploy key list", query: "project deploy keys", wantTop: "access.deploy_key_list_project"},
		{name: "project deploy token create", query: "project deploy token create read_repository", wantTop: "access.deploy_token_create_project"},
		{name: "merge when pipeline succeeds", query: "merge when pipeline succeeds", wantTop: "merge_request.merge"},
		{name: "wait for pipeline", query: "wait for pipeline", wantTop: "pipeline.wait"},
		{name: "project delete", query: "project delete", wantTop: "project.delete"},
		{name: "project discovery", query: "discover project from remote", wantTop: "discover_project.resolve"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limit := tt.limit
			if limit == 0 {
				limit = 5
			}
			result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: tt.query, Limit: limit})
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			if result == nil || result.IsError {
				t.Fatalf("Search() result = %+v, want non-error", result)
			}
			assertPinnedQuery(t, tt, output)
		})
	}
}

// pinnedQuery is one query TestSearch_CurrentHighConfidenceQueriesRemainStable
// pins: the action it has to reach first or among its results, and whether
// that first result has to be high confidence.
type pinnedQuery struct {
	name          string
	query         string
	limit         int
	wantTop       string
	wantContains  string
	wantConfident bool
}

// assertPinnedQuery holds one search's results to what tt pins.
func assertPinnedQuery(t *testing.T, tt pinnedQuery, output SearchOutput) {
	t.Helper()
	if output.Count == 0 {
		t.Fatalf("Search(%q) returned no matches", tt.query)
	}
	if tt.wantTop != "" && output.Results[0].ID != tt.wantTop {
		t.Fatalf("Search(%q) top result = %+v, want %s", tt.query, output.Results, tt.wantTop)
	}
	if tt.wantContains != "" && !slices.ContainsFunc(output.Results, func(result SearchResult) bool { return result.ID == tt.wantContains }) {
		t.Fatalf("Search(%q) results = %+v, want %s", tt.query, output.Results, tt.wantContains)
	}
	if tt.wantConfident && output.Results[0].LowConfidence {
		t.Fatalf("Search(%q) top result %s is low confidence, want it ahead of the next by the high-confidence margin; results = %+v", tt.query, output.Results[0].ID, output.Results)
	}
}

// TestDynamicSearchCorpus validates the versioned dynamic search query corpus
// with table-driven cases loaded from testdata. Each entry describes a query,
// expected top actions, ambiguity/destructive expectations, and optional custom
// aliases; the test builds an in-memory catalog and registry per case.
// Run it directly with:
//
//	go test ./internal/tools/dynamic/ -run TestDynamicSearchCorpus -count=1
func TestDynamicSearchCorpus(t *testing.T) {
	cases := loadDynamicSearchCorpus(t)
	baseCatalog := mustCachedCatalog(t, false)
	baseRegistry := NewRegistryFromCatalog(baseCatalog)
	enterpriseCatalog := mustCachedCatalog(t, true)
	enterpriseRegistry := NewRegistryFromCatalog(enterpriseCatalog)

	for _, tc := range cases {
		t.Run(tc.Category, func(t *testing.T) {
			registry := registryForCorpusCase(baseRegistry, baseCatalog, enterpriseRegistry, enterpriseCatalog, tc)

			_, output, searchErr := registry.Search(t.Context(), nil, SearchInput{Query: tc.Query, Limit: tc.Limit})
			if searchErr != nil {
				t.Fatalf("Search() error = %v", searchErr)
			}
			assertDynamicSearchCorpusCase(t, tc, output)
		})
	}
}

func registryForCorpusCase(baseRegistry *Registry, baseCatalog *actioncatalog.Catalog, enterpriseRegistry *Registry, enterpriseCatalog *actioncatalog.Catalog, tc dynamicSearchCorpusCase) *Registry {
	registry := baseRegistry
	catalog := baseCatalog
	if tc.Enterprise {
		registry = enterpriseRegistry
		catalog = enterpriseCatalog
	}
	if len(tc.CustomAliases) == 0 {
		return registry
	}
	aliases := append([]actionAlias(nil), actionAliases()...)
	for _, customAlias := range tc.CustomAliases {
		aliases = append(aliases, actionAlias{Alias: customAlias.Alias, Canonical: customAlias.Canonical, Source: aliasSourceCompatibility, Searchable: true})
	}
	return newRegistryFromCatalog(catalog, aliases)
}

func assertDynamicSearchCorpusCase(t *testing.T, tc dynamicSearchCorpusCase, output SearchOutput) {
	t.Helper()
	if tc.ExpectZero {
		if len(output.Results) != 0 {
			t.Fatalf("Search(%q) results = %+v, want zero results", tc.Query, output.Results)
		}
		return
	}
	assertDynamicSearchCorpusResults(t, tc, output)
}

func assertDynamicSearchCorpusResults(t *testing.T, tc dynamicSearchCorpusCase, output SearchOutput) {
	t.Helper()
	if len(output.Results) == 0 {
		t.Fatalf("Search(%q) returned no results; notes: %s", tc.Query, tc.Notes)
	}
	if tc.Limit > 0 && len(output.Results) > tc.Limit {
		t.Fatalf("Search(%q) returned %d results, want at most limit=%d", tc.Query, len(output.Results), tc.Limit)
	}
	if tc.WantTop != "" && output.Results[0].ID != tc.WantTop {
		t.Fatalf("Search(%q) top = %s, want %s; results = %+v", tc.Query, output.Results[0].ID, tc.WantTop, output.Results)
	}
	assertDynamicSearchCorpusExpectations(t, tc, output)
}

func assertDynamicSearchCorpusExpectations(t *testing.T, tc dynamicSearchCorpusCase, output SearchOutput) {
	t.Helper()
	for _, want := range tc.WantTopN {
		if !slices.ContainsFunc(output.Results, func(result SearchResult) bool { return result.ID == want }) {
			t.Fatalf("Search(%q) results = %+v, want top-N action %s", tc.Query, output.Results, want)
		}
	}
	if tc.ExpectAmbiguous && !slices.ContainsFunc(output.Results, func(result SearchResult) bool { return len(result.AmbiguousWith) > 0 }) {
		t.Fatalf("Search(%q) results = %+v, want ambiguity annotation", tc.Query, output.Results)
	}
	if tc.ExpectDestructiveTop && !output.Results[0].Destructive {
		t.Fatalf("Search(%q) top = %+v, want destructive top result", tc.Query, output.Results[0])
	}
	if tc.ForbidDestructiveTop && output.Results[0].Destructive {
		t.Fatalf("Search(%q) top = %+v, want non-destructive top result", tc.Query, output.Results[0])
	}
}

// loadDynamicSearchCorpus loads dynamic search corpus fixture data for tests.
func loadDynamicSearchCorpus(t *testing.T) []dynamicSearchCorpusCase {
	t.Helper()
	content, err := os.ReadFile("testdata/dynamic_search_queries.json")
	if err != nil {
		t.Fatalf("ReadFile(dynamic_search_queries.json) error = %v", err)
	}
	var cases []dynamicSearchCorpusCase
	if unmarshalErr := json.Unmarshal(content, &cases); unmarshalErr != nil {
		t.Fatalf("Unmarshal(dynamic_search_queries.json) error = %v", unmarshalErr)
	}
	if len(cases) == 0 {
		t.Fatal("dynamic search corpus is empty")
	}
	return cases
}

// TestSearch_AnnotatesAmbiguousAlias verifies that exact ambiguous aliases are
// surfaced in search results before the model reaches describe or execute.
func TestSearch_AnnotatesAmbiguousAlias(t *testing.T) {
	registry := newRegistry(testRoutes(t), []actionAlias{
		{Alias: "danger.delete", Canonical: "project.delete"},
		{Alias: "danger.delete", Canonical: "package.delete"},
	})

	result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: "danger.delete", Limit: 5})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Search() result = %+v, want non-error", result)
	}
	if output.Count == 0 {
		t.Fatal("Search() returned no matches")
	}
	annotated := 0
	for _, searchResult := range output.Results {
		if slices.Contains(searchResult.AmbiguousWith, "project.delete") && slices.Contains(searchResult.AmbiguousWith, "package.delete") {
			annotated++
		}
	}
	if annotated == 0 {
		t.Fatalf("Search() results = %+v, want ambiguous alias annotations", output.Results)
	}
	text := textContent(result)
	if !strings.Contains(text, "Use one canonical action ID explicitly") || !strings.Contains(text, "`project.delete`") || !strings.Contains(text, "`package.delete`") {
		t.Fatalf("Search() markdown = %q, want ambiguous alias guidance", text)
	}
}

// TestSearch_ConfidenceAnnotations verifies close-score low confidence and a
// clear high-confidence top result. The thresholds are score >= 80 and margin >= 15.
func TestSearch_ConfidenceAnnotations(t *testing.T) {
	registry := realCatalogRegistry(t)

	lowResult, lowOutput, err := registry.Search(t.Context(), nil, SearchInput{Query: "project", Limit: 5, Explain: true})
	if err != nil {
		t.Fatalf("Search(low) error = %v", err)
	}
	if lowResult == nil || lowResult.IsError || lowOutput.Count == 0 {
		t.Fatalf("Search(low) result/output = %+v %+v, want matches", lowResult, lowOutput)
	}
	if !lowOutput.Results[0].LowConfidence {
		t.Fatalf("Search(project) top result = %+v, want low confidence", lowOutput.Results[0])
	}
	if lowOutput.Results[0].Explanation == nil || !lowOutput.Results[0].Explanation.LowConfidence {
		t.Fatalf("Search(project) explanation = %+v, want low confidence", lowOutput.Results[0].Explanation)
	}

	highResult, highOutput, err := registry.Search(t.Context(), nil, SearchInput{Query: "project delete", Limit: 5, Explain: true})
	if err != nil {
		t.Fatalf("Search(high) error = %v", err)
	}
	if highResult == nil || highResult.IsError || highOutput.Count == 0 {
		t.Fatalf("Search(high) result/output = %+v %+v, want matches", highResult, highOutput)
	}
	if highOutput.Results[0].ID != "project.delete" || highOutput.Results[0].LowConfidence {
		t.Fatalf("Search(project delete) top result = %+v, want high-confidence project.delete", highOutput.Results[0])
	}
}

// TestAddStandaloneRoutes_AddsDynamicActions verifies that the standalone
// routes added to an empty route map resolve as the five canonical IDs the
// dynamic surface executes them under: project discovery and the four
// interactive flows.
func TestAddStandaloneRoutes_AddsDynamicActions(t *testing.T) {
	routes, err := AddStandaloneRoutes(nil, nil, StandaloneOptions{})
	if err != nil {
		t.Fatalf("AddStandaloneRoutes() error = %v", err)
	}
	registry := NewRegistry(routes)

	tests := []string{
		"discover_project.resolve",
		"interactive.issue_create",
		"interactive.mr_create",
		"interactive.project_create",
		"interactive.release_create",
	}
	for _, actionID := range tests {
		t.Run(actionID, func(t *testing.T) {
			if _, ok := registry.resolveAction(actionID); !ok {
				t.Fatalf("resolveAction(%q) = false, want true", actionID)
			}
		})
	}
}

// TestAddStandaloneRoutes_HonorsExclusions verifies that standalone route
// registration respects explicit tool exclusions and removes nothing else:
// a guided flow stays routable here, since read-only mode is applied to it
// after it joins the catalog, where the removal is filed as withheld.
func TestAddStandaloneRoutes_HonorsExclusions(t *testing.T) {
	routes, err := AddStandaloneRoutes(nil, nil, StandaloneOptions{
		ExcludeTools: []string{"gitlab_discover_project"},
	})
	if err != nil {
		t.Fatalf("AddStandaloneRoutes() error = %v", err)
	}
	registry := NewRegistry(routes)

	if _, ok := registry.resolveAction("discover_project.resolve"); ok {
		t.Fatal("discover_project.resolve is present, want excluded")
	}
	if _, ok := registry.resolveAction("interactive.issue_create"); !ok {
		t.Fatal("interactive.issue_create is missing, and no exclusion named it")
	}
}

// TestAddStandaloneCatalog_MatchesRouteCompatibilityWrapper verifies that the
// catalog-native standalone builder preserves the old route-map wrapper output.
func TestAddStandaloneCatalog_MatchesRouteCompatibilityWrapper(t *testing.T) {
	routes := testRoutes(t)
	standaloneRoutes, err := AddStandaloneRoutes(routes, nil, StandaloneOptions{})
	if err != nil {
		t.Fatalf("AddStandaloneRoutes() error = %v", err)
	}
	standaloneCatalog, err := AddStandaloneCatalog(actioncatalog.FromActionMaps(routes), nil, StandaloneOptions{})
	if err != nil {
		t.Fatalf("AddStandaloneCatalog() error = %v", err)
	}
	fromRoutes := NewRegistry(standaloneRoutes)
	fromCatalog := NewRegistryFromCatalog(standaloneCatalog)

	for _, actionID := range []string{"project.list", "discover_project.resolve", "interactive.issue_create"} {
		t.Run(actionID, func(t *testing.T) {
			if _, ok := fromRoutes.resolveAction(actionID); !ok {
				t.Fatalf("route wrapper registry missing %s", actionID)
			}
			if _, ok := fromCatalog.resolveAction(actionID); !ok {
				t.Fatalf("catalog registry missing %s", actionID)
			}
		})
	}
}

// TestAddStandaloneCatalog_NilCatalogWithExcludedInteractiveActions verifies
// that a nil catalog is treated as an empty one, and that excluding the four
// interactive tools by name removes their actions while project discovery
// stays.
func TestAddStandaloneCatalog_NilCatalogWithExcludedInteractiveActions(t *testing.T) {
	catalog, err := AddStandaloneCatalog(nil, nil, StandaloneOptions{ExcludeTools: []string{
		"gitlab_interactive_issue_create",
		"gitlab_interactive_mr_create",
		"gitlab_interactive_project_create",
		"gitlab_interactive_release_create",
	}})
	if err != nil {
		t.Fatalf("AddStandaloneCatalog() error = %v", err)
	}
	registry := NewRegistryFromCatalog(catalog)

	if _, ok := registry.resolveAction("discover_project.resolve"); !ok {
		t.Fatal("discover_project.resolve missing")
	}
	for _, excluded := range []string{"interactive.issue_create", "interactive.mr_create", "interactive.project_create", "interactive.release_create"} {
		t.Run(excluded, func(t *testing.T) {
			if _, ok := registry.resolveAction(excluded); ok {
				t.Fatalf("%s present, want excluded", excluded)
			}
		})
	}
}

// TestNewRegistryFromCatalog_UsesCatalogAliasesAndTags verifies that dynamic
// mode can consume registry-native action metadata without rebuilding it from
// legacy route maps.
func TestNewRegistryFromCatalog_UsesCatalogAliasesAndTags(t *testing.T) {
	registry := NewRegistryFromCatalog(customCatalogForDynamicTest(t))
	assertCustomCatalogSearch(t, registry)
	assertCustomCatalogDescribe(t, registry)
	assertCustomCatalogFind(t, registry)
}

func customCatalogForDynamicTest(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	catalog := actioncatalog.NewCatalog()
	group := actioncatalog.NewGroup(actioncatalog.GroupOptions{ToolName: "gitlab_custom"})
	group.SetAction(actioncatalog.Action{Name: "inspect", Aliases: []string{"custom.lookup"}, Tags: []string{"bespoke"}, Route: customCatalogRouteForDynamicTest()})
	// The cross-link target belongs in the catalog: a related action the
	// catalog does not hold is one this session cannot run, and
	// Registry.publishedRelatedActions drops it rather than publishing a dead
	// end. Without it this fixture would assert the route metadata survives by
	// asserting a link that no longer should.
	group.SetAction(actioncatalog.Action{Name: "audit", Route: customCatalogSiblingRouteForDynamicTest()})
	if err := catalog.AddGroup(group); err != nil {
		t.Fatalf("AddGroup() error = %v", err)
	}
	return catalog
}

func customCatalogSiblingRouteForDynamicTest() toolutil.ActionRoute {
	return toolutil.ActionRoute{
		Handler: func(_ context.Context, params map[string]any) (any, error) {
			return map[string]any{"target": params["target"]}, nil
		},
		InputSchema: map[string]any{"type": "object", "required": []any{"target"}, "properties": map[string]any{"target": map[string]any{"type": "string"}}},
	}.WithUsage("Use to audit what custom.inspect reported.")
}

func customCatalogRouteForDynamicTest() toolutil.ActionRoute {
	return toolutil.ActionRoute{
		Handler: func(_ context.Context, params map[string]any) (any, error) {
			return map[string]any{"target": params["target"]}, nil
		},
		InputSchema: map[string]any{"type": "object", "required": []any{"target"}, "properties": map[string]any{"target": map[string]any{"type": "string"}}},
	}.
		WithUsage("Use for custom catalog metadata.").
		WithRelatedActions("custom.audit").
		WithParameterGuidance(map[string]toolutil.ParameterGuidance{"target": {SemanticRole: "custom_target", CommonConfusions: []string{"Do not use source."}}})
}

func assertCustomCatalogSearch(t *testing.T, registry *Registry) {
	t.Helper()
	result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: "bespoke", Limit: 1})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Search() result = %+v, want non-error", result)
	}
	if output.Count != 1 || output.Results[0].ID != "custom.inspect" {
		t.Fatalf("Search() output = %+v, want custom.inspect", output)
	}
}

func assertCustomCatalogDescribe(t *testing.T, registry *Registry) {
	t.Helper()
	result, described, err := registry.Describe(t.Context(), nil, DescribeInput{Action: "custom.lookup"})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Describe() result = %+v, want non-error", result)
	}
	if described.Count != 1 || described.Actions[0].ID != "custom.inspect" {
		t.Fatalf("Describe() output = %+v, want custom.inspect", described)
	}
	description := described.Actions[0]
	if description.Usage != "Use for custom catalog metadata." || len(description.RelatedActions) != 1 || description.RelatedActions[0] != "custom.audit" {
		t.Fatalf("Describe() metadata = %+v, want route-derived usage and related actions", description)
	}
	description.ParamGuidance["target"] = toolutil.ParameterGuidance{SemanticRole: "changed"}
	_, describedAgain, err := registry.Describe(t.Context(), nil, DescribeInput{Action: "custom.lookup"})
	if err != nil {
		t.Fatalf("Describe() second call error = %v", err)
	}
	if got := describedAgain.Actions[0].ParamGuidance["target"].SemanticRole; got != "custom_target" {
		t.Fatalf("second describe ParamGuidance target role = %q, want cloned custom_target", got)
	}
}

func assertCustomCatalogFind(t *testing.T, registry *Registry) {
	t.Helper()
	findResult, found, err := registry.Find(t.Context(), nil, FindInput{Query: "bespoke", Limit: 1})
	if err != nil {
		t.Fatalf("Find() error = %v", err)
	}
	if findResult == nil || findResult.IsError {
		t.Fatalf("Find() result = %+v, want non-error", findResult)
	}
	if found.Count != 1 || found.Results[0].ID != "custom.inspect" {
		t.Fatalf("Find() output = %+v, want custom.inspect", found)
	}
	findText := textContent(findResult)
	if !strings.Contains(findText, "Guidance") || !strings.Contains(findText, "Use for custom catalog metadata") || !strings.Contains(findText, "`target`") {
		t.Fatalf("Find() text = %q, want compact usage and parameter guidance", findText)
	}
	// The structured result carries the same metadata as the card, field by
	// field from the description; a model that reads the JSON never sees the
	// table.
	foundResult := found.Results[0]
	if foundResult.Usage != "Use for custom catalog metadata." || !slices.Equal(foundResult.RelatedActions, []string{"custom.audit"}) {
		t.Errorf("Find() usage = %q, related = %v; want the route's usage and related actions", foundResult.Usage, foundResult.RelatedActions)
	}
	if !slices.Equal(foundResult.RequiredParams, []string{"target"}) || foundResult.ParamGuidance["target"].SemanticRole != "custom_target" {
		t.Errorf("Find() required = %v, guidance = %+v; want the schema's required param and its guidance", foundResult.RequiredParams, foundResult.ParamGuidance)
	}
	if foundResult.Score <= 0 {
		t.Errorf("Find() score = %d, want the match's positive score", foundResult.Score)
	}
}

// TestFind_PublishesConfidenceAndAmbiguityOnTheStructuredResult verifies that
// the low-confidence flag and the ambiguity set a match carries reach the
// structured find result, not only the search result and the card. The
// finder's hints tell a model to execute the top row at once, so a result
// that dropped either flag would have the model act on a guess the registry
// knew was one.
func TestFind_PublishesConfidenceAndAmbiguityOnTheStructuredResult(t *testing.T) {
	registry := newRegistry(testRoutes(t), []actionAlias{
		{Alias: "danger.delete", Canonical: "project.delete"},
		{Alias: "danger.delete", Canonical: "package.delete"},
	})

	_, ambiguous, err := registry.Find(t.Context(), nil, FindInput{Query: "danger.delete", Limit: 5})
	if err != nil || ambiguous.Count == 0 {
		t.Fatalf("Find(danger.delete) = %+v, %v; want matches", ambiguous, err)
	}
	if !slices.ContainsFunc(ambiguous.Results, func(result FindResult) bool {
		return slices.Equal(result.AmbiguousWith, []string{"package.delete", "project.delete"})
	}) {
		t.Errorf("Find(danger.delete) results = %+v, want a result carrying both ambiguous targets", ambiguous.Results)
	}

	_, vague, err := registry.Find(t.Context(), nil, FindInput{Query: "project", Limit: 5})
	if err != nil || vague.Count < 2 {
		t.Fatalf("Find(project) = %+v, %v; want several close matches", vague, err)
	}
	if !vague.Results[0].LowConfidence {
		t.Errorf("Find(project) top result = %+v, want it flagged low confidence", vague.Results[0])
	}
}

// TestNewRegistryFromCatalog_NilCatalog verifies that a registry built from a
// nil catalog is usable: a search answers an empty, non-error result rather
// than dereferencing what it was not given.
func TestNewRegistryFromCatalog_NilCatalog(t *testing.T) {
	registry := NewRegistryFromCatalog(nil)

	result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: "project", Limit: 3})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Search() result = %+v, want non-error empty result", result)
	}
	if output.Count != 0 {
		t.Fatalf("Search() Count = %d, want 0", output.Count)
	}
}

// TestDescribe_CanonicalizesStandaloneAlias verifies that describing a
// standalone tool by its registered name answers the canonical action it
// resolves to, interactive.issue_create, rather than an unknown-action error.
func TestDescribe_CanonicalizesStandaloneAlias(t *testing.T) {
	routes, err := AddStandaloneRoutes(nil, nil, StandaloneOptions{})
	if err != nil {
		t.Fatalf("AddStandaloneRoutes() error = %v", err)
	}
	registry := NewRegistry(routes)

	result, output, err := registry.Describe(t.Context(), nil, DescribeInput{Action: "gitlab_interactive_issue_create"})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Describe() result = %+v, want non-error", result)
	}
	if output.Count != 1 || output.Actions[0].ID != "interactive.issue_create" {
		t.Fatalf("actions = %+v, want canonical interactive.issue_create", output.Actions)
	}
}

// TestDescribe_ReturnsSchemaAndExample verifies what a described destructive
// action carries: the x_destructive and x_confirmation markers pointing at the
// execute tool's own confirm argument, no confirm property or requirement
// inside the params schema, confirm=true in the example, and the tool detail
// URI as its schema URI.
func TestDescribe_ReturnsSchemaAndExample(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Describe(t.Context(), nil, DescribeInput{Action: "project.delete"})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Describe() result = %+v, want non-error", result)
	}
	if output.Count != 1 {
		t.Fatalf("Describe() Count = %d, want 1", output.Count)
	}
	action := output.Actions[0]
	if action.ID != "project.delete" || !action.Destructive {
		t.Fatalf("action = %+v, want project.delete destructive", action)
	}
	if _, ok := action.InputSchema["x_destructive"]; !ok {
		t.Fatalf("InputSchema missing x_destructive: %+v", action.InputSchema)
	}
	if confirmation, ok := action.InputSchema["x_confirmation"].(map[string]any); !ok || confirmation["location"] != "gitlab_execute_action.confirm" {
		t.Fatalf("InputSchema x_confirmation = %+v, want dynamic top-level confirm guidance", action.InputSchema["x_confirmation"])
	}
	if _, hasConfirmParam := schemaProperties(action.InputSchema)["confirm"]; hasConfirmParam {
		t.Fatalf("InputSchema includes params.confirm for dynamic action: %+v", action.InputSchema)
	}
	if required, _ := action.InputSchema["required"].([]any); slices.Contains(required, any("confirm")) {
		t.Fatalf("InputSchema requires params.confirm for dynamic action: %+v", action.InputSchema)
	}
	if action.Example.Arguments["confirm"] != true {
		t.Fatalf("example missing confirm param: %+v", action.Example)
	}
	if action.SchemaURI != "gitlab://tools/project.delete" {
		t.Fatalf("SchemaURI = %q, want tool detail URI", action.SchemaURI)
	}
}

// TestDynamicInputSchema_RemovesConfirmFromRequired verifies dynamic action
// schemas keep destructive confirmation at gitlab_execute_action.confirm only.
func TestDynamicInputSchema_RemovesConfirmFromRequired(t *testing.T) {
	schema := dynamicInputSchema(actionEntry{
		ID:          "project.delete",
		Tool:        "gitlab_project",
		Action:      "delete",
		Destructive: true,
		Route: toolutil.ActionRoute{InputSchema: map[string]any{
			"type":     "object",
			"required": []any{"project_id", "confirm"},
			"properties": map[string]any{
				"project_id": map[string]any{"type": "integer"},
				"confirm":    map[string]any{"type": "boolean"},
			},
		}},
	})
	if _, hasConfirm := schemaProperties(schema)["confirm"]; hasConfirm {
		t.Fatalf("schema properties include confirm: %+v", schema)
	}
	if required, _ := schema["required"].([]any); slices.Contains(required, any("confirm")) {
		t.Fatalf("schema required includes confirm: %+v", schema)
	}
}

// TestDynamicInputSchema_DefaultsWhenRouteSchemaMissing verifies that
// dynamicInputSchema falls back to a permissive object schema (type=object,
// additionalProperties=true, plus explanatory description) when the action route
// carries no captured parameter schema, so execution is never blocked by a missing schema.
func TestDynamicInputSchema_DefaultsWhenRouteSchemaMissing(t *testing.T) {
	schema := dynamicInputSchema(actionEntry{
		ID:     "widget.ping",
		Tool:   "gitlab_widget",
		Action: "ping",
		Route:  toolutil.ActionRoute{},
	})
	if schema["type"] != "object" || schema["additionalProperties"] != true {
		t.Fatalf("schema = %+v, want permissive object fallback", schema)
	}
	// The wording has to be the dynamic one, not the meta-tool sentence
	// toolutil.MetaActionSchema already writes for a schemaless route: on this
	// surface the arguments travel inside gitlab_execute_action's params
	// object, and "send an empty object {}" tells a caller to send the wrong
	// thing. Both sentences share "no captured parameter schema", so only the
	// half that differs says which one was served.
	if description, _ := schema["description"].(string); !strings.Contains(description, "no captured parameter schema") ||
		!strings.Contains(description, "empty params object") {
		t.Fatalf("schema description = %q, want the dynamic fallback guidance", description)
	}

	withSchema := dynamicInputSchema(actionEntry{
		ID:     "widget.poke",
		Tool:   "gitlab_widget",
		Action: "poke",
		Route: toolutil.ActionRoute{InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"widget_id": map[string]any{"type": "integer"}},
		}},
	})
	if description, _ := withSchema["description"].(string); description != "" {
		t.Fatalf("schema description = %q, want none for a route that captured its parameters", description)
	}
}

// TestRemoveDynamicRequiredConfirmParam_HandlesStringRequiredLists verifies that
// removeDynamicRequiredConfirmParam strips the "confirm" entry from a schema's
// required list for both []any and []string representations, deleting the key
// entirely when "confirm" was the only required field and otherwise preserving the rest.
func TestRemoveDynamicRequiredConfirmParam_HandlesStringRequiredLists(t *testing.T) {
	anySchema := map[string]any{"required": []any{"confirm"}}
	removeDynamicRequiredConfirmParam(anySchema)
	if _, ok := anySchema["required"]; ok {
		t.Fatalf("required should be deleted for []any when empty: %+v", anySchema)
	}

	schema := map[string]any{"required": []string{"project_id", "confirm"}}
	removeDynamicRequiredConfirmParam(schema)
	if required, _ := schema["required"].([]string); len(required) != 1 || required[0] != "project_id" {
		t.Fatalf("required = %+v, want project_id", schema["required"])
	}

	schema = map[string]any{"required": []string{"confirm"}}
	removeDynamicRequiredConfirmParam(schema)
	if _, ok := schema["required"]; ok {
		t.Fatalf("required should be deleted when empty: %+v", schema)
	}

	// Only "confirm" leaves the list. The []any case reads each element with a
	// type assertion, and the two halves of that test have to hold together:
	// dropping an element because it is a string, or because it is not one,
	// deletes required parameters the action cannot run without.
	mixed := map[string]any{"required": []any{"project_id", 42, "confirm"}}
	removeDynamicRequiredConfirmParam(mixed)
	if required, _ := mixed["required"].([]any); !slices.Equal(required, []any{any("project_id"), any(42)}) {
		t.Fatalf("required = %+v, want project_id and the non-string entry kept", mixed["required"])
	}
}

// TestDescribe_IncludesOutputSchema verifies that a description carries the
// route's output schema, by finding the property the test route declares in
// it.
func TestDescribe_IncludesOutputSchema(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Describe(t.Context(), nil, DescribeInput{Action: "project.get"})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Describe() result = %+v, want non-error", result)
	}
	description := output.Actions[0]
	properties := schemaProperties(description.OutputSchema)
	if _, ok := properties["project_id"]; !ok {
		t.Fatalf("OutputSchema properties = %v, want project_id", properties)
	}
}

// TestDescribe_MetaCatalogSchemas verifies, against the real catalog, that a
// multi-action describe publishes each action's input and output schema and
// required params in the structured output, renders the input schema as a
// fenced block in the Markdown, and writes neither raw JSON key into the card.
func TestDescribe_MetaCatalogSchemas(t *testing.T) {
	registry := realCatalogRegistry(t)

	result, output, err := registry.Describe(t.Context(), nil, DescribeInput{Actions: []string{
		"project.list",
		"merge_request.list",
		"user.current_user_status",
		"user.list",
	}})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Describe() result = %+v, want non-error", result)
	}
	if output.Count != 4 {
		t.Fatalf("Describe() Count = %d, want 4", output.Count)
	}
	structured, err := json.Marshal(output)
	if err != nil {
		t.Fatalf("json.Marshal(DescribeOutput) error = %v", err)
	}
	if !strings.Contains(string(structured), "output_schema") {
		t.Fatalf("DescribeOutput JSON missing output_schema: %s", structured)
	}
	markdown := textContent(result)
	for _, notWant := range []string{"input_schema", "output_schema"} {
		t.Run(notWant, func(t *testing.T) {
			if strings.Contains(markdown, notWant) {
				t.Fatalf("Describe() markdown contains %q: %s", notWant, markdown)
			}
		})
	}
	if !strings.Contains(markdown, "#### Input schema") || !strings.Contains(markdown, "```json") || !strings.Contains(markdown, "properties") {
		t.Fatalf("Describe() markdown missing compact input schema: %s", markdown)
	}

	projectList := actionDescriptionByID(t, output, "project.list")
	assertSchemaHasProperties(t, projectList.InputSchema, "search", "owned", "per_page")
	if projectList.OutputSchema == nil {
		t.Fatal("project.list OutputSchema is nil")
	}
	if len(projectList.RequiredParams) != 0 {
		t.Fatalf("project.list RequiredParams = %v, want none", projectList.RequiredParams)
	}

	mergeRequestList := actionDescriptionByID(t, output, "merge_request.list")
	assertSchemaHasProperties(t, mergeRequestList.InputSchema, "project_id", "state", "author_username", "scope")
	if mergeRequestList.OutputSchema == nil {
		t.Fatal("merge_request.list OutputSchema is nil")
	}
	if !slices.Contains(mergeRequestList.RequiredParams, "project_id") {
		t.Fatalf("merge_request.list RequiredParams = %v, want project_id", mergeRequestList.RequiredParams)
	}
	if got := mergeRequestList.Example.Arguments["params"].(map[string]any)["project_id"]; got != "group/project" {
		t.Fatalf("merge_request.list example project_id = %v, want group/project", got)
	}

	currentUserStatus := actionDescriptionByID(t, output, "user.current_user_status")
	if len(schemaProperties(currentUserStatus.InputSchema)) != 0 {
		t.Fatalf("user.current_user_status input properties = %v, want none", schemaProperties(currentUserStatus.InputSchema))
	}
	if currentUserStatus.OutputSchema == nil {
		t.Fatal("user.current_user_status OutputSchema is nil")
	}

	userList := actionDescriptionByID(t, output, "user.list")
	assertSchemaHasProperties(t, userList.InputSchema, "search", "username", "per_page")
	if userList.OutputSchema == nil {
		t.Fatal("user.list OutputSchema is nil")
	}
}

// TestDynamicCatalog_DelegatedSpecBackedDomainsPreserveIDsAndSchemas verifies
// that delegated meta-tool domains migrated to ActionSpec remain discoverable
// through Dynamic search and describe with the same catalog-backed schemas.
func TestDynamicCatalog_DelegatedSpecBackedDomainsPreserveIDsAndSchemas(t *testing.T) {
	catalog, registry := gitLabDotComEnterpriseRegistry(t)
	actionIDs := []string{
		"search.code",
		"runner.enable_project",
		"orbit.dsl",
	}

	for _, actionID := range actionIDs {
		t.Run("search/"+actionID, func(t *testing.T) {
			result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: actionID, Limit: 20})
			if err != nil {
				t.Fatalf("Search(%q) error = %v", actionID, err)
			}
			if result == nil || result.IsError {
				t.Fatalf("Search(%q) result = %+v, want non-error", actionID, result)
			}
			assertSearchResultsContain(t, output.Results, actionID)
		})
	}

	result, output, err := registry.Describe(t.Context(), nil, DescribeInput{Actions: actionIDs})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Describe() result = %+v, want non-error", result)
	}
	if output.Count != len(actionIDs) {
		t.Fatalf("Describe() Count = %d, want %d", output.Count, len(actionIDs))
	}

	for _, actionID := range actionIDs {
		t.Run(actionID, func(t *testing.T) {
			description := actionDescriptionByID(t, output, actionID)
			catalogAction, ok := catalog.Action(actioncatalog.ActionID(actionID))
			if !ok {
				t.Fatalf("catalog missing %s", actionID)
			}
			if !catalogAction.SpecBacked {
				t.Fatalf("%s SpecBacked = false, want true", actionID)
			}
			assertSchemaPropertyNamesEqual(t, actionID, description.InputSchema, catalogAction.Route.InputSchema)
			if want := actioncatalog.RequiredParams(catalogAction.Route.InputSchema); !slices.Equal(description.RequiredParams, want) {
				t.Fatalf("%s RequiredParams = %v, want %v", actionID, description.RequiredParams, want)
			}
			assertSchemaPropertyNamesEqual(t, actionID+" output", description.OutputSchema, catalogAction.Route.OutputSchema)
		})
	}

	searchCode := actionDescriptionByID(t, output, "search.code")
	assertSchemaHasProperties(t, searchCode.InputSchema, "query", "search_type")

	runnerEnableProject := actionDescriptionByID(t, output, "runner.enable_project")
	if got := runnerEnableProject.ParamGuidance["runner_id"].SemanticRole; got != "runner_identifier" {
		t.Fatalf("runner.enable_project runner_id semantic role = %q, want runner_identifier", got)
	}
	if got := runnerEnableProject.ParamGuidance["project_id"].SemanticRole; got != "scope_owner_project" {
		t.Fatalf("runner.enable_project project_id semantic role = %q, want scope_owner_project", got)
	}
}

// TestDescribe_IncludesParameterGuidance verifies catalog-level guidance for
// role-sensitive params reaches Dynamic describe and its schema extension.
func TestDescribe_IncludesParameterGuidance(t *testing.T) {
	registry := realCatalogRegistry(t)

	result, output, err := registry.Describe(t.Context(), nil, DescribeInput{Action: "job.token_scope_remove_project"})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Describe() result = %+v, want non-error", result)
	}
	description := actionDescriptionByID(t, output, "job.token_scope_remove_project")
	projectGuidance, ok := description.ParamGuidance["project_id"]
	if !ok {
		t.Fatalf("ParamGuidance = %#v, want project_id", description.ParamGuidance)
	}
	if projectGuidance.SemanticRole != "scope_owner_project" {
		t.Fatalf("project_id semantic role = %q, want scope_owner_project", projectGuidance.SemanticRole)
	}
	extension, ok := description.InputSchema["x_parameter_guidance"].(map[string]any)
	if !ok {
		t.Fatalf("InputSchema missing x_parameter_guidance: %#v", description.InputSchema)
	}
	if _, hasTargetProjectID := extension["target_project_id"]; !hasTargetProjectID {
		t.Fatalf("x_parameter_guidance = %#v, want target_project_id", extension)
	}
}

// TestSearch_WhyThisActionOnlyAppearsForCloseAlternatives verifies that the
// why_this_action note is absent from a clear-cut top result and present on
// at least one row of a search whose top result is low confidence.
func TestSearch_WhyThisActionOnlyAppearsForCloseAlternatives(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	_, straightforward, err := registry.Search(t.Context(), nil, SearchInput{Query: "project delete", Limit: 1})
	if err != nil {
		t.Fatalf("Search(straightforward) error = %v", err)
	}
	if straightforward.Count == 0 || len(straightforward.Results) == 0 {
		t.Fatalf("Search(straightforward) returned no matches: %+v", straightforward)
	}
	if straightforward.Results[0].WhyThisAction != "" {
		t.Fatalf("straightforward WhyThisAction = %q, want empty", straightforward.Results[0].WhyThisAction)
	}

	_, closeAlternatives, err := registry.Search(t.Context(), nil, SearchInput{Query: "project", Limit: 5})
	if err != nil {
		t.Fatalf("Search(closeAlternatives) error = %v", err)
	}
	if !slices.ContainsFunc(closeAlternatives.Results, func(result SearchResult) bool { return result.WhyThisAction != "" }) {
		t.Fatalf("close alternatives = %+v, want at least one why_this_action", closeAlternatives.Results)
	}
}

// TestFind_ReturnsSchemaAndExecuteExample verifies that Find combines search
// ranking with the input schema and execute example needed to call an action.
func TestFind_ReturnsSchemaAndExecuteExample(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Find(t.Context(), nil, FindInput{Query: "project delete", Limit: 3})
	if err != nil {
		t.Fatalf("Find() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Find() result = %+v, want non-error", result)
	}
	if output.Count == 0 || output.Results[0].ID != "project.delete" {
		t.Fatalf("top result = %+v, want project.delete", output.Results)
	}
	found := output.Results[0]
	if !found.Destructive || found.InputSchema == nil {
		t.Fatalf("found result = %+v, want destructive action with schema", found)
	}
	if found.OutputSchema != nil {
		t.Fatalf("found OutputSchema = %v, want nil for route without output schema", found.OutputSchema)
	}
	if found.Example.Tool != "gitlab_execute_action" || found.Example.Arguments["confirm"] != true {
		t.Fatalf("example = %+v, want execute example with confirm", found.Example)
	}
}

// TestDiscovery_ResultsNameTheActionTheSameWayOnEverySurface verifies that a
// search result, a find result and a description carry one identity for an
// action: the canonical ID, the backing meta-tool, the domain, the action
// name and the schema URI. Each converter copies these field by field from
// the entry and a model reads the domain and action back out of them, while
// nothing else in the package reads the copies, so a converter that swapped
// two of them would still rank, describe and execute correctly.
func TestDiscovery_ResultsNameTheActionTheSameWayOnEverySurface(t *testing.T) {
	registry := NewRegistry(testRoutes(t))
	const id = "project.delete"
	type identity struct{ ID, Tool, Domain, Action, SchemaURI string }
	want := identity{ID: id, Tool: "gitlab_project", Domain: "project", Action: "delete", SchemaURI: "gitlab://tools/" + id}

	_, search, err := registry.Search(t.Context(), nil, SearchInput{Query: id, Limit: 1})
	if err != nil || search.Count != 1 {
		t.Fatalf("Search() = %+v, %v; want one match", search, err)
	}
	_, find, err := registry.Find(t.Context(), nil, FindInput{Query: id, Limit: 1})
	if err != nil || find.Count != 1 {
		t.Fatalf("Find() = %+v, %v; want one match", find, err)
	}
	_, describe, err := registry.Describe(t.Context(), nil, DescribeInput{Action: id})
	if err != nil || describe.Count != 1 {
		t.Fatalf("Describe() = %+v, %v; want one action", describe, err)
	}

	searched, found, described := search.Results[0], find.Results[0], describe.Actions[0]
	cases := []struct {
		name string
		got  identity
	}{
		{name: "search", got: identity{searched.ID, searched.Tool, searched.Domain, searched.Action, searched.SchemaURI}},
		{name: "find", got: identity{found.ID, found.Tool, found.Domain, found.Action, found.SchemaURI}},
		{name: "describe", got: identity{described.ID, described.Tool, described.Domain, described.Action, described.SchemaURI}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != want {
				t.Errorf("%s identity = %+v, want %+v", tc.name, tc.got, want)
			}
		})
	}
}

// TestFind_MarkdownGuidesImmediateExecuteAndConfirm verifies the visible finder
// output discourages batching future searches and keeps destructive confirmation
// in the table text for models that ignore structured examples.
func TestFind_MarkdownGuidesImmediateExecuteAndConfirm(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Find(t.Context(), nil, FindInput{Query: "project delete", Limit: 1})
	if err != nil {
		t.Fatalf("Find() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Find() result = %+v, want non-error", result)
	}
	if output.Count == 0 || output.Results[0].ID != "project.delete" {
		t.Fatalf("top result = %+v, want project.delete", output.Results)
	}
	markdown := textContent(result)
	hints := toolutil.ExtractHints(markdown)
	for _, want := range []string{wantExecuteNowHint, dynamicExecuteEnvelopeHint, wantStructuredResultsHint} {
		t.Run(want, func(t *testing.T) {
			if !slices.Contains(hints, want) {
				t.Fatalf("Find() hints = %q, want %q", hints, want)
			}
		})
	}
	// The confirmation a destructive action needs stays in the table text for
	// a model that reads the rows and not the guidance.
	if !strings.Contains(markdown, wantDestructiveConfirmCell) {
		t.Fatalf("Find() markdown = %q, want the confirm guidance in the row", markdown)
	}
}

// TestFind_ExplainIsOptIn verifies that the finder carries a scoring
// explanation and a Why column only when the caller asks for one: the default
// answer has neither, and the explained one has a total equal to the result's
// score and at least one reason.
func TestFind_ExplainIsOptIn(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	defaultResult, defaultOutput, err := registry.Find(t.Context(), nil, FindInput{Query: "project delete", Limit: 3})
	if err != nil {
		t.Fatalf("Find(default) error = %v", err)
	}
	if defaultResult == nil || defaultResult.IsError {
		t.Fatalf("Find(default) result = %+v, want non-error", defaultResult)
	}
	if defaultOutput.Count == 0 {
		t.Fatal("Find(default) returned no matches")
	}
	if defaultOutput.Results[0].Explanation != nil {
		t.Fatalf("Find(default) explanation = %+v, want nil", defaultOutput.Results[0].Explanation)
	}
	if strings.Contains(textContent(defaultResult), "| Why |") {
		t.Fatalf("Find(default) markdown includes Why column: %s", textContent(defaultResult))
	}

	explainResult, explainOutput, err := registry.Find(t.Context(), nil, FindInput{Query: "project delete", Limit: 3, Explain: true})
	if err != nil {
		t.Fatalf("Find(explain) error = %v", err)
	}
	if explainResult == nil || explainResult.IsError {
		t.Fatalf("Find(explain) result = %+v, want non-error", explainResult)
	}
	if explainOutput.Count == 0 {
		t.Fatal("Find(explain) returned no matches")
	}
	explanation := explainOutput.Results[0].Explanation
	if explanation == nil {
		t.Fatal("Find(explain) explanation is nil")
	}
	if explanation.TotalScore != explainOutput.Results[0].Score || len(explanation.Reasons) == 0 {
		t.Fatalf("Find(explain) explanation = %+v, want score and reasons", explanation)
	}
	if !strings.Contains(textContent(explainResult), "| Why |") || !strings.Contains(textContent(explainResult), "matched") {
		t.Fatalf("Find(explain) markdown missing Why explanation: %s", textContent(explainResult))
	}
}

// TestFind_RequiresQuery verifies that an empty query is answered with a tool
// error and an empty structured output rather than a Go error.
func TestFind_RequiresQuery(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Find(t.Context(), nil, FindInput{})
	if err != nil {
		t.Fatalf("Find() error = %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("Find() result = %+v, want tool error", result)
	}
	if output.Count != 0 || len(output.Results) != 0 {
		t.Fatalf("Find() output = %+v, want empty output", output)
	}
}

// TestFind_NoMatchOffersTheNearbyTokens verifies that a find matching nothing
// closes its card with the tokens the registry found near the query.
// FindOutput publishes no suggestions field, so the Markdown hint is the only
// place a caller with nothing else to go on is told what to try; a finder that
// computed the list for the wrong branch would answer that caller with the
// generic broader-terms sentence instead of the token it nearly spelled.
func TestFind_NoMatchOffersTheNearbyTokens(t *testing.T) {
	registry := &Registry{SearchIndex: searchIndex{byToken: map[string][]int{"widget": {0}}}}

	result, output, err := registry.Find(t.Context(), nil, FindInput{Query: "widgat"})
	if err != nil {
		t.Fatalf("Find() error = %v", err)
	}
	if result == nil || result.IsError || output.Count != 0 {
		t.Fatalf("Find() result/output = %+v %+v, want a non-error empty result", result, output)
	}
	hints := toolutil.ExtractHints(textContent(result))
	if !slices.ContainsFunc(hints, func(hint string) bool { return strings.HasPrefix(hint, "Try: `widget`") }) {
		t.Errorf("Find() hints = %q, want the nearby token offered first", hints)
	}
	if slices.Contains(hints, wantBroaderTermsHint) {
		t.Errorf("Find() hints = %q, want the nearby tokens rather than the broader-terms fallback", hints)
	}
}

// TestRegisterCatalogFindExecuteTools_ExposesTwoDynamicTools verifies that the dynamic
// two-tool surface exposes only find and execute through an MCP session.
func TestRegisterCatalogFindExecuteTools_ExposesTwoDynamicTools(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "dynamic-test", Version: "0"}, nil)
	RegisterCatalogFindExecuteTools(server, actioncatalog.FromActionMaps(testRoutes(t)))

	st, ct := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "dynamic-client", Version: "0"}, nil)
	session, err := client.Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })

	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	if len(tools.Tools) != 2 {
		t.Fatalf("tool count = %d, want 2", len(tools.Tools))
	}
	names := []string{tools.Tools[0].Name, tools.Tools[1].Name}
	if !slices.Contains(names, "gitlab_find_action") || !slices.Contains(names, "gitlab_execute_action") {
		t.Fatalf("tools = %v, want find/execute", names)
	}
}

// TestDescribe_UnknownActionReturnsToolError verifies that describing an ID
// the registry does not hold is answered with a tool error and no Go error.
func TestDescribe_UnknownActionReturnsToolError(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, _, err := registry.Describe(t.Context(), nil, DescribeInput{Action: "project.missing"})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("Describe() result = %+v, want tool error", result)
	}
}

// TestDescribe_CanonicalizesAlias verifies that a compatibility alias given
// to describe is answered under the canonical ID it maps to.
func TestDescribe_CanonicalizesAlias(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Describe(t.Context(), nil, DescribeInput{Action: "project_access_token.create"})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Describe() result = %+v, want non-error", result)
	}
	if output.Count != 1 || output.Actions[0].ID != "access.token_project_create" {
		t.Fatalf("Describe() output = %+v, want access.token_project_create", output)
	}
}

// TestUnsearchableAlias_CanonicalizesWithoutRanking verifies compatibility
// aliases can remain valid for describe/execute without influencing search.
func TestUnsearchableAlias_CanonicalizesWithoutRanking(t *testing.T) {
	registry := newRegistry(testRoutes(t), []actionAlias{
		{Alias: "hidden.lookup", Canonical: "project.get", Source: aliasSourceCompatibility, Searchable: false, Notes: "test-only hidden alias"},
	})

	describeResult, describeOutput, err := registry.Describe(t.Context(), nil, DescribeInput{Action: "hidden.lookup"})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	if describeResult == nil || describeResult.IsError || describeOutput.Count != 1 || describeOutput.Actions[0].ID != "project.get" {
		t.Fatalf("Describe() result/output = %+v %+v, want project.get", describeResult, describeOutput)
	}

	executeResult, executeOutput, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "hidden.lookup", Params: map[string]any{"project_id": 123}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if executeResult == nil || executeResult.IsError || executeOutput == nil {
		t.Fatalf("Execute() result/output = %+v %+v, want non-error output", executeResult, executeOutput)
	}

	searchResult, searchOutput, err := registry.Search(t.Context(), nil, SearchInput{Query: "hidden lookup", Limit: 5})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if searchResult == nil || searchResult.IsError {
		t.Fatalf("Search() result = %+v, want non-error", searchResult)
	}
	if slices.ContainsFunc(searchOutput.Results, func(result SearchResult) bool { return result.ID == "project.get" }) {
		t.Fatalf("Search() results = %+v, want hidden alias not to rank project.get", searchOutput.Results)
	}
}

// TestBuildSearchDocument_CapturesTypedFields verifies that the dynamic ranker
// builds typed metadata fields while preserving the flat text compatibility
// fallback used by the current scorer.
func TestBuildSearchDocument_CapturesTypedFields(t *testing.T) {
	schema := map[string]any{
		"required": []any{"project_id"},
		"properties": map[string]any{
			"project_id":      map[string]any{"type": "string", "description": "Project path or numeric identifier"},
			"author_username": map[string]any{"type": "string"},
			"state":           map[string]any{"type": "string", "enum": []any{"opened", "closed"}},
		},
	}

	document := buildSearchDocument(
		"repository.tree",
		"gitlab_repository",
		"repository",
		"tree",
		[]string{"repository_tree", "repo.files"},
		[]string{"read", "tree"},
		schema,
	)

	if document.CanonicalID != "repository.tree" {
		t.Fatalf("CanonicalID = %q, want repository.tree", document.CanonicalID)
	}
	assertSearchDocumentIdentity(t, document)
	assertSearchDocumentText(t, document)
	assertSearchDocumentSchemaFields(t, document)
}

func assertSearchDocumentIdentity(t *testing.T, document searchDocument) {
	t.Helper()
	for _, want := range []string{"repository", "tree"} {
		if !slices.Contains(document.IDWords, want) {
			t.Fatalf("IDWords = %v, want %q", document.IDWords, want)
		}
	}
	if document.Tool != "gitlab_repository" || document.Domain != "repository" || document.Action != "tree" {
		t.Fatalf("document identity fields = %+v", document)
	}
	if document.Backend != "gitlab" || document.Capability != "source_control" || document.Resource != "repository" || document.Operation != "tree" || document.Scope != "project" {
		t.Fatalf("document cross-backend fields = %+v", document)
	}
}

func assertSearchDocumentText(t *testing.T, document searchDocument) {
	t.Helper()
	if !slices.Contains(document.Aliases, "repository_tree") || !slices.Contains(document.Aliases, "repo.files") {
		t.Fatalf("Aliases = %v, want hidden and visible aliases", document.Aliases)
	}
	if !strings.Contains(document.FlatText, "repository_tree") {
		t.Fatalf("FlatText = %q, want explicitly supplied aliases to be searchable", document.FlatText)
	}
	for _, want := range []string{"gitlab", "source_control", "project", "repo.files", "read", "project_id", "author_username", "author username", "opened", "closed", "project path or numeric identifier"} {
		if !strings.Contains(document.FlatText, want) {
			t.Fatalf("FlatText = %q, want %q", document.FlatText, want)
		}
	}
	if !slices.Contains(document.Tags, "read") || !slices.Contains(document.RequiredParams, "project_id") {
		t.Fatalf("document tags/required params = %+v", document)
	}
}

func assertSearchDocumentSchemaFields(t *testing.T, document searchDocument) {
	t.Helper()
	if strings.Join(document.OptionalParams, ",") != "author_username,state" {
		t.Fatalf("OptionalParams = %v, want sorted author_username,state", document.OptionalParams)
	}
	if strings.Join(document.SchemaProperties, ",") != "author_username,project_id,state" {
		t.Fatalf("SchemaProperties = %v, want sorted author_username,project_id,state", document.SchemaProperties)
	}
	if strings.Join(document.SchemaEnums, ",") != "closed,opened" {
		t.Fatalf("SchemaEnums = %v, want closed,opened", document.SchemaEnums)
	}
	if strings.Join(document.SchemaDescTerms, ",") != "project path or numeric identifier" {
		t.Fatalf("SchemaDescTerms = %v, want project path or numeric identifier", document.SchemaDescTerms)
	}
}

// TestInferCapability_GroupsEveryDomainUnderOneCapability verifies the
// capability a search document carries for each family of domains, including
// the ones reached by prefix or by the action name rather than by an exact
// domain match.
//
// Capability is a search field: a domain that falls into the wrong one, or into
// the catch-all when a family exists for it, is ranked against the wrong
// queries. The prefixed and action-name cases are the ones a new domain lands
// in, which is why each is named here rather than left to the exact matches.
func TestInferCapability_GroupsEveryDomainUnderOneCapability(t *testing.T) {
	cases := []struct {
		name   string
		domain string
		action string
		want   string
	}{
		{name: "merge request domain", domain: "merge_request", action: "list", want: "code_review"},
		{name: "merge request review domain", domain: "mr_review", action: "changes_get", want: "code_review"},
		{name: "an mr prefixed domain", domain: "mr_note", action: "list", want: "code_review"},
		{name: "issue domain", domain: "issue", action: "list", want: "work_item"},
		{name: "issue named in the action", domain: "epic", action: "issue_list", want: "work_item"},
		{name: "pipeline domain", domain: "pipeline", action: "list", want: "ci_cd"},
		{name: "job domain", domain: "job", action: "list", want: "ci_cd"},
		{name: "a ci prefixed domain", domain: "ci_variable", action: "list", want: "ci_cd"},
		{name: "repository domain", domain: "repository", action: "tree", want: "source_control"},
		{name: "branch domain", domain: "branch", action: "list", want: "source_control"},
		{name: "tag domain", domain: "tag", action: "list", want: "source_control"},
		{name: "commit domain", domain: "commit", action: "list", want: "source_control"},
		{name: "release domain", domain: "release", action: "list", want: "delivery"},
		{name: "package domain", domain: "package", action: "list", want: "delivery"},
		{name: "project domain", domain: "project", action: "get", want: "collaboration"},
		{name: "group domain", domain: "group", action: "get", want: "collaboration"},
		{name: "user domain", domain: "user", action: "current", want: "collaboration"},
		{name: "a domain with no family is its own capability", domain: "snippet", action: "list", want: "snippet"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := inferCapability(tc.domain, tc.action); got != tc.want {
				t.Errorf("inferCapability(%q, %q) = %q, want %q", tc.domain, tc.action, got, tc.want)
			}
		})
	}
}

// TestActionTaggers_EachTest_TagsOnlyTheActionsItNames holds every test of the
// taggers actionTags walks to the actions it is meant to tag and to the ones
// it is not.
//
// Each row is chosen for one comparison: a positive for every operand, so a
// test turned around stops tagging what it should, and a near miss for every
// conjunction, an action that satisfies one half and not the other, so an `&&`
// that became `||` starts tagging what it should not. A tagger that answers
// false must add nothing, since actionTags moves on to the next one and would
// otherwise carry tags of a family the action is not in. absent names a tag a
// different branch of the same tagger adds, for the rows where two branches
// both answer true and only the tags tell them apart.
func TestActionTaggers_EachTest_TagsOnlyTheActionsItNames(t *testing.T) {
	cases := []struct {
		name               string
		tagger             actionTagger
		id, domain, action string
		tagged             bool
		want               string
		absent             string
	}{
		{name: "id pattern: a hook", tagger: addIDPatternTags, id: "project.hook_add", domain: "project", action: "hook_add", tagged: true, want: "webhook"},
		{name: "id pattern: a deploy key", tagger: addIDPatternTags, id: "project.deploy_key_add", domain: "project", action: "deploy_key_add", tagged: true, want: "deploy key"},
		{name: "id pattern: a deploy token", tagger: addIDPatternTags, id: "project.deploy_token_list", domain: "project", action: "deploy_token_list", tagged: true, want: "deploy token"},
		{name: "id pattern: a project member", tagger: addIDPatternTags, id: "project.member_add", domain: "project", action: "member_add", tagged: true, want: "project member"},
		{name: "id pattern: a group member", tagger: addIDPatternTags, id: "group.member_add", domain: "group", action: "member_add", tagged: true, want: "group member"},
		{name: "id pattern: a member outside a project or group", tagger: addIDPatternTags, id: "user.member_list", domain: "user", action: "member_list"},
		{name: "id pattern: a project action naming no pattern", tagger: addIDPatternTags, id: "project.get", domain: "project", action: "get"},
		{name: "id pattern: a group action naming no pattern", tagger: addIDPatternTags, id: "group.get", domain: "group", action: "get"},
		{name: "id pattern: a service account token", tagger: addIDPatternTags, id: "project.service_account_pat_create", domain: "project", action: "service_account_pat_create", tagged: true, want: "project service account personal access token"},
		{name: "id pattern: a project service account", tagger: addIDPatternTags, id: "project.service_account_list", domain: "project", action: "service_account_list", tagged: true, want: "project service account"},
		{name: "id pattern: a group service account", tagger: addIDPatternTags, id: "group.service_account_list", domain: "group", action: "service_account_list", tagged: true, want: "group service account"},
		{name: "id pattern: a service account outside a project or group", tagger: addIDPatternTags, id: "admin.service_account_list", domain: "admin", action: "service_account_list"},
		{name: "id pattern: project discovery", tagger: addIDPatternTags, id: "discover_project.resolve", domain: "discover_project", action: "resolve", tagged: true, want: "project discovery"},
		{name: "id pattern: a guided flow", tagger: addIDPatternTags, id: "interactive.project_create", domain: "interactive", action: "project_create", tagged: true, want: "guided"},
		{name: "id pattern: a project access token", tagger: addIDPatternTags, id: "project.access_token_project_list", domain: "project", action: "access_token_project_list", tagged: true, want: "access token"},
		{name: "id pattern: a group access token", tagger: addIDPatternTags, id: "group.access_token_group_list", domain: "group", action: "access_token_group_list", tagged: true, want: "access token"},
		{name: "id pattern: a personal access token", tagger: addIDPatternTags, id: "user.token_personal_list", domain: "user", action: "token_personal_list", tagged: true, want: "access token"},

		{name: "core: the current user", tagger: addCoreDomainTags, id: "user.current", domain: "user", action: "current", tagged: true, want: "whoami"},
		{name: "core: another user action", tagger: addCoreDomainTags, id: "user.get", domain: "user", action: "get"},
		{name: "core: current outside the user domain", tagger: addCoreDomainTags, id: "group.current", domain: "group", action: "current"},
		{name: "core: a project action", tagger: addCoreDomainTags, id: "project.star", domain: "project", action: "star", tagged: true, want: "star project"},
		{name: "core: a repository file", tagger: addCoreDomainTags, id: "repository.file_get", domain: "repository", action: "file_get", tagged: true, want: "repository file", absent: "repository tree"},
		{name: "core: a file action outside the repository", tagger: addCoreDomainTags, id: "snippet.file_get", domain: "snippet", action: "file_get"},
		{name: "core: the repository tree", tagger: addCoreDomainTags, id: "repository.tree", domain: "repository", action: "tree", tagged: true, want: "repository tree", absent: "repository file"},
		{name: "core: a tree outside the repository", tagger: addCoreDomainTags, id: "wiki.tree", domain: "wiki", action: "tree"},
		{name: "core: another repository action", tagger: addCoreDomainTags, id: "repository.compare", domain: "repository", action: "compare"},
		{name: "core: search", tagger: addCoreDomainTags, id: "search.code", domain: "search", action: "code", tagged: true},
		{name: "core: the server", tagger: addCoreDomainTags, id: "server.status", domain: "server", action: "status", tagged: true},
		{name: "core: the CI catalog", tagger: addCoreDomainTags, id: "ci_catalog.list", domain: "ci_catalog", action: "list", tagged: true},
		{name: "core: a merge request", tagger: addCoreDomainTags, id: "merge_request.list", domain: "merge_request", action: "list", tagged: true, want: "mr"},
		{name: "core: a merge request review", tagger: addCoreDomainTags, id: "mr_review.changes_get", domain: "mr_review", action: "changes_get", tagged: true},
		{name: "core: a CI variable", tagger: addCoreDomainTags, id: "ci_variable.list", domain: "ci_variable", action: "list", tagged: true, want: "ci variable"},

		{name: "environment and CI: an environment", tagger: addEnvironmentAndCITags, id: "environment.list", domain: "environment", action: "list", tagged: true, want: "env"},
		{name: "environment and CI: a feature flag user list", tagger: addEnvironmentAndCITags, id: "feature_flags.ff_user_list_list", domain: "feature_flags", action: "ff_user_list_list", tagged: true, want: "feature flag user list"},
		{name: "environment and CI: another feature flag action", tagger: addEnvironmentAndCITags, id: "feature_flags.ff_list", domain: "feature_flags", action: "ff_list"},
		{name: "environment and CI: a user list outside feature flags", tagger: addEnvironmentAndCITags, id: "user.ff_user_list_list", domain: "user", action: "ff_user_list_list"},
		{name: "environment and CI: a job", tagger: addEnvironmentAndCITags, id: "job.list", domain: "job", action: "list", tagged: true, want: "ci job"},
		{name: "environment and CI: a pipeline", tagger: addEnvironmentAndCITags, id: "pipeline.list", domain: "pipeline", action: "list", tagged: true, want: "ci pipeline"},
		{name: "environment and CI: another domain", tagger: addEnvironmentAndCITags, id: "user.get", domain: "user", action: "get"},

		{name: "admin and release: an admin action", tagger: addAdminReleaseTags, id: "admin.settings_get", domain: "admin", action: "settings_get", tagged: true},
		{name: "admin and release: a tag lookup", tagger: addAdminReleaseTags, id: "tag.get", domain: "tag", action: "get", tagged: true, want: "verify tag"},
		{name: "admin and release: another tag action", tagger: addAdminReleaseTags, id: "tag.list", domain: "tag", action: "list", tagged: true, absent: "verify tag"},
		{name: "admin and release: a release", tagger: addAdminReleaseTags, id: "release.list", domain: "release", action: "list", tagged: true},
		{name: "admin and release: a repository compare", tagger: addAdminReleaseTags, id: "repository.compare", domain: "repository", action: "compare", tagged: true, want: "compare refs"},
		{name: "admin and release: another repository action", tagger: addAdminReleaseTags, id: "repository.tree", domain: "repository", action: "tree"},
		{name: "admin and release: a compare outside the repository", tagger: addAdminReleaseTags, id: "branch.compare", domain: "branch", action: "compare"},
		{name: "admin and release: another domain", tagger: addAdminReleaseTags, id: "user.get", domain: "user", action: "get"},

		{name: "protection: a group protected branch", tagger: addProtectionTags, id: "group.protected_branch_list", domain: "group", action: "protected_branch_list", tagged: true, want: "group protected branch"},
		{name: "protection: a protected branch outside a group", tagger: addProtectionTags, id: "project.protected_branch_list", domain: "project", action: "protected_branch_list"},
		{name: "protection: a group protected environment", tagger: addProtectionTags, id: "group.protected_environment_list", domain: "group", action: "protected_environment_list", tagged: true, want: "group protected environment"},
		{name: "protection: a group action naming no protection", tagger: addProtectionTags, id: "group.get", domain: "group", action: "get"},
		{name: "protection: a protected environment outside a group", tagger: addProtectionTags, id: "project.protected_environment_list", domain: "project", action: "protected_environment_list", tagged: true, want: aliasProtectedEnvironment, absent: "group protected environment"},
		{name: "protection: protect a branch", tagger: addProtectionTags, id: "branch.protect", domain: "branch", action: "protect", tagged: true, want: "protected branch"},
		{name: "protection: read a protected branch", tagger: addProtectionTags, id: "branch.get_protected", domain: "branch", action: "get_protected", tagged: true, want: "protected branch"},
		{name: "protection: update a protected branch", tagger: addProtectionTags, id: "branch.update_protected", domain: "branch", action: "update_protected", tagged: true, want: "protected branch"},
		{name: "protection: unprotect a branch", tagger: addProtectionTags, id: "branch.unprotect", domain: "branch", action: "unprotect", tagged: true, want: "protected branch"},
		{name: "protection: another branch action", tagger: addProtectionTags, id: "branch.list", domain: "branch", action: "list"},
		{name: "protection: protect outside the branch domain", tagger: addProtectionTags, id: "tag.protect", domain: "tag", action: "protect"},
		{name: "protection: a member role", tagger: addProtectionTags, id: "member_role.create", domain: "member_role", action: "create", tagged: true, want: "member role"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var tags []string
			if got := tc.tagger(tagAppender(&tags), tc.id, tc.domain, tc.action); got != tc.tagged {
				t.Errorf("tagger(%q, %q, %q) = %v, want %v (tags %v)", tc.id, tc.domain, tc.action, got, tc.tagged, tags)
			}
			if !tc.tagged && len(tags) != 0 {
				t.Errorf("tagger(%q) answered false and still added %v", tc.id, tags)
			}
			if tc.want != "" && !slices.Contains(tags, tc.want) {
				t.Errorf("tagger(%q) tags = %v, want %q among them", tc.id, tags, tc.want)
			}
			if tc.absent != "" && slices.Contains(tags, tc.absent) {
				t.Errorf("tagger(%q) tags = %v, want no %q", tc.id, tags, tc.absent)
			}
		})
	}
}

// TestInferActionScope_PrefersTheSchemaThenTheDomain verifies that an action's
// scope is read from the params it takes when it takes one that says so, and
// from its domain otherwise.
//
// The schema is the stronger evidence: a group action that takes a project_id
// really is project-scoped. The domain fallback carries the two spellings of
// the user domain, since both reach the catalog.
func TestInferActionScope_PrefersTheSchemaThenTheDomain(t *testing.T) {
	cases := []struct {
		name   string
		domain string
		schema map[string]any
		want   string
	}{
		{name: "a project_id param", domain: "group", schema: schemaWithProperties("project_id"), want: "project"},
		{name: "a group_id param", domain: "project", schema: schemaWithProperties("group_id"), want: "group"},
		{name: "admin domain", domain: "admin", want: "instance"},
		{name: "server domain", domain: "server", want: "instance"},
		{name: "user domain", domain: "user", want: "user"},
		{name: "users domain", domain: "Users ", want: "user"},
		{name: "any other domain", domain: "snippet", want: "gitlab"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := inferActionScope(tc.domain, tc.schema); got != tc.want {
				t.Errorf("inferActionScope(%q) = %q, want %q", tc.domain, got, tc.want)
			}
		})
	}
}

// TestDescribe_CanonicalizesObservedModelAliases verifies aliases observed in
// model output so dynamic execution remains tolerant of alternate naming.
func TestDescribe_CanonicalizesObservedModelAliases(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	tests := map[string]string{
		"issue.notes":                               "issue.note_list",
		"issue.notes.list":                          "issue.note_list",
		"pipeline.jobs":                             "job.list",
		"project.schedule_storage_move":             "storage_move.schedule_project",
		"merge_request.changes":                     "mr_review.changes_get",
		"merge_request.accept":                      "merge_request.merge",
		"project.hooks.list":                        "project.hook_list",
		"merge_request.emoji_award_create":          "merge_request.emoji_mr_create",
		"merge_request.emoji_award_delete":          "merge_request.emoji_mr_delete",
		"project.status_check_list":                 "external_status_check.list_project",
		"project.status_checks.list":                "external_status_check.list_project",
		"ci_job_token_scope.inbound_allowlist.list": "job.token_scope_list_inbound",
		"package.files":                             "package.file_list",
		"group.audit_events":                        "audit_event.list_group",
		"project.releases.list":                     "release.list",
		"deploy_token.create":                       "access.deploy_token_create_project",
		"deploy_key.create":                         "access.deploy_key_add",
		"deploy_key.delete":                         "access.deploy_key_delete",
		"deploy_key.get":                            "access.deploy_key_get",
		"deploy_key.update":                         "access.deploy_key_update",
		"branch.protected_list":                     "branch.get_protected",
		"branch.update_protection":                  "branch.update_protected",
		"issue.close":                               "issue.update",
		"issue.reopen":                              "issue.update",
		"merge_request.set_time_estimate":           "merge_request.time_estimate_set",
		"merge_request.time_estimate":               "merge_request.time_estimate_set",
		"merge_request.time_spent_add":              "merge_request.spent_time_add",
		"mr_review.draft_notes_publish":             "mr_review.draft_note_publish_all",
		"mr_review.publish":                         "mr_review.draft_note_publish_all",
		"package.list_generic":                      "package.list",
		"variable.create":                           "ci_variable.create",
		"group.variable.create":                     "ci_variable.group_create",
		"project_member.update":                     "project.member_edit",
		"project.member_remove":                     "project.member_delete",
		"project_member.remove":                     "project.member_delete",
		"webhook.add":                               "project.hook_add",
		"release.create_link":                       "release.link_create",
		"package.list_project":                      "package.list",
	}
	for alias, want := range tests {
		t.Run(alias, func(t *testing.T) {
			result, output, err := registry.Describe(t.Context(), nil, DescribeInput{Action: alias})
			if err != nil {
				t.Fatalf("Describe() error = %v", err)
			}
			if result == nil || result.IsError {
				t.Fatalf("Describe() result = %+v, want non-error", result)
			}
			if output.Count != 1 || output.Actions[0].ID != want {
				t.Fatalf("Describe() output = %+v, want %s", output, want)
			}
		})
	}
}

// TestDescribe_CanonicalizesProviderSpecificAliases pins, against the real
// catalog, the canonical action each provider-observed alias spelling
// describes: the spellings models have been seen to send, from tool-prefixed
// names to dotted note and link forms.
func TestDescribe_CanonicalizesProviderSpecificAliases(t *testing.T) {
	registry := realCatalogRegistry(t)

	tests := map[string]string{
		"feature_flag_user_list.create":              "feature_flags.ff_user_list_create",
		"feature_flag_user_list.delete":              "feature_flags.ff_user_list_delete",
		"feature_flags.feature_flag_user_list":       "feature_flags.ff_user_list_list",
		"feature_flags.feature_flag_user_list_list":  "feature_flags.ff_user_list_list",
		"feature_flags.feature_flag_user_lists_list": "feature_flags.ff_user_list_list",
		"gitlab_issue.create":                        "issue.create",
		"gitlab_server.health_check":                 "server.health_check",
		"job.artifact_download":                      "job.download_single_artifact",
		"issue.link":                                 "issue.link_create",
		"issue.note.create":                          "issue.note_create",
		"issue.note.delete":                          "issue.note_delete",
		"issue.note.get":                             "issue.note_get",
		"issue.note.list":                            "issue.note_list",
		"issue.note.update":                          "issue.note_update",
		"issue_note.get":                             "issue.note_get",
		"issue_note.list":                            "issue.note_list",
		"repository_tree":                            "repository.tree",
		"repository_tree.list":                       "repository.tree",
		"repository_file.get":                        "repository.file_get",
		"repository_file.read":                       "repository.file_get",
		"repository_files.get_raw_file":              "repository.file_raw",
		"pipeline.schedule_variable_create":          "pipeline.schedule_create_variable",
		"pipeline.schedule_variable_delete":          "pipeline.schedule_delete_variable",
		"pipeline.schedule_variable_update":          "pipeline.schedule_edit_variable",
		"project.badge_update":                       "project.badge_edit",
		"merge_request.time_spent_reset":             "merge_request.spent_time_reset",
		"merge_request.emoji_mr_award_create":        "merge_request.emoji_mr_create",
		"merge_request.emoji_mr_award_delete":        "merge_request.emoji_mr_delete",
		"generic_package.list":                       "package.list",
		"job.token_scope_remove_inbound":             "job.token_scope_remove_project",
		"issue_note.create":                          "issue.note_create",
		"issue_note.delete":                          "issue.note_delete",
		"issue_note.update":                          "issue.note_update",
		"mr_review.draft_notes_publish_all":          "mr_review.draft_note_publish_all",
		"package.list_project_packages":              "package.list",
		"release.asset_link.delete":                  "release.link_delete",
		"release.asset_link.get":                     "release.link_get",
		"release.asset_link.list":                    "release.link_list",
		"release.asset_link.update":                  "release.link_update",
		"release_link.link_list":                     "release.link_list",
		"repository.tag.delete":                      "tag.delete",
		"wiki.show":                                  "wiki.get",
		"gitlab_interactive_issue.create":            "interactive.issue_create",
	}

	for alias, want := range tests {
		t.Run(alias, func(t *testing.T) {
			result, output, err := registry.Describe(t.Context(), nil, DescribeInput{Action: alias})
			if err != nil {
				t.Fatalf("Describe() error = %v", err)
			}
			if result == nil || result.IsError {
				t.Fatalf("Describe() result = %+v, want non-error", result)
			}
			if output.Count != 1 || output.Actions[0].ID != want {
				t.Fatalf("Describe() output = %+v, want %s", output, want)
			}
		})
	}
}

// TestDescribe_IncludesDisambiguationUsage verifies that the usage note a
// description carries for each commonly confused action contains the phrase
// that tells it from its neighbor, and that the compare action's card also
// lists its related actions.
func TestDescribe_IncludesDisambiguationUsage(t *testing.T) {
	registry := realCatalogRegistry(t)

	tests := map[string]string{
		"admin.settings_get":               "GitLab application settings",
		"access.deploy_key_list_project":   "deploy keys, not deploy tokens",
		"access.deploy_token_list_project": "registry/repository deploy credentials",
		// environment.protected_get is Premium (protected environments) and absent
		// from this Free realCatalogRegistry; covered by the tier tests instead.
		"environment.deployment_list":      "Lists deployments",
		"feature_flags.ff_user_list_get":   "user_list_iid",
		"issue.update":                     "state_event",
		"issue.note_get":                   "params.note_id",
		"job.download_single_artifact":     "one artifact file path",
		"merge_request.merge":              "auto_merge=true",
		"mr_review.draft_note_publish_all": "pending draft notes on a merge request in one call",
		"package.list":                     "created_at, name, version, or type",
		"pipeline.wait":                    "existing pipeline_id",
		"runner.remove":                    "numeric runner_id",
		"release.link_create":              "absolute http, https, or ftp URL",
		"release.link_get":                 "release asset link by link_id",
		"repository.compare":               "params.from to the base ref and params.to to the target ref",
		"search.code":                      "file contents",
		"search.projects":                  "project name",
		"package.registry_list_project":    "container registry image repositories",
	}

	for actionID, wantSubstring := range tests {
		t.Run(actionID, func(t *testing.T) {
			result, output, err := registry.Describe(t.Context(), nil, DescribeInput{Action: actionID})
			if err != nil {
				t.Fatalf("Describe() error = %v", err)
			}
			if result == nil || result.IsError {
				t.Fatalf("Describe() result = %+v, want non-error", result)
			}
			description := actionDescriptionByID(t, output, actionID)
			if !strings.Contains(description.Usage, wantSubstring) {
				t.Fatalf("usage = %q, want substring %q", description.Usage, wantSubstring)
			}
			if actionID == "repository.compare" && !strings.Contains(textContent(result), "Related actions") {
				t.Fatalf("Describe() markdown = %q, want related actions", textContent(result))
			}
		})
	}
}

// TestDescribe_IncludesConsolidatedRegisterMetaReplacementActions verifies
// that four actions which replaced standalone meta registrations are
// describable under their own canonical IDs in the real catalog.
func TestDescribe_IncludesConsolidatedRegisterMetaReplacementActions(t *testing.T) {
	registry := realCatalogRegistry(t)

	actionIDs := []string{
		"feature_flags.feature_flag_list",
		"access.request_list_project",
		"package.registry_list_project",
		"snippet.project_get",
	}

	for _, actionID := range actionIDs {
		t.Run(actionID, func(t *testing.T) {
			result, output, err := registry.Describe(t.Context(), nil, DescribeInput{Action: actionID})
			if err != nil {
				t.Fatalf("Describe() error = %v", err)
			}
			if result == nil || result.IsError {
				t.Fatalf("Describe() result = %+v, want non-error", result)
			}
			if output.Count != 1 || output.Actions[0].ID != actionID {
				t.Fatalf("Describe() output = %+v, want %s", output, actionID)
			}
		})
	}
}

// TestDescribe_JobSingleArtifactRequiresArtifactPath verifies that the single
// artifact download names artifact_path, job_id and project_id as required
// and that its example call carries an artifact_path placeholder, since the
// path is what tells it from the whole-archive download.
func TestDescribe_JobSingleArtifactRequiresArtifactPath(t *testing.T) {
	registry := realCatalogRegistry(t)

	result, output, err := registry.Describe(t.Context(), nil, DescribeInput{Action: "job.download_single_artifact"})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Describe() result = %+v, want non-error", result)
	}
	description := actionDescriptionByID(t, output, "job.download_single_artifact")
	for _, required := range []string{"artifact_path", "job_id", "project_id"} {
		t.Run(required, func(t *testing.T) {
			if !slices.Contains(description.RequiredParams, required) {
				t.Fatalf("required params = %v, want %s", description.RequiredParams, required)
			}
		})
	}
	if params, ok := description.Example.Arguments["params"].(map[string]any); !ok || params["artifact_path"] == nil {
		t.Fatalf("example arguments = %#v, want artifact_path in params", description.Example.Arguments)
	}
}

// TestExecute_NormalizesCommonParameterAliases verifies that Execute rewrites
// common parameter aliases before dispatching to the canonical handler.
func TestExecute_NormalizesCommonParameterAliases(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Execute(t.Context(), nil, ExecuteInput{
		Action: "project.schedule_storage_move",
		Params: map[string]any{"project_id": 123, "shard": "default"},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Execute() result = %+v, want non-error", result)
	}
	data, ok := output.(map[string]any)
	if !ok {
		t.Fatalf("Execute() output type = %T, want map[string]any", output)
	}
	if data["destination_storage_name"] != "default" {
		t.Fatalf("destination_storage_name = %v, want default", data["destination_storage_name"])
	}
}

// TestExecute_DispatchesReadOnlyAction verifies that Execute forwards read-only
// action parameters to the registered route handler and returns its output.
func TestExecute_DispatchesReadOnlyAction(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "project.list", Params: map[string]any{"owned": true}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Execute() result = %+v, want non-error", result)
	}
	data, ok := output.(map[string]any)
	if !ok {
		t.Fatalf("Execute() output type = %T, want map[string]any", output)
	}
	if data["owned"] != true {
		t.Fatalf("owned = %v, want true", data["owned"])
	}
}

// TestExecute_UsesCatalogFormatter verifies that a dispatch renders its text
// through the formatter the catalog group declares, and still returns the
// route's own output as the structured result.
func TestExecute_UsesCatalogFormatter(t *testing.T) {
	catalog := actioncatalog.NewCatalog()
	group := actioncatalog.NewGroup(actioncatalog.GroupOptions{
		ToolName: "gitlab_custom",
		FormatResult: func(any) *mcp.CallToolResult {
			return toolutil.ToolResultAnnotated("custom formatted result", toolutil.ContentDetail)
		},
	})
	group.SetAction(actioncatalog.Action{
		Name: "get",
		Route: toolutil.Route(func(_ context.Context, _ map[string]any) (any, error) {
			return map[string]any{"ok": true}, nil
		}),
	})
	if err := catalog.AddGroup(group); err != nil {
		t.Fatalf("AddGroup() error = %v", err)
	}
	registry := NewRegistryFromCatalog(catalog)

	result, output, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "custom.get", Params: map[string]any{}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Execute() result = %+v, want non-error", result)
	}
	if text := textContent(result); text != "custom formatted result" {
		t.Fatalf("Execute() text = %q, want custom formatter output", text)
	}
	if data, ok := output.(map[string]any); !ok || data["ok"] != true {
		t.Fatalf("Execute() output = %#v, want route output", output)
	}
}

// TestExecute_CanonicalizesAlias verifies that executing a compatibility
// alias dispatches the canonical action it maps to, read back from the action
// the test route echoes.
func TestExecute_CanonicalizesAlias(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "repository_file.get", Params: map[string]any{"project_id": 123, "file_path": "README.md", "ref": "main"}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Execute() result = %+v, want non-error", result)
	}
	data, ok := output.(map[string]any)
	if !ok {
		t.Fatalf("Execute() output type = %T, want map[string]any", output)
	}
	if data["action"] != "repository.file_get" {
		t.Fatalf("action = %v, want repository.file_get", data["action"])
	}
}

type executeNormalizationCase struct {
	name   string
	input  ExecuteInput
	assert func(t *testing.T, output any)
}

// TestExecute_NormalizesActionScopedParameterAliases verifies dynamic execute
// accepts ambiguous model aliases only for actions where the schema is clear.
func TestExecute_NormalizesActionScopedParameterAliases(t *testing.T) {
	registry := NewRegistry(testRoutes(t))
	runExecuteNormalizationCases(t, registry, coreActionScopedParameterAliasCases())
	runExecuteNormalizationCases(t, registry, resourceActionScopedParameterAliasCases())
}

func coreActionScopedParameterAliasCases() []executeNormalizationCase {
	cases := append([]executeNormalizationCase{}, coreJobAndRepositoryAliasCases()...)
	cases = append(cases, coreProjectMemberAliasCases()...)
	cases = append(cases, coreIssueAliasCases()...)
	cases = append(cases, coreMergeRequestAndPipelineAliasCases()...)
	cases = append(cases, coreBranchAliasCases()...)
	return cases
}

func coreJobAndRepositoryAliasCases() []executeNormalizationCase {
	return []executeNormalizationCase{
		{
			name:  "job status to scope",
			input: ExecuteInput{Action: "job.list", Params: map[string]any{"project_id": 123, "pipeline_id": 456, "status": "failed"}},
			assert: func(t *testing.T, output any) {
				t.Helper()
				data := output.(map[string]any)
				if data["scope"] != "failed" {
					t.Fatalf("output = %#v, want scope failed", output)
				}
			},
		},
		{
			name:  "repository branch to ref",
			input: ExecuteInput{Action: "repository.file_get", Params: map[string]any{"project_id": 123, "file_path": "README.md", "branch": "main"}},
			assert: func(t *testing.T, output any) {
				t.Helper()
				data := output.(map[string]any)
				if data["ref"] != "main" {
					t.Fatalf("output = %#v, want ref main", output)
				}
			},
		},
	}
}

func coreProjectMemberAliasCases() []executeNormalizationCase {
	return []executeNormalizationCase{
		{
			name:  "project member role to numeric access level",
			input: ExecuteInput{Action: "project.member_add", Params: map[string]any{"project_id": 123, "user_id": 5, "access_level": "Reporter"}},
			assert: func(t *testing.T, output any) {
				t.Helper()
				data := output.(map[string]any)
				if data["access_level"] != 20 {
					t.Fatalf("output = %#v, want access_level 20", output)
				}
			},
		},
		{
			name:  "project member numeric string access level",
			input: ExecuteInput{Action: "project.member_edit", Params: map[string]any{"project_id": 123, "user_id": 5, "access_level": "30"}},
			assert: func(t *testing.T, output any) {
				t.Helper()
				data := output.(map[string]any)
				if data["access_level"] != 30 {
					t.Fatalf("output = %#v, want access_level 30", output)
				}
			},
		},
	}
}

func coreIssueAliasCases() []executeNormalizationCase {
	return []executeNormalizationCase{
		{
			name:  "issue link aliases same project target",
			input: ExecuteInput{Action: "issue.link_create", Params: map[string]any{"project_id": 123, "issue_iid": 1, "linked_issue_iid": 2, "type": "relates_to"}},
			assert: func(t *testing.T, output any) {
				t.Helper()
				data := output.(map[string]any)
				if data["target_issue_iid"] != 2 || data["target_project_id"] != 123 || data["link_type"] != "relates_to" {
					t.Fatalf("output = %#v, want target_issue_iid 2, target_project_id 123, and link_type relates_to", output)
				}
			},
		},
		{
			name:  "issue spent time note alias",
			input: ExecuteInput{Action: "issue.spent_time_add", Params: map[string]any{"project_id": 123, "issue_iid": 1, "duration": "30m", "note": "pairing"}},
			assert: func(t *testing.T, output any) {
				t.Helper()
				data := output.(map[string]any)
				if data["summary"] != "pairing" {
					t.Fatalf("output = %#v, want summary pairing", output)
				}
				if _, ok := data["note"]; ok {
					t.Fatalf("output = %#v, want note alias removed", output)
				}
			},
		},
		{
			name:  "issue update closed state event",
			input: ExecuteInput{Action: "issue.update", Params: map[string]any{"project_id": 123, "issue_iid": 1, "state_event": "closed"}},
			assert: func(t *testing.T, output any) {
				t.Helper()
				data := output.(map[string]any)
				if data["state_event"] != "close" {
					t.Fatalf("output = %#v, want state_event close", output)
				}
			},
		},
		{
			name:  "issue close alias injects state event",
			input: ExecuteInput{Action: "issue.close", Params: map[string]any{"project_id": 123, "issue_iid": 1}},
			assert: func(t *testing.T, output any) {
				t.Helper()
				data := output.(map[string]any)
				if data["state_event"] != "close" {
					t.Fatalf("output = %#v, want state_event close", output)
				}
			},
		},
		{
			name:  "issue reopen alias injects state event",
			input: ExecuteInput{Action: "issue.reopen", Params: map[string]any{"project_id": 123, "issue_iid": 1}},
			assert: func(t *testing.T, output any) {
				t.Helper()
				data := output.(map[string]any)
				if data["state_event"] != "reopen" {
					t.Fatalf("output = %#v, want state_event reopen", output)
				}
			},
		},
	}
}

func coreMergeRequestAndPipelineAliasCases() []executeNormalizationCase {
	return []executeNormalizationCase{
		{
			name:  "merge request emoji drops stale duration",
			input: ExecuteInput{Action: "merge_request.emoji_mr_create", Params: map[string]any{"project_id": 123, "merge_request_iid": 3, "name": "eyes", "duration": "15m"}},
			assert: func(t *testing.T, output any) {
				t.Helper()
				data := output.(map[string]any)
				if data["name"] != "eyes" {
					t.Fatalf("output = %#v, want name eyes", output)
				}
				if _, ok := data["duration"]; ok {
					t.Fatalf("output = %#v, want duration removed", output)
				}
			},
		},
		{
			name:  "pipeline schedule name to description",
			input: ExecuteInput{Action: "pipeline.schedule_create", Params: map[string]any{"project_id": 123, "name": "nightly", "ref": "main", "cron": "0 1 * * *"}},
			assert: func(t *testing.T, output any) {
				t.Helper()
				data := output.(map[string]any)
				if data["description"] != "nightly" {
					t.Fatalf("output = %#v, want description nightly", output)
				}
				if _, ok := data["name"]; ok {
					t.Fatalf("output = %#v, want name alias removed", output)
				}
			},
		},
	}
}

func coreBranchAliasCases() []executeNormalizationCase {
	return []executeNormalizationCase{
		{
			name: "branch protect role access levels",
			input: ExecuteInput{Action: "branch.protect", Params: map[string]any{
				"project_id":         123,
				"branch_name":        "main",
				"push_access_level":  "maintainer",
				"merge_access_level": "maintainer",
				"allow_force_push":   false,
			}},
			assert: func(t *testing.T, output any) {
				t.Helper()
				data := output.(map[string]any)
				if data["push_access_level"] != 40 || data["merge_access_level"] != 40 {
					t.Fatalf("output = %#v, want access levels 40", output)
				}
			},
		},
	}
}

func resourceActionScopedParameterAliasCases() []executeNormalizationCase {
	return []executeNormalizationCase{
		{
			name:   "group label update name alias",
			input:  ExecuteInput{Action: "group.group_label_update", Params: map[string]any{"group_id": "my-org", "label_id": 31, "name": "next-label"}},
			assert: assertOutputAll(assertOutputField("new_name", "next-label"), assertOutputMissing("name")),
		},
		{
			name:   "feature flag version alias",
			input:  ExecuteInput{Action: "feature_flags.feature_flag_create", Params: map[string]any{"project_id": 123, "name": "eval", "new_version_flag": "new_version_flag"}},
			assert: assertOutputField("version", "new_version_flag"),
		},
		{
			name:   "feature flag user list drops feature flag name",
			input:  ExecuteInput{Action: "feature_flags.ff_user_list_list", Params: map[string]any{"project_id": 123, "name": "eval_flag", "per_page": 20}},
			assert: assertOutputAll(assertOutputMissing("name"), assertOutputField("per_page", 20)),
		},
		{
			name:   "release link tag alias",
			input:  ExecuteInput{Action: "release.link_create", Params: map[string]any{"project_id": 123, "release_tag_name": "v1.0.0", "name": "asset", "url": "https://example.com/asset"}},
			assert: assertOutputField("tag_name", "v1.0.0"),
		},
		{
			name: "snippet create drops file action",
			input: ExecuteInput{Action: "snippet.project_create", Params: map[string]any{
				"project_id": 123,
				"title":      "snippet",
				"files": []any{map[string]any{
					"action":    "create",
					"file_path": "snippet.md",
					"content":   "body",
				}},
			}},
			assert: assertOutputNestedFileMissing("action"),
		},
		{
			name: "snippet create builds files from single file params",
			input: ExecuteInput{Action: "snippet.project_create", Params: map[string]any{
				"project_id": 123,
				"title":      "snippet",
				"file_name":  "snippet.md",
				"content":    "body",
			}},
			assert: assertOutputAll(assertOutputNestedFileField("file_path", "snippet.md"), assertOutputNestedFileField("content", "body"), assertOutputMissing("file_name"), assertOutputMissing("content")),
		},
		{
			name: "snippet create normalizes nested file name",
			input: ExecuteInput{Action: "snippet.project_create", Params: map[string]any{
				"project_id": 123,
				"title":      "snippet",
				"files": []any{map[string]any{
					"file_name": "snippet.md",
					"content":   "body",
				}},
			}},
			assert: assertOutputAll(assertOutputNestedFileField("file_path", "snippet.md"), assertOutputNestedFileMissing("file_name")),
		},
		{
			name:   "runner paused string to bool",
			input:  ExecuteInput{Action: "runner.update", Params: map[string]any{"runner_id": 99, "paused": "true"}},
			assert: assertOutputField("paused", true),
		},
	}
}

func assertOutputAll(assertions ...func(*testing.T, any)) func(*testing.T, any) {
	return func(t *testing.T, output any) {
		t.Helper()
		for _, assertion := range assertions {
			assertion(t, output)
		}
	}
}

func assertOutputField(key string, want any) func(*testing.T, any) {
	return func(t *testing.T, output any) {
		t.Helper()
		data := output.(map[string]any)
		if data[key] != want {
			t.Fatalf("output = %#v, want %s %v", output, key, want)
		}
	}
}

func assertOutputMissing(key string) func(*testing.T, any) {
	return func(t *testing.T, output any) {
		t.Helper()
		data := output.(map[string]any)
		if _, ok := data[key]; ok {
			t.Fatalf("output = %#v, want %s removed", output, key)
		}
	}
}

func assertOutputNestedFileField(key string, want any) func(*testing.T, any) {
	return func(t *testing.T, output any) {
		t.Helper()
		file := firstOutputFile(output)
		if file[key] != want {
			t.Fatalf("output = %#v, want files[0].%s %v", output, key, want)
		}
	}
}

func assertOutputNestedFileMissing(key string) func(*testing.T, any) {
	return func(t *testing.T, output any) {
		t.Helper()
		file := firstOutputFile(output)
		if _, ok := file[key]; ok {
			t.Fatalf("output = %#v, want files[0].%s removed", output, key)
		}
	}
}

func firstOutputFile(output any) map[string]any {
	data := output.(map[string]any)
	files := data["files"].([]any)
	return files[0].(map[string]any)
}

func runExecuteNormalizationCases(t *testing.T, registry *Registry, tests []executeNormalizationCase) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, output, err := registry.Execute(t.Context(), nil, tt.input)
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if result == nil || result.IsError {
				t.Fatalf("Execute() result = %+v, want non-error", result)
			}
			tt.assert(t, output)
		})
	}
}

// TestNormalizeActionScopedParamsWithExplanation verifies that an
// action-scoped alias is rewritten to the schema's name and removed under its
// own, and that the one explanation returned names the alias, the canonical
// parameter and the action-scoped source.
func TestNormalizeActionScopedParamsWithExplanation(t *testing.T) {
	schema := map[string]any{
		"type":     "object",
		"required": []any{"project_id", "file_path", "ref"},
		"properties": map[string]any{
			"project_id": map[string]any{"type": "integer"},
			"file_path":  map[string]any{"type": "string"},
			"ref":        map[string]any{"type": "string"},
		},
	}
	params := map[string]any{"project_id": 123, "file_path": "README.md", "branch": "main"}

	normalized, explanations := NormalizeActionScopedParamsWithExplanation("repository.file_get", params, schema)
	if normalized["ref"] != "main" {
		t.Fatalf("normalized = %#v, want ref main", normalized)
	}
	if _, ok := normalized["branch"]; ok {
		t.Fatalf("normalized = %#v, want branch removed", normalized)
	}
	if len(explanations) != 1 {
		t.Fatalf("explanations = %+v, want one explanation", explanations)
	}
	if explanations[0].Alias != "branch" || explanations[0].Canonical != "ref" || explanations[0].Source != "dynamic_action_scoped" {
		t.Fatalf("explanations = %+v, want branch -> ref action-scoped explanation", explanations)
	}
}

// TestNormalizeActionScopedParamsWithExplanation_KeepsValidSnippetCreateParams
// verifies snippet create keeps top-level file_name/content when the selected
// schema already accepts them.
func TestNormalizeActionScopedParamsWithExplanation_KeepsValidSnippetCreateParams(t *testing.T) {
	schema := map[string]any{
		"type":     "object",
		"required": []any{"project_id", "title", "file_name", "content"},
		"properties": map[string]any{
			"project_id": map[string]any{"type": "string"},
			"title":      map[string]any{"type": "string"},
			"file_name":  map[string]any{"type": "string"},
			"content":    map[string]any{"type": "string"},
			"files":      map[string]any{"type": "array"},
		},
	}
	params := map[string]any{"project_id": "my-org/tools/gitlab-mcp-server", "title": "snippet", "file_name": "snippet.md", "content": "body"}

	normalized, explanations := NormalizeActionScopedParamsWithExplanation("snippet.project_create", params, schema)
	if normalized["file_name"] != "snippet.md" || normalized["content"] != "body" {
		t.Fatalf("normalized = %#v, want top-level file_name/content preserved", normalized)
	}
	if _, ok := normalized["files"]; ok {
		t.Fatalf("normalized = %#v, want files not synthesized", normalized)
	}
	if len(explanations) != 0 {
		t.Fatalf("explanations = %+v, want no normalization explanation", explanations)
	}
}

// TestActionScopedParamAliases_CoversDocumentedActions verifies the declarative
// metadata includes every action currently normalized by dynamic execute.
func TestActionScopedParamAliases_CoversDocumentedActions(t *testing.T) {
	aliases := actioncompat.ParameterAliases()
	wantActions := []string{
		"job.list",
		"repository.file_get",
		"issue.link_create",
		"issue.spent_time_add",
		"issue.update",
		"merge_request.emoji_mr_create",
		"pipeline.schedule_create",
		"pipeline.schedule_update",
		"branch.protect",
		"feature_flags.feature_flag_create",
		"feature_flags.ff_user_list_list",
		"group.group_label_update",
		"project.member_add",
		"project.member_edit",
		"release.link_create",
		"release.link_create_batch",
		"release.link_delete",
		"release.link_get",
		"release.link_list",
		"release.link_update",
		"runner.update",
		"snippet.project_create",
	}
	for _, actionID := range wantActions {
		t.Run(actionID, func(t *testing.T) {
			if !slices.ContainsFunc(aliases, func(alias actioncompat.ParameterAlias) bool { return alias.ActionID == actionID }) {
				t.Fatalf("ParameterAliases() = %+v, want action %s", aliases, actionID)
			}
		})
	}
}

// TestExecute_ReleaseLinkBatch_DirectAssetPathReachesThePOSTBody executes
// release.link_create_batch on the catalog the dynamic surface serves and
// reads the body GitLab receives. The normalizer used to delete
// direct_asset_path and filepath from every batch entry while the handler
// declares and sends both, so a link created in a batch on this surface had no
// /-/releases/<tag>/downloads/ permalink and the call reported success
// (issue 1326).
func TestExecute_ReleaseLinkBatch_DirectAssetPathReachesThePOSTBody(t *testing.T) {
	var (
		mu     sync.Mutex
		bodies []map[string]any
	)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode the %s %s body: %v", r.Method, r.URL.Path, err)
		}
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		testutil.RespondJSON(w, http.StatusCreated, `{"id":1,"name":"binary","url":"https://example.com/binary"}`)
	}))
	catalog, err := tools.BuildActionCatalog(client, tools.ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	registry := NewRegistryFromCatalog(catalog)

	result, _, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "release.link_create_batch", Params: map[string]any{
		"project_id": "42", "tag_name": "v1.0.0",
		"links": []any{
			map[string]any{"name": "binary", "url": "https://example.com/binary", "direct_asset_path": "/binary"},
			map[string]any{"name": "legacy", "url": "https://example.com/legacy", "filepath": "/legacy"},
		},
	}})
	if err != nil || result == nil || result.IsError {
		t.Fatalf("Execute() = %+v, %v, want the batch created", result, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("GitLab received %d bodies, want one per link: %v", len(bodies), bodies)
	}
	if bodies[0]["direct_asset_path"] != "/binary" {
		t.Errorf("the first link's body is %v, want direct_asset_path /binary", bodies[0])
	}
	if bodies[1]["filepath"] != "/legacy" {
		t.Errorf("the second link's body is %v, want filepath /legacy", bodies[1])
	}
}

// TestDynamicRegister_DoesNotOwnCompatibilityPolicyTables guards the
// catalog-first boundary: Dynamic may adapt compatibility metadata, but the
// source policy tables belong to actioncompat and ActionSpec projection.
func TestDynamicRegister_DoesNotOwnCompatibilityPolicyTables(t *testing.T) {
	source, err := os.ReadFile("register.go")
	if err != nil {
		t.Fatalf("ReadFile(register.go) error = %v", err)
	}
	for _, forbidden := range []string{
		"return annotateCompatibilityAliases([]actionAlias{",
		"func buildSnippetCreateFilesFromSingleFileParams(",
		"func gitlabAccessLevelValue(",
		"func boolStringValue(",
	} {
		t.Run(forbidden, func(t *testing.T) {
			if strings.Contains(string(source), forbidden) {
				t.Fatalf("register.go still owns compatibility policy table/helper %q; move policy to actioncompat", forbidden)
			}
		})
	}
}

// TestExecute_ReportsUnknownAndMissingParamsBeforeDispatch verifies that a
// misspelled parameter is refused before the route runs, with a tool error
// naming the unknown key, the nearest valid one, the required key it left
// unset and the full valid list, and no structured output.
func TestExecute_ReportsUnknownAndMissingParamsBeforeDispatch(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "repository.file_get", Params: map[string]any{"project_id": 123, "file_path": "README.md", "reff": "main"}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("Execute() result = %+v, want tool error", result)
	}
	if output != nil {
		t.Fatalf("Execute() output = %+v, want nil", output)
	}
	text := textContent(result)
	for _, want := range []string{"Unknown params: reff", "Did you mean reff -> ref", "Missing required params: ref", "Valid params: file_path, project_id, ref"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(text, want) {
				t.Fatalf("Execute() error text = %q, want %q", text, want)
			}
		})
	}
}

// TestExecute_InvalidParamsReportOnlyTheSectionsThatApply verifies that the
// invalid-params refusal carries the unknown list, the suggestions and the
// missing list only when each has something to say.
//
// The three sections are independent guards over the same message. A missing
// required param must not be announced under "Unknown params", an unknown one
// that resembles nothing must not be answered "Did you mean ?", and a call that
// supplied every required param must not be told something is missing: each of
// those reads as a different mistake than the one the caller made.
func TestExecute_InvalidParamsReportOnlyTheSectionsThatApply(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	t.Run("a missing param is not announced as an unknown one", func(t *testing.T) {
		result, _, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "project.get", Params: map[string]any{}})
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		if result == nil || !result.IsError {
			t.Fatalf("Execute() result = %+v, want tool error", result)
		}
		text := textContent(result)
		if !strings.Contains(text, "Missing required params: project_id.") {
			t.Fatalf("Execute() error text = %q, want the missing param named", text)
		}
		if strings.Contains(text, "Unknown params") {
			t.Fatalf("Execute() error text = %q, want no unknown-params section", text)
		}
	})

	t.Run("an unknown param that resembles nothing gets no suggestion", func(t *testing.T) {
		result, _, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "project.get", Params: map[string]any{"project_id": 123, "zzzzzzzz": true}})
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		if result == nil || !result.IsError {
			t.Fatalf("Execute() result = %+v, want tool error", result)
		}
		text := textContent(result)
		if !strings.Contains(text, "Unknown params: zzzzzzzz.") {
			t.Fatalf("Execute() error text = %q, want the unknown param named", text)
		}
		if strings.Contains(text, "Did you mean") {
			t.Fatalf("Execute() error text = %q, want no suggestion section", text)
		}
		if strings.Contains(text, "Missing required params") {
			t.Fatalf("Execute() error text = %q, want no missing-params section", text)
		}
	})
}

// TestExecute_UnknownParam_SuggestsOnlyANameThatTakesItsValue verifies that
// the nearest valid name is offered for an unknown parameter only when that
// parameter takes the value the call sent, and means what the unknown name
// meant (issue 1333).
//
// job.download_artifacts names a job by its name, in job, and a call that sent
// job_id with a job's number was told "Did you mean job_id -> job?": the names
// are three edits apart, and following the advice sends a number where GitLab
// expects a name. The type alone does not settle it, since a job's ID is as
// often sent as text ("12345") and job takes text, so a name that carries an
// ID (job_id, label_ids) is offered only a name that carries one too. The
// other direction stays open, because the type already guards it: job with a
// number is offered job_id, and an integer parameter is still offered for a
// number written as text, since the dispatcher coerces that.
func TestExecute_UnknownParam_SuggestsOnlyANameThatTakesItsValue(t *testing.T) {
	routes := map[string]toolutil.ActionMap{
		"gitlab_job": {
			"download_artifacts": {
				Handler: func(context.Context, map[string]any) (any, error) { return map[string]any{}, nil },
				InputSchema: map[string]any{
					"type":     "object",
					"required": []any{"project_id", "ref_name", "job"},
					"properties": map[string]any{
						"project_id": map[string]any{"type": "string"},
						"ref_name":   map[string]any{"type": "string"},
						"job":        map[string]any{"type": "string"},
					},
				},
			},
			"get": {
				Handler: func(context.Context, map[string]any) (any, error) { return map[string]any{}, nil },
				InputSchema: map[string]any{
					"type":     "object",
					"required": []any{"project_id", "job_id"},
					"properties": map[string]any{
						"project_id": map[string]any{"type": "string"},
						"job_id":     map[string]any{"type": "integer"},
					},
				},
			},
		},
		"gitlab_issue": {
			"create": {
				Handler: func(context.Context, map[string]any) (any, error) { return map[string]any{}, nil },
				InputSchema: map[string]any{
					"type":     "object",
					"required": []any{"project_id", "title"},
					"properties": map[string]any{
						"project_id": map[string]any{"type": "string"},
						"title":      map[string]any{"type": "string"},
						"labels":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					},
				},
			},
		},
	}
	registry := NewRegistry(routes)

	tests := []struct {
		name       string
		action     string
		params     map[string]any
		suggestion string
		offered    bool
	}{
		{
			name:       "a job's number is not offered the job name",
			action:     "job.download_artifacts",
			params:     map[string]any{"project_id": "42", "ref_name": "main", "job_id": float64(7)},
			suggestion: "job_id -> job",
		},
		{
			name:       "a job's number written as text is not offered the job name",
			action:     "job.download_artifacts",
			params:     map[string]any{"project_id": "42", "ref_name": "main", "job_id": "12345"},
			suggestion: "job_id -> job",
		},
		{
			name:       "a name sent as an ID is not offered a name parameter either",
			action:     "job.download_artifacts",
			params:     map[string]any{"project_id": "42", "ref_name": "main", "job_id": "build"},
			suggestion: "job_id -> job",
		},
		{
			name:       "label IDs are not offered the label names",
			action:     "issue.create",
			params:     map[string]any{"project_id": "42", "title": "t", "label_ids": []any{float64(3)}},
			suggestion: "label_ids -> labels",
		},
		{
			name:       "a job name parameter carrying a number is offered the job ID",
			action:     "job.get",
			params:     map[string]any{"project_id": "42", "job": float64(7)},
			suggestion: "job -> job_id",
			offered:    true,
		},
		{
			name:       "a number written as text is offered an integer parameter",
			action:     "job.get",
			params:     map[string]any{"project_id": "42", "jobid": "7"},
			suggestion: "jobid -> job_id",
			offered:    true,
		},
		{
			name:       "a name is not offered an integer parameter",
			action:     "job.get",
			params:     map[string]any{"project_id": "42", "jobid": "build"},
			suggestion: "jobid -> job_id",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, _, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: tt.action, Params: tt.params})
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if result == nil || !result.IsError {
				t.Fatalf("Execute() result = %+v, want the invalid-params refusal", result)
			}
			text := textContent(result)
			if got := strings.Contains(text, "Did you mean "+tt.suggestion); got != tt.offered {
				t.Errorf("Execute() error text = %q, offers %q = %t, want %t", text, tt.suggestion, got, tt.offered)
			}
		})
	}
}

// TestExecute_UnknownNounVerbAction_SuggestsTheActionsNamedThatWay verifies
// that an unknown action written <noun>.<verb> is answered with the actions
// whose name is <noun>_<verb> under another domain, ahead of those that share
// only the verb (issue 1333).
//
// label.create was answered with branch.create, pipeline.create, release.create
// and tag.create, every one of them matching the verb and none the noun, while
// project.label_create and group.group_label_create, the two actions it can
// mean, were not offered at all. A caller who guessed the noun as the domain
// has written the action's own words, and the catalog spells them that way.
func TestExecute_UnknownNounVerbAction_SuggestsTheActionsNamedThatWay(t *testing.T) {
	route := toolutil.ActionRoute{Handler: func(context.Context, map[string]any) (any, error) { return map[string]any{}, nil }}
	registry := NewRegistry(map[string]toolutil.ActionMap{
		"gitlab_project":  {"label_create": route, "label_list": route, "create": route},
		"gitlab_group":    {"group_label_create": route, "create": route},
		"gitlab_branch":   {"create": route},
		"gitlab_pipeline": {"create": route},
		"gitlab_release":  {"create": route},
		"gitlab_tag":      {"create": route},
	})

	text := executeText(t, registry, "label.create")
	_, suggestions, found := strings.Cut(text, "Did you mean ")
	if !found {
		t.Fatalf("Execute() error text = %q, want suggestions", text)
	}
	first := strings.Split(suggestions, ", ")
	if len(first) < 2 {
		t.Fatalf("suggestions = %q, want at least two", suggestions)
	}
	got := []string{first[0], first[1]}
	slices.Sort(got)
	want := []string{"`group.group_label_create`", "`project.label_create`"}
	if !slices.Equal(got, want) {
		t.Errorf("first two suggestions = %v, want %v, in %q", got, want, text)
	}
}

// TestExecute_UnknownPluralAction_SuggestsTheActionOfItsSingularFirst verifies
// that an unknown action whose domain is written in the plural is answered
// with the action of the singular domain first, against the real catalog.
//
// The suggestions are scored term by term like a search, so they read the
// plural the way search does: issues.list has to reach the issue domain
// through its singular, or the actions that only mention issues in a
// parameter or a description compete with the one it names (issue 1121).
func TestExecute_UnknownPluralAction_SuggestsTheActionOfItsSingularFirst(t *testing.T) {
	registry := realCatalogRegistry(t)

	for _, tc := range []struct {
		action string
		want   string
	}{
		{action: "issues.list", want: "`issue.list`"},
		{action: "branches.list", want: "`branch.list`"},
		{action: "pipelines.list", want: "`pipeline.list`"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			text := executeText(t, registry, tc.action)
			_, suggestions, found := strings.Cut(text, "Did you mean ")
			if !found {
				t.Fatalf("Execute(%s) error text = %q, want suggestions", tc.action, text)
			}
			if first, _, _ := strings.Cut(suggestions, ", "); first != tc.want {
				t.Errorf("Execute(%s) first suggestion = %s, want %s, in %q", tc.action, first, tc.want, text)
			}
		})
	}
}

// TestExecute_RejectsUnsupportedPipelineScheduleVariableSecurityFields verifies
// dynamic execute does not silently drop user-supplied security intent.
func TestExecute_RejectsUnsupportedPipelineScheduleVariableSecurityFields(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "pipeline.schedule_create_variable", Params: map[string]any{
		"project_id":  123,
		"schedule_id": 109,
		"key":         "SCHEDULE_CRUD_TOKEN",
		"value":       "secret",
		"masked":      true,
		"protected":   true,
	}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("Execute() result = %+v, want tool error", result)
	}
	if output != nil {
		t.Fatalf("Execute() output = %+v, want nil", output)
	}
	text := textContent(result)
	for _, want := range []string{"Unknown params: masked, protected", "Valid params: key, project_id, schedule_id, value, variable_type"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(text, want) {
				t.Fatalf("Execute() error text = %q, want %q", text, want)
			}
		})
	}
}

// TestExecute_RejectsIssueLifecycleAliasStateConflict verifies that
// issue.close sent with state_event=reopen is refused with a tool error that
// names the implied state and points at issue.update, and dispatches nothing.
func TestExecute_RejectsIssueLifecycleAliasStateConflict(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "issue.close", Params: map[string]any{"project_id": 123, "issue_iid": 1, "state_event": "reopen"}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("Execute() result = %+v, want tool error", result)
	}
	if output != nil {
		t.Fatalf("Execute() output = %+v, want nil", output)
	}
	if text := textContent(result); !strings.Contains(text, "implies state_event") || !strings.Contains(text, "issue.update") {
		t.Fatalf("Execute() error text = %q, want conflict guidance", text)
	}
}

// TestExecute_IssueLifecycleAliasAcceptsAnAgreeingOrUnreadableStateEvent
// verifies that the conflict guard refuses a state_event only when this server
// can read it AND it disagrees with the alias.
//
// Either half alone must let the call through: a caller who spells issue.close
// with state_event=closed has asked for the same thing twice, and a value the
// alias table does not know is GitLab's to reject rather than ours to
// reinterpret. Turning the conjunction into a disjunction would refuse both,
// which is why the two cases are asserted to dispatch rather than error.
func TestExecute_IssueLifecycleAliasAcceptsAnAgreeingOrUnreadableStateEvent(t *testing.T) {
	cases := []struct {
		name       string
		stateEvent string
		want       string
	}{
		{name: "an agreeing spelling is normalized and dispatched", stateEvent: "closed", want: "close"},
		{name: "a value this server cannot read is passed through", stateEvent: "archived", want: "archived"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			registry := NewRegistry(testRoutes(t))

			result, output, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "issue.close", Params: map[string]any{"project_id": 123, "issue_iid": 1, "state_event": tc.stateEvent}})
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if result == nil || result.IsError {
				t.Fatalf("Execute() result = %+v, want a dispatched call", result)
			}
			data, ok := output.(map[string]any)
			if !ok {
				t.Fatalf("Execute() output type = %T, want map[string]any", output)
			}
			if data["state_event"] != tc.want {
				t.Fatalf("Execute() state_event = %v, want %q", data["state_event"], tc.want)
			}
		})
	}
}

// TestExecute_IssueLifecycleAliasInjectsStateEventOnlyIntoIssueUpdate verifies
// that the lifecycle alias fills state_event only when the action it resolved
// to really is issue.update.
//
// The alias exists because issue.close is a compatibility spelling of
// issue.update, so the injected parameter is meaningful only for that handler.
// A catalog that registers issue.close as an action of its own must be
// dispatched with the params the caller sent and nothing added.
func TestExecute_IssueLifecycleAliasInjectsStateEventOnlyIntoIssueUpdate(t *testing.T) {
	var captured map[string]any
	registry := NewRegistry(map[string]toolutil.ActionMap{
		"gitlab_issue": {
			"close": {
				Handler: func(_ context.Context, params map[string]any) (any, error) {
					captured = maps.Clone(params)
					return map[string]any{"closed": true}, nil
				},
			},
		},
	})

	result, _, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "issue.close", Params: map[string]any{"project_id": 123, "issue_iid": 1}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Execute() result = %+v, want a dispatched call", result)
	}
	if _, injected := captured["state_event"]; injected {
		t.Fatalf("Execute() dispatched params = %v, want no injected state_event", captured)
	}
}

// TestExecute_LogsTheNormalizationCountOnlyWhenThereIsOne verifies the debug
// record that says how many compatibility normalizations a dispatch applied:
// it is written when there was at least one, carries their number, and is not
// written at all for a call that needed none.
//
// The count is the sum of the common and action-scoped normalizations, and the
// record is the only place either is observable. A call whose params were taken
// verbatim must stay silent, or the line stops meaning anything.
func TestExecute_LogsTheNormalizationCountOnlyWhenThereIsOne(t *testing.T) {
	logs := captureDebugSlog(t)
	registry := NewRegistry(testRoutes(t))

	result, _, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "project.get", Params: map[string]any{"project_id": 123}})
	if err != nil || result == nil || result.IsError {
		t.Fatalf("Execute(project.get) result = %+v, err = %v, want a dispatched call", result, err)
	}
	if counts := normalizationLogCounts(t, logs); len(counts) != 0 {
		t.Fatalf("normalization records for a call that needed none = %v, want none", counts)
	}

	result, _, err = registry.Execute(t.Context(), nil, ExecuteInput{Action: "issue.close", Params: map[string]any{"project_id": 123, "issue_iid": 1}})
	if err != nil || result == nil || result.IsError {
		t.Fatalf("Execute(issue.close) result = %+v, err = %v, want a dispatched call", result, err)
	}
	counts := normalizationLogCounts(t, logs)
	if len(counts) != 1 {
		t.Fatalf("normalization records for the lifecycle alias = %v, want exactly one", counts)
	}
	if counts[0] != 1 {
		t.Fatalf("normalizations = %d, want 1 (the state_event the alias filled in)", counts[0])
	}
}

// captureDebugSlog redirects the default logger to a buffer at debug level for
// the rest of the test, so a record the server writes below the default level
// can be asserted on.
func captureDebugSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	original := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(original) })
	return &buf
}

// normalizationLogCounts returns the normalizations attribute of every param
// normalization record written to buf so far, in order.
func normalizationLogCounts(t *testing.T, buf *bytes.Buffer) []int {
	t.Helper()
	counts := make([]int, 0)
	for line := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var record struct {
			Msg            string `json:"msg"`
			Normalizations int    `json:"normalizations"`
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decode log line %q: %v", line, err)
		}
		if record.Msg == "normalized dynamic action params" {
			counts = append(counts, record.Normalizations)
		}
	}
	return counts
}

// TestFind_EachEnding_IsLoggedAsWhatItWas verifies the record a find leaves:
// one per call, a completed one for a search that answered and a canceled one
// for a search its context ended. The arguments of the deferred call that
// wrote it were fixed before the search ran, so every find was logged as one
// that worked.
func TestFind_EachEnding_IsLoggedAsWhatItWas(t *testing.T) {
	registry := NewRegistry(map[string]toolutil.ActionMap{
		"gitlab_project": {"list": {Handler: func(context.Context, map[string]any) (any, error) { return map[string]string{}, nil }}},
	})
	tests := []struct {
		name    string
		ctx     context.Context
		want    string
		wantErr bool
	}{
		{name: "answered", ctx: t.Context(), want: "tool call completed"},
		{name: "context ended", ctx: testutil.CancelledCtx(t), want: "tool call canceled", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureDebugSlog(t)
			_, _, err := registry.Find(tt.ctx, nil, FindInput{Query: "project list"})
			if (err != nil) != tt.wantErr {
				t.Fatalf("Find() error = %v, want an error: %t", err, tt.wantErr)
			}
			if got := strings.Count(logs.String(), `"msg":"tool call `); got != 1 || !strings.Contains(logs.String(), `"msg":"`+tt.want+`"`) {
				t.Errorf("Find() logged %s, want one record %q", logs, tt.want)
			}
		})
	}
}

// refusalLog is one "tool call refused" record: the call it names and why.
type refusalLog struct {
	Tool   string `json:"tool"`
	Reason string `json:"reason"`
}

// refusalLogs returns every refusal record written to buf so far, in order.
func refusalLogs(t *testing.T, buf *bytes.Buffer) []refusalLog {
	t.Helper()
	refusals := make([]refusalLog, 0)
	for line := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var record struct {
			Msg string `json:"msg"`
			refusalLog
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decode log line %q: %v", line, err)
		}
		if record.Msg == "tool call refused" {
			refusals = append(refusals, record.refusalLog)
		}
	}
	return refusals
}

// TestDynamicRefusals_LogTheCallAndItsReason verifies, for every way the two
// dynamic tools refuse a call, the record an operator reads: the call as
// executeCallName spells it, and the reason as the shared refusal vocabulary
// spells it. The reason each branch passes is a choice nothing else here
// observes, and a refusal filed under the wrong one hides the pattern the
// record exists to show, such as a fleet of clients all forgetting confirm.
func TestDynamicRefusals_LogTheCallAndItsReason(t *testing.T) {
	withoutYOLOMode(t)
	registry := NewRegistry(testRoutes(t))
	execute := func(input ExecuteInput) func(context.Context) (*mcp.CallToolResult, error) {
		return func(ctx context.Context) (*mcp.CallToolResult, error) {
			result, _, err := registry.Execute(ctx, nil, input)
			return result, err
		}
	}
	find := func(input FindInput) func(context.Context) (*mcp.CallToolResult, error) {
		return func(ctx context.Context) (*mcp.CallToolResult, error) {
			result, _, err := registry.Find(ctx, nil, input)
			return result, err
		}
	}
	cases := []struct {
		name string
		call func(context.Context) (*mcp.CallToolResult, error)
		want refusalLog
	}{
		{
			name: "execute with no action",
			call: execute(ExecuteInput{}),
			want: refusalLog{Tool: ExecuteActionToolName, Reason: toolutil.RefusalInvalidParams},
		},
		{
			name: "execute of an unknown action",
			call: execute(ExecuteInput{Action: " Project.Vanish "}),
			want: refusalLog{Tool: ExecuteActionToolName + "/project.vanish", Reason: toolutil.RefusalUnknownAction},
		},
		{
			name: "execute with a misspelled param",
			call: execute(ExecuteInput{Action: "repository.file_get", Params: map[string]any{"project_id": 123, "file_path": "README.md", "reff": "main"}}),
			want: refusalLog{Tool: ExecuteActionToolName + "/repository.file_get", Reason: toolutil.RefusalInvalidParams},
		},
		{
			name: "execute of a lifecycle alias that contradicts its state_event",
			call: execute(ExecuteInput{Action: "issue.close", Params: map[string]any{"project_id": 123, "issue_iid": 1, "state_event": "reopen"}}),
			want: refusalLog{Tool: ExecuteActionToolName + "/issue.update", Reason: toolutil.RefusalInvalidParams},
		},
		{
			name: "execute of a destructive action without confirm",
			call: execute(ExecuteInput{Action: "project.delete", Params: map[string]any{"project_id": 123}}),
			want: refusalLog{Tool: ExecuteActionToolName + "/project.delete", Reason: toolutil.RefusalNeedsConfirmation},
		},
		{
			name: "find with no query",
			call: find(FindInput{Query: "   "}),
			want: refusalLog{Tool: FindActionToolName, Reason: toolutil.RefusalInvalidParams},
		},
		{
			name: "find with an over-long query",
			call: find(FindInput{Query: strings.Repeat("a", MaxSearchQueryLength+1)}),
			want: refusalLog{Tool: FindActionToolName, Reason: toolutil.RefusalInvalidParams},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureDebugSlog(t)
			result, err := tc.call(t.Context())
			if err != nil {
				t.Fatalf("call error = %v", err)
			}
			if result == nil || !result.IsError {
				t.Fatalf("result = %+v, want a tool error", result)
			}
			if got := refusalLogs(t, logs); !slices.Equal(got, []refusalLog{tc.want}) {
				t.Errorf("refusal records = %+v, want exactly %+v", got, tc.want)
			}
		})
	}
}

// dispatchRecorder is the call identifier the telemetry middleware consults,
// keeping the last tool and route a handler reported through RecordDispatch.
// It resolves nothing, since what is under test is what was reported.
type dispatchRecorder struct {
	tool, action string
	calls        int
}

func (r *dispatchRecorder) Identify(string, any) (mcpotel.Identity, bool) {
	return mcpotel.Identity{}, false
}

func (r *dispatchRecorder) IdentifyDispatch(tool, action string) (mcpotel.Identity, bool) {
	r.tool, r.action = tool, action
	r.calls++
	return mcpotel.Identity{}, false
}

// TestExecute_ReportsTheResolvedRouteToTheSpan verifies what the telemetry
// middleware is told a dynamic call dispatched: the meta-tool and route the
// action resolved to, reported as soon as the action is known so that a call
// refused before the meta handler runs is still named, and nothing at all for
// an action that resolved to nothing. The alias case is the one the report
// exists for: the middleware's own prediction reads the argument, which is
// the alias, so without this record the span of a refused aliased call would
// carry no action.
func TestExecute_ReportsTheResolvedRouteToTheSpan(t *testing.T) {
	withoutYOLOMode(t)
	registry := NewRegistry(testRoutes(t))
	cases := []struct {
		name       string
		input      ExecuteInput
		wantCalls  int
		wantTool   string
		wantAction string
	}{
		{
			name:       "a destructive action refused for want of confirm",
			input:      ExecuteInput{Action: "project.delete", Params: map[string]any{"project_id": 123}},
			wantCalls:  1,
			wantTool:   "gitlab_project",
			wantAction: "delete",
		},
		{
			name:       "an alias refused for a misspelled param",
			input:      ExecuteInput{Action: "repository_file.get", Params: map[string]any{"project_id": 123, "file_path": "README.md", "reff": "main"}},
			wantCalls:  1,
			wantTool:   "gitlab_repository",
			wantAction: "file_get",
		},
		{
			name:       "a dispatched action, as the meta handler names it",
			input:      ExecuteInput{Action: "project.get", Params: map[string]any{"project_id": 123}},
			wantCalls:  1,
			wantTool:   "gitlab_project",
			wantAction: "get",
		},
		{
			name:  "an unknown action reports nothing",
			input: ExecuteInput{Action: "project.vanish"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &dispatchRecorder{}
			handler := mcpotel.Middleware(mcpotel.Options{Identifier: recorder, Surface: "dynamic"})(
				func(ctx context.Context, _ string, req mcp.Request) (mcp.Result, error) {
					result, _, err := registry.Execute(ctx, req.(*mcp.CallToolRequest), tc.input)
					return result, err
				},
			)
			request := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: executeActionToolName}}
			if _, err := handler(t.Context(), "tools/call", request); err != nil {
				t.Fatalf("handler error = %v", err)
			}
			if recorder.calls != tc.wantCalls {
				t.Fatalf("dispatch reported %d times, want %d", recorder.calls, tc.wantCalls)
			}
			if recorder.tool != tc.wantTool || recorder.action != tc.wantAction {
				t.Errorf("dispatch reported = %s/%s, want %s/%s", recorder.tool, recorder.action, tc.wantTool, tc.wantAction)
			}
		})
	}
}

// TestExecuteCallName_FallsBackToTheToolNameForAnEmptyAction verifies how a
// dynamic dispatch is named in a log record: with the action when there is one,
// and with the bare tool name when there is not.
//
// A refusal is logged before the action is known, so the empty case is real:
// naming it "gitlab_execute_action/" would read as an action whose ID is blank.
func TestExecuteCallName_FallsBackToTheToolNameForAnEmptyAction(t *testing.T) {
	if got := executeCallName(""); got != ExecuteActionToolName {
		t.Errorf("executeCallName(\"\") = %q, want %q", got, ExecuteActionToolName)
	}
	if got := executeCallName("issue.list"); got != ExecuteActionToolName+"/issue.list" {
		t.Errorf("executeCallName(issue.list) = %q, want the tool name and the action", got)
	}
}

// TestMissingDynamicRequiredParams_AcceptsAnyOfAlternatives verifies execute
// validation accepts either single-file or multi-file snippet creation shapes.
func TestMissingDynamicRequiredParams_AcceptsAnyOfAlternatives(t *testing.T) {
	schema := map[string]any{
		"required": []any{"project_id", "title"},
		"anyOf": []any{
			map[string]any{"required": []any{"file_name", "content"}},
			map[string]any{"required": []any{"files"}},
		},
	}

	complete := []struct {
		name   string
		params map[string]any
	}{
		{name: "single file", params: map[string]any{"project_id": "p", "title": "t", "file_name": "a.md", "content": "body"}},
		{name: "files", params: map[string]any{"project_id": "p", "title": "t", "files": []any{map[string]any{"file_path": "a.md", "content": "body"}}}},
	}
	for _, tc := range complete {
		t.Run(tc.name, func(t *testing.T) {
			if missing, alternatives := missingDynamicRequiredParams(schema, tc.params); len(missing) != 0 || alternatives != nil {
				t.Fatalf("missingDynamicRequiredParams(%v) = %v and %v, want none", tc.params, missing, alternatives)
			}
		})
	}
	missing, alternatives := missingDynamicRequiredParams(schema, map[string]any{"project_id": "p", "file_name": "a.md"})
	if !slices.Equal(missing, []string{"title"}) || !reflect.DeepEqual(alternatives, [][]string{{"file_name", "content"}, {"files"}}) {
		t.Fatalf("missingDynamicRequiredParams(partial) = %v and %v, want title and both groups", missing, alternatives)
	}
}

// TestMissingDynamicRequiredParams_ASingleGroupIsRequired verifies that a
// schema whose alternatives come down to one group asks for that group's names
// as required params: a call has no other way to meet it, so offering it as
// "one of" a single choice would misstate it, and find writes it as the group
// alone for the same reason.
func TestMissingDynamicRequiredParams_ASingleGroupIsRequired(t *testing.T) {
	schema := map[string]any{
		"required": []any{"project_id"},
		"anyOf":    []any{map[string]any{"required": []any{"name", "color"}}},
	}
	missing, alternatives := missingDynamicRequiredParams(schema, map[string]any{"name": "n"})
	if !slices.Equal(missing, []string{"color", "project_id"}) || alternatives != nil {
		t.Fatalf("missingDynamicRequiredParams() = %v and %v, want color and project_id as required and no alternatives", missing, alternatives)
	}
}

// TestExecute_MissingAlternativesAreNamedAsFindNamesThem verifies the refusal
// a call gets when it carries none of an action's alternatives: the root
// params it lacks are named as required, and the alternatives as the choice
// find publishes, never one of them as if it alone were required. The refusal
// used to say "Missing required params: name" to a security_attribute.update
// call while find said attribute_id and one of name, description or color, and
// to a snippet.create call it named files while find's example filled
// file_name and content.
func TestExecute_MissingAlternativesAreNamedAsFindNamesThem(t *testing.T) {
	registry := NewRegistryFromCatalog(mustCachedCatalog(t, true))
	tests := []struct {
		name    string
		action  string
		params  map[string]any
		want    string
		without string
	}{
		{
			name:    "the alternatives alone",
			action:  "security_attribute.update",
			params:  map[string]any{"attribute_id": 1},
			want:    "gitlab_execute_action/security_attribute.update: invalid params. Missing one of name, description or color. Valid params:",
			without: "Missing required params",
		},
		{
			name:   "the root params and the alternatives",
			action: "security_attribute.update",
			params: map[string]any{},
			want:   "gitlab_execute_action/security_attribute.update: invalid params. Missing required params: attribute_id. Missing one of name, description or color. Valid params:",
		},
		{
			name:    "groups of several names",
			action:  "snippet.create",
			params:  map[string]any{"title": "t"},
			want:    "invalid params. Missing exactly one of file_name + content or files. Valid params:",
			without: "Missing required params",
		},
		{
			name:   "an action without alternatives names no choice",
			action: "project.get",
			params: map[string]any{},
			want:   "gitlab_execute_action/project.get: invalid params. Missing required params: project_id. Valid params:",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result, _, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: tc.action, Params: tc.params})
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if result == nil || !result.IsError {
				t.Fatalf("Execute() result = %+v, want tool error", result)
			}
			text := textContent(result)
			if !strings.Contains(text, tc.want) {
				t.Errorf("Execute() error text = %q, want it to contain %q", text, tc.want)
			}
			if tc.without != "" && strings.Contains(text, tc.without) {
				t.Errorf("Execute() error text = %q, want no %q", text, tc.without)
			}
		})
	}
}

// TestExclusiveAlternatives_AreSaidToTakeExactlyOne verifies that every answer
// naming an action's alternative groups says when a call takes exactly one of
// them: find, search and describe carry required_params_exclusive beside the
// groups and write "exactly one of" where they write the choice, and execute
// refuses a call that completes none of them with the same words. The groups
// of a oneOf, GitLab's exactly_one_of, were published as the groups of an
// anyOf, of which a call satisfies at least one, so a client reading them was
// told a call naming both would do, and GitLab refuses that call. An anyOf
// keeps saying one of, and carries no flag.
func TestExclusiveAlternatives_AreSaidToTakeExactlyOne(t *testing.T) {
	selector := func(keyword string) toolutil.ActionRoute {
		return toolutil.ActionRoute{
			Handler: func(context.Context, map[string]any) (any, error) { return map[string]any{}, nil },
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"group_id"},
				"properties": map[string]any{
					"group_id": map[string]any{"type": "string"},
					"cn":       map[string]any{"type": "string"},
					"filter":   map[string]any{"type": "string"},
				},
				keyword: []any{map[string]any{"required": []any{"cn"}}, map[string]any{"required": []any{"filter"}}},
			},
		}
	}
	registry := NewRegistry(map[string]toolutil.ActionMap{
		"gitlab_widget": {"link": selector("oneOf"), "tag": selector("anyOf")},
	})
	tests := []exclusiveAlternativesCase{
		{
			action:        "widget.link",
			wantExclusive: true,
			wantRefusal:   "Missing exactly one of cn or filter.",
			wantCell:      "| `widget.link` |",
			wantLine:      "- **Required params**: `group_id` and exactly one of `cn` or `filter`\n",
		},
		{
			action:      "widget.tag",
			wantRefusal: "Missing one of cn or filter.",
			wantCell:    "| `widget.tag` |",
			wantLine:    "- **Required params**: `group_id` and one of `cn` or `filter`\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.action, func(t *testing.T) {
			t.Run("find", func(t *testing.T) { checkFindSaysExclusive(t, registry, tc) })
			t.Run("search", func(t *testing.T) { checkSearchSaysExclusive(t, registry, tc) })
			t.Run("describe", func(t *testing.T) { checkDescribeSaysExclusive(t, registry, tc) })
			t.Run("execute", func(t *testing.T) { checkExecuteSaysExclusive(t, registry, tc) })
		})
	}
}

// exclusiveAlternativesCase is one action of
// TestExclusiveAlternatives_AreSaidToTakeExactlyOne and what each answer says
// about its groups.
type exclusiveAlternativesCase struct {
	action        string
	wantExclusive bool
	wantRefusal   string
	wantCell      string
	wantLine      string
}

// checkFindSaysExclusive holds find's structured result and table row.
func checkFindSaysExclusive(t *testing.T, registry *Registry, tc exclusiveAlternativesCase) {
	t.Helper()
	result, found, err := registry.Find(t.Context(), nil, FindInput{Query: tc.action})
	if err != nil || len(found.Results) == 0 {
		t.Fatalf("Find(%s) = %+v, %v, want matches", tc.action, found, err)
	}
	if got := resultFor(t, found.Results, tc.action, func(r FindResult) string { return r.ID }); got.ExclusiveGroups != tc.wantExclusive {
		t.Errorf("find %s required_params_exclusive = %t, want %t", tc.action, got.ExclusiveGroups, tc.wantExclusive)
	}
	assertAlternativesRow(t, "find", textContent(result), tc.wantCell, tc.wantExclusive)
}

// checkSearchSaysExclusive holds search's structured result and table row.
func checkSearchSaysExclusive(t *testing.T, registry *Registry, tc exclusiveAlternativesCase) {
	t.Helper()
	result, searched, err := registry.Search(t.Context(), nil, SearchInput{Query: tc.action})
	if err != nil || len(searched.Results) == 0 {
		t.Fatalf("Search(%s) = %+v, %v, want matches", tc.action, searched, err)
	}
	if got := resultFor(t, searched.Results, tc.action, func(r SearchResult) string { return r.ID }); got.ExclusiveGroups != tc.wantExclusive {
		t.Errorf("search %s required_params_exclusive = %t, want %t", tc.action, got.ExclusiveGroups, tc.wantExclusive)
	}
	assertAlternativesRow(t, "search", textContent(result), tc.wantCell, tc.wantExclusive)
}

// checkDescribeSaysExclusive holds describe's structured action and card line.
func checkDescribeSaysExclusive(t *testing.T, registry *Registry, tc exclusiveAlternativesCase) {
	t.Helper()
	result, described, err := registry.Describe(t.Context(), nil, DescribeInput{Action: tc.action})
	if err != nil || len(described.Actions) != 1 {
		t.Fatalf("Describe(%s) = %+v, %v, want one action", tc.action, described, err)
	}
	if got := described.Actions[0].ExclusiveGroups; got != tc.wantExclusive {
		t.Errorf("describe %s required_params_exclusive = %t, want %t", tc.action, got, tc.wantExclusive)
	}
	if text := textContent(result); !strings.Contains(text, tc.wantLine) {
		t.Errorf("describe %s card = %q, want the line %q", tc.action, text, tc.wantLine)
	}
}

// checkExecuteSaysExclusive holds execute's refusal of a call completing none
// of the groups.
func checkExecuteSaysExclusive(t *testing.T, registry *Registry, tc exclusiveAlternativesCase) {
	t.Helper()
	refused, _, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: tc.action, Params: map[string]any{"group_id": "g"}})
	if err != nil || refused == nil || !refused.IsError {
		t.Fatalf("Execute(%s) = %+v, %v, want a tool error", tc.action, refused, err)
	}
	if text := textContent(refused); !strings.Contains(text, tc.wantRefusal) {
		t.Errorf("Execute(%s) error text = %q, want it to contain %q", tc.action, text, tc.wantRefusal)
	}
}

// resultFor returns the result of results whose ID is id, failing the test
// when none is.
func resultFor[R any](t *testing.T, results []R, id string, idOf func(R) string) R {
	t.Helper()
	for _, result := range results {
		if idOf(result) == id {
			return result
		}
	}
	t.Fatalf("no result for %s among %d", id, len(results))
	var none R
	return none
}

// assertAlternativesRow holds the table row of an action to the choice its
// groups offer: exactly one of them for exclusive groups, one of them
// otherwise.
func assertAlternativesRow(t *testing.T, answer, text, cell string, exclusive bool) {
	t.Helper()
	want := "`group_id` and one of `cn` or `filter` |"
	if exclusive {
		want = "`group_id` and exactly one of `cn` or `filter` |"
	}
	for line := range strings.Lines(text) {
		if strings.HasPrefix(line, cell) {
			if !strings.Contains(line, want) {
				t.Errorf("%s row = %q, want it to end %q", answer, line, want)
			}
			return
		}
	}
	t.Errorf("%s answer = %q, want a row starting %q", answer, text, cell)
}

// TestExecute_UnknownActionSuggestsCanonicalIDs verifies that an action ID
// the registry does not hold is refused with a tool error, no output, and a
// "did you mean" suggestion naming the nearest canonical ID.
func TestExecute_UnknownActionSuggestsCanonicalIDs(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "project.destroy"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("Execute() result = %+v, want tool error", result)
	}
	if output != nil {
		t.Fatalf("Execute() output = %+v, want nil", output)
	}
	if !strings.Contains(textContent(result), "`project.delete`") {
		t.Fatalf("Execute() error text = %q, want project.delete suggestion", textContent(result))
	}
}

// TestNounVerbActionName_ReadsOnlyANounAndAVerb verifies which unknown actions
// are read as <noun>.<verb> and spelled as the action name noun_verb, and that
// an action name ending in it after a qualifier of its own counts as naming it
// (issue 1333). Anything with no dot, an empty half or a second dot is not that
// shape, and a name that merely contains the words is not one that ends in them.
func TestNounVerbActionName_ReadsOnlyANounAndAVerb(t *testing.T) {
	for _, tt := range []struct {
		query string
		want  string
		ok    bool
	}{
		{query: " Label.Create ", want: "label_create", ok: true},
		{query: "labelcreate"},
		{query: ".create"},
		{query: "label."},
		{query: "label.create.now"},
	} {
		t.Run(tt.query, func(t *testing.T) {
			got, ok := nounVerbActionName(tt.query)
			if got != tt.want || ok != tt.ok {
				t.Errorf("nounVerbActionName(%q) = %q, %t, want %q, %t", tt.query, got, ok, tt.want, tt.ok)
			}
		})
	}
	for _, tt := range []struct {
		id   string
		want bool
	}{
		{id: "project.label_create", want: true},
		{id: "group.group_label_create", want: true},
		{id: "project.label_create_bulk"},
		{id: "project.prelabel_create"},
		{id: "branch.create"},
	} {
		t.Run(tt.id, func(t *testing.T) {
			if got := namesNounVerb(tt.id, "label_create"); got != tt.want {
				t.Errorf("namesNounVerb(%q, label_create) = %t, want %t", tt.id, got, tt.want)
			}
		})
	}
}

// TestSuggestActionIDs_BreaksAScoreTieByCanonicalID verifies the order the "did
// you mean" list comes back in when several actions score the same.
//
// The list is cut to five, so the tie-break decides which suggestions a caller
// is shown at all and not merely in what order. Ascending canonical ID is what
// makes that answer the same on every call and in every process: the scores
// come out of a map walk, so a comparison that reported a tie as a difference,
// or ordered one the other way, would let one mistyped action produce
// different advice on two servers of one fleet.
func TestSuggestActionIDs_BreaksAScoreTieByCanonicalID(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	// Every member action matches this one term the same way, through a word of
	// its action name, so the whole set ties and only the ID separates them.
	got := registry.suggestActionIDs("member", 10)
	members := make([]string, 0, len(got))
	for _, suggestion := range got {
		if strings.Contains(suggestion, "member") {
			members = append(members, suggestion)
		}
	}

	if len(members) < 2 {
		t.Fatalf("suggestActionIDs(member) = %v, want at least two member actions to tie", got)
	}
	if !slices.IsSorted(members) {
		t.Fatalf("member suggestions = %v, want them in ascending canonical ID order", members)
	}
}

// TestExecute_RejectsAmbiguousAlias verifies that an alias resolving to two
// canonical actions is refused even with confirm=true, with a tool error that
// names both targets and no output, rather than picking one of them.
func TestExecute_RejectsAmbiguousAlias(t *testing.T) {
	registry := newRegistry(testRoutes(t), []actionAlias{
		{Alias: "danger.delete", Canonical: "project.delete"},
		{Alias: "danger.delete", Canonical: "package.delete"},
	})

	result, output, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "danger.delete", Params: map[string]any{"project_id": 123}, Confirm: true})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("Execute() result = %+v, want tool error", result)
	}
	if output != nil {
		t.Fatalf("Execute() output = %+v, want nil", output)
	}
	text := textContent(result)
	if !strings.Contains(text, "ambiguous") || !strings.Contains(text, "`project.delete`") || !strings.Contains(text, "`package.delete`") {
		t.Fatalf("Execute() error text = %q, want ambiguous canonical suggestions", text)
	}
}

// TestDescribe_RejectsAmbiguousAlias verifies that describing an alias which
// resolves to two canonical actions answers a tool error and an empty output
// rather than describing one of them.
func TestDescribe_RejectsAmbiguousAlias(t *testing.T) {
	registry := newRegistry(testRoutes(t), []actionAlias{
		{Alias: "danger.delete", Canonical: "project.delete"},
		{Alias: "danger.delete", Canonical: "package.delete"},
	})

	result, output, err := registry.Describe(t.Context(), nil, DescribeInput{Action: "danger.delete"})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("Describe() result = %+v, want tool error", result)
	}
	if output.Count != 0 || len(output.Actions) != 0 {
		t.Fatalf("Describe() output = %+v, want empty output", output)
	}
}

// TestDescribe_CurrentAmbiguousAliasBehaviorRemainsStable protects the current
// contract that ambiguous aliases are reported with canonical repair targets.
func TestDescribe_CurrentAmbiguousAliasBehaviorRemainsStable(t *testing.T) {
	registry := newRegistry(testRoutes(t), []actionAlias{
		{Alias: "resource.remove", Canonical: "project.delete"},
		{Alias: "resource.remove", Canonical: "package.delete"},
	})

	result, output, err := registry.Describe(t.Context(), nil, DescribeInput{Action: "resource.remove"})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("Describe() result = %+v, want tool error", result)
	}
	if output.Count != 0 || len(output.Actions) != 0 {
		t.Fatalf("Describe() output = %+v, want empty output", output)
	}
	text := textContent(result)
	if !strings.Contains(text, "ambiguous") || !strings.Contains(text, "`project.delete`") || !strings.Contains(text, "`package.delete`") {
		t.Fatalf("Describe() text = %q, want ambiguous canonical repair guidance", text)
	}
}

// TestExecute_DestructiveActionRequiresConfirm verifies that a destructive
// action sent without confirm is refused with a tool error naming
// confirm=true, and that nothing is dispatched.
func TestExecute_DestructiveActionRequiresConfirm(t *testing.T) {
	withoutYOLOMode(t)
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "project.delete", Params: map[string]any{"project_id": 123}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("Execute() result = %+v, want tool error", result)
	}
	if output != nil {
		t.Fatalf("Execute() output = %+v, want nil", output)
	}
	if !strings.Contains(textContent(result), "confirm=true") {
		t.Fatalf("Execute() error text = %q, want confirm=true hint", textContent(result))
	}
}

// TestExecute_UnconfirmedCall_RefusalNamesTheDestructiveEffect verifies the
// gate names what the route says this call destroys beyond the action's name,
// between the action and the way to confirm, and only for a call that has such
// an effect. This surface asks nobody and the confirm=true the refusal asks
// for answers the handler's own question as well, so the refusal is where a
// person can learn of it.
func TestExecute_UnconfirmedCall_RefusalNamesTheDestructiveEffect(t *testing.T) {
	withoutYOLOMode(t)
	routes := testRoutes(t)
	routes["gitlab_project"]["delete"] = routes["gitlab_project"]["delete"].WithDestructiveEffect(func(params map[string]any) (i18n.Message, bool) {
		return i18n.New(i18n.ConfirmUserHardDelete, i18n.S("id", "7")), params["project_id"] == 7
	})
	registry := NewRegistry(routes)
	const (
		opens  = `gitlab_execute_action: action "project.delete" is destructive.`
		resend = " Re-send with confirm=true only after the user explicitly approves this operation."
	)
	tests := []struct {
		name      string
		projectID int
		want      string
	}{
		{name: "a call with an effect", projectID: 7, want: opens + " " + i18n.New(i18n.ConfirmUserHardDelete, i18n.S("id", "7")).English() + resend},
		{name: "a call without one", projectID: 8, want: opens + resend},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, _, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "project.delete", Params: map[string]any{"project_id": tt.projectID}})
			if err != nil || result == nil || !result.IsError {
				t.Fatalf("Execute() = %+v, %v, want a refusal", result, err)
			}
			if got := textContent(result); !strings.Contains(got, tt.want) {
				t.Errorf("refusal =\n%q\nwant it to carry\n%q", got, tt.want)
			}
		})
	}
}

// TestExecute_DestructiveActionExecutesWithConfirm verifies that destructive
// actions dispatch normally once the caller provides explicit confirmation.
func TestExecute_DestructiveActionExecutesWithConfirm(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "project.delete", Params: map[string]any{"project_id": 123}, Confirm: true})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Execute() result = %+v, want non-error", result)
	}
	data, ok := output.(map[string]any)
	if !ok {
		t.Fatalf("Execute() output type = %T, want map[string]any", output)
	}
	if data["confirm"] != true {
		t.Fatalf("confirm = %v, want true", data["confirm"])
	}
}

// TestExecute_CurrentDestructiveSafetyRemainsStable pins both halves of the
// destructive contract on one registry: the same call is refused with the
// confirm guidance when confirm is absent and dispatched, with confirm=true
// reaching the route, when it is present.
func TestExecute_CurrentDestructiveSafetyRemainsStable(t *testing.T) {
	withoutYOLOMode(t)
	registry := NewRegistry(testRoutes(t))

	blocked, blockedOutput, blockedErr := registry.Execute(t.Context(), nil, ExecuteInput{
		Action: "project.delete",
		Params: map[string]any{"project_id": 123},
	})
	if blockedErr != nil {
		t.Fatalf("Execute(blocked) error = %v", blockedErr)
	}
	if blocked == nil || !blocked.IsError {
		t.Fatalf("Execute(blocked) result = %+v, want tool error", blocked)
	}
	if blockedOutput != nil {
		t.Fatalf("Execute(blocked) output = %+v, want nil", blockedOutput)
	}
	if !strings.Contains(textContent(blocked), "confirm=true") {
		t.Fatalf("Execute(blocked) text = %q, want confirm guidance", textContent(blocked))
	}

	allowed, allowedOutput, allowedErr := registry.Execute(t.Context(), nil, ExecuteInput{
		Action:  "project.delete",
		Params:  map[string]any{"project_id": 123},
		Confirm: true,
	})
	if allowedErr != nil {
		t.Fatalf("Execute(allowed) error = %v", allowedErr)
	}
	if allowed == nil || allowed.IsError {
		t.Fatalf("Execute(allowed) result = %+v, want non-error", allowed)
	}
	data, ok := allowedOutput.(map[string]any)
	if !ok {
		t.Fatalf("Execute(allowed) output = %T, want map[string]any", allowedOutput)
	}
	if data["confirm"] != true {
		t.Fatalf("Execute(allowed) confirm = %v, want true", data["confirm"])
	}
}

// withoutYOLOMode clears both confirmation switches for the rest of the test.
//
// The dynamic gate reads them (issue 1166), so a developer or an agent runtime
// that exports GITLAB_MCP_YOLO_MODE or AUTOPILOT would otherwise turn every
// assertion about the refusal into one about the switch. An empty value is
// what IsYOLOMode reads as unset, so neither decides.
func withoutYOLOMode(t *testing.T) {
	t.Helper()
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
}

// TestExecute_DestructiveAction_YOLOSettingsDecideTheGate holds the gate of
// gitlab_execute_action to the confirmation order the meta and individual
// surfaces follow (issue 1166): GITLAB_MCP_YOLO_MODE truthy, or AUTOPILOT
// truthy while it is unset, dispatches a destructive action sent without
// confirm; a set GITLAB_MCP_YOLO_MODE decides alone, so false keeps the
// refusal over an inherited AUTOPILOT; and anything else is refused as
// before, with the refusal recorded as needs_confirmation.
//
// A dispatched call is told apart from a refused one three ways: the result,
// the route's own output reaching the caller with no confirm the gate added,
// and the refusal record, of which a dispatched call writes none.
func TestExecute_DestructiveAction_YOLOSettingsDecideTheGate(t *testing.T) {
	cases := []struct {
		name       string
		yolo       string
		autopilot  string
		dispatched bool
	}{
		{name: "neither set refuses", dispatched: false},
		{name: "GITLAB_MCP_YOLO_MODE=true dispatches", yolo: "true", dispatched: true},
		{name: "GITLAB_MCP_YOLO_MODE=YES dispatches", yolo: "YES", dispatched: true},
		{name: "GITLAB_MCP_YOLO_MODE=1 dispatches", yolo: "1", dispatched: true},
		{name: "AUTOPILOT=1 with GITLAB_MCP_YOLO_MODE unset dispatches", autopilot: "1", dispatched: true},
		{name: "AUTOPILOT=true with GITLAB_MCP_YOLO_MODE unset dispatches", autopilot: "true", dispatched: true},
		{name: "GITLAB_MCP_YOLO_MODE=false keeps the refusal over AUTOPILOT=true", yolo: "false", autopilot: "true", dispatched: false},
		{name: "GITLAB_MCP_YOLO_MODE=no refuses", yolo: "no", dispatched: false},
		{name: "AUTOPILOT=0 refuses", autopilot: "0", dispatched: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GITLAB_MCP_YOLO_MODE", tc.yolo)
			t.Setenv("AUTOPILOT", tc.autopilot)
			logs := captureDebugSlog(t)
			registry := NewRegistry(testRoutes(t))

			result, output, err := registry.Execute(t.Context(), nil, ExecuteInput{
				Action: "project.delete",
				Params: map[string]any{"project_id": 123},
			})
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if result == nil {
				t.Fatal("Execute() result = nil")
			}
			if tc.dispatched {
				assertDestructiveDispatched(t, result, output, refusalLogs(t, logs))
				return
			}
			assertDestructiveRefused(t, result, output, refusalLogs(t, logs))
		})
	}
}

// assertDestructiveRefused holds a project.delete call to the refusal the
// dynamic gate answers without a confirmation: an error naming confirm=true,
// no output from the route, and exactly one needs_confirmation record.
func assertDestructiveRefused(t *testing.T, result *mcp.CallToolResult, output any, refusals []refusalLog) {
	t.Helper()
	if !result.IsError || !strings.Contains(textContent(result), "confirm=true") {
		t.Errorf("Execute() = %+v, want the refusal naming confirm=true", result)
	}
	if output != nil {
		t.Errorf("Execute() output = %+v, want nil: the route must not run", output)
	}
	want := []refusalLog{{Tool: ExecuteActionToolName + "/project.delete", Reason: toolutil.RefusalNeedsConfirmation}}
	if !slices.Equal(refusals, want) {
		t.Errorf("refusal records = %+v, want exactly %+v", refusals, want)
	}
}

// assertDestructiveDispatched holds a project.delete call to the answer of a
// dispatched one: the route's own output, with no confirm the gate added, and
// no refusal record.
func assertDestructiveDispatched(t *testing.T, result *mcp.CallToolResult, output any, refusals []refusalLog) {
	t.Helper()
	if result.IsError {
		t.Fatalf("Execute() = %q, want the action dispatched", textContent(result))
	}
	data, ok := output.(map[string]any)
	if !ok {
		t.Fatalf("Execute() output = %T, want the route's map", output)
	}
	if data["deleted"] != true {
		t.Errorf("deleted = %v, want true: the route did not run", data["deleted"])
	}
	if confirm := data["confirm"]; confirm != nil {
		t.Errorf("confirm = %v reached the route, want none: the switch passes the gate, it does not write a confirmation", confirm)
	}
	if len(refusals) != 0 {
		t.Errorf("refusal records = %+v, want none for a dispatched call", refusals)
	}
}

// TestExecute_DestructiveAction_YOLOModeStaysBehindTheOtherGuards verifies that
// the switch issue 1166 lets the gate read passes the confirmation and nothing
// else: a call it would dispatch is still refused for a missing required
// parameter, and safe mode, which rewrites the catalog before any call
// arrives, still answers with its preview and never reaches the route.
func TestExecute_DestructiveAction_YOLOModeStaysBehindTheOtherGuards(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")

	t.Run("a missing required param is still refused", func(t *testing.T) {
		logs := captureDebugSlog(t)
		result, output, err := NewRegistry(testRoutes(t)).Execute(t.Context(), nil, ExecuteInput{
			Action: "project.delete",
			Params: map[string]any{},
		})
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		if result == nil || !result.IsError || !strings.Contains(textContent(result), "Missing required params: project_id") {
			t.Errorf("Execute() = %+v, want the invalid-params refusal", result)
		}
		if output != nil {
			t.Errorf("Execute() output = %+v, want nil", output)
		}
		want := []refusalLog{{Tool: ExecuteActionToolName + "/project.delete", Reason: toolutil.RefusalInvalidParams}}
		if got := refusalLogs(t, logs); !slices.Equal(got, want) {
			t.Errorf("refusal records = %+v, want exactly %+v", got, want)
		}
	})

	t.Run("safe mode still previews", func(t *testing.T) {
		registry := NewRegistryFromCatalog(actioncatalog.FromActionMaps(testRoutes(t)).WithSafeModePreviews())
		result, output, err := registry.Execute(t.Context(), nil, ExecuteInput{
			Action: "project.delete",
			Params: map[string]any{"project_id": 123},
		})
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		if result == nil || result.IsError {
			t.Fatalf("Execute() = %+v, want the safe-mode preview", result)
		}
		preview, ok := output.(toolutil.SafeModePreview)
		if !ok {
			t.Fatalf("Execute() output = %T (%+v), want toolutil.SafeModePreview: the route ran", output, output)
		}
		if preview.Status != "blocked" || preview.Tool != "project.delete" {
			t.Errorf("preview = %+v, want project.delete blocked", preview)
		}
	})
}

// TestFind_DestructiveSchema_ConfirmationFollowsTheYOLOSwitch holds what
// gitlab_find_action tells a model about confirming a destructive action to
// what execute will do with it (issue 1166). With the switch off, the
// x_confirmation marker of the input schema sends the model to the user for
// approval before it sets confirm. With GITLAB_MCP_YOLO_MODE on, or AUTOPILOT
// while it is unset, execute runs the action without confirm, and that same
// sentence would stall the unattended run the switch exists for, so the marker
// says the confirmation is skipped instead. Where confirm goes and the example
// call carrying confirm=true stay as they are, since a confirm sent anyway is
// still accepted.
func TestFind_DestructiveSchema_ConfirmationFollowsTheYOLOSwitch(t *testing.T) {
	cases := []struct {
		name      string
		yolo      string
		autopilot string
		want      string
		deny      string
	}{
		{name: "neither set asks for approval", want: "after explicit user approval", deny: "skips"},
		{name: "GITLAB_MCP_YOLO_MODE=true says the confirmation is skipped", yolo: "true", want: "skips the confirmation", deny: "approval"},
		{name: "AUTOPILOT=1 with GITLAB_MCP_YOLO_MODE unset says it is skipped", autopilot: "1", want: "skips the confirmation", deny: "approval"},
		{name: "GITLAB_MCP_YOLO_MODE=false over AUTOPILOT=true asks for approval", yolo: "false", autopilot: "true", want: "after explicit user approval", deny: "skips"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GITLAB_MCP_YOLO_MODE", tc.yolo)
			t.Setenv("AUTOPILOT", tc.autopilot)

			_, output, err := NewRegistry(testRoutes(t)).Find(t.Context(), nil, FindInput{Query: "project delete", Limit: 1})
			if err != nil {
				t.Fatalf("Find() error = %v", err)
			}
			if output.Count != 1 || output.Results[0].ID != "project.delete" || !output.Results[0].Destructive {
				t.Fatalf("Find() output = %+v, want project.delete marked destructive", output)
			}
			result := output.Results[0]
			confirmation, ok := result.InputSchema["x_confirmation"].(map[string]any)
			if !ok || confirmation["location"] != "gitlab_execute_action.confirm" {
				t.Fatalf("x_confirmation = %+v, want the top-level confirm location", result.InputSchema["x_confirmation"])
			}
			description, _ := confirmation["description"].(string)
			if !strings.Contains(description, tc.want) || strings.Contains(description, tc.deny) {
				t.Errorf("x_confirmation description = %q, want %q and no %q", description, tc.want, tc.deny)
			}
			if result.Example.Arguments["confirm"] != true {
				t.Errorf("example = %+v, want confirm=true kept: execute still accepts it", result.Example)
			}
		})
	}
}

// TestSearch_DestructiveNextStep_FollowsTheYOLOSwitch is the search twin of
// the find test above: the next step the registry computes for a destructive
// top result reads the switch where execute does, so it sends the model to the
// user for approval only while execute would wait for one.
func TestSearch_DestructiveNextStep_FollowsTheYOLOSwitch(t *testing.T) {
	cases := []struct {
		name string
		yolo string
		want string
		deny string
	}{
		{name: "switch off asks for approval", want: "only after explicit user approval", deny: "skips"},
		{name: "switch on says the confirmation is skipped", yolo: "true", want: "skips its confirmation", deny: "approval"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GITLAB_MCP_YOLO_MODE", tc.yolo)
			t.Setenv("AUTOPILOT", "")

			_, output, err := NewRegistry(testRoutes(t)).Search(t.Context(), nil, SearchInput{Query: "project delete", Limit: 1})
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			if output.Count != 1 || output.Results[0].ID != "project.delete" {
				t.Fatalf("Search() output = %+v, want project.delete", output)
			}
			if !strings.Contains(output.NextStep, tc.want) || strings.Contains(output.NextStep, tc.deny) {
				t.Errorf("NextStep = %q, want %q and no %q", output.NextStep, tc.want, tc.deny)
			}
		})
	}
}

// TestDynamicInputSchema_SharedRoute_DerivesOncePerSwitchState verifies that
// the process-wide derivation of a shared action's find schema is keyed on the
// confirmation switch too. Without that, the schema derived while the switch
// was off would be served once it is on, and its marker would keep asking for
// an approval execute no longer waits for. Each state still derives once.
func TestDynamicInputSchema_SharedRoute_DerivesOncePerSwitchState(t *testing.T) {
	schema := map[string]any{"type": "object", "properties": map[string]any{"project_id": map[string]any{"type": "integer"}}}
	toolutil.ShareSchema(schema)
	entry := actionEntry{ID: "project.delete", Tool: "gitlab_project", Action: "delete", Destructive: true, Route: toolutil.ActionRoute{InputSchema: schema}}
	confirmationText := func(derived map[string]any) string {
		confirmation, _ := derived["x_confirmation"].(map[string]any)
		text, _ := confirmation["description"].(string)
		return text
	}

	withoutYOLOMode(t)
	asked := dynamicInputSchema(entry)
	if again := dynamicInputSchema(entry); reflect.ValueOf(again).UnsafePointer() != reflect.ValueOf(asked).UnsafePointer() {
		t.Fatal("dynamicInputSchema(shared route) derived twice with the switch off, want once")
	}
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	skipped := dynamicInputSchema(entry)
	if again := dynamicInputSchema(entry); reflect.ValueOf(again).UnsafePointer() != reflect.ValueOf(skipped).UnsafePointer() {
		t.Fatal("dynamicInputSchema(shared route) derived twice with the switch on, want once")
	}

	if got := confirmationText(asked); !strings.Contains(got, "after explicit user approval") {
		t.Errorf("x_confirmation with the switch off = %q, want the approval it asks for", got)
	}
	if got := confirmationText(skipped); !strings.Contains(got, "skips the confirmation") || strings.Contains(got, "approval") {
		t.Errorf("x_confirmation with the switch on = %q, want the skipped confirmation and no approval", got)
	}
}

// TestRegisterCatalogFindExecuteTools_ExposesDynamicTools verifies what a
// client sees in tools/list over a real session: exactly the two dynamic
// tools, their descriptions as declared with the guidance phrases a model
// relies on, the execute schema requiring params and carrying action and
// confirm with their linkage text, and an open output schema that declares
// next_steps and pagination.
func TestRegisterCatalogFindExecuteTools_ExposesDynamicTools(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "dynamic-test", Version: "0"}, nil)
	RegisterCatalogFindExecuteTools(server, actioncatalog.FromActionMaps(testRoutes(t)))

	st, ct := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "dynamic-client", Version: "0"}, nil)
	session, err := client.Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })

	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	if len(tools.Tools) != 2 {
		t.Fatalf("tool count = %d, want 2", len(tools.Tools))
	}
	findTool := listedTool(t, tools.Tools, findToolName)
	if findTool.Description != findToolDescription || !strings.Contains(findTool.Description, "Read-only") {
		t.Fatalf("gitlab_find_action description = %q, want read-only lookup guidance", findTool.Description)
	}
	findSchema := listedToolInputSchema(t, tools.Tools, findToolName)
	if description := schemaPropertyDescription(findSchema, "query"); !strings.Contains(description, "domain or resource with a verb") {
		t.Fatalf("gitlab_find_action query description = %q, want semantic query guidance", description)
	}
	executeTool := listedTool(t, tools.Tools, executeActionToolName)
	if executeTool.Description != executeActionToolDescription || !strings.Contains(executeTool.Description, "top-level confirm=true") || !strings.Contains(executeTool.Description, "Use find first only") {
		t.Fatalf("gitlab_execute_action description = %q, want compact confirmation guidance", executeTool.Description)
	}
	executeSchema := listedToolInputSchema(t, tools.Tools, "gitlab_execute_action")
	if !slices.Contains(schemaRequired(executeSchema), "params") {
		t.Fatalf("gitlab_execute_action required = %v, want params", schemaRequired(executeSchema))
	}
	assertSchemaHasProperties(t, executeSchema, "action", "params", "confirm")
	if description := schemaPropertyDescription(executeSchema, "action"); !strings.Contains(description, "returned by gitlab_find_action") {
		t.Fatalf("gitlab_execute_action action description = %q, want find linkage", description)
	}
	if description := schemaPropertyDescription(executeSchema, "confirm"); !strings.Contains(description, "top-level confirm=true") {
		t.Fatalf("gitlab_execute_action confirm description = %q, want top-level confirm guidance", description)
	}

	executeOutputSchema := listedToolOutputSchema(t, tools.Tools, "gitlab_execute_action")
	if executeOutputSchema["type"] != "object" || executeOutputSchema["additionalProperties"] != true {
		t.Fatalf("gitlab_execute_action output schema = %v, want open object schema", executeOutputSchema)
	}
	assertSchemaHasProperties(t, executeOutputSchema, "next_steps", "pagination")
}

// TestToolDescriptions_Examples_AreCallsTheCatalogAnswers holds the example
// each dynamic tool's description ends with to the catalog: each is arguments
// its own tool's input schema accepts and its input type decodes with no field
// left over, the find query ranks the execute example's action first in the
// real catalog, that action is a canonical ID rather than an alias, and the
// execute example is, argument for argument, the call find publishes for it.
// The descriptions are constants served on every listing, so without this a
// renamed action, a new required parameter or a reranked search would leave
// an example no call can follow.
func TestToolDescriptions_Examples_AreCallsTheCatalogAnswers(t *testing.T) {
	findArgs := descriptionExample(t, findToolDescription)
	executeArgs := descriptionExample(t, executeActionToolDescription)
	validateToolArguments(t, findToolName, findInputSchema(), findArgs)
	validateToolArguments(t, executeActionToolName, executeActionInputSchema(), executeArgs)

	var find FindInput
	decodeToolArguments(t, findToolName, findArgs, &find)
	var execute ExecuteInput
	decodeToolArguments(t, executeActionToolName, executeArgs, &execute)

	registry := realCatalogRegistry(t)
	if _, canonical := registry.byID[execute.Action]; !canonical {
		t.Fatalf("execute example action %q is not a canonical catalog ID", execute.Action)
	}
	_, found, err := registry.Find(t.Context(), nil, find)
	if err != nil {
		t.Fatalf("Find(%q) error = %v", find.Query, err)
	}
	if len(found.Results) == 0 || found.Results[0].ID != execute.Action {
		t.Fatalf("Find(%q) results = %+v, want %q first, the action the execute example runs", find.Query, found.Results, execute.Action)
	}
	published := jsonObject(t, found.Results[0].Example.Arguments)
	if !reflect.DeepEqual(executeArgs, published) {
		t.Fatalf("execute example = %v, want the call find publishes for %s: %v", executeArgs, execute.Action, published)
	}
}

// descriptionExample returns the JSON object a tool description ends with,
// after its one "Example:" marker.
func descriptionExample(t *testing.T, description string) map[string]any {
	t.Helper()
	const marker = " Example: "
	if n := strings.Count(description, marker); n != 1 {
		t.Fatalf("description %q carries %d examples, want 1", description, n)
	}
	_, raw, _ := strings.Cut(description, marker)
	var args map[string]any
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		t.Fatalf("description example %q is not one JSON object: %v", raw, err)
	}
	return args
}

// validateToolArguments validates arguments against a copy of a tool's input
// schema, so resolving it cannot touch the schema every server shares.
func validateToolArguments(t *testing.T, tool string, schema *jsonschema.Schema, args map[string]any) {
	t.Helper()
	data, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("%s input schema: %v", tool, err)
	}
	var schemaCopy jsonschema.Schema
	if err = json.Unmarshal(data, &schemaCopy); err != nil {
		t.Fatalf("%s input schema copy: %v", tool, err)
	}
	resolved, err := schemaCopy.Resolve(nil)
	if err != nil {
		t.Fatalf("%s input schema does not resolve: %v", tool, err)
	}
	if err = resolved.Validate(args); err != nil {
		t.Fatalf("%s example %v does not satisfy the tool's input schema: %v", tool, args, err)
	}
}

// decodeToolArguments decodes arguments into a tool's input type, refusing a
// field the type does not declare.
func decodeToolArguments(t *testing.T, tool string, args map[string]any, into any) {
	t.Helper()
	data, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("%s example: %v", tool, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(into); err != nil {
		t.Fatalf("%s example %s does not decode into the tool's input: %v", tool, data, err)
	}
}

// jsonObject is value as the JSON object a client would read it as.
func jsonObject(t *testing.T, value any) map[string]any {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %v: %v", value, err)
	}
	var object map[string]any
	if err = json.Unmarshal(data, &object); err != nil {
		t.Fatalf("%s is not a JSON object: %v", data, err)
	}
	return object
}

// TestExecuteActionSchema_XMCPHeader_AnnotatesActionParam verifies that the
// gitlab_execute_action input schema carries the SEP-2243 x-mcp-header
// annotation on its action property, and that the annotation survives JSON
// serialization of the schema — that is how MCP-aware gateways read it, so a
// non-serialized annotation would be invisible to them.
func TestExecuteActionSchema_XMCPHeader_AnnotatesActionParam(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "dynamic-test", Version: "0"}, nil)
	RegisterCatalogFindExecuteTools(server, actioncatalog.FromActionMaps(testRoutes(t)))

	st, ct := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "dynamic-client", Version: "0"}, nil)
	session, err := client.Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })

	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	executeSchema := listedToolInputSchema(t, tools.Tools, executeActionToolName)
	properties, ok := executeSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("gitlab_execute_action schema has no properties object: %v", executeSchema)
	}
	action, ok := properties["action"].(map[string]any)
	if !ok {
		t.Fatalf("gitlab_execute_action schema has no action property: %v", properties)
	}
	// The annotation carries the suffix, not the full header: the SDK
	// prepends "Mcp-Param-" on both the sending and validating side, so
	// declaring the full name here put "Mcp-Param-Mcp-Param-Action" on the
	// wire and made the documented header a mismatch.
	if got := action["x-mcp-header"]; got != executeActionHeaderSuffix {
		t.Fatalf("action x-mcp-header = %v, want %q", got, executeActionHeaderSuffix)
	}
	// And the wire header a client must send is the prefixed form. Naming it
	// here is what makes the relationship legible: the schema value and the
	// header are not the same string, and conflating them is the bug this
	// pair of assertions exists to prevent.
	if ExecuteActionHeaderName != "Mcp-Param-"+executeActionHeaderSuffix {
		t.Errorf("wire header = %q, want the annotation prefixed with Mcp-Param-", ExecuteActionHeaderName)
	}
	if params, paramsOK := properties["params"].(map[string]any); !paramsOK {
		t.Fatalf("gitlab_execute_action schema has no params property: %v", properties)
	} else if _, annotated := params["x-mcp-header"]; annotated {
		t.Error("params must not carry an x-mcp-header annotation; only the action ID is routable")
	}
}

// TestAnnotateActionHeader_DegenerateSchemas_ReturnedUnchanged verifies the
// defensive paths of the x-mcp-header annotation helper: a nil schema, a
// schema without an action property, and one whose action property is nil are
// all returned untouched rather than panicking, so a future change to
// [ExecuteInput] degrades to an unannotated tool.
func TestAnnotateActionHeader_DegenerateSchemas_ReturnedUnchanged(t *testing.T) {
	if got := annotateActionHeader(nil); got != nil {
		t.Errorf("annotateActionHeader(nil) = %v, want nil", got)
	}

	noAction := &jsonschema.Schema{
		Type:       "object",
		Properties: map[string]*jsonschema.Schema{"params": {Type: "object"}},
	}
	if got := annotateActionHeader(noAction); got != noAction {
		t.Errorf("annotateActionHeader(schema without action) = %v, want the same schema", got)
	}
	if _, annotated := noAction.Properties["params"].Extra[xMCPHeaderKeyword]; annotated {
		t.Error("params must not be annotated when the action property is missing")
	}

	nilAction := &jsonschema.Schema{
		Type:       "object",
		Properties: map[string]*jsonschema.Schema{executeActionActionParam: nil},
	}
	if got := annotateActionHeader(nilAction); got != nilAction {
		t.Errorf("annotateActionHeader(schema with nil action) = %v, want the same schema", got)
	}
}

// TestAnnotateActionHeader_KeepsAnnotationsTheActionPropertyAlreadyCarries
// verifies that the x-mcp-header annotation is added to the action property's
// existing Extra map rather than replacing it.
//
// Extra marshals inline, so every keyword in it is published in tools/list.
// Allocating a fresh map whenever one is already there would silently drop
// whatever another annotation put on the same property.
func TestAnnotateActionHeader_KeepsAnnotationsTheActionPropertyAlreadyCarries(t *testing.T) {
	schema := &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			executeActionActionParam: {Type: "string", Extra: map[string]any{"x-other-keyword": "kept"}},
		},
	}

	annotated := annotateActionHeader(schema)
	extra := annotated.Properties[executeActionActionParam].Extra
	if extra[xMCPHeaderKeyword] != executeActionHeaderSuffix {
		t.Errorf("action %s = %v, want %q", xMCPHeaderKeyword, extra[xMCPHeaderKeyword], executeActionHeaderSuffix)
	}
	if extra["x-other-keyword"] != "kept" {
		t.Errorf("action extra = %v, want the pre-existing keyword kept", extra)
	}
}

// longQuery returns a query of the given character length made of words that
// match nothing, which is the shape whose cost the length bound exists to
// hold down.
func longQuery(t *testing.T, length int) string {
	t.Helper()
	query := strings.TrimSpace(strings.Repeat("zqxvfh ", length/7+2))
	return query[:length]
}

// TestFind_AnOverLongQueryIsRefusedNotTruncated pins the bound on what a
// single call may cost.
//
// A find scores the query's word count against the whole catalog three times
// over, and nothing bounded the query: a request body may be 4 MiB, which is
// hundreds of thousands of words. Truncating would be worse than refusing,
// because the caller would be answered a question they did not ask and could
// not tell.
func TestFind_AnOverLongQueryIsRefusedNotTruncated(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	tests := []struct {
		name    string
		query   string
		refused bool
	}{
		{name: "at the limit", query: longQuery(t, MaxSearchQueryLength), refused: false},
		{name: "one character over", query: longQuery(t, MaxSearchQueryLength+1), refused: true},
		{name: "far over", query: longQuery(t, MaxSearchQueryLength*40), refused: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, output, err := registry.Find(t.Context(), nil, FindInput{Query: tt.query, Limit: 5})
			if err != nil {
				t.Fatalf("Find() error = %v", err)
			}
			if result == nil {
				t.Fatal("Find() result = nil")
			}
			if result.IsError != tt.refused {
				t.Fatalf("Find() IsError = %v, want %v", result.IsError, tt.refused)
			}
			if !tt.refused {
				return
			}
			text := textContent(result)
			if !strings.Contains(text, "too long") || !strings.Contains(text, strconv.Itoa(MaxSearchQueryLength)) {
				t.Errorf("refusal = %q, want it to say the query is too long and name the limit", text)
			}
			if output.Count != 0 || len(output.Results) != 0 {
				t.Errorf("Find() output = %+v, want nothing searched", output)
			}
		})
	}
}

// TestFind_TheBoundIsMeasuredOnTheQueryAsItArrived pins which string the bound
// is applied to, on both entry points.
//
// The handler trims the query before searching, and the bound used to be
// measured after that. The schema publishes the same number as maxLength,
// which a validating client or gateway applies to the raw string, so a
// 257-character query whose surrounding whitespace left 256 was refused before
// it arrived by one deployment and answered by another. Whatever the two do,
// they have to do the same thing.
func TestFind_TheBoundIsMeasuredOnTheQueryAsItArrived(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	// One character over the bound, of which the last is a space: trimming
	// would bring it back to the limit exactly.
	padded := longQuery(t, MaxSearchQueryLength) + " "

	t.Run("find", func(t *testing.T) {
		result, output, err := registry.Find(t.Context(), nil, FindInput{Query: padded, Limit: 5})
		if err != nil {
			t.Fatalf("Find() error = %v", err)
		}
		if result == nil || !result.IsError {
			t.Fatalf("Find() result = %+v, want a refusal", result)
		}
		if text := textContent(result); !strings.Contains(text, "too long") {
			t.Errorf("refusal = %q, want it to say the query is too long", text)
		}
		if output.Count != 0 {
			t.Errorf("Find() output.Count = %d, want nothing searched", output.Count)
		}
	})

	t.Run("search", func(t *testing.T) {
		result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: padded})
		if err != nil {
			t.Fatalf("Search() error = %v", err)
		}
		if result == nil || !result.IsError {
			t.Fatalf("Search() result = %+v, want a refusal", result)
		}
		if output.Count != 0 {
			t.Errorf("Search() output.Count = %d, want nothing searched", output.Count)
		}
	})
}

// TestSearch_AnOverLongQueryIsRefused pins the same bound on the other entry
// point into the same scorer, so the cost cannot be reached around the find
// tool.
func TestSearch_AnOverLongQueryIsRefused(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: longQuery(t, MaxSearchQueryLength+1)})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("Search() result = %+v, want a refusal", result)
	}
	if !strings.Contains(textContent(result), "too long") {
		t.Errorf("refusal = %q, want it to say the query is too long", textContent(result))
	}
	if output.Count != 0 {
		t.Errorf("Search() output.Count = %d, want 0", output.Count)
	}
}

// TestFindInputSchema_PublishesTheQueryLengthBound pins that a client can see
// the limit before it sends anything, rather than discovering it from a
// refusal.
func TestFindInputSchema_PublishesTheQueryLengthBound(t *testing.T) {
	schema := findInputSchema()
	if schema == nil {
		t.Fatal("findInputSchema() = nil")
	}
	query, ok := schema.Properties[findQueryParam]
	if !ok || query == nil {
		t.Fatalf("schema has no %q property: %+v", findQueryParam, schema.Properties)
	}
	if query.MaxLength == nil {
		t.Fatal("query.MaxLength = nil, want the published bound")
	}
	if *query.MaxLength != MaxSearchQueryLength {
		t.Errorf("query.MaxLength = %d, want %d", *query.MaxLength, MaxSearchQueryLength)
	}
	if !strings.Contains(query.Description, strconv.Itoa(MaxSearchQueryLength)) {
		t.Errorf("query description = %q, want it to name the limit as well", query.Description)
	}
}

// TestAnnotateQueryLength_ASchemaWithoutTheQueryPropertyIsUnchanged covers the
// degradation path: a shape change leaves the bound unpublished rather than
// panicking, and the handler refuses over-long queries either way.
func TestAnnotateQueryLength_ASchemaWithoutTheQueryPropertyIsUnchanged(t *testing.T) {
	if got := annotateQueryLength(nil); got != nil {
		t.Errorf("annotateQueryLength(nil) = %v, want nil", got)
	}

	empty := &jsonschema.Schema{Type: "object"}
	if got := annotateQueryLength(empty); got != empty {
		t.Errorf("annotateQueryLength(schema without query) = %v, want the same schema", got)
	}

	nilQuery := &jsonschema.Schema{
		Type:       "object",
		Properties: map[string]*jsonschema.Schema{findQueryParam: nil},
	}
	if got := annotateQueryLength(nilQuery); got != nilQuery {
		t.Errorf("annotateQueryLength(schema with nil query) = %v, want the same schema", got)
	}
}

// TestFind_ObservesCancellation pins that an abandoned call stops costing.
//
// The scoring passes are the whole cost of a find and they never looked at the
// context, so a client that hung up was scored for anyway, and the action
// deadline could not end one either. The error is returned rather than an
// empty result: "no matches" is a different answer from "never finished".
func TestFind_ObservesCancellation(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	result, output, err := registry.Find(ctx, nil, FindInput{Query: "project delete", Limit: 5})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Find(cancelled) error = %v, want context.Canceled", err)
	}
	if result != nil {
		t.Errorf("Find(cancelled) result = %+v, want nil", result)
	}
	if output.Count != 0 {
		t.Errorf("Find(cancelled) output.Count = %d, want 0", output.Count)
	}
}

// TestSearch_ObservesCancellation pins the same on the second entry point.
func TestSearch_ObservesCancellation(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, _, err := registry.Search(ctx, nil, SearchInput{Query: "project delete"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Search(cancelled) error = %v, want context.Canceled", err)
	}
}

// TestFind_RunsUnderTheActionDeadline pins that the deadline every catalog
// action runs under reaches this one too.
//
// gitlab_find_action is registered directly rather than through one of the
// WrapAction functions, because its work is the catalog rather than a GitLab
// call, and that left the entry point of the default surface as the one
// registered tool a caller could keep running for as long as they liked.
func TestFind_RunsUnderTheActionDeadline(t *testing.T) {
	previous := toolutil.ActionTimeout()
	t.Cleanup(func() { toolutil.SetActionTimeout(previous) })
	toolutil.SetActionTimeout(time.Nanosecond)

	registry := NewRegistry(testRoutes(t))

	// A deadline in the past is not the same as a context that reports one:
	// both `Done` and `Err` on a timer context wait for the timer to fire, and
	// on a platform whose timer resolution is coarser than a scan of this
	// registry the search finishes first. Passing a context that has already
	// expired asks the question the name asks, whether the search observes the
	// deadline it is given, and answers it the same way on every platform.
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	_, _, err := registry.Find(expired, nil, FindInput{Query: "project delete", Limit: 5})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Find() error = %v, want context.DeadlineExceeded", err)
	}
}

// TestWithActionDeadline_BoundsTheSearchWhenOneIsConfigured covers the other
// half, which the test above deliberately does not: that the search is given a
// deadline at all when one is configured, and is left alone when none is.
func TestWithActionDeadline_BoundsTheSearchWhenOneIsConfigured(t *testing.T) {
	previous := toolutil.ActionTimeout()
	t.Cleanup(func() { toolutil.SetActionTimeout(previous) })

	cases := []struct {
		name         string
		timeout      time.Duration
		wantDeadline bool
	}{
		{name: "configured", timeout: time.Hour, wantDeadline: true},
		{name: "disabled", timeout: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toolutil.SetActionTimeout(tc.timeout)
			bounded, cancel := toolutil.WithActionDeadline(context.Background())
			defer cancel()

			if _, ok := bounded.Deadline(); ok != tc.wantDeadline {
				t.Errorf("the search context carries a deadline: %v, want %v", ok, tc.wantDeadline)
			}
		})
	}
}

// TestScoredMatches_StopsOnCancellation covers the loop the deadline has to
// reach: the one that scores candidates, which is where a long query spends
// its time.
func TestScoredMatches_StopsOnCancellation(t *testing.T) {
	registry := NewRegistry(testRoutes(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := registry.scoredMatches(ctx, normalizeSearchTerms("project"), scoreEntryWithoutExplanation); !errors.Is(err, context.Canceled) {
		t.Fatalf("scoredMatches(cancelled) error = %v, want context.Canceled", err)
	}
}

// TestScoredMatches_LooksAtTheContextOncePerBatch pins the cadence of the
// cancellation check: the first candidate is looked at, and then one candidate
// every cancellationCheckInterval after it.
//
// The error alone cannot tell one cadence from another, because every cadence
// that looks at the context at all ends up returning one; how many candidates
// were scored first is what separates them. Both directions matter. Looking
// more often would put a lock on the hottest loop in the package, which the
// interval exists to avoid, and looking only once would let an abandoned
// search walk the rest of a thousand-action catalog after its client is gone.
func TestScoredMatches_LooksAtTheContextOncePerBatch(t *testing.T) {
	catalog, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{Enterprise: true, IncludeMCP: true})
	if err != nil {
		t.Fatalf("build action catalog: %v", err)
	}
	registry := NewRegistryFromCatalog(catalog)
	if len(registry.entries) <= cancellationCheckInterval {
		t.Fatalf("catalog carries %d actions, want more than %d so a second look falls inside the walk", len(registry.entries), cancellationCheckInterval)
	}

	// One allowance: the look at the first candidate passes, the next one
	// cancels. Nil terms make every entry a candidate.
	ctx := &countdownContext{Context: t.Context(), remaining: 1}
	scored := 0
	scorer := func(actionEntry, []searchTerm) (int, ScoringExplanation) {
		scored++
		return 0, ScoringExplanation{}
	}

	if _, scoreErr := registry.scoredMatches(ctx, nil, scorer); !errors.Is(scoreErr, context.Canceled) {
		t.Fatalf("scoredMatches(cancelled at the second look) error = %v, want context.Canceled", scoreErr)
	}
	if scored != cancellationCheckInterval {
		t.Fatalf("scored %d candidates before the second look at the context, want %d", scored, cancellationCheckInterval)
	}
}

// TestSegmentedSearchMatches_StopsOnCancellation covers the pass that
// multiplies the catalog by the query's window count, which is what makes a
// long query expensive.
func TestSegmentedSearchMatches_StopsOnCancellation(t *testing.T) {
	registry := NewRegistry(testRoutes(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	terms := normalizeSearchTerms("merge request approve project delete pipeline retry")
	if _, err := registry.segmentedSearchMatchesWithScorer(ctx, terms, defaultLimit, scoreEntryWithoutExplanation); !errors.Is(err, context.Canceled) {
		t.Fatalf("segmentedSearchMatchesWithScorer(cancelled) error = %v, want context.Canceled", err)
	}
}

// searchTermsFromWords builds terms the way a caller inside the package can
// hand them to a scorer: one term per word, each its own only alternative,
// without the synonym expansion normalizeSearchTerms adds. A test that needs a
// known number of terms, or terms that match nothing in the catalog, cannot get
// either from a query string.
func searchTermsFromWords(words ...string) []searchTerm {
	terms := make([]searchTerm, 0, len(words))
	for _, word := range words {
		terms = append(terms, searchTerm{Raw: word, Alternatives: []string{word}})
	}
	return terms
}

// TestSegmentedSearchMatches_ScoresEveryWindowAndTheWidestKeepsATie pins the
// two halves of the segmented walk: which windows of the query are scored, and
// which of two windows that reach the same score for one action is kept.
//
// The narrowest window is the one that recovers a short intent buried in a long
// prompt ("delete the merge request in the project we discussed"), so a walk
// that stopped one size early would silently lose exactly the queries segmented
// search exists for. The tie rule matters because each window adds its own
// width to the score: when two windows land on the same total the wider one
// matched more of what the caller actually asked for, and it is the one seen
// first, so a tie must not overwrite it.
func TestSegmentedSearchMatches_ScoresEveryWindowAndTheWidestKeepsATie(t *testing.T) {
	registry := NewRegistry(testRoutes(t))
	terms := searchTermsFromWords("alfa", "bravo", "charlie", "delta", "echo")

	var windows []string
	// The scorer pays every window's width back, so each one reaches the same
	// total once segmentedSearchMatchesWithScorer adds it again, and records
	// the width in the explanation so the kept match names its window.
	scorer := func(entry actionEntry, window []searchTerm) (int, ScoringExplanation) {
		raws := make([]string, 0, len(window))
		for _, term := range window {
			raws = append(raws, term.Raw)
		}
		windows = append(windows, strings.Join(raws, "-"))
		if entry.ID != "project.get" {
			return 0, ScoringExplanation{}
		}
		return 1000 - len(window)*segmentTermBoost, ScoringExplanation{MatchedTerms: len(window)}
	}

	matches, err := registry.segmentedSearchMatchesWithScorer(t.Context(), terms, defaultLimit, scorer)
	if err != nil {
		t.Fatalf("segmentedSearchMatchesWithScorer() error = %v", err)
	}

	seen := make(map[string]struct{}, len(windows))
	for _, window := range windows {
		seen[window] = struct{}{}
	}
	got := slices.Collect(maps.Keys(seen))
	slices.Sort(got)
	want := []string{
		"alfa-bravo-charlie",
		"alfa-bravo-charlie-delta",
		"alfa-bravo-charlie-delta-echo",
		"bravo-charlie-delta",
		"bravo-charlie-delta-echo",
		"charlie-delta-echo",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("scored windows = %v, want every window from %d terms down to %d", got, len(terms), minSegmentTerms)
	}

	if len(matches) != 1 {
		t.Fatalf("matches = %+v, want the one action the scorer scored", matches)
	}
	if matches[0].score != 1000 {
		t.Fatalf("match score = %d, want 1000 from every window", matches[0].score)
	}
	if matches[0].explanation.MatchedTerms != len(terms) {
		t.Fatalf("kept the window of %d terms, want the widest one of %d", matches[0].explanation.MatchedTerms, len(terms))
	}
}

// TestShouldRunSegmentedSearch_OnlyForQueriesLongEnoughToHaveSegments pins the
// query lengths that pay for the extra passes.
//
// Each window is a full scoring pass over the catalog, so this predicate is
// what keeps an ordinary three or four word query from costing several times
// what it should; a four-term query admitted here runs three more passes than
// it needs, on every search.
func TestShouldRunSegmentedSearch_OnlyForQueriesLongEnoughToHaveSegments(t *testing.T) {
	cases := []struct {
		name  string
		words []string
		want  bool
	}{
		{name: "two terms", words: []string{"alfa", "bravo"}},
		{name: "three terms", words: []string{"alfa", "bravo", "charlie"}},
		{name: "four terms", words: []string{"alfa", "bravo", "charlie", "delta"}},
		{name: "five terms", words: []string{"alfa", "bravo", "charlie", "delta", "echo"}, want: true},
		{name: "six terms", words: []string{"alfa", "bravo", "charlie", "delta", "echo", "foxtrot"}, want: true},
		{name: "seven terms", words: []string{"alfa", "bravo", "charlie", "delta", "echo", "foxtrot", "golf"}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldRunSegmentedSearch(searchTermsFromWords(tc.words...), defaultLimit); got != tc.want {
				t.Fatalf("shouldRunSegmentedSearch(%d terms) = %t, want %t", len(tc.words), got, tc.want)
			}
		})
	}
}

// countdownContext is cancelled after a fixed number of checks, so a test can
// place the cancellation between two of a search's passes.
//
// A real deadline cannot: whichever pass happens to be running when the clock
// fires is the one that stops, and which pass that is depends on the machine.
// A search runs a lexical pass, then a fuzzy pass when the lexical one found
// too little, then one pass per segment window, and each of them has to stop.
type countdownContext struct {
	context.Context
	remaining int
}

// Err reports cancellation once the allowance is spent. It is not safe for
// concurrent use, which a search does not need: the passes run in sequence.
func (c *countdownContext) Err() error {
	if c.remaining > 0 {
		c.remaining--
		return nil
	}
	return context.Canceled
}

// TestSearchMatches_EveryPassStopsOnCancellation pins that the cancellation
// reaches each pass of a search rather than only the first.
//
// The lexical pass is the one a cancelled context stops before anything else
// runs, so it is the only one a plain cancelled context can cover. The other
// two are where a long query actually spends its time.
func TestSearchMatches_EveryPassStopsOnCancellation(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	tests := []struct {
		name string
		// query decides which passes run: one that matches nothing falls
		// through to the fuzzy pass, and one with five or more terms runs the
		// segmented pass.
		query string
		// allowance is how many context checks succeed before cancellation,
		// which places it inside a chosen pass.
		allowance int
	}{
		{name: "the lexical pass", query: "project delete", allowance: 0},
		{name: "the fuzzy pass", query: "zzzzzzzz", allowance: 1},
		// Two: the lexical pass and the fuzzy pass this query also runs, so
		// the cancellation lands on the first segment window.
		{name: "the segmented pass", query: "merge request approve project delete pipeline retry", allowance: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := &countdownContext{Context: t.Context(), remaining: tt.allowance}
			if _, err := registry.searchMatches(ctx, tt.query, defaultLimit, false); !errors.Is(err, context.Canceled) {
				t.Fatalf("searchMatches(%q) error = %v, want context.Canceled", tt.query, err)
			}
		})
	}
}

// TestRegisterCatalogFindExecuteTools_FindAcceptsNaturalLanguageAndReturnsSchema
// verifies that the registered MCP tool accepts plain search phrases and returns
// the schema payload needed for the next execute call.
func TestRegisterCatalogFindExecuteTools_FindAcceptsNaturalLanguageAndReturnsSchema(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "dynamic-test", Version: "0"}, nil)
	RegisterCatalogFindExecuteTools(server, actioncatalog.FromActionMaps(testRoutes(t)))

	st, ct := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "dynamic-client", Version: "0"}, nil)
	session, err := client.Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name: findToolName,
		Arguments: map[string]any{
			"query": "please remove a project",
			"limit": 3,
		},
	})
	if err != nil {
		t.Fatalf("CallTool(gitlab_find_action) error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("CallTool(gitlab_find_action) result = %+v, want non-error", result)
	}
	if result.StructuredContent == nil {
		t.Fatal("CallTool(gitlab_find_action) StructuredContent is nil")
	}

	data := unmarshalStructuredContentMap(t, result.StructuredContent)
	results, ok := data["results"].([]any)
	if !ok || len(results) == 0 {
		t.Fatalf("StructuredContent results = %+v, want at least one match", data["results"])
	}
	first, ok := results[0].(map[string]any)
	if !ok {
		t.Fatalf("first result = %+v, want object", results[0])
	}
	if first["id"] != "project.delete" {
		t.Fatalf("first id = %v, want project.delete", first["id"])
	}
	if first["schema_uri"] != "gitlab://tools/project.delete" {
		t.Fatalf("first schema_uri = %v, want gitlab://tools/project.delete", first["schema_uri"])
	}
	if _, hasInputSchema := first["input_schema"].(map[string]any); !hasInputSchema {
		t.Fatalf("first input_schema = %+v, want schema object", first["input_schema"])
	}
	example, ok := first["example"].(map[string]any)
	if !ok || example["tool"] != executeActionToolName {
		t.Fatalf("first example = %+v, want gitlab_execute_action", first["example"])
	}
}

// TestRegisterCatalogFindExecuteTools_ExecuteOutputSchemaAcceptsActionOutput verifies that
// the protocol-level execute tool output schema remains permissive enough for
// action-dependent structured content.
func TestRegisterCatalogFindExecuteTools_ExecuteOutputSchemaAcceptsActionOutput(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "dynamic-test", Version: "0"}, nil)
	RegisterCatalogFindExecuteTools(server, actioncatalog.FromActionMaps(testRoutes(t)))

	st, ct := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "dynamic-client", Version: "0"}, nil)
	session, err := client.Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "gitlab_execute_action",
		Arguments: map[string]any{
			"action": "project.list",
			"params": map[string]any{"owned": true},
		},
	})
	if err != nil {
		t.Fatalf("CallTool(gitlab_execute_action) error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("CallTool(gitlab_execute_action) result = %+v, want non-error", result)
	}
	if result.StructuredContent == nil {
		t.Fatal("CallTool(gitlab_execute_action) StructuredContent is nil")
	}
	data := unmarshalStructuredContentMap(t, result.StructuredContent)
	if data["owned"] != true {
		t.Fatalf("StructuredContent = %+v, want owned=true", data)
	}
}

// TestSearch_PartialMatchLongQuery verifies that a query carrying a word no
// action name holds ("open") still returns at least one merge_request action
// instead of letting the unmatched word suppress every result.
func TestSearch_PartialMatchLongQuery(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	// Simulate a realistic LLM query that includes incidental words ("open") that
	// do not map to any tool name but should not suppress relevant results.
	result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: "merge request list open", Limit: 5})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Search() result = %+v, want non-error", result)
	}
	if output.Count == 0 {
		t.Fatal("Search() returned no matches for partial query, want at least one merge_request result")
	}
	found := slices.ContainsFunc(output.Results, func(r SearchResult) bool {
		return strings.HasPrefix(r.ID, "merge_request.")
	})
	if !found {
		t.Fatalf("Search() results = %+v, want at least one merge_request.* result", output.Results)
	}
}

// TestSearch_NaturalLLMQueriesReturnActions verifies that two phrasings a
// model has been observed to send, with stop words and incidental words in
// them, still return the action each one is asking for within five results.
func TestSearch_NaturalLLMQueriesReturnActions(t *testing.T) {
	routes, err := AddStandaloneRoutes(testRoutes(t), nil, StandaloneOptions{})
	if err != nil {
		t.Fatalf("AddStandaloneRoutes() error = %v", err)
	}
	registry := NewRegistry(routes)

	tests := []struct {
		name  string
		query string
		want  string
	}{
		{name: "discover project from remote url", query: "discover project from remote url", want: "discover_project.resolve"},
		{name: "merge request list open authored by me project", query: "merge request list open authored by me project", want: "merge_request.list"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, output, searchErr := registry.Search(t.Context(), nil, SearchInput{Query: tt.query, Limit: 5})
			if searchErr != nil {
				t.Fatalf("Search() error = %v", searchErr)
			}
			if result == nil || result.IsError {
				t.Fatalf("Search() result = %+v, want non-error", result)
			}
			if !slices.ContainsFunc(output.Results, func(r SearchResult) bool { return r.ID == tt.want }) {
				t.Fatalf("Search(%q) results = %+v, want %s", tt.query, output.Results, tt.want)
			}
		})
	}
}

// TestSearch_MultiIntentLongQuery_ReturnsSegmentMatches verifies that a long
// query containing multiple intents is segmented into actionable matches.
func TestSearch_MultiIntentLongQuery_ReturnsSegmentMatches(t *testing.T) {
	routes, err := AddStandaloneRoutes(testRoutes(t), nil, StandaloneOptions{})
	if err != nil {
		t.Fatalf("AddStandaloneRoutes() error = %v", err)
	}
	registry := NewRegistry(routes)

	result, output, err := registry.Search(t.Context(), nil, SearchInput{
		Query: "discover project from remote url merge request list current user open authored",
		Limit: 10,
	})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Search() result = %+v, want non-error", result)
	}
	for _, want := range []string{"discover_project.resolve", "merge_request.list"} {
		t.Run(want, func(t *testing.T) {
			if !slices.ContainsFunc(output.Results, func(r SearchResult) bool { return r.ID == want }) {
				t.Fatalf("Search() results = %+v, want %s", output.Results, want)
			}
		})
	}
}

// TestSearch_MultiIntentLongQueryOnMetaCatalog_ReturnsSegmentMatches verifies
// the observed long dynamic query against the real captured meta catalog.
//
// The full catalog already has global matches for the merge-request terms, so
// this test protects the segment merge path that keeps the standalone project
// discovery action in the first page of results.
func TestSearch_MultiIntentLongQueryOnMetaCatalog_ReturnsSegmentMatches(t *testing.T) {
	registry := realCatalogRegistry(t)

	result, output, err := registry.Search(t.Context(), nil, SearchInput{
		Query: "discover project from remote url merge request list current user open authored",
		Limit: 10,
	})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Search() result = %+v, want non-error", result)
	}
	assertSearchResultsContain(t, output.Results, "discover_project.resolve", "merge_request.list")
}

// TestSearch_QueryShapeMatrix_ReturnsExpectedActions verifies, for queries of
// each shape a model sends (canonical, synonym, alias, typo, polite, long,
// standalone and mixed two-intent), that the results contain the action or
// actions the query names.
func TestSearch_QueryShapeMatrix_ReturnsExpectedActions(t *testing.T) {
	routes, err := AddStandaloneRoutes(testRoutes(t), nil, StandaloneOptions{})
	if err != nil {
		t.Fatalf("AddStandaloneRoutes() error = %v", err)
	}
	registry := NewRegistry(routes)

	tests := []struct {
		name  string
		query string
		limit int
		want  []string
	}{
		{name: "short canonical action", query: "project list", want: []string{"project.list"}},
		{name: "short synonym intent", query: "project info", want: []string{"project.get"}},
		{name: "short alias intent", query: "deploy key", want: []string{"access.deploy_key_add"}},
		{name: "typo phrase", query: "merje requesy list", want: []string{"merge_request.list"}},
		{name: "long polite metadata phrase", query: "please find project metadata details using id", want: []string{"project.get"}},
		{name: "long repository content phrase", query: "download repository file content from project ref", want: []string{"repository.file_get"}},
		{name: "observed authored current user phrase", query: "current user open authored merge request list", want: []string{"merge_request.list"}},
		{name: "standalone discovery without verb", query: "project remote url lookup", want: []string{"discover_project.resolve"}},
		{name: "pipeline jobs alias", query: "pipeline jobs list", want: []string{"job.list"}},
		{name: "ci secret create", query: "create ci secret variable", want: []string{"ci_variable.create"}},
		{name: "package remove intent", query: "remove package", want: []string{"package.delete"}},
		{name: "project status checks alias", query: "project status checks list", want: []string{"external_status_check.list_project"}},
		{name: "group audit events alias", query: "group audit events", want: []string{"audit_event.list_group"}},
		{name: "mixed webhook and repository", query: "webhook create repository file read", limit: 10, want: []string{"project.hook_add", "repository.file_get"}},
		{name: "mixed deploy key and package", query: "deploy key create package delete", limit: 10, want: []string{"access.deploy_key_add", "package.delete"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, output, searchErr := registry.Search(t.Context(), nil, SearchInput{Query: tt.query, Limit: tt.limit})
			if searchErr != nil {
				t.Fatalf("Search() error = %v", searchErr)
			}
			if result == nil || result.IsError {
				t.Fatalf("Search() result = %+v, want non-error", result)
			}
			assertSearchResultsContain(t, output.Results, tt.want...)
		})
	}
}

// TestSearch_FuzzyRecoveryQueriesReturnExpectedCandidates verifies, against
// the real catalog, that a query with one or two misspelled words recovers
// the action it meant: a merge_request action on top for the two typo
// spellings, and the retry and protect actions among the results.
func TestSearch_FuzzyRecoveryQueriesReturnExpectedCandidates(t *testing.T) {
	registry := realCatalogRegistry(t)

	tests := []struct {
		query      string
		want       string
		wantPrefix string
	}{
		{query: "merje request", wantPrefix: "merge_request."},
		{query: "merge requesy", wantPrefix: "merge_request."},
		{query: "pipline retry", want: "pipeline.retry"},
		{query: "brnch protect", want: "branch.protect"},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: tt.query, Limit: 10, Explain: true})
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			if result == nil || result.IsError {
				t.Fatalf("Search() result = %+v, want non-error", result)
			}
			if tt.want != "" {
				assertSearchResultsContain(t, output.Results, tt.want)
			}
			if tt.wantPrefix != "" && !strings.HasPrefix(output.Results[0].ID, tt.wantPrefix) {
				t.Fatalf("Search(%q) top result = %+v, want prefix %s", tt.query, output.Results[0], tt.wantPrefix)
			}
		})
	}
}

// TestSearch_FuzzyRecoveryIncludesReasonMetadata verifies fuzzy explanations
// include fuzzy=true and edit distance metadata when fuzzy fallback supplies a result.
func TestSearch_FuzzyRecoveryIncludesReasonMetadata(t *testing.T) {
	registry := realCatalogRegistry(t)

	result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: "merje requesy", Limit: 10, Explain: true})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Search() result = %+v, want non-error", result)
	}
	if output.Count == 0 {
		t.Fatal("Search() returned no matches")
	}
	for _, searchResult := range output.Results {
		if searchResult.Explanation == nil {
			continue
		}
		for _, reason := range searchResult.Explanation.Reasons {
			if reason.Fuzzy && reason.Distance > 0 {
				return
			}
		}
	}
	t.Fatalf("Search() results = %+v, want at least one fuzzy reason with edit distance", output.Results)
}

// TestSearch_FuzzyRecoveryDoesNotElevateWeakDestructiveTypo verifies typo-only
// destructive-looking queries cannot push a destructive action above safer matches.
func TestSearch_FuzzyRecoveryDoesNotElevateWeakDestructiveTypo(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: "projec list delet", Limit: 5, Explain: true})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Search() result = %+v, want non-error", result)
	}
	if output.Count == 0 {
		t.Fatal("Search() returned no matches")
	}
	if output.Results[0].ID == "project.delete" {
		t.Fatalf("Search() top result = %+v, want non-destructive candidate above project.delete", output.Results[0])
	}
}

// TestSearch_DomainVerbParameterIntentSignals_ReturnExpectedActions verifies
// semantic intent signals for confusing cross-domain GitLab task phrasing.
func TestSearch_DomainVerbParameterIntentSignals_ReturnExpectedActions(t *testing.T) {
	registry := realCatalogRegistry(t)

	tests := []struct {
		query string
		want  string
	}{
		{query: "release link create", want: "release.link_create"},
		{query: "package list project", want: "package.list"},
		{query: "pipeline jobs", want: "job.list"},
		{query: "project member remove", want: "project.member_delete"},
		{query: "group variable create", want: "ci_variable.group_create"},
		{query: "repository file read", want: "repository.file_get"},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: tt.query, Limit: 10, Explain: true})
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			if result == nil || result.IsError {
				t.Fatalf("Search() result = %+v, want non-error", result)
			}
			assertSearchResultsContain(t, output.Results, tt.want)
		})
	}
}

// TestSearch_ProviderConfusionQueries_ReturnExpectedActions verifies, against
// the real catalog, that each query models were observed to get wrong returns
// every action it needs within its limit: the queries that name a sibling
// action's words, a multi-step workflow, or a path where a name was expected.
func TestSearch_ProviderConfusionQueries_ReturnExpectedActions(t *testing.T) {
	registry := realCatalogRegistry(t)

	tests := []struct {
		name  string
		query string
		limit int
		want  []string
	}{
		{name: "single artifact by numeric job", query: "download coverage/report.xml single artifact file from numeric job id", want: []string{"job.download_single_artifact"}},
		{name: "current instance settings", query: "read current instance settings before creating broadcast message", want: []string{"admin.settings_get"}},
		{name: "release cleanup first steps", query: "verify tag release asset links before deleting release and tag", limit: 8, want: []string{"tag.get", "release.get", "release.link_list"}},
		{name: "generic package list", query: "list package registry packages", want: []string{"package.list"}},
		{name: "runner removal by id", query: "remove runner by numeric runner_id", want: []string{"runner.remove"}},
		{name: "issue time tracking sequence", query: "issue time tracking set estimate add spent time reset spent time reset estimate", limit: 8, want: []string{"issue.time_estimate_set", "issue.spent_time_add", "issue.spent_time_reset", "issue.time_estimate_reset"}},
		{name: "deploy token inventory", query: "list project deploy tokens credentials not deploy keys", limit: 8, want: []string{"access.deploy_token_list_project"}},
		{name: "project access token creation", query: "project access token create eval-token read_api expires_at 2026-12-31 for project my-org/tools/gitlab-mcp-server", limit: 8, want: []string{"access.token_project_create"}},
		// environment.protected_get is Premium (protected environments), so it is
		// absent from this Free realCatalogRegistry; only the Free deployment
		// actions are expected here.
		{name: "protected environment deployment approval", query: "protected environment deployment_list deployment approve_or_reject", limit: 12, want: []string{"environment.deployment_list"}},
		{name: "feature flag user list lifecycle", query: "feature flag user list get user_list_iid update delete", limit: 8, want: []string{"feature_flags.ff_user_list_get", "feature_flags.ff_user_list_update", "feature_flags.ff_user_list_delete"}},
		{name: "issue note lifecycle", query: "issue note get by note_id update delete comment", limit: 8, want: []string{"issue.note_get", "issue.note_update", "issue.note_delete"}},
		{name: "discover project by path or url", query: "project find by path or url", limit: 8, want: []string{"discover_project.resolve"}},
		{name: "project get by path", query: "project show by path my-org/tools/gitlab-mcp-server", limit: 8, want: []string{"project.get"}},
		{name: "search projects intent", query: "project list search gitlab-mcp-server", limit: 8, want: []string{"search.projects"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: tt.query, Limit: tt.limit})
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			if result == nil || result.IsError {
				t.Fatalf("Search() result = %+v, want non-error", result)
			}
			assertSearchResultsContain(t, output.Results, tt.want...)
		})
	}
}

// TestSearch_ProviderConfusionQueries_PrioritizeExactTopResult verifies that a
// natural-language project-search query returns the canonical search.projects action
// as the top result against the real catalog registry, guarding against provider/domain
// confusion that would rank a less-specific action higher.
func TestSearch_ProviderConfusionQueries_PrioritizeExactTopResult(t *testing.T) {
	registry := realCatalogRegistry(t)

	tests := []struct {
		name  string
		query string
		limit int
		want  string
	}{
		{name: "search projects top result", query: "project list search gitlab-mcp-server", limit: 8, want: "search.projects"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: tt.query, Limit: tt.limit})
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			if result == nil || result.IsError {
				t.Fatalf("Search() result = %+v, want non-error", result)
			}
			if len(output.Results) == 0 || output.Results[0].ID != tt.want {
				t.Fatalf("Search(%q) top result = %+v, want %s", tt.query, output.Results, tt.want)
			}
		})
	}
}

// TestSearch_ProviderConfusionQueries_PrioritizeExactTopResult_EnterpriseCatalog verifies
// that the same project-search query still ranks search.projects as the top result when the
// registry is built from the larger enterprise catalog, ensuring the extra enterprise actions
// do not displace the exact match.
func TestSearch_ProviderConfusionQueries_PrioritizeExactTopResult_EnterpriseCatalog(t *testing.T) {
	enterpriseCatalog := mustCachedCatalog(t, true)
	registry := NewRegistryFromCatalog(enterpriseCatalog)

	result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: "project list search gitlab-mcp-server", Limit: 20})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Search() result = %+v, want non-error", result)
	}
	if len(output.Results) == 0 || output.Results[0].ID != "search.projects" {
		t.Fatalf("Search top result = %+v, want search.projects", output.Results)
	}
}

// TestSearch_CrossBackendTermsStayGitLabOnly verifies non-GitLab vocabulary is
// normalized to current GitLab capabilities without exposing foreign action IDs.
func TestSearch_CrossBackendTermsStayGitLabOnly(t *testing.T) {
	registry := realCatalogRegistry(t)

	tests := []struct {
		name  string
		query string
		want  string
	}{
		{name: "github pull request", query: "github pr list open", want: "merge_request.list"},
		{name: "jira ticket", query: "jira ticket list open", want: "issue.list"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: tt.query, Limit: 10})
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			if result == nil || result.IsError {
				t.Fatalf("Search() result = %+v, want non-error", result)
			}
			assertSearchResultsContain(t, output.Results, tt.want)
			for _, searchResult := range output.Results {
				if strings.HasPrefix(searchResult.ID, "github.") || strings.HasPrefix(searchResult.ID, "jira.") {
					t.Fatalf("Search() results = %+v, want GitLab-only action IDs", output.Results)
				}
			}
		})
	}
}

// TestSearch_MixedQueriesWithTightLimit_ReturnExactActionSet verifies that mixed
// intent queries return the expected action set even when the limit is tight.
func TestSearch_MixedQueriesWithTightLimit_ReturnExactActionSet(t *testing.T) {
	routes, err := AddStandaloneRoutes(testRoutes(t), nil, StandaloneOptions{})
	if err != nil {
		t.Fatalf("AddStandaloneRoutes() error = %v", err)
	}
	registry := NewRegistry(routes)

	tests := []struct {
		name  string
		query string
		want  []string
	}{
		{
			name:  "discover and merge request lookup",
			query: "discover project from remote url merge request list current user open authored",
			want:  []string{"merge_request.list", "discover_project.resolve"},
		},
		{
			name:  "webhook creation and repository read",
			query: "webhook create repository file read",
			want:  []string{"repository.file_get", "project.hook_add"},
		},
		{
			name:  "release link creation and package deletion",
			query: "release link create package remove",
			want:  []string{"release.link_create", "package.delete"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, output, searchErr := registry.Search(t.Context(), nil, SearchInput{Query: tt.query, Limit: len(tt.want)})
			if searchErr != nil {
				t.Fatalf("Search() error = %v", searchErr)
			}
			if result == nil || result.IsError {
				t.Fatalf("Search() result = %+v, want non-error", result)
			}
			assertSearchResultIDsEqual(t, output.Results, tt.want...)
		})
	}
}

// TestSearch_TypoQueryReturnsRelevantActions verifies that a query with two
// misspelled words still returns at least one merge_request action from the
// test fixture.
func TestSearch_TypoQueryReturnsRelevantActions(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: "merje requesy list", Limit: 5})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Search() result = %+v, want non-error", result)
	}
	if output.Count == 0 {
		t.Fatal("Search() returned no matches for typo query, want at least one merge_request result")
	}
	if !slices.ContainsFunc(output.Results, func(r SearchResult) bool {
		return strings.HasPrefix(r.ID, "merge_request.")
	}) {
		t.Fatalf("Search() results = %+v, want at least one merge_request.* result", output.Results)
	}
}

// TestSearch_TypoQueryReturnsResultsOnMetaCatalog verifies that fuzzy matching
// works against the real captured meta-tool catalog, not only test fixtures.
func TestSearch_TypoQueryReturnsResultsOnMetaCatalog(t *testing.T) {
	registry := realCatalogRegistry(t)
	result, output, err := registry.Search(t.Context(), nil, SearchInput{Query: "merje requesy", Limit: 5})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Search() result = %+v, want non-error", result)
	}
	if output.Count == 0 {
		t.Fatal("Search() returned no matches for typo query on meta catalog")
	}
}

// actionDescriptionByID supports action description by ID assertions in dynamic tests.
func actionDescriptionByID(t *testing.T, output DescribeOutput, id string) ActionDescription {
	t.Helper()
	for _, action := range output.Actions {
		if action.ID == id {
			return action
		}
	}
	t.Fatalf("DescribeOutput missing action %q: %+v", id, output.Actions)
	return ActionDescription{}
}

// cachedBaseCatalog and cachedEnterpriseCatalog memoize the two standard
// full catalogs (base and enterprise, standalone actions included) that the
// search tests exercise read-only: building one resolves ~850+ action
// schemas, and dozens of tests used to rebuild it each. Tests that mutate a
// catalog keep building their own.
var cachedBaseCatalog = sync.OnceValues(func() (*actioncatalog.Catalog, error) {
	catalog, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{IncludeMCP: true})
	if err != nil {
		return nil, fmt.Errorf("BuildActionCatalog() error = %w", err)
	}
	return AddStandaloneCatalog(catalog, nil, StandaloneOptions{})
})

var cachedEnterpriseCatalog = sync.OnceValues(func() (*actioncatalog.Catalog, error) {
	catalog, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{Enterprise: true, IncludeMCP: true})
	if err != nil {
		return nil, fmt.Errorf("BuildActionCatalog(enterprise) error = %w", err)
	}
	return AddStandaloneCatalog(catalog, nil, StandaloneOptions{})
})

// mustCachedCatalog unwraps one of the cached catalogs for a test.
func mustCachedCatalog(t *testing.T, enterprise bool) *actioncatalog.Catalog {
	t.Helper()
	get := cachedBaseCatalog
	if enterprise {
		get = cachedEnterpriseCatalog
	}
	catalog, err := get()
	if err != nil {
		t.Fatalf("cached catalog: %v", err)
	}
	return catalog
}

var cachedRealCatalogRegistry = sync.OnceValues(func() (*Registry, error) {
	catalog, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{IncludeMCP: true})
	if err != nil {
		return nil, fmt.Errorf("BuildActionCatalog() error = %w", err)
	}
	catalog, err = AddStandaloneCatalog(catalog, nil, StandaloneOptions{})
	if err != nil {
		return nil, fmt.Errorf("AddStandaloneCatalog() error = %w", err)
	}
	return NewRegistryFromCatalog(catalog), nil
})

// realCatalogRegistry supports real catalog registry assertions in dynamic tests.
func realCatalogRegistry(t *testing.T) *Registry {
	t.Helper()
	registry, err := cachedRealCatalogRegistry()
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

// gitLabDotComEnterpriseRegistry supports GitLab dot com enterprise registry assertions in dynamic tests.
func gitLabDotComEnterpriseRegistry(t *testing.T) (*actioncatalog.Catalog, *Registry) {
	t.Helper()
	client, err := gitlabclient.NewClientWithToken("https://gitlab.com", "test-token", false)
	if err != nil {
		t.Fatalf("NewClientWithToken(gitlab.com) error = %v", err)
	}
	catalog, err := tools.BuildActionCatalog(client, tools.ActionCatalogOptions{Enterprise: true, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog(gitlab.com enterprise) error = %v", err)
	}
	catalog, err = AddStandaloneCatalog(catalog, client, StandaloneOptions{})
	if err != nil {
		t.Fatalf("AddStandaloneCatalog(gitlab.com enterprise) error = %v", err)
	}
	return catalog, NewRegistryFromCatalog(catalog)
}

// assertSearchResultsContain checks search results contain invariants for tests.
func assertSearchResultsContain(t *testing.T, results []SearchResult, want ...string) {
	t.Helper()
	for _, actionID := range want {
		if slices.ContainsFunc(results, func(result SearchResult) bool { return result.ID == actionID }) {
			continue
		}
		t.Fatalf("Search() results = %+v, want %s", results, actionID)
	}
}

// assertSearchResultIDsEqual checks search result IDs equal invariants for tests.
func assertSearchResultIDsEqual(t *testing.T, results []SearchResult, want ...string) {
	t.Helper()
	if len(results) != len(want) {
		t.Fatalf("Search() results = %+v, want exactly %v", results, want)
	}
	gotIDs := make([]string, 0, len(results))
	for _, result := range results {
		gotIDs = append(gotIDs, result.ID)
	}
	slices.Sort(gotIDs)
	wantIDs := append([]string(nil), want...)
	slices.Sort(wantIDs)
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("Search() result IDs = %v, want exactly %v", gotIDs, wantIDs)
	}
}

// fullScanScoredMatches performs a scorer-based full scan and keeps only
// positive-score entries for comparison against indexed candidate results.
func fullScanScoredMatches(entries []actionEntry, terms []searchTerm, scorer searchScorer) []scoredActionEntry {
	matches := make([]scoredActionEntry, 0)
	for _, entry := range entries {
		score, explanation := scorer(entry, terms)
		if score > 0 {
			matches = append(matches, scoredActionEntry{entry: entry, score: score, explanation: explanation})
		}
	}
	return matches
}

// scoredActionIDs extracts canonical action IDs from scored search matches.
func scoredActionIDs(matches []scoredActionEntry) []string {
	ids := make([]string, 0, len(matches))
	for _, match := range matches {
		ids = append(ids, match.entry.ID)
	}
	return ids
}

// assertSchemaHasProperties checks schema has properties invariants for tests.
func assertSchemaHasProperties(t *testing.T, schema map[string]any, names ...string) {
	t.Helper()
	properties := schemaProperties(schema)
	for _, name := range names {
		if _, ok := properties[name]; !ok {
			t.Fatalf("schema properties = %v, want %q", sortedPropertyNames(properties), name)
		}
	}
}

// assertSchemaPropertyNamesEqual checks schema property names equal invariants for tests.
func assertSchemaPropertyNamesEqual(t *testing.T, actionID string, gotSchema, wantSchema map[string]any) {
	t.Helper()
	gotNames := sortedPropertyNames(schemaProperties(gotSchema))
	wantNames := sortedPropertyNames(schemaProperties(wantSchema))
	if !slices.Equal(gotNames, wantNames) {
		t.Fatalf("%s schema properties = %v, want %v", actionID, gotNames, wantNames)
	}
}

// schemaProperties extracts schema properties details for schema assertions.
func schemaProperties(schema map[string]any) map[string]any {
	properties, _ := schema["properties"].(map[string]any)
	if properties == nil {
		return map[string]any{}
	}
	return properties
}

func schemaPropertyDescription(schema map[string]any, name string) string {
	property, _ := schemaProperties(schema)[name].(map[string]any)
	description, _ := property["description"].(string)
	return description
}

// schemaRequired extracts schema required details for schema assertions.
func schemaRequired(schema map[string]any) []string {
	var required []string
	switch values := schema["required"].(type) {
	case []any:
		for _, value := range values {
			if name, ok := value.(string); ok {
				required = append(required, name)
			}
		}
	case []string:
		required = append(required, values...)
	}
	slices.Sort(required)
	return required
}

// listedToolInputSchema supports listed tool input schema assertions in dynamic tests.
func listedToolInputSchema(t *testing.T, tools []*mcp.Tool, name string) map[string]any {
	t.Helper()
	for _, tool := range tools {
		if tool.Name != name {
			continue
		}
		data, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("marshal %s input schema: %v", name, err)
		}
		var schema map[string]any
		if unmarshalErr := json.Unmarshal(data, &schema); unmarshalErr != nil {
			t.Fatalf("unmarshal %s input schema: %v", name, unmarshalErr)
		}
		return schema
	}
	t.Fatalf("tool %s not listed", name)
	return nil
}

// listedTool locates a listed MCP tool by name for metadata assertions.
func listedTool(t *testing.T, tools []*mcp.Tool, name string) *mcp.Tool {
	t.Helper()
	for _, tool := range tools {
		if tool.Name == name {
			return tool
		}
	}
	t.Fatalf("tool %s not listed", name)
	return nil
}

// listedToolOutputSchema supports listed tool output schema assertions in dynamic tests.
func listedToolOutputSchema(t *testing.T, tools []*mcp.Tool, name string) map[string]any {
	t.Helper()
	for _, tool := range tools {
		if tool.Name != name {
			continue
		}
		if tool.OutputSchema == nil {
			t.Fatalf("tool %s output schema is nil", name)
		}
		data, err := json.Marshal(tool.OutputSchema)
		if err != nil {
			t.Fatalf("marshal %s output schema: %v", name, err)
		}
		var schema map[string]any
		if unmarshalErr := json.Unmarshal(data, &schema); unmarshalErr != nil {
			t.Fatalf("unmarshal %s output schema: %v", name, unmarshalErr)
		}
		return schema
	}
	t.Fatalf("tool %s not listed", name)
	return nil
}

// unmarshalStructuredContentMap decodes protocol structured content for dynamic tests.
func unmarshalStructuredContentMap(t *testing.T, structured any) map[string]any {
	t.Helper()
	data, err := json.Marshal(structured)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	var out map[string]any
	if unmarshalErr := json.Unmarshal(data, &out); unmarshalErr != nil {
		t.Fatalf("unmarshal structured content: %v", unmarshalErr)
	}
	return out
}

// sortedPropertyNames sorts ed property names fixtures into deterministic order.
func sortedPropertyNames(properties map[string]any) []string {
	names := make([]string, 0, len(properties))
	for name := range properties {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// testRoutes supports test routes assertions in dynamic tests.
func testRoutes(t *testing.T) map[string]toolutil.ActionMap {
	t.Helper()
	return cloneTestRoutes(testRouteFixtures)
}

func cloneTestRoutes(routes map[string]toolutil.ActionMap) map[string]toolutil.ActionMap {
	cloned := make(map[string]toolutil.ActionMap, len(routes))
	for toolName, actions := range routes {
		cloned[toolName] = maps.Clone(actions)
	}
	return cloned
}

var testRouteFixtures = map[string]toolutil.ActionMap{
	"gitlab_project": {
		"get": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"project_id": params["project_id"]}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id"},
				"properties": map[string]any{
					"project_id": map[string]any{"type": "integer"},
				},
			},
			OutputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_id": map[string]any{"type": "integer"},
				},
			},
		},
		"hook_list": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"hooks": true}, nil
			},
		},
		"hook_add": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"url": params["url"]}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "url"},
				"properties": map[string]any{
					"project_id": map[string]any{"type": "integer"},
					"url":        map[string]any{"type": "string"},
				},
			},
		},
		"member_edit": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"member": "edited", "access_level": params["access_level"]}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "user_id", "access_level"},
				"properties": map[string]any{
					"project_id":   map[string]any{"type": "integer"},
					"user_id":      map[string]any{"type": "integer"},
					"access_level": map[string]any{"type": "integer"},
				},
			},
		},
		"member_add": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"member": "added", "access_level": params["access_level"]}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "user_id", "access_level"},
				"properties": map[string]any{
					"project_id":   map[string]any{"type": "integer"},
					"user_id":      map[string]any{"type": "integer"},
					"access_level": map[string]any{"type": "integer"},
				},
			},
		},
		"member_delete": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"member": "deleted"}, nil
			},
		},
		"delete": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"deleted": true, "confirm": params["confirm"]}, nil
			},
			Destructive: true,
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id"},
				"properties": map[string]any{
					"project_id": map[string]any{"type": "integer"},
				},
			},
		},
		"list": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"owned": params["owned"]}, nil
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"owned": map[string]any{"type": "boolean"},
				},
			},
		},
	},
	"gitlab_merge_request": {
		"list": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"state": params["state"], "author_username": params["author_username"]}, nil
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_id":      map[string]any{"type": "integer"},
					"state":           map[string]any{"type": "string"},
					"author_username": map[string]any{"type": "string"},
				},
			},
		},
		"approve": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"approved": true}, nil
			},
		},
		"merge": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"merged": true}, nil
			},
		},
		"time_estimate_set": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"time": "set"}, nil
			},
		},
		"spent_time_add": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"spent": "added", "summary": params["summary"], "note": params["note"]}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "merge_request_iid", "duration"},
				"properties": map[string]any{
					"project_id":        map[string]any{"type": "integer"},
					"merge_request_iid": map[string]any{"type": "integer"},
					"duration":          map[string]any{"type": "string"},
					"summary":           map[string]any{"type": "string"},
				},
			},
		},
		"emoji_mr_create": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return maps.Clone(params), nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "merge_request_iid", "name"},
				"properties": map[string]any{
					"project_id":        map[string]any{"type": "integer"},
					"merge_request_iid": map[string]any{"type": "integer"},
					"name":              map[string]any{"type": "string"},
				},
			},
		},
		"emoji_mr_delete": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"award_id": params["award_id"]}, nil
			},
			Destructive: true,
		},
	},
	"gitlab_issue": {
		"note_list": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"notes": true}, nil
			},
		},
		"spent_time_add": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return maps.Clone(params), nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "issue_iid", "duration"},
				"properties": map[string]any{
					"project_id": map[string]any{"type": "integer"},
					"issue_iid":  map[string]any{"type": "integer"},
					"duration":   map[string]any{"type": "string"},
					"summary":    map[string]any{"type": "string"},
				},
			},
		},
		"link_create": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"target_issue_iid": params["target_issue_iid"], "target_project_id": params["target_project_id"], "link_type": params["link_type"]}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "issue_iid", "target_project_id", "target_issue_iid"},
				"properties": map[string]any{
					"project_id":        map[string]any{"type": "integer"},
					"issue_iid":         map[string]any{"type": "integer"},
					"target_project_id": map[string]any{"type": "integer"},
					"target_issue_iid":  map[string]any{"type": "integer"},
					"link_type":         map[string]any{"type": "string"},
				},
			},
		},
		"update": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"state_event": params["state_event"]}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "issue_iid", "state_event"},
				"properties": map[string]any{
					"project_id":  map[string]any{"type": "integer"},
					"issue_iid":   map[string]any{"type": "integer"},
					"state_event": map[string]any{"type": "string"},
				},
			},
		},
	},
	"gitlab_ci_variable": {
		"create": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"key": params["key"]}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "key", "value"},
				"properties": map[string]any{
					"project_id": map[string]any{"type": "integer"},
					"key":        map[string]any{"type": "string"},
					"value":      map[string]any{"type": "string"},
				},
			},
		},
		"group_create": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"key": params["key"]}, nil
			},
		},
	},
	"gitlab_branch": {
		"get_protected": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"branch_name": params["branch_name"]}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "branch_name"},
				"properties": map[string]any{
					"project_id":  map[string]any{"type": "integer"},
					"branch_name": map[string]any{"type": "string"},
				},
			},
		},
		"protect": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{
					"push_access_level":  params["push_access_level"],
					"merge_access_level": params["merge_access_level"],
				}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "branch_name"},
				"properties": map[string]any{
					"project_id":         map[string]any{"type": "integer"},
					"branch_name":        map[string]any{"type": "string"},
					"push_access_level":  map[string]any{"type": "integer"},
					"merge_access_level": map[string]any{"type": "integer"},
					"allow_force_push":   map[string]any{"type": "boolean"},
				},
			},
		},
		"update_protected": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"allow_force_push": params["allow_force_push"]}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "branch_name"},
				"properties": map[string]any{
					"project_id":       map[string]any{"type": "integer"},
					"branch_name":      map[string]any{"type": "string"},
					"allow_force_push": map[string]any{"type": "boolean"},
				},
			},
		},
	},
	"gitlab_pipeline": {
		"schedule_create": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return params, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "description", "ref", "cron"},
				"properties": map[string]any{
					"project_id":  map[string]any{"type": "integer"},
					"description": map[string]any{"type": "string"},
					"ref":         map[string]any{"type": "string"},
					"cron":        map[string]any{"type": "string"},
					"active":      map[string]any{"type": "boolean"},
				},
			},
		},
		"schedule_create_variable": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return params, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "schedule_id", "key", "value"},
				"properties": map[string]any{
					"project_id":    map[string]any{"type": "integer"},
					"schedule_id":   map[string]any{"type": "integer"},
					"key":           map[string]any{"type": "string"},
					"value":         map[string]any{"type": "string"},
					"variable_type": map[string]any{"type": "string"},
				},
			},
		},
		"schedule_edit_variable": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return params, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "schedule_id", "key", "value"},
				"properties": map[string]any{
					"project_id":    map[string]any{"type": "integer"},
					"schedule_id":   map[string]any{"type": "integer"},
					"key":           map[string]any{"type": "string"},
					"value":         map[string]any{"type": "string"},
					"variable_type": map[string]any{"type": "string"},
				},
			},
		},
	},
	"gitlab_repository": {
		"file_get": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"action": "repository.file_get", "file_path": params["file_path"], "ref": params["ref"]}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "file_path", "ref"},
				"properties": map[string]any{
					"project_id": map[string]any{"type": "integer"},
					"file_path":  map[string]any{"type": "string"},
					"ref":        map[string]any{"type": "string"},
				},
			},
		},
	},
	"gitlab_access": {
		"deploy_key_add": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"deploy_key": "added"}, nil
			},
		},
		"deploy_key_delete": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"deploy_key_id": params["deploy_key_id"], "deleted": true}, nil
			},
			Destructive: true,
		},
		"deploy_key_get": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"deploy_key_id": params["deploy_key_id"]}, nil
			},
		},
		"deploy_key_update": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"deploy_key_id": params["deploy_key_id"], "updated": true}, nil
			},
		},
		"token_project_create": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"token": "created"}, nil
			},
		},
		"deploy_token_create_project": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"deploy_token": "created"}, nil
			},
		},
	},
	"gitlab_runner": {
		"update": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"paused": params["paused"]}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"runner_id", "paused"},
				"properties": map[string]any{
					"runner_id": map[string]any{"type": "integer"},
					"paused":    map[string]any{"type": "boolean"},
				},
			},
		},
	},
	"gitlab_group": {
		"group_label_update": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return params, nil
			},
		},
		"ldap_link_delete_for_provider": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"deleted": true}, nil
			},
		},
	},
	"gitlab_storage_move": {
		"schedule_project": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"destination_storage_name": params["destination_storage_name"]}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id"},
				"properties": map[string]any{
					"project_id":               map[string]any{"type": "integer"},
					"destination_storage_name": map[string]any{"type": "string"},
				},
			},
		},
	},
	"gitlab_mr_review": {
		"changes_get": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"changes": true}, nil
			},
		},
		"draft_note_publish_all": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"published": true}, nil
			},
		},
	},
	"gitlab_external_status_check": {
		"list_project": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"checks": true}, nil
			},
		},
	},
	"gitlab_package": {
		"list": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"packages": true}, nil
			},
		},
		"file_list": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"files": true}, nil
			},
		},
		"delete": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"deleted": true}, nil
			},
			Destructive: true,
		},
	},
	"gitlab_audit_event": {
		"list_group": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"events": true}, nil
			},
		},
	},
	"gitlab_job": {
		"list": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"jobs": true, "scope": params["scope"]}, nil
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_id":  map[string]any{"type": "integer"},
					"pipeline_id": map[string]any{"type": "integer"},
					"scope":       map[string]any{"type": "string"},
				},
			},
		},
		"token_scope_list_inbound": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"allowlist": true}, nil
			},
		},
	},
	"gitlab_release": {
		"list": {
			Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"releases": true}, nil
			},
		},
		"link_create": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"link": "created", "tag_name": params["tag_name"]}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "tag_name", "name", "url"},
				"properties": map[string]any{
					"project_id": map[string]any{"type": "integer"},
					"tag_name":   map[string]any{"type": "string"},
					"name":       map[string]any{"type": "string"},
					"url":        map[string]any{"type": "string"},
				},
			},
		},
	},
	"gitlab_feature_flags": {
		"feature_flag_create": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"version": params["version"]}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "name", "version"},
				"properties": map[string]any{
					"project_id": map[string]any{"type": "integer"},
					"name":       map[string]any{"type": "string"},
					"version":    map[string]any{"type": "string"},
				},
			},
		},
		"ff_user_list_list": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return params, nil
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_id": map[string]any{"type": "integer"},
					"page":       map[string]any{"type": "integer"},
					"per_page":   map[string]any{"type": "integer"},
				},
			},
		},
	},
	"gitlab_snippet": {
		"project_create": {
			Handler: func(_ context.Context, params map[string]any) (any, error) {
				return map[string]any{"files": params["files"]}, nil
			},
			InputSchema: map[string]any{
				"type":     "object",
				"required": []any{"project_id", "title"},
				"properties": map[string]any{
					"project_id": map[string]any{"type": "integer"},
					"title":      map[string]any{"type": "string"},
					"files": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"file_path": map[string]any{"type": "string"},
								"content":   map[string]any{"type": "string"},
							},
						},
					},
				},
			},
		},
	},
}

// textContent extracts text content from MCP result content for assertions.
func textContent(result *mcp.CallToolResult) string {
	if result == nil || len(result.Content) == 0 {
		return ""
	}
	text, _ := result.Content[0].(*mcp.TextContent)
	if text == nil {
		return ""
	}
	return text.Text
}

// TestRegistry_DefensiveBranches covers small validation and fallback branches
// in the dynamic registry dispatcher. These scenarios matter because the catalog
// action surface should return helpful tool errors for malformed calls instead
// of leaking empty or ambiguous execution attempts. The cases preserve coverage
// migrated from the former register_coverage_test.go file.
func TestRegistry_DefensiveBranches(t *testing.T) {
	registry := NewRegistry(testRoutes(t))

	t.Run("describe requires action", func(t *testing.T) {
		assertDescribeRequiresAction(t, registry)
	})

	t.Run("execute requires action", func(t *testing.T) {
		assertExecuteToolError(t, registry, ExecuteInput{}, false)
	})

	t.Run("execute unknown action without suggestions", func(t *testing.T) {
		assertExecuteToolError(t, registry, ExecuteInput{Action: "zzzz"}, true)
	})

	t.Run("execute initializes nil params", func(t *testing.T) {
		assertExecuteInitializesNilParams(t, registry)
	})
}

// TestRegistry_AllActionsReadOnly verifies AllActionsReadOnly's three
// branches: a nil receiver (used defensively wherever a registry might not
// have been built yet) counts as read-only since it can dispatch nothing;
// an empty registry counts as read-only for the same reason; and a
// registry is read-only only when every entry is, so one mutating entry
// among otherwise-read-only ones flips the result to false. This value
// feeds the gitlab_execute_action tool's ReadOnlyHint/DestructiveHint
// annotations (addExecuteActionTool), so a wrong answer here would
// mislabel the tool's safety annotations to MCP clients.
func TestRegistry_AllActionsReadOnly(t *testing.T) {
	t.Run("nil registry", func(t *testing.T) {
		var registry *Registry
		if !registry.AllActionsReadOnly() {
			t.Fatal("AllActionsReadOnly() on nil registry = false, want true")
		}
	})

	t.Run("empty registry", func(t *testing.T) {
		registry := &Registry{}
		if !registry.AllActionsReadOnly() {
			t.Fatal("AllActionsReadOnly() on empty registry = false, want true")
		}
	})

	t.Run("all entries read-only", func(t *testing.T) {
		registry := &Registry{entries: []actionEntry{{ID: "a.get", ReadOnly: true}, {ID: "a.list", ReadOnly: true}}}
		if !registry.AllActionsReadOnly() {
			t.Fatal("AllActionsReadOnly() with all read-only entries = false, want true")
		}
	})

	t.Run("one mutating entry flips result to false", func(t *testing.T) {
		registry := &Registry{entries: []actionEntry{{ID: "a.get", ReadOnly: true}, {ID: "a.delete", ReadOnly: false}}}
		if registry.AllActionsReadOnly() {
			t.Fatal("AllActionsReadOnly() with a mutating entry = true, want false")
		}
	})
}

// TestRegisterCatalogFindExecuteTools_AnnotatesExecuteFromWhatItCanReach
// verifies that the execute tool's annotations follow the catalog it was
// registered with: read-only and non-destructive when every action it can
// dispatch is a read, and the reverse when one of them can mutate.
//
// This is what keeps a client that prunes by ReadOnlyHint from dropping the
// only way to run the reads a narrowed credential is still entitled to, so the
// annotation has to be derived rather than fixed.
func TestRegisterCatalogFindExecuteTools_AnnotatesExecuteFromWhatItCanReach(t *testing.T) {
	cases := []struct {
		name          string
		updateIsARead bool
	}{
		{name: "every action is a read", updateIsARead: true},
		{name: "one action can mutate", updateIsARead: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			group := actioncatalog.NewGroup(actioncatalog.GroupOptions{ToolName: "gitlab_project"})
			noopRoute := toolutil.ActionRoute{Handler: func(_ context.Context, _ map[string]any) (any, error) {
				return map[string]any{"ok": true}, nil
			}}
			group.SetAction(actioncatalog.Action{Name: "get", ReadOnly: true, Route: noopRoute})
			group.SetAction(actioncatalog.Action{Name: "update", ReadOnly: tc.updateIsARead, Route: noopRoute})
			catalog := actioncatalog.NewCatalog()
			if err := catalog.AddGroup(group); err != nil {
				t.Fatalf("AddGroup() error = %v", err)
			}

			server := mcp.NewServer(&mcp.Implementation{Name: "dynamic-test", Version: "0"}, nil)
			RegisterCatalogFindExecuteTools(server, catalog)
			executeTool := listedTool(t, listDynamicTools(t, server), executeActionToolName)

			if executeTool.Annotations == nil {
				t.Fatalf("gitlab_execute_action annotations = nil, want derived annotations")
			}
			if executeTool.Annotations.ReadOnlyHint != tc.updateIsARead {
				t.Errorf("gitlab_execute_action ReadOnlyHint = %t, want %t", executeTool.Annotations.ReadOnlyHint, tc.updateIsARead)
			}
			if executeTool.Annotations.DestructiveHint == nil {
				t.Fatalf("gitlab_execute_action DestructiveHint = nil, want the negation of the read-only hint")
			}
			if *executeTool.Annotations.DestructiveHint == tc.updateIsARead {
				t.Errorf("gitlab_execute_action DestructiveHint = %t, want %t", *executeTool.Annotations.DestructiveHint, !tc.updateIsARead)
			}
		})
	}
}

// TestRegisterCatalogFindExecuteTools_ListsReadAnnotationsAndIcons verifies
// the listing metadata the two tools carry beyond the execute hints the test
// above derives: find is served with the shared read annotations, execute is
// open-world, and each shows its own icon. A client decides whether to ask
// before calling a tool from these hints, so a find that lost its read-only
// hint would prompt for the one tool that touches nothing.
func TestRegisterCatalogFindExecuteTools_ListsReadAnnotationsAndIcons(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "dynamic-test", Version: "0"}, nil)
	RegisterCatalogFindExecuteTools(server, actioncatalog.FromActionMaps(testRoutes(t)))
	tools := listDynamicTools(t, server)

	findTool := listedTool(t, tools, findToolName)
	if got := findTool.Annotations; got == nil || !got.ReadOnlyHint || !got.IdempotentHint ||
		got.DestructiveHint == nil || *got.DestructiveHint || got.OpenWorldHint == nil || !*got.OpenWorldHint {
		t.Errorf("gitlab_find_action annotations = %+v, want the shared read annotations", got)
	}
	if len(findTool.Icons) != len(toolutil.IconSearch) || findTool.Icons[0].Source != toolutil.IconSearch[0].Source {
		t.Errorf("gitlab_find_action icons = %+v, want the search icon set", findTool.Icons)
	}

	executeTool := listedTool(t, tools, executeActionToolName)
	if got := executeTool.Annotations; got == nil || got.OpenWorldHint == nil || !*got.OpenWorldHint {
		t.Errorf("gitlab_execute_action annotations = %+v, want an open-world hint", got)
	}
	if len(executeTool.Icons) != len(toolutil.IconServer) || executeTool.Icons[0].Source != toolutil.IconServer[0].Source {
		t.Errorf("gitlab_execute_action icons = %+v, want the server icon set", executeTool.Icons)
	}
}

// listDynamicTools connects an in-memory client to server and returns what
// tools/list answers, which is the surface a real client sees.
func listDynamicTools(t *testing.T, server *mcp.Server) []*mcp.Tool {
	t.Helper()
	st, ct := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "dynamic-client", Version: "0"}, nil)
	session, err := client.Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })

	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	return tools.Tools
}

func assertDescribeRequiresAction(t *testing.T, registry *Registry) {
	t.Helper()
	result, output, err := registry.Describe(t.Context(), nil, DescribeInput{})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("Describe() result = %+v, want tool error", result)
	}
	if output.Count != 0 || len(output.Actions) != 0 {
		t.Fatalf("Describe() output = %+v, want empty output", output)
	}
}

func assertExecuteToolError(t *testing.T, registry *Registry, input ExecuteInput, rejectSuggestions bool) {
	t.Helper()
	result, output, err := registry.Execute(t.Context(), nil, input)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("Execute() result = %+v, want tool error", result)
	}
	if output != nil {
		t.Fatalf("Execute() output = %+v, want nil", output)
	}
	if rejectSuggestions && strings.Contains(textContent(result), "Did you mean") {
		t.Fatalf("Execute() error text = %q, want no suggestions", textContent(result))
	}
}

func assertExecuteInitializesNilParams(t *testing.T, registry *Registry) {
	t.Helper()
	result, output, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "project.hook_list"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("Execute() result = %+v, want non-error", result)
	}
	data, ok := output.(map[string]any)
	if !ok {
		t.Fatalf("Execute() output type = %T, want map[string]any", output)
	}
	if data["hooks"] != true {
		t.Fatalf("Execute() output = %+v, want hooks=true", data)
	}
}

// TestRegistry_HelperCoverage validates deterministic helper behavior used by
// search ranking, examples, confirmations, and Markdown formatting. The cases
// target defensive branches that are easy to regress while refactoring the low
// token dynamic action surface.
// TestRegistry_ActionTagHints verifies the tag derivation helpers: schema
// property names contribute their hint words, and protected-environment
// and member-role actions carry their domain phrases.
func TestRegistry_ActionTagHints(t *testing.T) {
	t.Run("action tags include schema property hints", func(t *testing.T) {
		schema := map[string]any{"properties": map[string]any{
			"state_event": map[string]any{},
			"ref":         map[string]any{},
			"file_path":   map[string]any{},
			"url":         map[string]any{},
		}}
		got := actionTags("repository.file_create", "repository", "file_create", schema)
		for _, want := range []string{"repository file", "path", "url", "close"} {
			t.Run(want, func(t *testing.T) {
				if !stringInSlice(got, want) {
					t.Fatalf("actionTags() = %v, want %q", got, want)
				}
			})
		}
	})

	// A ref parameter used to tag its action with branch, tag and commit, at
	// the weight of a tag, which is above the weight of the action's own
	// domain. Every action taking a ref then claimed those three resources as
	// strongly as their own domains did: "list branch" tied branch.list with
	// pipeline.list, "list tags" put pipeline.list first and "list commit"
	// ranked it over repository.commit_list (issue 1121). A ref tags
	// nothing now: a required one names the point its action starts from
	// through refResourceMatch, a step below the action's own domain, and an
	// optional one names nothing at all.
	t.Run("a ref parameter names no resource", func(t *testing.T) {
		schema := map[string]any{"properties": map[string]any{"ref": map[string]any{}}}
		got := actionTags("pipeline.list", "pipeline", "list", schema)
		for _, resource := range []string{"branch", "tag", "commit"} {
			t.Run(resource, func(t *testing.T) {
				if stringInSlice(got, resource) {
					t.Errorf("actionTags(pipeline.list with ref) = %v, want no %q", got, resource)
				}
			})
		}
	})

	t.Run("action tags include protected environment and member role hints", func(t *testing.T) {
		protected := actionTags("group.protected_environment_create", "group", "protected_environment_create", nil)
		if !stringInSlice(protected, "protected environment") {
			t.Fatalf("actionTags(protected environment) = %v, want protected environment", protected)
		}
		memberRole := actionTags("member_role.create", "member_role", "create", nil)
		if !stringInSlice(memberRole, "member role") {
			t.Fatalf("actionTags(member role) = %v, want member role", memberRole)
		}
	})
}

// TestMarkRefResources_MarksABranchTagOrCommitOfAQueryThatSaysWhatToDo
// verifies which terms name the point an action with a required ref starts
// from: a branch, a tag or a commit, in a query with a verb of any intent, and
// nothing in a query with no verb, which names what it is about rather than
// where to start. A ref itself and a sha are no resource of the three.
func TestMarkRefResources_MarksABranchTagOrCommitOfAQueryThatSaysWhatToDo(t *testing.T) {
	cases := []struct {
		name  string
		query string
		want  []bool
	}{
		{name: "a write naming a branch and a commit", query: "create branch from commit", want: []bool{false, true, true}},
		{name: "a read naming a tag", query: "show file at tag", want: []bool{false, false, true}},
		{name: "a workflow verb naming a branch", query: "run pipeline on branch", want: []bool{false, false, true}},
		{name: "a destructive verb naming a branch", query: "delete branch", want: []bool{false, true}},
		{name: "no verb", query: "pipeline for branch", want: []bool{false, false}},
		{name: "a ref and a sha", query: "get file at ref sha", want: []bool{false, false, false, false}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			terms := normalizeSearchTerms(tc.query)
			markRefResources(terms)
			got := make([]bool, 0, len(terms))
			for _, term := range terms {
				got = append(got, term.RefResource)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("markRefResources(%q) marked %v, want %v", tc.query, got, tc.want)
			}
		})
	}
}

// TestRefResourceMatch_ScoresAWordOfADomainOnARequiredRefOnly verifies what a
// marked term scores against an action: a word of a domain where the action
// requires a ref, a step lower when the query writes the word in the plural,
// and nothing where the ref is optional, where the action has none, or where
// the term names no ref resource.
func TestRefResourceMatch_ScoresAWordOfADomainOnARequiredRefOnly(t *testing.T) {
	required := searchDocument{RequiredParams: []string{"branch", "ref"}}
	optional := searchDocument{RequiredParams: []string{"project_id"}, OptionalParams: []string{"ref"}}
	marked := searchTerm{Raw: "commit", Alternatives: []string{"commit"}, RefResource: true}
	plural := searchTerm{Raw: "commits", Alternatives: []string{"commits"}, Singular: "commit", RefResource: true}
	unmarked := searchTerm{Raw: "commit", Alternatives: []string{"commit"}}

	cases := []struct {
		name     string
		document searchDocument
		term     searchTerm
		want     int
	}{
		{name: "a required ref", document: required, term: marked, want: scoreRefResource},
		{name: "a required ref named in the plural", document: required, term: plural, want: scoreRefResourcePlural},
		{name: "an optional ref", document: optional, term: marked},
		{name: "no ref", document: searchDocument{}, term: marked},
		{name: "a term naming no ref resource", document: required, term: unmarked},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := refResourceMatch(tc.document, tc.term); got != tc.want {
				t.Errorf("refResourceMatch() = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestSearch_RequiredRef_NamesThePointItsActionStartsFrom pins, against the
// real catalog, what a required ref claims now that no ref tags its action.
//
// "create branch from commit" names branch.create twice, as what it creates
// and as the point it creates it from, and has to answer it with high
// confidence. With no claim at all repository.commit_create, which takes the
// branch to commit to, answered it with confidence instead; with the ref tags
// pipeline.create and tag.create came within ten points, because a tag
// scored a commit as high as their own domains. "create tag from commit" is
// the same shape for tag.create, which release.create tied on the parent, and
// "create branches from commits" the same shape in the plural, where branches
// reaches the branch domain only through its singular, so the ref claims of
// the plurals have to score a step lower as well. A query with no verb names
// what it is about, so "pipeline for branch" must not make the action that
// creates a pipeline its answer.
func TestSearch_RequiredRef_NamesThePointItsActionStartsFrom(t *testing.T) {
	registry := realCatalogRegistry(t)
	search := func(t *testing.T, query string) SearchOutput {
		t.Helper()
		_, output, err := registry.Search(t.Context(), nil, SearchInput{Query: query, Limit: 5})
		if err != nil {
			t.Fatalf("Search(%q) error = %v", query, err)
		}
		if output.Count == 0 {
			t.Fatalf("Search(%q) returned no matches", query)
		}
		return output
	}

	for _, tc := range []struct{ query, wantTop string }{
		{query: "create branch from commit", wantTop: "branch.create"},
		{query: "create a branch from a commit", wantTop: "branch.create"},
		{query: "new branch from commit", wantTop: "branch.create"},
		{query: "create tag from commit", wantTop: "tag.create"},
		{query: "create branches from commits", wantTop: "branch.create"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			output := search(t, tc.query)
			if top := output.Results[0]; top.ID != tc.wantTop || top.LowConfidence {
				t.Errorf("Search(%q) top = %s (low confidence %v), want %s with high confidence; results = %+v", tc.query, top.ID, top.LowConfidence, tc.wantTop, output.Results)
			}
		})
	}
	t.Run("a query with no verb", func(t *testing.T) {
		output := search(t, "pipeline for branch")
		if top := output.Results[0]; top.ID == "pipeline.create" {
			t.Errorf("Search(%q) top = pipeline.create, want no action that creates a pipeline first; results = %+v", "pipeline for branch", output.Results)
		}
	})
}

// TestRegistry_HelperCoverage verifies the small helpers the registry leans
// on: a nil annotation base yields an empty annotation value, dedupeStrings
// trims, lowercases and drops repeats, normalizedLimit clamps both ends, and
// the suggestion, scoring and segmented-search entry points answer nothing for
// an empty or too-short query rather than failing.
func TestRegistry_HelperCoverage(t *testing.T) {
	t.Run("annotations with nil base", func(t *testing.T) {
		got := copyAnnotations(nil)
		if got == nil {
			t.Fatal("copyAnnotations(nil) = nil, want zero-value annotations")
		}
		if got.Title != "" {
			t.Fatalf("copyAnnotations(nil).Title = %q, want empty", got.Title)
		}
	})

	t.Run("dedupe strings trims empty and duplicates", func(t *testing.T) {
		got := dedupeStrings([]string{" Project ", "", "project", "Issue"})
		want := []string{"project", "issue"}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("dedupeStrings() = %v, want %v", got, want)
		}
	})

	t.Run("normalized limit clamps low and high values", func(t *testing.T) {
		if got := normalizedLimit(0); got != defaultLimit {
			t.Fatalf("normalizedLimit(0) = %d, want %d", got, defaultLimit)
		}
		if got := normalizedLimit(maxLimit + 1); got != maxLimit {
			t.Fatalf("normalizedLimit(max+1) = %d, want %d", got, maxLimit)
		}
	})

	t.Run("suggest action ids returns nil for empty terms", func(t *testing.T) {
		registry := NewRegistry(testRoutes(t))
		if got := registry.suggestActionIDs("   ", 5); got != nil {
			t.Fatalf("suggestActionIDs(empty) = %v, want nil", got)
		}
	})

	t.Run("score entry rejects empty terms", func(t *testing.T) {
		if got := scoreEntry(actionEntry{ID: "project.get"}, nil); got != 0 {
			t.Fatalf("scoreEntry(empty terms) = %d, want 0", got)
		}
	})

	t.Run("segmented search ignores short queries", func(t *testing.T) {
		registry := NewRegistry(testRoutes(t))
		got, err := registry.segmentedSearchMatchesWithScorer(t.Context(), normalizeSearchTerms("project get"), defaultLimit, scoreEntryWithoutExplanation)
		if err != nil {
			t.Fatalf("segmentedSearchMatchesWithScorer(short query) error = %v", err)
		}
		if got != nil {
			t.Fatalf("segmentedSearchMatchesWithScorer(short query) = %v, want nil", got)
		}
	})
}

// TestScoreSearch_Alternative covers every ranking branch in the exact search
// scorer. This keeps the weighting contract explicit while fuzzy fallback stays
// isolated to only zero-result searches.
func TestScoreSearch_Alternative(t *testing.T) {
	base := actionEntry{
		ID:         "project.delete",
		Domain:     "project",
		Action:     "delete",
		Aliases:    []string{"project.destroy"},
		Tags:       []string{"danger"},
		SearchText: "project delete owner",
	}

	tests := []struct {
		name        string
		entry       actionEntry
		raw         string
		alternative string
		want        int
	}{
		{name: "canonical id", entry: base, raw: "project.delete", alternative: "project.delete", want: 120},
		{name: "alias", entry: base, raw: "project.destroy", alternative: "project.destroy", want: 100},
		{name: "tag", entry: base, raw: "danger", alternative: "danger", want: 90},
		{name: "action", entry: base, raw: "delete", alternative: "delete", want: 80},
		{name: "domain", entry: base, raw: "project", alternative: "project", want: scoreDomainActionExact},
		{name: "action word", entry: actionEntry{ID: "x.y", Domain: "x", Action: "file_get"}, raw: "file", alternative: "file", want: scoreDomainActionWord},
		{name: "domain word", entry: actionEntry{ID: "x.y", Domain: "merge_request", Action: "y"}, raw: "merge", alternative: "merge", want: scoreDomainActionWord},
		{name: "id contains", entry: base, raw: "ject.del", alternative: "ject.del", want: 55},
		{name: "domain contains", entry: actionEntry{ID: "x.y", Domain: "project", Action: "remove"}, raw: "proj", alternative: "proj", want: 45},
		{name: "action contains", entry: actionEntry{ID: "x.y", Domain: "x", Action: "remove"}, raw: "remo", alternative: "remo", want: scoreDomainActionContains},
		{name: "raw search text", entry: actionEntry{ID: "x.y", Domain: "x", Action: "y", SearchText: "owner filter"}, raw: "owner", alternative: "owner", want: 25},
		{name: "synonym search text", entry: actionEntry{ID: "x.y", Domain: "x", Action: "y", SearchText: "owner filter"}, raw: "owned", alternative: "owner", want: 18},
		{name: "no match", entry: base, raw: "missing", alternative: "missing", want: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := scoreSearchAlternative(tt.entry, tt.raw, tt.alternative)
			if got != tt.want {
				t.Fatalf("scoreSearchAlternative() = %d, want %d", got, tt.want)
			}
		})
	}
}

// TestScoreSearchAlternative_WeightOrdering documents the intended precedence
// between exact metadata fields so future tuning can change weights deliberately.
func TestScoreSearchAlternative_WeightOrdering(t *testing.T) {
	entry := actionEntry{
		ID:         "project.delete",
		Domain:     "project",
		Action:     "delete",
		Aliases:    []string{"project.destroy"},
		Tags:       []string{"danger"},
		SearchText: "project delete owner",
	}

	scores := []int{
		scoreSearchAlternative(entry, "project.delete", "project.delete"),
		scoreSearchAlternative(entry, "project.destroy", "project.destroy"),
		scoreSearchAlternative(entry, "danger", "danger"),
		scoreSearchAlternative(entry, "delete", "delete"),
		scoreSearchAlternative(entry, "owner", "owner"),
	}
	for index := 1; index < len(scores); index++ {
		if scores[index-1] <= scores[index] {
			t.Fatalf("scores = %v, want strictly descending precedence", scores)
		}
	}
}

// TestScoreSearchAlternative_ReturnsReason verifies that a match made through
// a synonym scores, and that its reason names the field, the original query
// term and the synonym it matched under, rather than only the score.
func TestScoreSearchAlternative_ReturnsReason(t *testing.T) {
	entry := actionEntry{
		ID:         "issue.list",
		Domain:     "issue",
		Action:     "list",
		SearchText: "issue list author_username",
	}

	score, reason := scoreSearchAlternativeWithReason(entry, "author", "author_username")
	if score == 0 {
		t.Fatal("scoreSearchAlternativeWithReason() score = 0, want match")
	}
	if reason.Field == "" || reason.QueryTerm == "" || reason.MatchedValue == "" {
		t.Fatalf("reason = %+v, want non-empty field, query term, and matched value", reason)
	}
	if reason.QueryTerm != "author" || reason.Alternative != "author_username" {
		t.Fatalf("reason = %+v, want original term and synonym alternative", reason)
	}
}

// TestScoreSearchAlternative_SchemaParamWeights verifies schema-aware ranking
// prefers required params over optional params while still considering enum and
// description values as weak repair signals.
func TestScoreSearchAlternative_SchemaParamWeights(t *testing.T) {
	document := searchDocument{
		CanonicalID:    "issue.list",
		Domain:         "issue",
		Action:         "list",
		RequiredParams: []string{"project_id"},
		OptionalParams: []string{"state"},
		SchemaEnums:    []string{"opened"},
		SchemaDescTerms: []string{
			"filter issues by assignee username",
		},
		FlatText: "issue list project_id state opened filter issues by assignee username",
	}
	entry := actionEntry{ID: "issue.list", Domain: "issue", Action: "list", Document: document}

	required := scoreSearchAlternative(entry, "project_id", "project_id")
	optional := scoreSearchAlternative(entry, "state", "state")
	enumValue := scoreSearchAlternative(entry, "opened", "opened")
	description := scoreSearchAlternative(entry, "assignee", "assignee")

	if required <= enumValue || enumValue <= optional || optional <= description {
		t.Fatalf("scores required=%d enum=%d optional=%d description=%d, want required > enum > optional > description", required, enumValue, optional, description)
	}
}

// TestComputeConfidence_Thresholds documents the current high-confidence gates:
// score must be at least 80 and the top-result margin must be at least 15. The
// margin the explanation publishes is asserted too, since it is what a reader
// of a low-confidence verdict checks it against: the gap to the runner-up, or
// the whole score when there is no runner-up.
func TestComputeConfidence_Thresholds(t *testing.T) {
	tests := []struct {
		name       string
		matches    []scoredActionEntry
		wantLow    bool
		wantMargin int
	}{
		{
			name: "high confidence at thresholds",
			matches: []scoredActionEntry{
				{score: minimumHighConfidenceScore},
				{score: minimumHighConfidenceScore - minimumHighConfidenceMargin},
			},
			wantMargin: minimumHighConfidenceMargin,
		},
		{
			name: "low score",
			matches: []scoredActionEntry{
				{score: minimumHighConfidenceScore - 1},
			},
			wantLow:    true,
			wantMargin: minimumHighConfidenceScore - 1,
		},
		{
			name: "close margin",
			matches: []scoredActionEntry{
				{score: 100},
				{score: 100 - minimumHighConfidenceMargin + 1},
			},
			wantLow:    true,
			wantMargin: minimumHighConfidenceMargin - 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := computeConfidence(tt.matches)
			if got[0].lowConfidence != tt.wantLow {
				t.Fatalf("lowConfidence = %t, want %t", got[0].lowConfidence, tt.wantLow)
			}
			if got[0].explanation.LowConfidence != tt.wantLow {
				t.Fatalf("explanation.LowConfidence = %t, want %t", got[0].explanation.LowConfidence, tt.wantLow)
			}
			if got[0].explanation.MarginToNext != tt.wantMargin {
				t.Errorf("explanation.MarginToNext = %d, want %d", got[0].explanation.MarginToNext, tt.wantMargin)
			}
		})
	}
}

// TestMergeBestMatches_KeepsTheFirstGroupOnATie verifies which of two matches
// for one action survives the merge when both carry the same score.
//
// The groups arrive in a fixed order: the lexical pass first, then the fuzzy
// recovery, then the segmented windows. A tie therefore has a right answer,
// the lexical match, whose explanation says the query matched the action as
// written rather than at an edit distance; letting a later group overwrite an
// equal score would hand the caller a fuzzy explanation for a match that was
// never a typo.
func TestMergeBestMatches_KeepsTheFirstGroupOnATie(t *testing.T) {
	lexical := []scoredActionEntry{{
		entry:       actionEntry{ID: "project.get"},
		score:       100,
		explanation: ScoringExplanation{TotalScore: 100, Reasons: []MatchReason{{Field: searchFieldCanonicalID}}},
	}}
	fuzzy := []scoredActionEntry{{
		entry:       actionEntry{ID: "project.get"},
		score:       100,
		explanation: ScoringExplanation{TotalScore: 100, Reasons: []MatchReason{{Field: searchFieldFuzzyToken, Fuzzy: true}}},
	}}

	merged := mergeBestMatches(lexical, fuzzy)
	if len(merged) != 1 {
		t.Fatalf("mergeBestMatches() = %+v, want one match per action ID", merged)
	}
	if merged[0].explanation.Reasons[0].Field != searchFieldCanonicalID {
		t.Fatalf("merged reason field = %q, want the first group's %q on a tie", merged[0].explanation.Reasons[0].Field, searchFieldCanonicalID)
	}

	better := []scoredActionEntry{{entry: actionEntry{ID: "project.get"}, score: 101, explanation: ScoringExplanation{TotalScore: 101}}}
	if withBetter := mergeBestMatches(lexical, better); withBetter[0].score != 101 {
		t.Fatalf("mergeBestMatches() score = %d, want the higher-scoring later group to win", withBetter[0].score)
	}
}

// TestSearchRuntimeMetrics_RecordQualitySignals verifies that three searches
// through the registry, one matching nothing, one misspelled and one on an
// ambiguous alias, leave a snapshot counting three searches with the
// zero-result, fuzzy, ambiguous and low-confidence signals each raised, and
// that a negative suppression count moves nothing.
func TestSearchRuntimeMetrics_RecordQualitySignals(t *testing.T) {
	ResetSearchRuntimeMetrics()
	t.Cleanup(ResetSearchRuntimeMetrics)
	registry := newRegistry(testRoutes(t), []actionAlias{
		{Alias: "danger.delete", Canonical: "project.delete"},
		{Alias: "danger.delete", Canonical: "package.delete"},
	})

	// sequential: three searches accumulating into one metrics snapshot.
	for _, query := range []string{"zzzzzzzz", "merje requesy", "danger.delete"} {
		if _, err := registry.searchMatches(t.Context(), query, 5, false); err != nil {
			t.Fatalf("searchMatches(%q) error = %v", query, err)
		}
	}

	metrics := SearchRuntimeMetricsSnapshot()
	if metrics.Searches != 3 {
		t.Fatalf("Searches = %d, want 3", metrics.Searches)
	}
	if metrics.ZeroResultSearches == 0 {
		t.Fatalf("metrics = %+v, want zero-result search recorded", metrics)
	}
	if metrics.FuzzyFallbackSearches == 0 {
		t.Fatalf("metrics = %+v, want fuzzy fallback recorded", metrics)
	}
	if metrics.AmbiguousAliasQueries == 0 {
		t.Fatalf("metrics = %+v, want ambiguous alias query recorded", metrics)
	}
	if metrics.LowConfidenceSearches == 0 {
		t.Fatalf("metrics = %+v, want low-confidence search recorded", metrics)
	}
	destructiveSuppressions := metrics.DestructiveFuzzySuppressions
	recordSearchRuntimeMetrics(1, false, false, false, -1)
	if got := SearchRuntimeMetricsSnapshot().DestructiveFuzzySuppressions; got != destructiveSuppressions {
		t.Fatalf("DestructiveFuzzySuppressions after negative input = %d, want %d", got, destructiveSuppressions)
	}
}

// TestSearchMatches_RecordsAQualitySignalOnlyForTheSearchThatShowsIt counts the
// fuzzy-fallback and ambiguous-alias signals one search at a time.
//
// These counters are read to decide whether the catalog's wording is working,
// so a signal that fires on every search says nothing at all. The two searches
// that must not raise the fuzzy counter are the interesting ones: a query that
// matched exactly never runs the fuzzy pass, and a query that ran it and
// recovered nothing ran it for nothing. A snapshot taken over several searches
// cannot tell either apart from a recovery, which is why each search here gets
// its own.
func TestSearchMatches_RecordsAQualitySignalOnlyForTheSearchThatShowsIt(t *testing.T) {
	registry := newRegistry(testRoutes(t), []actionAlias{
		{Alias: "danger.delete", Canonical: "project.delete"},
		{Alias: "danger.delete", Canonical: "package.delete"},
	})

	cases := []struct {
		name          string
		query         string
		wantFuzzy     uint64
		wantAmbiguous uint64
	}{
		{name: "a canonical ID matches outright", query: "project.get"},
		{name: "a typo the fuzzy pass recovers", query: "merje requesy", wantFuzzy: 1},
		{name: "a query the fuzzy pass recovers nothing for", query: "zzzzzzzz"},
		{name: "an alias two actions claim", query: "danger.delete", wantFuzzy: 1, wantAmbiguous: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ResetSearchRuntimeMetrics()
			t.Cleanup(ResetSearchRuntimeMetrics)

			if _, err := registry.searchMatches(t.Context(), tc.query, defaultLimit, false); err != nil {
				t.Fatalf("searchMatches(%q) error = %v", tc.query, err)
			}

			metrics := SearchRuntimeMetricsSnapshot()
			if metrics.FuzzyFallbackSearches != tc.wantFuzzy {
				t.Errorf("FuzzyFallbackSearches = %d, want %d", metrics.FuzzyFallbackSearches, tc.wantFuzzy)
			}
			if metrics.AmbiguousAliasQueries != tc.wantAmbiguous {
				t.Errorf("AmbiguousAliasQueries = %d, want %d", metrics.AmbiguousAliasQueries, tc.wantAmbiguous)
			}
		})
	}
}

// TestSearchMatches_CountsTheFuzzyMatchesItSuppressedNotTheOnesItSaw verifies
// the destructive-suppression counter reports what the safety filter removed.
//
// The counter is the only record that fuzzy recovery reached a destructive
// action and was stopped, and it is read against the number of searches to
// judge whether the filter is too eager. Counting the matches the pass produced
// instead of the ones it dropped would inflate it by everything the filter
// allowed through, which is most of them.
func TestSearchMatches_CountsTheFuzzyMatchesItSuppressedNotTheOnesItSaw(t *testing.T) {
	registry := NewRegistry(testRoutes(t))
	const query = "delet projekt"
	terms := normalizeSearchTerms(query)

	fuzzy, err := registry.scoredMatches(t.Context(), terms, fuzzyScoreEntryWithoutExplanation)
	if err != nil {
		t.Fatalf("scoredMatches(fuzzy) error = %v", err)
	}
	kept := filterUnsafeFuzzyMatches(terms, fuzzy)
	if len(fuzzy) <= len(kept) || len(kept) == 0 {
		t.Fatalf("fuzzy pass for %q produced %d matches and kept %d, want some suppressed and some kept so the two counts differ", query, len(fuzzy), len(kept))
	}
	want := uint64(len(fuzzy)) - uint64(len(kept))

	ResetSearchRuntimeMetrics()
	t.Cleanup(ResetSearchRuntimeMetrics)
	if _, searchErr := registry.searchMatches(t.Context(), query, defaultLimit, false); searchErr != nil {
		t.Fatalf("searchMatches(%q) error = %v", query, searchErr)
	}

	if got := SearchRuntimeMetricsSnapshot().DestructiveFuzzySuppressions; got != want {
		t.Fatalf("DestructiveFuzzySuppressions = %d, want %d (%d fuzzy matches less the %d kept)", got, want, len(fuzzy), len(kept))
	}
}

// TestRegistryMetrics_SummarizesRegistryAndIndex verifies that registry metrics
// report action, index, alias, and ambiguity counts. The fixture includes a
// deprecated alias and an ambiguous alias to catch mapping-count regressions.
func TestRegistryMetrics_SummarizesRegistryAndIndex(t *testing.T) {
	registry := newRegistry(testRoutes(t), []actionAlias{
		{Alias: "project.lookup", Canonical: "project.get"},
		{Alias: "project.compat", Canonical: "project.get", Source: aliasSourceDeprecated},
		{Alias: "danger.delete", Canonical: "project.delete"},
		{Alias: "danger.delete", Canonical: "package.delete"},
	})

	metrics := registry.Metrics()
	if metrics.ActionCount != len(registry.entries) {
		t.Fatalf("ActionCount = %d, want %d", metrics.ActionCount, len(registry.entries))
	}
	if metrics.IndexTokenCount == 0 || metrics.IndexPostingCount == 0 {
		t.Fatalf("metrics = %+v, want populated search index metrics", metrics)
	}
	if metrics.AliasCount != 4 || metrics.SearchableAliasCount != 2 || metrics.UnsearchableAliasCount != 1 || metrics.AmbiguousAliasCount != 1 {
		t.Fatalf("metrics = %+v, want alias count 4, searchable names 2, unsearchable mappings 1, ambiguous aliases 1", metrics)
	}
}

// TestExplanationSummary_FallbacksAndEscaping verifies that scoring summaries
// fall back to stable placeholders and escape table-breaking characters. It
// covers nil, empty, fuzzy, and query-term fallback explanations.
func TestExplanationSummary_FallbacksAndEscaping(t *testing.T) {
	if got := explanationSummary(nil); got != "-" {
		t.Fatalf("explanationSummary(nil) = %q, want dash", got)
	}
	if got := explanationSummary(&ScoringExplanation{}); got != "-" {
		t.Fatalf("explanationSummary(empty) = %q, want dash", got)
	}

	summary := explanationSummary(&ScoringExplanation{Reasons: []MatchReason{{
		Field:       searchFieldFuzzyToken,
		QueryTerm:   "project|delete\nnow",
		Alternative: "project.delete",
		Fuzzy:       true,
	}}})
	if !strings.Contains(summary, "fuzzy-matched") || strings.Contains(summary, "|") || strings.Contains(summary, "\n") {
		t.Fatalf("explanationSummary(fuzzy) = %q, want escaped single-line fuzzy summary", summary)
	}

	queryFallback := explanationSummary(&ScoringExplanation{Reasons: []MatchReason{{Field: searchFieldAlias, QueryTerm: "project.get"}}})
	if !strings.Contains(queryFallback, "project.get") {
		t.Fatalf("explanationSummary(query fallback) = %q, want query term", queryFallback)
	}
}

// TestDynamicParamValidation_DefensiveBranches verifies defensive helpers for
// dynamic parameter normalization and unknown-parameter detection. It covers nil
// schemas, alternative required groups, confirm bypasses, and nearest-name hints.
func TestDynamicParamValidation_DefensiveBranches(t *testing.T) {
	if got := normalizeActionScopedParams("job.list", map[string]any{"status": "failed"}, schemaWithProperties("scope")); got["scope"] != "failed" {
		t.Fatalf("normalizeActionScopedParams() = %#v, want scope alias", got)
	}
	if got := unknownDynamicParamNames(nil, []string{"project_id"}); got != nil {
		t.Fatalf("unknownDynamicParamNames(nil) = %v, want nil", got)
	}
	if got := unknownDynamicParamNames(map[string]any{"confirm": true}, []string{"project_id"}); len(got) != 0 {
		t.Fatalf("unknownDynamicParamNames(confirm) = %v, want empty", got)
	}
	if got := unknownDynamicParamNames(map[string]any{"project_id": 1}, nil); got != nil {
		t.Fatalf("unknownDynamicParamNames(no valid params) = %v, want nil", got)
	}
	if missing, alternatives := missingDynamicRequiredParams(nil, map[string]any{"project_id": 1}); len(missing) != 0 || alternatives != nil {
		t.Fatalf("missingDynamicRequiredParams(nil) = %v and %v, want none", missing, alternatives)
	}
	if got := closestDynamicParamName("proj", nil, nil, []string{"project_id"}); got != "project_id" {
		t.Fatalf("closestDynamicParamName() = %q, want project_id", got)
	}
}

// TestClosestDynamicParamName_NearestWinsAndAFarNameGetsNoSuggestion verifies
// which candidate a typo is corrected to: the nearest one, the first of several
// equally near ones, and none at all when nothing is close.
//
// The suggestion is printed as "you meant this", so a wrong one is worse than
// silence: it sends the caller to a param that has nothing to do with what they
// typed. The tie case pins the first-wins rule, which is what makes the
// suggestion stable for a caller who retries the same call.
func TestClosestDynamicParamName_NearestWinsAndAFarNameGetsNoSuggestion(t *testing.T) {
	if got := closestDynamicParamName("aaa", nil, nil, []string{"aab", "aac"}); got != "aab" {
		t.Errorf("closestDynamicParamName(equally near candidates) = %q, want the first of them", got)
	}
	if got := closestDynamicParamName("zzzzzzzz", nil, nil, []string{"project_id"}); got != "" {
		t.Errorf("closestDynamicParamName(nothing close) = %q, want no suggestion", got)
	}
}

// TestActionScopedParamValueConversions verifies action-scoped conversion
// helpers for issue state events, GitLab access levels, and boolean strings. It
// covers accepted inputs and rejected edge cases without external fixtures.
func TestActionScopedParamValueConversions(t *testing.T) {
	stateCases := []struct {
		name  string
		input any
		want  string
	}{
		{name: "state_closed_becomes_close", input: "closed", want: "close"},
		{name: "state_uppercase_open_becomes_reopen", input: "OPEN", want: "reopen"},
	}
	for _, tc := range stateCases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := actioncompat.IssueStateEventValue(tc.input)
			if !ok || got != tc.want {
				t.Fatalf("issueStateEventValue(%v) = %q, %t; want %q, true", tc.input, got, ok, tc.want)
			}
		})
	}
	if _, ok := actioncompat.IssueStateEventValue(123); ok {
		t.Fatal("issueStateEventValue(non-string) converted unexpectedly")
	}
	if _, ok := actioncompat.IssueStateEventValue("archived"); ok {
		t.Fatal("issueStateEventValue(archived) converted unexpectedly")
	}

	accessCases := []struct {
		name  string
		input any
		want  int
	}{
		{name: "access_int", input: 10, want: 10},
		{name: "access_int64", input: int64(20), want: 20},
		{name: "access_float64", input: float64(30), want: 30},
		{name: "access_numeric_string", input: "40", want: 40},
		{name: "access_guest", input: "guest", want: 10},
		{name: "access_reporter", input: "reporter", want: 20},
		{name: "access_developer", input: "developer", want: 30},
		{name: "access_padded_maintainer", input: " maintainer ", want: 40},
		{name: "access_owner", input: "owner", want: 50},
	}
	for _, tc := range accessCases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := actioncompat.GitLabAccessLevelValue(tc.input)
			if !ok || got != tc.want {
				t.Fatalf("gitlabAccessLevelValue(%v) = %d, %t; want %d, true", tc.input, got, ok, tc.want)
			}
		})
	}
	rejectedAccess := []struct {
		name  string
		input any
	}{
		{name: "access_rejects_fractional_float", input: float64(30.5)},
		{name: "access_rejects_unknown_int", input: 70},
		{name: "access_rejects_unknown_int64", input: int64(70)},
		{name: "access_rejects_unknown_numeric_string", input: "70"},
		{name: "access_rejects_admin", input: "admin"},
		{name: "access_rejects_bool", input: true},
	}
	for _, tc := range rejectedAccess {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := actioncompat.GitLabAccessLevelValue(tc.input); ok {
				t.Fatalf("gitlabAccessLevelValue(%v) = %d, true; want false", tc.input, got)
			}
		})
	}

	if value, ok := actioncompat.BoolStringValue(" true "); !ok || !value {
		t.Fatalf("boolStringValue(true) = %t, %t; want true, true", value, ok)
	}
	rejectedBools := []struct {
		name  string
		input any
	}{
		{name: "bool_rejects_true_not_string", input: true},
		{name: "bool_rejects_unrecognized_string", input: "not-bool"},
	}
	for _, tc := range rejectedBools {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := actioncompat.BoolStringValue(tc.input); ok {
				t.Fatalf("boolStringValue(%v) converted unexpectedly", tc.input)
			}
		})
	}
}

// TestSnippetParamNormalization_DefensiveBranches verifies snippet file
// normalization helpers preserve invalid entries and only clone maps when a
// conversion is possible. It uses in-memory parameter maps as fixtures.
func TestSnippetParamNormalization_DefensiveBranches(t *testing.T) {
	schema := map[string]any{"properties": map[string]any{"files": map[string]any{}}}
	params := map[string]any{"content": "body"}
	normalized, explanations := NormalizeActionScopedParamsWithExplanation("snippet.project_create", params, schema)
	if _, hasFiles := normalized["files"]; hasFiles || len(explanations) != 0 {
		t.Fatalf("NormalizeActionScopedParamsWithExplanation() = %+v, %+v; want no snippet conversion without file_name", normalized, explanations)
	}

	files := map[string]any{"files": []any{"not-a-map", map[string]any{"file_name": "a.go"}}}
	normalized, explanations = NormalizeActionScopedParamsWithExplanation("snippet.project_create", files, schema)
	if len(explanations) == 0 {
		t.Fatal("NormalizeActionScopedParamsWithExplanation() produced no explanation, want files.file_name normalization")
	}
	if got := normalized["files"].([]any)[0]; got != "not-a-map" {
		t.Fatalf("first file entry = %#v, want original non-map", got)
	}

	actions := map[string]any{"files": []any{"not-a-map", map[string]any{"action": "create", "file_path": "a.go"}}}
	normalized, explanations = NormalizeActionScopedParamsWithExplanation("snippet.project_create", actions, schema)
	if len(explanations) == 0 {
		t.Fatal("NormalizeActionScopedParamsWithExplanation() produced no explanation, want files.action normalization")
	}
	if got := normalized["files"].([]any)[0]; got != "not-a-map" {
		t.Fatalf("first action entry = %#v, want original non-map", got)
	}
}

// TestCatalogActionAliases_CarriesEachFieldOfTheSpec verifies that an alias a
// catalog action declares reaches the registry with every field it carries:
// the canonical target is the action's own ID, the source is the spec's
// unless the alias is deprecated, and searchability and the reason travel as
// declared. Nothing else reads this copy back field by field: a searchable
// alias copied as unsearchable still resolves in execute, and a reason copied
// from the wrong field still audits as present.
func TestCatalogActionAliases_CarriesEachFieldOfTheSpec(t *testing.T) {
	catalog := actioncatalog.NewCatalog()
	group := actioncatalog.NewGroup(actioncatalog.GroupOptions{ToolName: "gitlab_project"})
	group.SetAction(actioncatalog.Action{
		Name:  "get",
		Route: toolutil.Route(func(_ context.Context, _ map[string]any) (any, error) { return struct{}{}, nil }),
		Compatibility: toolutil.CompatibilityPolicy{ActionAliases: []toolutil.ActionAliasSpec{
			{Alias: "project.lookup", Target: "project.get", Source: "provider_observed", Searchable: true, Reason: "seen from a model"},
			{Alias: "project.show", Target: "project.get", Source: "catalog", Deprecated: true, Reason: "renamed in 3.0"},
		}},
	})
	if err := catalog.AddGroup(group); err != nil {
		t.Fatalf("AddGroup() error = %v", err)
	}

	want := []actionAlias{
		{Alias: "project.lookup", Canonical: "project.get", Source: aliasSourceProviderObserved, Searchable: true, Notes: "seen from a model"},
		{Alias: "project.show", Canonical: "project.get", Source: aliasSourceDeprecated, Searchable: false, Notes: "renamed in 3.0"},
	}
	if got := catalogActionAliases(catalog); !slices.Equal(got, want) {
		t.Errorf("catalogActionAliases() = %+v, want %+v", got, want)
	}
}

// TestCompatibilityAliasAndDescriptionBranches verifies compatibility alias
// normalization, alias deduplication, dynamic description fallback behavior, and
// compact schema rendering for nil or unmarshalable schemas.
func TestCompatibilityAliasAndDescriptionBranches(t *testing.T) {
	if got := catalogActionAliases(nil); got != nil {
		t.Fatalf("catalogActionAliases(nil) = %+v, want nil", got)
	}
	if got := sourceForCompatibilityAlias("", false); got != aliasSourceCompatibility {
		t.Fatalf("sourceForCompatibilityAlias(empty) = %q, want compatibility", got)
	}
	if got := sourceForCompatibilityAlias(" provider_observed ", false); got != aliasSourceProviderObserved {
		t.Fatalf("sourceForCompatibilityAlias(provider) = %q, want provider_observed", got)
	}
	if got := sourceForCompatibilityAlias("catalog", true); got != aliasSourceDeprecated {
		t.Fatalf("sourceForCompatibilityAlias(deprecated) = %q, want deprecated", got)
	}

	if got, ok := normalizeCompatibilityActionAlias(" FEATURE_FLAG_USER_LIST.CREATE "); !ok || got != "feature_flags.ff_user_list_create" {
		t.Fatalf("normalizeCompatibilityActionAlias() = %q, %t; want feature_flags.ff_user_list_create, true", got, ok)
	}
	for _, actionID := range []string{"", "project.get", "project.unknown"} {
		t.Run(actionID, func(t *testing.T) {
			if got, ok := normalizeCompatibilityActionAlias(actionID); ok || got != strings.ToLower(strings.TrimSpace(actionID)) {
				t.Fatalf("normalizeCompatibilityActionAlias(%q) = %q, %t; want unchanged false", actionID, got, ok)
			}
		})
	}

	aliases := dedupeActionAliases([]actionAlias{{Alias: "", Canonical: "project.get"}, {Alias: "project.lookup", Canonical: "project.get"}, {Alias: "project.lookup", Canonical: "project.get"}})
	if len(aliases) != 1 || aliases[0].Alias != "project.lookup" {
		t.Fatalf("dedupeActionAliases() = %+v, want one normalized alias", aliases)
	}

	registry := NewRegistry(testRoutes(t))
	description := registry.describeEntry(actionEntry{ID: "missing.action", Tool: "gitlab_missing", Domain: "missing", Action: "action", Route: toolutil.ActionRoute{OutputSchema: map[string]any{"type": "object"}}})
	if description.InputSchema["additionalProperties"] != true || description.OutputSchema["type"] != "object" {
		t.Fatalf("describeEntry(fallback) = %+v, want fallback input schema and cloned output schema", description)
	}
	if got := registry.describeEntry(registry.entries[0]); got.InputSchema["type"] == "" || got.Example.Tool != executeActionToolName {
		t.Fatalf("describeEntry(success) = %+v, want schema and dynamic execute example", got)
	}
	if got := compactSchemaJSON(nil); got != "" {
		t.Fatalf("compactSchemaJSON(nil) = %q, want empty", got)
	}
	if got := compactSchemaJSON(map[string]any{"bad": make(chan int)}); got != "" {
		t.Fatalf("compactSchemaJSON(unmarshalable) = %q, want empty", got)
	}
}

// TestCompactExampleJSON_OmitsOnlyAnEmptyExample verifies that the example
// fence is left out for an example carrying nothing, and written for one
// carrying either half. Both halves are always filled by exampleFor, so a
// half-empty example is a defect upstream of the formatter, and the fence is
// where a reader would see it; a guard that also hid those would hide the
// defect with them.
func TestCompactExampleJSON_OmitsOnlyAnEmptyExample(t *testing.T) {
	cases := []struct {
		name    string
		example ActionExample
		want    string
	}{
		{name: "nothing at all", example: ActionExample{}},
		{name: "a tool and no arguments", example: ActionExample{Tool: executeActionToolName}, want: `{"tool":"gitlab_execute_action","arguments":null}`},
		{name: "arguments and no tool", example: ActionExample{Arguments: map[string]any{"action": "project.get"}}, want: `{"tool":"","arguments":{"action":"project.get"}}`},
		{name: "an unmarshalable argument", example: ActionExample{Tool: executeActionToolName, Arguments: map[string]any{"bad": make(chan int)}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := compactExampleJSON(tc.example); got != tc.want {
				t.Errorf("compactExampleJSON(%+v) = %q, want %q", tc.example, got, tc.want)
			}
		})
	}
}

// TestDedupeActionAliases_DropsAnAliasWithNoCanonicalTarget verifies the other
// half of the emptiness guard over the compatibility alias table: an entry that
// names an alias but no action is dropped, as one naming an action but no alias
// already was.
//
// The table is hand-written, and the canonical side is the half that rots: an
// action renamed in its ActionSpec leaves the alias pointing at nothing. Such
// an entry has to go rather than be indexed, because the registry would
// otherwise hold an alias resolving to the empty action ID, which no lookup can
// answer and which the ambiguity table would happily collect duplicates under.
// The blank spelling is deliberate: what makes the entry empty is the trim this
// function applies, not the literal in the table.
func TestDedupeActionAliases_DropsAnAliasWithNoCanonicalTarget(t *testing.T) {
	aliases := dedupeActionAliases(actionCompatAliases([]actioncompat.ActionAlias{
		{Alias: "project.lookup", Canonical: "project.get"},
		{Alias: "project.fetch", Canonical: "   "},
	}))
	if len(aliases) != 1 || aliases[0].Alias != "project.lookup" || aliases[0].Canonical != "project.get" {
		t.Fatalf("dedupeActionAliases() = %+v, want only the alias that names an action", aliases)
	}
}

// TestRelatedActionsForEntry_FallsBackToTheMetadataTable verifies where the
// related actions of a find result come from: the entry when the catalog
// carries them, and the hand-written table when it does not.
//
// The fallback is the whole reason the table exists. These are the pointers
// that keep a model from calling package.list for a container registry or
// job.artifacts for one artifact path, and an entry that declares none of its
// own has to reach them, so a guard that answered "the entry has none" with an
// empty list would silently drop every pointer the table holds.
func TestRelatedActionsForEntry_FallsBackToTheMetadataTable(t *testing.T) {
	t.Run("the entry carries its own", func(t *testing.T) {
		entry := actionEntry{ID: "project.get", RelatedActions: []string{"project.list"}}
		if got := relatedActionsForEntry(entry); !slices.Equal(got, []string{"project.list"}) {
			t.Fatalf("relatedActionsForEntry() = %v, want the entry's own list", got)
		}
	})

	t.Run("an entry with none takes the table's", func(t *testing.T) {
		want := actionUXMetadataByID["project.get"].RelatedActions
		if len(want) == 0 {
			t.Fatal("actionUXMetadataByID no longer carries related actions for project.get")
		}
		if got := relatedActionsForEntry(actionEntry{ID: "project.get"}); !slices.Equal(got, want) {
			t.Fatalf("relatedActionsForEntry() = %v, want the table's %v", got, want)
		}
	})

	t.Run("an action the table does not know", func(t *testing.T) {
		if got := relatedActionsForEntry(actionEntry{ID: "widget.ping"}); len(got) != 0 {
			t.Fatalf("relatedActionsForEntry() = %v, want none", got)
		}
	})
}

// TestScoredMatchesAndDestructiveFuzzyBranches verifies corrupted-index
// resilience and destructive fuzzy-match safety checks. The fixture keeps the
// dynamic registry in memory and injects invalid postings directly.
func TestScoredMatchesAndDestructiveFuzzyBranches(t *testing.T) {
	registry := NewRegistry(testRoutes(t))
	registry.SearchIndex.byToken["project"] = []int{-1, 0, len(registry.entries)}
	matches, err := registry.scoredMatches(t.Context(), normalizeSearchTerms("project"), scoreEntryWithoutExplanation)
	if err != nil {
		t.Fatalf("scoredMatches(corrupted index) error = %v", err)
	}
	if len(matches) == 0 {
		t.Fatalf("scoredMatches(corrupted index) = %+v, want valid matches", matches)
	}

	entry := actionEntry{ID: "project.delete", Domain: "project", Action: "delete", Destructive: true}
	if allowsDestructiveFuzzyMatch(normalizeSearchTerms("purge"), entry) {
		t.Fatal("allowsDestructiveFuzzyMatch(purge without resource) = true, want false")
	}
	if !allowsDestructiveFuzzyMatch(normalizeSearchTerms("delete project"), entry) {
		t.Fatal("allowsDestructiveFuzzyMatch(delete project) = false, want true")
	}
}

// TestHasExactDestructiveVerb_ReadsEachNamedVerbAndNothingElse verifies the
// first half of the gate a fuzzy match has to pass before it may reach a
// destructive action: the query spells one of the five verbs exactly.
//
// Each verb gets a query of its own because they are read in order and any one
// of them answers for the whole list. Until this existed, only "delete" and
// "purge" had ever been the one that answered, so a fuzzy query saying
// "destroy", "remove" or "revoke" was let through by nothing that had been
// exercised, and dropping any of those three from the list would have gone
// unnoticed. The near misses are here for the other direction: the gate reads
// the raw term, never a stem or a synonym, so a query saying "deletes" or
// "removal" is not a destructive verb and a fuzzy match on a destructive
// action stays refused for it.
func TestHasExactDestructiveVerb_ReadsEachNamedVerbAndNothingElse(t *testing.T) {
	cases := []struct {
		name  string
		query string
		want  bool
	}{
		{name: "delete", query: "delete project", want: true},
		{name: "destroy", query: "destroy project", want: true},
		{name: "remove", query: "remove project", want: true},
		{name: "revoke", query: "revoke personal access token", want: true},
		{name: "purge", query: "purge project", want: true},
		{name: "a verb that only looks like one of them", query: "deletes project"},
		{name: "a noun built from one of them", query: "removal of a project"},
		{name: "no verb at all", query: "project"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasExactDestructiveVerb(normalizeSearchTerms(tc.query)); got != tc.want {
				t.Errorf("hasExactDestructiveVerb(%q) = %t, want %t", tc.query, got, tc.want)
			}
		})
	}
}

// TestTermMatchesResourceSignal_ReadsAWholeNameAndItsWordsAlike verifies the
// resource signal a destructive fuzzy match has to carry: the query names the
// domain or the action, either as the identifier itself or as one of its words.
//
// Both halves are load-bearing for a multi-word identifier, and each is the
// only one that fires for its own query shape. "merge_request" as a caller
// types a canonical ID matches the name and none of the words; "merge" as a
// caller types a sentence matches a word and not the name. Keeping only one of
// them would let "delete the merge request" through and refuse
// "delete merge_request", or the reverse.
func TestTermMatchesResourceSignal_ReadsAWholeNameAndItsWordsAlike(t *testing.T) {
	document := searchDocument{
		Domain:      "merge_request",
		DomainWords: splitSearchFieldWords("merge_request"),
		Action:      "note_create",
		ActionWords: splitSearchFieldWords("note_create"),
		Tags:        []string{"mr note"},
	}

	cases := []struct {
		name string
		term string
		want bool
	}{
		{name: "the domain as written", term: "merge_request", want: true},
		{name: "a word of the domain", term: "merge", want: true},
		{name: "the action as written", term: "note_create", want: true},
		{name: "a word of the action", term: "create", want: true},
		{name: "a tag", term: "mr note", want: true},
		{name: "a term the action is not about", term: "pipeline"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := termMatchesResourceSignal(tc.term, document); got != tc.want {
				t.Fatalf("termMatchesResourceSignal(%q) = %t, want %t", tc.term, got, tc.want)
			}
		})
	}
}

// TestFuzzyModeForMatches_ReadsTheConfidenceOfTheBestMatch verifies when the
// fuzzy pass is worth running: never when the lexical pass already produced a
// confident best match, always when it produced none, and on low confidence in
// between.
//
// The last subtest is about the guard rather than the decision. The preview is
// empty only when the limit keeps nothing, which no caller asks for today
// because normalizedLimit runs first, so the guard is what stands between a
// future caller with a zero limit and an index out of range on the line after.
func TestFuzzyModeForMatches_ReadsTheConfidenceOfTheBestMatch(t *testing.T) {
	confident := []scoredActionEntry{
		{entry: actionEntry{ID: "project.get"}, score: minimumHighConfidenceScore + 100},
		{entry: actionEntry{ID: "project.list"}, score: minimumHighConfidenceScore},
	}

	t.Run("no matches at all", func(t *testing.T) {
		if got := fuzzyModeForMatches(nil, defaultLimit); got != fuzzyZeroResults {
			t.Fatalf("fuzzyModeForMatches(none) = %v, want %v", got, fuzzyZeroResults)
		}
	})

	t.Run("a confident best match", func(t *testing.T) {
		if got := fuzzyModeForMatches(confident, defaultLimit); got != fuzzyDisabled {
			t.Fatalf("fuzzyModeForMatches(confident) = %v, want %v", got, fuzzyDisabled)
		}
	})

	t.Run("a best match below the score floor", func(t *testing.T) {
		matches := []scoredActionEntry{{entry: actionEntry{ID: "project.get"}, score: minimumHighConfidenceScore - 1}}
		if got := fuzzyModeForMatches(matches, defaultLimit); got != fuzzyLowConfidence {
			t.Fatalf("fuzzyModeForMatches(low confidence) = %v, want %v", got, fuzzyLowConfidence)
		}
	})

	t.Run("a limit that keeps nothing", func(t *testing.T) {
		if got := fuzzyModeForMatches(confident, 0); got != fuzzyDisabled {
			t.Fatalf("fuzzyModeForMatches(limit 0) = %v, want %v", got, fuzzyDisabled)
		}
	})
}

// testEnumStringer holds test enum stringer data for the dynamic package.
type testEnumStringer string

// String returns the display label for testEnumStringer.
func (value testEnumStringer) String() string { return string(value) }

// TestSchemaPropertyDescriptions_TheRegistrationFeaturesCondition_IsNotSearched
// verifies the condition the descriptions of the inputs registration features
// open state in the same words is left out of what a query matches: a query
// about a runner's registration token is not about a board's scope.
func TestSchemaPropertyDescriptions_TheRegistrationFeaturesCondition_IsNotSearched(t *testing.T) {
	schema := map[string]any{"properties": map[string]any{
		"weight": map[string]any{"description": "Weight of the board. Needs " + toolutil.RegistrationFeaturesNeed + "."},
	}}
	if got := schemaPropertyDescriptions(schema); len(got) != 1 || got[0] != "weight of the board needs" {
		t.Errorf("schemaPropertyDescriptions() = %q, want the condition left out", got)
	}
}

// TestSchemaSearchTermHelpers_Branches verifies schema descriptions and enum
// values are extracted from mixed JSON-schema shapes. It covers non-object
// properties, empty descriptions, stringers, numbers, booleans, and strings.
func TestSchemaSearchTermHelpers_Branches(t *testing.T) {
	schema := map[string]any{"properties": map[string]any{
		"plain":        "not-object",
		"empty_desc":   map[string]any{"description": "   "},
		"numeric_desc": map[string]any{"description": 42},
		"state": map[string]any{
			"description": "Merge request state",
			"enum":        []any{"opened", testEnumStringer("closed"), 30, int64(64), 1.5, true, struct{}{}},
		},
		"kind": map[string]any{"enum": []string{"bug", "feature"}},
	}}
	if descriptions := schemaPropertyDescriptions(schema); strings.Join(descriptions, ",") != "merge request state" {
		t.Fatalf("schemaPropertyDescriptions() = %v, want merge request state", descriptions)
	}
	enums := strings.Join(schemaPropertyEnumValues(schema), ",")
	for _, want := range []string{"opened", "closed", "30", "64", "1.5", "true", "bug", "feature"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(enums, want) {
				t.Fatalf("schemaPropertyEnumValues() = %q, missing %q", enums, want)
			}
		})
	}
}

// TestFuzzySearchTokens_ExactOnlyParam_LeavesItsDescriptionOut verifies that
// the fuzzy pass does not read the description of a parameter
// [exactOnlyParams] names, still reads its name and the other descriptions,
// that the exact pass reads all of them, and that the schema is left whole. The
// same parameter of another action is read by both.
func TestFuzzySearchTokens_ExactOnlyParam_LeavesItsDescriptionOut(t *testing.T) {
	schema := map[string]any{"properties": map[string]any{
		"group_path": map[string]any{"description": "A group and its subgroups"},
		"state":      map[string]any{"description": "State to keep"},
	}}
	for _, tt := range []struct {
		name   string
		id     string
		action string
		read   bool
	}{
		{name: "the action that names it", id: "compliance.compliance_status_list", action: "compliance_status_list", read: false},
		{name: "another action", id: "compliance.framework_list", action: "framework_list", read: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			document := buildSearchDocument(tt.id, "gitlab_compliance", "compliance", tt.action, nil, nil, schema)
			if !strings.Contains(document.FlatText, "subgroups") {
				t.Errorf("FlatText = %q, want it to hold %q", document.FlatText, "subgroups")
			}
			tokens := fuzzySearchTokens(tt.id, document, schema)
			if got := slices.Contains(tokens, "subgroups"); got != tt.read {
				t.Errorf("the fuzzy pass reads %q: %t, want %t: %v", "subgroups", got, tt.read, tokens)
			}
			for _, word := range []string{"path", "keep", "status", "framework"} {
				if want := strings.Contains(document.FlatText, word); slices.Contains(tokens, word) != want {
					t.Errorf("the fuzzy pass reads %q: %t, want %t: %v", word, !want, want, tokens)
				}
			}
			if properties := actionSchemaProperties(schema); len(properties) != 2 {
				t.Errorf("the schema was left with %v, want both of its parameters", properties)
			}
		})
	}
}

// TestBuildSearchDocument_UnrankedEnum_LeavesItsValuesOut verifies that the
// search does not score the values of a parameter [unrankedEnums] names, still
// reads its name and description and the values of the other parameters, and
// leaves the schema whole. The same parameter of another action is scored.
func TestBuildSearchDocument_UnrankedEnum_LeavesItsValuesOut(t *testing.T) {
	const parameter = "duo_code_review_default_level"
	schema := map[string]any{"properties": map[string]any{
		parameter:    map[string]any{"description": "Review level", "enum": []any{"lite", "standard"}},
		"visibility": map[string]any{"enum": []any{"private"}},
	}}
	for _, tt := range []struct {
		name   string
		id     string
		action string
		want   []string
	}{
		{name: "the action that names it", id: "project.update", action: "update", want: []string{"private"}},
		{name: "another action", id: "project.create", action: "create", want: []string{"lite", "private", "standard"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			document := buildSearchDocument(tt.id, "gitlab_project", "project", tt.action, nil, nil, schema)
			if !slices.Equal(document.SchemaEnums, tt.want) {
				t.Errorf("SchemaEnums = %q, want %q", document.SchemaEnums, tt.want)
			}
			if !slices.Contains(document.SchemaProperties, parameter) {
				t.Errorf("SchemaProperties = %q, want it to hold %q", document.SchemaProperties, parameter)
			}
			if !slices.Contains(document.SchemaDescTerms, "review level") {
				t.Errorf("SchemaDescTerms = %q, want it to hold %q", document.SchemaDescTerms, "review level")
			}
			if properties := actionSchemaProperties(schema); len(properties) != 2 {
				t.Errorf("the schema was left with %v, want both of its parameters", properties)
			}
		})
	}
}

// TestUnrankedEnums_EveryEntry_NamesAnEnumOfTheCatalog verifies that every
// entry of [unrankedEnums] names an action the full catalog holds and a
// parameter it publishes an enum for, so that a rename cannot leave an entry
// that hides nothing.
func TestUnrankedEnums_EveryEntry_NamesAnEnumOfTheCatalog(t *testing.T) {
	registry := NewRegistryFromCatalog(mustCachedCatalog(t, true))
	for id, names := range unrankedEnums {
		t.Run(id, func(t *testing.T) {
			entry, ok := registry.byID[id]
			if !ok {
				t.Fatalf("the catalog holds no action %q", id)
			}
			properties := actionSchemaProperties(entry.Route.InputSchema)
			for _, name := range names {
				property, _ := properties[name].(map[string]any)
				if len(appendSchemaEnumValues(nil, property["enum"])) == 0 {
					t.Errorf("%s publishes no enum for the parameter %q", id, name)
				}
			}
		})
	}
}

// TestExactOnlyParams_EveryEntry_NamesAParameterOfTheCatalog verifies that
// every entry of [exactOnlyParams] names an action the full catalog holds and a
// parameter it publishes, so that a rename cannot leave an entry that hides
// nothing.
func TestExactOnlyParams_EveryEntry_NamesAParameterOfTheCatalog(t *testing.T) {
	registry := NewRegistryFromCatalog(mustCachedCatalog(t, true))
	for id, names := range exactOnlyParams {
		t.Run(id, func(t *testing.T) {
			entry, ok := registry.byID[id]
			if !ok {
				t.Fatalf("the catalog holds no action %q", id)
			}
			properties := actionSchemaProperties(entry.Route.InputSchema)
			for _, name := range names {
				if _, published := properties[name]; !published {
					t.Errorf("%s publishes no parameter %q", id, name)
				}
			}
		})
	}
}

// TestSuggestSearchTokens_Branches verifies token suggestion limit handling,
// fuzzy ordering, tie-breaking, deduplication, and static fallbacks. It uses the
// standard test registry plus a tiny custom index for deterministic ties.
func TestSuggestSearchTokens_Branches(t *testing.T) {
	registry := NewRegistry(testRoutes(t))
	if got := registry.suggestSearchTokens("project", 0); got != nil {
		t.Fatalf("suggestSearchTokens(limit 0) = %v, want nil", got)
	}
	near := registry.suggestSearchTokens("projec", 3)
	if len(near) == 0 || near[0] != "project" {
		t.Fatalf("suggestSearchTokens(projec) = %v, want project first", near)
	}
	withTie := (&Registry{SearchIndex: searchIndex{byToken: map[string][]int{"abc": {0}, "abd": {1}}, all: []int{0, 1}}}).suggestSearchTokens("abe", 1)
	if len(withTie) != 1 || withTie[0] != "abc" {
		t.Fatalf("suggestSearchTokens(tie/limit) = %v, want abc", withTie)
	}
	withDuplicateFallback := registry.suggestSearchTokens("projec", 10)
	if strings.Count(strings.Join(withDuplicateFallback, ","), "project") != 1 {
		t.Fatalf("suggestSearchTokens(fallback dedupe) = %v, want project once", withDuplicateFallback)
	}
	fallbacks := registry.suggestSearchTokens("zzzz", 2)
	if len(fallbacks) != 2 || fallbacks[0] != "project" || fallbacks[1] != "issue" {
		t.Fatalf("suggestSearchTokens(fallback) = %v, want first two fallbacks", fallbacks)
	}
}

// TestSuggestSearchTokens_OrdersByDistanceBeforeName verifies that the tokens
// offered after a search that found nothing are ordered by how close they are
// to the query, and that a token more than two edits away is not offered at all.
//
// The candidates are walked in alphabetical order, so ordering by name alone
// would put a far token above a near one and the first suggestion a model reads
// would be the worse guess. The cut-off is what keeps the list to tokens the
// caller plausibly meant; every term of the query gets its own distance, and the
// nearest of them decides.
func TestSuggestSearchTokens_OrdersByDistanceBeforeName(t *testing.T) {
	registry := &Registry{SearchIndex: searchIndex{byToken: map[string][]int{
		"aabcc":  {0}, // two edits from "abc", and alphabetically first
		"abcd":   {1}, // one edit from "abc"
		"zzzzzz": {2}, // further than the cut-off, so never offered
	}, all: []int{0, 1, 2}}}

	got := registry.suggestSearchTokens("abc abcdd", 2)
	if !slices.Equal(got, []string{"abcd", "aabcc"}) {
		t.Fatalf("suggestSearchTokens() = %v, want the nearer token first", got)
	}
}

// TestScoreSearchAlternativeWithReason_Branches verifies field-specific scoring
// explanations for canonical IDs, aliases, tags, schema fields, enums, and flat
// text. It uses table-driven subtests plus explicit fallback edge cases.
func TestScoreSearchAlternativeWithReason_Branches(t *testing.T) {
	entry := actionEntry{Document: searchDocument{
		CanonicalID:      "project.get",
		Tool:             "gitlab_project",
		Domain:           "project",
		DomainWords:      []string{"project"},
		Action:           "get",
		ActionWords:      []string{"get"},
		Aliases:          []string{"project.lookup"},
		Tags:             []string{"project details"},
		RequiredParams:   []string{"project_id"},
		OptionalParams:   []string{"statistics"},
		SchemaProperties: []string{"visibility_level"},
		SchemaEnums:      []string{"private"},
		SchemaDescTerms:  []string{"repository visibility"},
		FlatText:         "gitlab project lookup read repository visibility",
	}}

	tests := []struct {
		name        string
		raw         string
		alternative string
		wantField   string
	}{
		{name: "canonical", raw: "project.get", alternative: "project.get", wantField: searchFieldCanonicalID},
		{name: "alias", raw: "lookup", alternative: "project.lookup", wantField: searchFieldAlias},
		{name: "tag", raw: "details", alternative: "project details", wantField: searchFieldTag},
		{name: "action", raw: "get", alternative: "get", wantField: searchFieldAction},
		{name: "domain", raw: "project", alternative: "project", wantField: searchFieldDomain},
		{name: "id contains", raw: "proj", alternative: "project.g", wantField: searchFieldIDContains},
		{name: "tool", raw: "gitlab", alternative: "gitlab", wantField: searchFieldTool},
		{name: "required", raw: "project_id", alternative: "project_id", wantField: searchFieldRequiredParam},
		{name: "optional", raw: "statistics", alternative: "statistics", wantField: searchFieldOptionalParam},
		{name: "enum", raw: "private", alternative: "private", wantField: searchFieldSchemaEnum},
		{name: "description", raw: "visibility", alternative: "visibility", wantField: searchFieldSchemaDesc},
		{name: "property", raw: "visibility", alternative: "visibility_level", wantField: searchFieldSchemaProperty},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			score, reason := scoreSearchAlternativeWithReason(entry, tt.raw, tt.alternative)
			if score == 0 || reason.Field != tt.wantField {
				t.Fatalf("scoreSearchAlternativeWithReason() = %d, %+v; want field %s", score, reason, tt.wantField)
			}
		})
	}
	if score, reason := scoreSearchAlternativeWithReason(entry, "missing", "missing"); score != 0 || reason.Field != "" {
		t.Fatalf("scoreSearchAlternativeWithReason(missing) = %d, %+v; want zero result", score, reason)
	}
	if score, reason := scoreSearchAlternativeWithReason(actionEntry{Document: searchDocument{CanonicalID: "ticket.list", Domain: "work_item", DomainWords: []string{"work item"}}}, "work", "work"); score == 0 || reason.Field != searchFieldDomainContains {
		t.Fatalf("scoreSearchAlternativeWithReason(domain contains) = %d, %+v; want domain contains", score, reason)
	}
	if score, reason := scoreSearchAlternativeWithReason(actionEntry{Document: searchDocument{CanonicalID: "ticket.list", Action: "schedule_project", ActionWords: []string{"schedule project"}}}, "sched", "sched"); score == 0 || reason.Field != searchFieldActionContains {
		t.Fatalf("scoreSearchAlternativeWithReason(action contains) = %d, %+v; want action contains", score, reason)
	}
	if score, reason := scoreSearchAlternativeWithReason(actionEntry{Document: searchDocument{CanonicalID: "project.get", FlatText: "read repository"}}, "read", "read"); score == 0 || reason.Field != searchFieldFlatText {
		t.Fatalf("scoreSearchAlternativeWithReason(flat exact) = %d, %+v; want flat text", score, reason)
	}
	if score, reason := scoreSearchAlternativeWithReason(actionEntry{Document: searchDocument{CanonicalID: "project.get", FlatText: "read repository"}}, "repo", "repository"); score == 0 || reason.Field != searchFieldFlatText {
		t.Fatalf("scoreSearchAlternativeWithReason(flat synonym) = %d, %+v; want flat text", score, reason)
	}

	schemaPropertyEntry := actionEntry{Document: searchDocument{
		CanonicalID:      "project.get",
		SchemaProperties: []string{"visibility_level"},
	}}
	if scoreSearchAlternative(schemaPropertyEntry, "visibility", "visibility_level") == 0 {
		t.Fatal("scoreSearchAlternative(schema property) = 0, want match")
	}
	if score := scoreFieldContainsFor("field", "field_extra"); score != scoreSynonymContains {
		t.Fatalf("scoreFieldContainsFor(synonym) = %d, want %d", score, scoreSynonymContains)
	}
	if score, explanation := scoreEntryWithExplanation(actionEntry{}, nil); score != 0 || len(explanation.Reasons) != 0 {
		t.Fatalf("scoreEntryWithExplanation(empty) = %d, %+v; want zero result", score, explanation)
	}
}

// TestScoreEntryWithExplanation_ScoresExactlyWhatTheSilentScorerScores holds
// the two scorers to one ranking over the whole catalog.
//
// They are the same function written twice, once returning the score alone and
// once returning it with its reasons, and a search picks between them on the
// explain flag. Nothing else pins them together: every rule they share, the
// match-ratio scaling, the minimum-matched-terms threshold with its explicit
// intent bypass, and each intent adjustment, is written out in both. If they
// drift, a caller who asks why an action ranked where it did is told about a
// ranking that is not the one they were served.
func TestScoreEntryWithExplanation_ScoresExactlyWhatTheSilentScorerScores(t *testing.T) {
	t.Parallel()
	catalog, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{Enterprise: true, IncludeMCP: true})
	if err != nil {
		t.Fatalf("build action catalog: %v", err)
	}
	registry := NewRegistryFromCatalog(catalog)
	entries := registry.entries

	// The five after "protected branch rule for the group" reach the singular
	// of a plural, the domain a pair of words names, and the list a plural
	// spells, and the last two the point a required ref starts from, as
	// written and in the plural, which the two scorers read through separate
	// code.
	queries := []string{
		"list open merge requests",
		"delete the project",
		"compare refs between two branches",
		"create a group service account",
		"search code in project my-org/tools for func Foo",
		"who am i current user profile",
		"retry the failed pipeline job",
		"protected branch rule for the group",
		"show merge requests",
		"group merge requests",
		"list ssh keys",
		"deploy keys",
		"download job artifacts",
		"create branch from commit",
		"create branches from commits",
	}
	for _, query := range queries {
		t.Run(query, func(t *testing.T) {
			t.Parallel()
			terms := registry.SearchIndex.searchTerms(query)
			for _, entry := range entries {
				silent := scoreEntry(entry, terms)
				explained, explanation := scoreEntryWithExplanation(entry, terms)
				if silent != explained {
					t.Fatalf("scoreEntry(%s) = %d, scoreEntryWithExplanation() = %d; want one ranking", entry.ID, silent, explained)
				}
				if explained > 0 && explanation.TotalScore != explained {
					t.Fatalf("explanation.TotalScore for %s = %d, want the score it was returned with, %d", entry.ID, explanation.TotalScore, explained)
				}
			}
		})
	}
}

// TestScoreEntry_TheExplicitIntentBypassNeedsBothTwoMatchesAndTheIntent pins
// the one exception to the minimum-matched-term threshold, in both scorers.
//
// A long prompt inflates the threshold: "search code in project my-org/tools
// for func Foo" is eight terms, of which search.code matches two, so the rule
// that a query must match nearly all of its terms would drop the one action
// the caller named outright. The bypass lets those two through, and it is
// narrow on purpose, in two directions that have to hold together. Two matched
// terms is the floor, because one term matching is a word in common rather
// than an intent. And the intent itself is required, or every action matching
// any two terms of a long query would be promoted, which is the ranking this
// threshold exists to prevent.
func TestScoreEntry_TheExplicitIntentBypassNeedsBothTwoMatchesAndTheIntent(t *testing.T) {
	t.Parallel()
	// Four terms, of which each entry matches exactly two: one below the
	// minimum of three that a four-term query asks for.
	withIntent := scoringEntry("search.code", "search", "code")
	withIntentTerms := searchTermsFromWords("search", "code", "zzzzzzzz", "yyyyyyyy")
	withoutIntent := scoringEntry("issue.list", "issue", "list")
	withoutIntentTerms := searchTermsFromWords("issue", "list", "zzzzzzzz", "yyyyyyyy")

	if got := minimumMatchedTermCount(withIntent, withIntentTerms); got != 3 {
		t.Fatalf("minimumMatchedTermCount() = %d, want 3 so the two matched terms are below it", got)
	}

	t.Run("an action carrying the intent is let through", func(t *testing.T) {
		t.Parallel()
		if got := scoreEntry(withIntent, withIntentTerms); got <= 0 {
			t.Errorf("scoreEntry(search.code) = %d, want a positive score through the intent bypass", got)
		}
		if got, _ := scoreEntryWithExplanation(withIntent, withIntentTerms); got <= 0 {
			t.Errorf("scoreEntryWithExplanation(search.code) = %d, want a positive score through the intent bypass", got)
		}
	})

	t.Run("an action carrying none is not", func(t *testing.T) {
		t.Parallel()
		if got := scoreEntry(withoutIntent, withoutIntentTerms); got != 0 {
			t.Errorf("scoreEntry(issue.list) = %d, want 0 below the minimum with no intent to bypass it", got)
		}
		if got, _ := scoreEntryWithExplanation(withoutIntent, withoutIntentTerms); got != 0 {
			t.Errorf("scoreEntryWithExplanation(issue.list) = %d, want 0 below the minimum with no intent to bypass it", got)
		}
	})
}

// TestScoreEntryWithExplanation_KeepsTheFirstAlternativeOfATie verifies which
// expansion of one query term is reported when two of them score the same.
//
// A term is scored through its synonyms and the best one is kept, and the term
// as the caller typed it comes first. On a tie it is the one that explains the
// match: telling a caller who typed "mr" that the action matched "merge
// request" describes the synonym table rather than their query.
func TestScoreEntryWithExplanation_KeepsTheFirstAlternativeOfATie(t *testing.T) {
	t.Parallel()
	entry := actionEntry{Document: searchDocument{
		CanonicalID: "merge_request.list",
		Tags:        []string{"mr", "merge request"},
	}}
	terms := []searchTerm{{Raw: "mr", Alternatives: []string{"mr", "merge request"}}}

	score, explanation := scoreEntryWithExplanation(entry, terms)
	if score == 0 || len(explanation.Reasons) == 0 {
		t.Fatalf("scoreEntryWithExplanation() = %d, %+v; want a scored match with reasons", score, explanation)
	}
	if explanation.Reasons[0].Field != searchFieldTag || explanation.Reasons[0].MatchedValue != "mr" {
		t.Fatalf("first reason = %+v, want the tag matched by the term as typed", explanation.Reasons[0])
	}
}

// TestSingularMatch_ScoresTheActionIDOneStepBelowTheSingular verifies where
// the singular of a plural is matched and what it scores there: the action's
// own domain or action a step below an exact match, a word of either a step
// below a word, and nothing anywhere else, a tag included.
//
// The empty singular is held against an entry whose domain is empty too, so
// that a term with no singular cannot match a hand-built entry as its domain.
func TestSingularMatch_ScoresTheActionIDOneStepBelowTheSingular(t *testing.T) {
	document := searchDocument{
		Domain:      "issue",
		DomainWords: []string{"issue", "board"},
		Action:      "note",
		ActionWords: []string{"note", "list"},
		Tags:        []string{"ticket"},
	}

	cases := []struct {
		name      string
		document  searchDocument
		singular  string
		wantScore int
		wantField string
	}{
		{name: "the domain", document: document, singular: "issue", wantScore: scoreSingularExact, wantField: searchFieldDomain},
		{name: "the action", document: document, singular: "note", wantScore: scoreSingularExact, wantField: searchFieldAction},
		{name: "a word of the action", document: document, singular: "list", wantScore: scoreSingularWord, wantField: searchFieldAction},
		{name: "a word of the domain", document: document, singular: "board", wantScore: scoreSingularWord, wantField: searchFieldDomain},
		{name: "a tag", document: document, singular: "ticket"},
		{name: "no singular", document: searchDocument{}, singular: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			score, field := singularMatch(tc.document, tc.singular)
			if score != tc.wantScore || field != tc.wantField {
				t.Errorf("singularMatch(%q) = %d, %q, want %d, %q", tc.singular, score, field, tc.wantScore, tc.wantField)
			}
		})
	}
}

// TestScoreTerm_ReadsTheSingularAndTheDomainAPairNames verifies what one term
// scores against one action, and the reason given for it, in the two scorers.
//
// The singular decides only when it scores more than every spelling of the
// term, and an alternative that scores as much keeps the reason, since it is
// what the caller wrote or a synonym of it. A term of a pair written in the
// plural scores as the domain the pair names on its actions, a step below for
// the one written in the plural. A verb that starts a domain name scores at
// most as a word of a domain on every other action, even where it is the
// action's own name, and on its own domain when the pair is written in the
// singular; the same word as a verb keeps the action's full weight. A branch,
// tag or commit scores as the point a required ref starts from, a step lower
// when the query writes it in the plural, and the action's own domain still
// scores above that.
func TestScoreTerm_ReadsTheSingularAndTheDomainAPairNames(t *testing.T) {
	issueList := scoringEntry("issue.list", "issue", "list")
	issueTagged := scoringEntry("issue.list", "issue", "list")
	issueTagged.Document.Tags = []string{"issues"}
	issueNotes := scoringEntry("issue.note_list", "issue", "note_list")
	notIssue := scoringEntry("board.list", "board", "list")
	merge := scoringEntry("merge_request.merge", "merge_request", "merge")
	otherMerge := scoringEntry("train.merge", "train", "merge")
	pipelineCreate := scoringEntry("pipeline.create", "pipeline", "create")
	pipelineCreate.Document.RequiredParams = []string{"ref"}
	branchCreate := scoringEntry("branch.create", "branch", "create")
	branchCreate.Document.RequiredParams = []string{"branch", "ref"}

	cases := []struct {
		name       string
		entry      actionEntry
		term       searchTerm
		wantScore  int
		wantReason MatchReason
	}{
		{
			name:       "the singular scores where the plural does not",
			entry:      issueList,
			term:       searchTerm{Raw: "issues", Alternatives: []string{"issues"}, Singular: "issue"},
			wantScore:  scoreSingularExact,
			wantReason: MatchReason{Field: searchFieldDomain, QueryTerm: "issues", Alternative: "issue", MatchedValue: "issue", Score: scoreSingularExact},
		},
		{
			name:       "the plural as written scores above its singular",
			entry:      issueTagged,
			term:       searchTerm{Raw: "issues", Alternatives: []string{"issues"}, Singular: "issue"},
			wantScore:  scoreTagExact,
			wantReason: MatchReason{Field: searchFieldTag, QueryTerm: "issues", MatchedValue: "issues", Score: scoreTagExact},
		},
		{
			name:       "an alternative that ties the singular keeps the reason",
			entry:      issueNotes,
			term:       searchTerm{Raw: "issues", Alternatives: []string{"issues", "note"}, Singular: "issue"},
			wantScore:  scoreSingularExact,
			wantReason: MatchReason{Field: searchFieldAction, QueryTerm: "issues", Alternative: "note", MatchedValue: "note", Score: scoreDomainActionWord},
		},
		{
			name:       "the written word of a plural pair on its domain",
			entry:      merge,
			term:       searchTerm{Raw: "merge", Alternatives: []string{"merge"}, Noun: true, Domain: "merge_request"},
			wantScore:  scoreDomainActionExact,
			wantReason: MatchReason{Field: searchFieldDomain, QueryTerm: "merge", MatchedValue: "merge_request", Score: scoreDomainActionExact},
		},
		{
			name:       "the plural of a plural pair on its domain",
			entry:      merge,
			term:       searchTerm{Raw: "requests", Alternatives: []string{"requests"}, Singular: "request", Domain: "merge_request"},
			wantScore:  scoreSingularExact,
			wantReason: MatchReason{Field: searchFieldDomain, QueryTerm: "requests", Alternative: "request", MatchedValue: "merge_request", Score: scoreSingularExact},
		},
		{
			name:       "the verb of a singular pair on its domain",
			entry:      merge,
			term:       searchTerm{Raw: "merge", Alternatives: []string{"merge"}, Noun: true},
			wantScore:  scoreDomainActionWord,
			wantReason: MatchReason{Field: searchFieldAction, QueryTerm: "merge", MatchedValue: "merge", Score: scoreDomainActionWord},
		},
		{
			name:       "the verb of a plural pair on another domain",
			entry:      otherMerge,
			term:       searchTerm{Raw: "merge", Alternatives: []string{"merge"}, Noun: true, Domain: "merge_request"},
			wantScore:  scoreDomainActionWord,
			wantReason: MatchReason{Field: searchFieldAction, QueryTerm: "merge", MatchedValue: "merge", Score: scoreDomainActionWord},
		},
		{
			name:       "the same word when it is a verb",
			entry:      otherMerge,
			term:       searchTerm{Raw: "merge", Alternatives: []string{"merge"}},
			wantScore:  scoreDomainActionExact,
			wantReason: MatchReason{Field: searchFieldAction, QueryTerm: "merge", MatchedValue: "merge", Score: scoreDomainActionExact},
		},
		{
			name:      "a verb of a pair that matches nothing elsewhere",
			entry:     notIssue,
			term:      searchTerm{Raw: "merge", Alternatives: []string{"merge"}, Noun: true, Domain: "merge_request"},
			wantScore: 0,
		},
		{
			name:       "a ref resource on an action that requires a ref",
			entry:      pipelineCreate,
			term:       searchTerm{Raw: "commit", Alternatives: []string{"commit"}, RefResource: true},
			wantScore:  scoreRefResource,
			wantReason: MatchReason{Field: searchFieldRefResource, QueryTerm: "commit", MatchedValue: "ref", Score: scoreRefResource},
		},
		{
			name:       "a ref resource in the plural, a step lower",
			entry:      pipelineCreate,
			term:       searchTerm{Raw: "commits", Alternatives: []string{"commits"}, Singular: "commit", RefResource: true},
			wantScore:  scoreRefResourcePlural,
			wantReason: MatchReason{Field: searchFieldRefResource, QueryTerm: "commits", MatchedValue: "ref", Score: scoreRefResourcePlural},
		},
		{
			name:       "the action's own domain above the ref it requires",
			entry:      branchCreate,
			term:       searchTerm{Raw: "branch", Alternatives: []string{"branch"}, RefResource: true},
			wantScore:  scoreDomainActionExact,
			wantReason: MatchReason{Field: searchFieldDomain, QueryTerm: "branch", MatchedValue: "branch", Score: scoreDomainActionExact},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scoreTermValue(tc.entry, tc.term); got != tc.wantScore {
				t.Errorf("scoreTermValue() = %d, want %d", got, tc.wantScore)
			}
			score, reason := scoreTermWithReason(tc.entry, tc.term)
			if score != tc.wantScore || reason != tc.wantReason {
				t.Errorf("scoreTermWithReason() = %d, %+v, want %d, %+v", score, reason, tc.wantScore, tc.wantReason)
			}
		})
	}
}

// TestScoreEntryWithExplanation_AZeroScoreCarriesNoExplanation verifies that an
// entry the adjustments take down to zero is returned as no match at all, with
// the zero explanation rather than the reasons that cancelled each other.
//
// The fixture lands on exactly zero: the canonical id matches outright for 120,
// and two action words the query never named take 60 each back off. The caller
// in the search path appends only what scores above zero and throws the
// explanation away, so nothing there can tell a populated explanation from an
// empty one; the explain surface calls this function directly, and would report
// a match with reasons and a total of zero.
func TestScoreEntryWithExplanation_AZeroScoreCarriesNoExplanation(t *testing.T) {
	t.Parallel()
	entry := actionEntry{ID: "widget", Document: searchDocument{
		CanonicalID: "widget",
		Domain:      "gadget",
		DomainWords: []string{"gadget"},
		Action:      "widget_alpha_beta",
		ActionWords: []string{"widget", "alpha", "beta"},
	}}
	terms := []searchTerm{{Raw: "widget", Alternatives: []string{"widget"}}}

	score, explanation := scoreEntryWithExplanation(entry, terms)
	if score != 0 {
		t.Fatalf("scoreEntryWithExplanation() score = %d, want 0 for an entry the adjustments cancel", score)
	}
	if !reflect.DeepEqual(explanation, ScoringExplanation{}) {
		t.Errorf("explanation = %+v, want the zero value: a score of zero is not a match to explain", explanation)
	}
}

// TestWordizeSearchDocument_OnlyADocumentWithValuesGetsTheMap verifies the
// precomputed word forms a search reads, and that a document with nothing to
// precompute is left with no map at all.
//
// Nothing else in the suite looks at WordizedValues: the search recomputes the
// same word form on the fly when the map is missing, so dropping the precompute
// changes no answer and only spends the CPU it exists to save. The nil case is
// the half that says the work was skipped rather than done into an empty map.
func TestWordizeSearchDocument_OnlyADocumentWithValuesGetsTheMap(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		document searchDocument
		want     map[string]string
	}{
		"a document with values": {
			document: searchDocument{
				DomainWords:    []string{"merge_request"},
				RequiredParams: []string{"project_id"},
			},
			want: map[string]string{"merge_request": "merge request", "project_id": "project id"},
		},
		"a document with none of the seven fields": {
			document: searchDocument{CanonicalID: "widget.list", Domain: "widget"},
			want:     nil,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			document := tt.document
			wordizeSearchDocument(&document)
			if !reflect.DeepEqual(document.WordizedValues, tt.want) {
				t.Errorf("WordizedValues = %#v, want %#v", document.WordizedValues, tt.want)
			}
		})
	}
}

// schemaWithProperties extracts schema with properties details for schema assertions.
func schemaWithProperties(names ...string) map[string]any {
	properties := make(map[string]any, len(names))
	for _, name := range names {
		properties[name] = map[string]any{"type": "string"}
	}
	return map[string]any{"properties": properties}
}

// TestNormalization_FormattingBranches covers compact helpers that shape
// user-facing dynamic tool output. It verifies deduplication of described
// actions, placeholder selection, confirmation parsing, the empty-result card
// each discovery tool writes, and the hints a one-row find card closes with.
func TestNormalization_FormattingBranches(t *testing.T) {
	t.Run("normalize describe ids trims and deduplicates", func(t *testing.T) {
		got := normalizeDescribeIDs(DescribeInput{Action: " Project.Get ", Actions: []string{"project.get", "", "Issue.List"}})
		want := []string{"project.get", "issue.list"}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("normalizeDescribeIDs() = %v, want %v", got, want)
		}
	})

	t.Run("placeholder selects dates and generic values", func(t *testing.T) {
		if got := placeholderForParam("due_date"); got != exampleDate {
			t.Fatalf("placeholderForParam(date) = %v, want %s", got, exampleDate)
		}
		if got := placeholderForParam("project_id"); got != "group/project" {
			t.Fatalf("placeholderForParam(project_id) = %v, want group/project", got)
		}
		if got := placeholderForParam("title"); got != "value" {
			t.Fatalf("placeholderForParam(title) = %v, want value", got)
		}
	})

	t.Run("explicit confirm parses supported values", func(t *testing.T) {
		cases := []struct {
			name   string
			params map[string]any
			want   bool
		}{
			{name: "nil_params", params: nil, want: false},
			{name: "bool_false", params: map[string]any{"confirm": false}, want: false},
			{name: "bool_true", params: map[string]any{"confirm": true}, want: true},
			{name: "padded_true_string", params: map[string]any{"confirm": " true "}, want: true},
			{name: "yes_string", params: map[string]any{"confirm": "yes"}, want: false},
			{name: "no_string", params: map[string]any{"confirm": "no"}, want: false},
			{name: "int_one", params: map[string]any{"confirm": 1}, want: false},
			{name: "int64_one", params: map[string]any{"confirm": int64(1)}, want: false},
			{name: "float_one", params: map[string]any{"confirm": 1.0}, want: false},
			{name: "int_two", params: map[string]any{"confirm": 2}, want: false},
		}
		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				if got := hasExplicitConfirm(tt.params); got != tt.want {
					t.Fatalf("hasExplicitConfirm(%v) = %v, want %v", tt.params, got, tt.want)
				}
			})
		}
	})

	t.Run("an empty search names the query and what to try instead", func(t *testing.T) {
		want := "## GitLab Catalog: no matching action\n\n" +
			"- **Query**: `zzzz`\n" +
			wantHintsBlock(wantBroaderTermsHint)
		if got := formatSearchOutput(SearchOutput{Query: "zzzz"}); got != want {
			t.Fatalf("formatSearchOutput(empty) = %q, want %q", got, want)
		}
	})

	t.Run("an empty find names the query and what to try instead", func(t *testing.T) {
		want := "## GitLab Catalog: no matching action\n\n" +
			"- **Query**: `zzzz`\n" +
			wantHintsBlock(wantBroaderTermsHint)
		if got := formatFindOutput(FindOutput{Query: "zzzz"}, nil); got != want {
			t.Fatalf("formatFindOutput(empty) = %q, want %q", got, want)
		}
	})

	t.Run("find closes with the execute envelope the caller has to send", func(t *testing.T) {
		want := "## GitLab Catalog: 1 matching action\n\n" +
			"- **Query**: `release link create package asset`\n\n" +
			"| Action ID | Score | Destructive | Required Params |\n" +
			"| --- | --- | --- | --- |\n" +
			"| `release.link_create_batch` | 0 | - | `project_id`, `tag_name`, `links` |\n" +
			wantHintsBlock(wantExecuteNowHint, dynamicExecuteEnvelopeHint, wantStructuredResultsHint)
		got := formatFindOutput(FindOutput{
			Query: "release link create package asset",
			Count: 1,
			Results: []FindResult{{
				ID:             "release.link_create_batch",
				RequiredParams: []string{"project_id", "tag_name", "links"},
			}},
		}, nil)
		if got != want {
			t.Fatalf("formatFindOutput() = %q, want %q", got, want)
		}
	})
}

// TestCopyAnnotations_CopiesBase verifies that the returned annotations are a
// distinct value carrying the base hints, so a caller mutating the result
// cannot reach the shared annotation singletons the dynamic tools register
// from.
func TestCopyAnnotations_CopiesBase(t *testing.T) {
	base := &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true}
	got := copyAnnotations(base)
	if got == nil || !got.ReadOnlyHint || !got.IdempotentHint {
		t.Fatalf("copyAnnotations(base) = %+v, want copied read-only annotation", got)
	}
	if got == base {
		t.Fatal("copyAnnotations returned the base pointer instead of a copy")
	}
	got.ReadOnlyHint = false
	if !base.ReadOnlyHint {
		t.Fatal("mutating the copy changed the base annotations")
	}
}

// TestAddServiceAccountActionTags_TagShapes verifies that service account action
// tags include the expected resource identifier prefix and verb-specific tags.
func TestAddServiceAccountActionTags_TagShapes(t *testing.T) {
	cases := []struct {
		domain string
		action string
		want   []string
	}{
		{
			domain: "group",
			action: "service_account_list",
			want:   []string{"group service account", "group service accounts", "group service account list", "list group service accounts"},
		},
		{
			domain: "project",
			action: "service_account_create",
			want:   []string{"project service account", "project service accounts", "project service account create", "create project service account"},
		},
		{
			domain: "group",
			action: "service_account_update",
			want:   []string{"group service account", "group service accounts", "group service account update", "update group service account"},
		},
		{
			domain: "group",
			action: "service_account_delete",
			want:   []string{"group service account", "group service accounts", "group service account delete", "delete group service account"},
		},
		{
			// Unknown action still produces base resource tags.
			domain: "project",
			action: "service_account_unknown",
			want:   []string{"project service account", "project service accounts"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.domain+"/"+tc.action, func(t *testing.T) {
			var got []string
			add := func(values ...string) { got = append(got, values...) }
			addServiceAccountActionTags(add, tc.domain, tc.action)
			for _, want := range tc.want {
				if !slices.Contains(got, want) {
					t.Fatalf("addServiceAccountActionTags() tags = %v, want %q", got, want)
				}
			}
		})
	}
}

// TestAddServiceAccountPATActionTags_TagShapes verifies that a service
// account token action is tagged with the scoped resource name and, when its
// name carries a verb suffix, with the scoped "pat <verb>" phrase; an action
// with no verb suffix still carries the resource tag. That nothing more is
// added without a verb is held by the test below, which compares the whole
// list.
func TestAddServiceAccountPATActionTags_TagShapes(t *testing.T) {
	cases := []struct {
		domain string
		action string
		want   []string
	}{
		{
			domain: "group",
			action: "service_account_pat_rotate",
			want:   []string{"group service account personal access token", "group service account pat rotate"},
		},
		{
			domain: "project",
			action: "service_account_pat_list",
			want:   []string{"project service account personal access token", "project service account pat list"},
		},
		{
			// No recognized verb suffix — still produces base tags.
			domain: "group",
			action: "service_account_pat",
			want:   []string{"group service account personal access token"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.domain+"/"+tc.action, func(t *testing.T) {
			var got []string
			add := func(values ...string) { got = append(got, values...) }
			addServiceAccountPATActionTags(add, tc.domain, tc.action)
			for _, want := range tc.want {
				if !slices.Contains(got, want) {
					t.Fatalf("addServiceAccountPATActionTags() tags = %v, want %q", got, want)
				}
			}
		})
	}
}

// TestAddServiceAccountPATActionTags_StopsAtTheBaseTagsWithoutAVerb verifies
// that an action with no service_account_pat_ verb suffix, and one whose suffix
// is empty, both stop after the base tags.
//
// The verb is spliced into five phrases, so going on without one publishes tags
// with a hole in them ("group service account pat ") and phrases that begin
// with a blank word, which are matched by queries they have nothing to do with.
func TestAddServiceAccountPATActionTags_StopsAtTheBaseTagsWithoutAVerb(t *testing.T) {
	base := []string{
		"group service account personal access token",
		"group service account personal access tokens",
		"group service account pat",
		"group service account token",
	}
	cases := []struct {
		name   string
		action string
	}{
		{name: "no verb suffix at all", action: "service_account_pat"},
		{name: "an empty verb suffix", action: "service_account_pat_"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			add := func(values ...string) { got = append(got, values...) }
			addServiceAccountPATActionTags(add, "group", tc.action)
			if !slices.Equal(got, base) {
				t.Fatalf("addServiceAccountPATActionTags(%q) tags = %v, want only the base tags %v", tc.action, got, base)
			}
		})
	}
}

// TestScoreIntentFunctions_ReturnFalseForNonMatchingEntries verifies that each
// intent-scoring helper returns zero when the entry does not match the domain or
// action it targets.
func TestScoreIntentFunctions_ReturnFalseForNonMatchingEntries(t *testing.T) {
	unrelated := actionEntry{
		Domain: "issue",
		Action: "list",
		Document: searchDocument{
			Domain:      "issue",
			Action:      "list",
			CanonicalID: "issue.list",
		},
	}
	unrelated.Document.DomainWords = splitSearchFieldWords("issue")
	unrelated.Document.ActionWords = splitSearchFieldWords("list")

	terms := normalizeSearchTerms("compare refs release list security review discover project search projects")

	if v := scoreCompareRefsIntentValue(unrelated, terms); v != 0 {
		t.Fatalf("scoreCompareRefsIntentValue(unrelated) = %d, want 0", v)
	}
	if v := scorePluralListIntentValue(unrelated, terms); v != 0 {
		t.Fatalf("scorePluralListIntentValue(unrelated) = %d, want 0", v)
	}
	if v := scoreProjectGetIntentValue(unrelated, terms); v != 0 {
		t.Fatalf("scoreProjectGetIntentValue(unrelated) = %d, want 0", v)
	}
	if v := scoreSearchProjectsIntentValue(unrelated, terms); v != 0 {
		t.Fatalf("scoreSearchProjectsIntentValue(unrelated) = %d, want 0", v)
	}
	if v := scoreServiceAccountIntentValue(unrelated, terms); v != 0 {
		t.Fatalf("scoreServiceAccountIntentValue(unrelated) = %d, want 0", v)
	}

	// Test the (int, MatchReason) variants return zero and empty reason.
	if score, reason := scoreCompareRefsIntent(unrelated, terms); score != 0 || reason != (MatchReason{}) {
		t.Fatalf("scoreCompareRefsIntent(unrelated) = %d, %v, want 0, empty", score, reason)
	}
	if score, reason := scorePluralListIntent(unrelated, terms); score != 0 || reason != (MatchReason{}) {
		t.Fatalf("scorePluralListIntent(unrelated) = %d, %v, want 0, empty", score, reason)
	}
	if score, reason := scoreProjectGetIntent(unrelated, terms); score != 0 || reason != (MatchReason{}) {
		t.Fatalf("scoreProjectGetIntent(unrelated) = %d, %v, want 0, empty", score, reason)
	}
	if score, reason := scoreSearchProjectsIntent(unrelated, terms); score != 0 || reason != (MatchReason{}) {
		t.Fatalf("scoreSearchProjectsIntent(unrelated) = %d, %v, want 0, empty", score, reason)
	}
	if score, reason := scoreServiceAccountIntent(unrelated, terms); score != 0 || reason != (MatchReason{}) {
		t.Fatalf("scoreServiceAccountIntent(unrelated) = %d, %v, want 0, empty", score, reason)
	}
}

// TestScoreVerbIntentFor_AdjustsByWhatTheQueryAskedAndWhatTheActionDoes pins
// each verb-intent branch at the value it adjusts by, and pins that an
// adjustment of zero comes back with no reason attached.
//
// This is the adjustment that keeps "show me the projects" from surfacing
// project.delete, so the sizes are the behavior: a read intent penalizes a
// destructive action by the full penalty and a merely writing one by half,
// which is what lets an update still rank behind a read without being buried
// under it. The diagnostic branch answers to two different tests because a
// diagnostic action is not always a read one: "lint" and "health" carry no
// read verb, and a branch that required both would leave a query for a broken
// pipeline ranking the lint action no higher than anything else.
func TestScoreVerbIntentFor_AdjustsByWhatTheQueryAskedAndWhatTheActionDoes(t *testing.T) {
	t.Parallel()
	destructive := scoringEntry("project.delete", "project", "delete")
	destructive.Destructive = true

	cases := []struct {
		name   string
		entry  actionEntry
		intent verbIntent
		want   int
	}{
		{name: "a query with no verb at all", entry: scoringEntry("project.get", "project", "get")},
		{name: "a read intent on a read action", entry: scoringEntry("project.get", "project", "get"), intent: verbIntentRead, want: scoreVerbIntentBoost},
		{name: "a read intent on a writing action", entry: scoringEntry("project.create", "project", "create"), intent: verbIntentRead, want: -scoreVerbIntentPenalty / 2},
		{name: "a read intent on a destructive action", entry: destructive, intent: verbIntentRead, want: -scoreVerbIntentPenalty},
		{name: "a write intent on a writing action", entry: scoringEntry("project.create", "project", "create"), intent: verbIntentWrite, want: scoreVerbIntentBoost},
		{name: "a write intent on a read action", entry: scoringEntry("project.get", "project", "get"), intent: verbIntentWrite},
		{name: "a workflow intent on a workflow action", entry: scoringEntry("pipeline.retry", "pipeline", "retry"), intent: verbIntentWorkflow, want: scoreVerbIntentBoost},
		{name: "a workflow intent on a read action", entry: scoringEntry("project.get", "project", "get"), intent: verbIntentWorkflow},
		{name: "a diagnostic intent on a diagnostic action that is no read", entry: scoringEntry("ci_lint.lint", "ci_lint", "lint"), intent: verbIntentDiagnostic, want: scoreVerbIntentBoost},
		{name: "a diagnostic intent on a read action", entry: scoringEntry("project.get", "project", "get"), intent: verbIntentDiagnostic, want: scoreVerbIntentBoost},
		{name: "a diagnostic intent on neither", entry: scoringEntry("project.create", "project", "create"), intent: verbIntentDiagnostic},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			adjustment, reason := scoreVerbIntentFor(tc.entry, tc.intent, nil)
			if adjustment != tc.want {
				t.Fatalf("scoreVerbIntentFor(%q, %s) = %d, want %d", tc.entry.ID, tc.intent, adjustment, tc.want)
			}
			if tc.want == 0 {
				if reason != (MatchReason{}) {
					t.Fatalf("reason = %+v, want none for an adjustment of zero", reason)
				}
				return
			}
			if reason.Field != searchFieldVerbIntent || reason.Score != tc.want || reason.MatchedValue != tc.entry.Action {
				t.Fatalf("reason = %+v, want the verb intent field carrying %d for %q", reason, tc.want, tc.entry.Action)
			}
		})
	}
}

// TestScoreDestructiveVerbAdjustment_SeparatesTheNamedVerbsFromTheRest pins
// what a destructive query does to an action: nothing when the action destroys
// nothing, a penalty when the query names no resource the action is about, the
// plain boost for a destructive action, and the tripled boost for the three
// verbs a caller types when they mean exactly this action.
//
// Two facts about the first guard are worth keeping apart, because either
// alone would drop half the destructive catalog: an action can be marked
// destructive under a name that says nothing ("purge_all"), and an action can
// be named "delete" without the catalog marking it so. The query that names no
// resource is the one protecting a bare "delete" from ranking every destructive
// action in the catalog above everything else.
func TestScoreDestructiveVerbAdjustment_SeparatesTheNamedVerbsFromTheRest(t *testing.T) {
	t.Parallel()
	markedButNotNamed := scoringEntry("project.purge_all", "project", "purge_all")
	markedButNotNamed.Destructive = true

	cases := []struct {
		name  string
		entry actionEntry
		terms []searchTerm
		want  int
	}{
		{name: "an action that destroys nothing", entry: scoringEntry("project.get", "project", "get"), terms: searchTermsFromWords("delete", "project")},
		{name: "a destructive name the catalog did not mark", entry: scoringEntry("project.delete", "project", "delete"), terms: searchTermsFromWords("delete", "project"), want: scoreVerbIntentBoost * 3},
		{name: "a marked action under a name that says nothing", entry: markedButNotNamed, terms: searchTermsFromWords("purge", "project"), want: scoreVerbIntentBoost},
		{name: "a query naming no resource at all", entry: scoringEntry("project.delete", "project", "delete"), terms: searchTermsFromWords("zzzzzzzz"), want: -scoreVerbIntentPenalty},
		{name: "remove", entry: scoringEntry("runner.remove", "runner", "remove"), terms: searchTermsFromWords("remove", "runner"), want: scoreVerbIntentBoost * 3},
		{name: "revoke", entry: scoringEntry("token.revoke", "token", "revoke"), terms: searchTermsFromWords("revoke", "token"), want: scoreVerbIntentBoost * 3},
		{name: "destroy, which is destructive but is not one of the three", entry: scoringEntry("widget.destroy", "widget", "destroy"), terms: searchTermsFromWords("destroy", "widget"), want: scoreVerbIntentBoost},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := scoreDestructiveVerbAdjustment(tc.entry, tc.terms, documentForEntry(tc.entry))
			if got != tc.want {
				t.Fatalf("scoreDestructiveVerbAdjustment(%q) = %d, want %d", tc.entry.ID, got, tc.want)
			}
		})
	}
}

// TestScoreRequiredParamSignals_WeighsARequiredParamAboveAnOptionalOne pins the
// parameter signal at both grains: the score the silent scorer adds and the
// reasons the explaining one reports beside it.
//
// A query that names a parameter is naming the call it wants to make, and a
// required parameter says so twice as loudly as an optional one, which is what
// separates issue.get from issue.list when the caller mentions an issue_iid.
// The reason carries the synonym it matched through only when that differs from
// what the caller typed, so an explanation never claims the caller wrote a word
// the expansion supplied.
func TestScoreRequiredParamSignals_WeighsARequiredParamAboveAnOptionalOne(t *testing.T) {
	t.Parallel()
	entry := actionEntry{Document: searchDocument{
		CanonicalID:    "issue.list",
		Domain:         "issue",
		Action:         "list",
		RequiredParams: []string{"project_id"},
		OptionalParams: []string{"search"},
	}}

	cases := []struct {
		name            string
		terms           []searchTerm
		want            int
		wantField       string
		wantMatched     string
		wantAlternative string
	}{
		{
			name:        "a required parameter the caller named",
			terms:       searchTermsFromWords("project_id"),
			want:        scoreRequiredParamBoost,
			wantField:   searchFieldRequiredParam,
			wantMatched: "project_id",
		},
		{
			name:        "an optional parameter the caller named",
			terms:       searchTermsFromWords("search"),
			want:        scoreRequiredParamBoost / 2,
			wantField:   searchFieldOptionalParam,
			wantMatched: "search",
		},
		{
			name:            "a required parameter reached through a synonym",
			terms:           []searchTerm{{Raw: "identifier", Alternatives: []string{"project_id"}}},
			want:            scoreRequiredParamBoost,
			wantField:       searchFieldRequiredParam,
			wantMatched:     "project_id",
			wantAlternative: "project_id",
		},
		{
			name:  "a term naming no parameter",
			terms: searchTermsFromWords("zzzzzzzz"),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := scoreRequiredParamSignalValue(entry, tc.terms); got != tc.want {
				t.Fatalf("scoreRequiredParamSignalValue() = %d, want %d", got, tc.want)
			}
			total, reasons := scoreRequiredParamSignals(entry, tc.terms)
			if total != tc.want {
				t.Fatalf("scoreRequiredParamSignals() total = %d, want %d", total, tc.want)
			}
			if tc.want == 0 {
				if len(reasons) != 0 {
					t.Fatalf("reasons = %+v, want none", reasons)
				}
				return
			}
			if len(reasons) != 1 {
				t.Fatalf("reasons = %+v, want one", reasons)
			}
			want := MatchReason{
				Field:        tc.wantField,
				QueryTerm:    tc.terms[0].Raw,
				MatchedValue: tc.wantMatched,
				Alternative:  tc.wantAlternative,
				Score:        tc.want,
			}
			if reasons[0] != want {
				t.Fatalf("reason = %+v, want %+v", reasons[0], want)
			}
		})
	}
}

// TestCompactParamList_EdgeCases verifies all branches of compactParamList:
// empty params, within limit, exactly at limit, and truncated with overflow.
// An empty list renders as nothing, so the alternatives a call needs instead
// can stand in its place without a "none" in front of them.
func TestCompactParamList_EdgeCases(t *testing.T) {
	tests := []struct {
		name   string
		params []string
		limit  int
		want   string
	}{
		{
			name:   "empty params render as nothing",
			params: []string{},
			limit:  5,
			want:   "",
		},
		{
			name:   "nil params render as nothing",
			params: nil,
			limit:  5,
			want:   "",
		},
		{
			name:   "params within limit returns backtick list",
			params: []string{"project_id", "issue_iid"},
			limit:  5,
			want:   "`project_id`, `issue_iid`",
		},
		{
			name:   "params at limit returns full list",
			params: []string{"a", "b", "c"},
			limit:  3,
			want:   "`a`, `b`, `c`",
		},
		{
			name:   "params over limit truncates with and N more",
			params: []string{"a", "b", "c", "d"},
			limit:  2,
			want:   "`a`, `b`, and 2 more",
		},
		{
			name:   "limit zero returns full list",
			params: []string{"x", "y"},
			limit:  0,
			want:   "`x`, `y`",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := compactParamList(tc.params, tc.limit)
			if got != tc.want {
				t.Fatalf("compactParamList(%v, %d) = %q, want %q", tc.params, tc.limit, got, tc.want)
			}
		})
	}
}

// BenchmarkFind_PathologicalQuery measures the worst queries a caller can now
// send, in two shapes. Words that match nothing: the lexical pass returns
// nothing, the fuzzy pass runs over the whole catalog, and the segmented pass
// runs one more pass per window. And plurals of words the catalog spells,
// which cost more memory from a handful of words on and the most of all at
// the length bound: each reaches a domain or an action through its singular,
// so every pass is handed a large candidate set, and a plural is shorter than
// a nonsense word, so more of them fit. Two of them cost less than two
// nonsense words, which leave the fuzzy pass the whole catalog to edit
// against.
//
// It exists because that cost was unbounded. A query was accepted at whatever
// length a 4 MiB request body allows, which is hundreds of thousands of words,
// and the cost grows with the word count times the size of the catalog. The
// cases at [MaxSearchQueryLength] are the ceiling a caller can now reach, and
// they are here so a change to the scorer cannot quietly raise it: the shorter
// cases beside them are the shape of the growth. The plurals were added with
// the rule that matches a plural to its singular (issue 1121), when they
// became the costlier shape; a benchmark of the nonsense words alone would
// have reported a ceiling the tool no longer has.
func BenchmarkFind_PathologicalQuery(b *testing.B) {
	registry := benchmarkRegistry(b)
	ctx := context.Background()

	// Nonsense words of a realistic length, none of which is a catalog token,
	// so nothing prunes the candidate set at any stage. Each ends in "ies",
	// so the plural rule tries all three singulars of every word before it
	// finds none in the catalog: a word that did not end in "s" would leave
	// that cost out of the ceiling this measures.
	nonsense := func(i int) string { return fmt.Sprintf("zqx%04dies", i) }
	// Plurals whose singular is a domain or action word of the Free catalog,
	// distinct so no window of the segmented pass repeats another.
	plurals := []string{
		"issues", "branches", "pipelines", "requests", "projects", "groups", "labels", "milestones",
		"jobs", "releases", "tags", "tokens", "users", "members", "commits", "notes",
		"discussions", "runners", "packages", "variables", "environments", "deployments", "snippets", "wikis",
		"entities", "repositories", "retries", "keys", "hooks", "badges", "boards", "approvals",
	}
	plural := func(i int) string { return plurals[i%len(plurals)] }
	queryOf := func(word func(int) string, words int) string {
		parts := make([]string, 0, words)
		for i := range words {
			parts = append(parts, word(i))
		}
		return strings.Join(parts, " ")
	}
	// The longest query the tool accepts, built by filling to the character
	// bound rather than by counting words, since that bound is what a caller
	// is held to.
	atLimit := func(word func(int) string) string {
		query := ""
		for i := 0; ; i++ {
			next := query
			if next != "" {
				next += " "
			}
			next += word(i)
			if len(next) > MaxSearchQueryLength {
				return query
			}
			query = next
		}
	}

	cases := []struct {
		name  string
		query string
	}{
		{name: "two_words", query: queryOf(nonsense, 2)},
		{name: "eight_words", query: queryOf(nonsense, 8)},
		{name: "at_the_length_limit", query: atLimit(nonsense)},
		{name: "two_plurals", query: queryOf(plural, 2)},
		{name: "eight_plurals", query: queryOf(plural, 8)},
		{name: "plurals_at_the_length_limit", query: atLimit(plural)},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			if overLength(tc.query) {
				b.Fatalf("benchmark query is %d characters, above the %d the tool accepts", utf8.RuneCountInString(tc.query), MaxSearchQueryLength)
			}
			input := FindInput{Query: tc.query, Limit: 20}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, _, err := registry.Find(ctx, nil, input); err != nil {
					b.Fatalf("Find() error: %v", err)
				}
			}
		})
	}
}

// BenchmarkSearch_BaselineMetaCatalog measures dynamic search throughput and
// allocations against the captured meta catalog plus standalone routes. It
// preserves the benchmark coverage migrated from register_benchmark_test.go.
func BenchmarkSearch_BaselineMetaCatalog(b *testing.B) {
	registry := benchmarkRegistry(b)
	ctx := context.Background()

	queries := []string{
		"merge request list open author project",
		"list open issues",
		"pipeline run trigger",
		"ci variable secret",
		"project delete",
		"discover project from remote",
		"merje requesy", // Known low-signal typo-heavy query kept in the baseline until fuzzy matching handles both misspelled terms.
	}
	allowZero := map[string]bool{
		// TODO(dynamic-search): remove this exception when fuzzy matching can recover both malformed terms.
		"merje requesy": true,
	}

	for _, query := range queries {
		b.Run(benchmarkName(query), func(b *testing.B) {
			input := SearchInput{Query: query, Limit: 20}
			b.ReportAllocs()
			b.ResetTimer()

			for range b.N {
				result, output, err := registry.Search(ctx, nil, input)
				if err != nil {
					b.Fatalf("Search() error: %v", err)
				}
				if result == nil || result.IsError {
					b.Fatalf("Search() result = %+v, want non-error", result)
				}
				if output.Count == 0 && !allowZero[query] {
					b.Fatalf("Search() output.Count = 0 for query %q", query)
				}
			}
		})
	}
}

// BenchmarkSearch_FieldAwareIndex compares indexed candidate scoring against
// the previous full-scan scoring path for representative lexical queries.
func BenchmarkSearch_FieldAwareIndex(b *testing.B) {
	registry := benchmarkRegistry(b)
	queries := []string{
		"merge request list open author project",
		"list open issues",
		"project delete",
	}

	ctx := b.Context()
	for _, query := range queries {
		terms := normalizeSearchTerms(query)
		b.Run(benchmarkName(query)+"/indexed", func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				scored, err := registry.scoredMatches(ctx, terms, scoreEntryWithExplanation)
				if err != nil {
					b.Fatalf("scoredMatches(%q) error: %v", query, err)
				}
				matches := sortAndLimitMatches(scored, 20)
				if len(matches) == 0 {
					b.Fatalf("indexed search returned no matches for %q", query)
				}
			}
		})
		b.Run(benchmarkName(query)+"/full_scan", func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				matches := sortAndLimitMatches(fullScanScoredMatches(registry.entries, terms, scoreEntryWithExplanation), 20)
				if len(matches) == 0 {
					b.Fatalf("full scan returned no matches for %q", query)
				}
			}
		})
	}
}

// benchmarkRegistry supports benchmark registry assertions in dynamic tests.
func benchmarkRegistry(b *testing.B) *Registry {
	b.Helper()

	catalog, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{IncludeMCP: true})
	if err != nil {
		b.Fatalf("BuildActionCatalog() error: %v", err)
	}
	catalog, err = AddStandaloneCatalog(catalog, nil, StandaloneOptions{})
	if err != nil {
		b.Fatalf("AddStandaloneCatalog() error = %v", err)
	}
	registry := NewRegistryFromCatalog(catalog)
	if len(registry.entries) == 0 {
		b.Fatal("benchmark registry is empty")
	}

	b.Logf("benchmark registry entries: %d", len(registry.entries))
	return registry
}

// benchmarkName supports benchmark name assertions in dynamic tests.
func benchmarkName(query string) string {
	parts := strings.Fields(strings.ToLower(query))
	if len(parts) == 0 {
		return "empty"
	}
	return "q_" + strings.Join(parts, "_")
}

// logRanking renders the ranked head of a result set for failure diagnostics.
func logRanking(t *testing.T, query string, results []SearchResult) {
	t.Helper()
	t.Logf("query %q ranking:", query)
	for i, r := range results {
		t.Logf("  %d. %s (score=%d)", i+1, r.ID, r.Score)
	}
}

// TestIntentBoost_SearchCodeSurfacesForCodeQueries verifies that explicit code
// searches rank search.code first even when the query also names a project or
// repository path. These are the exact phrasings from surface-eval task MT-032,
// where match-ratio scaling previously buried search.code below search.projects
// and repository.tree.
func TestIntentBoost_SearchCodeSurfacesForCodeQueries(t *testing.T) {
	t.Parallel()
	catalog, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{Enterprise: true, IncludeMCP: true})
	if err != nil {
		t.Fatalf("build action catalog: %v", err)
	}
	reg := NewRegistryFromCatalog(catalog)
	queries := []string{
		"search code in project my-org/tools/gitlab-mcp-server for RegisterMCPMeta using project_id",
		"search code for func RegisterMCPMeta in project my-org/tools/gitlab-mcp-server",
		"search code contents for RegisterMCPMeta in repository my-org/tools/gitlab-mcp-server",
	}
	for _, query := range queries {
		t.Run(query[:min(len(query), 60)], func(t *testing.T) {
			t.Parallel()
			_, out, searchErr := reg.Search(context.Background(), nil, SearchInput{Query: query, Limit: 5})
			if searchErr != nil {
				t.Fatalf("search: %v", searchErr)
			}
			if len(out.Results) == 0 {
				t.Fatal("no results")
			}
			if out.Results[0].ID != "search.code" {
				logRanking(t, query, out.Results)
				t.Errorf("top result = %q, want search.code", out.Results[0].ID)
			}
		})
	}
}

// TestIntentBoost_CurrentUserSurfacesForIdentityQueries verifies user.current
// ranks first for current-user phrasings (surface-eval task MT-203). The
// canonical alias "current user" is multi-word and never reaches the
// exact-alias score on word-tokenized queries, so user.get and member-get
// actions previously outranked it.
func TestIntentBoost_CurrentUserSurfacesForIdentityQueries(t *testing.T) {
	t.Parallel()
	catalog, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{Enterprise: true, IncludeMCP: true})
	if err != nil {
		t.Fatalf("build action catalog: %v", err)
	}
	reg := NewRegistryFromCatalog(catalog)
	queries := []string{
		"current user info get",
		"get current user profile",
		"show the authenticated user account",
	}
	for _, query := range queries {
		t.Run(query, func(t *testing.T) {
			t.Parallel()
			_, out, searchErr := reg.Search(context.Background(), nil, SearchInput{Query: query, Limit: 5})
			if searchErr != nil {
				t.Fatalf("search: %v", searchErr)
			}
			if len(out.Results) == 0 {
				t.Fatal("no results")
			}
			if out.Results[0].ID != "user.current" {
				logRanking(t, query, out.Results)
				t.Errorf("top result = %q, want user.current", out.Results[0].ID)
			}
		})
	}
}

// TestIntentBoost_ControlsNotHijacked verifies the new explicit-intent boosts do
// not fire for queries whose intent is genuinely project search, get-user-by-id,
// or user listing. It asserts the boosted action is not promoted to the top,
// rather than a specific winner, so it stays robust to unrelated ranking
// changes.
func TestIntentBoost_ControlsNotHijacked(t *testing.T) {
	t.Parallel()
	catalog, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{Enterprise: true, IncludeMCP: true})
	if err != nil {
		t.Fatalf("build action catalog: %v", err)
	}
	reg := NewRegistryFromCatalog(catalog)
	cases := []struct {
		query     string
		forbidden string
	}{
		{"search projects named platform", "search.code"},
		{"find repositories matching backend", "search.code"},
		{"get user by id 42", "user.current"},
		{"list all users in the group", "user.current"},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			t.Parallel()
			_, out, searchErr := reg.Search(context.Background(), nil, SearchInput{Query: tc.query, Limit: 5})
			if searchErr != nil {
				t.Fatalf("search: %v", searchErr)
			}
			if len(out.Results) == 0 {
				t.Fatal("no results")
			}
			if out.Results[0].ID == tc.forbidden {
				logRanking(t, tc.query, out.Results)
				t.Errorf("query %q: top result must not be %q", tc.query, tc.forbidden)
			}
		})
	}
}

// TestIntentScorers_MatchReasonReturnedWhenIntentFires verifies that the
// intent scorer functions return a non-empty MatchReason when the intent
// signal fires. This covers the MatchReason construction paths that integration
// tests exercise implicitly but unit-coverage tools only see when called
// directly with a matching entry.
func TestIntentScorers_MatchReasonReturnedWhenIntentFires(t *testing.T) {
	t.Parallel()
	catalog, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{Enterprise: true, IncludeMCP: true})
	if err != nil {
		t.Fatalf("build action catalog: %v", err)
	}
	entries := NewRegistryFromCatalog(catalog).entries

	find := func(domain, action string) actionEntry {
		t.Helper()
		for _, e := range entries {
			d := documentForEntry(e)
			if d.Domain == domain && d.Action == action {
				return e
			}
		}
		t.Fatalf("entry %s.%s not found in catalog", domain, action)
		return actionEntry{}
	}

	t.Run("scoreSearchCodeIntent", func(t *testing.T) {
		t.Parallel()
		e := find("search", "code")
		terms := normalizeSearchTerms("search code in project my-org/tools for func Foo")
		score, reason := scoreSearchCodeIntent(e, terms)
		if score == 0 {
			t.Error("expected non-zero score for search.code with search+code signal")
		}
		if reason.MatchedValue == "" {
			t.Error("expected non-empty MatchReason.MatchedValue")
		}
	})

	t.Run("scoreCurrentUserIntent", func(t *testing.T) {
		t.Parallel()
		e := find("user", "current")
		terms := normalizeSearchTerms("current user profile")
		score, reason := scoreCurrentUserIntent(e, terms)
		if score == 0 {
			t.Error("expected non-zero score for user.current with current+user signal")
		}
		if reason.MatchedValue == "" {
			t.Error("expected non-empty MatchReason.MatchedValue")
		}
	})

	t.Run("scoreCurrentUserIntentValue_noIdentity", func(t *testing.T) {
		t.Parallel()
		e := find("user", "current")
		// "current" present but no identity noun → must return 0
		terms := normalizeSearchTerms("show current pipeline status")
		score := scoreCurrentUserIntentValue(e, terms)
		if score != 0 {
			t.Errorf("expected 0 for current without identity noun, got %d", score)
		}
	})
}

// scoringEntry builds a searchDocument-shaped actionEntry suitable for
// invoking intent-scoring helpers without requiring the full registry fixture.
// The Document is populated so documentForEntry returns the supplied fields.
func scoringEntry(canonicalID, domain, action string) actionEntry {
	entry := actionEntry{
		ID:     canonicalID,
		Domain: domain,
		Action: action,
		Document: searchDocument{
			CanonicalID: canonicalID,
			Domain:      domain,
			Action:      action,
		},
	}
	entry.Document.DomainWords = splitSearchFieldWords(domain)
	entry.Document.ActionWords = splitSearchFieldWords(action)
	entry.Document.IDWords = splitSearchFieldWords(canonicalID)
	return entry
}

// TestAddProtectionTags_NonGroupProtectedEnv verifies that protected
// environment actions outside the group domain still register the protected
// environment aliases (aliasProtectedEnvironment/aliasEnvironmentProtection)
// without falling through to the default branch.
func TestAddProtectionTags_NonGroupProtectedEnv(t *testing.T) {
	cases := []struct {
		name   string
		id     string
		domain string
		action string
		want   []string
	}{
		{
			name:   "project protected environment uses alias only",
			id:     "project.protected_environment_list",
			domain: "project",
			action: "protected_environment_list",
			want:   []string{"protected environment", "environment protection"},
		},
		{
			name:   "branch protect action",
			id:     "branch.protect",
			domain: "branch",
			action: "protect",
			want:   []string{"protected branch", "branch protection"},
		},
		{
			name:   "branch get_protected action",
			id:     "branch.get_protected",
			domain: "branch",
			action: "get_protected",
			want:   []string{"protected branch", "branch protection"},
		},
		{
			name:   "branch unprotect action",
			id:     "branch.unprotect",
			domain: "branch",
			action: "unprotect",
			want:   []string{"protected branch", "branch protection"},
		},
		{
			name:   "branch update_protected action",
			id:     "branch.update_protected",
			domain: "branch",
			action: "update_protected",
			want:   []string{"protected branch", "branch protection"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			add := func(values ...string) { got = append(got, values...) }
			if !addProtectionTags(add, tc.id, tc.domain, tc.action) {
				t.Fatalf("addProtectionTags() returned false, want true for id %q", tc.id)
			}
			for _, want := range tc.want {
				if !slices.Contains(got, want) {
					t.Fatalf("addProtectionTags() tags = %v, want %q", got, want)
				}
			}
		})
	}
}

// actionTaggerCase describes one branch of an action tagger: the identifiers it
// is handed, whether the tagger should claim them, and tags that must or must
// not come out of it.
type actionTaggerCase struct {
	name    string
	id      string
	domain  string
	action  string
	matched bool
	want    []string
	absent  []string
}

// runActionTaggerCases drives one tagger over its cases.
//
// Each tagger claims an action by returning true, which stops the chain, so
// what it claims matters as much as what it tags: a tagger that claims an
// action belonging to a later one silently takes that action's tags away.
func runActionTaggerCases(t *testing.T, tagger actionTagger, cases []actionTaggerCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			matched := tagger(func(values ...string) { got = append(got, values...) }, tc.id, tc.domain, tc.action)
			if matched != tc.matched {
				t.Fatalf("tagger(%q, %q, %q) claimed = %t, want %t (tags %v)", tc.id, tc.domain, tc.action, matched, tc.matched, got)
			}
			if !matched && len(got) != 0 {
				t.Errorf("tags = %v, want none from a tagger that did not claim the action", got)
			}
			for _, want := range tc.want {
				if !slices.Contains(got, want) {
					t.Errorf("tags = %v, want %q", got, want)
				}
			}
			for _, absent := range tc.absent {
				if slices.Contains(got, absent) {
					t.Errorf("tags = %v, want %q absent", got, absent)
				}
			}
		})
	}
}

// TestTagAppender_NormalizesValuesAndDropsBlankOnes verifies the collector every
// tagger writes through: it trims and lowercases each value and keeps nothing
// that is blank.
//
// Tags are matched against a lowercased query, so an untrimmed or capitalized
// tag matches nothing, and a blank one sits in the index costing a comparison
// per search while matching nothing either.
func TestTagAppender_NormalizesValuesAndDropsBlankOnes(t *testing.T) {
	var tags []string
	add := tagAppender(&tags)

	add("  Protected Environment ", "", "   ", "MR")

	if !slices.Equal(tags, []string{"protected environment", "mr"}) {
		t.Fatalf("tagAppender() tags = %v, want the normalized non-blank values", tags)
	}
}

// TestAddIDPatternTags_ClaimsOnlyTheIDShapesItRecognizes verifies the tagger
// keyed on the canonical ID: each pattern claims its own actions, and the
// scoped ones claim them only in the domain they name.
//
// Two of these branches read an ID pattern AND a domain, which is what keeps a
// group member action out of the project member phrases and a service account
// action out of both when it belongs to neither scope. Losing either half sends
// a search for "group membership" to the project action.
//
// The access token branch reads three ID patterns, one per token scope, and
// each is claimed on its own: a project case alone cannot tell "any of the
// three" from "the project one, or both of the others", and under the second
// reading every group and personal token action loses the access token
// phrases while the project ones keep them.
func TestAddIDPatternTags_ClaimsOnlyTheIDShapesItRecognizes(t *testing.T) {
	runActionTaggerCases(t, addIDPatternTags, []actionTaggerCase{
		{name: "hook id", id: "project.hook_add", domain: "project", action: "hook_add", matched: true, want: []string{"webhook"}},
		{name: "deploy key id", id: "project.deploy_key_list", domain: "project", action: "deploy_key_list", matched: true, want: []string{"deploy key"}},
		{name: "deploy token id", id: "project.deploy_token_list", domain: "project", action: "deploy_token_list", matched: true, want: []string{"deploy token"}},
		{name: "member id in the project domain", id: "project.member_list", domain: "project", action: "member_list", matched: true, want: []string{"project member"}, absent: []string{"group member"}},
		{name: "member id in the group domain", id: "group.member_list", domain: "group", action: "member_list", matched: true, want: []string{"group member"}, absent: []string{"project member"}},
		{name: "member id in an unrelated domain", id: "epic.member_list", domain: "epic", action: "member_list"},
		{name: "service account pat id", id: "group.service_account_pat_rotate", domain: "group", action: "service_account_pat_rotate", matched: true, want: []string{"group service account pat rotate"}},
		{name: "service account id in the project domain", id: "project.service_account_list", domain: "project", action: "service_account_list", matched: true, want: []string{"project service account"}},
		{name: "service account id in the group domain", id: "group.service_account_list", domain: "group", action: "service_account_list", matched: true, want: []string{"group service account"}},
		{name: "service account id in an unrelated domain", id: "user.service_account_list", domain: "user", action: "service_account_list"},
		{name: "discover project domain", id: "discover_project.resolve", domain: "discover_project", action: "resolve", matched: true, want: []string{"project discovery"}},
		{name: "interactive domain with a known flow", id: "interactive.release_create", domain: "interactive", action: "release_create", matched: true, want: []string{"wizard", "guided release creation"}},
		{name: "interactive domain with an unknown flow", id: "interactive.epic_create", domain: "interactive", action: "epic_create", matched: true, want: []string{"wizard", "epic create"}, absent: []string{"guided release creation"}},
		{name: "project access token id", id: "project.access_token_project_create", domain: "project", action: "access_token_project_create", matched: true, want: []string{"access token", "project access token"}},
		{name: "group access token id", id: "access.token_group_list", domain: "access", action: "token_group_list", matched: true, want: []string{"access token", "personal access token"}},
		{name: "personal access token id", id: "access.token_personal_revoke", domain: "access", action: "token_personal_revoke", matched: true, want: []string{"access token", "personal access token"}},
		{name: "a project action with no id pattern", id: "project.star", domain: "project", action: "star"},
		{name: "a group action with no id pattern", id: "group.epic_list", domain: "group", action: "epic_list"},
	})
}

// TestAddCoreDomainTags_ClaimsOnlyItsOwnDomains verifies the tagger keyed on the
// core domains: each domain claims its own actions, and the two branches that
// also read the action claim only the action they name.
//
// Every case that must not be claimed is a real risk here rather than a
// hypothetical one: this tagger runs second, so an action it claims by mistake
// never reaches the environment, release, package or protection taggers below
// it and loses every tag they would have given it.
func TestAddCoreDomainTags_ClaimsOnlyItsOwnDomains(t *testing.T) {
	runActionTaggerCases(t, addCoreDomainTags, []actionTaggerCase{
		{name: "the current user action", id: "user.current", domain: "user", action: "current", matched: true, want: []string{"whoami"}},
		{name: "a user action that is not current", id: "user.list", domain: "user", action: "list"},
		{name: "a current action in another domain", id: "project.current", domain: "project", action: "current", matched: true, absent: []string{"whoami"}},
		{name: "project star", id: "project.star", domain: "project", action: "star", matched: true, want: []string{"star project"}},
		{name: "project unstar", id: "project.unstar", domain: "project", action: "unstar", matched: true, want: []string{"unstar project"}},
		{name: "a repository file action", id: "repository.file_get", domain: "repository", action: "file_get", matched: true, want: []string{"repository file"}, absent: []string{"repository tree"}},
		{name: "the repository tree action", id: "repository.tree", domain: "repository", action: "tree", matched: true, want: []string{"repository tree"}, absent: []string{"repository file"}},
		{name: "a repository action that is neither", id: "repository.compare", domain: "repository", action: "compare"},
		{name: "a file action in another domain", id: "snippet.file_get", domain: "snippet", action: "file_get"},
		{name: "a tree action in another domain", id: "group.tree", domain: "group", action: "tree"},
		{name: "the projects search action", id: "search.projects", domain: "search", action: "projects", matched: true, want: []string{"search projects"}},
		{name: "a search action with no phrases of its own", id: "search.blobs", domain: "search", action: "blobs", matched: true, absent: []string{"search projects"}},
		{name: "the server health check action", id: "server.health_check", domain: "server", action: "health_check", matched: true, want: []string{"health check"}},
		{name: "the server status action", id: "server.status", domain: "server", action: "status", matched: true, want: []string{"server status"}},
		{name: "a server action with no phrases of its own", id: "server.version", domain: "server", action: "version", matched: true, absent: []string{"server status", "health check"}},
		{name: "the ci catalog list action", id: "ci_catalog.list", domain: "ci_catalog", action: "list", matched: true, want: []string{"ci catalog"}},
		{name: "merge request domain", id: "merge_request.list", domain: "merge_request", action: "list", matched: true, want: []string{"mr", aliasMergeRequest}},
		{name: "merge request review domain", id: "mr_review.changes_get", domain: "mr_review", action: "changes_get", matched: true, want: []string{"mr changes"}},
		{name: "ci variable domain", id: "ci_variable.create", domain: "ci_variable", action: "create", matched: true, want: []string{"ci variable", "project ci variable"}},
		{name: "a domain this tagger does not own", id: "snippet.list", domain: "snippet", action: "list"},
	})
}

// TestAddEnvironmentAndCITags_ClaimsOnlyItsOwnDomains verifies the environment,
// feature flag, job and pipeline branches, including the two that read the
// action as well as the domain.
//
// The pipeline schedule phrases need both halves of the action name: a schedule
// action that is not about a variable must not be tagged "schedule variable",
// or every schedule query ranks the variable actions alongside the ones the
// caller meant.
func TestAddEnvironmentAndCITags_ClaimsOnlyItsOwnDomains(t *testing.T) {
	runActionTaggerCases(t, addEnvironmentAndCITags, []actionTaggerCase{
		{name: "a protected environment action", id: "environment.protected_protect", domain: "environment", action: "protected_protect", matched: true, want: []string{"env", aliasProtectedEnvironment, "protect environment"}},
		{name: "a protected environment action with no phrases of its own", id: "environment.protected_refresh", domain: "environment", action: "protected_refresh", matched: true, want: []string{aliasProtectedEnvironment}, absent: []string{"unprotect environment"}},
		{name: "an environment deployment action", id: "environment.deployment_list", domain: "environment", action: "deployment_list", matched: true, want: []string{"environment deployment"}},
		{name: "a feature flag user list action", id: "feature_flags.ff_user_list_get", domain: "feature_flags", action: "ff_user_list_get", matched: true, want: []string{"feature flag user list"}},
		{name: "a feature flag action that is not a user list", id: "feature_flags.list", domain: "feature_flags", action: "list"},
		{name: "a user list action in another domain", id: "project.ff_user_list_get", domain: "project", action: "ff_user_list_get"},
		{name: "a job action", id: "job.artifacts", domain: "job", action: "artifacts", matched: true, want: []string{"ci job", "whole artifact archive"}},
		{name: "a pipeline trigger action", id: "pipeline.trigger_create", domain: "pipeline", action: "trigger_create", matched: true, want: []string{"ci pipeline", "pipeline trigger", "pipeline trigger create"}},
		{name: "a pipeline schedule variable action", id: "pipeline.schedule_create_variable", domain: "pipeline", action: "schedule_create_variable", matched: true, want: []string{"pipeline schedule variable"}},
		{name: "a pipeline schedule action that is not about a variable", id: "pipeline.schedule_list", domain: "pipeline", action: "schedule_list", matched: true, want: []string{"ci pipeline"}, absent: []string{"pipeline schedule variable"}},
		{name: "a domain this tagger does not own", id: "snippet.list", domain: "snippet", action: "list"},
	})
}

// TestAddAdminReleaseTags_ClaimsOnlyItsOwnDomains verifies the admin, tag,
// release and repository-compare branches.
//
// The compare branch is the one that reads both the domain and the action: the
// phrases it adds are about comparing two refs of a repository, and a tree or a
// branch action tagged with them would be offered for "diff between refs".
func TestAddAdminReleaseTags_ClaimsOnlyItsOwnDomains(t *testing.T) {
	runActionTaggerCases(t, addAdminReleaseTags, []actionTaggerCase{
		{name: "the admin settings action", id: "admin.settings_get", domain: "admin", action: "settings_get", matched: true, want: []string{"instance settings"}},
		{name: "an admin action with no phrases of its own", id: "admin.user_list", domain: "admin", action: "user_list", matched: true, absent: []string{"instance settings"}},
		{name: "the tag get action", id: "tag.get", domain: "tag", action: "get", matched: true, want: []string{"verify tag"}},
		{name: "a tag action that is not get", id: "tag.list", domain: "tag", action: "list", matched: true, absent: []string{"verify tag"}},
		{name: "the release create action", id: "release.create", domain: "release", action: "create", matched: true, want: []string{"create release"}},
		{name: "the repository compare action", id: "repository.compare", domain: "repository", action: "compare", matched: true, want: []string{"compare refs"}},
		{name: "a repository action that is not compare", id: "repository.tree", domain: "repository", action: "tree"},
		{name: "a compare action in another domain", id: "branch.compare", domain: "branch", action: "compare"},
		{name: "a domain this tagger does not own", id: "snippet.list", domain: "snippet", action: "list"},
	})
}

// TestAddProtectionTags_ClaimsOnlyGroupAndProtectionShapes verifies the two
// group-scoped protection branches and the member role branch.
//
// Both group branches read the domain and the ID together. The group phrases
// say "group" in them, so claiming a project action here would publish tags
// that name the wrong scope, and claiming a group action that is about neither
// protection would publish them for an action with no protection at all.
//
// The branch domain is read together with a list of four actions for the same
// reason: branch.list is a branch action about no protection at all, and
// tagging it "protected branch" would offer it for every query about branch
// protection.
//
// The last case is a group protected branch action the per-action phrase table
// does not name. The table lists the five actions the catalog carries today, so
// nothing in it could ever fail to match while that stays true; a sixth action
// must still receive the domain phrases and none of another action's, which is
// what would break if the last entry of the table were read as a default.
func TestAddProtectionTags_ClaimsOnlyGroupAndProtectionShapes(t *testing.T) {
	runActionTaggerCases(t, addProtectionTags, []actionTaggerCase{
		{name: "a group protected branch action", id: "group.protected_branch_list", domain: "group", action: "protected_branch_list", matched: true, want: []string{"group protected branch", "list group protected branches"}},
		{name: "a group protected branch action the phrase table does not name", id: "group.protected_branch_rename", domain: "group", action: "protected_branch_rename", matched: true, want: []string{"group protected branch"}, absent: []string{"unprotect group branch", "remove group protected branch"}},
		{name: "a protected branch id in another domain", id: "project.protected_branch_list", domain: "project", action: "protected_branch_list"},
		{name: "a group protected environment action", id: "group.protected_env_list", domain: "group", action: "protected_env_list", matched: true, want: []string{"group protected environment"}},
		{name: "a group action about neither protection", id: "group.epic_list", domain: "group", action: "epic_list"},
		{name: "a branch action about no protection", id: "branch.list", domain: "branch", action: "list"},
		{name: "a member role id", id: "member_role.create", domain: "member_role", action: "create", matched: true, want: []string{"custom role"}},
	})
}

// TestServiceAccountQueryVerb_AllVerbs verifies serviceAccountQueryVerb
// returns the first recognized verb from a query and the empty string when
// none of the supported verbs are present.
func TestServiceAccountQueryVerb_AllVerbs(t *testing.T) {
	cases := []struct {
		name  string
		query string
		want  string
	}{
		{name: "create verb", query: "service account create", want: "create"},
		{name: "list verb", query: "service account list", want: "list"},
		{name: "update verb", query: "service account update", want: "update"},
		{name: "delete verb", query: "service account delete", want: "delete"},
		{name: "rotate verb", query: "service account rotate", want: "rotate"},
		{name: "revoke verb matches as delete synonym (verb ordering)", query: "service account revoke", want: "delete"},
		{name: "no verb", query: "service account", want: ""},
		// "list" appears in the verb list before "delete", so a generic "show" query still maps
		// to "list" via the searchTermsContainWord alternative-walk. The function intentionally
		// returns the first matching verb regardless of whether the query was service-account scoped.
		{name: "no service account context with verb still returns verb", query: "project list", want: "list"},
		// "rotate" verb in a non-service-account context still returns "rotate" (no gate).
		{name: "rotate verb in non service account context", query: "rotate token", want: "rotate"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := serviceAccountQueryVerb(normalizeSearchTerms(tc.query)); got != tc.want {
				t.Fatalf("serviceAccountQueryVerb(%q) = %q, want %q", tc.query, got, tc.want)
			}
		})
	}
}

// TestAdjustServiceAccountVerbScores_AllBranches verifies the verb-score
// adjuster covers the mismatch path (negative score floored at zero), the
// matched-verb boost path, the explanation.TotalScore update path, the
// no-verb early return, and the no-service-account-context early return.
func TestAdjustServiceAccountVerbScores_AllBranches(t *testing.T) {
	entry := scoringEntry("group.service_account_list", "group", "service_account_list")
	makeMatches := func(scores ...int) []scoredActionEntry {
		out := make([]scoredActionEntry, 0, len(scores))
		for _, s := range scores {
			out = append(out, scoredActionEntry{
				entry: entry,
				score: s,
				explanation: ScoringExplanation{
					TotalScore: s,
				},
			})
		}
		return out
	}

	t.Run("no service account context returns matches unchanged", func(t *testing.T) {
		matches := makeMatches(10, 20)
		got := adjustServiceAccountVerbScores(matches, normalizeSearchTerms("project list"))
		if len(got) != 2 || got[0].score != 10 || got[1].score != 20 {
			t.Fatalf("adjustServiceAccountVerbScores() = %+v, want unchanged scores", got)
		}
	})

	t.Run("service account query with no recognized verb returns matches unchanged", func(t *testing.T) {
		matches := makeMatches(15)
		got := adjustServiceAccountVerbScores(matches, normalizeSearchTerms("service account"))
		if got[0].score != 15 {
			t.Fatalf("adjustServiceAccountVerbScores() score = %d, want 15 (unchanged)", got[0].score)
		}
	})

	t.Run("mismatched verb subtracts boost and floors at zero", func(t *testing.T) {
		matches := makeMatches(50) // 50 - 2*80 = -110 -> 0
		got := adjustServiceAccountVerbScores(matches, normalizeSearchTerms("service account delete"))
		if got[0].score != 0 {
			t.Fatalf("adjustServiceAccountVerbScores() floored score = %d, want 0", got[0].score)
		}
	})

	t.Run("mismatched verb subtracts boost without flooring when result stays positive", func(t *testing.T) {
		matches := makeMatches(200) // 200 - 2*80 = 40
		got := adjustServiceAccountVerbScores(matches, normalizeSearchTerms("service account delete"))
		if got[0].score != 40 {
			t.Fatalf("adjustServiceAccountVerbScores() score = %d, want 40", got[0].score)
		}
	})

	t.Run("matched verb adds boost", func(t *testing.T) {
		matches := makeMatches(50)
		got := adjustServiceAccountVerbScores(matches, normalizeSearchTerms("service account list"))
		if got[0].score != 130 {
			t.Fatalf("adjustServiceAccountVerbScores() score = %d, want 130", got[0].score)
		}
	})

	t.Run("non-service-account entry is skipped", func(t *testing.T) {
		other := scoringEntry("project.list", "project", "list")
		matches := []scoredActionEntry{{entry: other, score: 42}}
		got := adjustServiceAccountVerbScores(matches, normalizeSearchTerms("service account list"))
		if got[0].score != 42 {
			t.Fatalf("adjustServiceAccountVerbScores() score = %d, want 42 (skipped)", got[0].score)
		}
	})

	t.Run("action verb empty is skipped (unrecognized suffix)", func(t *testing.T) {
		unknown := scoringEntry("group.service_account_unknown", "group", "service_account_unknown")
		matches := []scoredActionEntry{{entry: unknown, score: 50}}
		got := adjustServiceAccountVerbScores(matches, normalizeSearchTerms("service account list"))
		if got[0].score != 50 {
			t.Fatalf("adjustServiceAccountVerbScores() score = %d, want 50 (skipped)", got[0].score)
		}
	})

	t.Run("a filled explanation follows the adjusted score", func(t *testing.T) {
		matches := makeMatches(50)
		got := adjustServiceAccountVerbScores(matches, normalizeSearchTerms("service account list"))
		if got[0].explanation.TotalScore != got[0].score {
			t.Fatalf("explanation.TotalScore = %d, want the adjusted score %d", got[0].explanation.TotalScore, got[0].score)
		}
	})

	// A search that was not asked to explain itself scores through
	// scoreEntryWithoutExplanation, which leaves the explanation zero. Writing
	// the adjusted score into it here would publish a total with no reasons
	// under it, and Search reports an explanation whenever one carries a score.
	t.Run("an explanation nobody asked for stays empty", func(t *testing.T) {
		matches := []scoredActionEntry{{entry: entry, score: 50}}
		got := adjustServiceAccountVerbScores(matches, normalizeSearchTerms("service account list"))
		if got[0].score != 130 {
			t.Fatalf("adjustServiceAccountVerbScores() score = %d, want 130", got[0].score)
		}
		if got[0].explanation.TotalScore != 0 || len(got[0].explanation.Reasons) != 0 {
			t.Fatalf("explanation = %+v, want it left empty", got[0].explanation)
		}
	})
}

// TestMinimumMatchedTermCount_EdgeCases verifies the minimum-match threshold
// edges: short queries, queries with no compound tags, queries with compound
// tags that lower the requirement, and the floor at 1.
func TestMinimumMatchedTermCount_EdgeCases(t *testing.T) {
	// Entry that shares a compound tag with the terms (e.g., "group service account").
	entry := actionEntry{
		ID: "group.service_account_list",
		Document: searchDocument{
			CanonicalID: "group.service_account_list",
			Tags:        []string{"group service account"},
		},
	}

	cases := []struct {
		name  string
		query string
		want  int
	}{
		{name: "empty query returns 1", query: "", want: 1},
		{name: "single term returns 1", query: "service", want: 1},
		{name: "two terms returns 2", query: "service account", want: 2},
		{name: "three terms no compound returns 2", query: "service account list", want: 2},
		// A compound tag lowers the requirement only above three terms: at three
		// it would drop to one, and a single matched term is not an intent.
		{name: "three terms with compound returns 2", query: "group service account", want: 2},
		{name: "four terms no compound returns 3", query: "service account list all", want: 3},
		{name: "four terms with compound returns 2", query: "group service account list", want: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := minimumMatchedTermCount(entry, normalizeSearchTerms(tc.query))
			if got != tc.want {
				t.Fatalf("minimumMatchedTermCount() = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestMatchedCompoundTagCount_CountsTagsOfTwoWordsUpwards verifies which tags
// count as the compound evidence that lowers the minimum-matched-term
// threshold: a tag of at least two words, every one of which the query carries.
//
// Two words is where a tag stops being a single token that a long query could
// brush against by accident and starts being a phrase the caller wrote, which
// is the whole warrant for lowering the threshold. Counting one-word tags would
// lower it for any query mentioning "group"; not counting two-word ones would
// leave the commonest phrases in the catalog ("merge request", "service
// account") carrying no evidence at all.
func TestMatchedCompoundTagCount_CountsTagsOfTwoWordsUpwards(t *testing.T) {
	t.Parallel()
	entry := actionEntry{Document: searchDocument{
		CanonicalID: "group.service_account_list",
		Tags:        []string{"group", "service account", "group service account"},
	}}

	cases := []struct {
		name  string
		query string
		want  int
	}{
		{name: "the two-word tag alone", query: "service account list", want: 1},
		{name: "both multi-word tags", query: "group service account list", want: 2},
		{name: "a query carrying none of them", query: "project list", want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := matchedCompoundTagCount(entry, normalizeSearchTerms(tc.query)); got != tc.want {
				t.Fatalf("matchedCompoundTagCount(%q) = %d, want %d", tc.query, got, tc.want)
			}
		})
	}
}

// TestScoreCompoundTagSignals_RepositoryCompareBoost verifies the
// repository.compare branch that adds scoreRequiredParamBoost on top of the
// regular compound tag boost when the tag contains compare/ref words.
func TestScoreCompoundTagSignals_RepositoryCompareBoost(t *testing.T) {
	entry := actionEntry{
		ID: "repository.compare",
		Document: searchDocument{
			CanonicalID: "repository.compare",
			Domain:      "repository",
			Action:      "compare",
			Tags:        []string{"compare refs", "diff refs"},
		},
	}
	terms := normalizeSearchTerms("compare refs")
	total, reasons := scoreCompoundTagSignals(entry, terms)
	if total == 0 {
		t.Fatal("scoreCompoundTagSignals() = 0, want positive score")
	}
	// At least one reason should have an elevated score (compound + required-param bonus).
	if reasons[0].Score != scoreCompoundTagBoost+scoreRequiredParamBoost {
		t.Fatalf("scoreCompoundTagSignals() first reason score = %d, want %d", reasons[0].Score,
			scoreCompoundTagBoost+scoreRequiredParamBoost)
	}
}

// TestScoreCompoundTagSignals_TheCompareBonusNeedsEveryPartOfItsCondition pins
// the four things that have to hold together before a matched compound tag is
// worth more than a compound tag: the repository domain, the compare action,
// a ref word in the tag, and the word compare in it.
//
// The bonus exists to settle one confusion, "diff between two refs" reaching
// repository.compare rather than a branch or tag listing, so each part is what
// keeps it from paying out somewhere it decides nothing: an action that lists
// branches in the repository domain, or a compare action in another domain,
// would take the bonus from the action the caller meant. The singular "ref"
// and the plural "refs" are both spelled because a tag may carry either, and
// the catalog happens to carry only the plural today, so nothing else would
// notice if the singular stopped being read.
//
// Both scorers are driven over the same table because they are the same rule
// written twice, once returning the total and once the reasons behind it.
func TestScoreCompoundTagSignals_TheCompareBonusNeedsEveryPartOfItsCondition(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		domain string
		action string
		tag    string
		query  string
		want   int
	}{
		{name: "the plural ref spelling", domain: "repository", action: "compare", tag: "compare refs", query: "compare refs", want: scoreCompoundTagBoost + scoreRequiredParamBoost},
		{name: "the singular ref spelling", domain: "repository", action: "compare", tag: "ref compare", query: "ref compare", want: scoreCompoundTagBoost + scoreRequiredParamBoost},
		{name: "a tag naming no ref", domain: "repository", action: "compare", tag: "compare branches", query: "compare branches", want: scoreCompoundTagBoost},
		{name: "a tag not naming the comparison", domain: "repository", action: "compare", tag: "diff refs", query: "diff refs", want: scoreCompoundTagBoost},
		{name: "the same tag in another domain", domain: "branch", action: "compare", tag: "compare refs", query: "compare refs", want: scoreCompoundTagBoost},
		{name: "the same tag on another action", domain: "repository", action: "list", tag: "compare refs", query: "compare refs", want: scoreCompoundTagBoost},
		{name: "a tag the query does not carry", domain: "repository", action: "compare", tag: "compare refs", query: "list branches", want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			entry := actionEntry{Document: searchDocument{
				CanonicalID: tc.domain + "." + tc.action,
				Domain:      tc.domain,
				Action:      tc.action,
				Tags:        []string{tc.tag},
			}}
			terms := normalizeSearchTerms(tc.query)

			if got := scoreCompoundTagSignalValue(entry, terms); got != tc.want {
				t.Fatalf("scoreCompoundTagSignalValue(%q on %s.%s) = %d, want %d", tc.tag, tc.domain, tc.action, got, tc.want)
			}
			total, reasons := scoreCompoundTagSignals(entry, terms)
			if total != tc.want {
				t.Fatalf("scoreCompoundTagSignals(%q on %s.%s) total = %d, want %d", tc.tag, tc.domain, tc.action, total, tc.want)
			}
			if tc.want == 0 {
				if len(reasons) != 0 {
					t.Fatalf("reasons = %+v, want none", reasons)
				}
				return
			}
			if len(reasons) != 1 || reasons[0].Score != tc.want || reasons[0].MatchedValue != tc.tag {
				t.Fatalf("reasons = %+v, want one carrying %d for %q", reasons, tc.want, tc.tag)
			}
		})
	}
}

// TestScoreServiceAccountIntent_PositiveCase verifies the scoring helpers
// return a positive score and a populated MatchReason for queries that match
// the service-account intent (with and without the PAT/verb bonuses).
func TestScoreServiceAccountIntent_PositiveCase(t *testing.T) {
	entry := scoringEntry("group.service_account_create", "group", "service_account_create")

	score, reason := scoreServiceAccountIntent(entry, normalizeSearchTerms("group service account create"))
	if score == 0 || reason == (MatchReason{}) {
		t.Fatalf("scoreServiceAccountIntent() = %d, %+v, want positive score with populated reason", score, reason)
	}
	if reason.Field != searchFieldServiceAccount {
		t.Fatalf("scoreServiceAccountIntent() field = %q, want %q", reason.Field, searchFieldServiceAccount)
	}
	if reason.QueryTerm != "service account" {
		t.Fatalf("scoreServiceAccountIntent() query term = %q, want %q", reason.QueryTerm, "service account")
	}

	// PAT case adds an extra boost.
	patEntry := scoringEntry("group.service_account_pat_create", "group", "service_account_pat_create")
	patScore := scoreServiceAccountIntentValue(patEntry, normalizeSearchTerms("service account personal access token create"))
	if patScore <= score {
		t.Fatalf("scoreServiceAccountIntentValue(pat) = %d, want greater than non-PAT score %d", patScore, score)
	}
}

// TestScoreServiceAccountIntentValue_AddsTheScopeBonusOnlyForTheDomainNamed
// verifies the scope half of the service-account score at the value it adds.
//
// Service accounts exist at group scope and at project scope under nearly the
// same names, so "group service account" and "project service account" are one
// word apart and the bonus for that word is what separates them. Paying it to
// an action whose scope the caller never named would flatten that difference
// back out, and withholding it from the one they did name would leave the two
// scopes tied.
func TestScoreServiceAccountIntentValue_AddsTheScopeBonusOnlyForTheDomainNamed(t *testing.T) {
	t.Parallel()
	entry := scoringEntry("group.service_account_list", "group", "service_account_list")

	// Boost for the intent, the scope bonus for naming the group, and a second
	// boost for the verb the action carries.
	const withScope = scoreServiceAccountBoost + scoreServiceAccountScope + scoreServiceAccountBoost
	if got := scoreServiceAccountIntentValue(entry, normalizeSearchTerms("group service account list")); got != withScope {
		t.Fatalf("scoreServiceAccountIntentValue(scoped query) = %d, want %d", got, withScope)
	}
	if got := scoreServiceAccountIntentValue(entry, normalizeSearchTerms("service account list")); got != withScope-scoreServiceAccountScope {
		t.Fatalf("scoreServiceAccountIntentValue(unscoped query) = %d, want %d", got, withScope-scoreServiceAccountScope)
	}
}

// TestScoreCompareRefsIntent_PositiveCase verifies the compare-refs scoring
// helper returns a positive score and a populated MatchReason for matching
// queries.
func TestScoreCompareRefsIntent_PositiveCase(t *testing.T) {
	entry := scoringEntry("repository.compare", "repository", "compare")

	score, reason := scoreCompareRefsIntent(entry, normalizeSearchTerms("compare refs"))
	if score == 0 || reason == (MatchReason{}) {
		t.Fatalf("scoreCompareRefsIntent() = %d, %+v, want positive score with populated reason", score, reason)
	}
	if reason.Field != searchFieldCompareIntent {
		t.Fatalf("scoreCompareRefsIntent() field = %q, want %q", reason.Field, searchFieldCompareIntent)
	}
	if reason.QueryTerm != "compare refs" {
		t.Fatalf("scoreCompareRefsIntent() query term = %q, want %q", reason.QueryTerm, "compare refs")
	}

	// "refs" plural alternative should still match.
	if scoreCompareRefsIntentValue(entry, normalizeSearchTerms("compare refs")) == 0 {
		t.Fatal("scoreCompareRefsIntentValue(refs) = 0, want positive score")
	}

	// The second guard in scoreCompareRefsIntentValue (the "ref"/"refs"
	// disambiguator check) is unreachable from normalizeSearchTerms-produced
	// terms specifically, because the "compare" entry in searchSynonymsMap
	// lists "ref"/"refs" as alternatives: any query containing the literal
	// word "compare" also satisfies the "ref"/"refs" check through that
	// synonym expansion. It is reachable, though, by any caller that
	// constructs a []searchTerm directly instead of going through
	// normalizeSearchTerms' synonym walk — searchTermsContainWord only
	// checks each term's own Raw/Alternatives, so a hand-built term for
	// "compare" without a "ref"/"refs" alternative exercises the guard's
	// zero-score branch directly.
	compareOnly := []searchTerm{{Raw: "compare", Alternatives: []string{"compare"}}}
	if got := scoreCompareRefsIntentValue(entry, compareOnly); got != 0 {
		t.Fatalf("scoreCompareRefsIntentValue(compare without ref/refs) = %d, want 0", got)
	}
}

// TestScorePluralListIntent_NamesThePluralAndItsSingular verifies the reason
// the plural-list boost explains itself with: its own field, the plural the
// query wrote, the singular it was matched through, and the action it lifted.
func TestScorePluralListIntent_NamesThePluralAndItsSingular(t *testing.T) {
	entry := scoringEntry("issue.list", "issue", "list")
	entry.ReadOnly = true
	terms := []searchTerm{
		{Raw: "show", Alternatives: []string{"show"}},
		{Raw: "issues", Alternatives: []string{"issues"}, Singular: "issue"},
	}

	score, reason := scorePluralListIntent(entry, terms)
	want := MatchReason{
		Field:        searchFieldPluralList,
		QueryTerm:    "issues",
		Alternative:  "issue",
		MatchedValue: "issue.list",
		Score:        scorePluralListIntentBoost,
	}
	if score != scorePluralListIntentBoost || reason != want {
		t.Fatalf("scorePluralListIntent() = %d, %+v, want %d, %+v", score, reason, scorePluralListIntentBoost, want)
	}
}

// TestScoreDiscoverProjectIntentValue_Branches verifies all four trigger
// words (url/remote/origin/git) and all five disambiguation words
// (project/path/resolve/discover/find) feed the discover-project intent.
func TestScoreDiscoverProjectIntentValue_Branches(t *testing.T) {
	entry := scoringEntry("discover_project.resolve", "discover_project", "resolve")

	cases := []struct {
		name  string
		query string
		want  int
	}{
		{name: "url trigger + project disambiguator", query: "url project", want: scoreDiscoverIntentBoost},
		{name: "remote trigger + path disambiguator", query: "remote path", want: scoreDiscoverIntentBoost},
		{name: "origin trigger + resolve disambiguator", query: "origin resolve", want: scoreDiscoverIntentBoost},
		{name: "git trigger + discover disambiguator", query: "git discover", want: scoreDiscoverIntentBoost},
		{name: "url trigger + find disambiguator", query: "url find", want: scoreDiscoverIntentBoost},
		{name: "no trigger returns zero", query: "branch", want: 0},
		// "git" is a trigger with no synonym entries, so the disambiguator check fails.
		{name: "trigger present but no disambiguator returns zero", query: "git help", want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := scoreDiscoverProjectIntentValue(entry, normalizeSearchTerms(tc.query))
			if got != tc.want {
				t.Fatalf("scoreDiscoverProjectIntentValue() = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestScoreProjectGetIntent_PositiveCase verifies the project-get-by-path
// scoring helper covers the show/find/path/id disambiguation alternatives
// and returns a populated MatchReason.
func TestScoreProjectGetIntent_PositiveCase(t *testing.T) {
	entry := scoringEntry("project.get", "project", "get")

	score, reason := scoreProjectGetIntent(entry, normalizeSearchTerms("project show"))
	if score == 0 || reason == (MatchReason{}) {
		t.Fatalf("scoreProjectGetIntent() = %d, %+v, want positive score with populated reason", score, reason)
	}
	if reason.Field != searchFieldProjectIntent {
		t.Fatalf("scoreProjectGetIntent() field = %q, want %q", reason.Field, searchFieldProjectIntent)
	}
	if reason.QueryTerm != "project get by path" {
		t.Fatalf("scoreProjectGetIntent() query term = %q, want %q", reason.QueryTerm, "project get by path")
	}

	// "find", "path", "id" alternatives all return the boost.
	for _, q := range []string{"project find", "project path", "project id"} {
		t.Run(q, func(t *testing.T) {
			if v := scoreProjectGetIntentValue(entry, normalizeSearchTerms(q)); v != scoreProjectGetIntentBoost {
				t.Fatalf("scoreProjectGetIntentValue(%q) = %d, want %d", q, v, scoreProjectGetIntentBoost)
			}
		})
	}
}

// TestScoreSearchProjectsIntent_PositiveCase verifies the search-projects
// scoring helper returns a positive score and a populated MatchReason for
// matching queries, including the concrete-needle boost.
func TestScoreSearchProjectsIntent_PositiveCase(t *testing.T) {
	entry := scoringEntry("search.projects", "search", "projects")

	score, reason := scoreSearchProjectsIntent(entry, normalizeSearchTerms("search projects"))
	if score == 0 || reason == (MatchReason{}) {
		t.Fatalf("scoreSearchProjectsIntent() = %d, %+v, want positive score with populated reason", score, reason)
	}
	if reason.Field != searchFieldSearchIntent {
		t.Fatalf("scoreSearchProjectsIntent() field = %q, want %q", reason.Field, searchFieldSearchIntent)
	}
	if reason.QueryTerm != "search projects" {
		t.Fatalf("scoreSearchProjectsIntent() query term = %q, want %q", reason.QueryTerm, "search projects")
	}

	// Concrete needle (non-stopword) adds the extra boost.
	concrete := scoreSearchProjectsIntentValue(entry, normalizeSearchTerms("search projects gitlab-mcp-server"))
	plain := scoreSearchProjectsIntentValue(entry, normalizeSearchTerms("search projects"))
	if concrete <= plain {
		t.Fatalf("scoreSearchProjectsIntentValue(concrete) = %d, want greater than plain %d", concrete, plain)
	}
	if plain != scoreSearchProjectsBoost {
		t.Fatalf("scoreSearchProjectsIntentValue(plain) = %d, want %d", plain, scoreSearchProjectsBoost)
	}
}

// The guidance lines the three catalog discovery cards end with, spelled out
// here so that a whole-output expectation reads as the document a model
// receives and a change to any of them is a visible change to this file.
const (
	wantBroaderTermsHint       = "Try broader terms such as project, issue, merge request, pipeline, branch, or user."
	wantFullSchemaHint         = "Use `gitlab_find_action` when the chosen action's full schema is still needed."
	wantExecuteNowHint         = "Choose one row and call `gitlab_execute_action` with that row's schema and example now, before starting another catalog operation; do not call `gitlab_find_action` again until that execute call returns."
	wantStructuredResultsHint  = "Structured results carry the exact `input_schema` and a `gitlab_execute_action` example for every action listed."
	wantDescribeExecuteHint    = "Call `gitlab_execute_action` with the action ID this card names and the params its input schema requires."
	wantDestructiveConfirmCell = "Execute destructive actions with top-level `confirm:true`."
)

// wantHintsBlock renders the guidance section a card ends with, so a
// whole-output expectation can be written as the document rather than as a
// run of escape sequences. It is the shape toolutil.WriteHints produces after
// a body that ends in a newline: one blank line, the rule, the heading, and
// one bullet per hint.
func wantHintsBlock(hints ...string) string {
	var b strings.Builder
	b.WriteString("\n---\n\U0001F4A1 **Next steps:**\n")
	for _, hint := range hints {
		b.WriteString("- " + hint + "\n")
	}
	return b.String()
}

// TestFormatSearchOutput_EmptyWithSuggestions verifies the whole document an
// empty search answers with when the registry found nearby tokens: the
// heading says nothing matched, the query is echoed as a code span, no table
// is opened, and the suggestions are the guidance, since a suggestion is a
// next step rather than a remark.
func TestFormatSearchOutput_EmptyWithSuggestions(t *testing.T) {
	want := "## GitLab Catalog: no matching action\n\n" +
		"- **Query**: `nonsenseonlyzz`\n" +
		wantHintsBlock("Try: `project`, `issue`.")
	got := formatSearchOutput(SearchOutput{
		Query:       "nonsenseonlyzz",
		Count:       0,
		Suggestions: []string{"project", "issue"},
	})
	if got != want {
		t.Fatalf("formatSearchOutput() = %q, want %q", got, want)
	}
}

// TestFormatSearchOutput_NextStepFallback verifies that the schema-aware next
// step the registry computed is what the card ends with, and that a result
// set carrying none falls back to the find_action hint. Both are guidance
// rather than prose, so ExtractHints lifts whichever one was written.
func TestFormatSearchOutput_NextStepFallback(t *testing.T) {
	result := SearchResult{ID: "project.get", Score: 120, RequiredParams: []string{"project_id"}}
	body := func(query string) string {
		return "## GitLab Catalog: 1 matching action\n\n" +
			"- **Query**: `" + query + "`\n\n" +
			"| Action ID | Score | Destructive | Required Params |\n" +
			"| --- | --- | --- | --- |\n" +
			"| `project.get` | 120 | - | `project_id` |\n"
	}

	t.Run("the computed next step replaces the fallback", func(t *testing.T) {
		want := body("with next") + wantHintsBlock("Use its exact parameter schema before executing", dynamicExecuteEnvelopeHint)
		got := formatSearchOutput(SearchOutput{
			Query:    "with next",
			Count:    1,
			NextStep: "Use its exact parameter schema before executing",
			Results:  []SearchResult{result},
		})
		if got != want {
			t.Fatalf("formatSearchOutput(next) = %q, want %q", got, want)
		}
	})

	t.Run("no next step falls back to the schema hint", func(t *testing.T) {
		want := body("without next") + wantHintsBlock(wantFullSchemaHint, dynamicExecuteEnvelopeHint)
		got := formatSearchOutput(SearchOutput{Query: "without next", Count: 1, Results: []SearchResult{result}})
		if got != want {
			t.Fatalf("formatSearchOutput(no next) = %q, want %q", got, want)
		}
	})
}

// TestFormatFindOutput_AllTableShapes verifies the whole document each of the
// four column shapes produces: neither optional column, guidance alone,
// explanations alone, and both. The header and the row are filtered from one
// column order, so the shape is the only thing that varies between them.
func TestFormatFindOutput_AllTableShapes(t *testing.T) {
	canonicalReason := MatchReason{
		Field:        searchFieldCanonicalID,
		QueryTerm:    "project",
		MatchedValue: "project.get",
		Score:        120,
	}
	canonicalExplanation := &ScoringExplanation{
		TotalScore:   200,
		MatchedTerms: 2,
		Reasons:      []MatchReason{canonicalReason},
	}
	const (
		why      = `canonical_id matched "project.get"`
		guidance = "destructive project action " + wantDestructiveConfirmCell
	)
	head := "## GitLab Catalog: 1 matching action\n\n- **Query**: `project get`\n\n"
	hints := wantHintsBlock(wantExecuteNowHint, dynamicExecuteEnvelopeHint, wantStructuredResultsHint)

	cases := []struct {
		name   string
		result FindResult
		want   string
	}{
		{
			name: "neither optional column is opened",
			result: FindResult{
				ID:             "project.get",
				Score:          200,
				Destructive:    false,
				RequiredParams: []string{"project_id"},
			},
			want: head +
				"| Action ID | Score | Destructive | Required Params |\n" +
				"| --- | --- | --- | --- |\n" +
				"| `project.get` | 200 | - | `project_id` |\n" + hints,
		},
		{
			name: "a usage note and a destructive flag open the guidance column",
			result: FindResult{
				ID:             "project.get",
				Score:          200,
				Destructive:    true,
				RequiredParams: []string{"project_id"},
				Usage:          "destructive project action",
			},
			want: head +
				"| Action ID | Score | Destructive | Required Params | Guidance |\n" +
				"| --- | --- | --- | --- | --- |\n" +
				"| `project.get` | 200 | " + toolutil.EmojiWarning + " yes | `project_id` | " + guidance + " |\n" + hints,
		},
		{
			name: "an explanation opens the why column",
			result: FindResult{
				ID:             "project.get",
				Score:          200,
				Destructive:    false,
				RequiredParams: []string{"project_id"},
				Explanation:    canonicalExplanation,
			},
			want: head +
				"| Action ID | Score | Destructive | Required Params | Why |\n" +
				"| --- | --- | --- | --- | --- |\n" +
				"| `project.get` | 200 | - | `project_id` | " + why + " |\n" + hints,
		},
		{
			name: "both optional columns are opened together",
			result: FindResult{
				ID:             "project.get",
				Score:          200,
				Destructive:    true,
				RequiredParams: []string{"project_id"},
				Usage:          "destructive project action",
				Explanation:    canonicalExplanation,
			},
			want: head +
				"| Action ID | Score | Destructive | Required Params | Guidance | Why |\n" +
				"| --- | --- | --- | --- | --- | --- |\n" +
				"| `project.get` | 200 | " + toolutil.EmojiWarning + " yes | `project_id` | " + guidance + " | " + why + " |\n" + hints,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatFindOutput(FindOutput{
				Query:   "project get",
				Count:   1,
				Results: []FindResult{tc.result},
			}, nil)
			if got != tc.want {
				t.Fatalf("formatFindOutput() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestCompactParameterGuidance_AlphabeticalTieBreaker verifies the third
// comparator branch in the sort: when both items have equal required status
// and equal CommonConfusions length, the result falls through to a lexical
// name comparison.
func TestCompactParameterGuidance_AlphabeticalTieBreaker(t *testing.T) {
	guidance := map[string]toolutil.ParameterGuidance{
		"zeta":  {ValueSource: "alpha"},
		"alpha": {ValueSource: "beta"},
	}
	got := compactParameterGuidance(guidance, 5)
	alphaIdx := strings.Index(got, "`alpha`")
	zetaIdx := strings.Index(got, "`zeta`")
	if alphaIdx == -1 || zetaIdx == -1 || alphaIdx > zetaIdx {
		t.Fatalf("compactParameterGuidance() = %q, want alpha before zeta", got)
	}
}

// TestRegistrySearch_ProjectListSearchQuery_RanksSearchProjectsFirst pins the
// ranking outcome three print-only diagnostics used to investigate.
//
// Those diagnostics dumped score components for "project list search" and
// always passed, so a regression in scoring, ranking, or Search error handling
// went unreported. The end-to-end outcome is the part worth pinning: component
// scores move whenever the scorer is tuned, but search.projects must stay the
// top hit for this query, and it must not depend on the result window — the
// limit-sensitivity that prompted the investigation in the first place.
func TestRegistrySearch_ProjectListSearchQuery_RanksSearchProjectsFirst(t *testing.T) {
	catalog := mustCachedCatalog(t, true)
	reg := NewRegistryFromCatalog(catalog)

	const query = "project list search gitlab-mcp-server"
	for _, limit := range []int{8, 20} {
		t.Run(fmt.Sprintf("limit=%d", limit), func(t *testing.T) {
			_, out, searchErr := reg.Search(context.Background(), nil, SearchInput{Query: query, Limit: limit})
			if searchErr != nil {
				t.Fatalf("Search() error = %v", searchErr)
			}
			if len(out.Results) == 0 {
				t.Fatal("Search() returned no results")
			}
			if out.Results[0].ID != "search.projects" {
				t.Errorf("Search() top result = %q, want search.projects", out.Results[0].ID)
			}
		})
	}
}

// narrowedCatalog is the standard test catalog with project.hook_add removed,
// the shape a withheld action leaves behind.
func narrowedCatalog(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	routes := testRoutes(t)
	delete(routes["gitlab_project"], "hook_add")
	return actioncatalog.FromActionMaps(routes)
}

// executeText runs an action that must fail as a tool error and returns the
// error text the client would read.
func executeText(t *testing.T, registry *Registry, action string) string {
	t.Helper()
	result, output, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: action})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("Execute() result = %+v, want tool error", result)
	}
	if output != nil {
		t.Fatalf("Execute() output = %+v, want nil", output)
	}
	return textContent(result)
}

// TestExecute_WithheldActionNamesTheCauseInsteadOfCallingItUnknown pins that an
// action removed from the catalog by a narrowing filter is reported as withheld
// rather than as unknown.
//
// A read_api token asking for a write action used to get the generic
// unknown-action answer, complete with five real read-only near misses. The
// reply is authoritative-looking and wrong in the one way that matters: the
// reader concludes the server cannot do the thing, when the truth is that the
// credential is narrow and reauthorizing would fix it. The two causes carry
// different remedies, so they get different sentences, and the control case
// keeps the old message where it is still correct.
func TestExecute_WithheldActionNamesTheCauseInsteadOfCallingItUnknown(t *testing.T) {
	t.Run("token scope says reauthorize", func(t *testing.T) {
		registry := newCatalogRegistry(narrowedCatalog(t),
			WithWithheldActions(withheldForScopes(gitlabAPI, nil, "project.hook_add"), nil))
		text := executeText(t, registry, "project.hook_add")
		for _, want := range []string{"exists but is not available", "credential in use", "GitLab requires the api scope", "Reauthorize with the api scope"} {
			t.Run(want, func(t *testing.T) {
				if !strings.Contains(text, want) {
					t.Errorf("Execute() error text = %q, want it to contain %q", text, want)
				}
			})
		}
		for _, unwanted := range []string{"unknown action", "Did you mean"} {
			t.Run(unwanted, func(t *testing.T) {
				if strings.Contains(text, unwanted) {
					t.Errorf("Execute() error text = %q, must not contain %q: the action is not unknown", text, unwanted)
				}
			})
		}
	})

	t.Run("operator setting says ask the operator", func(t *testing.T) {
		registry := newCatalogRegistry(narrowedCatalog(t),
			WithWithheldActions(nil, []string{"project.hook_add"}))
		text := executeText(t, registry, "project.hook_add")
		if !strings.Contains(text, "Ask the operator") {
			t.Errorf("Execute() error text = %q, want it to name the operator as the remedy", text)
		}
		if strings.Contains(text, "Reauthorize") {
			t.Errorf("Execute() error text = %q, must not tell a client to reauthorize a credential that is not the cause", text)
		}
	})

	t.Run("an alias of a withheld action is withheld too", func(t *testing.T) {
		registry := newCatalogRegistry(narrowedCatalog(t),
			WithWithheldActions(withheldForScopes(gitlabAPI, nil, "project.hook_add", "add project hook"), nil))
		text := executeText(t, registry, "Add Project Hook")
		if !strings.Contains(text, "exists but is not available") {
			t.Errorf("Execute() error text = %q, want the withheld explanation for an alias", text)
		}
	})

	t.Run("nothing withheld keeps the unknown-action answer", func(t *testing.T) {
		registry := newCatalogRegistry(narrowedCatalog(t))
		text := executeText(t, registry, "project.hook_add")
		if !strings.Contains(text, "unknown action") {
			t.Errorf("Execute() error text = %q, want the unknown-action message when nothing was withheld", text)
		}
	})
}

// gitlabAPI is the half of a scope-withheld entry that says GitLab requires
// api for what the action sends.
var gitlabAPI = []string{"api"}

// withheldForScopes is the token-scope bookkeeping for keys a credential
// lacks the same scopes for, those GitLab requires and those this server's
// group filter demands.
func withheldForScopes(byGitLab, byServer []string, keys ...string) []actioncatalog.ScopeWithheld {
	withheld := make([]actioncatalog.ScopeWithheld, 0, len(keys))
	for _, key := range keys {
		withheld = append(withheld, actioncatalog.ScopeWithheld{ID: key, ByGitLab: byGitLab, ByServer: byServer})
	}
	return withheld
}

// TestExecute_WithheldByScope_NamesEveryScopeTheCredentialLacks pins the
// scopes the answer tells a caller to reauthorize with, and who it says asks
// for each: api alone, as GitLab's requirement; admin_mode alone, as this
// server's demand for the action's group, never as GitLab's, since GitLab
// serves some actions of such a group to any authenticated token (and a token
// that carries api and was told to reauthorize with api went round in a
// circle); both, each with its cause and the plural; two scopes of one cause
// with the plural; and GitLab's api for an entry that names none, so the
// answer always names something. An entry with no key withholds nothing.
func TestExecute_WithheldByScope_NamesEveryScopeTheCredentialLacks(t *testing.T) {
	admin := []string{"admin_mode"}
	cases := []struct {
		name     string
		byGitLab []string
		byServer []string
		want     string
		absent   string
	}{
		{
			name: "api", byGitLab: gitlabAPI,
			want:   "GitLab requires the api scope for it and the credential in use does not carry it, so a narrowed action surface was built for it. Reauthorize with the api scope to use it",
			absent: "this server serves",
		},
		{
			name: "admin_mode", byServer: admin,
			want:   "this server serves this action's group only to a credential carrying the admin_mode scope and the credential in use does not carry it, so a narrowed action surface was built for it. Reauthorize with the admin_mode scope to use it",
			absent: "GitLab requires",
		},
		{
			name: "both", byGitLab: gitlabAPI, byServer: admin,
			want: "GitLab requires the api scope for it, this server serves this action's group only to a credential carrying the admin_mode scope, and the credential in use does not carry them, so a narrowed action surface was built for it. Reauthorize with the admin_mode and api scopes to use it",
		},
		{
			name: "two scopes this server demands", byServer: []string{"admin_mode", "sudo"},
			want:   "only to a credential carrying the admin_mode and sudo scopes and the credential in use does not carry them, so",
			absent: "GitLab requires",
		},
		{
			name: "none named",
			want: "GitLab requires the api scope for it and the credential in use does not carry it, so a narrowed action surface was built for it. Reauthorize with the api scope to use it",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			registry := newCatalogRegistry(narrowedCatalog(t), WithWithheldActions(withheldForScopes(tc.byGitLab, tc.byServer, "project.hook_add", " "), nil))
			text := executeText(t, registry, "project.hook_add")
			if !strings.Contains(text, tc.want) || tc.absent != "" && strings.Contains(text, tc.absent) {
				t.Errorf("Execute() error text = %q, want it to contain %q and not %q", text, tc.want, tc.absent)
			}
			if registry.withheld.Holds("") {
				t.Error("an entry with no key was recorded as withheld")
			}
		})
	}
}

// TestExecute_TierPrunedParam_IsToldApartFromAnUnknownOne pins issue 1239 on
// the dynamic surface: a param the action's tier left out of its schema is
// answered with the tier it needs and the tier the session was built for,
// rather than listed among "Unknown params" with near misses, which read as a
// typo of a param this session can never send; a registry no tier was
// recorded for answers without naming one, and a call sending a truly
// unknown param still gets the unknown-param answer.
func TestExecute_TierPrunedParam_IsToldApartFromAnUnknownOne(t *testing.T) {
	routes := testRoutes(t)
	route := routes["gitlab_project"]["hook_add"]
	route.TierPruned = map[string]string{"weight": "premium"}
	routes["gitlab_project"]["hook_add"] = route
	catalog := actioncatalog.FromActionMaps(routes)
	execute := func(t *testing.T, registry *Registry, params map[string]any) string {
		t.Helper()
		result, _, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "project.hook_add", Params: params})
		if err != nil || result == nil || !result.IsError {
			t.Fatalf("Execute() = %+v, %v; want a tool error", result, err)
		}
		return textContent(result)
	}

	detected := newCatalogRegistry(catalog, WithTierWithheld(nil, edition.Served{Tier: edition.Free, Build: edition.BuildEnterprise}))
	const want = `gitlab_execute_action/project.hook_add: param "weight" needs GitLab Premium or Ultimate, and this instance's tier was detected as GitLab Free`
	if text := execute(t, detected, map[string]any{"project_id": "1", "url": "https://example.com", "weight": 3}); !strings.HasPrefix(text, want) || strings.Contains(text, "Unknown params") {
		t.Errorf("Execute() text = %q, want it to begin %q and list no unknown params", text, want)
	}
	untold := newCatalogRegistry(catalog)
	if text := execute(t, untold, map[string]any{"project_id": "1", "url": "https://example.com", "weight": 3}); !strings.Contains(text, "this session's tier does not serve it") {
		t.Errorf("Execute() text = %q, want the answer of a tier nothing recorded", text)
	}
	if text := execute(t, detected, map[string]any{"project_id": "1", "url": "https://example.com", "nonsense": 3}); !strings.Contains(text, "Unknown params: nonsense") {
		t.Errorf("Execute() text = %q, want an unknown param still answered as unknown", text)
	}
}

// TestFindAndExecute_AValueTheTierLacks_IsNeitherOfferedNorSent verifies the
// two tools of the surface agree on one value of a closed list: at Free the
// schema find returns leaves it out and execute refuses it with the license it
// needs before the handler runs, and at Premium it is offered.
func TestFindAndExecute_AValueTheTierLacks_IsNeitherOfferedNorSent(t *testing.T) {
	const action, value = "issue.link_create", "is_blocked_by"
	served := func(t *testing.T, tier edition.Tier) (*Registry, string) {
		t.Helper()
		catalog, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{Tier: tier, Build: edition.BuildEnterprise})
		if err != nil {
			t.Fatalf("BuildActionCatalog() error = %v", err)
		}
		registry := newCatalogRegistry(catalog, WithTierWithheld(nil, edition.Served{Tier: tier, Build: edition.BuildEnterprise}))
		_, found, err := registry.Find(t.Context(), nil, FindInput{Query: "create issue link", Limit: 10})
		if err != nil {
			t.Fatalf("Find() error = %v", err)
		}
		for _, result := range found.Results {
			if result.ID == action {
				text, marshalErr := json.Marshal(result.InputSchema)
				if marshalErr != nil {
					t.Fatalf("encoding what find answered: %v", marshalErr)
				}
				return registry, string(text)
			}
		}
		t.Fatalf("find answered no %s", action)
		return nil, ""
	}

	registry, found := served(t, edition.Free)
	if strings.Contains(found, value) {
		t.Errorf("find at Free = %s, want it without %s", found, value)
	}
	result, _, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: action, Params: map[string]any{
		"project_id": "1", "issue_iid": 1, "target_project_id": "1", "target_issue_iid": 2, "link_type": value,
	}})
	if err != nil || result == nil || !result.IsError {
		t.Fatalf("Execute() = %+v, %v; want a tool error", result, err)
	}
	if text := textContent(result); !strings.Contains(text, value) || !strings.Contains(text, "needs GitLab Premium or Ultimate") {
		t.Errorf("Execute() text = %q, want the value refused with its tier", text)
	}
	if _, found = served(t, edition.Premium); !strings.Contains(found, value) {
		t.Errorf("find at Premium = %s, want it to offer %s", found, value)
	}
}

// TestExecute_AnEmptyTierPrunedMember_IsTakenOutAndTheCallRuns verifies a paid
// member below the root that says nothing does not stop a call, whatever type
// it has: a null, an empty text and an empty list for a number, a text and a
// list, each of which but the null the decoder refuses for some of the three.
// One that holds a value is refused with its tier, beside an empty one too.
func TestExecute_AnEmptyTierPrunedMember_IsTakenOutAndTheCallRuns(t *testing.T) {
	type entry struct {
		Level  int      `json:"level"`
		Role   *int64   `json:"role,omitempty"   tier:"ultimate"`
		Status string   `json:"status,omitempty" tier:"premium"`
		Fields []string `json:"fields,omitempty" tier:"premium"`
	}
	type input struct {
		Push []entry `json:"push"`
	}
	var ran []input
	route := toolutil.RouteAction(nil, func(_ context.Context, _ *gitlabclient.Client, in input) (map[string]any, error) {
		ran = append(ran, in)
		return map[string]any{"ok": true}, nil
	})
	route.TierPruned = toolutil.TierPrunedFields(route.InputType, edition.Free, edition.BuildEnterprise)
	registry := newCatalogRegistry(actioncatalog.FromActionMaps(map[string]toolutil.ActionMap{"gitlab_demo": {"run": route}}), WithTierWithheld(nil, edition.Served{Tier: edition.Free, Pinned: true, Build: edition.BuildEnterprise}))
	execute := func(t *testing.T, member map[string]any) *mcp.CallToolResult {
		t.Helper()
		ran = nil
		result, _, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "demo.run", Params: map[string]any{"push": []any{member}}})
		if err != nil || result == nil {
			t.Fatalf("Execute() = %+v, %v; want a result", result, err)
		}
		return result
	}
	for name, empty := range map[string]any{"a null": nil, "an empty text": "", "an empty list": []any{}} {
		for _, member := range []string{"role", "status", "fields"} {
			t.Run(name+" for "+member, func(t *testing.T) {
				result := execute(t, map[string]any{"level": 40, member: empty})
				if want := []input{{Push: []entry{{Level: 40}}}}; result.IsError || !reflect.DeepEqual(ran, want) {
					t.Errorf("Execute() ran with %+v and answered %q, want it to run once with %+v", ran, textContent(result), want)
				}
			})
		}
	}
	t.Run("a value beside an empty one", func(t *testing.T) {
		result := execute(t, map[string]any{"level": 40, "role": 7, "status": ""})
		const want = `gitlab_execute_action/demo.run: param "push[0].role" needs GitLab Ultimate, and this deployment is configured for GitLab Free`
		if text := textContent(result); !result.IsError || !strings.HasPrefix(text, want) || len(ran) != 0 {
			t.Errorf("Execute() ran with %+v and answered %q, want it refused with %q", ran, text, want)
		}
	})
}

// TestExecute_MissingNestedParam_IsNamedByItsPathBeforeAnythingElse pins what
// execute answers a call one of whose objects leaves out a required member:
// the member by its whole path, before a destructive action asks for
// confirm=true and before the handler runs, where it used to be sent as its
// zero; and that the zero itself, given, runs.
func TestExecute_MissingNestedParam_IsNamedByItsPathBeforeAnythingElse(t *testing.T) {
	type window struct {
		Unit   string `json:"unit"   jsonschema:"Unit,required"`
		Amount int    `json:"amount" jsonschema:"How many,required"`
	}
	type input struct {
		ProjectID string  `json:"project_id"              jsonschema:"Project,required"`
		Closed    *window `json:"closed_after,omitempty"`
	}
	for _, destructive := range []bool{false, true} {
		t.Run("destructive "+strconv.FormatBool(destructive), func(t *testing.T) {
			ran := 0
			route := toolutil.RouteAction(nil, func(_ context.Context, _ *gitlabclient.Client, in input) (map[string]any, error) {
				ran++
				return map[string]any{"amount": in.Closed.Amount}, nil
			})
			route.Destructive = destructive
			registry := newCatalogRegistry(actioncatalog.FromActionMaps(map[string]toolutil.ActionMap{"gitlab_demo": {"run": route}}))
			execute := func(window map[string]any) *mcp.CallToolResult {
				t.Helper()
				result, _, err := registry.Execute(t.Context(), nil, ExecuteInput{
					Action: "demo.run", Params: map[string]any{"project_id": "1", "closed_after": window}, Confirm: len(window) > 1,
				})
				if err != nil || result == nil {
					t.Fatalf("Execute() = %+v, %v; want a result", result, err)
				}
				return result
			}
			refused := execute(map[string]any{"unit": "DAY"})
			const want = "gitlab_execute_action/demo.run: missing required params: closed_after.amount. Nothing was sent."
			if text := textContent(refused); !refused.IsError || text != want || ran != 0 {
				t.Errorf("Execute() = %q (error %t, ran %d), want %q and no run", text, refused.IsError, ran, want)
			}
			if whole := execute(map[string]any{"unit": "DAY", "amount": 0}); whole.IsError || ran != 1 {
				t.Errorf("Execute() = %q (error %t, ran %d), want the zero given to run", textContent(whole), whole.IsError, ran)
			}
		})
	}
}

// TestExecute_ValueOutsideAnUnservableEnum_IsRefusedBeforeTheHandler pins
// what execute answers a value outside an enum the served schema drops, a
// numeric one: the values the parameter takes, before a destructive action
// asks for confirm=true and before the handler runs.
func TestExecute_ValueOutsideAnUnservableEnum_IsRefusedBeforeTheHandler(t *testing.T) {
	type input struct {
		Level int `json:"level" jsonschema:"Level,required"`
	}
	ran := 0
	route := toolutil.RouteAction(nil, func(context.Context, *gitlabclient.Client, input) (map[string]any, error) {
		ran++
		return map[string]any{}, nil
	})
	route.Destructive = true
	properties, ok := route.InputSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("input schema = %v, want properties", route.InputSchema)
	}
	level, ok := properties["level"].(map[string]any)
	if !ok {
		t.Fatalf("properties = %v, want level", properties)
	}
	level["enum"] = []any{10, 20}
	registry := newCatalogRegistry(actioncatalog.FromActionMaps(map[string]toolutil.ActionMap{"gitlab_demo": {"run": route}}))
	result, _, err := registry.Execute(t.Context(), nil, ExecuteInput{Action: "demo.run", Params: map[string]any{"level": 15}})
	if err != nil || result == nil {
		t.Fatalf("Execute() = %+v, %v; want a result", result, err)
	}
	if text := textContent(result); !result.IsError || !strings.HasPrefix(text, "gitlab_execute_action/demo.run: ") || !strings.Contains(text, "10, 20") || ran != 0 {
		t.Errorf("Execute() = %q (error %t, ran %d), want the values of level and no run", text, result.IsError, ran)
	}
}

// TestExecute_WithheldByCredentialKind_NamesThePersonalAccessToken pins the
// answer to a call for an action GitLab refuses to an OAuth access token on
// every way (issue 1238): it exists, the credential in use is an OAuth token,
// and the way out is a personal access token, which the caller can use, or
// the operator on a deployment that refuses every personal access token; a
// cross-link to it is published like any withheld action's.
func TestExecute_WithheldByCredentialKind_NamesThePersonalAccessToken(t *testing.T) {
	const want = `gitlab_execute_action: action "project.hook_add" exists but is not available to this session: GitLab answers what it sends only for a personal access token, and the credential in use is an OAuth access token`
	for _, tc := range []struct {
		name    string
		refused bool
		wayOut  string
	}{
		{name: "a deployment admitting personal access tokens", wayOut: "Authenticate with a personal access token"},
		{name: "a deployment refusing them", refused: true, wayOut: "Ask the operator for a deployment that admits personal access tokens"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := newCatalogRegistry(narrowedCatalog(t), WithCredentialKindWithheld([]actioncatalog.ScopeWithheld{{ID: "project.hook_add"}}, tc.refused))
			text := executeText(t, registry, "project.hook_add")
			if !strings.HasPrefix(text, want) || !strings.Contains(text, tc.wayOut) || strings.Contains(text, "unknown action") {
				t.Errorf("Execute() error text = %q, want it to begin %q and say %q", text, want, tc.wayOut)
			}
			if spelling, published := registry.publishableRelatedAction("project.hook_add"); !published || spelling != "project.hook_add" {
				t.Errorf("publishableRelatedAction() = %q, %t, want the link kept", spelling, published)
			}
		})
	}
}

// TestExecute_WithheldByTier_NamesTheTierAndAsksTheOperator pins the answer to
// a call for an action the instance's licensing tier removed (issue 956). It
// used to be "unknown action" with near-miss suggestions, because the tier
// filter runs before the catalog is built and so never reached the withheld
// bookkeeping: a model reading that concludes the server cannot do the thing.
// The answer now says the action exists, which tier it needs, which tier the
// session was built for, and that only the operator can change it; where the
// tier was detected rather than pinned, it allows that the detection may be
// wrong, since a Free fallback is what an unanswered detection resolves to.
func TestExecute_WithheldByTier_NamesTheTierAndAsksTheOperator(t *testing.T) {
	cases := []struct {
		name    string
		needs   string
		session edition.Tier
		pinned  bool
		want    string
	}{
		{
			name: "a Premium action on a detected Free tier", needs: "premium", session: edition.Free,
			want: `gitlab_execute_action: action "project.hook_add" exists but is not available: it needs GitLab Premium or Ultimate, and this instance's tier was detected as GitLab Free, so a narrowed action surface was built. If the instance is licensed for it, the detection was wrong: ask the operator to pin the tier with GITLAB_MCP_TIER or --tier. Do not report the capability as missing.`,
		},
		{
			name: "an Ultimate action on a pinned Premium tier", needs: "ultimate", session: edition.Premium, pinned: true,
			want: `gitlab_execute_action: action "project.hook_add" exists but is not available: it needs GitLab Ultimate, and this deployment is configured for GitLab Premium, so a narrowed action surface was built. If the instance is licensed for it, ask the operator to configure the tier it has with GITLAB_MCP_TIER or --tier. Do not report the capability as missing.`,
		},
		{
			name: "an Ultimate action on a detected Free tier", needs: "Ultimate", session: edition.Free,
			want: `it needs GitLab Ultimate, and this instance's tier was detected as GitLab Free`,
		},
		{
			name: "a session built for Ultimate names it", needs: "ultimate", session: edition.Ultimate, pinned: true,
			want: `this deployment is configured for GitLab Ultimate`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			registry := newCatalogRegistry(narrowedCatalog(t), WithTierWithheld(
				[]actioncatalog.TierWithheld{{ID: "project.hook_add", Edition: tc.needs}, {ID: " "}},
				edition.Served{Tier: tc.session, Pinned: tc.pinned, Build: edition.BuildEnterprise},
			))
			text := executeText(t, registry, "project.hook_add")
			if !strings.Contains(text, tc.want) {
				t.Errorf("Execute() error text = %q, want it to contain %q", text, tc.want)
			}
			for _, unwanted := range []string{"unknown action", "Did you mean", "Reauthorize"} {
				if strings.Contains(text, unwanted) {
					t.Errorf("Execute() error text = %q, must not contain %q", text, unwanted)
				}
			}
			if registry.withheld.Holds("") {
				t.Error("an entry with no key was recorded as withheld")
			}
		})
	}

	t.Run("an alias of a tier-removed action is answered the same way", func(t *testing.T) {
		registry := newCatalogRegistry(narrowedCatalog(t), WithTierWithheld(
			[]actioncatalog.TierWithheld{{ID: "project.hook_add", Edition: "premium"}, {ID: "Add Project Hook", Edition: "premium"}},
			edition.Served{Tier: edition.Free, Build: edition.BuildEnterprise},
		))
		if text := executeText(t, registry, "add project hook"); !strings.Contains(text, "it needs GitLab Premium or Ultimate") {
			t.Errorf("Execute() error text = %q, want the tier answer for an alias", text)
		}
	})

	t.Run("no tier bookkeeping keeps the unknown-action answer", func(t *testing.T) {
		registry := newCatalogRegistry(narrowedCatalog(t), WithTierWithheld(nil, edition.Served{Tier: edition.Free, Build: edition.BuildEnterprise}))
		if text := executeText(t, registry, "project.hook_add"); !strings.Contains(text, "unknown action") {
			t.Errorf("Execute() error text = %q, want the unknown-action message when the tier withheld nothing", text)
		}
	})
}

// TestExecute_WithheldByTier_SaysWhatElseWouldWithholdIt pins the sentence the
// tier's answer adds when pinning the tier would only uncover the next
// refusal. A Premium write on a read-only Free deployment used to send the
// model to ask the operator to pin the tier, and the pinned deployment then
// answered that it withholds the action, so the operator was asked twice and
// the read-only mode was named only the second time. The answer now names
// read-only mode, or the scopes the credential lacks and who asks for each, in
// the same breath, and still ends by telling the model not to report the
// capability as missing.
func TestExecute_WithheldByTier_SaysWhatElseWouldWithholdIt(t *testing.T) {
	const ending = " Do not report the capability as missing."
	cases := []struct {
		name  string
		entry actioncatalog.TierWithheld
		want  string
	}{
		{
			name:  "read-only mode",
			entry: actioncatalog.TierWithheld{ID: "project.hook_add", Edition: "premium", ReadOnlyMode: true},
			want:  "--tier. This deployment is also read-only, which withholds the action at any tier, so the operator would have to allow writes as well." + ending,
		},
		{
			name:  "a scope GitLab requires",
			entry: actioncatalog.TierWithheld{ID: "project.hook_add", Edition: "premium", ByGitLab: []string{"api"}},
			want:  "--tier. Once the tier serves it, GitLab requires the api scope for it and the credential in use does not carry it: reauthorize with the api scope as well." + ending,
		},
		{
			name:  "a scope this server requires",
			entry: actioncatalog.TierWithheld{ID: "project.hook_add", Edition: "premium", ByServer: []string{"admin_mode"}},
			want:  "--tier. Once the tier serves it, this server serves this action's group only to a credential carrying the admin_mode scope and the credential in use does not carry it: reauthorize with the admin_mode scope as well." + ending,
		},
		{
			name:  "both scopes",
			entry: actioncatalog.TierWithheld{ID: "project.hook_add", Edition: "premium", ByGitLab: []string{"api"}, ByServer: []string{"admin_mode"}},
			want:  "reauthorize with the admin_mode and api scopes as well." + ending,
		},
		{
			name:  "nothing else",
			entry: actioncatalog.TierWithheld{ID: "project.hook_add", Edition: "premium"},
			want:  "--tier." + ending,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, pinned := range []bool{false, true} {
				registry := newCatalogRegistry(narrowedCatalog(t), WithTierWithheld([]actioncatalog.TierWithheld{tc.entry}, edition.Served{Tier: edition.Free, Pinned: pinned, Build: edition.BuildEnterprise}))
				text := executeText(t, registry, "project.hook_add")
				if !strings.HasSuffix(text, tc.want) {
					t.Errorf("Execute() error text (pinned %t) = %q, want it to end with %q", pinned, text, tc.want)
				}
			}
		})
	}
}

// droppedRelatedActions lists, as "action -> link", every curated cross-link
// registry would leave out of what it publishes.
func droppedRelatedActions(registry *Registry) []string {
	var dropped []string
	for _, entry := range registry.entries {
		for _, id := range relatedActionsForEntry(entry) {
			if _, ok := registry.publishableRelatedAction(id); !ok {
				dropped = append(dropped, entry.ID+" -> "+id)
			}
		}
	}
	return dropped
}

// TestPublishedRelatedActions_AtFree_DropNothingTheTierRemoved measures what
// issue 956 decided on the real catalogs: at the Free tier a Free action's
// cross-links to its Premium siblings used to be dropped, five links in three
// packages when the change was made (group milestones, merge request approvals
// and project mirrors), because asking for one answered "unknown action". With
// the tier's bookkeeping in the registry, asking for
// one names the tier it needs, so every curated link is published, for both
// instance classes. Without it something is still dropped, which is what keeps
// this test about the bookkeeping rather than about a catalog that happened to
// carry no such link.
func TestPublishedRelatedActions_AtFree_DropNothingTheTierRemoved(t *testing.T) {
	for _, instance := range []struct {
		name   string
		dotcom bool
	}{{name: "self-managed"}, {name: "GitLab.com", dotcom: true}} {
		t.Run(instance.name, func(t *testing.T) {
			catalog, err := tools.SharedBaseCatalog(instance.dotcom, tools.ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
			if err != nil {
				t.Fatalf("SharedBaseCatalog(Free) error = %v", err)
			}
			byTier, err := tools.TierWithheld(instance.dotcom, &config.ServerConfig{Tier: edition.Free, Build: edition.BuildEnterprise})
			if err != nil {
				t.Fatalf("TierWithheld(Free) error = %v", err)
			}
			if without := droppedRelatedActions(newCatalogRegistry(catalog)); len(without) == 0 {
				t.Fatal("no cross-link is dropped even without the tier's bookkeeping, so this measures nothing")
			}
			if dropped := droppedRelatedActions(newCatalogRegistry(catalog, WithTierWithheld(byTier, edition.Served{Tier: edition.Free, Build: edition.BuildEnterprise}))); len(dropped) != 0 {
				t.Errorf("at Free %d cross-links are still dropped: %v", len(dropped), dropped)
			}
		})
	}
}

// crossLinkCatalog builds a catalog whose one described action points at every
// kind of cross-link target: a sibling the catalog holds, that same sibling
// under an alias, an action a filter took away, and an action nothing here has
// ever heard of.
func crossLinkCatalog(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	route := func() toolutil.ActionRoute {
		return toolutil.ActionRoute{
			Handler:     func(context.Context, map[string]any) (any, error) { return map[string]any{}, nil },
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		}
	}
	catalog := actioncatalog.NewCatalog()
	group := actioncatalog.NewGroup(actioncatalog.GroupOptions{ToolName: "gitlab_widget"})
	group.SetAction(actioncatalog.Action{
		Name: "inspect",
		Route: route().WithRelatedActions(
			"widget.audit",
			"widget.lookup",
			"widget.repair",
			"widget.hidden",
			"widget.retired",
		),
	})
	group.SetAction(actioncatalog.Action{Name: "audit", Route: route()})
	group.SetAction(actioncatalog.Action{Name: "repair", Aliases: []string{"widget.lookup"}, Route: route()})
	// An action whose every cross-link is one this session cannot be told
	// about, so the published list is empty rather than one short.
	group.SetAction(actioncatalog.Action{Name: "orphan", Route: route().WithRelatedActions("widget.retired")})
	if err := catalog.AddGroup(group); err != nil {
		t.Fatalf("AddGroup() error = %v", err)
	}
	return catalog
}

// crossLinks is the related-action list one session is shown for widget.inspect.
func crossLinks(t *testing.T, registry *Registry) []string {
	t.Helper()
	_, described, err := registry.Describe(t.Context(), nil, DescribeInput{Action: "widget.inspect"})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	if described.Count != 1 {
		t.Fatalf("Describe() count = %d, want 1", described.Count)
	}
	return described.Actions[0].RelatedActions
}

// TestDescribe_RelatedActions_CanonicalizeWhatResolvesAndDropWhatCannotBeExplained
// pins the rule a cross-link is published under, which is about what a model
// gets back when it follows one.
//
// The curated lists are written against the whole catalog and every session
// sees a narrower one, so a Free instance used to be handed links to Premium
// actions and an --exclude-tools deployment links to actions it had removed.
// Following one answers "unknown action" plus near-miss suggestions, which
// reads as a spelling correction and teaches a model the capability is absent.
// An action a filter withheld is the exception: asking for that one produces a
// message naming the narrowing, which is worth more than silence.
func TestDescribe_RelatedActions_CanonicalizeWhatResolvesAndDropWhatCannotBeExplained(t *testing.T) {
	t.Run("nothing withheld", func(t *testing.T) {
		registry := newCatalogRegistry(crossLinkCatalog(t))
		want := []string{"widget.audit", "widget.repair"}
		if got := crossLinks(t, registry); !slices.Equal(got, want) {
			t.Fatalf("RelatedActions = %v, want %v: an alias published under its canonical ID, once, and the two dead links gone", got, want)
		}
	})

	t.Run("withheld by token scope", func(t *testing.T) {
		registry := newCatalogRegistry(crossLinkCatalog(t), WithWithheldActions(withheldForScopes(gitlabAPI, nil, "widget.hidden"), nil))
		want := []string{"widget.audit", "widget.repair", "widget.hidden"}
		if got := crossLinks(t, registry); !slices.Equal(got, want) {
			t.Fatalf("RelatedActions = %v, want %v: a scope-withheld link stays, since asking for it explains the narrowing", got, want)
		}
	})

	t.Run("withheld by the operator", func(t *testing.T) {
		registry := newCatalogRegistry(crossLinkCatalog(t), WithWithheldActions(nil, []string{"widget.hidden"}))
		want := []string{"widget.audit", "widget.repair", "widget.hidden"}
		if got := crossLinks(t, registry); !slices.Equal(got, want) {
			t.Fatalf("RelatedActions = %v, want %v: an operator-withheld link stays for the same reason", got, want)
		}
	})

	// The case issue 956 decided: a link the tier removed used to be dropped,
	// since nothing could say more than "unknown action" about it, and now
	// asking for it names the tier it needs, so it is published like the
	// links the other two filters withheld.
	t.Run("withheld by the tier", func(t *testing.T) {
		registry := newCatalogRegistry(crossLinkCatalog(t), WithTierWithheld([]actioncatalog.TierWithheld{{ID: "widget.hidden", Edition: "premium"}}, edition.Served{Tier: edition.Free, Build: edition.BuildEnterprise}))
		want := []string{"widget.audit", "widget.repair", "widget.hidden"}
		if got := crossLinks(t, registry); !slices.Equal(got, want) {
			t.Fatalf("RelatedActions = %v, want %v: a tier-withheld link stays, since asking for it names the tier", got, want)
		}
	})

	t.Run("an action no filter reported stays dropped", func(t *testing.T) {
		registry := newCatalogRegistry(crossLinkCatalog(t), WithWithheldActions(withheldForScopes(gitlabAPI, nil, "widget.hidden"), nil))
		if got := crossLinks(t, registry); slices.Contains(got, "widget.retired") {
			t.Fatalf("RelatedActions = %v, must not carry widget.retired: nothing here could answer for it", got)
		}
	})

	t.Run("an action with no cross-links publishes none", func(t *testing.T) {
		registry := newCatalogRegistry(crossLinkCatalog(t))
		_, described, err := registry.Describe(t.Context(), nil, DescribeInput{Action: "widget.audit"})
		if err != nil {
			t.Fatalf("Describe() error = %v", err)
		}
		if got := described.Actions[0].RelatedActions; len(got) != 0 {
			t.Fatalf("RelatedActions = %v, want none", got)
		}
	})

	t.Run("an action whose every cross-link is dropped publishes none", func(t *testing.T) {
		registry := newCatalogRegistry(crossLinkCatalog(t))
		_, described, err := registry.Describe(t.Context(), nil, DescribeInput{Action: "widget.orphan"})
		if err != nil {
			t.Fatalf("Describe() error = %v", err)
		}
		if got := described.Actions[0].RelatedActions; len(got) != 0 {
			t.Fatalf("RelatedActions = %v, want none: its one link is an action nothing here could answer for", got)
		}
	})
}

// TestFind_RelatedActions_AreTheSameOnesDescribeWouldPublish holds the other
// discovery tool to the same rule. Find renders its results through a separate
// assembly, and a filter applied to one of the two would leave the surface
// telling a model two different things about the same action.
func TestFind_RelatedActions_AreTheSameOnesDescribeWouldPublish(t *testing.T) {
	registry := newCatalogRegistry(crossLinkCatalog(t))
	_, found, err := registry.Find(t.Context(), nil, FindInput{Query: "widget inspect", Limit: 5})
	if err != nil {
		t.Fatalf("Find() error = %v", err)
	}
	for _, result := range found.Results {
		if result.ID != "widget.inspect" {
			continue
		}
		if want := crossLinks(t, registry); !slices.Equal(result.RelatedActions, want) {
			t.Fatalf("Find() RelatedActions = %v, want the described %v", result.RelatedActions, want)
		}
		return
	}
	t.Fatalf("Find() results = %+v, want widget.inspect among them", found.Results)
}

// TestSearch_RelatedActions_AreTheSameOnesDescribeWouldPublish holds the third
// assembly, the catalog search the meta surface registers, to the rule too.
func TestSearch_RelatedActions_AreTheSameOnesDescribeWouldPublish(t *testing.T) {
	registry := newCatalogRegistry(crossLinkCatalog(t))
	_, output, err := registry.Search(t.Context(), nil, SearchInput{Query: "widget inspect", Limit: 5})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	for _, result := range output.Results {
		if result.ID != "widget.inspect" {
			continue
		}
		if want := crossLinks(t, registry); !slices.Equal(result.RelatedActions, want) {
			t.Fatalf("Search() RelatedActions = %v, want the described %v", result.RelatedActions, want)
		}
		return
	}
	t.Fatalf("Search() results = %+v, want widget.inspect among them", output.Results)
}

// TestRegistryShapeFor_SharedCatalogReusesOneShape verifies the split the
// pool relies on: every registry built over one shared catalog takes the one
// shape cached for that catalog's origin, a registry built with extra
// aliases or over a catalog nobody shared builds its own, and the handlers
// are built per registry over the bound catalog rather than the origin.
func TestRegistryShapeFor_SharedCatalogReusesOneShape(t *testing.T) {
	shared, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	if shared.SharedOrigin() == nil {
		t.Fatal("BuildActionCatalog() returned a catalog with no shared origin")
	}
	first := registryShapeFor(shared, nil)
	second := registryShapeFor(shared.SharedOrigin().BindTo(nil), nil)
	if first != second {
		t.Fatal("two catalogs bound from one origin got two shapes, want one")
	}
	if registryShapeFor(shared, actionAliases()) == first {
		t.Fatal("a registry with extra aliases took the cached shape, want its own")
	}
	private := actioncatalog.FromActionMaps(map[string]toolutil.ActionMap{
		"gitlab_project": {"get": toolutil.Route(func(context.Context, map[string]any) (any, error) { return map[string]any{}, nil })},
	})
	firstPrivate := registryShapeFor(private, nil)
	secondPrivate := registryShapeFor(private, nil)
	if firstPrivate == secondPrivate {
		t.Fatal("a catalog nobody shared got a cached shape")
	}

	registryA := NewRegistryFromCatalog(shared)
	registryB := NewRegistryFromCatalog(shared.SharedOrigin().BindTo(nil))
	if len(registryA.entries) != len(registryB.entries) || len(registryA.handlers) != len(registryB.handlers) || len(registryA.handlers) == 0 {
		t.Fatalf("registries over one origin differ: %d/%d entries, %d/%d handlers", len(registryA.entries), len(registryB.entries), len(registryA.handlers), len(registryB.handlers))
	}
	if &registryA.entries[0] != &registryB.entries[0] {
		t.Fatal("the two registries hold separate entry slices, want the shared shape's")
	}
}

// TestFindAndExecuteInputSchemas_AreSharedAndFallBackWhenDerivationFails
// verifies the two schemas every dynamic server registers are one shared
// pointer each and match what the SDK derives itself, and that a derivation
// failure leaves the field nil for the SDK to fill.
//
// The find schema is the SDK's derivation plus one keyword: the query's
// maxLength, which the struct tag cannot carry and which is set on the derived
// schema. The comparison spells that difference out rather than applying the
// annotator it is checking.
func TestFindAndExecuteInputSchemas_AreSharedAndFallBackWhenDerivationFails(t *testing.T) {
	findSchema := findInputSchema()
	if !toolutil.SchemaShared(findSchema) || findSchema != findInputSchema() {
		t.Error("the find input schema is not one shared pointer")
	}
	executeSchema := executeActionInputSchema()
	if !toolutil.SchemaShared(executeSchema) || executeSchema != executeActionInputSchema() {
		t.Error("the execute input schema is not one shared pointer")
	}
	want, err := jsonschema.For[FindInput](nil)
	if err != nil {
		t.Fatalf("jsonschema.For[FindInput]() error = %v", err)
	}
	maxLength := MaxSearchQueryLength
	want.Properties[findQueryParam].MaxLength = &maxLength
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("encoding the SDK's find schema: %v", err)
	}
	gotJSON, err := json.Marshal(findSchema)
	if err != nil {
		t.Fatalf("encoding the shared find schema: %v", err)
	}
	if string(wantJSON) != string(gotJSON) {
		t.Errorf("find input schema = %s, want the SDK's own derivation %s", gotJSON, wantJSON)
	}

	forced := errors.New("forced derivation failure")
	originalFind, originalExecute := findSchemaFor, executeSchemaFor
	t.Cleanup(func() { findSchemaFor, executeSchemaFor = originalFind, originalExecute })
	findSchemaFor = func(*jsonschema.ForOptions) (*jsonschema.Schema, error) { return nil, forced }
	executeSchemaFor = func(*jsonschema.ForOptions) (*jsonschema.Schema, error) { return nil, forced }
	if buildFindInputSchema() != nil || buildExecuteActionInputSchema() != nil {
		t.Error("a failed derivation returned a schema, want nil so the SDK derives its own")
	}
}

// TestCompactParameterGuidance_ZeroLimitEmptyGuidanceAndNoTruncation covers the
// answers the compactor gives when nothing is truncated. A zero limit means no
// guidance at all and is decided before the names are collected, an empty map
// means the same, and a list that fits within the limit must carry no "and N
// more" tail: that tail is written from a counter which is zero here, and a
// suffix claiming zero further parameters would be printed on every find row.
// The exactly-at-the-limit case is listed beside the shorter one because both
// spellings of the truncation test agree there, truncating zero names being a
// no-op that the tail counter then suppresses.
func TestCompactParameterGuidance_ZeroLimitEmptyGuidanceAndNoTruncation(t *testing.T) {
	guidance := map[string]toolutil.ParameterGuidance{
		"alpha": {ValueSource: "generated by the server"},
		"beta":  {SemanticRole: "target branch name"},
	}

	t.Run("zero limit returns nothing even with guidance", func(t *testing.T) {
		if got := compactParameterGuidance(guidance, 0); got != "" {
			t.Fatalf("compactParameterGuidance(limit 0) = %q, want empty", got)
		}
	})

	t.Run("empty guidance returns nothing", func(t *testing.T) {
		if got := compactParameterGuidance(nil, 2); got != "" {
			t.Fatalf("compactParameterGuidance(nil) = %q, want empty", got)
		}
	})

	t.Run("list below the limit carries no truncation tail", func(t *testing.T) {
		got := compactParameterGuidance(guidance, 5)
		if !strings.Contains(got, "`alpha`") || !strings.Contains(got, "`beta`") {
			t.Fatalf("compactParameterGuidance() = %q, want both parameters", got)
		}
		if strings.Contains(got, "more params") {
			t.Fatalf("compactParameterGuidance() = %q, want no truncation tail", got)
		}
	})

	t.Run("list exactly at the limit carries no truncation tail", func(t *testing.T) {
		got := compactParameterGuidance(guidance, 2)
		if !strings.Contains(got, "`alpha`") || !strings.Contains(got, "`beta`") {
			t.Fatalf("compactParameterGuidance() = %q, want both parameters", got)
		}
		if strings.Contains(got, "more params") {
			t.Fatalf("compactParameterGuidance() = %q, want no truncation tail", got)
		}
	})
}

// TestCompactParameterGuidance_OrdersByConfusionCount verifies the second
// comparator branch: with required status equal, the parameter carrying more
// recorded confusions is listed first, because that is the one a model is most
// likely to get wrong and the list is truncated from the end. The confusion
// order runs against the alphabetical one on purpose: a fixture where the two
// agreed let a comparator that skipped the count and fell through to the name
// produce this same list, and whether any other test caught it depended on map
// iteration order, since that comparator is inconsistent wherever three
// parameters meet.
func TestCompactParameterGuidance_OrdersByConfusionCount(t *testing.T) {
	guidance := map[string]toolutil.ParameterGuidance{
		"alpha": {SemanticRole: "no recorded confusion"},
		"bravo": {CommonConfusions: []string{"first"}},
		"delta": {CommonConfusions: []string{"first", "second"}},
		"echo":  {CommonConfusions: []string{"first", "second", "third"}},
	}

	got := compactParameterGuidance(guidance, 4)
	previous := -1
	for _, name := range []string{"`echo`", "`delta`", "`bravo`", "`alpha`"} {
		t.Run(name, func(t *testing.T) {
			index := strings.Index(got, name)
			if index <= previous {
				t.Fatalf("compactParameterGuidance() = %q, want echo, delta, bravo, alpha in that order", got)
			}
			previous = index
		})
	}
}

// TestSearchNextStep_AdviceForEachTopResultShape verifies the four answers the
// next-step line gives, and in particular that the two confirmation signals are
// independent. A top result can be ambiguous while scoring high, and can score
// low while being the only candidate, so either signal alone must produce the
// confirmation advice: a model that executes an ambiguous top hit without
// asking has acted on an action the user never named.
//
// The destructive sentence follows the confirmation switch (issue 1166): with
// GITLAB_MCP_YOLO_MODE on, execute runs the action without confirm, so a next
// step that still sent the model to wait for a user's approval would stall the
// unattended run the switch exists for. The switch changes that sentence and
// nothing else, which the non-destructive row holds.
func TestSearchNextStep_AdviceForEachTopResultShape(t *testing.T) {
	cases := []struct {
		name    string
		results []SearchResult
		skipped bool
		want    string
		deny    string
	}{
		{
			name:    "no results say nothing",
			results: nil,
			want:    "",
		},
		{
			name:    "low confidence alone asks for confirmation",
			results: []SearchResult{{ID: "project.get", LowConfidence: true, RequiredParams: []string{"project_id"}}},
			want:    "needs confirmation",
		},
		{
			name:    "ambiguity alone asks for confirmation",
			results: []SearchResult{{ID: "project.get", AmbiguousWith: []string{"group.get"}, RequiredParams: []string{"project_id"}}},
			want:    "needs confirmation",
		},
		{
			name:    "no required params invites an empty params object",
			results: []SearchResult{{ID: "user.current"}},
			want:    "has no required params",
		},
		{
			name: "alternatives are named after the params every call needs",
			results: []SearchResult{{
				ID:                  "security_attribute.update",
				RequiredParams:      []string{"attribute_id"},
				RequiredParamsAnyOf: [][]string{{"name"}, {"description"}, {"color"}},
			}},
			want: "search only proves required params `attribute_id` and one of `name`, `description` or `color`.",
		},
		{
			name: "exclusive alternatives are named as exactly one",
			results: []SearchResult{{
				ID:                  "group.ldap_link_add",
				RequiredParams:      []string{"group_id"},
				RequiredParamsAnyOf: [][]string{{"cn"}, {"filter"}},
				ExclusiveGroups:     true,
			}},
			want: "search only proves required params `group_id` and exactly one of `cn` or `filter`.",
		},
		{
			name: "alternatives alone are not read as no params at all",
			results: []SearchResult{{
				ID:                  "snippet.create",
				RequiredParamsAnyOf: [][]string{{"file_name", "content"}, {"files"}},
			}},
			want: "search only proves required params one of `file_name` + `content` or `files`.",
			deny: "has no required params",
		},
		{
			name:    "destructive high confidence names the params and the confirm flag",
			results: []SearchResult{{ID: "project.delete", Destructive: true, RequiredParams: []string{"project_id"}}},
			want:    "confirm:true only after explicit user approval",
			deny:    "needs confirmation",
		},
		{
			name:    "destructive with the confirmation skipped asks for no approval",
			results: []SearchResult{{ID: "project.delete", Destructive: true, RequiredParams: []string{"project_id"}}},
			skipped: true,
			want:    "skips its confirmation",
			deny:    "approval",
		},
		{
			name:    "a skipped confirmation adds nothing to an action that is not destructive",
			results: []SearchResult{{ID: "project.get", RequiredParams: []string{"project_id"}}},
			skipped: true,
			want:    "is high confidence",
			deny:    "confirm",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := searchNextStep(tc.results, tc.skipped)
			if tc.want == "" {
				if got != "" {
					t.Fatalf("searchNextStep() = %q, want empty", got)
				}
				return
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("searchNextStep() = %q, want %q", got, tc.want)
			}
			if tc.deny != "" && strings.Contains(got, tc.deny) {
				t.Fatalf("searchNextStep() = %q, want no %q", got, tc.deny)
			}
		})
	}
}

// TestScoreSearchAlternative_DomainAndActionWordBranches verifies the four
// domain-or-action tests that the table above leaves half covered. Each of them
// pairs a domain test with an action test, and only one side of each pair is
// exercised there, so a term that matches through the other side has to be
// scored at the same weight: a query naming a multi-word domain by one of its
// words, or naming the operation and nothing else, would otherwise fall through
// to a weaker match and rank below actions that matched less.
func TestScoreSearchAlternative_DomainAndActionWordBranches(t *testing.T) {
	cases := []struct {
		name        string
		entry       actionEntry
		alternative string
		want        int
	}{
		{
			name:        "the domain exactly",
			entry:       actionEntry{ID: "x.y", Domain: "pipeline", Action: "schedule_create"},
			alternative: "pipeline",
			want:        scoreDomainActionExact,
		},
		{
			name:        "one word of a multi-word action",
			entry:       actionEntry{ID: "x.y", Domain: "pipeline", Action: "schedule_create"},
			alternative: "schedule",
			want:        scoreDomainActionWord,
		},
		{
			name:        "one word of a multi-word domain",
			entry:       actionEntry{ID: "x.y", Domain: "merge_request", Action: "list"},
			alternative: "merge",
			want:        scoreDomainActionWord,
		},
		{
			name:        "a prefix of an action word",
			entry:       actionEntry{ID: "x.y", Domain: "pipeline", Action: "schedule_create"},
			alternative: "sched",
			want:        scoreDomainActionContains,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scoreSearchAlternative(tc.entry, tc.alternative, tc.alternative); got != tc.want {
				t.Fatalf("scoreSearchAlternative(%q) = %d, want %d", tc.alternative, got, tc.want)
			}
		})
	}
}

// TestScoreSearchAlternativeWithReason_ExactMatchWeights verifies that each
// exact match reports its own field at its own weight. Two pairs of cases
// report the same field from different tests, the domain and one word of it,
// and the action and one word of it, so a test that reads only the field cannot
// tell them apart. The weight is the half that decides the ranking: an exact
// domain scored as a word match ranks below an action that matched one word.
func TestScoreSearchAlternativeWithReason_ExactMatchWeights(t *testing.T) {
	entry := actionEntry{Document: searchDocument{
		CanonicalID: "merge_request.approval_list",
		Domain:      "merge_request",
		DomainWords: []string{"merge", "request"},
		Action:      "approval_list",
		ActionWords: []string{"approval", "list"},
		Aliases:     []string{"mr.approvals"},
		Tags:        []string{"merge request approvals"},
	}}

	cases := []struct {
		name        string
		alternative string
		wantField   string
		wantScore   int
	}{
		{name: "canonical id", alternative: "merge_request.approval_list", wantField: searchFieldCanonicalID, wantScore: scoreCanonicalExact},
		{name: "alias", alternative: "mr.approvals", wantField: searchFieldAlias, wantScore: scoreAliasExact},
		{name: "tag", alternative: "merge request approvals", wantField: searchFieldTag, wantScore: scoreTagExact},
		{name: "the action", alternative: "approval_list", wantField: searchFieldAction, wantScore: scoreDomainActionExact},
		{name: "the domain", alternative: "merge_request", wantField: searchFieldDomain, wantScore: scoreDomainActionExact},
		{name: "one action word", alternative: "approval", wantField: searchFieldAction, wantScore: scoreDomainActionWord},
		{name: "one domain word", alternative: "request", wantField: searchFieldDomain, wantScore: scoreDomainActionWord},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			score, reason := scoreSearchAlternativeWithReason(entry, tc.alternative, tc.alternative)
			if score != tc.wantScore || reason.Field != tc.wantField {
				t.Fatalf("scoreSearchAlternativeWithReason(%q) = %d, %+v; want %d on %s", tc.alternative, score, reason, tc.wantScore, tc.wantField)
			}
		})
	}
}

// TestScoreSearchAlternativeWithReason_FlatTextExactOutscoresSynonym verifies
// the one score decision inside the flat-text case. Both halves report the same
// field, so a test that reads only the field cannot tell them apart, and a
// synonym scoring as high as the word the caller actually typed would let an
// expansion outrank an exact term on the weakest evidence the scorer has.
func TestScoreSearchAlternativeWithReason_FlatTextExactOutscoresSynonym(t *testing.T) {
	entry := actionEntry{Document: searchDocument{CanonicalID: "project.get", FlatText: "read repository"}}

	t.Run("the typed word", func(t *testing.T) {
		score, reason := scoreSearchAlternativeWithReason(entry, "read", "read")
		if score != scoreFieldContains || reason.Field != searchFieldFlatText {
			t.Fatalf("scoreSearchAlternativeWithReason(exact) = %d, %+v; want %d on %s", score, reason, scoreFieldContains, searchFieldFlatText)
		}
	})

	t.Run("a synonym of it", func(t *testing.T) {
		score, reason := scoreSearchAlternativeWithReason(entry, "repo", "repository")
		if score != scoreSynonymContains || reason.Field != searchFieldFlatText {
			t.Fatalf("scoreSearchAlternativeWithReason(synonym) = %d, %+v; want %d on %s", score, reason, scoreSynonymContains, searchFieldFlatText)
		}
	})
}

// TestMatchedSearchValue_SubstringAndWordFormAreSeparateTests verifies the two
// ways a catalog value can carry the term a caller sent, because each answers a
// query the other does not. The synonym "merge_request", which is what "mr"
// expands to, finds the required param "merge_request_iid" by substring and not
// through the word form, where the separator has become a space. The word form
// answers the reverse shape, a term whose own words straddle a separator; no
// synonym table entry spells one today, so the case is here to pin the
// behavior the precomputed word map was built to preserve.
func TestMatchedSearchValue_SubstringAndWordFormAreSeparateTests(t *testing.T) {
	cases := []struct {
		name        string
		values      []string
		alternative string
		want        string
	}{
		{name: "value equals the term", values: []string{"project_id"}, alternative: "project_id", want: "project_id"},
		{name: "substring of the raw value only", values: []string{"merge_request_iid"}, alternative: "merge_request", want: "merge_request_iid"},
		{name: "word form only", values: []string{"merge_request_iid"}, alternative: "merge request", want: "merge_request_iid"},
		{name: "no value carries it", values: []string{"project_id"}, alternative: "issue", want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := matchedSearchValue(nil, tc.values, tc.alternative); got != tc.want {
				t.Fatalf("matchedSearchValue(%v, %q) = %q, want %q", tc.values, tc.alternative, got, tc.want)
			}
		})
	}
}

// TestDocumentForEntry_PrebuiltDocumentIsUsedAsIs verifies that either half of
// the prebuilt check keeps the document the registry already built. The flat
// text half matters for an entry whose document was assembled from search text
// alone: rebuilt from the entry, it would lose that text and every field the
// builder computed with it.
func TestDocumentForEntry_PrebuiltDocumentIsUsedAsIs(t *testing.T) {
	t.Run("recognized by canonical id", func(t *testing.T) {
		entry := actionEntry{ID: "project.get", Document: searchDocument{CanonicalID: "already.built"}}
		if got := documentForEntry(entry); got.CanonicalID != "already.built" {
			t.Fatalf("documentForEntry() = %+v, want the prebuilt document", got)
		}
	})

	t.Run("recognized by flat text alone", func(t *testing.T) {
		entry := actionEntry{ID: "project.get", Document: searchDocument{FlatText: "prebuilt flat text"}}
		got := documentForEntry(entry)
		if got.CanonicalID != "" || got.FlatText != "prebuilt flat text" {
			t.Fatalf("documentForEntry() = %+v, want the prebuilt document", got)
		}
	})

	t.Run("an empty document is rebuilt from the entry", func(t *testing.T) {
		entry := actionEntry{ID: "Project.Get", Domain: "project", Action: "get"}
		if got := documentForEntry(entry); got.CanonicalID != "project.get" {
			t.Fatalf("documentForEntry() = %+v, want a document rebuilt from the entry", got)
		}
	})
}

// TestScoreParamContainsFor_KeepsAScoreWeakerThanTheSynonymFloor verifies the
// cap applied to a synonym match. A synonym is worth no more than
// scoreSynonymContains, but a field whose exact score already sits below that
// value keeps its own weaker score instead of being promoted by the cap:
// schema description terms are that case, and promoting them would make a
// synonym that only reached a description outrank an optional parameter the
// caller named outright.
func TestScoreParamContainsFor_KeepsAScoreWeakerThanTheSynonymFloor(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		alternative string
		exactScore  int
		want        int
	}{
		{name: "typed term keeps the field score", raw: "state", alternative: "state", exactScore: scoreRequiredParamMatch, want: scoreRequiredParamMatch},
		{name: "synonym is capped at the synonym score", raw: "status", alternative: "state", exactScore: scoreRequiredParamMatch, want: scoreSynonymContains},
		{name: "synonym below the cap keeps the weaker score", raw: "status", alternative: "state", exactScore: scoreSchemaDescMatch, want: scoreSchemaDescMatch},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scoreParamContainsFor(tc.raw, tc.alternative, tc.exactScore); got != tc.want {
				t.Fatalf("scoreParamContainsFor(%q, %q, %d) = %d, want %d", tc.raw, tc.alternative, tc.exactScore, got, tc.want)
			}
		})
	}
}

// TestPlaceholderForParam_EveryNamedShape verifies the example value published
// for each parameter name the switch recognizes, plus the three suffix rules
// under it. The example is what a model copies into its first call, so a name
// that falls through to the generic "value" placeholder teaches it to send a
// string where GitLab expects an ID or a branch.
func TestPlaceholderForParam_EveryNamedShape(t *testing.T) {
	cases := []struct {
		name string
		want any
	}{
		{name: "project_id", want: "group/project"},
		{name: "target_project_id", want: "group/project"},
		{name: "group_id", want: "group/subgroup"},
		{name: "namespace_id", want: "group/subgroup"},
		{name: "file_path", want: "path/to/file"},
		{name: "artifact_path", want: "path/to/file"},
		{name: "ref", want: "main"},
		{name: "branch", want: "main"},
		{name: "branch_name", want: "main"},
		{name: "target_branch", want: "main"},
		{name: "source_branch", want: "main"},
		{name: "url", want: "https://example.com"},
		{name: "remote_url", want: "https://example.com"},
		{name: "external_url", want: "https://example.com"},
		{name: "web_url", want: "https://example.com"},
		{name: "id", want: 123},
		{name: "issue_id", want: 123},
		{name: "issue_iid", want: 123},
		{name: "due_date", want: exampleDate},
		{name: "title", want: "value"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := placeholderForParam(tc.name); got != tc.want {
				t.Fatalf("placeholderForParam(%q) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

// TestScoreSearchCodeIntentValue_VerbAndNounPairings verifies the two-part
// signal that promotes search.code, one noun at a time. "grep" is specific
// enough on its own, while "search" needs a code noun beside it to be told from
// a project or issue search, and each noun is its own test because a caller
// uses one of them, not all four: whichever word they reach for has to find the
// action.
func TestScoreSearchCodeIntentValue_VerbAndNounPairings(t *testing.T) {
	entry := scoringEntry("search.code", "search", "code")

	cases := []struct {
		name  string
		terms []searchTerm
		want  int
	}{
		{name: "grep alone", terms: searchTermsFromWords("grep"), want: scoreSearchCodeIntentBoost},
		{name: "search with code", terms: searchTermsFromWords("search", "code"), want: scoreSearchCodeIntentBoost},
		{name: "search with blob", terms: searchTermsFromWords("search", "blob"), want: scoreSearchCodeIntentBoost},
		{name: "search with blobs", terms: searchTermsFromWords("search", "blobs"), want: scoreSearchCodeIntentBoost},
		{name: "search with source", terms: searchTermsFromWords("search", "source"), want: scoreSearchCodeIntentBoost},
		{name: "search without a code noun", terms: searchTermsFromWords("search", "wikis"), want: 0},
		{name: "code noun without a search verb", terms: searchTermsFromWords("code"), want: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scoreSearchCodeIntentValue(entry, tc.terms); got != tc.want {
				t.Fatalf("scoreSearchCodeIntentValue() = %d, want %d", got, tc.want)
			}
		})
	}

	t.Run("another search action is not promoted", func(t *testing.T) {
		other := scoringEntry("search.projects", "search", "projects")
		if got := scoreSearchCodeIntentValue(other, searchTermsFromWords("grep")); got != 0 {
			t.Fatalf("scoreSearchCodeIntentValue(search.projects) = %d, want 0", got)
		}
	})
}

// TestScoreCurrentUserIntentValue_SelfSignalAndIdentityNoun verifies each self
// signal and each identity noun on its own. The scorer wants one of each, and
// the nouns are read from the raw terms rather than from synonym expansions, so
// a noun that stopped being recognized would silently drop user.current back
// below user.get for the phrasing that uses it.
func TestScoreCurrentUserIntentValue_SelfSignalAndIdentityNoun(t *testing.T) {
	entry := scoringEntry("user.current", "user", "current")

	cases := []struct {
		name  string
		terms []searchTerm
		want  int
	}{
		{name: "current with user", terms: searchTermsFromWords("current", "user"), want: scoreCurrentUserIntentBoost},
		{name: "authenticated with account", terms: searchTermsFromWords("authenticated", "account"), want: scoreCurrentUserIntentBoost},
		{name: "whoami is both halves at once", terms: searchTermsFromWords("whoami"), want: scoreCurrentUserIntentBoost},
		{name: "current with profile", terms: searchTermsFromWords("current", "profile"), want: scoreCurrentUserIntentBoost},
		{name: "current with identity", terms: searchTermsFromWords("current", "identity"), want: scoreCurrentUserIntentBoost},
		{name: "current with me", terms: searchTermsFromWords("current", "me"), want: scoreCurrentUserIntentBoost},
		{name: "current with myself", terms: searchTermsFromWords("current", "myself"), want: scoreCurrentUserIntentBoost},
		{name: "self signal without an identity noun", terms: searchTermsFromWords("current", "pipeline"), want: 0},
		{name: "identity noun without a self signal", terms: searchTermsFromWords("user"), want: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scoreCurrentUserIntentValue(entry, tc.terms); got != tc.want {
				t.Fatalf("scoreCurrentUserIntentValue() = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestQualifiesForExplicitIntentBypass_EitherIntentIsEnough verifies that the
// match-ratio bypass fires on either intent alone. Each of the two actions
// matches only two or three tokens of a long query, so demanding both signals
// at once would mean neither action ever passes the filter, which is the state
// the bypass exists to end.
func TestQualifiesForExplicitIntentBypass_EitherIntentIsEnough(t *testing.T) {
	codeTerms := searchTermsFromWords("grep")
	identityTerms := searchTermsFromWords("current", "user")

	t.Run("code intent alone", func(t *testing.T) {
		if !qualifiesForExplicitIntentBypass(scoringEntry("search.code", "search", "code"), codeTerms) {
			t.Fatal("qualifiesForExplicitIntentBypass(search.code) = false, want true")
		}
	})

	t.Run("identity intent alone", func(t *testing.T) {
		if !qualifiesForExplicitIntentBypass(scoringEntry("user.current", "user", "current"), identityTerms) {
			t.Fatal("qualifiesForExplicitIntentBypass(user.current) = false, want true")
		}
	})

	t.Run("neither intent", func(t *testing.T) {
		if qualifiesForExplicitIntentBypass(scoringEntry("project.get", "project", "get"), codeTerms) {
			t.Fatal("qualifiesForExplicitIntentBypass(project.get) = true, want false")
		}
	})
}

// TestScoreServiceAccountIntentValue_EachBonusIsConditional pins the three
// bonuses stacked on the base service-account score at the value each is worth,
// and pins that each one needs both of its conditions. A bonus that fired on
// half its condition would pay a token query on an action about no token, and a
// create query on the delete action, which is the ranking this scorer exists to
// prevent: the verb bonus is what keeps the six service-account actions apart.
func TestScoreServiceAccountIntentValue_EachBonusIsConditional(t *testing.T) {
	cases := []struct {
		name  string
		entry actionEntry
		terms []searchTerm
		want  int
	}{
		{
			name:  "base score alone",
			entry: scoringEntry("group.service_account_create", "group", "service_account_create"),
			terms: searchTermsFromWords("service", "account"),
			want:  scoreServiceAccountBoost,
		},
		{
			name:  "token word on an action that is not about a token",
			entry: scoringEntry("group.service_account_create", "group", "service_account_create"),
			terms: searchTermsFromWords("service", "account", "pat"),
			want:  scoreServiceAccountBoost,
		},
		{
			name:  "pat on the token action",
			entry: scoringEntry("group.service_account_pat_create", "group", "service_account_pat_create"),
			terms: searchTermsFromWords("service", "account", "pat"),
			want:  2 * scoreServiceAccountBoost,
		},
		{
			name:  "personal access token spelled out",
			entry: scoringEntry("group.service_account_pat_create", "group", "service_account_pat_create"),
			terms: searchTermsFromWords("service", "account", "personal", "access", "token"),
			want:  2 * scoreServiceAccountBoost,
		},
		{
			name:  "the action verb the query asked for",
			entry: scoringEntry("group.service_account_list", "group", "service_account_list"),
			terms: searchTermsFromWords("service", "account", "list"),
			want:  2 * scoreServiceAccountBoost,
		},
		{
			name:  "a verb the action does not carry",
			entry: scoringEntry("group.service_account_create", "group", "service_account_create"),
			terms: searchTermsFromWords("service", "account", "list"),
			want:  scoreServiceAccountBoost,
		},
		{
			name:  "an action whose suffix names no verb",
			entry: scoringEntry("group.service_account_unknown", "group", "service_account_unknown"),
			terms: searchTermsFromWords("service", "account", "list"),
			want:  scoreServiceAccountBoost,
		},
		{
			name:  "the domain named beside the verb",
			entry: scoringEntry("group.service_account_list", "group", "service_account_list"),
			terms: searchTermsFromWords("group", "service", "account", "list"),
			want:  2*scoreServiceAccountBoost + scoreServiceAccountScope,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scoreServiceAccountIntentValue(tc.entry, tc.terms); got != tc.want {
				t.Fatalf("scoreServiceAccountIntentValue() = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestScoreScopeIntent_MatchesTheDomainOrTheScope verifies the scope boost and
// the MatchReason that comes with it. The reason is what the explain output
// prints, so it has to name the scope the query asked for, and an entry that
// scored nothing must carry no reason at all: a zero-scored reason would appear
// in the explanation of every action the query never matched.
func TestScoreScopeIntent_MatchesTheDomainOrTheScope(t *testing.T) {
	t.Run("the domain is the scope", func(t *testing.T) {
		score, reason := scoreScopeIntent(scoringEntry("project.get", "project", "get"), searchTermsFromWords("project"))
		if score != scoreScopeIntentBoost {
			t.Fatalf("scoreScopeIntent() = %d, want %d", score, scoreScopeIntentBoost)
		}
		if reason.Field != searchFieldScopeIntent || reason.QueryTerm != "project" || reason.MatchedValue != "project.get" {
			t.Fatalf("scoreScopeIntent() reason = %+v, want the scope intent reason for project.get", reason)
		}
	})

	t.Run("the scope field is the scope", func(t *testing.T) {
		entry := scoringEntry("epic.list", "epic", "list")
		entry.Document.Scope = "group"
		if score := scoreScopeIntentValue(entry, searchTermsFromWords("group")); score != scoreScopeIntentBoost {
			t.Fatalf("scoreScopeIntentValue() = %d, want %d", score, scoreScopeIntentBoost)
		}
	})

	t.Run("group wins when the query names both", func(t *testing.T) {
		terms := searchTermsFromWords("project", "group")
		if score := scoreScopeIntentValue(scoringEntry("group.get", "group", "get"), terms); score != scoreScopeIntentBoost {
			t.Fatalf("scoreScopeIntentValue(group.get) = %d, want %d", score, scoreScopeIntentBoost)
		}
		if score := scoreScopeIntentValue(scoringEntry("project.get", "project", "get"), terms); score != 0 {
			t.Fatalf("scoreScopeIntentValue(project.get) = %d, want 0", score)
		}
	})

	t.Run("a query naming no scope scores nothing", func(t *testing.T) {
		score, reason := scoreScopeIntent(scoringEntry("project.get", "project", "get"), searchTermsFromWords("issue"))
		if score != 0 || reason != (MatchReason{}) {
			t.Fatalf("scoreScopeIntent() = %d, %+v; want zero result", score, reason)
		}
	})
}

// TestScoreCompareRefsIntentValue_GuardsAreIndependent verifies that the boost
// needs the action as well as the domain, and that either spelling of ref is
// enough. The singular and the plural are separate tests of separate words, so
// a query that says "refs" must reach the boost without the singular being
// present: it is the only one of the two most callers type.
func TestScoreCompareRefsIntentValue_GuardsAreIndependent(t *testing.T) {
	cases := []struct {
		name  string
		entry actionEntry
		terms []searchTerm
		want  int
	}{
		{
			name:  "singular ref",
			entry: scoringEntry("repository.compare", "repository", "compare"),
			terms: searchTermsFromWords("compare", "ref"),
			want:  scoreCompareRefsIntentBoost,
		},
		{
			name:  "plural refs alone",
			entry: scoringEntry("repository.compare", "repository", "compare"),
			terms: searchTermsFromWords("compare", "refs"),
			want:  scoreCompareRefsIntentBoost,
		},
		{
			name:  "the right domain with another action",
			entry: scoringEntry("repository.diff", "repository", "diff"),
			terms: searchTermsFromWords("compare", "refs"),
			want:  0,
		},
		{
			name:  "the compare action in another domain",
			entry: scoringEntry("branch.compare", "branch", "compare"),
			terms: searchTermsFromWords("compare", "refs"),
			want:  0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scoreCompareRefsIntentValue(tc.entry, tc.terms); got != tc.want {
				t.Fatalf("scoreCompareRefsIntentValue() = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestScorePluralListIntentValue_GuardsAreIndependent verifies each condition
// of the plural-list boost on its own: the verb the query asks with, the
// plural that names the resource, and the two spellings of an action that
// lists it.
//
// The read and the verbless query are both boosted and a write is not, so the
// verb guard is held from both sides. A plural is boosted through a list
// action whose ID holds its singular, and through an action named by the
// plural itself that is no list by name (runner.jobs), each without the other.
// A word with no singular is no plural, even when it is the action's own
// word, so "list" alone lifts nothing.
//
// The action has to read: the plural names job.delete_artifacts and
// merge_request.context_commits_create as plainly as it names job.artifacts,
// and the same entry is boosted once it is read-only. A verbless query is
// held word by word: a word of the action's ID, its scope or a word the
// synonym table reads as a list each lets the boost through, and a word that
// is none of them, a verb the verb intent does not know, or a word only a
// synonym of which the ID spells, keeps it out. A verb that names a domain
// with the next word is no verb, so "merge requests" is verbless.
func TestScorePluralListIntentValue_GuardsAreIndependent(t *testing.T) {
	plural := func(raw, singular string) searchTerm {
		return searchTerm{Raw: raw, Alternatives: []string{raw}, Singular: singular}
	}
	word := func(raw string, alternatives ...string) searchTerm {
		return searchTerm{Raw: raw, Alternatives: append([]string{raw}, alternatives...)}
	}
	reader := func(id, domain, action string) actionEntry {
		entry := scoringEntry(id, domain, action)
		entry.ReadOnly = true
		return entry
	}
	scoped := func(id, domain, action, scope string) actionEntry {
		entry := reader(id, domain, action)
		entry.Document.Scope = scope
		return entry
	}

	cases := []struct {
		name  string
		entry actionEntry
		terms []searchTerm
		want  int
	}{
		{
			name:  "a verbless plural of the list action's domain",
			entry: reader("issue.list", "issue", "list"),
			terms: []searchTerm{plural("issues", "issue")},
			want:  scorePluralListIntentBoost,
		},
		{
			name:  "a read of the plural",
			entry: reader("issue.list", "issue", "list"),
			terms: []searchTerm{word("show"), plural("issues", "issue")},
			want:  scorePluralListIntentBoost,
		},
		{
			name:  "a plural of a word of the list action's name",
			entry: reader("environment.deployment_list", "environment", "deployment_list"),
			terms: []searchTerm{plural("deployments", "deployment")},
			want:  scorePluralListIntentBoost,
		},
		{
			name:  "an action named by the plural itself",
			entry: reader("runner.jobs", "runner", "jobs"),
			terms: []searchTerm{word("runner"), plural("jobs", "job")},
			want:  scorePluralListIntentBoost,
		},
		{
			name:  "a write of the plural",
			entry: reader("issue.list", "issue", "list"),
			terms: []searchTerm{word("create"), plural("issues", "issue")},
			want:  0,
		},
		{
			name:  "a read of one item",
			entry: reader("issue.get", "issue", "get"),
			terms: []searchTerm{word("show"), plural("issues", "issue")},
			want:  0,
		},
		{
			name:  "a list action of another resource",
			entry: reader("release.list", "release", "list"),
			terms: []searchTerm{plural("tags", "tag")},
			want:  0,
		},
		{
			name:  "a list action of a domain the singular is one word of",
			entry: reader("merge_request.list", "merge_request", "list"),
			terms: []searchTerm{word("list"), plural("requests", "request")},
			want:  0,
		},
		{
			name:  "a list action of another domain than the pair names",
			entry: reader("project.list", "project", "list"),
			terms: []searchTerm{
				word("show"),
				{Raw: "merge", Alternatives: []string{"merge"}, Noun: true, Domain: "merge_request"},
				{Raw: "requests", Alternatives: []string{"requests"}, Singular: "request", Domain: "merge_request"},
			},
			want: 0,
		},
		{
			name:  "no plural at all",
			entry: reader("issue.list", "issue", "list"),
			terms: []searchTerm{word("list"), word("issue")},
			want:  0,
		},
		{
			name:  "an action the plural names that deletes",
			entry: scoringEntry("job.delete_artifacts", "job", "delete_artifacts"),
			terms: []searchTerm{plural("artifacts", "artifact")},
			want:  0,
		},
		{
			name:  "the same action when it reads",
			entry: reader("job.delete_artifacts", "job", "delete_artifacts"),
			terms: []searchTerm{plural("artifacts", "artifact")},
			want:  scorePluralListIntentBoost,
		},
		{
			name:  "an action the plural names that writes",
			entry: scoringEntry("merge_request.context_commits_create", "merge_request", "context_commits_create"),
			terms: []searchTerm{plural("commits", "commit")},
			want:  0,
		},
		{
			name:  "a verbless word of the action's ID",
			entry: reader("user.ssh_keys", "user", "ssh_keys"),
			terms: []searchTerm{word("ssh"), plural("keys", "key")},
			want:  scorePluralListIntentBoost,
		},
		{
			name:  "a verbless word of the action's scope",
			entry: scoped("issue.list", "issue", "list", "project"),
			terms: []searchTerm{word("project"), plural("issues", "issue")},
			want:  scorePluralListIntentBoost,
		},
		{
			name:  "a verbless filter of a list",
			entry: reader("issue.list", "issue", "list"),
			terms: []searchTerm{word("open", "active", "list"), plural("issues", "issue")},
			want:  scorePluralListIntentBoost,
		},
		{
			name:  "a verb the verb intent does not know",
			entry: reader("issue.list", "issue", "list"),
			terms: []searchTerm{word("assign"), plural("issues", "issue")},
			want:  0,
		},
		{
			name:  "a verb only a synonym of which the ID spells",
			entry: reader("merge_request.issues_closed", "merge_request", "issues_closed"),
			terms: []searchTerm{word("close", "update", "closed"), plural("issues", "issue")},
			want:  0,
		},
		{
			name:  "a verb that names a domain with the next word",
			entry: reader("merge_request.list", "merge_request", "list"),
			terms: []searchTerm{
				{Raw: "merge", Alternatives: []string{"merge"}, Noun: true, Domain: "merge_request"},
				{Raw: "requests", Alternatives: []string{"requests"}, Singular: "request", Domain: "merge_request"},
			},
			want: scorePluralListIntentBoost,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scorePluralListIntentValue(tc.entry, tc.terms); got != tc.want {
				t.Fatalf("scorePluralListIntentValue() = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestScoreDiscoverProjectIntent_OneTriggerAndOneDisambiguator verifies each
// trigger word and each disambiguator on its own, and the two guards on the
// action itself. The table above drives the same scorer through the normalizer,
// which expands one typed word into several of these at once, so it cannot show
// that any single word carries the intent: a caller says "remote" or "origin",
// not both, and the reason line has to name the action either way.
func TestScoreDiscoverProjectIntent_OneTriggerAndOneDisambiguator(t *testing.T) {
	resolve := scoringEntry("discover_project.resolve", "discover_project", "resolve")

	cases := []struct {
		name  string
		entry actionEntry
		terms []searchTerm
		want  int
	}{
		{name: "url trigger", entry: resolve, terms: searchTermsFromWords("url", "project"), want: scoreDiscoverIntentBoost},
		{name: "remote trigger", entry: resolve, terms: searchTermsFromWords("remote", "project"), want: scoreDiscoverIntentBoost},
		{name: "origin trigger", entry: resolve, terms: searchTermsFromWords("origin", "project"), want: scoreDiscoverIntentBoost},
		{name: "git trigger", entry: resolve, terms: searchTermsFromWords("git", "project"), want: scoreDiscoverIntentBoost},
		{name: "path disambiguator", entry: resolve, terms: searchTermsFromWords("url", "path"), want: scoreDiscoverIntentBoost},
		{name: "resolve disambiguator", entry: resolve, terms: searchTermsFromWords("url", "resolve"), want: scoreDiscoverIntentBoost},
		{name: "discover disambiguator", entry: resolve, terms: searchTermsFromWords("url", "discover"), want: scoreDiscoverIntentBoost},
		{name: "find disambiguator", entry: resolve, terms: searchTermsFromWords("url", "find"), want: scoreDiscoverIntentBoost},
		{name: "no trigger", entry: resolve, terms: searchTermsFromWords("project"), want: 0},
		{name: "no disambiguator", entry: resolve, terms: searchTermsFromWords("url"), want: 0},
		{
			name:  "the discover domain with another action",
			entry: scoringEntry("discover_project.lookup", "discover_project", "lookup"),
			terms: searchTermsFromWords("url", "project"),
			want:  0,
		},
		{
			name:  "a resolve action in another domain",
			entry: scoringEntry("project.resolve", "project", "resolve"),
			terms: searchTermsFromWords("url", "project"),
			want:  0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scoreDiscoverProjectIntentValue(tc.entry, tc.terms); got != tc.want {
				t.Fatalf("scoreDiscoverProjectIntentValue() = %d, want %d", got, tc.want)
			}
		})
	}

	t.Run("the reason names the action", func(t *testing.T) {
		score, reason := scoreDiscoverProjectIntent(resolve, searchTermsFromWords("remote", "project"))
		if score != scoreDiscoverIntentBoost {
			t.Fatalf("scoreDiscoverProjectIntent() = %d, want %d", score, scoreDiscoverIntentBoost)
		}
		if reason.Field != searchFieldDiscoverIntent || reason.MatchedValue != "discover_project.resolve" {
			t.Fatalf("scoreDiscoverProjectIntent() reason = %+v, want the discover intent reason", reason)
		}
	})

	t.Run("a query that does not discover carries no reason", func(t *testing.T) {
		score, reason := scoreDiscoverProjectIntent(resolve, searchTermsFromWords("project"))
		if score != 0 || reason != (MatchReason{}) {
			t.Fatalf("scoreDiscoverProjectIntent() = %d, %+v; want zero result", score, reason)
		}
	})
}

// TestScoreProjectGetIntentValue_EachDisambiguatorAlone verifies each of the
// five words that pair with "project" to mean the single-project read, one word
// at a time. Driven through the normalizer, "show" drags "get" and "list" in
// with it, so the loop above cannot tell which word carried the boost, and a
// disambiguator that stopped counting would only show up on the phrasing that
// uses it.
func TestScoreProjectGetIntentValue_EachDisambiguatorAlone(t *testing.T) {
	entry := scoringEntry("project.get", "project", "get")

	cases := []struct {
		name  string
		entry actionEntry
		terms []searchTerm
		want  int
	}{
		{name: "get", entry: entry, terms: searchTermsFromWords("project", "get"), want: scoreProjectGetIntentBoost},
		{name: "show", entry: entry, terms: searchTermsFromWords("project", "show"), want: scoreProjectGetIntentBoost},
		{name: "find", entry: entry, terms: searchTermsFromWords("project", "find"), want: scoreProjectGetIntentBoost},
		{name: "path", entry: entry, terms: searchTermsFromWords("project", "path"), want: scoreProjectGetIntentBoost},
		{name: "id", entry: entry, terms: searchTermsFromWords("project", "id"), want: scoreProjectGetIntentBoost},
		{name: "project alone", entry: entry, terms: searchTermsFromWords("project"), want: 0},
		{name: "a disambiguator without the project noun", entry: entry, terms: searchTermsFromWords("show"), want: 0},
		{
			name:  "the project domain with another action",
			entry: scoringEntry("project.list", "project", "list"),
			terms: searchTermsFromWords("project", "show"),
			want:  0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scoreProjectGetIntentValue(tc.entry, tc.terms); got != tc.want {
				t.Fatalf("scoreProjectGetIntentValue() = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestScoreSearchProjectsIntentValue_ConcreteNeedleSumsThreeBoosts pins the
// concrete-needle score at the sum of its three parts rather than at "more than
// the plain score". That sum is what has to beat project.get on a query naming
// a project by name, so a term dropped from it, or subtracted instead of added,
// leaves the search ranked below the single-project read while still scoring
// higher than the plain case.
func TestScoreSearchProjectsIntentValue_ConcreteNeedleSumsThreeBoosts(t *testing.T) {
	entry := scoringEntry("search.projects", "search", "projects")

	got := scoreSearchProjectsIntentValue(entry, searchTermsFromWords("search", "projects", "platform"))
	want := scoreSearchProjectsBoost + scoreProjectGetIntentBoost + scoreCompoundTagBoost
	if got != want {
		t.Fatalf("scoreSearchProjectsIntentValue(concrete needle) = %d, want %d", got, want)
	}
}

// TestSearchProjectsQueryHasConcreteNeedle_GenericWordsAlone verifies that each
// generic word is passed over on its own. The needle test decides whether a
// query names something to search for, and a generic word counted as a needle
// would give "show all projects" the boost meant for a query that names one.
func TestSearchProjectsQueryHasConcreteNeedle_GenericWordsAlone(t *testing.T) {
	generic := []string{"project", "projects", "search", "list", "find", "all", "show", "get", "read"}

	for _, word := range generic {
		t.Run(word, func(t *testing.T) {
			if searchProjectsQueryHasConcreteNeedle(searchTermsFromWords(word)) {
				t.Fatalf("searchProjectsQueryHasConcreteNeedle(%q) = true, want false", word)
			}
		})
	}

	t.Run("all of them together", func(t *testing.T) {
		if searchProjectsQueryHasConcreteNeedle(searchTermsFromWords(generic...)) {
			t.Fatal("searchProjectsQueryHasConcreteNeedle(generic) = true, want false")
		}
	})

	t.Run("no terms at all", func(t *testing.T) {
		if searchProjectsQueryHasConcreteNeedle(nil) {
			t.Fatal("searchProjectsQueryHasConcreteNeedle(nil) = true, want false")
		}
	})

	t.Run("a name among the generic words", func(t *testing.T) {
		if !searchProjectsQueryHasConcreteNeedle(searchTermsFromWords("search", "projects", "platform")) {
			t.Fatal("searchProjectsQueryHasConcreteNeedle(named project) = false, want true")
		}
	})
}

// TestScoreActionSpecificity_PenalizesOnlyUnmatchedMultiWordActions pins the
// specificity penalty at its exact value and pins the two cases that must not
// be penalized. The penalty is one unit per action word the query never
// mentioned, so it has to grow with the count: charged once for two unmatched
// words, a three-word action would rank level with a one-word action the query
// matched. The single-word case is excluded on purpose, since the domain
// already carries that word, and an action whose every word was named is not
// unspecific at all, which is why it also carries no reason line.
func TestScoreActionSpecificity_PenalizesOnlyUnmatchedMultiWordActions(t *testing.T) {
	multiWord := scoringEntry("group.service_account_list", "group", "service_account_list")
	singleWord := scoringEntry("project.get", "project", "get")

	t.Run("two of three action words unmatched", func(t *testing.T) {
		terms := searchTermsFromWords("list")
		want := -2 * scoreUnmatchedActionWordPenalty
		if got := scoreActionSpecificityValue(multiWord, terms); got != want {
			t.Fatalf("scoreActionSpecificityValue() = %d, want %d", got, want)
		}
		score, reason := scoreActionSpecificity(multiWord, terms)
		if score != want {
			t.Fatalf("scoreActionSpecificity() = %d, want %d", score, want)
		}
		if reason.Field != searchFieldSpecificity || reason.MatchedValue != "service_account_list" || reason.Score != want {
			t.Fatalf("scoreActionSpecificity() reason = %+v, want the specificity reason at %d", reason, want)
		}
	})

	t.Run("one of three action words unmatched", func(t *testing.T) {
		terms := searchTermsFromWords("service", "account")
		if got := scoreActionSpecificityValue(multiWord, terms); got != -scoreUnmatchedActionWordPenalty {
			t.Fatalf("scoreActionSpecificityValue() = %d, want %d", got, -scoreUnmatchedActionWordPenalty)
		}
	})

	t.Run("every action word matched", func(t *testing.T) {
		terms := searchTermsFromWords("service", "account", "list")
		if got := scoreActionSpecificityValue(multiWord, terms); got != 0 {
			t.Fatalf("scoreActionSpecificityValue() = %d, want 0", got)
		}
		score, reason := scoreActionSpecificity(multiWord, terms)
		if score != 0 || reason != (MatchReason{}) {
			t.Fatalf("scoreActionSpecificity() = %d, %+v; want zero result", score, reason)
		}
	})

	t.Run("a single-word action is never penalized", func(t *testing.T) {
		terms := searchTermsFromWords("issue")
		if got := scoreActionSpecificityValue(singleWord, terms); got != 0 {
			t.Fatalf("scoreActionSpecificityValue() = %d, want 0", got)
		}
		score, reason := scoreActionSpecificity(singleWord, terms)
		if score != 0 || reason != (MatchReason{}) {
			t.Fatalf("scoreActionSpecificity() = %d, %+v; want zero result", score, reason)
		}
	})
}

// TestScoreActionSpecificity_ReadsTheSingularAndTheListAPluralAsksFor
// verifies the two words a plural spells in an action name without writing
// them, in both scorers.
//
// The singular of a plural is no alternative of its term, and it spells the
// word of the action name all the same: "service accounts" names two of the
// three words of service_account_list, as "service account" does. A plural
// that asks for the list of what it names spells the word list as well, and
// only for an action it asks that of: the same terms leave list unmatched on
// an action that does not read.
func TestScoreActionSpecificity_ReadsTheSingularAndTheListAPluralAsksFor(t *testing.T) {
	terms := []searchTerm{
		{Raw: "service", Alternatives: []string{"service"}},
		{Raw: "accounts", Alternatives: []string{"accounts"}, Singular: "account"},
	}
	writer := scoringEntry("group.service_account_list", "group", "service_account_list")
	reader := writer
	reader.ReadOnly = true

	cases := []struct {
		name  string
		entry actionEntry
		want  int
	}{
		{name: "a plural spells the word of its singular", entry: writer, want: -scoreUnmatchedActionWordPenalty},
		{name: "a plural that asks for the list spells list", entry: reader, want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scoreActionSpecificityValue(tc.entry, terms); got != tc.want {
				t.Errorf("scoreActionSpecificityValue() = %d, want %d", got, tc.want)
			}
			if score, _ := scoreActionSpecificity(tc.entry, terms); score != tc.want {
				t.Errorf("scoreActionSpecificity() = %d, want %d", score, tc.want)
			}
		})
	}
}

// TestClassifyVerbIntent_EveryVerbItRecognizes pins the class of each verb the
// classifier knows. The class decides which actions a query is nudged toward,
// and a verb that fell out of its list is silently reclassified as no intent at
// all, which removes the nudge instead of changing it: nothing else in the
// scorer would report the loss.
func TestClassifyVerbIntent_EveryVerbItRecognizes(t *testing.T) {
	cases := []struct {
		intent verbIntent
		verbs  []string
	}{
		{intent: verbIntentRead, verbs: []string{"get", "list", "read", "show", "fetch", "find", "search", "download"}},
		{intent: verbIntentWrite, verbs: []string{"create", "add", "new", "update", "edit", "set", "enable", "register"}},
		{intent: verbIntentDestructive, verbs: []string{"delete", "destroy", "remove", "revoke", "purge"}},
		{intent: verbIntentWorkflow, verbs: []string{"run", "rerun", "retry", "trigger", "play", "start", "cancel", "stop", "merge", "protect", "unprotect"}},
		{intent: verbIntentDiagnostic, verbs: []string{"debug", "diagnose", "inspect", "status", "log", "logs", "trace", "lint", "test"}},
	}

	for _, tc := range cases {
		for _, verb := range tc.verbs {
			t.Run(string(tc.intent)+"/"+verb, func(t *testing.T) {
				if got := classifyVerbIntent(verb); got != tc.intent {
					t.Fatalf("classifyVerbIntent(%q) = %q, want %q", verb, got, tc.intent)
				}
			})
		}
	}

	t.Run("a word that is not a verb", func(t *testing.T) {
		if got := classifyVerbIntent("pipeline"); got != "" {
			t.Fatalf("classifyVerbIntent(pipeline) = %q, want no intent", got)
		}
	})
}

// TestQueryVerbIntent_HighestPrecedenceWins verifies that a query carrying
// several verbs is read as the most consequential one, whichever order they
// arrive in. A destructive word anywhere in the query has to outrank the read
// verb beside it, or "get the pipeline and delete it" is scored as a read and
// the destructive action it names is never confirmed.
func TestQueryVerbIntent_HighestPrecedenceWins(t *testing.T) {
	cases := []struct {
		name  string
		terms []searchTerm
		want  verbIntent
	}{
		{name: "one read verb", terms: searchTermsFromWords("get"), want: verbIntentRead},
		{name: "one write verb", terms: searchTermsFromWords("create"), want: verbIntentWrite},
		{name: "read then destructive", terms: searchTermsFromWords("get", "delete"), want: verbIntentDestructive},
		{name: "destructive then read", terms: searchTermsFromWords("delete", "get"), want: verbIntentDestructive},
		{name: "destructive outranks diagnostic", terms: searchTermsFromWords("log", "delete"), want: verbIntentDestructive},
		{name: "workflow outranks write", terms: searchTermsFromWords("update", "retry"), want: verbIntentWorkflow},
		{name: "diagnostic outranks workflow", terms: searchTermsFromWords("retry", "log"), want: verbIntentDiagnostic},
		{name: "write outranks read", terms: searchTermsFromWords("get", "create"), want: verbIntentWrite},
		{name: "no verb at all", terms: searchTermsFromWords("pipeline", "project"), want: ""},
		{name: "no terms", terms: nil, want: ""},
		{name: "a verb that starts a domain name is no verb", terms: []searchTerm{{Raw: "merge", Noun: true}, {Raw: "requests"}}, want: ""},
		{name: "a read of a domain a verb starts", terms: []searchTerm{{Raw: "show"}, {Raw: "merge", Noun: true}, {Raw: "requests"}}, want: verbIntentRead},
		{name: "the same verb on its own", terms: []searchTerm{{Raw: "show"}, {Raw: "merge"}}, want: verbIntentWorkflow},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := queryVerbIntent(tc.terms); got != tc.want {
				t.Fatalf("queryVerbIntent() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestActionNameClassifiers_EachKeywordStandsAlone verifies that every keyword
// each action-name classifier looks for is enough on its own. These five
// classifiers decide which verb intent an action answers, so a keyword that
// stopped counting would quietly stop matching the actions named after it, and
// only for the domains that spell the operation that way.
func TestActionNameClassifiers_EachKeywordStandsAlone(t *testing.T) {
	cases := []struct {
		name       string
		classifier func(string) bool
		trueFor    []string
		falseFor   []string
	}{
		{
			name:       "isReadAction",
			classifier: isReadAction,
			trueFor:    []string{"get", "list", "get_config", "list_items", "status", "log", "report", "raw", "content"},
			falseFor:   []string{"create", "delete", "merge"},
		},
		{
			name:       "isWriteAction",
			classifier: isWriteAction,
			trueFor:    []string{"create", "add", "update", "edit", "set", "enable", "register", "approve"},
			falseFor:   []string{"get", "delete", "retry"},
		},
		{
			name:       "isDestructiveActionName",
			classifier: isDestructiveActionName,
			trueFor:    []string{"delete", "remove", "revoke", "destroy"},
			falseFor:   []string{"get", "create", "retry"},
		},
		{
			name:       "isWorkflowAction",
			classifier: isWorkflowAction,
			trueFor:    []string{"retry", "trigger", "play", "run", "merge", "protect", "cancel"},
			falseFor:   []string{"get", "list", "delete"},
		},
		{
			name:       "isDiagnosticAction",
			classifier: isDiagnosticAction,
			trueFor:    []string{"status", "log", "trace", "lint", "test", "health"},
			falseFor:   []string{"get", "create", "delete"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, action := range tc.trueFor {
				t.Run("matches "+action, func(t *testing.T) {
					if !tc.classifier(action) {
						t.Fatalf("%s(%q) = false, want true", tc.name, action)
					}
				})
			}
			for _, action := range tc.falseFor {
				t.Run("passes over "+action, func(t *testing.T) {
					if tc.classifier(action) {
						t.Fatalf("%s(%q) = true, want false", tc.name, action)
					}
				})
			}
		})
	}
}

// TestFormatSearchOutput_OmittedSectionsAndEmptyCells verifies the three places
// the search table chooses between a value and nothing at all. Each of them
// reads a length, and a section rendered from an empty list prints its label
// over nothing: an empty "Try:" line, a disambiguation line naming no action,
// or a Required Params cell that reads as if the action took none.
func TestFormatSearchOutput_OmittedSectionsAndEmptyCells(t *testing.T) {
	const header = "| Action ID | Score | Destructive | Required Params |\n| --- | --- | --- | --- |\n"

	t.Run("no suggestions falls back to the broader-terms hint", func(t *testing.T) {
		want := "## GitLab Catalog: no matching action\n\n- **Query**: `zzzz`\n" + wantHintsBlock(wantBroaderTermsHint)
		if got := formatSearchOutput(SearchOutput{Query: "zzzz"}); got != want {
			t.Fatalf("formatSearchOutput() = %q, want %q", got, want)
		}
	})

	t.Run("unambiguous results carry no disambiguation hint", func(t *testing.T) {
		want := "## GitLab Catalog: 1 matching action\n\n- **Query**: `project get`\n\n" + header +
			"| `project.get` | 0 | - | `project_id` |\n" +
			wantHintsBlock(wantFullSchemaHint, dynamicExecuteEnvelopeHint)
		got := formatSearchOutput(SearchOutput{
			Query:   "project get",
			Count:   1,
			Results: []SearchResult{{ID: "project.get", RequiredParams: []string{"project_id"}}},
		})
		if got != want {
			t.Fatalf("formatSearchOutput() = %q, want %q", got, want)
		}
	})

	t.Run("ambiguous results name the targets", func(t *testing.T) {
		want := "## GitLab Catalog: 1 matching action\n\n- **Query**: `list`\n\n" + header +
			"| `project.list` | 0 | - | - |\n" +
			wantHintsBlock("Use one canonical action ID explicitly: `group.list`.", wantFullSchemaHint, dynamicExecuteEnvelopeHint)
		got := formatSearchOutput(SearchOutput{
			Query:   "list",
			Count:   1,
			Results: []SearchResult{{ID: "project.list", AmbiguousWith: []string{"group.list"}}},
		})
		if got != want {
			t.Fatalf("formatSearchOutput() = %q, want %q", got, want)
		}
	})

	t.Run("an action with no required params shows a dash", func(t *testing.T) {
		want := "## GitLab Catalog: 1 matching action\n\n- **Query**: `current user`\n\n" + header +
			"| `user.current` | 0 | - | - |\n" +
			wantHintsBlock(wantFullSchemaHint, dynamicExecuteEnvelopeHint)
		got := formatSearchOutput(SearchOutput{
			Query:   "current user",
			Count:   1,
			Results: []SearchResult{{ID: "user.current"}},
		})
		if got != want {
			t.Fatalf("formatSearchOutput() = %q, want %q", got, want)
		}
	})
}

// TestFormatDescribeOutput_OptionalSections verifies that each optional line of
// a described action is written when it has content and left out when it does
// not. A label with nothing after it is worse than a missing line here: the
// description is what a model reads before its first call, and an empty
// "Required params" line reads as an action that takes none. The same holds
// of the card as a whole: one describing no action closes with no hint, since
// the hint tells a model to call the action ID the card names and an empty
// card names none.
func TestFormatDescribeOutput_OptionalSections(t *testing.T) {
	hints := wantHintsBlock(wantDescribeExecuteHint, dynamicExecuteEnvelopeHint)

	t.Run("a card describing nothing carries no execute hint", func(t *testing.T) {
		want := "## GitLab Catalog: 0 actions described\n\n"
		if got := formatDescribeOutput(DescribeOutput{}); got != want {
			t.Fatalf("formatDescribeOutput(empty) = %q, want %q", got, want)
		}
	})

	t.Run("everything the action carries is rendered", func(t *testing.T) {
		want := "## GitLab Catalog: 1 action described\n\n" +
			"### project.create\n\n" +
			"- **Tool**: `gitlab_project`\n" +
			"- **Action**: `create`\n" +
			"- **Usage**: creates a project in a namespace\n" +
			"- **Required params**: `name`, `path`\n" +
			"- **Related actions**: `project.get`\n" +
			"- **Parameter guidance**: `path`: the URL slug.\n" +
			"- **Schema URI**: `gitlab://tools/project.create`\n\n" +
			"#### Input schema\n\n" +
			"```json\n{\"type\":\"object\"}\n```\n\n" +
			"#### Example call\n\n" +
			"```json\n{\"tool\":\"gitlab_execute_action\",\"arguments\":{\"action\":\"project.create\",\"params\":{\"name\":\"demo\"}}}\n```\n" +
			hints
		got := formatDescribeOutput(DescribeOutput{Count: 1, Actions: []ActionDescription{{
			ID:             "project.create",
			Tool:           "gitlab_project",
			Action:         "create",
			Destructive:    false,
			Usage:          "creates a project in a namespace",
			RequiredParams: []string{"name", "path"},
			RelatedActions: []string{"project.get"},
			ParamGuidance:  map[string]toolutil.ParameterGuidance{"path": {ValueSource: "the URL slug"}},
			SchemaURI:      "gitlab://tools/project.create",
			InputSchema:    map[string]any{"type": "object"},
			Example: ActionExample{
				Tool:      "gitlab_execute_action",
				Arguments: map[string]any{"action": "project.create", "params": map[string]any{"name": "demo"}},
			},
		}}})
		if got != want {
			t.Fatalf("formatDescribeOutput() = %q, want %q", got, want)
		}
	})

	t.Run("what the action does not carry is left out", func(t *testing.T) {
		want := "## GitLab Catalog: 1 action described\n\n" +
			"### user.current\n\n" +
			"- **Tool**: `gitlab_user`\n" +
			"- **Action**: `current`\n" +
			"- **Schema URI**: `gitlab://tools/user.current`\n" +
			hints
		got := formatDescribeOutput(DescribeOutput{Count: 1, Actions: []ActionDescription{{
			ID:        "user.current",
			Tool:      "gitlab_user",
			Action:    "current",
			SchemaURI: "gitlab://tools/user.current",
		}}})
		if got != want {
			t.Fatalf("formatDescribeOutput() = %q, want %q", got, want)
		}
	})

	t.Run("a destructive action is marked with the warning sign", func(t *testing.T) {
		want := "## GitLab Catalog: 1 action described\n\n" +
			"### project.delete\n\n" +
			"- **Tool**: `gitlab_project`\n" +
			"- **Action**: `delete`\n" +
			"- " + toolutil.EmojiWarning + " **Destructive**\n" +
			"- **Schema URI**: `gitlab://tools/project.delete`\n" +
			hints
		got := formatDescribeOutput(DescribeOutput{Count: 1, Actions: []ActionDescription{{
			ID:          "project.delete",
			Tool:        "gitlab_project",
			Action:      "delete",
			Destructive: true,
			SchemaURI:   "gitlab://tools/project.delete",
		}}})
		if got != want {
			t.Fatalf("formatDescribeOutput() = %q, want %q", got, want)
		}
	})
}

// TestFormatFindOutput_RequiredParamsCell verifies the one cell of the find
// table that is written from a length. An action with no required parameters
// has to say so with a dash: an empty cell in a Markdown table reads as a
// missing value rather than as "none needed", and the row beside it is what a
// model copies its first call from.
func TestFormatFindOutput_RequiredParamsCell(t *testing.T) {
	const header = "| Action ID | Score | Destructive | Required Params |\n| --- | --- | --- | --- |\n"
	hints := wantHintsBlock(wantExecuteNowHint, dynamicExecuteEnvelopeHint, wantStructuredResultsHint)

	t.Run("no required params", func(t *testing.T) {
		want := "## GitLab Catalog: 1 matching action\n\n- **Query**: `current user`\n\n" + header +
			"| `user.current` | 10 | - | - |\n" + hints
		got := formatFindOutput(FindOutput{
			Query:   "current user",
			Count:   1,
			Results: []FindResult{{ID: "user.current", Score: 10}},
		}, nil)
		if got != want {
			t.Fatalf("formatFindOutput() = %q, want %q", got, want)
		}
	})

	t.Run("required params are listed", func(t *testing.T) {
		want := "## GitLab Catalog: 1 matching action\n\n- **Query**: `project get`\n\n" + header +
			"| `project.get` | 10 | - | `project_id` |\n" + hints
		got := formatFindOutput(FindOutput{
			Query:   "project get",
			Count:   1,
			Results: []FindResult{{ID: "project.get", Score: 10, RequiredParams: []string{"project_id"}}},
		}, nil)
		if got != want {
			t.Fatalf("formatFindOutput() = %q, want %q", got, want)
		}
	})

	t.Run("alternatives follow the required params", func(t *testing.T) {
		want := "## GitLab Catalog: 1 matching action\n\n- **Query**: `update security attribute`\n\n" + header +
			"| `security_attribute.update` | 10 | - | `attribute_id` and one of `name`, `description` or `color` |\n" + hints
		got := formatFindOutput(FindOutput{
			Query: "update security attribute",
			Count: 1,
			Results: []FindResult{{
				ID: "security_attribute.update", Score: 10,
				RequiredParams:      []string{"attribute_id"},
				RequiredParamsAnyOf: [][]string{{"name"}, {"description"}, {"color"}},
			}},
		}, nil)
		if got != want {
			t.Fatalf("formatFindOutput() = %q, want %q", got, want)
		}
	})

	t.Run("alternatives alone fill the cell", func(t *testing.T) {
		want := "## GitLab Catalog: 1 matching action\n\n- **Query**: `create snippet`\n\n" + header +
			"| `snippet.create` | 10 | - | one of `file_name` + `content` or `files` |\n" + hints
		got := formatFindOutput(FindOutput{
			Query: "create snippet",
			Count: 1,
			Results: []FindResult{{
				ID: "snippet.create", Score: 10,
				RequiredParamsAnyOf: [][]string{{"file_name", "content"}, {"files"}},
			}},
		}, nil)
		if got != want {
			t.Fatalf("formatFindOutput() = %q, want %q", got, want)
		}
	})
}

// TestWithAlternatives_JoinsTheRequiredParamsAndTheChoice verifies how the
// phrase of the alternative groups, which actioncatalog.AlternativesPhrase
// writes, joins the params every call needs, either of which may be empty.
func TestWithAlternatives_JoinsTheRequiredParamsAndTheChoice(t *testing.T) {
	joins := []struct {
		name         string
		required     string
		alternatives string
		want         string
	}{
		{name: "neither", want: ""},
		{name: "required alone", required: "`id`", want: "`id`"},
		{name: "alternatives alone", alternatives: "one of `a` or `b`", want: "one of `a` or `b`"},
		{name: "both", required: "`id`", alternatives: "one of `a` or `b`", want: "`id` and one of `a` or `b`"},
	}
	for _, tc := range joins {
		t.Run("join/"+tc.name, func(t *testing.T) {
			if got := withAlternatives(tc.required, tc.alternatives); got != tc.want {
				t.Fatalf("withAlternatives(%q, %q) = %q, want %q", tc.required, tc.alternatives, got, tc.want)
			}
		})
	}
}

// TestFormatSearchOutput_RequiredParamsCellNamesTheAlternatives verifies the
// search twin of the find cell: the alternatives a search result carries are
// written after its required params, so the table a model reads its first call
// from does not show an action that needs one of three params as one that
// needs none of them.
func TestFormatSearchOutput_RequiredParamsCellNamesTheAlternatives(t *testing.T) {
	got := formatSearchOutput(SearchOutput{
		Query: "update security category",
		Count: 1,
		Results: []SearchResult{{
			ID: "security_category.update", Score: 10,
			RequiredParams:      []string{"category_id"},
			RequiredParamsAnyOf: [][]string{{"name"}, {"description"}},
		}},
	})
	if want := "| `security_category.update` | 10 | - | `category_id` and one of `name` or `description` |"; !strings.Contains(got, want) {
		t.Fatalf("formatSearchOutput() = %q, want the row %q", got, want)
	}
}

// TestCompactGuidance_CatalogAddress_StaysAsWritten verifies the guidance cell
// of both discovery renderers keeps the addresses a usage note and a parameter
// example spell. A caller copies them, so the backslash the cell escaper writes
// for a value GitLab authored would reach the model inside the example, while
// what could end the cell is still escaped.
func TestCompactGuidance_CatalogAddress_StaysAsWritten(t *testing.T) {
	const (
		usage     = "Keep the git@ prefix of git@gitlab.example.com:a/b.git | see www.example.com"
		wantUsage = "Keep the git@ prefix of git@gitlab.example.com:a/b.git &#124; see www.example.com"
	)
	t.Run("find", func(t *testing.T) {
		got := compactFindGuidance(FindResult{
			Usage:          usage,
			RequiredParams: []string{"url"},
			ParamGuidance:  map[string]toolutil.ParameterGuidance{"url": {ExampleBinding: `params.url:"https://example.com/repo.git"`}},
		})
		want := wantUsage + " `url` example params.url:\"https://example.com/repo.git\"."
		if got != want {
			t.Errorf("compactFindGuidance() = %q, want %q", got, want)
		}
	})
	t.Run("search", func(t *testing.T) {
		if got := compactSearchGuidance(SearchResult{Usage: usage}); got != wantUsage {
			t.Errorf("compactSearchGuidance() = %q, want %q", got, wantUsage)
		}
	})
}

// TestActionRowCells_GuidanceAndWhy_TakeTheEscaperTheirTextNeeds verifies the
// two cells that are escaped where they are written apart: the guidance is the
// catalog's own prose and keeps its address, and the why can quote the caller's
// query, so an address in it is escaped as any value is.
func TestActionRowCells_GuidanceAndWhy_TakeTheEscaperTheirTextNeeds(t *testing.T) {
	cells := actionRowCells(actionRow{
		id:       "project.mirror_add",
		guidance: `params.url:"https://example.com/repo.git" a|b`,
		why:      `canonical_id matched "https://attacker.invalid/y"`,
	}, actionColumns{guidance: true, why: true})
	got := cells[len(cells)-2:]
	want := []string{
		`params.url:"https://example.com/repo.git" a&#124;b`,
		`canonical_id matched "https\://attacker.invalid/y"`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("actionRowCells() guidance and why = %q, want %q", got, want)
	}
}

// TestFormatDescribeOutput_CatalogAddress_StaysAsWritten verifies the two rows
// of the describe card that carry the catalog's own prose keep its addresses,
// as the finder's table does, while a pipe in them is still escaped and a
// value the catalog does not hold is not written as a row at all.
func TestFormatDescribeOutput_CatalogAddress_StaysAsWritten(t *testing.T) {
	got := formatDescribeOutput(DescribeOutput{Count: 1, Actions: []ActionDescription{{
		ID:             "project.mirror_add",
		Usage:          "Keep git@gitlab.example.com:a/b.git | as it is",
		RequiredParams: []string{"url"},
		ParamGuidance:  map[string]toolutil.ParameterGuidance{"url": {ExampleBinding: `params.url:"https://example.com/repo.git"`}},
	}}})
	t.Run("the usage row", func(t *testing.T) {
		want := "- **Usage**: Keep git@gitlab.example.com:a/b.git &#124; as it is\n"
		if !strings.Contains(got, want) {
			t.Errorf("formatDescribeOutput() = %q, want it to hold %q", got, want)
		}
	})
	t.Run("the guidance row", func(t *testing.T) {
		want := "- **Parameter guidance**: `url` example params.url:\"https://example.com/repo.git\".\n"
		if !strings.Contains(got, want) {
			t.Errorf("formatDescribeOutput() = %q, want it to hold %q", got, want)
		}
	})
	t.Run("an action with no prose has neither row", func(t *testing.T) {
		bare := formatDescribeOutput(DescribeOutput{Count: 1, Actions: []ActionDescription{{ID: "project.get"}}})
		if strings.Contains(bare, "**Usage**") || strings.Contains(bare, "**Parameter guidance**") {
			t.Errorf("formatDescribeOutput(no prose) = %q, want neither row", bare)
		}
	})
}

// TestFormatDescribeOutput_RequiredParamsNameTheAlternatives verifies the
// describe card's requirement line: the alternatives follow the params every
// call needs, and an action that needs only one of its alternatives still has
// the line, since a missing line reads as an action that takes nothing.
func TestFormatDescribeOutput_RequiredParamsNameTheAlternatives(t *testing.T) {
	cases := []struct {
		name   string
		action ActionDescription
		want   string
	}{
		{
			name: "required params and alternatives",
			action: ActionDescription{
				ID: "security_attribute.update", Tool: "gitlab_security_attribute", Action: "update",
				RequiredParams:      []string{"attribute_id"},
				RequiredParamsAnyOf: [][]string{{"name"}, {"color"}},
			},
			want: "- **Required params**: `attribute_id` and one of `name` or `color`\n",
		},
		{
			name: "alternatives alone",
			action: ActionDescription{
				ID: "security_scan_profile.attach", Tool: "gitlab_security_scan_profile", Action: "attach",
				RequiredParamsAnyOf: [][]string{{"project_ids"}, {"group_ids"}},
			},
			want: "- **Required params**: one of `project_ids` or `group_ids`\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatDescribeOutput(DescribeOutput{Count: 1, Actions: []ActionDescription{tc.action}})
			if !strings.Contains(got, tc.want) {
				t.Fatalf("formatDescribeOutput() = %q, want the line %q", got, tc.want)
			}
		})
	}
}

// TestWhyThisActionForEntry_SaysWhatTheCallNeeds verifies the fallback reason
// a close or ambiguous match carries when its action has no usage note: it
// names the params every call needs and the alternatives, and an action that
// needs nothing says so rather than ending on "required params ." with an
// empty list.
func TestWhyThisActionForEntry_SaysWhatTheCallNeeds(t *testing.T) {
	cases := []struct {
		name  string
		entry actionEntry
		want  string
	}{
		{
			name:  "a usage note wins",
			entry: actionEntry{ID: "widget.get", Usage: "Reads one widget.", RequiredParams: []string{"widget_id"}},
			want:  "Reads one widget.",
		},
		{
			name:  "required params",
			entry: actionEntry{ID: "widget.get", RequiredParams: []string{"project_id", "widget_id"}},
			want:  "Matches canonical action widget.get with required params project_id, widget_id.",
		},
		{
			name:  "required params and alternatives",
			entry: actionEntry{ID: "widget.update", RequiredParams: []string{"widget_id"}, RequiredParamsAnyOf: [][]string{{"name"}, {"color"}}},
			want:  "Matches canonical action widget.update with required params widget_id and one of name or color.",
		},
		{
			name:  "required params and exclusive alternatives",
			entry: actionEntry{ID: "widget.link", RequiredParams: []string{"group_id"}, RequiredParamsAnyOf: [][]string{{"cn"}, {"filter"}}, ExclusiveGroups: true},
			want:  "Matches canonical action widget.link with required params group_id and exactly one of cn or filter.",
		},
		{
			name:  "nothing required",
			entry: actionEntry{ID: "widget.list"},
			want:  "Matches canonical action widget.list, which has no required params.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := whyThisActionForEntry(tc.entry); got != tc.want {
				t.Fatalf("whyThisActionForEntry() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestFormatFindOutput_LowConfidenceAndAmbiguityAreSaidOutLoud verifies that a
// finder telling the model to execute the top row now also says when that row
// is a guess. The registry computes LowConfidence and AmbiguousWith and the
// table shows neither, so without these two hints the card's first sentence
// sends the model to act on a match the server already knows is uncertain.
func TestFormatFindOutput_LowConfidenceAndAmbiguityAreSaidOutLoud(t *testing.T) {
	const header = "| Action ID | Score | Destructive | Required Params |\n| --- | --- | --- | --- |\n"

	t.Run("a low-confidence top result is named", func(t *testing.T) {
		want := "## GitLab Catalog: 1 matching action\n\n- **Query**: `list`\n\n" + header +
			"| `project.list` | 10 | - | - |\n" +
			wantHintsBlock(
				wantExecuteNowHint,
				"Top result `project.list` is low confidence: read the rows and pick the intended action rather than taking the first.",
				dynamicExecuteEnvelopeHint,
				wantStructuredResultsHint,
			)
		got := formatFindOutput(FindOutput{
			Query:   "list",
			Count:   1,
			Results: []FindResult{{ID: "project.list", Score: 10, LowConfidence: true}},
		}, nil)
		if got != want {
			t.Fatalf("formatFindOutput() = %q, want %q", got, want)
		}
	})

	t.Run("an ambiguous alias names the actions it resolves to", func(t *testing.T) {
		want := "## GitLab Catalog: 1 matching action\n\n- **Query**: `list`\n\n" + header +
			"| `project.list` | 10 | - | - |\n" +
			wantHintsBlock(
				wantExecuteNowHint,
				"Use one canonical action ID explicitly: `group.list`, `project.list`.",
				dynamicExecuteEnvelopeHint,
				wantStructuredResultsHint,
			)
		got := formatFindOutput(FindOutput{
			Query:   "list",
			Count:   1,
			Results: []FindResult{{ID: "project.list", Score: 10, AmbiguousWith: []string{"project.list", "group.list"}}},
		}, nil)
		if got != want {
			t.Fatalf("formatFindOutput() = %q, want %q", got, want)
		}
	})
}

// TestSelectColumns_HeaderAndRowAreFilteredIdentically verifies the one
// mechanism that keeps a row from carrying a cell its header never declared:
// both go through selectColumns with the same flags, over one column order.
// A row with an extra cell renders as a broken table, and a reader that lays
// a table out by its header drops the extra value on the floor.
func TestSelectColumns_HeaderAndRowAreFilteredIdentically(t *testing.T) {
	row := actionRow{id: "project.get", score: 10, requiredParams: []string{"project_id"}, guidance: "g", why: "w"}
	cases := []struct {
		name string
		cols actionColumns
		want []string
	}{
		{name: "neither", cols: actionColumns{}, want: []string{"Action ID", "Score", "Destructive", "Required Params"}},
		{name: "guidance", cols: actionColumns{guidance: true}, want: []string{"Action ID", "Score", "Destructive", "Required Params", "Guidance"}},
		{name: "why", cols: actionColumns{why: true}, want: []string{"Action ID", "Score", "Destructive", "Required Params", "Why"}},
		{name: "both", cols: actionColumns{guidance: true, why: true}, want: actionMatchColumns},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			header := selectColumns(actionMatchColumns, tc.cols)
			if !slices.Equal(header, tc.want) {
				t.Fatalf("selectColumns(header) = %v, want %v", header, tc.want)
			}
			if cells := actionRowCells(row, tc.cols); len(cells) != len(header) {
				t.Fatalf("actionRowCells() = %v cells, want the header's %d", cells, len(header))
			}
		})
	}

	t.Run("every column has a keep decision", func(t *testing.T) {
		if got, want := len(actionColumns{}.kept()), len(actionMatchColumns); got != want {
			t.Fatalf("kept() = %d decisions, want one per column (%d)", got, want)
		}
	})
}

// TestFormatFindOutput_EveryRowHasAsManyCellsAsTheHeader verifies the same
// invariant end to end, on the document the finder writes: whatever the
// result carries, the rendered row has the cells the rendered header
// declared.
func TestFormatFindOutput_EveryRowHasAsManyCellsAsTheHeader(t *testing.T) {
	explanation := &ScoringExplanation{
		TotalScore:   200,
		MatchedTerms: 2,
		Reasons: []MatchReason{{
			Field:        searchFieldCanonicalID,
			QueryTerm:    "project",
			MatchedValue: "project.get",
			Score:        scoreCanonicalExact,
		}},
	}

	cases := []struct {
		name   string
		result FindResult
	}{
		{name: "neither guidance nor explanations", result: FindResult{ID: "project.get", Score: 10}},
		{name: "guidance only", result: FindResult{ID: "project.delete", Score: 10, Destructive: true}},
		{name: "explanations only", result: FindResult{ID: "project.get", Score: 10, Explanation: explanation}},
		{name: "both", result: FindResult{ID: "project.delete", Score: 10, Destructive: true, Explanation: explanation}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := formatFindOutput(FindOutput{Query: "project", Count: 1, Results: []FindResult{tc.result}}, nil)

			headerCells := 0
			for line := range strings.SplitSeq(out, "\n") {
				switch {
				case strings.HasPrefix(line, "| Action ID "):
					headerCells = strings.Count(line, "|") - 1
				case strings.HasPrefix(line, "| `"):
					if cells := strings.Count(line, "|") - 1; cells != headerCells {
						t.Fatalf("row %q has %d cells, want the header's %d, in %q", line, cells, headerCells, out)
					}
				}
			}
			if headerCells == 0 {
				t.Fatalf("formatFindOutput() = %q, want a table header", out)
			}
		})
	}
}

// TestHasFindGuidance_EachSignalAlone verifies that any one of the three
// signals opens the Guidance column. Parameter guidance without a usage note or
// a destructive flag is the case the column exists for, and a result carrying
// only that would otherwise have its guidance computed and then dropped,
// because the column it belongs in was never opened.
func TestHasFindGuidance_EachSignalAlone(t *testing.T) {
	cases := []struct {
		name   string
		result FindResult
		want   bool
	}{
		{name: "destructive alone", result: FindResult{ID: "project.delete", Destructive: true}, want: true},
		{name: "usage alone", result: FindResult{ID: "project.get", Usage: "reads one project"}, want: true},
		{name: "blank usage is not a signal", result: FindResult{ID: "project.get", Usage: "   "}, want: false},
		{
			name: "parameter guidance alone",
			result: FindResult{
				ID:            "project.get",
				ParamGuidance: map[string]toolutil.ParameterGuidance{"project_id": {ValueSource: "the project path"}},
			},
			want: true,
		},
		{name: "nothing to say", result: FindResult{ID: "project.get"}, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasFindGuidance([]FindResult{tc.result}); got != tc.want {
				t.Fatalf("hasFindGuidance() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestHasSearchGuidance_EachSignalAlone is the search twin of the test above:
// either of the two signals a search result can carry opens its Guidance
// column on its own. A destructive action with no usage note is the common
// case, since most of the catalog carries no note, and a column that needed
// both would drop the confirm reminder from every row that needs it most.
func TestHasSearchGuidance_EachSignalAlone(t *testing.T) {
	cases := []struct {
		name   string
		result SearchResult
		want   bool
	}{
		{name: "destructive alone", result: SearchResult{ID: "project.delete", Destructive: true}, want: true},
		{name: "usage alone", result: SearchResult{ID: "project.get", Usage: "reads one project"}, want: true},
		{name: "blank usage is not a signal", result: SearchResult{ID: "project.get", Usage: "   "}, want: false},
		{name: "nothing to say", result: SearchResult{ID: "project.get"}, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasSearchGuidance([]SearchResult{tc.result}); got != tc.want {
				t.Errorf("hasSearchGuidance() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestAmbiguousTargetsFromFindResults_UsesTheFirstPopulatedSet is the find
// twin of the search test of the same name: the ambiguity set comes from the
// first result that carries one, so a top result without a set does not hide
// the set a lower row carries. The finder's hints tell a model to execute the
// top row at once, and this set is what tells it to choose instead.
func TestAmbiguousTargetsFromFindResults_UsesTheFirstPopulatedSet(t *testing.T) {
	t.Run("skips results without an ambiguity set", func(t *testing.T) {
		results := []FindResult{
			{ID: "project.get"},
			{ID: "project.list", AmbiguousWith: []string{"project.list", "group.list", "project.list"}},
			{ID: "group.get", AmbiguousWith: []string{"unused.target"}},
		}
		if got := ambiguousTargetsFromFindResults(results); !slices.Equal(got, []string{"group.list", "project.list"}) {
			t.Errorf("ambiguousTargetsFromFindResults() = %v, want the deduplicated first set", got)
		}
	})

	t.Run("no result carries one", func(t *testing.T) {
		if got := ambiguousTargetsFromFindResults([]FindResult{{ID: "project.get"}, {ID: "project.list"}}); got != nil {
			t.Errorf("ambiguousTargetsFromFindResults() = %v, want nil", got)
		}
	})
}

// auditWithheld binds a client whose authority withholds custom.audit, which
// is what a fine-grained session's requests carry.
func auditWithheld() context.Context {
	client := gitlabclient.NewUnboundClient("https://gitlab.example.com")
	client.SetAuthority(finegrained.Unevaluated(&finegrained.Table{
		Version: "19.4.1-ee",
		Actions: []finegrained.Requirement{{ID: "custom.audit", Denied: &finegrained.Denial{
			Cause: finegrained.CauseTypeUndeclared, Element: "Namespace", Effect: finegrained.EffectNull,
		}}},
	}, finegrained.FallbackNone, ""))
	return gitlabclient.WithClient(context.Background(), client)
}

// inspectDegraded binds a client whose authority serves custom.inspect with a
// part GitLab leaves empty for a fine-grained token.
func inspectDegraded() context.Context {
	client := gitlabclient.NewUnboundClient("https://gitlab.example.com")
	client.SetAuthority(finegrained.Unevaluated(&finegrained.Table{
		Version:  "19.4.1-ee",
		Elements: []finegrained.Element{{Path: "project.issueLinks.nodes", Type: "VulnerabilityIssueLink", Undeclared: true, Effect: finegrained.EffectRemoved}},
		Actions:  []finegrained.Requirement{{ID: "custom.inspect", Degraded: []uint32{0}, GraphQL: true}},
	}, finegrained.FallbackNone, ""))
	return gitlabclient.WithClient(context.Background(), client)
}

// textCatalogForDynamicTest is a catalog of one write, custom.inspect, whose
// group renders every answer as text, so a note added to the answer can be
// read back from it.
func textCatalogForDynamicTest(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	catalog := actioncatalog.NewCatalog()
	group := actioncatalog.NewGroup(actioncatalog.GroupOptions{
		ToolName: "gitlab_custom",
		FormatResult: func(result any) *mcp.CallToolResult {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("%+v", result)}}}
		},
	})
	group.SetAction(actioncatalog.Action{Name: "inspect", Route: customCatalogRouteForDynamicTest()})
	if err := catalog.AddGroup(group); err != nil {
		t.Fatalf("AddGroup() error = %v", err)
	}
	return catalog
}

// TestExecute_FineGrained_SafeModePreviewCarriesNoNote verifies execute
// answers a fine-grained session's write in safe mode with the preview and no
// note on what GitLab leaves empty in its answer, since nothing was sent to
// GitLab; the same action executed outside safe mode carries the note, which is
// what makes its absence from the preview about the preview.
func TestExecute_FineGrained_SafeModePreviewCarriesNoNote(t *testing.T) {
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: ExecuteActionToolName}}
	input := ExecuteInput{Action: "custom.inspect", Params: map[string]any{"target": "x"}}
	const note = "leaves part of this answer empty"

	served, _, err := NewRegistryFromCatalog(textCatalogForDynamicTest(t)).Execute(inspectDegraded(), req, input)
	if err != nil || served == nil || !strings.Contains(served.Content[0].(*mcp.TextContent).Text, note) {
		t.Fatalf("Execute(custom.inspect) = %+v, %v; want the degraded note: the control is broken", served, err)
	}
	previewed, _, err := NewRegistryFromCatalog(textCatalogForDynamicTest(t).WithSafeModePreviews()).Execute(inspectDegraded(), req, input)
	if err != nil || previewed == nil {
		t.Fatalf("Execute(custom.inspect) in safe mode = %+v, %v", previewed, err)
	}
	text := previewed.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "custom.inspect") || strings.Contains(text, note) {
		t.Errorf("Execute(custom.inspect) in safe mode = %q, want the preview naming the action and no note", text)
	}
}

// findIDs returns the action IDs a find answered with.
func findIDs(t *testing.T, registry *Registry, ctx context.Context, query string) []string {
	t.Helper()
	_, output, err := registry.Find(ctx, nil, FindInput{Query: query, Limit: 5})
	if err != nil {
		t.Fatalf("Find(%q) error = %v", query, err)
	}
	ids := make([]string, 0, len(output.Results))
	for _, result := range output.Results {
		ids = append(ids, result.ID)
	}
	return ids
}

// TestFind_FineGrained_ListsOnlyWhatTheSessionMayRun verifies find leaves out
// of a fine-grained session's results an action it may not run, offers it to
// a classic session and to the server's own inspection, and still publishes a
// related-actions link to it, since following that link explains the
// narrowing.
func TestFind_FineGrained_ListsOnlyWhatTheSessionMayRun(t *testing.T) {
	registry := NewRegistryFromCatalog(customCatalogForDynamicTest(t))
	if ids := findIDs(t, registry, auditWithheld(), "audit"); slices.Contains(ids, "custom.audit") {
		t.Errorf("a fine-grained find = %v, want custom.audit left out", ids)
	}
	for name, ctx := range map[string]context.Context{
		"a classic session":       context.Background(),
		"the server's inspection": toolutil.WithInternalInspection(auditWithheld()),
	} {
		t.Run(name, func(t *testing.T) {
			if ids := findIDs(t, registry, ctx, "audit"); !slices.Contains(ids, "custom.audit") {
				t.Errorf("find = %v, want custom.audit offered", ids)
			}
		})
	}
	_, output, err := registry.Find(auditWithheld(), nil, FindInput{Query: "bespoke", Limit: 1})
	if err != nil || len(output.Results) != 1 || !slices.Contains(output.Results[0].RelatedActions, "custom.audit") {
		t.Errorf("Find(bespoke) = %+v, %v; want custom.inspect still linking custom.audit", output, err)
	}
}

// TestExecute_FineGrained_WithholdsBeforeTheParametersAreChecked verifies
// execute answers a fine-grained session's call to an action it may not run
// with the reason, prefixed with its own tool name, before it checks the
// parameters, so a call missing a required one is still told the action is
// withheld; and that an action it may run is executed.
func TestExecute_FineGrained_WithholdsBeforeTheParametersAreChecked(t *testing.T) {
	registry := NewRegistryFromCatalog(customCatalogForDynamicTest(t))
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: ExecuteActionToolName}}
	result, _, err := registry.Execute(auditWithheld(), req, ExecuteInput{Action: "custom.audit"})
	if err != nil || result == nil || !result.IsError {
		t.Fatalf("Execute(custom.audit) = %+v, %v; want the withheld answer", result, err)
	}
	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.HasPrefix(text, `gitlab_execute_action: action "custom.audit" exists but is not available to a fine-grained personal access token`) {
		t.Errorf("Execute(custom.audit) text = %q", text)
	}
	result, _, err = registry.Execute(auditWithheld(), req, ExecuteInput{Action: "custom.inspect", Params: map[string]any{"target": "x"}})
	if err != nil || result == nil || result.IsError {
		t.Errorf("Execute(custom.inspect) = %+v, %v; want it run", result, err)
	}
}
