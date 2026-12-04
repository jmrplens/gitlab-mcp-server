// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package routes

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/sdk"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/waits"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/actionrequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/requestinventory"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/sdkroutes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/cmdutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/freshness"
	_ "github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/serialtypecheck" // serial type-checking under -race, golang/go#81122
)

// feedMethod is where the stand-in client-go grows a method for the feed
// route, the state in which a client-protocol row over it is refused.
const feedMethod = "// FEED\n"

// standInSDK is a stand-in for client-go's root package: a list an action
// calls, a delete decided COVERED_GRAPHQL, and a list decided COVERED_GENERIC.
const standInSDK = `package gitlab

import "net/http"

var (
	routeWidgets    = route("projects/%s/widgets")
	routeWidget     = route("projects/%s/widgets/%s")
	routeWidgetFeed = route("projects/%s/widgets/%s/feed")
	routeGizmos     = route("gizmos")
)

func (s *WidgetsService) ListWidgets(pid any, options ...RequestOptionFunc) ([]*Widget, *Response, error) {
	return do[[]*Widget](s.client, withPath(routeWidgets, ProjectID{pid}))
}

func (s *WidgetsService) DeleteWidget(pid any, widget int64, options ...RequestOptionFunc) (*Response, error) {
	_, resp, err := do[none](s.client, withMethod(http.MethodDelete), withPath(routeWidget, ProjectID{pid}, widget))
	return resp, err
}

func (s *GizmosService) ListGizmos(options ...RequestOptionFunc) ([]*Gizmo, *Response, error) {
	return do[[]*Gizmo](s.client, withPath(routeGizmos))
}
` + feedMethod

// feedSource is the method the stand-in grows for the feed route.
const feedSource = `
func (s *WidgetsService) GetWidgetFeed(pid any, widget int64, options ...RequestOptionFunc) (*Widget, *Response, error) {
	return do[*Widget](s.client, withPath(routeWidgetFeed, ProjectID{pid}, widget))
}
`

// standInMethods writes the stand-in client-go, with the feed method or
// without it, and reads it the way the scope does.
func standInMethods(t *testing.T, withFeed bool) []sdkroutes.Method {
	t.Helper()
	feed := ""
	if withFeed {
		feed = feedSource
	}
	dir := t.TempDir()
	source := strings.NewReplacer(feedMethod, feed).Replace(standInSDK)
	if err := os.WriteFile(filepath.Join(dir, "sdk.go"), []byte(source), 0o600); err != nil {
		t.Fatalf("write the stand-in: %v", err)
	}
	return sdkroutes.Read(dir).Methods()
}

// liveRoute builds a route of the record, skipping the fine-grained check for
// skip when it is not empty.
func liveRoute(method, path, skip string) apilive.Route {
	route := apilive.Route{Method: method, Path: path, Summary: "summary of " + path}
	if skip != "" {
		route.Authorization = &apilive.RouteAuthorization{Skip: skip}
	}
	return route
}

// The stand-in record's routes.
const (
	widgetsRoute     = "GET /projects/:id/widgets"
	feedRoute        = "GET /projects/:id/widgets/:widget_id/feed"
	feedLatestRoute  = "GET /projects/:id/widgets/:widget_id/feed/latest"
	deleteRoute      = "DELETE /projects/:id/widgets/:widget_id"
	authorizeRoute   = "POST /projects/:id/widgets/authorize"
	scimRoute        = "GET /api/scim/:version/Users"
	slackRoute       = "PUT /projects/:id/integrations/slack"
	jiraRoute        = "PUT /projects/:id/integrations/jira"
	jiraAliasRoute   = "PUT /projects/:id/services/jira"
	shellRoute       = "GET /internal/widgets"
	internalRoute    = "GET /internal/gadgets"
	gizmosRoute      = "GET /gizmos"
	verifyRoute      = "POST /runners/verify"
	managersRoute    = "DELETE /runners/managers"
	publicRoute      = "GET /widgets/public"
	unknownSkipRoute = "GET /widgets/brand_new"
	internalPublic   = "GET /internal/public"
	flowRoute        = "GET /widgets/flow"
	mineRoute        = "GET /widgets/mine"
	integrationsList = "GET /projects/:id/integrations"
	servicesList     = "GET /projects/:id/services"
)

// standInLive is the stand-in live record: every class of route, and one
// route mounted twice.
func standInLive() apilive.Document {
	prefix := apilive.EndpointPrefix
	return apilive.Document{Routes: []apilive.Route{
		liveRoute(http.MethodGet, prefix+"/projects/:id/widgets", ""),
		liveRoute(http.MethodGet, prefix+"/projects/:id/widgets", ""),
		liveRoute(http.MethodGet, prefix+"/projects/:id/widgets/:widget_id/feed", ""),
		liveRoute(http.MethodDelete, prefix+"/projects/:id/widgets/:widget_id", ""),
		liveRoute(http.MethodPost, prefix+"/projects/:id/widgets/authorize", "workhorse_pre_authorization"),
		liveRoute(http.MethodGet, "/api/scim/:version/Users", "scim_token_auth"),
		liveRoute(http.MethodPut, prefix+"/projects/:id/integrations/slack", ""),
		liveRoute(http.MethodPut, prefix+"/projects/:id/integrations/jira", ""),
		liveRoute(http.MethodPut, prefix+"/projects/:id/services/jira", ""),
		liveRoute(http.MethodGet, prefix+"/internal/widgets", "gitlab_shell_token_auth"),
		liveRoute(http.MethodGet, prefix+"/internal/gadgets", ""),
		liveRoute(http.MethodGet, prefix+"/gizmos", ""),
		liveRoute(http.MethodPost, prefix+"/runners/verify", "runner_token_auth"),
		liveRoute(http.MethodDelete, prefix+"/runners/managers", "runner_token_auth"),
		liveRoute(http.MethodGet, prefix+"/widgets/public", "public_endpoint"),
		liveRoute(http.MethodGet, prefix+"/internal/public", "public_endpoint"),
		liveRoute(http.MethodGet, prefix+"/widgets/flow", "widget_user_auth"),
		liveRoute(http.MethodGet, prefix+"/widgets/mine", "widget_user_auth"),
		liveRoute(http.MethodGet, prefix+"/projects/:id/integrations", ""),
		liveRoute(http.MethodGet, prefix+"/projects/:id/services", ""),
	}}
}

// rest builds a REST request of the record.
func rest(route string, sdkMethods ...string) actionrequests.RecordRequest {
	return actionrequests.RecordRequest{Kind: actionrequests.KindREST, Route: route, SDKMethods: sdkMethods}
}

// standInRecord is the stand-in request record: a list through client-go, an
// integration whose slug the caller names, the integrations listed through
// their deprecated spelling, a runner verification, and a GraphQL action.
func standInRecord() actionrequests.Record {
	set := rest(slackRoute)
	set.Derived = "PUT /projects/:/integrations/:"
	return actionrequests.Record{Actions: []actionrequests.RecordAction{
		{ID: "widget.list", Requests: []actionrequests.RecordRequest{rest(widgetsRoute, "Widgets.ListWidgets")}},
		{ID: "widget.integration_set", Requests: []actionrequests.RecordRequest{set}},
		{ID: "widget.integration_list", Requests: []actionrequests.RecordRequest{rest(servicesList)}},
		{ID: "runner.verify", Requests: []actionrequests.RecordRequest{rest(verifyRoute)}},
		{ID: "widget.graphql_feed", Requests: []actionrequests.RecordRequest{{Kind: actionrequests.KindGraphQL, Operation: "query feed"}}},
	}}
}

// standInSkips is the stand-in skip table.
func standInSkips() map[string]skipReason {
	return map[string]skipReason{
		"workhorse_pre_authorization": {Category: skipWorkhorse, Reason: "Workhorse asks first"},
		"scim_token_auth":             otherCredential("an identity provider's token"),
		"gitlab_shell_token_auth":     otherCredential("GitLab Shell's token"),
		"runner_token_auth":           otherCredential("a runner's token"),
		"public_endpoint":             {Category: skipPublic, Reason: "with or without a token"},
		"widget_user_auth":            {Category: skipUserToken, Reason: "a user's token calls it"},
	}
}

// trackedFeed is a tracked row over the feed route and anything under it.
func trackedFeed() routeFamily {
	return routeFamily{
		Methods: []string{http.MethodGet}, Pattern: "/projects/*/widgets/*/feed/**", Category: categoryTracked,
		Reason: "the feed no action reads", Issue: 7, Routes: 1,
	}
}

// standInInput is the stand-in tree as the scope reads it.
func standInInput(t *testing.T) judgeInput {
	t.Helper()
	return judgeInput{
		record:   standInRecord(),
		live:     standInLive(),
		methods:  standInMethods(t, false),
		accepted: map[string]string{"Widgets.DeleteWidget": "COVERED_GRAPHQL. widget.graphql_feed", "Gizmos.ListGizmos": "COVERED_GENERIC. another route"},
		services: map[string]sdk.ServiceDeclaration{},
		catalog: map[string]bool{
			"widget.list": true, "widget.integration_set": true, "widget.integration_list": true, "runner.verify": true, "widget.graphql_feed": true,
		},
		skips:      standInSkips(),
		exceptions: map[string]skipReason{flowRoute: otherCredential("only a flow's own identity")},
		graphql:    map[string][]string{"Widgets.DeleteWidget": {"widget.graphql_feed"}},
		slugs: []slugRule{{
			Action: "widget.integration_set", Method: http.MethodPut, Pattern: "/projects/*/integrations/*", Reason: "the caller names the slug",
		}},
	}
}

