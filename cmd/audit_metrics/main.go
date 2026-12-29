// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/auditshared"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/mcpsurface"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/cmdutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/sourcewalk"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	dynamictools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dynamic"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Report formatting constants: the per-tool line of a listing and the column
// the metric values line up in.
const (
	toolListFormat   = "  - %s\n"
	metricLabelWidth = 48
)

// defaultTopDomains is how many domains the breakdown lists when -top-domains
// says nothing. It is a constant rather than a variable the mode writes: the
// count used to be a package-level var that run assigned from its options and
// the two printers read, which made the report a test rendered depend on
// whichever test had called run last. Under -shuffle=on that is a failure with
// nothing wrong in it, and under the default order it is a silence: a run test
// setting 3 or 1 happened to run after the printer tests rather than before.
const defaultTopDomains = 20

// auditOptions is what the command line selects: which mode to run and where
// to write. Parsing it is separate from acting on it so the modes are testable.
type auditOptions struct {
	topDomains    int
	jsonOut       bool
	siteStatsPath string
	checkOnly     bool
}

// exitProcess is os.Exit behind a variable, so a test can drive main and read
// the status it hands the process rather than end the test binary.
var exitProcess = os.Exit

// main hands the command line to runMain and exits with the code it returns.
func main() {
	exitProcess(runMain(os.Args[1:], os.Stdout, os.Stderr))
}

