// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apidocs"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/docgen"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/cmdutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
)

// schemaVersion is 2 since the report grades request parameters as well
// (param_rows_joined and param_findings, issue 1233), and 3 since it reads
// the answers to them: param_findings keeps the findings no declaration
// answers, beside param_findings_answered and stale_param_declarations
// (issue 1240), 4 since build_mark_findings, and 5 since paid_value_findings.
const schemaVersion = 5

// tier is the canonical 3-tier licensing level, mirroring internal/edition.Tier
// but kept local so the auditor has no dependency on runtime config.
type tier int

const (
	tierFree tier = iota
	tierPremium
	tierUltimate
)

func (t tier) String() string {
	switch t {
	case tierPremium:
		return "premium"
	case tierUltimate:
		return "ultimate"
	default:
		return "free"
	}
}

// parseEditionTier maps an action's Edition metadata string to its tier.
// Empty/"core"/unknown is Free; "premium" and "ultimate" map to their tiers.
func parseEditionTier(value string) tier {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "premium":
		return tierPremium
	case "ultimate":
		return tierUltimate
	default:
		return tierFree
	}
}

// parseTierBadge maps a doc `- Tier:` badge value to the minimum required tier.
// The badge lists the tiers an endpoint is available in; the minimum is the
// lowest listed tier.
//
//   - contains "Free"     → free
//   - contains "Premium"  → premium
//   - only "Ultimate"     → ultimate
func parseTierBadge(value string) (tier, bool) {
	v := strings.ToLower(value)
	switch {
	case strings.Contains(v, "free"):
		return tierFree, true
	case strings.Contains(v, "premium"):
		return tierPremium, true
	case strings.Contains(v, "ultimate"):
		return tierUltimate, true
	default:
		return tierFree, false
	}
}

// osExit is the process-exit seam. main hands it the code runMain returns, so
// a test can drive every exit path of this command without ending the test
// process; nothing else in the program reads it.
var osExit = os.Exit

func main() {
	osExit(runMain(os.Args, os.Stdout, os.Stderr))
}

// runMain parses the flags, resolves the repository root and the doc fetchers,
// and dispatches to run, returning the process exit code. It takes its
// arguments and both streams explicitly, the way run takes its writer, so a
// test can drive every exit path and read what the command reported.
func runMain(args []string, stdout, stderr io.Writer) int {
	// ContinueOnError rather than ExitOnError, so a bad flag is an exit code
	// this function returns instead of an os.Exit the seam above never sees.
	// The flag set has printed the error and the usage by the time Parse
	// returns; -h is the one failure that exits clean, as ExitOnError would.
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	outputPath := fs.String("output", "-", "path to write JSON report, or '-' for stdout")
	gapsOnly := fs.Bool("gaps-only", false, "only include domains that need tier work")
	offline := fs.Bool("offline", false, "use only cached docs; do not fetch")
	refresh := fs.Bool("refresh", false, "force re-fetch docs even when cached and fresh")
	maxAge := fs.Duration("max-age", apidocs.DefaultMaxAge, "re-download cached docs older than this (default 7 days)")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	root, err := cmdutil.RepositoryRoot(".")
	if err != nil {
		fmt.Fprintf(stderr, "find repository root: %v\n", err)
		return 1
	}

	// Cancel the doc-fetch sweep on Ctrl+C so a slow refresh aborts promptly.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	routes, err := readActionRoutes(root)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}

	opts := apidocs.Options{Refresh: *refresh, Offline: *offline, MaxAge: *maxAge}
	userOpts := opts
	userOpts.BaseURL = apidocs.DefaultUserDocBaseURL
	res := newDocResolver(apidocs.New(root, opts), apidocs.New(root, userOpts))
	res.routes = routes
	res.declared = declaredParamAnswers
	if runErr := run(ctx, res, *gapsOnly, *outputPath, stdout); runErr != nil {
		fmt.Fprintf(stderr, "%v\n", runErr)
		return 1
	}
	return 0
}