// classes maps every route a report lists to its class.
func classes(report Report) map[string]string {
	out := map[string]string{}
	for _, name := range report.Reached {
		out[name] = ClassReached
	}
	for _, route := range slices.Concat(report.Findings, report.Answered) {
		out[route.Route] = route.Class
	}
	return out
}

// TestJudgeAll_TheStandInTree_ClassifiesEveryRoute holds every rule to its
// place in the order on a tree that has one route of each: the route an
// action sends, SCIM outside the API, a Workhorse authorization the skip
// table excludes, an integration slug the caller names and its deprecated
// alias, an internal route a skip excludes, one that carries no skip and one
// whose reason excludes nothing, a delete whose method is decided
// COVERED_GRAPHQL with the GraphQL action that stands for it, a list decided
// COVERED_GENERIC, which does not carry, a runner route beside one an action
// sends, a public route, two routes a user's token calls of which an
// exception takes one out, the integrations list an action reaches only
// through its deprecated spelling, and the feed nothing answers. The route
// mounted twice counts once.
func TestJudgeAll_TheStandInTree_ClassifiesEveryRoute(t *testing.T) {
	report := judgeAll(standInInput(t))
	want := map[string]string{
		widgetsRoute:     ClassReached,
		slackRoute:       ClassReached,
		verifyRoute:      ClassReached,
		servicesList:     ClassReached,
		scimRoute:        ClassOutsideAPI,
		authorizeRoute:   ClassSkip,
		shellRoute:       ClassSkip,
		flowRoute:        ClassSkip,
		jiraRoute:        ClassSlugFromInput,
		jiraAliasRoute:   ClassDeprecatedAlias,
		internalRoute:    ClassInternalUnskipped,
		internalPublic:   ClassInternalNotExcluded,
		deleteRoute:      ClassInherited,
		gizmosRoute:      ClassUnanswered,
		managersRoute:    ClassUnanswered,
		publicRoute:      ClassUnanswered,
		mineRoute:        ClassUnanswered,
		integrationsList: ClassUnanswered,
		feedRoute:        ClassUnanswered,
	}
	got := classes(report)
	for route, class := range want {
		t.Run(route, func(t *testing.T) {
			if got[route] != class {
				t.Errorf("%s is %q, want %q", route, got[route], class)
			}
		})
	}
	if len(got) != len(want) {
		t.Errorf("the report lists %d routes, want %d: %v", len(got), len(want), got)
	}
	wantSummary := Summary{
		Mounted: 20, Routes: 19, Reached: 4, OutsideAPI: 1, Skipped: 3, SlugFromInput: 1, DeprecatedAlias: 1,
		Inherited: 1, Unanswered: 6, InternalUnskipped: 1, InternalNotExcluded: 1,
		SkipReasonsReached: []string{"runner_token_auth"},
	}
	if !summariesEqual(report.Summary, wantSummary) {
		t.Errorf("summary = %+v, want %+v", report.Summary, wantSummary)
	}
	if len(report.Stale) != 0 || report.Summary.clean() {
		t.Errorf("stale = %v, clean %t; want no declaration stale and the gate failing on the findings", report.Stale, report.Summary.clean())
	}
	checkStandInDetails(t, report)
}

// TestSummary_Clean_PassesOnlyWithoutAFindingOrAStaleDeclaration verifies
// the gate: a route left a finding of any class fails it, and so does a
// declaration that no longer describes the tree, while the routes a rule, an
// inherited decision or a family row answers do not.
func TestSummary_Clean_PassesOnlyWithoutAFindingOrAStaleDeclaration(t *testing.T) {
	cases := map[string]struct {
		summary Summary
		want    bool
	}{
		"every route answered": {
			summary: Summary{Routes: 8, Reached: 1, OutsideAPI: 1, Skipped: 1, SlugFromInput: 1, DeprecatedAlias: 1, Inherited: 1, Declared: 2, Families: 1},
			want:    true,
		},
		"a stale declaration":              {summary: Summary{Stale: 1}},
		"an unanswered route":              {summary: Summary{Unanswered: 1}},
		"an unknown skip reason":           {summary: Summary{UnknownSkipReason: 1}},
		"an internal route without a skip": {summary: Summary{InternalUnskipped: 1}},
		"an internal route left in":        {summary: Summary{InternalNotExcluded: 1}},
		"a contradicted decision":          {summary: Summary{Contradicted: 1}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := tc.summary.clean(); got != tc.want {
				t.Errorf("clean(%+v) = %t, want %t", tc.summary, got, tc.want)
			}
		})
	}
}

// TestSummary_Clean_FailsOnEveryFindingClassAndOnNoOther holds the gate to
// findingClasses rather than to a list of its own: a route of any class that
// table names fails the gate, and a route of any other class the summary
// counts does not, so a class added to it is gated without a second list to
// keep in step.
func TestSummary_Clean_FailsOnEveryFindingClassAndOnNoOther(t *testing.T) {
	for class := range (&Summary{}).counters() {
		t.Run(class, func(t *testing.T) {
			var summary Summary
			summary.count(class)
			if summary.clean() == findingClasses[class] {
				t.Errorf("one route of class %s: clean() = %t, want %t", class, summary.clean(), !findingClasses[class])
			}
		})
	}
}

// summariesEqual compares two summaries field by field.
func summariesEqual(got, want Summary) bool {
	reasons := slices.Equal(got.SkipReasonsReached, want.SkipReasonsReached)
	got.SkipReasonsReached, want.SkipReasonsReached = nil, nil
	return reasons && reflect.DeepEqual(got, want)
}

// standInVerdicts indexes a report's findings and answered routes by name.
func standInVerdicts(report Report) map[string]Route {
	byRoute := map[string]Route{}
	for _, route := range slices.Concat(report.Findings, report.Answered) {
		byRoute[route.Route] = route
	}
	return byRoute
}

// checkStandInExceptions holds what the stand-in report says of the routes
// the review of the scope added: the exception's category and reason, the
// reached twin of the integrations list and none on a route that is no
// integration, and the GraphQL action a carried decision names.
func checkStandInExceptions(t *testing.T, report Report) {
	t.Helper()
	byRoute := standInVerdicts(report)
	if flow := byRoute[flowRoute]; flow.SkipReason != "widget_user_auth" || flow.Category != skipOtherCaller || flow.Reason != "only a flow's own identity" {
		t.Errorf("%s = %+v, want the exception's category and reason", flowRoute, flow)
	}
	if integrations := byRoute[integrationsList]; integrations.Twin != servicesList {
		t.Errorf("%s twin = %q, want the deprecated spelling an action reaches, %s", integrationsList, integrations.Twin, servicesList)
	}
	if feedTwin := byRoute[feedRoute].Twin; feedTwin != "" {
		t.Errorf("%s twin = %q, want none on a route that is no integration", feedRoute, feedTwin)
	}
	wantDelete := []Adjudication{{Method: "Widgets.DeleteWidget", Category: adjudicationGraphQL, Reason: "widget.graphql_feed", Actions: []string{"widget.graphql_feed"}, Carries: true}}
	if got := byRoute[deleteRoute].Adjudications; !reflect.DeepEqual(got, wantDelete) {
		t.Errorf("%s decisions = %+v, want %+v", deleteRoute, got, wantDelete)
	}
}

// checkStandInDetails holds what the stand-in report says of the routes
// beside their class: the order of the lists, the actions, the skip, the
// slug rule, the alias's twin and the decisions kept on a finding.
func checkStandInDetails(t *testing.T, report Report) {
	t.Helper()
	checkStandInExceptions(t, report)
	byRoute := standInVerdicts(report)
	if first := report.Findings[0]; first.Group != "gizmos" {
		t.Errorf("first finding = %+v, want the findings ordered by group", first)
	}
	if got := report.Reached; !slices.Equal(got, []string{servicesList, widgetsRoute, verifyRoute, slackRoute}) {
		t.Errorf("reached = %v, want the four routes an action sends, sorted", got)
	}
	authorize := byRoute[authorizeRoute]
	if authorize.SkipReason != "workhorse_pre_authorization" || authorize.Category != skipWorkhorse || authorize.Reason == "" {
		t.Errorf("%s = %+v, want the skip row's category and reason", authorizeRoute, authorize)
	}
	if managers := byRoute[managersRoute]; managers.SkipReason != "runner_token_auth" || managers.Category != "" {
		t.Errorf("%s = %+v, want its skip reason named and no skip category", managersRoute, managers)
	}
	jira := byRoute[jiraRoute]
	if !slices.Equal(jira.Actions, []string{"widget.integration_set"}) || jira.Family != "PUT /projects/*/integrations/* (widget.integration_set)" {
		t.Errorf("%s = %+v, want the slug rule and its action", jiraRoute, jira)
	}
	if alias := byRoute[jiraAliasRoute]; alias.Twin != jiraRoute {
		t.Errorf("%s twin = %q, want %s", jiraAliasRoute, alias.Twin, jiraRoute)
	}
	gizmos := byRoute[gizmosRoute]
	wantDecision := []Adjudication{{Method: "Gizmos.ListGizmos", Category: "COVERED_GENERIC", Reason: "another route"}}
	if !slices.Equal(gizmos.SDKMethods, []string{"Gizmos.ListGizmos"}) || !reflect.DeepEqual(gizmos.Adjudications, wantDecision) {
		t.Errorf("%s = %+v, want the method and its decision that does not carry", gizmosRoute, gizmos)
	}
	if feed := byRoute[feedRoute]; feed.SDKMethods == nil || len(feed.SDKMethods) != 0 || feed.Summary == "" {
		t.Errorf("%s = %+v, want an empty sdk_methods list and the record's summary", feedRoute, feed)
	}
}

