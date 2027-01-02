// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/routes"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/sdk"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/sdkoptions"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/waits"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/actionrequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/requestinventory"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/cmdutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/freshness"
	_ "github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/serialtypecheck" // serial type-checking under -race, golang/go#81122
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
)

// tick spells a backquote, so a struct tag can sit inside a raw string.
const tick = "`"

// mergedAfterField is where the stand-in client-go grows the filter the
// "v3.38.0" state models; the "v3.30.0" state leaves it out.
const mergedAfterField = "\t// MERGED_AFTER\n"

// standInSDK is a stand-in for client-go's root package: a list whose
// options lack a filter GitLab declares, a create that uploads its avatar
// when one is given, an upload that always uploads, and the hook options a
// raw request carries.
const standInSDK = `package gitlab

import "net/http"

var (
	routeWidgets      = route("projects/%s/widgets")
	routeWidgetAvatar = route("projects/%s/widgets/avatar")
)

type UploadType string

const UploadAvatar UploadType = "avatar"

type ListOptions struct {
	Page *int64 ` + tick + `url:"page,omitempty" json:"page,omitempty"` + tick + `
}

type ListWidgetsOptions struct {
	ListOptions
	Search         *string   ` + tick + `url:"search,omitempty" json:"search,omitempty"` + tick + `
	Labels         *[]string ` + tick + `url:"labels[],omitempty" json:"labels,omitempty"` + tick + `
	NotLabels      *[]string ` + tick + `url:"not[labels],omitempty" json:"not[labels],omitempty"` + tick + `
` + mergedAfterField + `}

type WidgetHeader struct {
	Key   string ` + tick + `json:"key"` + tick + `
	Value string ` + tick + `json:"value"` + tick + `
}

type CreateWidgetOptions struct {
	Name    *string          ` + tick + `url:"name,omitempty" json:"name,omitempty"` + tick + `
	Avatar  *string          ` + tick + `url:"-" json:"-"` + tick + `
	Headers *[]*WidgetHeader ` + tick + `url:"headers,omitempty" json:"headers,omitempty"` + tick + `
}

type AddHookOptions struct {
	URL           *string          ` + tick + `url:"url,omitempty" json:"url,omitempty"` + tick + `
	CustomHeaders *[]*WidgetHeader ` + tick + `url:"custom_headers,omitempty" json:"custom_headers,omitempty"` + tick + `
}

type ImportOptions struct {
	Path *string ` + tick + `url:"path,omitempty" json:"path,omitempty"` + tick + `
}

func (s *WidgetsService) ListWidgets(pid any, opt *ListWidgetsOptions, options ...RequestOptionFunc) ([]*Widget, *Response, error) {
	return do[[]*Widget](s.client, withPath(routeWidgets, ProjectID{pid}), withAPIOpts(opt))
}

func (s *WidgetsService) CreateWidget(pid any, opt *CreateWidgetOptions, options ...RequestOptionFunc) (*Widget, *Response, error) {
	reqOpts := []doOption{withMethod(http.MethodPost), withPath(routeWidgets, ProjectID{pid}), withAPIOpts(opt)}
	if opt.Avatar != nil {
		reqOpts = append(reqOpts, withUpload(nil, "avatar.png", UploadAvatar))
	}
	return do[*Widget](s.client, reqOpts...)
}

func (s *WidgetsService) UploadWidgetAvatar(pid any, options ...RequestOptionFunc) (*Widget, *Response, error) {
	return do[*Widget](s.client, withMethod(http.MethodPut), withPath(routeWidgetAvatar, ProjectID{pid}), withUpload(nil, "avatar.png", UploadAvatar))
}
`

// standInDir writes the stand-in client-go in one of its two states and
// returns its directory: "v3.30.0" without the merged_after filter, and
// "v3.38.0" with it.
func standInDir(t *testing.T, modelsMergedAfter bool) string {
	t.Helper()
	field := ""
	if modelsMergedAfter {
		field = "\tMergedAfter *string " + tick + `url:"merged_after,omitempty" json:"merged_after,omitempty"` + tick + "\n"
	}
	source := strings.NewReplacer(mergedAfterField, field).Replace(standInSDK)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sdk.go"), []byte(source), 0o600); err != nil {
		t.Fatalf("write the stand-in: %v", err)
	}
	return dir
}

// rest builds a REST request of the record.
func rest(route string, sdkMethods []string, sites ...string) actionrequests.RecordRequest {
	return actionrequests.RecordRequest{Kind: actionrequests.KindREST, Route: route, SDKMethods: sdkMethods, Sites: sites}
}

// param builds a declared param of the live record.
func param(kind string) apilive.Param { return apilive.Param{Type: kind} }

// fixtureRecord is the request record of the stand-in tree: a list and a
// create through client-go, a hook and an import built by hand, an
// integration whose slug the caller names, the list again as the target of a
// redirect another action's request follows, a request through no site at
// all, and requests the scope does not read (GraphQL, a route the live record
// does not hold).
func fixtureRecord() actionrequests.Record {
	set := rest("PUT /projects/:id/integrations/slack", nil, "widgets.setIntegration")
	set.Derived = "PUT /projects/:/integrations/:"
	redirected := rest("GET /projects/:id/widgets", nil, "widgets.Latest")
	redirected.Declaration = declarationFollowsRedirect
	return actionrequests.Record{Actions: []actionrequests.RecordAction{
		{ID: "widget.list", Handlers: []string{"widgets.List"}, Requests: []actionrequests.RecordRequest{
			rest("GET /projects/:id/widgets", []string{"Widgets.ListWidgets"}),
		}},
		{ID: "widget.latest", Handlers: []string{"widgets.Latest"}, Requests: []actionrequests.RecordRequest{redirected}},
		{ID: "widget.create", Handlers: []string{"widgets.Create"}, Requests: []actionrequests.RecordRequest{
			rest("POST /projects/:id/widgets", []string{"Widgets.CreateWidget"}),
			{Kind: actionrequests.KindGraphQL, Operation: "query widgets"},
			rest("GET /not/in/the/record", nil, "widgets.anywhere"),
		}},
		{ID: "widget.avatar", Handlers: []string{"widgets.Avatar"}, Requests: []actionrequests.RecordRequest{
			rest("PUT /projects/:id/widgets/avatar", []string{"Widgets.UploadWidgetAvatar"}),
		}},
		{ID: "widget.hook_add", Handlers: []string{"widgets.AddHook"}, Requests: []actionrequests.RecordRequest{
			rest("POST /projects/:id/hooks", nil, "widgets.doHook"),
		}},
		{ID: "widget.import", Handlers: []string{"widgets.Import"}, Requests: []actionrequests.RecordRequest{
			rest("POST /projects/import", nil, "widgets.rawImport"),
		}},
		{ID: "widget.set", Handlers: []string{"widgets.Set"}, Requests: []actionrequests.RecordRequest{set}},
		{ID: "widget.version", Handlers: []string{"widgets.Version"}, Requests: []actionrequests.RecordRequest{
			rest("GET /version", nil),
			rest("GET /version", []string{"Widgets.Vanished"}),
		}},
	}}
}

