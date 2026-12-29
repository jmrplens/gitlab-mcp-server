// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"cmp"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/actionids"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/auditshared"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/docwalk"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/mcpsurface"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
)

// docRoots are the trees whose Markdown mentions are audited.
//
// The npm launcher's README is in the list because it is published to a
// registry rather than only rendered from this repository: a wrong tool name
// there reaches users through `npm install` and is not fixable without
// republishing a version.
var docRoots = []string{"docs", "site/src/content/docs", "README.md", "llms-install.md", "CLAUDE.md", "npm/gitlab-mcp-server/README.md"}

// toolToken matches a tool-name-shaped token in prose or code.
var toolToken = regexp.MustCompile(`\bgitlab_[a-z0-9_]+\b`)

// allowed lists tokens that look like tool names but legitimately are not, or
// that name tools this audit cannot register. Each entry carries the reason so
// a future reader can tell an exemption from an oversight.
var allowed = map[string]string{
	"gitlab_com":                     "stats.tools.gitlab_com. A generated data property, not a tool",
	"gitlab_com_premium":             "stats.meta.gitlab_com_premium. A generated data property, not a tool",
	"gitlab_orbit":                   "prose prefix for the gitlab_orbit_* family",
	"gitlab_url":                     "a server pool log field (gitlab_url) in the HTTP server page's log samples, and the mcpb user_config key of the same name; not a tool",
	"gitlab_build":                   "a log field naming the build of the instance (ce, ee or unknown), in the HTTP server page's log samples; not a tool",
	"gitlab_build_from":              "the log field with the build a re-read corrected, in the HTTP server page; not a tool",
	"gitlab_build_to":                "the log field with the build a re-read found, in the HTTP server page; not a tool",
	"gitlab_refused":                 "a model evaluation record value: the answer a step carries when GitLab refused a correctly dispatched call",
	"gitlab_mcp":                     "fragment of GITLAB_MCP_* env names and of the project slug",
	"gitlab_xxx":                     "placeholder in prose",
	"gitlab_ci_ymls":                 "a GitLab template type and API path segment (templates/gitlab_ci_ymls)",
	"gitlab_duo":                     "a docs.gitlab.com URL path segment (user/gitlab_duo/...)",
	"gitlab_version":                 "a key of the fine_grained block gitlab://tools/{id} serves (json:\"gitlab_version\"), quoted in the resources and prompts page",
	"gitlab_team_member":             "a condition of GitLab's assignable_when, served in the when list of an offered_only entry of the fine_grained block and quoted in the resources and prompts page; not a tool",
	"gitlab_mcp_server":              "the Python import package of the PyPI distribution (python -m gitlab_mcp_server), not a tool",
	"gitlab_interactive":             "the guided flows' catalog group name, which --exclude-tools accepts on every surface; no surface registers a tool of that name, since meta and individual register the four gitlab_interactive_* flows one by one",
	"gitlab_subscription_attributes": "the parameter of admin.namespace_update that nests a namespace's subscription, spelled as GitLab's route takes it and printed in the generated tool reference; not a tool",
	"gitlab_rails":                   "the prefix of a Linux package setting in /etc/gitlab/gitlab.rb (gitlab_rails['orbit_enabled']), which the Orbit page names as what configures an instance's Orbit service; not a tool",
}

// allowedPrefixes exempts whole families that exist only on a live GitLab.com
// Ultimate instance with the Knowledge Graph enabled, which no offline audit
// can register.
var allowedPrefixes = []string{"gitlab_orbit_"}

// wildcardSuffix marks a token written as a family prefix in prose, e.g.
// `gitlab_mr_approval_*` — the trailing underscore is the truncation, not a name.
const wildcardSuffix = "_"

// historicalDocs are files that deliberately quote names from an earlier design.
// An ADR records what was decided at the time; rewriting its examples to today's
// names would falsify the record.
var historicalDocs = []string{
	"docs/development/adr/",
}

// osExit is os.Exit behind a variable, so a test can run main and read the
// code it would exit with.
var osExit = os.Exit

// buildIDs builds the catalog's action IDs. It is a variable because the
// failure run answers it with cannot be produced from a catalog this binary
// compiles in, and a branch nothing reaches is a branch nothing holds.
var buildIDs = actionids.Build

// docFiles lists the documentation of a set of roots. It is a variable
// because the walk's own error, a directory that cannot be listed, cannot be
// produced for a process that ignores directory permissions, which is what
// the checks run as.
var docFiles = docwalk.Files

func main() {
	check := flag.Bool("check", false, "exit non-zero when the docs name a tool the server does not register or an action ID the catalog does not publish, or when a declaration excuses neither")
	flag.Parse()

	osExit(run(*check, docRoots, registeredToolNames, os.Stdout, os.Stderr))
}