// TestJudgeAll_AFamilyRow_AnswersItsRoutesUntilTheyChange walks a tracked row
// through what the gate is for: the feed nothing answers is a finding; a
// tracked row answers it; an action that starts sending it leaves the row
// answering nothing; a second route under the family moves the count the row
// pins; a client-protocol row over a route client-go sends is refused; a
// client-go method decided in a way that carries takes the route from the
// row, which answers nothing then, the way the bump's declaration of
// GroupPlaceholderReassignments retires the placeholder row. The other
// tables walk the same way: a skip reason the table does not hold fails the
// gate whatever class its routes take, and on a route no action reaches is a
// finding too; a COVERED_GRAPHQL decision carries only with a GraphQL action
// that stands for it; and a GraphQL row or a skip exception that answers no
// route is stale.
func TestJudgeAll_AFamilyRow_AnswersItsRoutesUntilTheyChange(t *testing.T) {
	cases := []struct {
		name      string
		arrange   func(t *testing.T, in *judgeInput)
		wantClass map[string]string
		wantStale []string
	}{
		{
			name:      "no row",
			arrange:   func(*testing.T, *judgeInput) {},
			wantClass: map[string]string{feedRoute: ClassUnanswered},
		},
		{
			name:      "a tracked row",
			arrange:   func(_ *testing.T, in *judgeInput) { in.families = []routeFamily{trackedFeed()} },
			wantClass: map[string]string{feedRoute: ClassDeclared},
		},
		{
			name: "an action that reaches the route",
			arrange: func(_ *testing.T, in *judgeInput) {
				in.families = []routeFamily{trackedFeed()}
				in.record.Actions = append(in.record.Actions, actionrequests.RecordAction{ID: "widget.feed", Requests: []actionrequests.RecordRequest{rest(feedRoute)}})
			},
			wantClass: map[string]string{feedRoute: ClassReached},
			wantStale: []string{"family GET /projects/*/widgets/*/feed/** answers no route"},
		},
		{
			name: "a second route under the family",
			arrange: func(_ *testing.T, in *judgeInput) {
				in.families = []routeFamily{trackedFeed()}
				in.live.Routes = append(in.live.Routes, liveRoute(http.MethodGet, apilive.EndpointPrefix+"/projects/:id/widgets/:widget_id/feed/latest", ""))
			},
			wantClass: map[string]string{feedRoute: ClassDeclared, feedLatestRoute: ClassDeclared},
			wantStale: []string{"family GET /projects/*/widgets/*/feed/** answers 2 routes and pins 1: " + feedRoute + ", " + feedLatestRoute},
		},
		{
			name: "a client-protocol row over a route client-go sends",
			arrange: func(t *testing.T, in *judgeInput) {
				t.Helper()
				in.methods = standInMethods(t, true)
				in.families = []routeFamily{{Pattern: "/projects/*/widgets/*/feed", Category: categoryClientProtocol, Reason: "a client's protocol", Routes: 1}}
			},
			wantClass: map[string]string{feedRoute: ClassDeclared},
			wantStale: []string{"family * /projects/*/widgets/*/feed is client-protocol, and client-go sends " + feedRoute + " through Widgets.GetWidgetFeed: that route is R-ACTION's"},
		},
		{
			name: "a decision that carries, which the row loses to",
			arrange: func(t *testing.T, in *judgeInput) {
				t.Helper()
				in.methods = standInMethods(t, true)
				in.accepted["Widgets.GetWidgetFeed"] = "COVERED_GRAPHQL. widget.graphql_feed"
				in.graphql["Widgets.GetWidgetFeed"] = []string{"widget.graphql_feed"}
				in.families = []routeFamily{trackedFeed()}
			},
			wantClass: map[string]string{feedRoute: ClassInherited},
			wantStale: []string{"family GET /projects/*/widgets/*/feed/** answers no route"},
		},
		{
			name: "a tracked row over a route a COVERED_GENERIC decision settles",
			arrange: func(_ *testing.T, in *judgeInput) {
				in.families = []routeFamily{{
					Methods: []string{http.MethodGet}, Pattern: "/gizmos", Category: categoryTracked, Reason: "the gizmos no action lists", Issue: 7, Routes: 1,
				}}
			},
			wantClass: map[string]string{gizmosRoute: ClassDeclared},
			wantStale: []string{"family GET /gizmos tracks " + gizmosRoute + ", and Gizmos.ListGizmos is decided COVERED_GENERIC, which says the route needs no action of its own: an action still to implement is no method acceptedMissingMethods settles"},
		},
		{
			name: "a tracked row over a route an INTENTIONAL_SKIP_BINARY decision settles",
			arrange: func(t *testing.T, in *judgeInput) {
				t.Helper()
				in.methods = standInMethods(t, true)
				in.accepted["Widgets.GetWidgetFeed"] = "INTENTIONAL_SKIP_BINARY. Feed bytes"
				in.families = []routeFamily{trackedFeed()}
			},
			wantClass: map[string]string{feedRoute: ClassDeclared},
			wantStale: []string{"family GET /projects/*/widgets/*/feed/** tracks " + feedRoute + ", and Widgets.GetWidgetFeed is decided INTENTIONAL_SKIP_BINARY, which says the route needs no action of its own: an action still to implement is no method acceptedMissingMethods settles"},
		},
		{
			name: "a skip reason the table does not hold",
			arrange: func(_ *testing.T, in *judgeInput) {
				in.live.Routes = append(in.live.Routes, liveRoute(http.MethodGet, apilive.EndpointPrefix+"/widgets/brand_new", "brand_new_auth"))
			},
			wantClass: map[string]string{unknownSkipRoute: ClassUnknownSkipReason},
			wantStale: []string{"skip reason brand_new_auth is carried by a route of the record and the table does not hold it"},
		},
		{
			name: "a skip reason only a reached route and a SCIM route carry",
			arrange: func(_ *testing.T, in *judgeInput) {
				in.live.Routes = append(in.live.Routes,
					liveRoute(http.MethodGet, apilive.EndpointPrefix+"/widgets/reached_new", "reached_new_auth"),
					liveRoute(http.MethodGet, "/api/scim/:version/Groups", "scim_new_auth"),
				)
				in.record.Actions = append(in.record.Actions, actionrequests.RecordAction{ID: "widget.reached_new", Requests: []actionrequests.RecordRequest{rest("GET /widgets/reached_new")}})
			},
			wantClass: map[string]string{"GET /widgets/reached_new": ClassReached, "GET /api/scim/:version/Groups": ClassOutsideAPI},
			wantStale: []string{
				"skip reason reached_new_auth is carried by a route of the record and the table does not hold it",
				"skip reason scim_new_auth is carried by a route of the record and the table does not hold it",
			},
		},
		{
			name:      "the row of a reason only SCIM routes carry",
			arrange:   func(_ *testing.T, in *judgeInput) { delete(in.skips, "scim_token_auth") },
			wantClass: map[string]string{scimRoute: ClassOutsideAPI},
			wantStale: []string{"skip reason scim_token_auth is carried by a route of the record and the table does not hold it"},
		},
		{
			name:      "a COVERED_GRAPHQL decision no GraphQL action stands for",
			arrange:   func(_ *testing.T, in *judgeInput) { delete(in.graphql, "Widgets.DeleteWidget") },
			wantClass: map[string]string{deleteRoute: ClassUnanswered},
		},
		{
			name:      "a GraphQL action the catalog does not hold",
			arrange:   func(_ *testing.T, in *judgeInput) { in.graphql["Widgets.DeleteWidget"] = []string{"widget.gone"} },
			wantClass: map[string]string{deleteRoute: ClassUnanswered},
			wantStale: []string{
				"graphql actions of Widgets.DeleteWidget: it names widget.gone, which sends no GraphQL request",
				"graphql actions of Widgets.DeleteWidget: it names widget.gone, which the catalog does not hold",
			},
		},
		{
			name: "GraphQL actions of a method no decision is read with",
			arrange: func(_ *testing.T, in *judgeInput) {
				in.graphql["Widgets.ListWidgets"] = []string{"widget.graphql_feed"}
			},
			wantClass: map[string]string{widgetsRoute: ClassReached, deleteRoute: ClassInherited},
			wantStale: []string{"graphql actions of Widgets.ListWidgets answer no route: no route no action reaches is sent by it under a COVERED_GRAPHQL decision"},
		},
		{
			name:      "a skip exception over a route its reason excludes already",
			arrange:   func(_ *testing.T, in *judgeInput) { in.exceptions[authorizeRoute] = otherCredential("again") },
			wantClass: map[string]string{authorizeRoute: ClassSkip},
			wantStale: []string{"skip exception " + authorizeRoute + " answers no route: the record does not mount it, an action reaches it, or its skip reason excludes it on its own"},
		},
		{
			name: "a skip exception over a route an action starts sending",
			arrange: func(_ *testing.T, in *judgeInput) {
				in.record.Actions = append(in.record.Actions, actionrequests.RecordAction{ID: "widget.flow", Requests: []actionrequests.RecordRequest{rest(flowRoute)}})
			},
			wantClass: map[string]string{flowRoute: ClassReached, mineRoute: ClassUnanswered},
			wantStale: []string{"skip exception " + flowRoute + " answers no route: the record does not mount it, an action reaches it, or its skip reason excludes it on its own"},
		},
		{
			name: "a skip exception over a route a reached reason leaves in",
			arrange: func(_ *testing.T, in *judgeInput) {
				in.exceptions[managersRoute] = otherCredential("a runner's own token")
			},
			wantClass: map[string]string{managersRoute: ClassSkip, verifyRoute: ClassReached},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := standInInput(t)
			tc.arrange(t, &in)
			report := judgeAll(in)
			got := classes(report)
			for route, class := range tc.wantClass {
				if got[route] != class {
					t.Errorf("%s is %q, want %q", route, got[route], class)
				}
			}
			if !slices.Equal(report.Stale, append([]string{}, tc.wantStale...)) {
				t.Errorf("stale = %q, want %q", report.Stale, tc.wantStale)
			}
			if report.Summary.Stale != len(tc.wantStale) || report.Summary.clean() != (len(tc.wantStale) == 0 && len(report.Findings) == 0) {
				t.Errorf("summary = %+v, want %d stale and the gate passing only without them and without a finding", report.Summary, len(tc.wantStale))
			}
		})
	}
}