// fixtureLive is the live record of the stand-in tree.
func fixtureLive() apilive.Document {
	route := func(method, path string, params map[string]apilive.Param) apilive.Route {
		return apilive.Route{Method: method, Path: apilive.EndpointPrefix + path, Params: params}
	}
	str, array, hash, file := param("String"), param("Array"), param("Hash"), param(apilive.WorkhorseFile)
	return apilive.Document{Routes: []apilive.Route{
		route("GET", "/projects/:id/widgets", map[string]apilive.Param{
			"id": param("[String, Integer]"), "page": param("Integer"), "search": str, "labels": str,
			"merged_after": param("DateTime"), "not": hash, "not[labels]": str, "not[author_id]": param("Integer"),
		}),
		route("POST", "/projects/:id/widgets", map[string]apilive.Param{
			"name": str, "avatar": file, "headers": array, "headers[key]": str, "headers[value]": str,
			"url_variables": array, "url_variables[key]": str, "url_variables[value]": str,
		}),
		route("PUT", "/projects/:id/widgets/avatar", map[string]apilive.Param{"avatar": file}),
		route("POST", "/projects/:id/hooks", map[string]apilive.Param{
			"url": str, "custom_headers": array, "custom_headers[key]": str, "custom_headers[value]": str,
			"custom_headers[id]": param("Integer"),
		}),
		route("POST", "/projects/import", map[string]apilive.Param{
			"file": file, "file.sha256": str, "path": str, "override": hash, "override[name]": str,
		}),
		route("PUT", "/projects/:id/integrations/slack", map[string]apilive.Param{"webhook": str}),
		route("PUT", "/projects/:id/integrations/jira", map[string]apilive.Param{"url": str}),
		route("GET", "/version", map[string]apilive.Param{"detail": str}),
	}}
}

// fixtureInventory is what the stand-in's unit suite recorded.
func fixtureInventory() requestinventory.Inventory {
	return requestinventory.Inventory{Requests: []requestinventory.Row{
		{Package: "internal/tools/widgets", Kind: "rest", Method: "get", Path: "/projects/:project_id/widgets", Query: []string{"page", "labels[]", "not[labels]"}},
		{Package: "internal/tools/widgets", Kind: "rest", Method: "POST", Path: "/projects/:project_id/hooks", Body: []string{"url", "custom_headers"}},
		{Package: "internal/tools/widgets", Kind: "graphql", Method: "POST", Path: "/graphql"},
		{Package: "internal/tools/widgets", Kind: "rest", Method: "GET", Path: "/nowhere"},
	}}
}

// fixtureSchemas are the input schemas of the stand-in's actions.
func fixtureSchemas() map[string]map[string]any {
	properties := func(names ...string) map[string]any {
		out := map[string]any{}
		for _, name := range names {
			out[name] = map[string]any{"type": "string"}
		}
		return map[string]any{"properties": out}
	}
	create := properties("project_id", "title")
	create["properties"].(map[string]any)["headers"] = map[string]any{
		"type": "array", "items": map[string]any{"properties": map[string]any{"key": map[string]any{}, "value": map[string]any{}}},
	}
	return map[string]map[string]any{
		"widget.list":     properties("project_id", "search", "not_author_id"),
		"widget.create":   create,
		"widget.avatar":   properties("project_id", "avatar_path"),
		"widget.hook_add": properties("project_id", "url", "custom_headers"),
		"widget.import":   properties("path"),
		"widget.set":      properties("project_id", "slug", "config"),
		"widget.version":  properties(),
	}
}

// fixtureRaw is what the walk of the stand-in's tool packages read of its
// raw requests.
func fixtureRaw() []sdk.RawRequest {
	return []sdk.RawRequest{
		{Site: "widgets.doHook", Constructor: "NewRequest", Options: "any", Callers: []sdk.RawCaller{
			{Site: "widgets.AddHook", Verb: "POST", Options: "*gitlab.AddHookOptions"},
			{Site: "widgets.ListHooks", Verb: "GET", Options: "*gitlab.ListWidgetsOptions"},
		}},
		{Site: "widgets.rawImport", Constructor: "UploadRequest", Verb: "POST", Options: "*widgets.importBody", UploadField: "file", Sends: []waits.Superset{
			{Type: "widgets.importBody", Root: "ImportOptions", Keys: []string{"override.name"}},
		}},
		{Site: "widgets.setIntegration", Constructor: "NewRequestToURL", Verb: "PUT", Options: "map[string]any"},
		{Site: "widgets.setIntegration", Constructor: "NewRequest", Verb: "PUT", Options: "map[string]any"},
	}
}

// fixtureDeclarations answer the stand-in's findings: the upstream one the
// "v3.30.0" filter, which the "v3.38.0" state models, the map the integration
// is set from, and the two params an option struct models and no input
// offers, which fail the gate unless a declaration answers them.
func fixtureDeclarations() []paramDeclaration {
	return []paramDeclaration{
		{Route: "GET /projects/:id/widgets", Param: "merged_after", Category: categoryUpstream, Reason: "the stand-in's"},
		{Route: "PUT /projects/:id/integrations/*", Param: anyParam, Category: categoryMapInput, Reason: "the stand-in's"},
		{Route: "POST /projects/:id/widgets", Param: "avatar", Category: categoryDeclaredNotApplied, Reason: "the stand-in's"},
		{Route: "POST /projects/import", Param: "override[name]", Category: categoryDeclaredNotApplied, Reason: "the stand-in's"},
	}
}

// useFixtures points every seam at the stand-in tree, client-go in the
// "v3.30.0" state unless modelsMergedAfter, and restores them afterwards.
func useFixtures(t *testing.T, modelsMergedAfter bool) {
	t.Helper()
	dir := standInDir(t, modelsMergedAfter)
	originals := struct {
		readRecord    func(string) (actionrequests.Record, error)
		readLive      func(string) (apilive.Document, error)
		readInventory func(string) (requestinventory.Inventory, error)
		inputSchemas  func() (map[string]map[string]any, error)
		toolRequests  func(string) (sdk.ToolRequests, error)
		readOptions   func(string) sdkoptions.SDK
		declarations  func() []paramDeclaration
		aliases       func() map[string]map[string]string
		covers        func(string) ([]routes.Cover, error)
		schema        func() (*ast.Schema, error)
		coverTable    func() []coverDeclaration
	}{
		readRecord, readLive, readInventory, inputSchemas, toolRequests, readOptions, declarations, aliases,
		graphqlCovers, releaseSchema, coverTable,
	}
	t.Cleanup(func() {
		graphqlCovers, releaseSchema, coverTable = originals.covers, originals.schema, originals.coverTable
		readRecord, readLive, readInventory = originals.readRecord, originals.readLive, originals.readInventory
		inputSchemas, toolRequests, readOptions = originals.inputSchemas, originals.toolRequests, originals.readOptions
		declarations, aliases = originals.declarations, originals.aliases
	})
	readRecord = func(string) (actionrequests.Record, error) { return fixtureRecord(), nil }
	readLive = func(string) (apilive.Document, error) { return fixtureLive(), nil }
	readInventory = func(string) (requestinventory.Inventory, error) { return fixtureInventory(), nil }
	inputSchemas = func() (map[string]map[string]any, error) { return fixtureSchemas(), nil }
	toolRequests = func(string) (sdk.ToolRequests, error) {
		return sdk.ToolRequests{Raw: fixtureRaw(), ClientGoDir: dir}, nil
	}
	declarations = fixtureDeclarations
	aliases = func() map[string]map[string]string {
		return map[string]map[string]string{"widget.create": {"name": "title"}}
	}
	graphqlCovers = func(string) ([]routes.Cover, error) { return nil, nil }
	coverTable = func() []coverDeclaration { return nil }
}

// decode reads a report back.
func decode(t *testing.T, content []byte) Report {
	t.Helper()
	var report Report
	if err := json.Unmarshal(content, &report); err != nil {
		t.Fatalf("decode the report: %v", err)
	}
	return report
}

// verdicts spells each finding and declared finding "route param class",
// with its category when a declaration answers it.
func verdicts(report Report) []string {
	var out []string
	for _, finding := range slices.Concat(report.Findings, report.Declared) {
		line := finding.Route + " " + finding.Param + " " + finding.Class
		if finding.Category != "" {
			line += " " + finding.Category
		}
		if len(finding.Children) > 0 {
			line += " [" + strings.Join(finding.Children, " ") + "]"
		}
		out = append(out, line)
	}
	slices.Sort(out)
	return out
}

