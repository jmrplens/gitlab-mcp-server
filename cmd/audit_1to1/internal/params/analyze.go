// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/required"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/routes"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/sdk"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/sdkoptions"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/shared"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/actionids"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/actionrequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/requestinventory"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/graphqlschema"
)

// The classes of a finding, each naming who can send the param first.
const (
	// ClassUnmodeled is a param no option struct the route's requests carry
	// models and no input of the actions reaching it offers: client-go has
	// to model it before an input can offer it.
	ClassUnmodeled = "unmodeled"
	// ClassNotOffered is a param an option struct the route's requests
	// already carry models and no input offers: an input can offer it
	// today.
	ClassNotOffered = "not_offered"
	// ClassOfferedUnrecorded is a param an input offers that no recorded
	// request of the route carries: a handler that drops it, or a test that
	// never sends it.
	ClassOfferedUnrecorded = "offered_unrecorded"
	// ClassUnjudged is a param no input offers on a route one of whose
	// requests carries options the walk cannot read, so whether anything
	// can send it is not known.
	ClassUnjudged = "unjudged"
)

// Report is the output of this scope.
type Report struct {
	SchemaVersion int `json:"schema_version"`
	// Requests, Record and Inventory name the three committed files the join
	// reads.
	Requests  string  `json:"requests"`
	Record    string  `json:"record"`
	Inventory string  `json:"inventory"`
	Summary   Summary `json:"summary"`
	// Findings are the params nothing recorded sends and no declaration
	// answers, and Declared the ones a declaration does, with its category
	// and reason.
	Findings []Finding `json:"findings"`
	Declared []Finding `json:"declared,omitempty"`
	// Stale are declarations that answer no finding, which fail the gate.
	// So do the problems of a param sent with toolutil.SendUnmodeledParams,
	// which stand among them.
	Stale []string `json:"stale_declarations"`
	// Unread are the requests whose options the walk could not read, which
	// is why a param of their route can be unjudged.
	Unread []UnreadRequest `json:"unread_requests,omitempty"`
	// WorkhorseBodies are the params, as "<route> <param>", covered as the
	// body Workhorse writes to a file for a request that carries no
	// multipart form (see [markWorkhorseBodies]).
	WorkhorseBodies []string `json:"workhorse_bodies,omitempty"`
	// Waits are the params this server sends although client-go models no
	// field for them, each until client-go does.
	Waits []Wait `json:"waits,omitempty"`
	// OverGraphQL holds the params of the routes no action sends and one does
	// the work of over GraphQL to the inputs of that action.
	OverGraphQL CoverReport `json:"over_graphql"`
}