// TestBuildReport_EachInputThatCannotBeRead_StopsTheRunNamingIt verifies a
// failure of each input is returned with what failed, before anything is
// judged, and that the marshal failure a report never produces is one too.
func TestBuildReport_EachInputThatCannotBeRead_StopsTheRunNamingIt(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name    string
		arrange func()
		wantErr string
	}{
		{name: "request record", arrange: func() {
			readRecord = func(string) (actionrequests.Record, error) { return actionrequests.Record{}, boom }
		}, wantErr: "boom"},
		{name: "live record", arrange: func() {
			readLive = func(string) (apilive.Document, error) { return apilive.Document{}, boom }
		}, wantErr: "read the live record: boom"},
		{name: "client-go", arrange: func() { clientGoDir = func(string) (string, error) { return "", boom } }, wantErr: "find client-go: boom"},
		{name: "catalog", arrange: func() {
			catalogActions = func() ([]requestinventory.Action, error) { return nil, boom }
		}, wantErr: "build the action catalog: boom"},
		{name: "marshal", arrange: func() {
			marshalIndent = func(any, string, string) ([]byte, error) { return nil, boom }
		}, wantErr: "marshal report: boom"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			standInSeams(t)
			tc.arrange()
			content, clean, err := Run(t.TempDir(), Options{})
			if err == nil || err.Error() != tc.wantErr || content != nil || clean {
				t.Errorf("Run = %q, %t, %v; want no report and the error %q", content, clean, err, tc.wantErr)
			}
		})
	}
}

// standInSeams points every input of a run at the stand-in tree, and restores
// the seams when the test ends.
func standInSeams(t *testing.T) {
	t.Helper()
	originals := struct {
		record     func(string) (actionrequests.Record, error)
		live       func(string) (apilive.Document, error)
		dir        func(string) (string, error)
		read       func(string) []sdkroutes.Method
		catalog    func() ([]requestinventory.Action, error)
		accepted   func() map[string]string
		services   func() map[string]sdk.ServiceDeclaration
		waits      func() []waits.Entry
		marshal    func(any, string, string) ([]byte, error)
		skips      map[string]skipReason
		exceptions map[string]skipReason
		graphql    map[string][]string
		slugs      []slugRule
		spellings  []deprecatedSpelling
		families   []routeFamily
	}{
		readRecord, readLive, clientGoDir, readSDK, catalogActions, acceptedMethods, declaredServices, waitEntries, marshalIndent,
		skipReasons, skipExceptions, graphqlActions, slugRules, deprecatedSpellings, routeFamilies,
	}
	t.Cleanup(func() {
		readRecord, readLive, clientGoDir, readSDK = originals.record, originals.live, originals.dir, originals.read
		catalogActions, acceptedMethods, declaredServices, waitEntries = originals.catalog, originals.accepted, originals.services, originals.waits
		marshalIndent, skipReasons, skipExceptions, graphqlActions = originals.marshal, originals.skips, originals.exceptions, originals.graphql
		slugRules, deprecatedSpellings, routeFamilies = originals.slugs, originals.spellings, originals.families
	})
	in := standInInput(t)
	readRecord = func(string) (actionrequests.Record, error) { return in.record, nil }
	readLive = func(string) (apilive.Document, error) { return in.live, nil }
	clientGoDir = func(string) (string, error) { return "stand-in", nil }
	readSDK = func(dir string) []sdkroutes.Method {
		if dir != "stand-in" {
			t.Errorf("readSDK(%q), want the directory clientGoDir answered", dir)
		}
		return in.methods
	}
	catalogActions = func() ([]requestinventory.Action, error) {
		var out []requestinventory.Action
		for id := range in.catalog {
			out = append(out, requestinventory.Action{ID: id})
		}
		return out, nil
	}
	acceptedMethods = func() map[string]string { return in.accepted }
	declaredServices = func() map[string]sdk.ServiceDeclaration { return in.services }
	waitEntries = func() []waits.Entry { return nil }
	skipReasons, skipExceptions, graphqlActions = in.skips, in.exceptions, in.graphql
	slugRules, deprecatedSpellings, routeFamilies = in.slugs, in.spellings, []routeFamily{trackedFeed()}
}

// TestRun_TheStandInTree_WritesTheReportAndGapsOnlyKeepsTheFindings runs the
// scope end to end on the stand-in tree through its seams: the report names
// the two files it reads, the gate fails on the findings the stand-in leaves,
// and -gaps-only drops the answered routes and the reached ones and keeps the
// findings.
func TestRun_TheStandInTree_WritesTheReportAndGapsOnlyKeepsTheFindings(t *testing.T) {
	for _, gapsOnly := range []bool{false, true} {
		t.Run("gaps only "+map[bool]string{false: "off", true: "on"}[gapsOnly], func(t *testing.T) {
			standInSeams(t)
			content, clean, err := Run(t.TempDir(), Options{GapsOnly: gapsOnly})
			if err != nil || clean || !strings.HasSuffix(string(content), "}\n") {
				t.Fatalf("Run = %t, %v; want a report ending in a newline and the gate failing on its findings", clean, err)
			}
			report := decode(t, content)
			if report.Requests != actionrequests.RecordPath || report.Record != "docs/development/gitlab-api-live.json" {
				t.Errorf("report names %q and %q, want the request record and the live record", report.Requests, report.Record)
			}
			if len(report.Findings) == 0 || (len(report.Answered) == 0) == !gapsOnly || (len(report.Reached) == 0) == !gapsOnly {
				t.Errorf("gaps only %t: %d findings, %d answered, %d reached", gapsOnly, len(report.Findings), len(report.Answered), len(report.Reached))
			}
			if got := classes(report)[feedRoute]; got != ClassDeclared && !gapsOnly {
				t.Errorf("%s is %q, want the family row the run reads to answer it", feedRoute, got)
			}
		})
	}
}