// run builds the report, keeps only the domains that need tier work when
// gapsOnly is set, and writes it as indented JSON to outputPath, or to stdout
// when outputPath is "-".
func run(ctx context.Context, res *docResolver, gapsOnly bool, outputPath string, stdout io.Writer) error {
	rep, err := buildReport(ctx, res)
	if err != nil {
		return fmt.Errorf("build edition tier report: %w", err)
	}

	if gapsOnly {
		filtered := rep.Domains[:0]
		for _, d := range rep.Domains {
			if d.NeedsWork {
				filtered = append(filtered, d)
			}
		}
		rep.Domains = filtered
	}

	// The marshal cannot fail: report is strings, ints, bools, slices of those
	// and one map[string]int, with no any, no channel, no func, no cycle and no
	// MarshalJSON of its own, so encoding/json has nothing here it can refuse,
	// which TestReport_TypeGraph_HoldsNothingEncodingJSONCanRefuse holds. Such
	// a failure is cmdutil.Must's to report rather than a branch no input
	// reaches.
	data := cmdutil.Must(json.MarshalIndent(rep, "", "  "))
	// The stdout half is the one spelling of this convention docgen.WriteReport
	// does not own: the destination here is a writer the caller injects, which
	// is what lets the tests read that branch back without swapping os.Stdout,
	// and folding it in would mean either giving that seam up or giving
	// WriteReport a writer parameter no other caller has a use for. The file
	// half is the shared helper's, mode and missing parent directory included.
	if outputPath == "-" {
		fmt.Fprintln(stdout, string(data))
		return nil
	}
	if writeErr := docgen.WriteReport(outputPath, append(data, '\n')); writeErr != nil {
		return fmt.Errorf("write report: %w", writeErr)
	}
	return nil
}

// report is the top-level JSON output. StaleParamDeclarations lists the
// declarations of [declaredParamAnswers] that answer nothing, which belong to
// no one domain, since the reason may be that the action is gone.
type report struct {
	SchemaVersion          int                     `json:"schema_version"`
	GeneratedAt            string                  `json:"generated_at"`
	Summary                reportSummary           `json:"summary"`
	UnmappedDomains        []string                `json:"unmapped_domains,omitempty"`
	StaleParamDeclarations []staleParamDeclaration `json:"stale_param_declarations,omitempty"`
	// BuildMarkFindings lists the exceptions that take the build of GitLab an
	// action needs for a license, or the reverse ([checkBuildMarks]).
	BuildMarkFindings []buildMarkFinding `json:"build_mark_findings,omitempty"`
	// PaidValueFindings lists the values of a closed list a tier is offered
	// without having ([checkPaidValues]). A stale entry of
	// [everyInstanceValues] is the unit suite's to find.
	PaidValueFindings []paidValueFinding `json:"paid_value_findings,omitempty"`
	Domains           []domainReport     `json:"domains"`
}

type reportSummary struct {
	Actions           int            `json:"actions"`
	Domains           int            `json:"domains"`
	DomainsNeedWork   int            `json:"domains_need_work"`
	CurrentFree       int            `json:"current_free"`
	CurrentEnterprise int            `json:"current_enterprise"`
	TierMismatches    int            `json:"tier_mismatches"`
	Classification    map[string]int `json:"classification"`
	// ParamRowsJoined counts the tier-marked request parameter rows joined to
	// an action that sends their route, ParamFindings the ones whose parameter
	// a lower tier's input schema offers and no declaration answers, and
	// ParamFindingsAnswered the ones a declaration does. StaleParamDeclarations
	// counts the declarations that answer nothing.
	ParamRowsJoined        int `json:"param_rows_joined"`
	ParamFindings          int `json:"param_findings"`
	ParamFindingsAnswered  int `json:"param_findings_answered"`
	StaleParamDeclarations int `json:"stale_param_declarations"`
	// BuildMarkFindings counts the exceptions that take a build for a license.
	BuildMarkFindings int `json:"build_mark_findings"`
	// PaidValueFindings counts the values offered to a tier that lacks them.
	PaidValueFindings int `json:"paid_value_findings"`
}