// runMain parses the command line and hands the options to run, returning the
// process exit code: 0 for -h, 2 for arguments it cannot parse, which are the
// codes the flag package's own ExitOnError handling gave before the parse
// moved here, and otherwise what run decides.
func runMain(args []string, stdout, stderr io.Writer) int {
	opts, err := parseOptions(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	return run(opts, stdout, stderr)
}

// parseOptions reads the command line into auditOptions, writing the flag
// package's usage and complaints to stderr.
func parseOptions(args []string, stderr io.Writer) (auditOptions, error) {
	flags := flag.NewFlagSet("audit_metrics", flag.ContinueOnError)
	flags.SetOutput(stderr)
	opts := auditOptions{}
	flags.IntVar(&opts.topDomains, "top-domains", defaultTopDomains, "number of domains to list by tool count")
	flags.BoolVar(&opts.jsonOut, "json", false, "emit JSON summary instead of markdown report")
	flags.StringVar(&opts.siteStatsPath, "site-stats", "", "write the single-sourced site stats JSON to the given path (use with -check to verify instead of write)")
	flags.BoolVar(&opts.checkOnly, "check", false, "with -site-stats, verify the committed file is up to date instead of writing it")
	err := flags.Parse(args)
	return opts, err
}

// run builds the audit clients, dispatches to the selected mode, and returns
// the process exit code. Every write goes to the given writers so a test can
// read what a mode produced, and every failure a caller can act on — a bad
// flag, an unreadable VERSION file, a stale generated artifact, a write that
// does not land — travels here rather than being reported where it happens:
// run is the only place that prints a failure and decides the exit code.
// Counting the surfaces this process just built in memory produces no such
// failure, so those helpers return their measurement and nothing else.
func run(opts auditOptions, stdout, stderr io.Writer) int {
	if opts.topDomains < 0 {
		fmt.Fprintln(stderr, "-top-domains must be >= 0")
		return 1
	}

	cmdutil.Progressf("audit_metrics: building catalog and counting tools/resources/prompts across surfaces...")
	client, cleanup := auditshared.NewStubGitLabClient(auditshared.StubToken)
	defer cleanup()

	gitLabComClient := mcpsurface.NewGitLabComClient()

	if opts.siteStatsPath != "" {
		stats, statsErr := generateSiteStats(client, gitLabComClient)
		if statsErr != nil {
			fmt.Fprintf(stderr, "%v\n", statsErr)
			return 1
		}
		if writeErr := writeOrCheckSiteStats(opts.siteStatsPath, stats, opts.checkOnly); writeErr != nil {
			fmt.Fprintf(stderr, "%v\n", writeErr)
			return 1
		}
		return 0
	}

	metrics := collectMetrics(client, gitLabComClient)
	if opts.jsonOut {
		if encErr := writeJSONSummary(stdout, metrics); encErr != nil {
			fmt.Fprintf(stderr, "encode json: %v\n", encErr)
			return 1
		}
		return 0
	}
	printReport(metrics, client, opts.topDomains)
	return 0
}

// auditMetrics holds every number the text report and the JSON summary
// print, gathered once by [collectMetrics] so both renderers read the same
// measurement.
//
// The tool lists are the advertised MCP tool definitions per surface and
// deployment (self-managed vs GitLab.com, base vs enterprise). The dynamic
// action counts are catalog route totals, the registry metrics describe the
// dynamic search index, and gitLabComEnterpriseDomains is the per-domain
// action count of the widest catalog. The remaining fields are the resource,
// prompt and codebase counts.
type auditMetrics struct {
	individualTools            []*mcp.Tool
	gitLabComIndividualTools   []*mcp.Tool
	metaBase                   []*mcp.Tool
	metaEnterprise             []*mcp.Tool
	metaGitLabComEnterprise    []*mcp.Tool
	dynamicBase                []*mcp.Tool
	dynamicEnterprise          []*mcp.Tool
	dynamicGitLabComEnterprise []*mcp.Tool

	dynamicBaseActions                int
	dynamicEnterpriseActions          int
	dynamicGitLabComEnterpriseActions int

	dynamicBaseMetrics                dynamictools.RegistryMetrics
	dynamicEnterpriseMetrics          dynamictools.RegistryMetrics
	dynamicGitLabComEnterpriseMetrics dynamictools.RegistryMetrics

	enterpriseActionAudit      enterpriseActionSpecAudit
	gitLabComEnterpriseDomains map[string]int

	staticResources   int
	templateResources int
	promptCount       int
	toolPackages      int
	srcFiles          int
	testFiles         int
	elicitationCount  int
}

// collectMetrics gathers every count the report prints from the registered
// MCP surfaces, the canonical catalog and the repository tree. client is a
// self-managed instance client; gitLabComClient targets GitLab.com so the
// GitLab.com-only tools are counted where relevant.
//
// Nothing here can fail: the catalog is compiled into this binary, the
// surfaces are registered on servers this function creates, and the listings
// travel over in-memory transports. A failure in any of that is a bug in this
// program, not a condition the caller could report and continue from, so it
// panics through [cmdutil.Must] at the leaf instead of unwinding as an error
// through frames that would then be uncoverable.
func collectMetrics(client, gitLabComClient *gitlabclient.Client) auditMetrics {
	dynamicBaseCatalog := dynamicActionCatalog(client, false)
	dynamicEnterpriseCatalog := dynamicActionCatalog(client, true)
	dynamicGitLabComEnterpriseCatalog := dynamicActionCatalog(gitLabComClient, true)

	metrics := auditMetrics{
		dynamicBaseActions:                countActionRoutes(dynamicBaseCatalog.ActionMaps()),
		dynamicEnterpriseActions:          countActionRoutes(dynamicEnterpriseCatalog.ActionMaps()),
		dynamicGitLabComEnterpriseActions: countActionRoutes(dynamicGitLabComEnterpriseCatalog.ActionMaps()),
		dynamicBaseMetrics:                dynamicSearchMetrics(dynamicBaseCatalog),
		dynamicEnterpriseMetrics:          dynamicSearchMetrics(dynamicEnterpriseCatalog),
		dynamicGitLabComEnterpriseMetrics: dynamicSearchMetrics(dynamicGitLabComEnterpriseCatalog),
		enterpriseActionAudit:             auditEnterpriseActionSpecs(dynamicBaseCatalog, dynamicEnterpriseCatalog, dynamicGitLabComEnterpriseCatalog),
		gitLabComEnterpriseDomains:        countCatalogDomains(dynamicGitLabComEnterpriseCatalog),
		toolPackages:                      countToolPackages(),
	}
	metrics.individualTools = listServerTools(client, false, false)
	metrics.gitLabComIndividualTools = listServerTools(gitLabComClient, false, false)
	metrics.metaBase = listServerTools(client, true, false)
	metrics.metaEnterprise = listServerTools(client, true, true)
	metrics.metaGitLabComEnterprise = listServerTools(gitLabComClient, true, true)
	metrics.dynamicBase = listDynamicTools(dynamicBaseCatalog)
	metrics.dynamicEnterprise = listDynamicTools(dynamicEnterpriseCatalog)
	metrics.dynamicGitLabComEnterprise = listDynamicTools(dynamicGitLabComEnterpriseCatalog)
	metrics.promptCount = countPrompts(client)
	metrics.staticResources, metrics.templateResources = countResources(client)
	metrics.srcFiles, metrics.testFiles = countSourceFiles()
	for _, tool := range metrics.individualTools {
		if strings.HasPrefix(tool.Name, "gitlab_interactive_") {
			metrics.elicitationCount++
		}
	}
	return metrics
}

// writeJSONSummary encodes the headline counts as an indented JSON object,
// the -json form of the report.
func writeJSONSummary(w io.Writer, metrics auditMetrics) error {
	summary := struct {
		IndividualTools   int `json:"individual_tools"`
		MetaBase          int `json:"meta_base"`
		MetaEnterprise    int `json:"meta_enterprise"`
		DynamicBase       int `json:"dynamic_base"`
		DynamicEnterprise int `json:"dynamic_enterprise"`
		Resources         int `json:"resources"`
		Prompts           int `json:"prompts"`
		ToolPackages      int `json:"tool_packages"`
		SourceFiles       int `json:"source_files"`
		TestFiles         int `json:"test_files"`
	}{
		len(metrics.individualTools), len(metrics.metaBase), len(metrics.metaEnterprise),
		len(metrics.dynamicBase), len(metrics.dynamicEnterprise),
		metrics.staticResources + metrics.templateResources, metrics.promptCount, metrics.toolPackages, metrics.srcFiles, metrics.testFiles,
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(summary)
}

// printReport writes the Markdown metrics report to stdout. client is needed
// only by the schema-mode section, which re-registers the meta surface under
// each META_PARAM_SCHEMA mode to size its input schemas. topDomains is how many
// rows the domain breakdown lists, carried down from the flag rather than read
// off a package variable, so what a report says is decided by its caller alone.
func printReport(metrics auditMetrics, client *gitlabclient.Client, topDomains int) {
	resourceCount := metrics.staticResources + metrics.templateResources

	fmt.Println("=" + strings.Repeat("=", 59))
	fmt.Println("  gitlab-mcp-server. MCP Server Metrics Audit")
	fmt.Println("=" + strings.Repeat("=", 59))
	fmt.Println()

	fmt.Println("## Core Metrics")
	fmt.Println()
	printRow("Individual MCP tools (self-managed enterprise)", len(metrics.individualTools))
	printRow("Individual MCP tools (GitLab.com enterprise)", len(metrics.gitLabComIndividualTools))
	printRow("Meta-tools (base)", len(metrics.metaBase))
	printRow("Meta-tools (self-managed enterprise)", len(metrics.metaEnterprise))
	printRow("Meta-tools (GitLab.com enterprise)", len(metrics.metaGitLabComEnterprise))
	printRow("Dynamic tools (base)", len(metrics.dynamicBase))
	printRow("Dynamic tools (self-managed enterprise)", len(metrics.dynamicEnterprise))
	printRow("Dynamic tools (GitLab.com enterprise)", len(metrics.dynamicGitLabComEnterprise))
	printRow("Dynamic catalog actions (base)", metrics.dynamicBaseActions)
	printRow("Dynamic catalog actions (self-managed enterprise)", metrics.dynamicEnterpriseActions)
	printRow("Dynamic catalog actions (GitLab.com enterprise)", metrics.dynamicGitLabComEnterpriseActions)
	printDynamicSearchMetrics(metrics.dynamicBaseMetrics, metrics.dynamicEnterpriseMetrics, metrics.dynamicGitLabComEnterpriseMetrics)
	printRow("Spec-backed enterprise catalog actions", len(metrics.enterpriseActionAudit.SpecBacked))
	printRow("Enterprise catalog actions missing ActionSpec", len(metrics.enterpriseActionAudit.MissingSpec))
	printRow("Enterprise-only meta-tools", diffByName(metrics.metaEnterprise, metrics.metaBase))
	printRow("GitLab.com-only meta-tools", diffByName(metrics.metaGitLabComEnterprise, metrics.metaEnterprise))
	printRow("GitLab.com-only individual tools", diffByName(metrics.gitLabComIndividualTools, metrics.individualTools))
	printRow("Self-managed-only individual tools", diffByName(metrics.individualTools, metrics.gitLabComIndividualTools))
	printRow("MCP Resources (total)", resourceCount)
	printRow("  Static resources", metrics.staticResources)
	printRow("  Resource templates", metrics.templateResources)
	printRow("  Workspace roots", 1)
	printRow("MCP Prompts", metrics.promptCount)
	fmt.Println()

	fmt.Println("## Tool Categories")
	fmt.Println()
	printRow("Elicitation tools", metrics.elicitationCount)
	printRow("Standard tools", len(metrics.individualTools)-metrics.elicitationCount)
	fmt.Println()

	fmt.Println("## Meta-Tool Schema Modes")
	fmt.Println()
	printMetaSchemaModes(client)
	fmt.Println()

	fmt.Println("## Codebase Metrics")
	fmt.Println()
	printRow("internal/tools Go packages", metrics.toolPackages)
	printRow("Source files (.go)", metrics.srcFiles)
	printRow("Test files (_test.go)", metrics.testFiles)
	fmt.Println()

	fmt.Printf("## Catalog Domain Breakdown (GitLab.com enterprise, top %d)\n", topDomains)
	fmt.Println()
	printDomainTable(metrics.gitLabComEnterpriseDomains, topDomains)
	fmt.Println()

	printEnterpriseActionSpecAudit(metrics.enterpriseActionAudit)
	fmt.Println()

	fmt.Println("## Meta-tools List")
	fmt.Println()
	fmt.Println("### Base (" + strconv.Itoa(len(metrics.metaBase)) + ")")
	for _, tool := range metrics.metaBase {
		fmt.Printf(toolListFormat, tool.Name)
	}
	fmt.Println()
	fmt.Println("### Enterprise-only (" + strconv.Itoa(diffByName(metrics.metaEnterprise, metrics.metaBase)) + ")")
	baseNames := map[string]bool{}
	for _, tool := range metrics.metaBase {
		baseNames[tool.Name] = true
	}
	for _, tool := range metrics.metaEnterprise {
		if !baseNames[tool.Name] {
			fmt.Printf(toolListFormat, tool.Name)
		}
	}
	fmt.Println()
	fmt.Println("### GitLab.com-only enterprise (" + strconv.Itoa(diffByName(metrics.metaGitLabComEnterprise, metrics.metaEnterprise)) + ")")
	enterpriseNames := map[string]bool{}
	for _, tool := range metrics.metaEnterprise {
		enterpriseNames[tool.Name] = true
	}
	for _, tool := range metrics.metaGitLabComEnterprise {
		if !enterpriseNames[tool.Name] {
			fmt.Printf(toolListFormat, tool.Name)
		}
	}
}

// countToolPackages counts Go package directories under internal/tools,
// matching the catalog-first architecture where ordinary tool packages no
// longer carry package-local register.go files.
func countToolPackages() int {
	return countToolPackageDirsAt(filepath.Join(repositoryRoot(), "internal", "tools"))
}

// repositoryRoot returns the directory every published count and the VERSION
// read are taken under: the nearest one at or above the working directory that
// holds a go.mod. That is the repository root for every `go run
// ./cmd/audit_metrics/` the Makefile makes, for this package's own tests, which
// run in its directory, and for the staged copy `make coverage-mutants`
// measures it through.
//
// It used to be the directory two levels above the path runtime.Caller reports
// for this file, which is a directory only while the build keeps source paths:
// under -trimpath, which `make coverage-mutants` compiles with (issue 1029), the
// path is the module-relative "github.com/jmrplens/gitlab-mcp-server/v3/cmd/..."
// and every count was read under a directory that does not exist. Where no
// go.mod is found, the reads stay relative to the working directory.
func repositoryRoot() string {
	root, err := cmdutil.RepositoryRoot(".")
	if err != nil {
		return "."
	}
	return root
}

// countToolPackageDirsAt counts the directories at or below toolsDir that hold
// a Go file, leaving out a checkout nested below it. A directory the walk
// cannot read is named on stderr and counted as none; the walk function
// handles every error it is handed that way and never returns one, so the
// error filepath.WalkDir returns is always nil and is not consulted.
func countToolPackageDirsAt(toolsDir string) int {
	count := 0
	_ = filepath.WalkDir(toolsDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			fmt.Fprintf(os.Stderr, "WalkDir %s: %v\n", path, walkErr)
			return nil
		}
		if !entry.IsDir() {
			return nil
		}
		// A checkout nested below this root would be counted as packages of
		// ours, and this count is published. Nothing puts one under
		// internal/tools today, which is why the walk had no rule at all; a
		// count that is only right because of where somebody else chose to put
		// something is the kind that changes without anyone editing it.
		if path != toolsDir && sourcewalk.SkipDirBelowRoot(path) {
			return filepath.SkipDir
		}
		if directoryHasGoFile(path) {
			count++
		}
		return nil
	})
	return count
}