// TestRun_ATreeWhoseRoutesAreAllAnswered_PassesTheGate runs the scope on a
// tree whose one route an action sends and whose tables hold nothing to go
// stale: the gate passes, the state the repository's own tree is held to.
func TestRun_ATreeWhoseRoutesAreAllAnswered_PassesTheGate(t *testing.T) {
	standInSeams(t)
	readLive = func(string) (apilive.Document, error) {
		return apilive.Document{Routes: []apilive.Route{liveRoute(http.MethodGet, apilive.EndpointPrefix+"/projects/:id/widgets", "")}}, nil
	}
	skipReasons, skipExceptions, graphqlActions = map[string]skipReason{}, map[string]skipReason{}, map[string][]string{}
	slugRules, routeFamilies = nil, nil
	content, clean, err := Run(t.TempDir(), Options{GapsOnly: true})
	if err != nil || !clean {
		t.Fatalf("Run = %t, %v; want the gate passing on %s", clean, err, content)
	}
	if report := decode(t, content); report.Summary.Reached != 1 || len(report.Findings) != 0 {
		t.Errorf("summary = %+v, want the one route reached and no finding", report.Summary)
	}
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

// TestDefaultReaders_ReadWhereTheRepositoryKeepsThem verifies the readers the
// scope runs with: the live record under the root, an error naming the file
// on a root that has none, client-go's directory as the go command resolves
// it, and the methods of that directory.
func TestDefaultReaders_ReadWhereTheRepositoryKeepsThem(t *testing.T) {
	if _, err := readLive(t.TempDir()); err == nil || !strings.Contains(err.Error(), apilive.FileName) {
		t.Errorf("readLive of an empty root = %v, want an error naming %s", err, apilive.FileName)
	}
	root, err := cmdutil.RepositoryRoot(".")
	if err != nil {
		t.Fatalf("find the repository root: %v", err)
	}
	dir, err := clientGoDir(root)
	if err != nil {
		t.Fatalf("clientGoDir: %v", err)
	}
	methods := readSDK(dir)
	if !slices.ContainsFunc(methods, func(method sdkroutes.Method) bool { return method.Key() == "Pipelines.ListProjectPipelines" }) {
		t.Errorf("readSDK(%s) holds %d methods, none Pipelines.ListProjectPipelines", dir, len(methods))
	}
}

// TestIndexMethods_AMethodSendingOneRouteTwice_NamesItOnce verifies a method
// whose two spellings of a route (an optional group taken and left out) find
// the same route of the record is named on it once.
func TestIndexMethods_AMethodSendingOneRouteTwice_NamesItOnce(t *testing.T) {
	j := newJudge(judgeInput{
		live: apilive.Document{Routes: []apilive.Route{{Method: http.MethodGet, Path: apilive.EndpointPrefix + "/groups/:id/(-/)epics"}}},
		methods: []sdkroutes.Method{{Service: "Epics", Name: "ListGroupEpics", Routes: []sdkroutes.Route{
			{Method: http.MethodGet, Path: "/groups/:/epics"}, {Method: http.MethodGet, Path: "/groups/:/-/epics"}, {Method: http.MethodGet, Path: "/nowhere"},
		}}},
	})
	if got := j.methodsOf["GET /groups/:id/(-/)epics"]; !slices.Equal(got, []string{"Epics.ListGroupEpics"}) {
		t.Errorf("methodsOf = %v, want the method named once", got)
	}
}

// TestIndexRecord_AnActionSendingOneRouteTwice_NamesItOnce verifies an action
// the record holds two requests of one route for reaches it once, beside
// another action that reaches it too.
func TestIndexRecord_AnActionSendingOneRouteTwice_NamesItOnce(t *testing.T) {
	const route = "GET /widgets"
	j := newJudge(judgeInput{
		live: apilive.Document{Routes: []apilive.Route{{Method: http.MethodGet, Path: apilive.EndpointPrefix + "/widgets"}}},
		record: actionrequests.Record{Actions: []actionrequests.RecordAction{
			{ID: "widget.other", Requests: []actionrequests.RecordRequest{rest(route)}},
			{ID: "widget.twice", Requests: []actionrequests.RecordRequest{rest(route), rest(route)}},
		}},
	})
	if got := j.reached[route]; !slices.Equal(got, []string{"widget.other", "widget.twice"}) {
		t.Errorf("reached = %v, want each action named once", got)
	}
}

// TestIsInternal_OnlyGitLabsInternalAPI_IsInternal verifies the internal API
// is its root and what is under it, and not a segment that merely begins
// with its name or a route that holds it further down.
func TestIsInternal_OnlyGitLabsInternalAPI_IsInternal(t *testing.T) {
	cases := map[string]bool{"/internal": true, "/internal/pages": true, "/internals": false, "/projects/:id/internal": false}
	for path, want := range cases {
		t.Run(path, func(t *testing.T) {
			if got := isInternal(path); got != want {
				t.Errorf("isInternal(%q) = %t, want %t", path, got, want)
			}
		})
	}
}

// TestGroupOf_ARoute_ReadsInTheFamilyOfItsFirstLiteralSegments verifies the
// group a route is ordered by: two literal segments under a scope, one
// elsewhere, placeholders, splats and the `-` separator passed over, an
// optional group left out, and the root for a route of no literal segment.
func TestGroupOf_ARoute_ReadsInTheFamilyOfItsFirstLiteralSegments(t *testing.T) {
	cases := map[string]string{
		"/api/:version/projects/:id/(-/)packages/npm/*package_name": "projects/packages",
		"/api/:version/groups/:id/-/epics":                          "groups/epics",
		"/api/:version/projects/:id":                                "projects",
		"/api/:version/pipelines":                                   "pipelines",
		"/api/:version/geo_nodes/:id/repair":                        "geo_nodes",
		"/api/:version/*path":                                       "/",
		"/api/:version":                                             "/",
		"/api/scim/:version/groups/:group/Users":                    "api/scim",
	}
	for path, want := range cases {
		t.Run(path, func(t *testing.T) {
			if got := groupOf(path); got != want {
				t.Errorf("groupOf(%q) = %q, want %q", path, got, want)
			}
		})
	}
}

// repositoryReport runs the scope on the repository's own tree, and stops the
// test when the gate fails, naming the first findings with their class and
// every declaration that no longer describes the tree.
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
		names := []string{}
		for _, route := range report.Findings[:min(len(report.Findings), 3)] {
			names = append(names, route.Route+" ("+route.Class+")")
		}
		t.Fatalf("the gate fails: %d routes no action reaches are left findings, among them %q, each to be answered by a rule, an inherited decision or a family row; and the stale declarations %q",
			len(report.Findings), names, report.Stale)
	}
	return report
}

// TestRun_Repository_GateIsGreen runs the gate on the repository's own
// request record, live record, client-go and catalog, which is what make
// audit-1to1-routes does: no route no action reaches is left a finding, and
// no declaration no longer describes the tree, which repositoryReport holds
// it to. It reads the committed request record, so a stacked layer that
// defers that record's refresh skips it.
func TestRun_Repository_GateIsGreen(t *testing.T) {
	report := repositoryReport(t)
	summary := report.Summary
	if summary.Routes == 0 || summary.Reached == 0 || summary.Skipped == 0 || summary.Inherited == 0 || summary.Declared == 0 {
		t.Errorf("summary = %+v, want the tree's routes classified and its declarations used", summary)
	}
	total := summary.Reached + summary.OutsideAPI + summary.Skipped + summary.SlugFromInput + summary.DeprecatedAlias +
		summary.Inherited + summary.Declared + summary.Unanswered + summary.UnknownSkipReason + summary.InternalUnskipped +
		summary.InternalNotExcluded + summary.Contradicted
	if total != summary.Routes {
		t.Errorf("the classes count %d routes of %d", total, summary.Routes)
	}
	for _, route := range report.Answered {
		for _, decision := range route.Adjudications {
			if route.Class == ClassInherited && decision.Category == adjudicationGraphQL && len(decision.Actions) == 0 {
				t.Errorf("%s is inherited from %s, a COVERED_GRAPHQL decision that names no GraphQL action", route.Route, decision.Method)
			}
		}
	}
}

// TestRun_Repository_HoldsTheRoutesClientGoLaterModels fixes the routes
// R-ROUTE was built to see on the pinned client-go. It is sensitive to the
// version on purpose: the stack that bumps client-go changes it, and that
// change is the evidence the scope was run again.
//
// On v3.30.0, GET /pipelines and the two placeholder reassignment routes of
// a group were answered by tracked family rows, and no client-go method sent
// them. v3.37.0 delivered both upstream: Pipelines.ListUserPipelines and the
// GroupPlaceholderReassignments service. Since the v3.38.1 pin the service is
// declared UNWRAPPED_TRACKED, so the two placeholder routes inherit that
// decision with the issue it names and the family row that answered them is
// gone. GET /pipelines stayed tracked until an action listed the user's
// pipelines, and R-ROUTE's fourth wave reached it: pipeline.list_mine sends
// it through ListUserPipelines, so it is reached and answered by no family
// row. The route Workhorse
// authorizes the reassignment's CSV upload at skips the fine-grained check
// for workhorse_pre_authorization and is no route a caller sends.
func TestRun_Repository_HoldsTheRoutesClientGoLaterModels(t *testing.T) {
	report := repositoryReport(t)
	byRoute := map[string]Route{}
	for _, route := range slices.Concat(report.Findings, report.Answered) {
		byRoute[route.Route] = route
	}
	t.Run("GET /pipelines", func(t *testing.T) {
		if route, answered := byRoute["GET /pipelines"]; answered || !slices.Contains(report.Reached, "GET /pipelines") {
			t.Errorf("GET /pipelines = %+v (answered: %v), want it reached, as pipeline.list_mine sends it", route, answered)
		}
	})
	for name, method := range map[string]string{
		"GET /groups/:id/placeholder_reassignments":  "GroupPlaceholderReassignments.DownloadPendingReassignments",
		"POST /groups/:id/placeholder_reassignments": "GroupPlaceholderReassignments.ReassignPlaceholders",
	} {
		t.Run(name, func(t *testing.T) {
			route := byRoute[name]
			if route.Class != ClassInherited || route.Family != "" || !slices.Equal(route.SDKMethods, []string{method}) ||
				len(route.Adjudications) != 1 || route.Adjudications[0].Category != adjudicationUnwrapped || !strings.Contains(route.Adjudications[0].Reason, "issues/1605") {
				t.Errorf("%s = %+v, want it inherited from the UNWRAPPED_TRACKED decision on %s, which names issue 1605", name, route, method)
			}
		})
	}
	authorize := byRoute["POST /groups/:id/placeholder_reassignments/authorize"]
	if authorize.Class != ClassSkip || authorize.SkipReason != "workhorse_pre_authorization" {
		t.Errorf("the reassignment upload's authorization = %+v, want skip:workhorse_pre_authorization", authorize)
	}
}