// domainReport summarizes one owner domain (one doc area).
type domainReport struct {
	Domain            string         `json:"domain"`
	DocArea           string         `json:"doc_area"`
	Classification    string         `json:"classification"`
	NeedsWork         bool           `json:"needs_work"`
	PageTier          string         `json:"page_tier"`
	OverrideTiers     []string       `json:"override_tiers,omitempty"`
	Actions           int            `json:"actions"`
	CurrentFree       int            `json:"current_free"`
	CurrentEnterprise int            `json:"current_enterprise"`
	Mismatches        int            `json:"mismatches"`
	DocFetched        bool           `json:"doc_fetched"`
	Note              string         `json:"note,omitempty"`
	ActionDetails     []actionDetail `json:"action_details,omitempty"`
	ParamRowsJoined   int            `json:"param_rows_joined,omitempty"`
	// ParamFindings holds the findings no declaration answers, which are the
	// ones that make a domain need work, and ParamFindingsAnswered the ones a
	// declaration does, with its category and reason.
	ParamFindings         []paramFinding         `json:"param_findings,omitempty"`
	ParamFindingsAnswered []answeredParamFinding `json:"param_findings_answered,omitempty"`
}

type actionDetail struct {
	ID          string `json:"id"`
	OwnerPkg    string `json:"owner_pkg"`
	CurrentGate string `json:"current_gate"` // free | enterprise
	Edition     string `json:"edition"`      // current Edition field (may be empty)
	Expected    string `json:"expected"`     // expected min tier (free/premium/ultimate)
	Mismatch    bool   `json:"mismatch,omitempty"`
	Note        string `json:"note,omitempty"` // exception rationale, when applicable
}

// docResolver fetches documentation pages for tier grading: the owner domain
// pages under doc/api/ and the override pages referenced by actionDocOverrides
// (which may live outside doc/api/). Override pages are memoized so each page
// is fetched and parsed once per run. routes holds the REST routes each action
// sends, keyed by canonical action ID, which is what joins a page's parameter
// rows to an action; a resolver without them grades no parameter. declared
// holds the answers to the parameter findings ([declaredParamAnswers] in a
// run); a resolver without them answers none.
type docResolver struct {
	api      *apidocs.Fetcher
	user     *apidocs.Fetcher
	memo     map[docRef]docPage
	routes   map[string][]string
	declared map[string]paramDeclaration
}

// docPage is the memoized parse result of one override page.
type docPage struct {
	tier     tier
	sections []docSection
	err      error
}

func newDocResolver(api, user *apidocs.Fetcher) *docResolver {
	return &docResolver{api: api, user: user, memo: map[docRef]docPage{}}
}

// pageTier returns the page-level tier badge of the referenced doc page.
func (r *docResolver) pageTier(ctx context.Context, ref docRef) (tier, error) {
	p := r.page(ctx, ref)
	return p.tier, p.err
}

// page fetches and parses the referenced doc page once per run.
func (r *docResolver) page(ctx context.Context, ref docRef) docPage {
	if p, ok := r.memo[ref]; ok {
		return p
	}
	fetcher := r.api
	if ref.userDoc {
		fetcher = r.user
	}
	var p docPage
	content, err := fetcher.Fetch(ctx, ref.area)
	if err != nil {
		p.err = err
	} else {
		p.tier, _ = parseDocTiers(content)
		p.sections = parseParamSections(content)
	}
	r.memo[ref] = p
	return p
}

// overridePageRead reports whether the override page the action is graded
// against beside its owner page was read, and true for an action that has
// none. The page comes from the memo, so one the grading already asked for is
// not fetched again.
func (r *docResolver) overridePageRead(ctx context.Context, id string) bool {
	ref, ok := docOverrideForAction(id)
	return !ok || r.page(ctx, ref).err == nil
}