func directoryHasGoFile(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".go") {
			return true
		}
	}
	return false
}

// countCatalogDomains counts a catalog's actions per domain.
//
// The canonical ID is not consulted as a second source: a catalog normalizes
// every action it holds, so the ID is always the domain, a dot and the action
// name, and an action whose domain is empty carries an ID that begins with the
// dot. Cutting that ID could only ever hand the guard below the same empty
// string it already has, so the branch that did it decided nothing and is
// gone.
func countCatalogDomains(catalog *actioncatalog.Catalog) map[string]int {
	domains := map[string]int{}
	if catalog == nil {
		return domains
	}
	for _, action := range catalog.Actions() {
		domain := action.Domain
		if domain == "" {
			domain = "unknown"
		}
		domains[domain]++
	}
	return domains
}

// enterpriseActionSpecAudit classifies the catalog actions that only appear
// in self-managed or GitLab.com Enterprise builds but not in the base
// catalog.
//
// SpecBacked lists action IDs that are covered by an ActionSpec in the
// owner package. MissingSpec lists action IDs that lack an ActionSpec and
// therefore violate the catalog-first contract. Both slices are sorted and
// deduplicated before being returned.
type enterpriseActionSpecAudit struct {
	SpecBacked  []string
	MissingSpec []string
}

