// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// site_stats_test.go verifies the single-sourced documentation stats payload.
//
// These tests ensure the committed site/src/data/stats.json stays in lock-step
// with the live MCP surface (acting as an in-repo equivalent of the -check
// gate), that per-tier counts are internally consistent, that the write and
// check paths of the generator behave on disk, and that the completion
// argument-type count matches the canonical documentation.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/docgen"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/mcpsurface"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/freshness"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
	dynamictools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dynamic"
)

// newSiteStats builds the stats payload from a mock self-managed client and a
// GitLab.com client, matching how main wires generateSiteStats. The payload is
// generated once and shared (generateSiteStats builds the full catalog for
// every tier, ~12s); tests must treat it as read-only.
var (
	siteStatsOnce   sync.Once
	siteStatsShared siteStats
	errSiteStats    error
)

func newSiteStats(t *testing.T) siteStats {
	t.Helper()
	siteStatsOnce.Do(func() {
		siteStatsShared, errSiteStats = generateSiteStats(newAuditMetricsClient(t), newGitLabComClient(t))
	})
	if errSiteStats != nil {
		t.Fatalf("generateSiteStats() error: %v", errSiteStats)
	}
	return siteStatsShared
}

// TestSiteStatsTierOrdering verifies the derived counts respect the nested
// tier model (Free ⊂ Premium ⊂ Ultimate ⊂ GitLab.com) and that the fixed
// surfaces (dynamic tools, version) carry their expected shape.
func TestSiteStatsTierOrdering(t *testing.T) {
	stats := newSiteStats(t)

	if stats.Version == "" {
		t.Error("version must be read from the VERSION file, got empty string")
	}
	if stats.Dynamic != 2 {
		t.Errorf("dynamic tools = %d, want 2 (find + execute)", stats.Dynamic)
	}
	if stats.Resources <= 0 || stats.Prompts <= 0 || stats.ToolPackages <= 0 {
		t.Errorf("resources/prompts/tool_packages must be positive: %+v", stats)
	}

	// Each chain climbs one instance's tiers, so a later figure never falls
	// below an earlier one. GitLab.com climbs through its own Premium figure,
	// which may exceed self-managed Premium (Orbit) but never falls below it.
	chains := []struct {
		name   string
		counts []int
	}{
		{name: "individual tools", counts: []int{stats.Tools.Free, stats.Tools.Premium, stats.Tools.UltimateSelfManaged, stats.Tools.GitLabCom}},
		{name: "catalog groups", counts: []int{stats.CatalogGroups.Free, stats.CatalogGroups.Premium, stats.CatalogGroups.Ultimate}},
		{name: "meta tools, self-managed", counts: []int{stats.Meta.Base, stats.Meta.Premium, stats.Meta.SelfManagedEnterprise, stats.Meta.GitLabCom}},
		{name: "meta tools, GitLab.com", counts: []int{stats.Meta.Base, stats.Meta.Premium, stats.Meta.GitLabComPremium, stats.Meta.GitLabCom}},
		{name: "catalog actions, self-managed", counts: []int{stats.CatalogActions.Free, stats.CatalogActions.Premium, stats.CatalogActions.SelfManagedEnterprise, stats.CatalogActions.GitLabCom}},
		{name: "catalog actions, GitLab.com", counts: []int{stats.CatalogActions.Free, stats.CatalogActions.Premium, stats.CatalogActions.GitLabComPremium, stats.CatalogActions.GitLabCom}},
	}
	for _, chain := range chains {
		t.Run(chain.name, func(t *testing.T) {
			if !slices.IsSorted(chain.counts) {
				t.Errorf("%s not monotonic across tiers: %v", chain.name, chain.counts)
			}
		})
	}
}

// committedSiteStatsPath returns the path of the committed site stats file.
//
// It defers to the harness first ([freshness.SkipIfDeferred]), before the
// payload it would otherwise generate: this file is refreshed once at the top
// of a stack and every layer below carries it stale on purpose (issue 644).
// The failure tests below use a temporary file instead and are not deferred,
// so a stale file still fails the check itself on every run.
func committedSiteStatsPath(t *testing.T) string {
	t.Helper()
	freshness.SkipIfDeferred(t)
	return filepath.Join(repositoryRoot(), "site", "src", "data", "stats.json")
}