// TestRun_Repository_DeclaresTheRoutesADecisionDoesNotCarryOnto fixes the
// routes no action reaches whose client-go method no decision carries onto
// them: whatever decision there is stays on the route and does not carry,
// and a tracked row answers the route. Five were decided COVERED_GENERIC,
// which says another route covers the capability, the question this scope
// asks: a group's and a project's direct members, a group's subgroups, the
// delete of an LDAP link by its cn and the PUT of the error tracking
// settings; a sixth, a merge request's changes, is no longer here since
// merge_request.legacy_changes sends it. Nine were decided
// INTENTIONAL_SKIP_*, all downloads (a group's avatar, its relations export,
// the Markdown uploads of a group and of a project, a secure file and two
// Terraform states); two more, the streamed repository archive and the
// deprecated write of a merge request's approvals, are no longer here since
// repository.archive_download and merge_request.legacy_approvals_required_set
// send them. An action still to
// implement is no method R-ACTION may settle, so those seventeen entries left
// acceptedMissingMethods and their methods are decided by nothing, R-ACTION's
// backlog. The creation of a vulnerability from a finding is decided
// COVERED_GRAPHQL with its service, and no GraphQL action creates one, while
// the list beside it is inherited from vulnerability.list. The five Orbit
// routes GitLab.com removed were inherited SUPERSEDED_UPSTREAM, since GraphQL
// and the Orbit MCP endpoint replaced them, until GitLab 19.6 stopped
// mounting them; the record holds none of them now. The integrations
// list no action sends is offered through its deprecated /services/
// spelling, which its row's reason names.
func TestRun_Repository_DeclaresTheRoutesADecisionDoesNotCarryOnto(t *testing.T) {
	report := repositoryReport(t)
	answered := map[string]Route{}
	for _, route := range report.Answered {
		answered[route.Route] = route
	}
	none := func(method string) string { return method + " " + adjudicationNone }
	cases := map[string]struct{ decisions, reason string }{
		"GET /groups/:id/members":                                  {decisions: none("Groups.ListGroupMembers")},
		"GET /projects/:id/members":                                {decisions: none("ProjectMembers.ListProjectMembers")},
		"GET /groups/:id/subgroups":                                {decisions: none("Groups.ListSubGroups")},
		"DELETE /groups/:id/ldap_group_links/:cn":                  {decisions: none("Groups.DeleteGroupLDAPLink")},
		"PUT /projects/:id/error_tracking/settings":                {decisions: none("ErrorTracking.CreateErrorTrackingSettings")},
		"GET /groups/:id/avatar":                                   {decisions: none("Groups.DownloadAvatar")},
		"GET /groups/:id/export_relations/download":                {decisions: none("GroupRelationsExport.ExportDownload")},
		"GET /groups/:id/uploads/:upload_id":                       {decisions: none("GroupMarkdownUploads.DownloadGroupMarkdownUploadByID")},
		"GET /groups/:id/uploads/:secret/:filename":                {decisions: none("GroupMarkdownUploads.DownloadGroupMarkdownUploadBySecretAndFilename")},
		"GET /projects/:id/uploads/:upload_id":                     {decisions: none("ProjectMarkdownUploads.DownloadProjectMarkdownUploadByID")},
		"GET /projects/:id/uploads/:secret/:filename":              {decisions: none("ProjectMarkdownUploads.DownloadProjectMarkdownUploadBySecretAndFilename")},
		"GET /projects/:id/secure_files/:secure_file_id/download":  {decisions: none("SecureFiles.DownloadSecureFile")},
		"GET /projects/:id/terraform/state/:name":                  {decisions: none("TerraformStates.DownloadLatest")},
		"GET /projects/:id/terraform/state/:name/versions/:serial": {decisions: none("TerraformStates.Download")},
		"POST /projects/:id/vulnerabilities":                       {decisions: "ProjectVulnerabilities.CreateVulnerability COVERED_GRAPHQL"},
		"GET /projects/:id/integrations":                           {reason: "GET /projects/:id/services"},
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			route := answered[name]
			var got []string
			for _, decision := range route.Adjudications {
				label := decision.Method + " " + decision.Category
				if decision.Carries {
					label += " (carries)"
				}
				got = append(got, label)
			}
			if route.Class != ClassDeclared || route.Category != categoryTracked || route.Issue == 0 ||
				strings.Join(got, ", ") != want.decisions || !strings.Contains(route.Reason, want.reason) {
				t.Errorf("%s = %+v, want it tracked by a family row whose reason names %q, with the decisions %q", name, route, want.reason, want.decisions)
			}
		})
	}
	inherited := map[string]struct {
		category string
		actions  []string
	}{
		"GET /projects/:id/vulnerabilities": {category: adjudicationGraphQL, actions: []string{"vulnerability.list"}},
	}
	for name, want := range inherited {
		t.Run(name, func(t *testing.T) {
			route := answered[name]
			if route.Class != ClassInherited || len(route.Adjudications) != 1 || route.Adjudications[0].Category != want.category ||
				!slices.Equal(route.Adjudications[0].Actions, want.actions) {
				t.Errorf("%s = %+v, want it inherited from %s with the actions %q", name, route, want.category, want.actions)
			}
		})
	}
	for _, name := range []string{"GET /orbit/status", "GET /orbit/schema", "GET /orbit/graph_status", "GET /orbit/tools", "GET /orbit/schema/dsl"} {
		t.Run(name, func(t *testing.T) {
			if route, mounted := answered[name]; mounted {
				t.Errorf("%s = %+v, want it absent: GitLab 19.6 mounts it no longer", name, route)
			}
		})
	}
}

// TestRun_Repository_AnswersTheRunnerProcessRoutesAsClientProtocol fixes the
// two routes the GitLab Runner process sends with its own authentication
// token, the removal of a runner manager and the job request. Both skip the
// fine-grained check for runner_token_auth, which excludes neither because
// the runner routes an action sends carry it too, so a client-protocol row
// answers each, under no issue, with a reason that names the skip reason.
func TestRun_Repository_AnswersTheRunnerProcessRoutesAsClientProtocol(t *testing.T) {
	report := repositoryReport(t)
	answered := map[string]Route{}
	for _, route := range report.Answered {
		answered[route.Route] = route
	}
	for _, name := range []string{"DELETE /runners/managers", "POST /jobs/request"} {
		t.Run(name, func(t *testing.T) {
			route := answered[name]
			if route.Class != ClassDeclared || route.Category != categoryClientProtocol || route.Issue != 0 ||
				route.SkipReason != "runner_token_auth" || !strings.Contains(route.Reason, "runner_token_auth") {
				t.Errorf("%s = %+v, want it client-protocol by a family row whose reason names runner_token_auth, the skip reason it carries", name, route)
			}
		})
	}
}

// TestRun_Repository_HoldsTheDuoWorkflowRoutesToTheTokenThatCallsThem fixes
// the routes that skip the fine-grained check for ai_workflows_oauth_auth or
// ai_workflows_token_auth. Their classes add the ai_workflows scope to the
// api scope every API class allows and only authenticate the user, so a
// user's token calls them, and on v3.56.1 and GitLab 19.6.1 the fifteen no
// exception takes out were tracked by the Duo domain's row until R-ROUTE's
// fifth wave answered them as client-protocol, the plumbing of a running
// flow that the Duo Agent Platform's own clients speak (issue 1968), by a row
// under no issue whose reason names both skip reasons. The three whose
// handler checks the Duo flow's composite identity are taken out by an
// exception that cites it, the risk assessment writeback among them, which
// 19.6 renamed from risk_classification.
func TestRun_Repository_HoldsTheDuoWorkflowRoutesToTheTokenThatCallsThem(t *testing.T) {
	byRoute := map[string]Route{}
	report := repositoryReport(t)
	for _, route := range slices.Concat(report.Findings, report.Answered) {
		byRoute[route.Route] = route
	}
	var composite, protocolRoutes, other []string
	for name, route := range byRoute {
		switch {
		case !strings.HasPrefix(route.SkipReason, "ai_workflows_"):
		case route.Class == ClassSkip && route.Category == skipOtherCaller && strings.Contains(route.Reason, "verify_flow_composite_identity!"):
			composite = append(composite, name)
		case route.Class == ClassDeclared && route.Category == categoryClientProtocol && route.Issue == 0 &&
			strings.Contains(route.Reason, "ai_workflows_oauth_auth") && strings.Contains(route.Reason, "ai_workflows_token_auth"):
			protocolRoutes = append(protocolRoutes, name)
		default:
			other = append(other, name+" "+route.Class)
		}
	}
	slices.Sort(composite)
	wantComposite := []string{
		"POST /ai/duo_workflows/code_review/add_comments",
		"POST /ai/duo_workflows/tools/risk_assessment/results",
		"POST /projects/:id/merge_requests/:merge_request_iid/suggested_reviewers",
	}
	if !slices.Equal(composite, wantComposite) || len(protocolRoutes) != 15 || len(other) != 0 {
		t.Errorf("composite identity = %v, %d a user's token calls answered as the Duo clients' protocol and %v otherwise, want %v, 15 and none", composite, len(protocolRoutes), other, wantComposite)
	}
}