func auditEnterpriseActionSpecs(base, selfManagedEnterprise, gitLabComEnterprise *actioncatalog.Catalog) enterpriseActionSpecAudit {
	baseIDs := catalogActionIDSet(base)
	seen := map[actioncatalog.ActionID]bool{}
	audit := enterpriseActionSpecAudit{}
	for _, catalog := range []*actioncatalog.Catalog{selfManagedEnterprise, gitLabComEnterprise} {
		for _, action := range catalog.Actions() {
			if baseIDs[action.ID] || seen[action.ID] {
				continue
			}
			seen[action.ID] = true
			if action.SpecBacked {
				audit.SpecBacked = append(audit.SpecBacked, string(action.ID))
				continue
			}
			audit.MissingSpec = append(audit.MissingSpec, string(action.ID))
		}
	}
	sort.Strings(audit.SpecBacked)
	sort.Strings(audit.MissingSpec)
	return audit
}

func catalogActionIDSet(catalog *actioncatalog.Catalog) map[actioncatalog.ActionID]bool {
	ids := map[actioncatalog.ActionID]bool{}
	for _, action := range catalog.Actions() {
		ids[action.ID] = true
	}
	return ids
}

func printEnterpriseActionSpecAudit(audit enterpriseActionSpecAudit) {
	fmt.Println("## Enterprise ActionSpec Audit")
	fmt.Println()
	fmt.Println("### Spec-backed enterprise actions (" + strconv.Itoa(len(audit.SpecBacked)) + ")")
	printActionIDList(audit.SpecBacked)
	fmt.Println()
	fmt.Println("### Enterprise actions missing ActionSpec (" + strconv.Itoa(len(audit.MissingSpec)) + ")")
	printActionIDList(audit.MissingSpec)
}

