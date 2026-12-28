// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/sdk"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/sdkoptions"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/requestinventory"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/sdkroutes"
)

// sendingMergedAfter makes the stand-in list send merged_after, the filter
// its client-go does not model in the "v3.30.0" state, with a recorded
// request that carries it and the rows declared.
func sendingMergedAfter(t *testing.T, rows []paramDeclaration, sends ...sdk.UnmodeledSend) {
	t.Helper()
	read := toolRequests
	toolRequests = func(root string) (sdk.ToolRequests, error) {
		requests, err := read(root)
		requests.Unmodeled = sends
		return requests, err
	}
	readInventory = func(string) (requestinventory.Inventory, error) {
		inventory := fixtureInventory()
		inventory.Requests[0].Query = append(inventory.Requests[0].Query, "merged_after")
		return inventory, nil
	}
	declarations = func() []paramDeclaration { return append(fixtureDeclarations()[1:], rows...) }
}

// TestModeledBy_AListRepeatedUnderItsBareKey_IsNotCarriedByAQuery verifies
// that a list go-querystring repeats under its bare key counts as modeled in a
// body, which is written with encoding/json, and not in a query, where GitLab
// reads one item of it.
func TestModeledBy_AListRepeatedUnderItsBareKey_IsNotCarriedByAQuery(t *testing.T) {
	labels := sdkoptions.Tag{Name: "labels"}
	src := sources{sdk: sdkoptions.SDK{
		Types: map[string]sdkoptions.Type{"ListWidgetsOptions": {Fields: []sdkoptions.Field{
			{GoName: "Labels", JSON: labels, Query: labels, Many: true, Repeated: true},
			{GoName: "Search", JSON: sdkoptions.Tag{Name: "search"}, Query: sdkoptions.Tag{Name: "search"}},
		}}},
		Methods: map[string]sdkoptions.Method{"Widgets.ListWidgets": {
			Constructors: []string{sdkroutes.ConstructorNewRequest}, Options: []string{"ListWidgetsOptions"},
		}},
	}}
	for verb, want := range map[string][]string{http.MethodGet: {"search"}, http.MethodPost: {"labels", "search"}} {
		t.Run(verb, func(t *testing.T) {
			if got := sortedKeys(src.modeledBy("Widgets.ListWidgets", verb)); !slices.Equal(got, want) {
				t.Errorf("modeled = %v, want %v", got, want)
			}
		})
	}
}

// TestRun_AParamSentAheadOfClientGo_IsCoveredUntilClientGoModelsIt verifies
// the life of a wait. In the "v3.30.0" state the list options lack
// merged_after, the handler adds it, a recorded request carries it, so it is
// covered rather than a finding, and the row that declares it holds with
// nothing stale. Once client-go models it ("v3.38.0") the same tree fails the
// gate with what to do, and the row is not also called one no handler sends.
// The list goes with -gaps-only and the count stays.
func TestRun_AParamSentAheadOfClientGo_IsCoveredUntilClientGoModelsIt(t *testing.T) {
	const route = "GET /projects/:id/widgets"
	send := sdk.UnmodeledSend{Site: "widgets.List", Method: "Widgets.ListWidgets", Params: []string{"merged_after"}}
	run := func(t *testing.T, modeled bool, opts Options) Report {
		t.Helper()
		useFixtures(t, modeled)
		sendingMergedAfter(t, awaiting(route, "the stand-in's", "merged_after"), send)
		content, _, err := Run("root", opts)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		return decode(t, content)
	}
	t.Run("not modeled", func(t *testing.T) {
		report := run(t, false, Options{})
		for _, verdict := range verdicts(report) {
			if strings.HasPrefix(verdict, route+" merged_after") {
				t.Errorf("verdict %q on a param a recorded request carries", verdict)
			}
		}
		if len(report.Stale) != 0 || report.Summary.Waits != 1 || len(report.Waits) != 1 {
			t.Fatalf("stale %v, waits %+v (summary %d); want the one wait and nothing stale", report.Stale, report.Waits, report.Summary.Waits)
		}
		wait := report.Waits[0]
		if wait.Route != route || wait.Param != "merged_after" || wait.Method != send.Method ||
			!slices.Equal(wait.Sites, []string{send.Site}) || wait.Reason != "the stand-in's" {
			t.Errorf("wait = %+v, want merged_after of the list with its method, site and reason", wait)
		}
	})
	t.Run("not modeled, gaps only", func(t *testing.T) {
		if report := run(t, false, Options{GapsOnly: true}); report.Waits != nil || report.Summary.Waits != 1 {
			t.Errorf("waits %+v, summary %d; want the list dropped and the count kept", report.Waits, report.Summary.Waits)
		}
	})
	t.Run("modeled", func(t *testing.T) {
		report := run(t, true, Options{})
		want := []string{route + " merged_after (awaiting-client-go): " + problemModeled}
		if !slices.Equal(report.Stale, want) || report.Summary.Stale != 1 || report.Summary.Waits != 0 {
			t.Errorf("stale = %v, summary %+v; want %v", report.Stale, report.Summary, want)
		}
	})
}