// run audits roots against the names collectNames returns and the action IDs
// the catalog builds, reports on stdout, and returns the process exit code: 1
// when the scan cannot be made, 1 under check when the documentation names
// anything a model cannot call, 0 otherwise.
//
// collectNames reads registration compiled into this binary and so cannot
// fail; the catalog and the documentation tree are the two things here that
// can, and they are the only things that can send run home with a 1 it did not
// intend.
func run(check bool, roots []string, collectNames func() map[string]struct{}, stdout, stderr io.Writer) int {
	ids, err := buildIDs()
	if err != nil {
		fmt.Fprintf(stderr, "build the action catalog: %v\n", err)
		return 1
	}
	registered := collectNames()

	scan := newDocScan(registered, ids)
	if scanErr := scan.scanDocs(roots); scanErr != nil {
		fmt.Fprintf(stderr, "scan docs: %v\n", scanErr)
		return 1
	}

	fmt.Fprintf(stdout, "audit_doc_tool_names: %d registered tool names, %d catalog action IDs, %d documentation files scanned\n",
		len(registered), ids.Count(), scan.files)

	// The declaration table can only be held to the documentation by a run
	// that read all of it: over one page every entry excuses nothing, and
	// reporting them all stale would be an answer about the roots rather than
	// about the declarations.
	var stale []string
	if slices.Equal(roots, docRoots) {
		stale = staleAllowedIDs(scan.usedIDExemptions)
	} else {
		fmt.Fprintln(stdout, "  the declaration table was not judged: only a run over every documentation root can tell a stale entry from a narrowed run")
	}
	writeToolFindings(stdout, scan.tools)
	writeIDFindings(stdout, scan.actions, ids)
	writeStaleIDs(stdout, stale)
	if len(scan.tools) == 0 && len(scan.actions) == 0 && len(stale) == 0 {
		fmt.Fprintln(stdout, "no documentation names an unregistered tool or an action the catalog does not have")
		return 0
	}

	if check {
		fmt.Fprintf(stderr,
			"\nERROR: the documentation names %d tool(s) the server does not register and %d action ID(s) the catalog does not publish; %d declaration(s) excuse nothing\n",
			len(scan.tools), len(scan.actions), len(stale))
		return 1
	}
	return 0
}

// writeToolFindings prints the unregistered tool names under the files that
// mention each.
func writeToolFindings(out io.Writer, findings map[string][]string) {
	if len(findings) == 0 {
		return
	}
	names := make([]string, 0, len(findings))
	for name := range findings {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(findings[b]), len(findings[a])), strings.Compare(a, b))
	})

	fmt.Fprintf(out, "\n%d unregistered tool name(s) referenced:\n", len(names))
	for _, name := range names {
		files := findings[name]
		sort.Strings(files)
		fmt.Fprintf(out, "  %-38s %d file(s)\n", name, len(files))
		for _, file := range files {
			fmt.Fprintf(out, "      %s\n", file)
		}
	}
}

// writeIDFindings prints the action IDs the documentation teaches that the
// catalog does not publish, each with the nearest ID it does, since the usual
// cause is a domain the page invented for a real action.
func writeIDFindings(out io.Writer, findings map[string]idFinding, ids *actionids.IDs) {
	if len(findings) == 0 {
		return
	}
	fmt.Fprintf(out, "\n%d action ID(s) the catalog does not publish:\n", len(findings))
	for _, token := range sortedTokens(findings) {
		finding := findings[token]
		sort.Strings(finding.Files)
		suffix := ""
		if closest := ids.Closest(token); finding.Canonical == "" && closest != "" {
			suffix = "; closest: " + closest
		}
		fmt.Fprintf(out, "  %-38s %d file(s) %s%s\n", token, len(finding.Files), finding.describe(token), suffix)
		for _, file := range finding.Files {
			fmt.Fprintf(out, "      %s\n", file)
		}
	}
}

// writeStaleIDs prints the declarations that excused nothing, which is a
// finding of its own: a declaration that has stopped describing the
// documentation is one a reader would otherwise trust.
func writeStaleIDs(out io.Writer, stale []string) {
	if len(stale) == 0 {
		return
	}
	fmt.Fprintf(out, "\n%d declaration(s) excuse nothing:\n", len(stale))
	for _, token := range stale {
		fmt.Fprintf(out, "  %s is no longer spelled in any documentation file. Remove the entry from allowedIDs.\n", token)
	}
}

// registeredToolNames builds every surface in memory and returns the union of
// the tool names they advertise.
//
// Every step registers the catalog compiled into this binary onto a server this
// function just made, so a failure here would mean the committed catalog is
// broken, which the docs audit can neither report usefully nor work around.
func registeredToolNames() map[string]struct{} {
	client, cleanup := auditshared.NewStubGitLabClient(auditshared.StubToken)
	defer cleanup()

	names := make(map[string]struct{})

	// [mcpsurface] registers what cmd/server registers for each surface, so
	// gitlab_server and the gitlab_server_* individual tools are in the
	// collected set. Registering only the catalog would make this audit report
	// those names as unknown.
	collect(mcpsurface.IndividualTools(client, edition.Ultimate), names)
	collect(mcpsurface.MetaTools(client, edition.Ultimate), names)
	collect(mcpsurface.DynamicTools(client), names)
	// GitLab.com serves actions a self-managed instance does not (the
	// GitLab.com-only ones, withheld from the stub's catalog), and the tool
	// reference documents them, so the GitLab.com surface is collected too.
	collect(mcpsurface.IndividualTools(mcpsurface.NewGitLabComClient(), edition.Ultimate), names)

	return names
}