// TestCommittedSiteStatsPath_DefersOnlyWhenAsked verifies the harness switch in
// both directions: with the variable set the committed file is left alone, and
// with it set to "checked" the path is resolved and the file behind it is
// there to be compared, which is what keeps the stats gated where the refresh
// lands.
func TestCommittedSiteStatsPath_DefersOnlyWhenAsked(t *testing.T) {
	var skipped bool
	t.Run("deferred", func(t *testing.T) {
		t.Setenv(freshness.EnvVar, "deferred")
		defer func() { skipped = t.Skipped() }()
		committedSiteStatsPath(t)
	})
	if !skipped {
		t.Error("committedSiteStatsPath() named the committed file the harness asked it to leave alone")
	}

	skipped = true
	t.Run("checked", func(t *testing.T) {
		t.Setenv(freshness.EnvVar, "checked")
		defer func() { skipped = t.Skipped() }()
		if _, err := os.Stat(committedSiteStatsPath(t)); err != nil {
			t.Errorf("stat the committed stats file: %v", err)
		}
	})
	if skipped {
		t.Error("committedSiteStatsPath() skipped a comparison the harness asked for")
	}
}

// TestSiteStatsMatchesCommittedFile verifies the committed
// site/src/data/stats.json equals the freshly generated payload. This is the
// in-repo guard mirroring `audit_metrics -site-stats ... -check`.
func TestSiteStatsMatchesCommittedFile(t *testing.T) {
	path := committedSiteStatsPath(t)
	want := renderSiteStatsJSON(newSiteStats(t))
	got, err := os.ReadFile(path) //#nosec G304 -- fixed in-repo path
	if err != nil {
		t.Fatalf("read committed stats.json: %v", err)
	}
	if !bytes.Equal(docgen.NormalizeNewlines(got), docgen.NormalizeNewlines(want)) {
		t.Errorf("%s is stale; regenerate with: go run ./cmd/audit_metrics/ -site-stats site/src/data/stats.json", path)
	}
}

// TestWriteOrCheckSiteStats_CommittedFile_PassesCheck verifies the -check
// mode accepts the committed stats file for the live payload, which is the
// exact call `make check-site-stats` makes.
func TestWriteOrCheckSiteStats_CommittedFile_PassesCheck(t *testing.T) {
	path := committedSiteStatsPath(t)
	if err := writeOrCheckSiteStats(path, newSiteStats(t), true); err != nil {
		t.Fatalf("writeOrCheckSiteStats(check) error: %v", err)
	}
}

// TestWriteOrCheckSiteStats_WriteThenCheck_RoundTrips verifies the write mode
// creates the target directory and emits the prettier-compatible payload, and
// that the check mode then accepts what was written, CRLF line endings
// included.
func TestWriteOrCheckSiteStats_WriteThenCheck_RoundTrips(t *testing.T) {
	stats := siteStats{Version: "1.2.3", Dynamic: 2, Resources: 45, Prompts: 37, Completions: 17, Capabilities: 4, ToolPackages: 175}
	path := filepath.Join(t.TempDir(), "site", "src", "data", "stats.json")

	if err := writeOrCheckSiteStats(path, stats, false); err != nil {
		t.Fatalf("writeOrCheckSiteStats(write) error: %v", err)
	}
	written, err := os.ReadFile(path) //#nosec G304 -- temp path built by the test
	if err != nil {
		t.Fatalf("read written stats: %v", err)
	}
	want := renderSiteStatsJSON(stats)
	if string(written) != string(want) {
		t.Fatalf("written stats =\n%s\nwant\n%s", written, want)
	}
	if !strings.HasPrefix(string(written), "{\n  \"version\": \"1.2.3\",\n") || !strings.HasSuffix(string(written), "}\n") {
		t.Fatalf("written stats are not 2-space indented with a trailing newline:\n%s", written)
	}

	if checkErr := writeOrCheckSiteStats(path, stats, true); checkErr != nil {
		t.Fatalf("writeOrCheckSiteStats(check) after write error: %v", checkErr)
	}
	crlf := strings.ReplaceAll(string(want), "\n", "\r\n")
	if writeErr := os.WriteFile(path, []byte(crlf), 0o600); writeErr != nil {
		t.Fatalf("write CRLF stats: %v", writeErr)
	}
	if crlfErr := writeOrCheckSiteStats(path, stats, true); crlfErr != nil {
		t.Fatalf("writeOrCheckSiteStats(check) rejected CRLF line endings: %v", crlfErr)
	}
}