// TestRun_TheStandInTree_JudgesEveryParamOfEveryRouteReached verifies the
// whole judgement on the stand-in, one case per way a param is sent or not.
//
// On the list, page and the label filters are recorded, the query's labels[]
// as the labels the record declares, search is offered and modeled but never
// recorded, not[author_id] is offered under the name an input flattens it to,
// and merged_after is modeled by no option struct and offered by no input,
// which is the finding R-PARAM exists for, answered here by an upstream
// declaration. The not container is covered by its recorded member. The
// redirect another action follows to the list carries no options of its own,
// so it leaves the list's params judged rather than unjudged. On the create,
// the name is offered through the alias that fills it from title, the
// headers through the nested schema of the input's list, the avatar is the
// file an upload sends when one is given, which no input offers and a
// declaration answers, and url_variables, with nothing to
// send any of its members, stands for them. The avatar upload sends its file
// on every call. The hook's raw request is read through the call the action's
// handler makes, so the struct of the list call the hook list makes does not
// cover the hook's params; the custom headers recorded at the top level cover
// the keys nested under them that the hook's struct models, and the one it
// does not model is unmodeled, since the inventory records a body's top-level
// keys and not what was nested in them. The import's
// struct of the package's own carries the client-go struct it embeds and the
// key beside it, its file is the field the upload always sends, and the
// attributes Workhorse fills for the file are not judged; its override
// container, modeled by no struct and offered by no input, is dropped for its
// member, which is of another class and answered by a declaration. The
// integration's options are a free
// map, on the route the record places it and on the one its derived spelling
// meets, and the map declaration answers both. A request through no site and
// one through a method client-go does not declare leave the version's param
// unjudged.
func TestRun_TheStandInTree_JudgesEveryParamOfEveryRouteReached(t *testing.T) {
	useFixtures(t, false)

	content, clean, err := Run("root", Options{})
	if err != nil || clean {
		t.Fatalf("Run = clean %t, error %v; want the gate to fail on the findings no declaration answers", clean, err)
	}
	if !strings.HasSuffix(string(content), "}\n") {
		t.Error("the report does not end with a newline")
	}
	report := decode(t, content)
	want := []string{
		"GET /projects/:id/widgets merged_after unmodeled upstream",
		"GET /projects/:id/widgets not[author_id] offered_unrecorded",
		"GET /projects/:id/widgets search offered_unrecorded",
		"GET /version detail unjudged",
		"POST /projects/:id/hooks custom_headers[id] unmodeled",
		"POST /projects/:id/widgets avatar not_offered declared-not-applied",
		"POST /projects/:id/widgets headers offered_unrecorded [headers[key] headers[value]]",
		"POST /projects/:id/widgets name offered_unrecorded",
		"POST /projects/:id/widgets url_variables unmodeled [url_variables[key] url_variables[value]]",
		"POST /projects/import override[name] not_offered declared-not-applied",
		"POST /projects/import path offered_unrecorded",
		"PUT /projects/:id/integrations/jira url unjudged map-input",
		"PUT /projects/:id/integrations/slack webhook unjudged map-input",
	}
	if got := verdicts(report); !slices.Equal(got, want) {
		t.Errorf("verdicts =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if report.Requests != actionrequests.RecordPath || report.Record != "docs/development/gitlab-api-live.json" || report.Inventory != requestinventory.Path {
		t.Errorf("inputs = %q, %q, %q; want the three committed paths", report.Requests, report.Record, report.Inventory)
	}
	wantUnread := []string{
		"GET /version widget.version  " + reasonNoSite,
		"GET /version widget.version Widgets.Vanished " + reasonUnknownMethod,
		"PUT /projects/:id/integrations/jira widget.set widgets.setIntegration " + reasonFreeMap,
		"PUT /projects/:id/integrations/jira widget.set widgets.setIntegration " + reasonFreeMap,
		"PUT /projects/:id/integrations/slack widget.set widgets.setIntegration " + reasonFreeMap,
		"PUT /projects/:id/integrations/slack widget.set widgets.setIntegration " + reasonFreeMap,
	}
	var unread []string
	for _, request := range report.Unread {
		unread = append(unread, request.Route+" "+request.Action+" "+request.Site+" "+request.Reason)
	}
	slices.Sort(unread)
	if !slices.Equal(unread, wantUnread) {
		t.Errorf("unread =\n%s\nwant\n%s", strings.Join(unread, "\n"), strings.Join(wantUnread, "\n"))
	}
	summary := Summary{
		Routes: 8, RoutesWithFindings: 7, Params: 28, Covered: 9,
		Unmodeled: 2, OfferedUnrecorded: 5, Unjudged: 1, Declared: 5, UnreadRequests: 6,
	}
	if report.Summary != summary {
		t.Errorf("summary = %+v, want %+v", report.Summary, summary)
	}
}

// TestRun_AClientGoThatModelsTheParam_RetiresItsUpstreamDeclaration
// verifies the life of an upstream declaration: in the "v3.30.0" state the
// stand-in's list options lack merged_after and the declaration answers the
// unmodeled finding; once client-go models it ("v3.38.0") the finding is one
// an input can offer today, and the declaration, which answers an unmodeled
// param alone, is stale and fails the gate, as the finding does. Without the
// declaration the "v3.30.0" finding is reported and fails the gate, since an
// unmodeled param no upstream declaration names is one nothing accounts for.
func TestRun_AClientGoThatModelsTheParam_RetiresItsUpstreamDeclaration(t *testing.T) {
	t.Run("v3.30.0 without the declaration", func(t *testing.T) {
		useFixtures(t, false)
		declarations = func() []paramDeclaration { return fixtureDeclarations()[1:] }
		content, clean, err := Run("root", Options{GapsOnly: true})
		if err != nil || clean {
			t.Fatalf("Run = clean %t, error %v; want the gate to fail on the undeclared finding", clean, err)
		}
		report := decode(t, content)
		if !slices.Contains(verdicts(report), "GET /projects/:id/widgets merged_after unmodeled") || report.Declared != nil || report.Unread != nil {
			t.Errorf("report = %+v, want merged_after unmodeled and the declared and unread lists dropped", report)
		}
		if report.Summary.Unmodeled != 3 {
			t.Errorf("unmodeled = %d, want merged_after, url_variables and custom_headers[id]", report.Summary.Unmodeled)
		}
	})
	t.Run("v3.38.0", func(t *testing.T) {
		useFixtures(t, true)
		content, clean, err := Run("root", Options{})
		if err != nil || clean {
			t.Fatalf("Run = clean %t, error %v; want the gate to fail on the stale declaration", clean, err)
		}
		report := decode(t, content)
		if !slices.Contains(verdicts(report), "GET /projects/:id/widgets merged_after not_offered") {
			t.Errorf("verdicts = %v, want merged_after one an input can offer", verdicts(report))
		}
		if !slices.Equal(report.Stale, []string{"GET /projects/:id/widgets merged_after (upstream): answers no finding"}) {
			t.Errorf("stale = %v, want the upstream declaration", report.Stale)
		}
	})
}

// workhorseSDK is a stand-in client-go for the routes whose body Workhorse
// rewrites: a commit sent as JSON, an upload whose form carries its file
// under another name, and an import that writes its own multipart form under
// the name its options carry.
const workhorseSDK = `package gitlab

import "net/http"

var (
	routeCommits = route("projects/%s/widgets/commits")
	routeFile    = route("projects/%s/widgets/file")
	routeImport  = route("widgets/import")
)

type UploadType string

const UploadAvatar UploadType = "avatar"

type CommitWidgetsOptions struct {
	Branch *string ` + tick + `url:"branch,omitempty" json:"branch,omitempty"` + tick + `
}

type ImportWidgetsOptions struct {
	Name *string ` + tick + `url:"name,omitempty" json:"name,omitempty"` + tick + `
	File *string ` + tick + `url:"file,omitempty" json:"file,omitempty"` + tick + `
}

func (s *WidgetsService) CommitWidgets(pid any, opt *CommitWidgetsOptions, options ...RequestOptionFunc) (*Widget, *Response, error) {
	return do[*Widget](s.client, withMethod(http.MethodPost), withPath(routeCommits, ProjectID{pid}), withAPIOpts(opt))
}

func (s *WidgetsService) UploadWidgetFile(pid any, options ...RequestOptionFunc) (*Widget, *Response, error) {
	return do[*Widget](s.client, withMethod(http.MethodPost), withPath(routeFile, ProjectID{pid}), withUpload(nil, "w.bin", UploadAvatar))
}

func (s *WidgetsService) ImportWidgets(opt *ImportWidgetsOptions, options ...RequestOptionFunc) (*Widget, *Response, error) {
	return do[*Widget](s.client, withMethod(http.MethodPost), withPath(routeImport), withAPIOpts(opt))
}
`

// useWorkhorseFixtures points every seam at a tree of six routes: five
// declaring a required WorkhorseFile param and nothing else beside its path,
// reached by the five ways a request can carry, or not carry, that file, and
// one whose file is optional beside a required param of another type.
func useWorkhorseFixtures(t *testing.T) {
	t.Helper()
	useFixtures(t, false)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sdk.go"), []byte(workhorseSDK), 0o600); err != nil {
		t.Fatalf("write the stand-in: %v", err)
	}
	readRecord = func(string) (actionrequests.Record, error) {
		return actionrequests.Record{Actions: []actionrequests.RecordAction{
			{ID: "widget.commit", Requests: []actionrequests.RecordRequest{rest("POST /projects/:id/widgets/commits", []string{"Widgets.CommitWidgets"})}},
			{ID: "widget.file", Requests: []actionrequests.RecordRequest{rest("POST /projects/:id/widgets/file", []string{"Widgets.UploadWidgetFile"})}},
			{ID: "widget.import", Requests: []actionrequests.RecordRequest{rest("POST /widgets/import", []string{"Widgets.ImportWidgets"})}},
			{ID: "widget.state", Requests: []actionrequests.RecordRequest{rest("PUT /projects/:id/widgets/state", nil, "widgets.putState")}},
			{ID: "widget.attach", Requests: []actionrequests.RecordRequest{rest("POST /projects/:id/widgets/attach", nil, "widgets.attach")}},
			{ID: "widget.plain", Requests: []actionrequests.RecordRequest{rest("POST /projects/:id/widgets/plain", []string{"Widgets.CommitWidgets"})}},
		}}, nil
	}
	file := apilive.Param{Required: true, Type: apilive.WorkhorseFile}
	readLive = func(string) (apilive.Document, error) {
		route := func(method, path string) apilive.Route {
			return apilive.Route{Method: method, Path: apilive.EndpointPrefix + path, Params: map[string]apilive.Param{"id": {}, "file": file}}
		}
		return apilive.Document{Routes: []apilive.Route{
			route("POST", "/projects/:id/widgets/commits"),
			route("POST", "/projects/:id/widgets/file"),
			{Method: "POST", Path: apilive.EndpointPrefix + "/widgets/import", Params: map[string]apilive.Param{"file": file}},
			route("PUT", "/projects/:id/widgets/state"),
			route("POST", "/projects/:id/widgets/attach"),
			{Method: "POST", Path: apilive.EndpointPrefix + "/projects/:id/widgets/plain", Params: map[string]apilive.Param{
				"id": {}, "file": {Type: apilive.WorkhorseFile}, "title": {Required: true, Type: "String"},
			}},
		}}, nil
	}
	readInventory = func(string) (requestinventory.Inventory, error) { return requestinventory.Inventory{}, nil }
	toolRequests = func(string) (sdk.ToolRequests, error) {
		return sdk.ToolRequests{ClientGoDir: dir, Raw: []sdk.RawRequest{
			{Site: "widgets.putState", Constructor: "NewRequest", Verb: "PUT"},
			{Site: "widgets.attach", Constructor: "UploadRequest", Verb: "POST", UploadField: "attachment"},
		}}, nil
	}
	declarations = func() []paramDeclaration {
		return []paramDeclaration{{Route: "POST /widgets/import", Param: "file", Category: categoryDeclaredNotApplied, Reason: "the stand-in's"}}
	}
}