// protocolRoots are the paths a client-protocol route sits under: a package
// manager's registry at the instance, a group or a project, MLflow's API,
// the cache fill of the Maven virtual registry's downloads, the two
// routes the GitLab Runner process sends with its own token, the Duo
// Agent Platform's plumbing and the tokens GitLab Duo's clients mint, GitLab's
// own MCP server and Orbit's, and the Snowplow collector of Duo's billing
// events. Each is the root of a client-protocol route, or it no longer
// describes the table.
var protocolRoots = []string{
	"/packages/", "/group/:id/-/packages/", "/groups/:id/-/packages/", "/projects/:id/packages/", "/projects/:id/ml/mlflow/",
	"/virtual_registries/packages/maven/:id/*path/upload",
	"/jobs/request", "/runners/managers",
	"/ai/duo_workflows/", "/code_suggestions/", "/ai/third_party_agents/", "/mcp", "/orbit/mcp", "/ai/billable_usage/",
}

// conanReference is the path of a Conan v1 recipe reference on the
// instance's remote, which a project's remote spells under /projects/:id.
const conanReference = "/packages/conan/v1/conans/:package_name/:package_version/:package_username/:package_channel"

// terraformModule is the path of a module in the instance's Terraform module
// registry.
const terraformModule = "/packages/terraform/modules/v1/:module_namespace/:module_name/:module_system"

// protocolDownloads are the client-protocol routes whose summary says
// download, each with what it serves in place of what a package or a model
// version holds: the URL or the location a client fetches that content from,
// or an index or a metadata document a client reads to find and resolve
// packages. Any other client-protocol route whose summary says download is
// astray, and an entry that names no such route answers nothing.
var protocolDownloads = map[string]string{
	"GET " + conanReference + "/download_urls":                                                "the URLs of a recipe's files",
	"GET " + conanReference + "/packages/:conan_package_reference/download_urls":              "the URLs of a package's files",
	"GET /projects/:id" + conanReference + "/download_urls":                                   "the URLs of a recipe's files",
	"GET /projects/:id" + conanReference + "/packages/:conan_package_reference/download_urls": "the URLs of a package's files",
	"GET " + terraformModule + "/download":                                                    "the location of a module's latest version",
	"GET /projects/:id/ml/mlflow/api/2.0/mlflow/model-versions/get-download-uri":              "the URI of a model version's artifacts",
	"GET /projects/:id/packages/helm/:channel/index.yaml":                                     "a channel's chart index",
	"GET /projects/:id/packages/rpm/repodata/*file_name":                                      "the repository's metadata files",
	"GET /projects/:id/packages/rubygems/:file_name":                                          "the spec indexes",
	"GET /projects/:id/packages/rubygems/quick/Marshal.4.8/:file_name":                        "a gem version's marshaled gemspec",
}