// expectedTierForAction returns the doc-grounded minimum tier expected for an
// action and a rationale note. An accepted exception (an audited per-action
// tier) wins; then a declared doc-page override grades the action against the
// page that actually documents it; otherwise the domain page tier applies.
// When an override page cannot be fetched, the domain page tier is kept and
// the failure is surfaced in the note rather than silently grading Free.
func (r *docResolver) expectedTierForAction(ctx context.Context, id string, pageTier tier) (expected tier, reason string) {
	if ex, ok := acceptedTierExceptions[id]; ok {
		return ex.tier, ex.reason
	}
	if ref, ok := docOverrideForAction(id); ok {
		t, err := r.pageTier(ctx, ref)
		if err != nil {
			return pageTier, "doc override fetch failed (" + ref.docPath() + "): " + err.Error()
		}
		return t, "documented on " + ref.docPath() + " (page tier " + t.String() + ")"
	}
	return pageTier, ""
}

// buildCatalog is [tools.BuildActionCatalog] behind a seam. The catalog is
// compiled into this binary, so neither of the two build failures below can
// happen at run time and neither can an action the catalog left with no owner
// package. The seam is what lets a test assert what this command reports when
// it is handed a catalog that is not the compiled one: which of the two builds
// failed, and that an ownerless action is grouped under its domain rather than
// under the empty string. Nothing else in the program reads it.
var buildCatalog = tools.BuildActionCatalog

func buildReport(ctx context.Context, res *docResolver) (*report, error) {
	// Mechanical current-state: diff the CE and EE catalogs to learn each
	// action's current binary gate.
	ceCatalog, err := buildCatalog(nil, tools.ActionCatalogOptions{Build: edition.BuildEnterprise, IncludeMCP: true})
	if err != nil {
		return nil, fmt.Errorf("build CE catalog: %w", err)
	}
	eeCatalog, err := buildCatalog(nil, tools.ActionCatalogOptions{Enterprise: true, IncludeMCP: true})
	if err != nil {
		return nil, fmt.Errorf("build EE catalog: %w", err)
	}
	// The Premium build is read for its input schemas alone: it is what tells
	// an Ultimate parameter a Premium client is offered from one it is not.
	premiumCatalog, err := buildCatalog(nil, tools.ActionCatalogOptions{Tier: edition.Premium, IncludeMCP: true})
	if err != nil {
		return nil, fmt.Errorf("build Premium catalog: %w", err)
	}
	offered := offeredTiers(ceCatalog, premiumCatalog, eeCatalog)
	// The declarations are held to the schemas before any page is read, so a
	// stale one answers no finding.
	answers, stale := checkParamDeclarations(res.declared, offered, tierCatalogs{ceCatalog, premiumCatalog, eeCatalog})
	ceIDs := make(map[string]struct{})
	for _, a := range ceCatalog.Actions() {
		ceIDs[string(a.ID)] = struct{}{}
	}

	// Group EE actions by owner package (the domain key for doc mapping).
	type domainAcc struct {
		actions []actionDetail
	}
	domains := map[string]*domainAcc{}
	unmapped := map[string]struct{}{}
	for _, a := range eeCatalog.Actions() {
		pkg := a.OwnerPackage
		if pkg == "" {
			pkg = a.Domain
		}
		_, inCE := ceIDs[string(a.ID)]
		gate := "enterprise"
		if inCE {
			gate = "free"
		}
		d, ok := domains[pkg]
		if !ok {
			d = &domainAcc{}
			domains[pkg] = d
		}
		d.actions = append(d.actions, actionDetail{
			ID:          string(a.ID),
			OwnerPkg:    pkg,
			CurrentGate: gate,
			Edition:     a.Edition,
		})
	}

	rep := &report{
		SchemaVersion: schemaVersion,
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
		Summary:       reportSummary{Classification: map[string]int{}},
	}

	pkgNames := make([]string, 0, len(domains))
	for k := range domains {
		pkgNames = append(pkgNames, k)
	}
	sort.Strings(pkgNames)

	// graded holds the actions whose pages were all read, the owner page and
	// the override page beside it, and answered the declarations that
	// answered a finding of one. An action with a page unread is not graded,
	// since the row a declaration answers may be on that page.
	graded, answered := map[string]bool{}, map[string]bool{}
	for _, pkg := range pkgNames {
		dr := buildDomainReport(ctx, pkg, domains[pkg].actions, res, offered, answers)
		if !dr.DocFetched && dr.Note == "no doc-area mapping" {
			unmapped[pkg] = struct{}{}
		}
		rep.Summary.Actions += dr.Actions
		rep.Summary.CurrentFree += dr.CurrentFree
		rep.Summary.CurrentEnterprise += dr.CurrentEnterprise
		rep.Summary.Classification[dr.Classification]++
		rep.Summary.TierMismatches += dr.Mismatches
		rep.Summary.ParamRowsJoined += dr.ParamRowsJoined
		rep.Summary.ParamFindings += len(dr.ParamFindings)
		rep.Summary.ParamFindingsAnswered += len(dr.ParamFindingsAnswered)
		if dr.NeedsWork {
			rep.Summary.DomainsNeedWork++
		}
		for _, a := range dr.ActionDetails {
			graded[a.ID] = dr.DocFetched && res.overridePageRead(ctx, a.ID)
		}
		for _, a := range dr.ParamFindingsAnswered {
			answered[a.Action+" "+a.Param] = true
		}
		rep.Domains = append(rep.Domains, dr)
	}
	rep.Summary.Domains = len(rep.Domains)
	for k := range unmapped {
		rep.UnmappedDomains = append(rep.UnmappedDomains, k)
	}
	sort.Strings(rep.UnmappedDomains)
	// Each declaration is stale for one reason at most, the schemas' or the
	// pages', so the key orders the list.
	stale = append(stale, unansweredDeclarations(answers, graded, answered)...)
	slices.SortFunc(stale, func(a, b staleParamDeclaration) int { return strings.Compare(a.Declaration, b.Declaration) })
	rep.StaleParamDeclarations = stale
	rep.Summary.StaleParamDeclarations = len(stale)
	rep.BuildMarkFindings = checkBuildMarks(eeCatalog.Actions(), acceptedTierExceptions)
	rep.Summary.BuildMarkFindings = len(rep.BuildMarkFindings)
	rep.PaidValueFindings, _ = checkPaidValues(tierCatalogs{ceCatalog, premiumCatalog, eeCatalog}, everyInstanceValues)
	rep.Summary.PaidValueFindings = len(rep.PaidValueFindings)
	return rep, nil
}