// TestJudgeWaits_EveryWayASendFails_IsNamed verifies each way a param sent
// ahead of client-go fails the gate, named once whatever number of handlers
// share it: no row holds it, a row of another category or another route does
// not either, the live record declares no such param on the route, no route is
// reached through the method, and a call the walk could not read. A row no
// send matches stays unused, so the staleness of the table names it.
func TestJudgeWaits_EveryWayASendFails_IsNamed(t *testing.T) {
	const route = "GET /projects/:id/widgets"
	list := func(site string, params ...string) sdk.UnmodeledSend {
		return sdk.UnmodeledSend{Site: site, Method: "Widgets.ListWidgets", Params: params}
	}
	cases := []struct {
		name     string
		rows     []paramDeclaration
		sends    []sdk.UnmodeledSend
		want     []string
		wantUsed bool
		sites    []string
	}{
		{
			name: "two handlers of one wait", rows: awaiting(route, "r", "merged_after"),
			sends: []sdk.UnmodeledSend{list("widgets.List", "merged_after"), list("widgets.ListAll", "merged_after")},
			sites: []string{"widgets.List", "widgets.ListAll"}, wantUsed: true,
		},
		{
			name: "no row", sends: []sdk.UnmodeledSend{list("widgets.List", "merged_after"), list("widgets.ListAll", "merged_after")},
			want: []string{route + " merged_after (awaiting-client-go): " + problemNoWait},
		},
		{
			name: "a row of another category", rows: []paramDeclaration{{Route: route, Param: "merged_after", Category: categoryUpstream, Reason: "r"}},
			sends: []sdk.UnmodeledSend{list("widgets.List", "merged_after")},
			want:  []string{route + " merged_after (awaiting-client-go): " + problemNoWait},
		},
		{
			name: "a row of another route", rows: awaiting("POST /projects/:id/widgets", "r", "merged_after"),
			sends: []sdk.UnmodeledSend{list("widgets.List", "merged_after")},
			want:  []string{route + " merged_after (awaiting-client-go): " + problemNoWait},
		},
		{
			name: "a param the route does not declare", rows: awaiting(route, "r", "invented"),
			sends: []sdk.UnmodeledSend{list("widgets.List", "invented")}, wantUsed: true,
			want: []string{route + " invented (awaiting-client-go): " + problemUndeclared},
		},
		{
			name: "a list client-go models under brackets", rows: awaiting(route, "r", "labels"),
			sends: []sdk.UnmodeledSend{list("widgets.List", "labels")}, wantUsed: true,
			want: []string{route + " labels (awaiting-client-go): " + problemModeled},
		},
		{
			name: "a list client-go repeats under its bare key", rows: awaiting(route, "r", "not[labels]"),
			sends: []sdk.UnmodeledSend{list("widgets.List", "not[labels]")},
			sites: []string{"widgets.List"}, wantUsed: true,
		},
		{
			name: "the file an upload sends", rows: awaiting("PUT /projects/:id/widgets/avatar", "r", "avatar"),
			sends:    []sdk.UnmodeledSend{{Site: "widgets.Avatar", Method: "Widgets.UploadWidgetAvatar", Params: []string{"avatar"}}},
			wantUsed: true,
			want:     []string{"PUT /projects/:id/widgets/avatar avatar (awaiting-client-go): " + problemModeled},
		},
		{
			name: "a method no route is reached through", rows: awaiting(route, "r", "merged_after"),
			sends: []sdk.UnmodeledSend{{Site: "widgets.Odd", Method: "Widgets.Unused", Params: []string{"merged_after"}}},
			want:  []string{"widgets.Odd (toolutil.SendUnmodeledParams on Widgets.Unused): " + problemNoRoute},
		},
		{
			name: "a call the walk could not read", rows: awaiting(route, "r", "merged_after"),
			sends: []sdk.UnmodeledSend{{Site: "widgets.List", Method: "Widgets.ListWidgets", Params: []string{"merged_after"}, Problem: "a key is not a constant"}},
			want:  []string{"widgets.List (toolutil.SendUnmodeledParams): a key is not a constant"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := newSources(readOptions(standInDir(t, false)), nil)
			uses, _ := collectUses(fixtureRecord(), routesByName(fixtureLive().Routes), src)
			used := make([]bool, len(tc.rows))
			held, problems := judgeWaits(uses, tc.sends, src, tc.rows, used)
			if !slices.Equal(problems, tc.want) {
				t.Errorf("problems = %q, want %q", problems, tc.want)
			}
			if slices.Contains(used, true) != tc.wantUsed {
				t.Errorf("used = %v, want %t", used, tc.wantUsed)
			}
			var sites []string
			for _, wait := range held {
				sites = append(sites, wait.Sites...)
			}
			if !slices.Equal(sites, tc.sites) || (len(tc.sites) > 0 && len(held) != 1) {
				t.Errorf("held = %+v, want one wait of the sites %v", held, tc.sites)
			}
		})
	}
}