func printActionIDList(actionIDs []string) {
	if len(actionIDs) == 0 {
		fmt.Println("  - none")
		return
	}
	for _, actionID := range actionIDs {
		fmt.Printf(toolListFormat, actionID)
	}
}

// dynamicSearchMetrics builds the dynamic registry and returns static search
// index and alias metrics without changing the advertised MCP tool count.
func dynamicSearchMetrics(catalog *actioncatalog.Catalog) dynamictools.RegistryMetrics {
	return dynamictools.NewRegistryFromCatalog(catalog).Metrics()
}

func printDynamicSearchMetrics(base, enterprise, gitLabCom dynamictools.RegistryMetrics) {
	printRow("Dynamic search index tokens (base)", base.IndexTokenCount)
	printRow("Dynamic search index tokens (self-managed enterprise)", enterprise.IndexTokenCount)
	printRow("Dynamic search index tokens (GitLab.com enterprise)", gitLabCom.IndexTokenCount)
	printRow("Dynamic search index postings (base)", base.IndexPostingCount)
	printRow("Dynamic search index postings (self-managed enterprise)", enterprise.IndexPostingCount)
	printRow("Dynamic search index postings (GitLab.com enterprise)", gitLabCom.IndexPostingCount)
	printRow("Dynamic aliases (base)", base.AliasCount)
	printRow("Dynamic aliases (self-managed enterprise)", enterprise.AliasCount)
	printRow("Dynamic aliases (GitLab.com enterprise)", gitLabCom.AliasCount)
	printRow("Dynamic aliases searchable (base)", base.SearchableAliasCount)
	printRow("Dynamic aliases searchable (self-managed enterprise)", enterprise.SearchableAliasCount)
	printRow("Dynamic aliases searchable (GitLab.com enterprise)", gitLabCom.SearchableAliasCount)
	printRow("Dynamic aliases unsearchable (base)", base.UnsearchableAliasCount)
	printRow("Dynamic aliases unsearchable (self-managed enterprise)", enterprise.UnsearchableAliasCount)
	printRow("Dynamic aliases unsearchable (GitLab.com enterprise)", gitLabCom.UnsearchableAliasCount)
	printRow("Dynamic aliases ambiguous (base)", base.AmbiguousAliasCount)
	printRow("Dynamic aliases ambiguous (self-managed enterprise)", enterprise.AmbiguousAliasCount)
	printRow("Dynamic aliases ambiguous (GitLab.com enterprise)", gitLabCom.AmbiguousAliasCount)
}