// TestRun_ARequiredFileNoFormCarries_IsTheBodyWorkhorseRewrote is the planted
// defect of #1688 (P13): repository.commit_create's file, which the record
// declares as the one param of POST /projects/:id/repository/commits beside
// the project, used to be reported as a param client-go cannot send. A
// required WorkhorseFile param on a request built with no multipart form,
// through client-go or by hand, that no option struct models, reaches GitLab
// only as the file Workhorse writes the request's body to, and is covered as
// that body. A form that carries its file under another name, through
// client-go or by hand, is still a finding, and so is a file client-go's
// options model (its group import writes its own multipart form under that
// name), which an input can offer today and which fails the gate unless a
// declaration answers it, as the fixture's does, and so are an optional file
// and a required param of another type on a request with no form.
func TestRun_ARequiredFileNoFormCarries_IsTheBodyWorkhorseRewrote(t *testing.T) {
	useWorkhorseFixtures(t)
	content, clean, err := Run("root", Options{})
	if err != nil || clean {
		t.Fatalf("Run = clean %t, error %v; want the gate to fail on the unmodeled findings no declaration answers", clean, err)
	}
	report := decode(t, content)
	wantVerdicts := []string{
		"POST /projects/:id/widgets/attach file unmodeled",
		"POST /projects/:id/widgets/file file unmodeled",
		"POST /projects/:id/widgets/plain file unmodeled",
		"POST /projects/:id/widgets/plain title unmodeled",
		"POST /widgets/import file not_offered declared-not-applied",
	}
	if got := verdicts(report); !slices.Equal(got, wantVerdicts) {
		t.Errorf("verdicts =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(wantVerdicts, "\n"))
	}
	wantBodies := []string{"POST /projects/:id/widgets/commits file", "PUT /projects/:id/widgets/state file"}
	if !slices.Equal(report.WorkhorseBodies, wantBodies) || report.Summary.WorkhorseBodies != 2 || report.Summary.Covered != 2 {
		t.Errorf("bodies = %v, summary %+v; want %v covered", report.WorkhorseBodies, report.Summary, wantBodies)
	}
	content, _, err = Run("root", Options{GapsOnly: true})
	if err != nil {
		t.Fatalf("Run -gaps-only: %v", err)
	}
	if gaps := decode(t, content); gaps.WorkhorseBodies != nil || gaps.Summary != report.Summary {
		t.Errorf("-gaps-only = bodies %v, summary %+v; want the list dropped and the summary %+v", gaps.WorkhorseBodies, gaps.Summary, report.Summary)
	}
}

// TestRecordedByRoute_TwoPackagesRecordingOneRoute_KeepEachOthersParams
// verifies a route two inventory rows record, as two packages that drove it
// leave it, carries the params of both rather than those of the last.
func TestRecordedByRoute_TwoPackagesRecordingOneRoute_KeepEachOthersParams(t *testing.T) {
	index := apilive.NewRouteIndex([]apilive.Route{{Method: "GET", Path: apilive.EndpointPrefix + "/widgets"}})
	got := recordedByRoute([]requestinventory.Row{
		{Kind: requestinventory.KindREST, Method: "GET", Path: "/widgets", Query: []string{"page"}},
		{Kind: requestinventory.KindREST, Method: "GET", Path: "/widgets", Body: []string{"title"}},
	}, index)
	if want := []string{"page", "title"}; !slices.Equal(sortedKeys(got["GET /widgets"]), want) {
		t.Errorf("recorded = %v, want the params of both rows, %v", got, want)
	}
}

// TestRecordedByRoute_AFormatSuffix_IsTheRouteSentItsFormat verifies a
// recorded path whose last segment carries a suffix no route spells, as
// client-go's StreamArchive sends GET .../repository/archive.zip, is joined to
// the route Grape mounts with its optional (.:format), with format recorded
// beside the query, and that a path a route spells as it is, a placeholder's
// extension, a trailing dot and a path no route spells either way are not. A
// placeholder or a splat with an extension is the route that spells that
// extension or none: read as a format suffix, it would be placed on the route
// of another extension.
func TestRecordedByRoute_AFormatSuffix_IsTheRouteSentItsFormat(t *testing.T) {
	index := apilive.NewRouteIndex([]apilive.Route{
		{Method: "GET", Path: apilive.EndpointPrefix + "/projects/:id/packages/go/@v/:module_version.mod"},
		{Method: "GET", Path: apilive.EndpointPrefix + "/projects/:id/repository/archive"},
		{Method: "GET", Path: apilive.EndpointPrefix + "/projects/:id/repository/files/:file_path"},
		{Method: "GET", Path: apilive.EndpointPrefix + "/widgets/latest.json"},
	})
	cases := []struct {
		name, path string
		route      string
		want       []string
	}{
		{name: "zip", path: "/projects/:project_id/repository/archive.zip", route: "GET /projects/:id/repository/archive", want: []string{"format", "sha"}},
		{name: "tar.gz", path: "/projects/:project_id/repository/archive.tar.gz", route: "GET /projects/:id/repository/archive", want: []string{"format", "sha"}},
		{name: "placeholder", path: "/projects/:project_id/repository/files/README.md", route: "GET /projects/:id/repository/files/:file_path", want: []string{"sha"}},
		{name: "spelled", path: "/widgets/latest.json", route: "GET /widgets/latest.json", want: []string{"sha"}},
		{name: "trailing dot", path: "/projects/:project_id/repository/archive.", route: ""},
		{name: "unknown", path: "/projects/:project_id/repository/blame.zip", route: ""},
		{name: "placeholder with its extension", path: "/projects/:project_id/packages/go/@v/:version.mod", route: "GET /projects/:id/packages/go/@v/:module_version.mod", want: []string{"sha"}},
		{name: "placeholder with another extension", path: "/projects/:project_id/packages/go/@v/:version.zip", route: ""},
		{name: "splat with another extension", path: "/projects/:project_id/packages/go/@v/*version.zip", route: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := recordedByRoute([]requestinventory.Row{{Kind: requestinventory.KindREST, Method: "GET", Path: tc.path, Query: []string{"sha"}}}, index)
			if tc.route == "" {
				if len(got) != 0 {
					t.Errorf("recorded = %v, want the path joined to no route", got)
				}
				return
			}
			if keys := sortedKeys(got[tc.route]); !slices.Equal(keys, tc.want) || len(got) != 1 {
				t.Errorf("recorded = %v, want %s carrying %v", got, tc.route, tc.want)
			}
		})
	}
}