// Finding is one param of one route nothing recorded sends.
type Finding struct {
	// Route is the route as the request record names it.
	Route string `json:"route"`
	// Param is the param as the live record spells it.
	Param string `json:"param"`
	Class string `json:"class"`
	// SDKModels says whether an option struct the route's requests carry can
	// send it, and Offered whether an input of an action reaching the route
	// offers it.
	SDKModels bool `json:"sdk_models"`
	Offered   bool `json:"offered"`
	// Type and Required are what the record declares of the param.
	Type     string `json:"type,omitempty"`
	Required bool   `json:"required,omitempty"`
	// Children are the members of a container that stands for them, each
	// of its class.
	Children []string `json:"children,omitempty"`
	// Actions are the actions reaching the route, and OptionTypes the
	// client-go structs their requests carry there.
	Actions     []string `json:"actions"`
	OptionTypes []string `json:"option_types,omitempty"`
	// Category and Reason are the declaration's, when one answers it.
	Category string `json:"category,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// UnreadRequest is one request whose options the walk could not read.
type UnreadRequest struct {
	Route   string `json:"route"`
	Action  string `json:"action"`
	Site    string `json:"site,omitempty"`
	Options string `json:"options,omitempty"`
	Reason  string `json:"reason"`
}

// Summary counts what the parts hold.
type Summary struct {
	// Routes is every REST route the request record names that the live
	// record holds, and RoutesWithFindings the ones a finding or a
	// declaration is on.
	Routes             int `json:"routes_reached"`
	RoutesWithFindings int `json:"routes_with_findings"`
	// Params counts the params judged, path params and the attributes
	// Workhorse fills left out, and Covered the ones a recorded request
	// carries or a request sends on every call, WorkhorseBodies among them.
	Params          int `json:"params_judged"`
	Covered         int `json:"params_covered"`
	WorkhorseBodies int `json:"workhorse_bodies"`
	// The four classes count the findings no declaration answers, and
	// Declared the ones a declaration does: a container that stands for its
	// members is one finding, so they count findings rather than params.
	Unmodeled         int `json:"unmodeled"`
	NotOffered        int `json:"not_offered"`
	OfferedUnrecorded int `json:"offered_unrecorded"`
	Unjudged          int `json:"unjudged"`
	Declared          int `json:"declared"`
	Stale             int `json:"stale_declarations"`
	UnreadRequests    int `json:"unread_requests"`
	Waits             int `json:"waits"`
	// GraphQLNotOffered counts the params of a route an action answers over
	// GraphQL that no input offers and no declaration answers.
	GraphQLNotOffered int `json:"graphql_not_offered"`
}

// clean reports whether the gate passes: no declaration that answers nothing,
// and no finding of any class that no declaration answers. An unmodeled param
// is answered only by the client-go release that models it or by an upstream
// declaration naming the gap, a not_offered or unjudged one by an input that
// offers it or by a declaration of why none should, and an offered_unrecorded
// one by nothing but a recorded request that carries it, so each class left
// unanswered is a param of a reached route this tree has not accounted for
// (issue 1599). A param of a route an action answers over GraphQL is held to
// the same: an input offers it or a declaration says why none does.
func (s *Summary) clean() bool {
	return s.Stale == 0 && s.Unmodeled == 0 && s.NotOffered == 0 && s.OfferedUnrecorded == 0 && s.Unjudged == 0 &&
		s.GraphQLNotOffered == 0
}

// Options is what a run of this scope needs beyond the tree.
type Options struct {
	// GapsOnly drops the declared findings, the unread requests, the waits
	// and the Workhorse bodies, keeping the findings, the stale declarations
	// and the summary, which counts the same in both modes.
	GapsOnly bool
}

// Seams for the inputs and for the JSON encoder that never fails on a report
// of strings, ints and bools. Each is a variable a test restores.
var (
	marshalIndent = json.MarshalIndent
	readRecord    = actionrequests.ReadRecord
	readLive      = func(root string) (apilive.Document, error) {
		return apilive.Read(filepath.Join(root, apilive.DefaultDir))
	}
	readInventory = requestinventory.Read
	inputSchemas  = catalogSchemas
	catalogs      = actionids.Catalogs
	toolRequests  = sdk.ReadToolRequests
	readOptions   = sdkoptions.Read
	declarations  = paramDeclarations
	aliases       = required.FieldAliases
	// graphqlCovers, releaseSchema and coverTable are what the params of a
	// route an action answers over GraphQL are judged by.
	graphqlCovers = routes.GraphQLCovers
	releaseSchema = graphqlschema.ReleaseSchema
	coverTable    = coverDeclarations
)

// Run builds the report for the repository at root and returns it as indented
// JSON with a trailing newline, together with the gate's outcome.
func Run(root string, opts Options) (content []byte, clean bool, err error) {
	report, err := buildReport(root, opts)
	if err != nil {
		return nil, false, err
	}
	content, err = marshalIndent(report, "", "  ")
	if err != nil {
		return nil, false, fmt.Errorf("marshal report: %w", err)
	}
	return append(content, '\n'), report.Summary.clean(), nil
}

// buildReport reads the inputs and judges every route.
func buildReport(root string, opts Options) (Report, error) {
	record, err := readRecord(root)
	if err != nil {
		return Report{}, err
	}
	live, err := readLive(root)
	if err != nil {
		return Report{}, fmt.Errorf("read the live record: %w", err)
	}
	inventory, err := readInventory(root)
	if err != nil {
		return Report{}, fmt.Errorf("read the request inventory: %w", err)
	}
	schemas, err := inputSchemas()
	if err != nil {
		return Report{}, fmt.Errorf("build the action catalog: %w", err)
	}
	requests, err := toolRequests(root)
	if err != nil {
		return Report{}, fmt.Errorf("walk the requests of the tool packages: %w", err)
	}
	covers, err := graphqlCovers(root)
	if err != nil {
		return Report{}, fmt.Errorf("classify the routes: %w", err)
	}
	schema, err := releaseSchema()
	if err != nil {
		return Report{}, fmt.Errorf("read the GraphQL schema: %w", err)
	}
	report := judgeAll(judgeInput{
		covers:       covers,
		schema:       schema,
		covered:      coverTable(),
		record:       record,
		live:         live,
		inventory:    inventory.Requests,
		schemas:      schemas,
		aliases:      aliases(),
		sources:      newSources(readOptions(requests.ClientGoDir), requests.Raw),
		unmodeled:    requests.Unmodeled,
		declarations: declarations(),
	})
	report.Requests = actionrequests.RecordPath
	report.Record = filepath.ToSlash(apilive.Path(apilive.DefaultDir))
	report.Inventory = requestinventory.Path
	if opts.GapsOnly {
		report.Declared = nil
		report.OverGraphQL.Declared = nil
		report.Unread = nil
		report.WorkhorseBodies = nil
		report.Waits = nil
	}
	return report, nil
}

// catalogSchemas returns the input schema of every action the catalogs hold,
// each action once, from the first catalog that holds it: the self-managed
// build before the GitLab.com one, which agree on every action both hold.
func catalogSchemas() (map[string]map[string]any, error) {
	built, err := catalogs()
	if err != nil {
		return nil, err
	}
	schemas := map[string]map[string]any{}
	for _, catalog := range built {
		for _, action := range catalog.Actions() {
			id := string(action.ID)
			if _, seen := schemas[id]; !seen {
				schemas[id] = action.Route.InputSchema
			}
		}
	}
	return schemas, nil
}

// judgeInput is everything a judgement of the tree reads.
type judgeInput struct {
	record       actionrequests.Record
	live         apilive.Document
	inventory    []requestinventory.Row
	schemas      map[string]map[string]any
	aliases      map[string]map[string]string
	sources      sources
	declarations []paramDeclaration
	// unmodeled are the params the handlers send with
	// toolutil.SendUnmodeledParams.
	unmodeled []sdk.UnmodeledSend
	// covers are the routes an action answers over GraphQL, schema the
	// release's GraphQL schema, and covered the declarations on the covers'
	// params.
	covers  []routes.Cover
	schema  *ast.Schema
	covered []coverDeclaration
}

// judgeAll judges every route the request record names and assembles the
// report.
func judgeAll(in judgeInput) Report {
	report := Report{SchemaVersion: shared.SchemaVersion, Findings: []Finding{}, Stale: []string{}}
	byName := routesByName(in.live.Routes)
	uses, unread := collectUses(in.record, byName, in.sources)
	recorded := recordedByRoute(in.inventory, apilive.NewRouteIndex(in.live.Routes))
	report.Unread = unread
	report.Summary.Routes = len(uses)
	report.Summary.UnreadRequests = len(unread)
	var all []Finding
	for _, name := range sortedKeys(uses) {
		use := uses[name]
		offer := offerer{schemas: in.schemas, aliases: in.aliases, actions: sortedKeys(use.actions)}
		verdict := judgeRoute(use, recorded[name], offer.offers)
		report.Summary.Params += verdict.judged
		report.Summary.Covered += verdict.covered
		report.Summary.WorkhorseBodies += len(verdict.bodies)
		for _, param := range verdict.bodies {
			report.WorkhorseBodies = append(report.WorkhorseBodies, name+" "+param)
		}
		if len(verdict.findings) > 0 {
			report.Summary.RoutesWithFindings++
		}
		all = append(all, verdict.findings...)
	}
	used := make([]bool, len(in.declarations))
	for _, finding := range all {
		index, answered := answer(in.declarations, finding)
		if !answered {
			report.Findings = append(report.Findings, finding)
			report.Summary.count(finding.Class)
			continue
		}
		used[index] = true
		declaration := in.declarations[index]
		finding.Category, finding.Reason = declaration.Category, declaration.Reason
		report.Declared = append(report.Declared, finding)
	}
	held, waitProblems := judgeWaits(uses, in.unmodeled, in.sources, in.declarations, used)
	report.Waits = held
	report.Summary.Waits = len(held)
	covers, coverProblems := judgeCovers(coverInput{
		covers: in.covers, routes: byName, schemas: in.schemas, aliases: in.aliases, schema: in.schema, declarations: in.covered,
	})
	report.OverGraphQL = covers
	report.Stale = slices.Concat(staleDeclarations(in.declarations, used), waitProblems, coverProblems)
	report.Summary.GraphQLNotOffered = covers.Summary.NotOffered
	report.Summary.Declared = len(report.Declared)
	report.Summary.Stale = len(report.Stale)
	return report
}

// count adds one undeclared finding of class to the summary.
func (s *Summary) count(class string) {
	switch class {
	case ClassUnmodeled:
		s.Unmodeled++
	case ClassNotOffered:
		s.NotOffered++
	case ClassOfferedUnrecorded:
		s.OfferedUnrecorded++
	default:
		s.Unjudged++
	}
}

// routesByName indexes the record's routes by the name the request record
// spells them with.
func routesByName(mounted []apilive.Route) map[string]*apilive.Route {
	byName := make(map[string]*apilive.Route, len(mounted))
	for index := range mounted {
		byName[apilive.RouteName(&mounted[index])] = &mounted[index]
	}
	return byName
}

// recordedByRoute returns, by route name, every param a recorded request of
// the route carried, spelled the way the record declares it, whichever
// package's test drove it: its query, its body's top-level fields and the
// members a JSON body nested under them (`actions[][type]` read as the
// record's `actions[type]`).
func recordedByRoute(rows []requestinventory.Row, index *apilive.RouteIndex) map[string]map[string]bool {
	recorded := map[string]map[string]bool{}
	for _, row := range rows {
		if !strings.EqualFold(row.Kind, requestinventory.KindREST) {
			continue
		}
		route, suffixed := recordedRoute(index, strings.ToUpper(row.Method), row.Path)
		if route == nil {
			continue
		}
		name := apilive.RouteName(route)
		if recorded[name] == nil {
			recorded[name] = map[string]bool{}
		}
		for _, param := range slices.Concat(row.Query, row.Body, row.Members) {
			recorded[name][sdkoptions.Canonical(param)] = true
		}
		if suffixed {
			recorded[name][formatParam] = true
		}
	}
	return recorded
}

// formatParam is the param Grape fills from the suffix of a request's last
// segment.
const formatParam = "format"

// matchFormatSuffix matches a recorded path no route of the record spells
// once its last segment drops the suffix from its first dot on: Grape mounts
// every route with an optional (.:format) the record leaves out
// (apilive.Route.Path) and reads that suffix as params[:format], so
// GET .../repository/archive.zip is the archive route sent its format. A
// placeholder segment is left alone, since the record spells the extension a
// placeholder takes as part of the route.
func matchFormatSuffix(index *apilive.RouteIndex, method, path string) (*apilive.Route, bool) {
	slash := strings.LastIndexByte(path, '/')
	last := path[slash+1:]
	dot := strings.IndexByte(last, '.')
	if dot <= 0 || dot == len(last)-1 || strings.HasPrefix(last, ":") || strings.HasPrefix(last, "*") {
		return nil, false
	}
	return index.Match(method, path[:slash+1]+last[:dot])
}

// grapeParentheses escapes the parentheses of a recorded path the way Grape's
// path syntax escapes a literal one, since a parenthesis it leaves bare opens
// an optional group: the record spells the NuGet V2 OData function a client
// sends as FindPackagesById() as `FindPackagesById\(\)`.
var grapeParentheses = strings.NewReplacer("(", `\(`, ")", `\)`)

// recordedRoute is the record route a recorded request was sent to, nil for
// one no route meets: the route whose spelling meets the path segment by
// segment, its literal parentheses escaped as the record spells them; else
// the route it meets once its last segment drops a format suffix
// (matchFormatSuffix), reported as suffixed so the caller records format;
// else the one a splat or a slashed placeholder meets across more than one
// segment of it (archives/*package_name holds vendor/pkg.zip), as R-PATH and
// R-GRANT place it.
func recordedRoute(index *apilive.RouteIndex, method, path string) (route *apilive.Route, suffixed bool) {
	escaped := grapeParentheses.Replace(path)
	if matched, found := index.Match(method, escaped); found {
		return matched, false
	}
	if matched, found := matchFormatSuffix(index, method, escaped); found {
		return matched, true
	}
	route, _ = index.MatchAcross(method, escaped, apilive.SlashPlaceholders)
	return route, false
}

// sortedKeys returns a map's keys, sorted.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