// dynamicActionCatalog builds the canonical catalog for the requested tier
// and adds the standalone dynamic routes to it. Both steps read the
// ActionSpecs compiled into this binary, so a failure is a malformed spec
// this build already carries — the same panic every other command that
// projects the catalog would take — and both errors already name the group
// or the step that produced them.
func dynamicActionCatalog(client *gitlabclient.Client, enterprise bool) *actioncatalog.Catalog {
	return dynamicActionCatalogForTier(client, edition.TierForEnterprise(enterprise))
}

// dynamicActionCatalogForTier is [dynamicActionCatalog] at an explicit tier,
// for the figures that need Premium, which the base/enterprise split of the
// text report has no way to name.
func dynamicActionCatalogForTier(client *gitlabclient.Client, tier edition.Tier) *actioncatalog.Catalog {
	catalog := cmdutil.Must(tools.BuildActionCatalog(client, tools.ActionCatalogOptions{Tier: tier, Build: edition.DescribedBuild(tier), IncludeMCP: true}))
	return cmdutil.Must(dynamictools.AddStandaloneCatalog(catalog, client, dynamictools.StandaloneOptions{}))
}

// listDynamicTools returns the advertised tool definitions of the low-token
// dynamic surface backed by catalog action routes.
func listDynamicTools(catalog *actioncatalog.Catalog) []*mcp.Tool {
	return mcpsurface.DynamicToolsFromCatalog(catalog)
}

// countActionRoutes counts catalog action routes in a dynamic/meta route map.
func countActionRoutes(routes map[string]toolutil.ActionMap) int {
	count := 0
	for _, actions := range routes {
		count += len(actions)
	}
	return count
}

// listServerTools returns the tool list one surface advertises, from
// [mcpsurface], which is the one reader of the served surface: it registers
// what cmd/server registers, applies the served-schema chain, and memoizes the
// listing per (client, surface, tier, meta schema mode). When meta is true the
// meta surface is listed; enterprise selects the tier.
//
// The individual surface is listed at Ultimate whatever enterprise says, which
// is what this audit has always measured: the per-tier individual counts are
// site_stats.go's, taken through the same function with an explicit tier.
func listServerTools(client *gitlabclient.Client, meta, enterprise bool) []*mcp.Tool {
	if meta {
		return mcpsurface.MetaTools(client, edition.TierForEnterprise(enterprise))
	}
	return mcpsurface.IndividualTools(client, edition.Ultimate)
}

// countResources returns the static and template MCP resource counts. This
// includes the resources from Register(), the surface-aware tool manifest and
// its detail template, and RegisterWorkflowGuides(). Workspace roots (+1) are
// counted separately because they need a roots.Manager.
func countResources(client *gitlabclient.Client) (static, templates int) {
	res, tpl := mcpsurface.Resources(client)
	return len(res), len(tpl)
}

// countPrompts returns the number of registered MCP prompts.
func countPrompts(client *gitlabclient.Client) int {
	return len(mcpsurface.Prompts(client))
}