// TestJudgeWaits_SeveralParams_AreListedByRouteAndParam verifies that the
// waits come back in one order whatever order the handlers are walked in, and
// that one param of two routes, or of two methods, is two waits.
func TestJudgeWaits_SeveralParams_AreListedByRouteAndParam(t *testing.T) {
	src := newSources(readOptions(standInDir(t, false)), nil)
	uses, _ := collectUses(fixtureRecord(), routesByName(fixtureLive().Routes), src)
	uses["GET /projects/:id/widgets"].methods["Widgets.ListOthers"] = true
	rows := slices.Concat(
		awaiting("POST /projects/:id/widgets", "r", "url_variables"),
		awaiting("GET /projects/:id/widgets", "r", "merged_after", "not[author_id]"),
	)
	held, problems := judgeWaits(uses, []sdk.UnmodeledSend{
		{Site: "widgets.Create", Method: "Widgets.CreateWidget", Params: []string{"url_variables"}},
		{Site: "widgets.Others", Method: "Widgets.ListOthers", Params: []string{"merged_after"}},
		{Site: "widgets.List", Method: "Widgets.ListWidgets", Params: []string{"not[author_id]", "merged_after"}},
	}, src, rows, make([]bool, len(rows)))
	var got []string
	for _, wait := range held {
		got = append(got, wait.Route+" "+wait.Param+" "+wait.Method)
	}
	want := []string{
		"GET /projects/:id/widgets merged_after Widgets.ListOthers",
		"GET /projects/:id/widgets merged_after Widgets.ListWidgets",
		"GET /projects/:id/widgets not[author_id] Widgets.ListWidgets",
		"POST /projects/:id/widgets url_variables Widgets.CreateWidget",
	}
	if !slices.Equal(got, want) || len(problems) != 0 {
		t.Errorf("held = %q, problems %q; want %q", got, problems, want)
	}
}