// TestRun_Repository_AdjudicatesEveryRouteNoActionReaches fixes the triage of
// the routes no action reaches on the pinned record (19.6.1) and client-go
// v3.56.1, where the two placeholder reassignment routes have left the tracked
// count, inherited from the decision on the service v3.37.0 added for them,
// and so have a group's Markdown upload and the removal of a project shared
// with a group, which v3.42.0 models and group.group_upload and
// group.shared_project_delete send, and the stop of a project's stale
// environments, which v3.45.0 models and environment.stop_stale sends, the
// two feature flag settings routes, which client-go does not model and
// feature_flags.feature_flag_settings_get and _update send through
// NewRequest, retiring the feature flag domain's issue, a project's
// deployment frequency, which dora_metrics.deployment_frequency sends
// through a request of its own, retiring the DORA metrics issue, and the
// dependency list exports of a project and a group, which
// dependency.project_export_create and dependency.group_export_create send,
// retiring the dependency domain's issue. R-ROUTE's second wave took the 23
// routes of ten more domains, none of which client-go models, so each action
// sends its request through NewRequest, and retired each domain's issue: the
// five snippet routes (snippet.discussion_note_list, discussion_note_get,
// project_file_content, user_agent_detail and project_user_agent_detail),
// the five of the comments on a project wiki page (wiki.note_list, note_get,
// note_create, note_update and note_delete), a release asset's download and
// a release's evidence (release.asset_download and evidence_create), the
// deletion of stopped review apps (environment.delete_review_apps), GLQL,
// its schema and semantic code search (search.glql, glql_schema and
// semantic_code), the Geo GraphQL proxy (geo.proxy_graphql), the three admin
// role routes (member_role.list_admin, create_admin and delete_admin), the
// CI/CD catalog publish (ci_catalog.publish), the update of an enterprise
// user (enterprise_user.update) and the MLflow artifact file download
// (model_registry.mlflow_artifact_download). R-ROUTE's third wave took the
// three branch routes client-go does not model, retiring the branch domain's
// issue: the existence check (branch.exists, a HEAD) and the protect and
// unprotect of the branches API (branch.legacy_protect and legacy_unprotect),
// each sent through NewRequest. It took the
// 26 routes of the user domain, none of which client-go models, retiring its
// issue: the two GPG key revokes (user.revoke_gpg_key and
// revoke_gpg_key_for_user), the caller's preferences (user.preferences_get
// and preferences_update), the PATCH of its status (user.update_status), its
// counts (user.counts), the four Support PIN routes (user.support_pin_get,
// support_pin_create, support_pin_get_for_user and
// support_pin_revoke_for_user), following (user.follow, unfollow, followers
// and following), the caller's OAuth applications (user.application_list,
// application_get, application_create, application_update and
// application_delete), its mobile push subscriptions
// (user.push_subscription_register and push_subscription_unregister) and its
// VS Code Settings Sync (user.vscode_settings_manifest, vscode_settings_list,
// vscode_settings_get, vscode_settings_update and vscode_settings_delete_all).
// It took the listing of a job's artifacts archive, which client-go does not
// model and job.artifacts_tree sends through NewRequest, retiring the job
// domain's issue. It took the
// twelve routes of the repository domain and retired its issue: the archive
// download through client-go's StreamArchive (repository.archive_download),
// and, through NewRequest, the snapshot download (repository.snapshot_download),
// the three comparisons GitLab serves behind feature flags
// (repository.changed_paths, diff_stats and diverging_commits), the health
// report (repository.health), the batch file read (repository.blob_batch),
// the notes of a commit discussion (repository.commit_discussion_note_list
// and commit_discussion_note_get), a commit's sequence number
// (repository.commit_sequence), the HEAD of a file's blame
// (repository.file_blame_metadata) and the web commit signing key
// (repository.web_commit_public_key). And it took the six routes of the
// access domain, none of which client-go models, retiring its issue: the
// update and deletion of a pending invitation to a project or a group
// (access.invite_update_project, invite_update_group, invite_delete_project
// and invite_delete_group), the groups and projects the caller's token
// reaches (access.token_personal_self_associations) and the token exchange
// for a modular service's JWT (access.token_exchange). It retired the
// runner domain's issue too: the projects a runner is assigned to, which
// client-go does not model and runner.projects sends through NewRequest, and
// the job request and the removal of a runner manager, which the GitLab
// Runner process sends with its own token and are client-protocol.
// R-ROUTE's fourth wave took the three routes of the pipeline domain and
// retired its issue: the pipelines the caller triggered across projects
// through client-go's ListUserPipelines (pipeline.list_mine), and, through
// NewRequest, the read of one pipeline schedule variable
// (pipeline.schedule_get_variable) and the merge request that adds a CI/CD
// configuration, which only the EE codebase mounts
// (merge_request.create_ci_config). It took the eight routes of the merge
// request domain and retired its issue: the deprecated changes read through client-go's
// GetMergeRequestChanges (merge_request.legacy_changes) and the deprecated
// approvals write through its ChangeApprovalConfiguration
// (merge_request.legacy_approvals_required_set), and, through NewRequest,
// one approval rule (merge_request.approval_rule_get), the approval
// settings of a merge request (merge_request.approval_settings_mr_get), the
// merge requests one blocks (merge_request.blockees_list), one dependency
// (merge_request.dependency_get), the merge ref
// (merge_request.merge_ref) and Code Review Analytics
// (merge_request.code_review_analytics). It took the four routes of the
// merge request review domain, none of which client-go models, retiring its
// issue: the notes of a merge request discussion
// (mr_review.discussion_note_list and discussion_note_get) and the apply of
// a code suggestion, one or several in one commit (mr_review.suggestion_apply
// and suggestion_batch_apply), each sent through NewRequest. It took the
// thirteen routes of the policy store, none of which client-go models,
// retiring the security policy domain's issue: the three catalogs a policy is
// built from (compliance_policy.store_trigger_list, store_action_list and
// store_rule_list) and the list, read, create, update and delete of the
// policies a group or an organization stores (compliance_policy.store_group_*
// and store_organization_*). And it took the ten classic issue routes issue
// 1940 tracked, none of which client-go models: an incident's metric images
// (issue.metric_image_list, metric_image_upload, metric_image_update and
// metric_image_delete), one weight event (issue.event_issue_weight_get), the
// user agent an issue was created with (issue.user_agent_detail), the notes
// of an issue discussion (issue.discussion_note_list and
// discussion_note_get), the clone (issue.clone) and the resolve of an issue
// discussion (issue.discussion_resolve); the issue domain's issue keeps its
// work item rows.
// R-ROUTE's fifth wave took the sixty-one routes of the virtual registries,
// a domain the catalog did not hold, and retired its issue: the
// gitlab_virtual_registry group's virtual_registry.* actions send every
// container, Maven and npm registry, upstream, link, cache and cache entry
// route, the connection tests, the cleanup policy and the Maven download
// through NewRequest, since client-go models none of them; the cache fill
// Workhorse posts stays client-protocol. It took nineteen of the twenty routes of
// the vulnerability domain, none of which client-go models: a
// vulnerability's issue links (vulnerability.issue_link_list,
// issue_link_create and issue_link_delete), its AI detection flag
// (vulnerability.ai_detection_update), its notes (vulnerability.note_*), the
// exports and archive exports (vulnerability.export_* and archive_export_*),
// a dependency occurrence's vulnerabilities (vulnerability.occurrence_list)
// and the SAST scan of one file (vulnerability.sast_scan); the creation of a
// vulnerability from a finding keeps the domain's issue. It took fifty-three
// of the fifty-four routes the package domain's issue tracked: every
// download a package manager's client sends (the package.*_download actions),
// the NuGet feed's service indexes, OData documents and symbol files, the two
// Conan pings, the Debian distributions of a project and a group, and a
// package's pipelines and a package file's download by its ID; the
// Terraform module archive, which authenticates only the JWT a
// client-protocol route writes, keeps the domain's issue, and no
// public_endpoint route is tracked any more. And it retired the GitLab Duo
// issue (1619), whose 42 routes
// left the tracked count: eighteen are reached by the gitlab_duo group's
// actions, none of which client-go models (the Duo Agent Platform's flows
// created, restarted, resumed and traced, its tools and agent privileges
// listed and its session files uploaded, read and downloaded; Duo Chat; the
// Git command helper; Code Suggestions' completions and its check; and the
// identity, sessions and audit events an external agent reports on a
// project), and twenty-four are client-protocol: the fifteen plumbing routes
// of a running flow that skip the fine-grained check for ai_workflows_* (issue
// 1968), the WebSocket and server-side execution routes Workhorse turns into
// a stream, the four routes that mint a token for an IDE client or a
// third-party agent, GitLab's own MCP server and the Snowplow collector of
// Duo's billing events.
// No route is left a finding: a REST route whose operation an
// action does over GraphQL is covered-by-graphql, a package manager's,
// MLflow's, the GitLab Runner's, GitLab Duo's clients', an MCP client's or the
// Snowplow collector's protocol is client-protocol, and the rest
// is tracked by the issue of its domain, an administrator's, a GitLab.com
// and a tier's route among them, under 7 issues, one for each of 7
// domains of the catalog. A download is tracked even where its protocol is
// client-protocol: a client-protocol route serves an index, a metadata
// document, the URL or the location of the content, or takes an upload, and
// what a package or a model version holds is served by a tracked route, so
// the client-protocol routes whose summary says download are the ones
// protocolDownloads names. No public_endpoint route is tracked, and a
// route's reason says it is public exactly when it is. It is sensitive
// to the version on purpose: the client-go bump and a re-pin move its counts,
// and that change is the evidence the triage was run again.
func TestRun_Repository_AdjudicatesEveryRouteNoActionReaches(t *testing.T) {
	report := repositoryReport(t)
	categories := map[string]int{}
	issues := map[int]bool{}
	var public, mislabeled []string
	for _, route := range report.Answered {
		if route.Class != ClassDeclared {
			continue
		}
		categories[route.Category]++
		if route.Issue > 0 {
			issues[route.Issue] = true
		}
		isPublic := route.SkipReason == "public_endpoint"
		if isPublic && route.Category == categoryTracked {
			public = append(public, route.Route)
		}
		if isPublic != strings.HasSuffix(route.Reason, publicTail) {
			mislabeled = append(mislabeled, route.Route)
		}
	}
	want := map[string]int{categoryTracked: 250, categoryClientProtocol: 176, categoryCoveredByGraphQL: 51}
	if !reflect.DeepEqual(categories, want) || len(issues) != 7 {
		t.Errorf("declared %v under %d issues; want %v under one issue for each of 7 catalog domains", categories, len(issues), want)
	}
	if len(public) != 0 || len(mislabeled) != 0 {
		t.Errorf("%d public_endpoint routes tracked, want none; routes whose reason says they are public and they are not, or the reverse: %q", len(public), mislabeled)
	}
	if astray, unused := protocolProblems(report); len(astray) != 0 || len(unused) != 0 {
		t.Errorf("client-protocol routes no protocol root holds or whose summary says download unlisted: %q; roots and listed downloads no client-protocol route answers: %q", astray, unused)
	}
}

// protocolProblems holds the client-protocol routes of a report to
// protocolRoots and protocolDownloads: astray are the routes no root holds
// and those whose summary says download and the list does not name, unused
// the roots and the listed downloads no client-protocol route answers.
func protocolProblems(report Report) (astray, unused []string) {
	roots := map[string]int{}
	listed := map[string]bool{}
	for _, route := range report.Answered {
		if route.Class != ClassDeclared || route.Category != categoryClientProtocol {
			continue
		}
		_, path, _ := strings.Cut(route.Route, " ")
		under := false
		for _, root := range protocolRoots {
			if strings.HasPrefix(path, root) {
				roots[root]++
				under = true
			}
		}
		says := strings.Contains(strings.ToLower(route.Summary), "download")
		_, held := protocolDownloads[route.Route]
		listed[route.Route] = says && held
		if !under || (says && !held) {
			astray = append(astray, route.Route+": "+route.Summary)
		}
	}
	for _, root := range protocolRoots {
		if roots[root] == 0 {
			unused = append(unused, root)
		}
	}
	for name := range protocolDownloads {
		if !listed[name] {
			unused = append(unused, name)
		}
	}
	slices.Sort(unused)
	return astray, unused
}

// TestRun_Repository_HoldsTheWorkItemRoutesToTheActionsThatDoTheirOperation
// fixes the REST API GitLab serves for work items behind the
// work_item_rest_api flag, under a group, a project and a namespace. The
// list, the read, the creation, the update, the deletion and a child's
// attachment and detachment are covered by the issue.work_item_* actions in
// every scope. A group's work item's discussions, notes and children are
// covered by the group.epic_* actions too, whose GraphQL reads any work item
// of the group by its iid, whatever its type. The rest is tracked, the
// resolution of a discussion among it.
func TestRun_Repository_HoldsTheWorkItemRoutesToTheActionsThatDoTheirOperation(t *testing.T) {
	report := repositoryReport(t)
	got := map[string]map[string]int{}
	var astray []string
	for _, route := range report.Answered {
		_, path, _ := strings.Cut(route.Route, " ")
		scope, _, found := strings.Cut(strings.TrimPrefix(path, "/"), "/:id/-/work_items")
		if !found {
			continue
		}
		if got[scope] == nil {
			got[scope] = map[string]int{}
		}
		got[scope][route.Category]++
		for _, action := range route.Actions {
			if !strings.HasPrefix(action, "issue.work_item_") && (scope != "groups" || !strings.HasPrefix(action, "group.epic_")) {
				astray = append(astray, route.Route+" by "+action)
			}
		}
	}
	want := map[string]map[string]int{
		"groups":     {categoryCoveredByGraphQL: 22, categoryTracked: 10},
		"projects":   {categoryCoveredByGraphQL: 7, categoryTracked: 25},
		"namespaces": {categoryCoveredByGraphQL: 7, categoryTracked: 25},
	}
	if !reflect.DeepEqual(got, want) || len(astray) != 0 {
		t.Errorf("work item routes by scope and category = %v, want %v; covered by an action of another domain: %q", got, want, astray)
	}
}