// TestWriteOrCheckSiteStats_Failures_ReturnActionableErrors verifies each
// failure names what went wrong: a stale committed file, a file that cannot
// be read in check mode, a target whose directory cannot be created, and a
// target that cannot be written.
func TestWriteOrCheckSiteStats_Failures_ReturnActionableErrors(t *testing.T) {
	stats := siteStats{Version: "1.2.3", Dynamic: 2}
	root := t.TempDir()
	stale := filepath.Join(root, "stale.json")
	if err := os.WriteFile(stale, []byte("{\n  \"version\": \"0.0.0\"\n}\n"), 0o600); err != nil {
		t.Fatalf("write stale stats: %v", err)
	}
	blocker := filepath.Join(root, "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("write blocker file: %v", err)
	}
	directory := filepath.Join(root, "directory")
	if err := os.Mkdir(directory, 0o750); err != nil {
		t.Fatalf("mkdir target directory: %v", err)
	}

	tests := []struct {
		name      string
		path      string
		checkOnly bool
		want      string
	}{
		{name: "stale file fails the check", path: stale, checkOnly: true, want: stale + " is stale; run go run ./cmd/audit_metrics/ -site-stats " + stale},
		{name: "missing file fails the check", path: filepath.Join(root, "missing.json"), checkOnly: true, want: "read " + filepath.Join(root, "missing.json")},
		{name: "parent that is a file fails the write", path: filepath.Join(blocker, "stats.json"), want: "create directory for " + filepath.Join(blocker, "stats.json")},
		{name: "target that is a directory fails the write", path: directory, want: "write " + directory},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := writeOrCheckSiteStats(tt.path, stats, tt.checkOnly)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("writeOrCheckSiteStats() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

// TestGenerateSiteStats_RealSurfaces_MeasuresEveryFieldFromItsOwnSource
// verifies the whole payload against each count read straight from the
// listing, catalog or constant it names. The builders fill three and four
// fields of one type side by side, so measuring Premium at Ultimate, or
// writing the capabilities count where the completions one belongs, is a
// legal literal; the committed stats.json is the only other thing that would
// notice, and that comparison is deferred on every stacked layer.
func TestGenerateSiteStats_RealSurfaces_MeasuresEveryFieldFromItsOwnSource(t *testing.T) {
	client := newAuditMetricsClient(t)
	gitLabCom := newGitLabComClient(t)
	// The Free figures the site publishes describe Community Edition, and no
	// paid tier exists on one.
	build := func(tier edition.Tier) edition.Build {
		if tier == edition.Free {
			return edition.BuildCommunity
		}
		return edition.BuildEnterprise
	}
	groups := func(tier edition.Tier) int {
		catalog, err := tools.BuildActionCatalog(client, tools.ActionCatalogOptions{Tier: tier, Build: build(tier), IncludeMCP: true})
		if err != nil {
			t.Fatalf("BuildActionCatalog(%v): %v", tier, err)
		}
		return catalog.CountGroups()
	}
	routes := func(c *gitlabclient.Client, tier edition.Tier) int {
		catalog, err := tools.BuildActionCatalog(c, tools.ActionCatalogOptions{Tier: tier, Build: build(tier), IncludeMCP: true})
		if err != nil {
			t.Fatalf("BuildActionCatalog(%v): %v", tier, err)
		}
		withStandalone, err := dynamictools.AddStandaloneCatalog(catalog, c, dynamictools.StandaloneOptions{})
		if err != nil {
			t.Fatalf("AddStandaloneCatalog(%v): %v", tier, err)
		}
		return countActionRoutes(withStandalone.ActionMaps())
	}
	version, err := readVersionFileAt(repositoryRoot())
	if err != nil {
		t.Fatalf("readVersionFileAt(): %v", err)
	}
	resources, templates := mcpsurface.Resources(client)

	want := siteStats{
		Version: version,
		Tools: siteToolCounts{
			Free:                len(mcpsurface.IndividualTools(client, edition.Free)),
			Premium:             len(mcpsurface.IndividualTools(client, edition.Premium)),
			UltimateSelfManaged: len(mcpsurface.IndividualTools(client, edition.Ultimate)),
			GitLabCom:           len(mcpsurface.IndividualTools(gitLabCom, edition.Ultimate)),
		},
		Meta: siteMetaCounts{
			Base:                  len(mcpsurface.MetaTools(client, edition.Free)),
			Premium:               len(mcpsurface.MetaTools(client, edition.Premium)),
			SelfManagedEnterprise: len(mcpsurface.MetaTools(client, edition.Ultimate)),
			GitLabComPremium:      len(mcpsurface.MetaTools(gitLabCom, edition.Premium)),
			GitLabCom:             len(mcpsurface.MetaTools(gitLabCom, edition.Ultimate)),
		},
		Dynamic: 2,
		CatalogActions: siteCatalogActions{
			Free:                  routes(client, edition.Free),
			Premium:               routes(client, edition.Premium),
			SelfManagedEnterprise: routes(client, edition.Ultimate),
			GitLabComPremium:      routes(gitLabCom, edition.Premium),
			GitLabCom:             routes(gitLabCom, edition.Ultimate),
		},
		CatalogGroups: siteCatalogGroups{Free: groups(edition.Free), Premium: groups(edition.Premium), Ultimate: groups(edition.Ultimate)},
		Resources:     len(resources) + len(templates),
		Prompts:       len(mcpsurface.Prompts(client)),
		Completions:   siteCompletionArgNames,
		Capabilities:  siteCapabilities,
		ToolPackages:  countToolPackageDirsAt(filepath.Join(repositoryRoot(), "internal", "tools")),
	}
	if got := newSiteStats(t); got != want {
		t.Fatalf("generateSiteStats() =\n%+v\nwant\n%+v", got, want)
	}
}

// failVersionRead makes the VERSION read fail with err for the rest of the
// test, and puts the real read back when it ends.
func failVersionRead(t *testing.T, err error) {
	t.Helper()
	original := readVersionFile
	readVersionFile = func() (string, error) { return "", err }
	t.Cleanup(func() { readVersionFile = original })
}

// TestGenerateSiteStats_VersionUnreadable_ReturnsTheReadFailure verifies an
// unreadable VERSION file ends the payload: the read failure itself comes
// back, and nothing measured before it travels with it, since half a stats
// file is not worth publishing.
func TestGenerateSiteStats_VersionUnreadable_ReturnsTheReadFailure(t *testing.T) {
	planted := errors.New("read VERSION: planted failure")
	failVersionRead(t, planted)

	stats, err := generateSiteStats(newAuditMetricsClient(t), newGitLabComClient(t))

	if !errors.Is(err, planted) {
		t.Fatalf("generateSiteStats() error = %v, want the planted VERSION failure", err)
	}
	if stats != (siteStats{}) {
		t.Fatalf("generateSiteStats() = %+v, want no payload", stats)
	}
}

// TestReadVersionFile_RepositoryVersion_MatchesVersionFile verifies the
// published version is the trimmed content of the repository VERSION file.
func TestReadVersionFile_RepositoryVersion_MatchesVersionFile(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repositoryRoot(), "VERSION"))
	if err != nil {
		t.Fatalf("read VERSION: %v", err)
	}
	want := strings.TrimSpace(string(raw))
	if want == "" {
		t.Fatal("VERSION file is empty")
	}
	got, err := readVersionFile()
	if err != nil {
		t.Fatalf("readVersionFile() error: %v", err)
	}
	if got != want {
		t.Fatalf("readVersionFile() = %q, want %q", got, want)
	}
}

// TestReadVersionFileAt_MissingFile_ReturnsReadError verifies a missing
// VERSION file travels back to the caller as an error naming the read,
// rather than publishing stats with an empty version.
func TestReadVersionFileAt_MissingFile_ReturnsReadError(t *testing.T) {
	root := t.TempDir()

	got, err := readVersionFileAt(root)

	if err == nil || !strings.Contains(err.Error(), "read VERSION: ") {
		t.Fatalf("readVersionFileAt(missing) error = %v, want the VERSION read failure", err)
	}
	if got != "" {
		t.Fatalf("readVersionFileAt(missing) = %q, want no version", got)
	}
}

// sitePageCount is one site page that states a count in prose, and the phrase
// that states it.
type sitePageCount struct {
	page   string
	phrase string
}

// assertSitePagesStateCount fails for every page that does not carry its
// phrase. page is relative to the site's docs collection, the Spanish twin
// under es/, so both languages are held to the same figure.
func assertSitePagesStateCount(t *testing.T, constant string, pages []sitePageCount) {
	t.Helper()
	docs := filepath.Join(repositoryRoot(), "site", "src", "content", "docs")
	for _, tt := range pages {
		t.Run(tt.page, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(docs, filepath.FromSlash(tt.page))) //#nosec G304 -- fixed in-repo path
			if err != nil {
				t.Fatalf("read %s: %v", tt.page, err)
			}
			if !strings.Contains(string(data), tt.phrase) {
				t.Errorf("%s does not contain %q; update %s or the page", tt.page, tt.phrase, constant)
			}
		})
	}
}