// buildDomainReport assembles the report for one owner package: it resolves the
// doc area, fetches and parses the tier badges, tallies the current gating,
// grades the request parameters the page marks for a paid tier against the
// tier each action's input schema first offers them at (offered, from
// [offeredTiers]), sets aside the findings a declaration of answers holds
// ([answerParams]), and classifies the domain for wave planning.
func buildDomainReport(ctx context.Context, pkg string, actions []actionDetail, res *docResolver, offered map[string]map[string]tier, answers map[string]paramDeclaration) domainReport {
	slices.SortFunc(actions, func(a, b actionDetail) int { return strings.Compare(a.ID, b.ID) })

	docArea, mapped := docAreaForPackage(pkg)
	pageTier := tierFree
	var overrideTiers []tier
	var sections []docSection
	docFetched := false
	note := ""
	switch {
	case !mapped:
		note = "no doc-area mapping"
	default:
		content, ferr := res.api.Fetch(ctx, docArea)
		if ferr != nil {
			note = "doc fetch failed: " + ferr.Error()
		} else {
			docFetched = true
			pageTier, overrideTiers = parseDocTiers(content)
			sections = parseParamSections(content)
		}
	}

	dr := domainReport{
		Domain:        pkg,
		DocArea:       docArea,
		PageTier:      pageTier.String(),
		DocFetched:    docFetched,
		Note:          note,
		Actions:       len(actions),
		ActionDetails: actions,
	}
	for i := range dr.ActionDetails {
		a := &dr.ActionDetails[i]
		if a.CurrentGate == "free" {
			dr.CurrentFree++
		} else {
			dr.CurrentEnterprise++
		}
		if !docFetched {
			continue
		}
		exp, reason := res.expectedTierForAction(ctx, a.ID, pageTier)
		a.Expected = exp.String()
		a.Note = reason
		// A doc-page override that grades differently from the owner page is a
		// per-endpoint tier difference within the domain: record it alongside
		// the parsed per-section override badges so classification sees it.
		if _, ok := docOverrideForAction(a.ID); ok && exp != pageTier && !slices.Contains(overrideTiers, exp) {
			overrideTiers = append(overrideTiers, exp)
		}
		if parseEditionTier(a.Edition) != exp {
			a.Mismatch = true
			dr.Mismatches++
		}
	}
	slices.Sort(overrideTiers)
	for _, ot := range overrideTiers {
		dr.OverrideTiers = append(dr.OverrideTiers, ot.String())
	}
	dr.Classification, dr.NeedsWork = classifyDomain(dr, overrideTiers, pageTier, docFetched)
	if docFetched {
		owner := pageSections{ref: docRef{area: docArea}, sections: sections}
		findings, joined := res.gradeParams(ctx, owner, dr.ActionDetails, offered)
		dr.ParamRowsJoined = joined
		dr.ParamFindings, dr.ParamFindingsAnswered = answerParams(findings, answers)
		dr.NeedsWork = dr.NeedsWork || len(dr.ParamFindings) > 0
	}
	return dr
}