// TestRecordedByRoute_ARouteMatchSegmentBySegmentMisses_IsStillPlaced
// verifies the two recorded paths no spelling of the route's own length
// meets literally: an OData function whose parentheses the record escapes for
// Grape, and a splat a package name with a slash fills, which R-PATH and
// R-GRANT place across more than one segment. A path no route meets records
// nothing.
func TestRecordedByRoute_ARouteMatchSegmentBySegmentMisses_IsStillPlaced(t *testing.T) {
	index := apilive.NewRouteIndex([]apilive.Route{
		{Method: "GET", Path: apilive.EndpointPrefix + `/projects/:project_id/packages/nuget/v2/FindPackagesById\(\)`},
		{Method: "GET", Path: apilive.EndpointPrefix + "/projects/:id/packages/composer/archives/*package_name"},
	})
	got := recordedByRoute([]requestinventory.Row{
		{Kind: requestinventory.KindREST, Method: "GET", Path: "/projects/:project_id/packages/nuget/v2/FindPackagesById()", Query: []string{"id"}},
		{Kind: requestinventory.KindREST, Method: "get", Path: "/projects/:project_id/packages/composer/archives/vendor/pkg.zip", Query: []string{"sha"}},
		{Kind: requestinventory.KindREST, Method: "GET", Path: "/projects/:project_id/widgets", Query: []string{"page"}},
	}, index)
	want := map[string][]string{
		`GET /projects/:project_id/packages/nuget/v2/FindPackagesById\(\)`: {"id"},
		"GET /projects/:id/packages/composer/archives/*package_name":       {"sha"},
	}
	placed := map[string][]string{}
	for route, params := range got {
		placed[route] = sortedKeys(params)
	}
	if !maps.EqualFunc(placed, want, slices.Equal[[]string]) {
		t.Errorf("recorded = %v, want %v", placed, want)
	}
}

// TestRecordedByRoute_AJSONBodysMembers_AreRecordedUnderTheRecordsNames
// verifies the members a JSON body nested under its top-level fields count as
// params the route was sent, a list's `[]` dropped the way the record spells a
// member of an Array[JSON] param, beside the query and the top-level fields.
func TestRecordedByRoute_AJSONBodysMembers_AreRecordedUnderTheRecordsNames(t *testing.T) {
	index := apilive.NewRouteIndex([]apilive.Route{
		{Method: "POST", Path: apilive.EndpointPrefix + "/groups/:id/security/policy_store"},
	})
	got := recordedByRoute([]requestinventory.Row{{
		Kind: requestinventory.KindREST, Method: "POST", Path: "/groups/:group_id/security/policy_store",
		Query: []string{"dry_run"}, Body: []string{"actions", "name"},
		Members: []string{"actions[][type]", "policy_scope[projects][including]"},
	}}, index)
	want := []string{"actions", "actions[type]", "dry_run", "name", "policy_scope[projects][including]"}
	if keys := sortedKeys(got["POST /groups/:id/security/policy_store"]); !slices.Equal(keys, want) {
		t.Errorf("recorded = %v, want %v", keys, want)
	}
}

// TestRun_AParamAnInputCouldOfferAndNoneDoes_FailsTheGate is step 1 of issue
// 1599: a not_offered finding no declaration answers fails the gate, since an
// input can offer that param today. In the "v3.38.0" state the stand-in's
// list options model merged_after and no input offers it, and without the
// upstream declaration, which is stale there, that finding is the only thing
// wrong with the tree. In the "v3.30.0" state the declaration answering the
// avatar the create's options model is dropped. Each run fails, with the one
// undeclared not_offered finding among the unmodeled, offered but unrecorded
// and unjudged findings the stand-in reports beside it.
func TestRun_AParamAnInputCouldOfferAndNoneDoes_FailsTheGate(t *testing.T) {
	cases := []struct {
		name              string
		modelsMergedAfter bool
		dropped           string
		want              string
	}{
		{"a param client-go starts to model", true, "merged_after", "GET /projects/:id/widgets merged_after not_offered"},
		{"an option no input offers", false, "avatar", "POST /projects/:id/widgets avatar not_offered"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			useFixtures(t, tc.modelsMergedAfter)
			declarations = func() []paramDeclaration {
				return slices.DeleteFunc(fixtureDeclarations(), func(d paramDeclaration) bool { return d.Param == tc.dropped })
			}
			content, clean, err := Run("root", Options{GapsOnly: true})
			if err != nil || clean {
				t.Fatalf("Run = clean %t, error %v; want the gate to fail on the undeclared not_offered finding", clean, err)
			}
			report := decode(t, content)
			if !slices.Contains(verdicts(report), tc.want) {
				t.Errorf("verdicts = %v, want %q among them", verdicts(report), tc.want)
			}
			if report.Summary.NotOffered != 1 || len(report.Stale) != 0 {
				t.Errorf("not_offered = %d, stale = %v; want the one finding and no stale declaration", report.Summary.NotOffered, report.Stale)
			}
			if report.Summary.Unmodeled == 0 || report.Summary.OfferedUnrecorded == 0 || report.Summary.Unjudged == 0 {
				t.Errorf("summary = %+v, want the other classes reported beside it", report.Summary)
			}
		})
	}
}