// collect adds the names of listed to names.
func collect(listed []*mcp.Tool, names map[string]struct{}) {
	for _, tool := range listed {
		names[tool.Name] = struct{}{}
	}
}

// docScan is one pass over the documentation roots: what a mention is judged
// against, and what the pass found.
//
// The two questions are asked of the same files in the same read, because they
// are one question about one sentence. A page teaching a call names the tool
// on the individual surface and the canonical ID on the dynamic one, and until
// this command could see the second half, a page could pair the right tool
// name with an ID no surface resolves and audit clean. Three of those shipped.
type docScan struct {
	registered map[string]struct{}
	ids        *actionids.IDs
	// tools maps an unregistered tool name to the files that mention it, and
	// actions does the same for a dotted ID the catalog does not hold.
	tools   map[string][]string
	actions map[string]idFinding
	// usedIDExemptions is what the run excused, which the stale list is
	// computed against.
	usedIDExemptions map[string]struct{}
	files            int
}

// newDocScan prepares a pass over the documentation.
func newDocScan(registered map[string]struct{}, ids *actionids.IDs) *docScan {
	return &docScan{
		registered:       registered,
		ids:              ids,
		tools:            map[string][]string{},
		actions:          map[string]idFinding{},
		usedIDExemptions: map[string]struct{}{},
	}
}

// scanDocs walks the documentation roots and records what it found.
func (s *docScan) scanDocs(roots []string) error {
	for _, root := range roots {
		if err := s.scanRoot(root); err != nil {
			return err
		}
	}
	return nil
}

// scanRoot scans one entry of docRoots, which may be a single file or a
// tree. Which files a tree holds is cmd/internal/docwalk's answer, the one
// the link check reads too: the root is entered whatever it is called, and
// below it the walk leaves out dependencies, build output, the untracked plan
// area, dot-directories and other checkouts.
func (s *docScan) scanRoot(root string) error {
	files, err := docFiles([]string{root})
	if err != nil {
		return err
	}
	for _, path := range files {
		if scanErr := s.scanFile(path); scanErr != nil {
			return scanErr
		}
	}
	return nil
}

// scanFile records the unregistered tool names and the unresolvable action IDs
// one file mentions.
func (s *docScan) scanFile(path string) error {
	for _, prefix := range historicalDocs {
		if strings.HasPrefix(filepath.ToSlash(path), prefix) {
			return nil
		}
	}

	data, err := os.ReadFile(path) //#nosec G304 -- audit tool reading repository docs
	if err != nil {
		return err
	}
	s.files++

	s.scanToolNames(filepath.ToSlash(path), string(data))
	s.scanActionIDs(filepath.ToSlash(path), string(data))
	return nil
}

// scanToolNames records the gitlab_* names one file mentions that no surface
// registers.
func (s *docScan) scanToolNames(path, text string) {
	seen := make(map[string]struct{})
	for _, token := range toolToken.FindAllString(text, -1) {
		if _, repeated := seen[token]; repeated {
			continue
		}
		seen[token] = struct{}{}
		if _, ok := s.registered[token]; ok {
			continue
		}
		if _, ok := allowed[token]; ok {
			continue
		}
		if hasAllowedPrefix(token) || strings.HasSuffix(token, wildcardSuffix) {
			continue
		}
		s.tools[token] = append(s.tools[token], path)
	}
}

// scanActionIDs records the dotted tokens one file offers as action IDs that
// the catalog does not hold.
//
// Which tokens are offered as IDs is the shared rule in cmd/internal/actionids,
// the same one the source gate applies to a Usage line, so a spelling cannot be
// a cross-link in the code and prose in the docs.
func (s *docScan) scanActionIDs(path, text string) {
	for _, token := range s.ids.Candidates(text) {
		if s.ids.IsID(token) || isIDFamilyPrefix(token) {
			continue
		}
		if declared, tracked := exemptID(token); declared {
			if tracked {
				s.usedIDExemptions[token] = struct{}{}
			}
			continue
		}
		finding := s.actions[token]
		if canonical, isAlias := s.ids.Alias(token); isAlias {
			finding.Canonical = canonical
		}
		finding.Files = append(finding.Files, path)
		s.actions[token] = finding
	}
}

// hasAllowedPrefix reports whether token belongs to an exempted family.
func hasAllowedPrefix(token string) bool {
	for _, prefix := range allowedPrefixes {
		if strings.HasPrefix(token, prefix) {
			return true
		}
	}
	return false
}