// TestSiteStatsCapabilitiesMatchesDocs pins siteCapabilities to the count the
// site's capability overview states in both languages, so the published
// number cannot silently drift from the canonical capability reference.
//
// This is the guard the fourth capability shipped without: the site's
// overview pages said "three MCP protocol capabilities" for as long as the
// count lived only in hand-written prose, and nothing failed.
func TestSiteStatsCapabilitiesMatchesDocs(t *testing.T) {
	n := strconv.Itoa(siteCapabilities)
	assertSitePagesStateCount(t, "siteCapabilities", []sitePageCount{
		{page: "capabilities/overview.mdx", phrase: "the **" + n + " MCP capabilities**"},
		{page: "es/capabilities/overview.mdx", phrase: "las **" + n + " capacidades MCP**"},
	})
}

// TestSiteStatsCompletionsMatchesDocs pins siteCompletionArgNames to the count
// the site's completions page states in both languages, so the published
// number cannot silently drift from the canonical capability reference.
func TestSiteStatsCompletionsMatchesDocs(t *testing.T) {
	n := strconv.Itoa(siteCompletionArgNames)
	assertSitePagesStateCount(t, "siteCompletionArgNames", []sitePageCount{
		{page: "capabilities/completions.mdx", phrase: "completes **" + n + " argument names**"},
		{page: "es/capabilities/completions.mdx", phrase: "completa **" + n + " nombres de argumento**"},
	})
}