// classifyDomain assigns a wave classification and whether the domain needs
// per-action tier work.
//
//   - unmapped      : no doc-area mapping yet (manual triage)
//   - green         : page Free, no higher-tier overrides, all actions already CE
//   - uniform-ee    : single non-Free tier across the whole domain
//   - mixed         : doc has multiple tiers (needs careful per-action mapping)
//   - review        : doc tier and current gating disagree at the domain level
func classifyDomain(dr domainReport, overrides []tier, page tier, fetched bool) (string, bool) {
	if !fetched {
		return "unmapped", true
	}
	hasHigherOverride := false
	allOverridesEqualPage := true
	for _, o := range overrides {
		if o != page {
			allOverridesEqualPage = false
		}
		if o > page {
			hasHigherOverride = true
		}
	}
	// A chain of ifs rather than a tagless switch: a case expression carries no
	// statement counter of its own, so gremlins reports every mutant of one as
	// not covered whatever the tests drive.
	if page == tierFree && !hasHigherOverride {
		// Whole domain is Free. Needs work only if something is currently gated EE.
		return "green", dr.CurrentEnterprise > 0
	}
	if len(overrides) == 0 || allOverridesEqualPage {
		// Uniform non-Free domain. Needs work to split premium vs ultimate and/or
		// to set the Tier field where currently undifferentiated.
		return "uniform-ee", true
	}
	return "mixed", true
}

// parseDocTiers extracts the page-level tier and the set of distinct
// per-section override tiers from a GitLab API doc.
//
// A `{{< details >}}` block contains lines like `- Tier: Premium, Ultimate`.
// The first such block (before any `## ` heading) is the page default; later
// blocks attached to endpoint sections are overrides.
func parseDocTiers(content string) (page tier, overrides []tier) {
	page = tierFree
	pageSet := false
	seen := map[tier]struct{}{}
	lines := strings.Split(content, "\n")
	sawHeading := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "### ") {
			sawHeading = true
			continue
		}
		if rest, ok := strings.CutPrefix(trimmed, "- Tier:"); ok {
			value := strings.TrimSpace(rest)
			t, valid := parseTierBadge(value)
			if !valid {
				continue
			}
			if !sawHeading && !pageSet {
				page = t
				pageSet = true
				continue
			}
			if _, dup := seen[t]; !dup {
				seen[t] = struct{}{}
				overrides = append(overrides, t)
			}
		}
	}
	slices.Sort(overrides)
	return page, overrides
}