// countSourceFiles walks the internal/ directory and counts .go source files
// and _test.go test files separately.
func countSourceFiles() (src, test int) {
	return countSourceFilesAt(filepath.Join(repositoryRoot(), "internal"))
}

// countSourceFilesAt walks dir and counts .go source files and _test.go test
// files separately, reporting a walk failure on stderr.
func countSourceFilesAt(dir string) (src, test int) {
	err := filepath.Walk(dir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			// See countToolPackageDirsAt: a nested checkout below this root
			// would have every one of its files counted into a published
			// figure.
			if path != dir && sourcewalk.SkipDirBelowRoot(path) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		if strings.HasSuffix(path, "_test.go") {
			test++
		} else {
			src++
		}
		return nil
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Walk: %v\n", err)
	}
	return src, test
}

// printRow prints a metric row with aligned formatting.
func printRow(label string, value int) {
	fmt.Printf("  %-*s %d\n", metricLabelWidth, label, value)
}

func diffByName(a, b []*mcp.Tool) int {
	seen := make(map[string]struct{}, len(b))
	for _, tool := range b {
		seen[tool.Name] = struct{}{}
	}
	count := 0
	for _, tool := range a {
		if _, ok := seen[tool.Name]; !ok {
			count++
		}
	}
	return count
}

// printMetaSchemaModes reports the active META_PARAM_SCHEMA mode and the
// total meta-tool InputSchema byte size each mode would produce. Useful
// for ops to size the impact of META_PARAM_SCHEMA before flipping it.
func printMetaSchemaModes(client *gitlabclient.Client) {
	// Read META_PARAM_SCHEMA directly: config.Load() requires GITLAB_URL +
	// GITLAB_TOKEN and would silently fall back to "opaque" if they are
	// missing, misreporting the active mode in environments where this
	// tool is invoked without full GitLab credentials (e.g., audits).
	active := strings.ToLower(config.TrimmedGetenv("META_PARAM_SCHEMA"))
	switch active {
	case config.MetaParamSchemaCompact, config.MetaParamSchemaFull, config.MetaParamSchemaOpaque:
		// recognized — keep as-is
	default:
		active = config.MetaParamSchemaOpaque
	}
	fmt.Printf("  Active mode (env): %s\n\n", active)
	fmt.Printf("  %-12s %12s\n", "mode", "total bytes")
	fmt.Printf("  %-12s %12s\n", strings.Repeat("-", 12), strings.Repeat("-", 12))
	// The sizing table leaves the process on the default mode.
	defer tools.SetMetaParamSchema("opaque")
	for _, mode := range []string{"opaque", "compact", "full"} {
		tools.SetMetaParamSchema(mode)
		fmt.Printf("  %-12s %12d\n", mode, totalInputSchemaBytes(listServerTools(client, true, true)))
	}
}

// totalInputSchemaBytes sums the serialized InputSchema size of the listed
// tools. A tool without a schema, or whose schema does not serialize, adds
// nothing rather than aborting the sizing table.
func totalInputSchemaBytes(listed []*mcp.Tool) int {
	total := 0
	for _, t := range listed {
		if t.InputSchema == nil {
			continue
		}
		raw, err := json.Marshal(t.InputSchema)
		if err != nil {
			continue
		}
		total += len(raw)
	}
	return total
}

// printDomainTable prints the topDomains highest tool domains sorted by count.
func printDomainTable(domains map[string]int, topDomains int) {
	type kv struct {
		key string
		val int
	}
	var sorted []kv
	for k, v := range domains {
		sorted = append(sorted, kv{k, v})
	}
	// Written as comparisons rather than as a guarded `>` and a `<`: under the
	// `!=` guard that pair decided the same order as `>=` and `<=`, and the keys
	// of a map are never equal, so two mutants of it survived that no input
	// could kill.
	slices.SortFunc(sorted, func(a, b kv) int {
		return cmp.Or(cmp.Compare(b.val, a.val), strings.Compare(a.key, b.key))
	})
	limit := min(topDomains, len(sorted))
	fmt.Printf("  %-25s %s\n", "Domain", "Tools")
	fmt.Printf("  %-25s %s\n", strings.Repeat("-", 25), strings.Repeat("-", 5))
	for _, kv := range sorted[:limit] {
		fmt.Printf("  %-25s %d\n", kv.key, kv.val)
	}
	if len(sorted) > limit {
		fmt.Printf("  ... and %d more domains\n", len(sorted)-limit)
	}
}