// TestReadme_Counts_MatchTheCommittedSiteStats holds every count the README
// states in prose to the committed stats.json it is copied from: the actions
// the dynamic surface reaches on GitLab.com in the opening line, and the
// resources and prompts in the list of reasons.
//
// The README is hand-written apart from its token claim, so nothing would
// notice these figures going stale. They are compared with the committed file
// rather than a fresh measurement, so a layer that leaves stats.json stale on
// purpose leaves the README alone too, and the refresh at the top of a stack
// fails here until the README is updated with it.
func TestReadme_Counts_MatchTheCommittedSiteStats(t *testing.T) {
	root := repositoryRoot()
	data, err := os.ReadFile(filepath.Join(root, "site", "src", "data", "stats.json")) //#nosec G304 -- fixed in-repo path
	if err != nil {
		t.Fatalf("read committed stats.json: %v", err)
	}
	var stats siteStats
	if unmarshalErr := json.Unmarshal(data, &stats); unmarshalErr != nil {
		t.Fatalf("decode committed stats.json: %v", unmarshalErr)
	}
	readme, err := os.ReadFile(filepath.Join(root, "README.md")) //#nosec G304 -- fixed in-repo path
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}

	for _, tc := range []struct {
		name  string
		want  string
		where string
	}{
		{
			name:  "actions",
			want:  "Up to " + withThousands(stats.CatalogActions.GitLabCom) + " actions",
			where: "its opening line",
		},
		{
			name:  "resources and prompts",
			want:  withThousands(stats.Resources) + " resources and " + withThousands(stats.Prompts) + " prompts",
			where: "the surfaces bullet of Why this server",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(string(readme), tc.want) {
				t.Errorf("README.md does not say %q; update %s to the committed site stats", tc.want, tc.where)
			}
		})
	}
}

// withThousands renders a non-negative count with comma thousands separators,
// the way the README writes it.
func withThousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// TestWithThousands_GroupsByThree verifies the separator lands every three
// digits from the right and nowhere in a figure of three digits or fewer.
func TestWithThousands_GroupsByThree(t *testing.T) {
	tests := []struct {
		in   int
		want string
	}{
		{in: 0, want: "0"},
		{in: 999, want: "999"},
		{in: 1000, want: "1,000"},
		{in: 1098, want: "1,098"},
		{in: 1234567, want: "1,234,567"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := withThousands(tt.in); got != tt.want {
				t.Errorf("withThousands(%d) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