// TestSummary_Clean_FailsOnAStaleDeclarationOrAnUndeclaredFindingOfAnyClass
// holds the gate's verdict to each of its six conditions alone, one class or
// the stale declarations per case, and to the counts it does not gate on.
func TestSummary_Clean_FailsOnAStaleDeclarationOrAnUndeclaredFindingOfAnyClass(t *testing.T) {
	cases := []struct {
		name    string
		summary Summary
		want    bool
	}{
		{"nothing", Summary{}, true},
		{"declared findings and the counts beside them alone", Summary{Declared: 6, Routes: 2, Params: 9, Covered: 3, WorkhorseBodies: 1, UnreadRequests: 4}, true},
		{"a stale declaration", Summary{Stale: 1}, false},
		{"an unmodeled finding", Summary{Unmodeled: 1}, false},
		{"a not_offered finding", Summary{NotOffered: 1}, false},
		{"an offered_unrecorded finding", Summary{OfferedUnrecorded: 1}, false},
		{"an unjudged finding", Summary{Unjudged: 1}, false},
		{"a param of a route answered over GraphQL", Summary{GraphQLNotOffered: 1}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.summary.clean(); got != tc.want {
				t.Errorf("clean(%+v) = %t, want %t", tc.summary, got, tc.want)
			}
		})
	}
}

// TestRun_AnInputThatCannotBeRead_StopsTheRunNamingIt verifies each input's
// failure surfaces with what failed, and that a report that cannot be
// encoded is an error rather than an empty file.
func TestRun_AnInputThatCannotBeRead_StopsTheRunNamingIt(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name    string
		arrange func(t *testing.T)
		wantErr string
	}{
		{name: "record", arrange: func(*testing.T) {
			readRecord = func(string) (actionrequests.Record, error) { return actionrequests.Record{}, boom }
		}, wantErr: "boom"},
		{name: "live", arrange: func(*testing.T) {
			readLive = func(string) (apilive.Document, error) { return apilive.Document{}, boom }
		}, wantErr: "read the live record: boom"},
		{name: "inventory", arrange: func(*testing.T) {
			readInventory = func(string) (requestinventory.Inventory, error) { return requestinventory.Inventory{}, boom }
		}, wantErr: "read the request inventory: boom"},
		{name: "catalog", arrange: func(*testing.T) {
			inputSchemas = func() (map[string]map[string]any, error) { return nil, boom }
		}, wantErr: "build the action catalog: boom"},
		{name: "raw requests", arrange: func(*testing.T) {
			toolRequests = func(string) (sdk.ToolRequests, error) { return sdk.ToolRequests{}, boom }
		}, wantErr: "walk the requests of the tool packages: boom"},
		{name: "routes over GraphQL", arrange: func(*testing.T) {
			graphqlCovers = func(string) ([]routes.Cover, error) { return nil, boom }
		}, wantErr: "classify the routes: boom"},
		{name: "GraphQL schema", arrange: func(*testing.T) {
			releaseSchema = func() (*ast.Schema, error) { return nil, boom }
		}, wantErr: "read the GraphQL schema: boom"},
		{name: "marshal", arrange: func(t *testing.T) {
			t.Helper()
			original := marshalIndent
			t.Cleanup(func() { marshalIndent = original })
			marshalIndent = func(any, string, string) ([]byte, error) { return nil, boom }
		}, wantErr: "marshal report: boom"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			useFixtures(t, false)
			testCase.arrange(t)
			content, clean, err := Run("root", Options{})
			if err == nil || !strings.Contains(err.Error(), testCase.wantErr) || clean || content != nil {
				t.Errorf("Run = %q, clean %t, error %v; want no report and an error containing %q", content, clean, err, testCase.wantErr)
			}
		})
	}
}

// TestDefaultReaders_ReadWhereTheRepositoryKeepsThem verifies the readers
// the seams default to look under the root they are given, so a root without
// the files is an error naming what is missing, and that the catalog the
// default schema reader builds holds an input schema for its actions.
func TestDefaultReaders_ReadWhereTheRepositoryKeepsThem(t *testing.T) {
	if _, err := readLive(t.TempDir()); err == nil || !strings.Contains(err.Error(), apilive.FileName) {
		t.Errorf("readLive of an empty root = %v, want an error naming %s", err, apilive.FileName)
	}
	schemas, err := catalogSchemas()
	if err != nil {
		t.Fatalf("catalogSchemas: %v", err)
	}
	if properties := schemaProperties(schemas["merge_request.list"]); properties["project_id"] == nil {
		t.Errorf("merge_request.list schema properties = %v, want project_id among them", properties)
	}
}

// TestCatalogSchemas_ACatalogThatWillNotBuild_IsAnError verifies a failure
// to build the catalog is returned rather than read as no schema.
func TestCatalogSchemas_ACatalogThatWillNotBuild_IsAnError(t *testing.T) {
	original := catalogs
	t.Cleanup(func() { catalogs = original })
	catalogs = func() ([]*actioncatalog.Catalog, error) { return nil, errors.New("boom") }
	if schemas, err := catalogSchemas(); err == nil || schemas != nil {
		t.Errorf("catalogSchemas = %v, %v; want the error", schemas, err)
	}
}

// repositoryReport runs the scope on the repository's own tree.
func repositoryReport(t *testing.T) Report {
	t.Helper()
	freshness.SkipIfDeferred(t)
	root, err := cmdutil.RepositoryRoot(".")
	if err != nil {
		t.Fatalf("find the repository root: %v", err)
	}
	content, clean, err := Run(root, Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	report := decode(t, content)
	if !clean {
		var findings []string
		for _, finding := range report.Findings {
			findings = append(findings, finding.Route+" "+finding.Param+" "+finding.Class)
		}
		for _, finding := range report.OverGraphQL.Findings {
			findings = append(findings, finding.Route+" "+finding.Param+" offered by no input of "+strings.Join(finding.Actions, ", "))
		}
		t.Fatalf("findings no declaration answers: %v; stale param declarations: %v", findings, report.Stale)
	}
	return report
}

// TestRun_Repository_GateIsGreen runs the gate on the repository's own
// request record, live record, inventory and catalog, which is what make
// audit-1to1-params does: every param of a reached route is carried by a
// recorded request or answered by a declaration, and no declaration answers
// nothing. It reads the committed request record, so a stacked layer that
// defers that record's refresh skips it.
func TestRun_Repository_GateIsGreen(t *testing.T) {
	report := repositoryReport(t)
	if len(report.Findings) != 0 {
		t.Errorf("findings = %v, want every finding answered by a declaration", report.Findings)
	}
	if report.Summary.Routes == 0 || report.Summary.Params == 0 || report.Summary.Declared == 0 {
		t.Errorf("summary = %+v, want the tree's routes judged and its declarations used", report.Summary)
	}
}

// TestRun_Repository_ReportsTheParamsClientGoV3440CannotSendOrNoInputOffers
// fixes the cases R-PARAM was built to see on the pinned client-go. It is
// sensitive to the version on purpose: each bump of client-go changes it, and
// that change is the evidence the scope was run again.
//
// On v3.30.0 the four merge request lists (the global one, the project's, the
// group's and a deployment's) took source_project_id and the filters GitLab
// 19.5 added, which no option struct modeled. From v3.40.3 client-go models
// twelve of them on every list, the deployment filters and environment on the
// three ListMergeRequestsOptions and ListGroupMergeRequestsOptions serve, in
// on the project's, and source_project_id on the group's alone, and
// source_project_id stays unmodeled on the other three, which send it beside
// their options and wait for client-go. So does it model a
// project edit's three duo_* flags (v3.36.0), a registry repository read's
// size, the service account's external flag, the twenty-one plan limits
// beside the package file sizes, and the three other list types a group
// board's list takes (v3.39.0). Each of those, and the project and group
// hooks' url_variables, which the add and edit options model from v3.38.0, is
// offered now, and covered, since the request inventory generated at the
// v3.44.0 pin records the tests that send it. So are the project lists'
// topic_id, updated_after and updated_before, which ListProjectsOptions
// models from v3.44.0, and the application settings'
// search_rate_limit_allowlist_raw, which UpdateSettingsOptions models from
// the same release, is answered by the declaration of the settings route's
// map input. The system hooks' url_variables and custom_headers, which no
// option struct models, are sent ahead of client-go: covered, and held in the
// report's waits until client-go models them. Still unmodeled are every
// issues_statistics route's and the group epic list's not[author_id], which
// lots L06 and L12 of issue 1599 declare upstream under the not container; a
// release read's include_html_description, which
// GetRelease, taking no options, cannot send and the redirect
// release.get_latest follows to the route does not either, declared
// upstream; and a protected environment's approval rule id, nested under the
// approval_rules the inventory records, which EnvironmentApprovalRuleOptions
// does not model, declared as one the create does not apply. The four duo
// flags a create drops are declared.
//
// The custom header keys of a project hook are carried by the option structs
// client-go's add and edit take, and covered by the recorded custom_headers.
// The delivery settings of a project and a group hook, which none of those
// structs models, are sent ahead of client-go like the system hooks' two
// params. A request a handler builds itself is read through the struct it
// sends as well: the remote project import reports the override_params keys
// GitLab drops with ImportFileOptions as their struct.
func TestRun_Repository_ReportsTheParamsClientGoV3440CannotSendOrNoInputOffers(t *testing.T) {
	report := repositoryReport(t)
	reported := map[string]Finding{}
	for _, finding := range slices.Concat(report.Findings, report.Declared) {
		reported[finding.Route+" "+finding.Param] = finding
		for _, child := range finding.Children {
			reported[finding.Route+" "+child] = finding
		}
	}
	for _, tc := range witnessCases() {
		t.Run(tc.route+" "+tc.param, func(t *testing.T) {
			finding, found := reported[tc.route+" "+tc.param]
			waits := slices.ContainsFunc(report.Waits, func(wait Wait) bool { return wait.Route == tc.route && wait.Param == tc.param })
			if waits != (tc.class == witnessAwaited) {
				t.Errorf("%s %s stands among the waits: %t, want class %s", tc.route, tc.param, waits, tc.class)
			}
			if tc.class == witnessCovered || tc.class == witnessAwaited {
				if found {
					t.Errorf("%s %s = %+v, want it covered by a recorded request", tc.route, tc.param, finding)
				}
				return
			}
			if !found || finding.Class != tc.class || finding.Category != tc.category {
				t.Errorf("%s %s = %+v (found %t), want class %s category %q", tc.route, tc.param, finding, found, tc.class, tc.category)
			}
		})
	}
	checkProjectHookHeaders(t, reported)
	t.Run("a raw request is read through the struct it sends", func(t *testing.T) {
		const dropped = "POST /projects/remote-import override_params[duo_sast_fp_detection_enabled]"
		if finding := reported[dropped]; !slices.Contains(finding.OptionTypes, "ImportFileOptions") {
			t.Errorf("%s option types = %v, want the ImportFileOptions the raw request sends", dropped, finding.OptionTypes)
		}
	})
}

// TestRun_Repository_OffersOrDeclaresTheParamsNoInputOfferedOnV3300 holds
// the 71 findings not_offered on 9 routes the scope reported on v3.30.0
// before the layer that answered them: params an option struct the action
// already hands client-go models and no input offered. Each is answered now.
// The avatar of seven create and edit actions and 39 of the 61
// override_params keys of the file import are offered, and answered by no
// declaration. The three list flags of a deployment's merge requests, which
// the route takes and never reads, and the other 22 import keys, which the
// import's tree restorer drops or cannot assign, are declared
// declared-not-applied on a param client-go models and no input offers, and
// so is lfs_enabled, which the import input offered before them.
//
// It pins those cases and no more: a param client-go starts modeling in a
// bump is reported as not_offered, which fails the gate until an input offers
// it or a declaration answers it, and the bump updates this list as it does
// every witness's.
func TestRun_Repository_OffersOrDeclaresTheParamsNoInputOfferedOnV3300(t *testing.T) {
	report := repositoryReport(t)
	reported := map[string]Finding{}
	for _, finding := range slices.Concat(report.Findings, report.Declared) {
		reported[finding.Route+" "+finding.Param] = finding
	}
	offered, declared := notOfferedOnV3300()
	for _, tc := range offered {
		t.Run(tc.route+" "+tc.param+" is offered", func(t *testing.T) {
			if finding, found := reported[tc.route+" "+tc.param]; found && (!finding.Offered || finding.Category != "") {
				t.Errorf("%s %s = %+v, want it offered and answered by no declaration", tc.route, tc.param, finding)
			}
		})
	}
	for _, tc := range declared {
		t.Run(tc.route+" "+tc.param+" is declared", func(t *testing.T) {
			if finding := reported[tc.route+" "+tc.param]; finding.Category != categoryDeclaredNotApplied || !finding.SDKModels || finding.Offered {
				t.Errorf("%s %s = %+v, want the modeled param declared %s and offered by no input", tc.route, tc.param, finding, categoryDeclaredNotApplied)
			}
		})
	}
}

// TestRun_Repository_DeclaresTheChecksumFiltersNoProjectListReads holds the
// two checksum filters of the project lists to a declaration. Every route
// that takes the project list filters declares repository_checksum_failed and
// wiki_checksum_failed, ListProjectsOptions models both, and GitLab reads
// neither: a list asked for the failed checksums answered every project, so
// the inputs no longer offer them. That makes each a param an option struct
// models and no input offers, which the scope reports not_offered unless a
// declaration says why, so they are declared declared-not-applied on the
// four lists the scope reaches them on.
func TestRun_Repository_DeclaresTheChecksumFiltersNoProjectListReads(t *testing.T) {
	report := repositoryReport(t)
	reported := map[string]Finding{}
	for _, finding := range slices.Concat(report.Findings, report.Declared) {
		reported[finding.Route+" "+finding.Param] = finding
	}
	for _, route := range []string{
		"GET /projects", "GET /projects/:id/forks", "GET /users/:user_id/projects", "GET /users/:user_id/starred_projects",
	} {
		for _, param := range []string{"repository_checksum_failed", "wiki_checksum_failed"} {
			t.Run(route+" "+param, func(t *testing.T) {
				if finding := reported[route+" "+param]; finding.Category != categoryDeclaredNotApplied || !finding.SDKModels || finding.Offered {
					t.Errorf("%s %s = %+v, want the modeled param declared %s and offered by no input", route, param, finding, categoryDeclaredNotApplied)
				}
			})
		}
	}
}

// routeParam is one param of one route.
type routeParam struct{ route, param string }

// notOfferedOnV3300 are the params the scope reported not_offered on
// v3.30.0 before they were answered, split into the ones an input offers now
// and the ones declared declared-not-applied, lfs_enabled among the latter.
func notOfferedOnV3300() (offered, declared []routeParam) {
	for _, route := range []string{
		"POST /groups", "POST /projects", "POST /projects/user/:user_id",
		"POST /topics", "PUT /topics/:id", "POST /users", "PUT /users/:id",
	} {
		offered = append(offered, routeParam{route, "avatar"})
	}
	const imports = "POST /projects/import"
	for _, key := range []string{
		"allow_merge_on_skipped_pipeline", "analytics_access_level", "approvals_before_merge",
		"auto_cancel_pending_pipelines", "auto_devops_deploy_strategy", "auto_devops_enabled",
		"autoclose_referenced_issues", "build_git_strategy", "build_timeout", "container_registry_enabled",
		"environments_access_level", "external_authorization_classification_label", "feature_flags_access_level",
		"forking_access_level", "infrastructure_access_level", "issues_enabled", "merge_commit_template",
		"merge_requests_enabled", "model_experiments_access_level", "model_registry_access_level",
		"monitor_access_level", "only_allow_merge_if_all_discussions_are_resolved",
		"only_allow_merge_if_pipeline_succeeds", "package_registry_access_level", "pages_access_level",
		"printing_merge_request_link_enabled", "public_builds", "releases_access_level",
		"remove_source_branch_after_merge", "repository_access_level", "requirements_access_level",
		"resolve_outdated_diff_discussions", "security_and_compliance_access_level", "service_desk_enabled",
		"snippets_enabled", "squash_commit_template", "squash_option", "suggestion_commit_message", "wiki_enabled",
	} {
		offered = append(offered, routeParam{imports, "override_params[" + key + "]"})
	}
	for _, key := range []string{
		"ci_config_path", "cicd_catalog_enabled", "container_expiration_policy_attributes", "emails_disabled",
		"emails_enabled", "enforce_auth_checks_on_uploads", "group_runners_enabled", "issue_branch_template",
		"jobs_enabled", "lfs_enabled", "merge_request_title_regex", "merge_request_title_regex_description",
		"mirror", "mirror_trigger_builds", "mr_default_title_template",
		"only_allow_merge_if_all_status_checks_passed", "packages_enabled", "public_jobs", "repository_storage",
		"resource_group_default_process_mode", "show_default_award_emojis", "tag_list", "topics",
	} {
		declared = append(declared, routeParam{imports, "override_params[" + key + "]"})
	}
	for _, flag := range []string{"view", "with_labels_details", "with_merge_status_recheck"} {
		declared = append(declared, routeParam{"GET /projects/:id/deployments/:deployment_id/merge_requests", flag})
	}
	return offered, declared
}

// witnessCase is one param the witness test expects reported, with its class
// and, when a declaration answers it, its category, or covered or awaited.
type witnessCase struct{ route, param, class, category string }

const (
	// witnessCovered is the class of a witness case the scope reports nothing
	// for: a recorded request carries the param, so it is covered rather than
	// a finding.
	witnessCovered = "covered"
	// witnessAwaited is the class of one covered the same way by a request
	// that carries it ahead of client-go, so it stands among the report's
	// waits as well.
	witnessAwaited = "awaited"
)

// witnessCases are the params the witness test expects on v3.56.1, with the
// request inventory generated at that pin.
func witnessCases() []witnessCase {
	type want = witnessCase
	var cases []want
	everyList := []string{
		"assignee_username", "merge_user_id", "merge_user_username", "merged_after", "merged_before",
		"not[assignee_id]", "not[assignee_username]", "not[author_id]", "not[milestone]", "not[my_reaction_emoji]",
		"not[reviewer_id]", "not[reviewer_username]",
	}
	deployments := []string{"deployed_after", "deployed_before", "environment"}
	for route, params := range map[string][]string{
		"GET /merge_requests":                                         slices.Concat(everyList, deployments),
		"GET /projects/:id/merge_requests":                            slices.Concat(everyList, []string{"in"}),
		"GET /groups/:id/merge_requests":                              slices.Concat(everyList, deployments, []string{"source_project_id"}),
		"GET /projects/:id/deployments/:deployment_id/merge_requests": slices.Concat(everyList, deployments),
		"PUT /projects/:id":                                           {"duo_sast_fp_detection_enabled", "duo_sast_vr_workflow_enabled", "duo_secret_detection_fp_enabled"},
		"PUT /application/plan_limits": {
			"cargo_max_file_size", "ci_active_jobs", "ci_instance_level_variables", "ci_needs_size_limit",
			"ci_pipeline_schedules", "ci_pipeline_size", "ci_project_subscriptions", "ci_registered_group_runners",
			"ci_registered_project_runners", "dotenv_size", "dotenv_variables", "enforcement_limit",
			"max_pipelines_per_merge_train", "notification_limit", "pipeline_hierarchy_size",
			"service_desk_outbound_emails_per_day", "service_desk_outbound_emails_per_hour", "storage_size_limit",
			"web_hook_calls", "web_hook_calls_low", "web_hook_calls_mid",
		},
		"GET /registry/repositories/:id":          {"size"},
		"POST /service_accounts":                  {"external"},
		"PATCH /service_accounts/:user_id":        {"external"},
		"POST /groups/:id/boards/:board_id/lists": {"assignee_id", "iteration_id", "milestone_id", "status_id"},
	} {
		for _, param := range params {
			cases = append(cases, want{route, param, witnessCovered, ""})
		}
	}
	for _, route := range []string{"GET /projects", "GET /projects/:id/forks", "GET /users/:user_id/projects", "GET /users/:user_id/starred_projects"} {
		for _, param := range []string{"topic_id", "updated_after", "updated_before"} {
			cases = append(cases, want{route, param, witnessCovered, ""})
		}
	}
	cases = append(cases, want{"PUT /application/settings", "search_rate_limit_allowlist_raw", ClassNotOffered, categoryMapInput})
	for _, route := range []string{"GET /merge_requests", "GET /projects/:id/merge_requests", "GET /projects/:id/deployments/:deployment_id/merge_requests"} {
		cases = append(cases, want{route, "source_project_id", witnessAwaited, ""})
	}
	for _, route := range []string{"POST /hooks", "PUT /hooks/:hook_id"} {
		cases = append(cases, want{route, "url_variables", witnessAwaited, ""}, want{route, "custom_headers", witnessAwaited, ""})
	}
	for _, route := range []string{"POST /projects/:id/hooks", "PUT /projects/:id/hooks/:hook_id", "POST /groups/:id/hooks", "PUT /groups/:id/hooks/:hook_id"} {
		cases = append(cases, want{route, "url_variables", witnessCovered, ""})
		for _, param := range []string{"duo_flow_callback_enabled", "log_failed_deliveries", "log_successful_deliveries"} {
			cases = append(cases, want{route, param, witnessAwaited, ""})
		}
	}
	for _, route := range []string{"GET /issues_statistics", "GET /groups/:id/issues_statistics", "GET /projects/:id/issues_statistics"} {
		cases = append(cases, want{route, "not[author_id]", witnessAwaited, ""})
	}
	cases = append(cases, want{"GET /groups/:id/epics", "not[author_id]", witnessCovered, ""})
	for _, route := range []string{"POST /projects", "POST /projects/user/:user_id"} {
		for _, param := range []string{
			"duo_dependency_bump_breaking_changes_enabled", "duo_sast_fp_detection_enabled",
			"duo_sast_vr_workflow_enabled", "duo_secret_detection_fp_enabled",
		} {
			cases = append(cases, want{route, param, ClassUnmodeled, categoryDeclaredNotApplied})
		}
	}
	cases = append(cases,
		want{"GET /projects/:id/releases/:tag_name", "include_html_description", witnessAwaited, ""},
		want{"POST /projects/:id/protected_environments", "approval_rules[id]", ClassUnmodeled, categoryDeclaredNotApplied},
	)
	return cases
}

// checkProjectHookHeaders holds the custom header keys of a project hook to
// being covered: AddProjectHookOptions and EditProjectHookOptions model them,
// and the tests record an add and an edit that carry custom_headers.
func checkProjectHookHeaders(t *testing.T, reported map[string]Finding) {
	t.Helper()
	for _, route := range []string{"POST /projects/:id/hooks", "PUT /projects/:id/hooks/:hook_id"} {
		for _, param := range []string{"custom_headers", "custom_headers[key]", "custom_headers[value]"} {
			t.Run(route+" "+param+" is covered", func(t *testing.T) {
				if finding, found := reported[route+" "+param]; found {
					t.Errorf("%s %s = %+v, want it covered by the recorded custom_headers and the struct that models it", route, param, finding)
				}
			})
		}
	}
}
